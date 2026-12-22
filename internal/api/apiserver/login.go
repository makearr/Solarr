package apiserver

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Remember keeps the session across browser restarts. It changes the cookie,
	// not the server-side lifetime: a session record expires on its own schedule
	// either way, so forgetting to tick this cannot extend anything.
	Remember bool `json:"remember"`
}

// Login exchanges a username and password for a session cookie.
func (s *Server) Login(w http.ResponseWriter, r *http.Request) {
	if s.authMode() == AuthAPIKeyOnly {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden,
			"Login disabled", "this instance is configured for API keys only")
		return
	}
	if s.authMode() == AuthNone {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden,
			"Login disabled", "this instance runs without authentication")
		return
	}

	var request loginRequest
	if !s.decodeBody(w, r, maxLoginBody, &request, "expected a JSON object with username and password") {
		return
	}

	address := s.resolvedClientAddress(r)
	if wait := s.logins.Begin(address); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Round(time.Second).Seconds())+1))
		writeProblem(w, s.logger, http.StatusTooManyRequests, TypeTooManyRequests, "Too many attempts",
			fmt.Sprintf("too many failed sign-ins from this address; try again in %s", wait.Round(time.Second)))
		return
	}
	user, err := s.verifyPassword(r, strings.TrimSpace(request.Username), request.Password)
	s.logins.End(address, err != nil)
	if err != nil {
		s.logger.Info("failed login", slog.String("username", request.Username), slog.String("address", address.String()))
		writeProblem(w, s.logger, http.StatusUnauthorized, TypeUnauthorized,
			"Unauthorized", "the username or password is incorrect")
		return
	}

	// A session cookie (no Max-Age) dies with the browser, which is what an
	// unticked "stay signed in" means everywhere else.
	maxAge := 0
	if request.Remember {
		maxAge = int(s.auth.Sessions.Lifetime(true).Seconds())
	}
	http.SetCookie(w, s.sessionCookie(s.auth.Sessions.Issue(user.ID, user.SessionStamp, request.Remember), maxAge, r))
	writeJSON(w, s.logger, http.StatusOK, map[string]any{
		"user_id": user.ID, "username": user.Username, "role": string(user.Role),
	})
}

// maxLoginBody bounds what an unauthenticated caller can make the server read.
const maxLoginBody = 4 << 10

func (s *Server) verifyPassword(r *http.Request, username, password string) (settings.User, error) {
	// Each check holds argon2id's memory for its duration: bounded, so a burst of sign-ins from many addresses
	// queues rather than exhausting memory before anyone is authenticated.
	select {
	case passwordChecks <- struct{}{}:
		defer func() { <-passwordChecks }()
	case <-r.Context().Done():
		return settings.User{}, r.Context().Err()
	}

	user, found := s.auth.Settings.Snapshot().UserByUsername(username)
	if !found {
		// Still hash something, so a missing user and a wrong password take
		// comparable time and cannot be told apart by a stopwatch.
		_ = auth.VerifyPassword(password, decoyHash())
		return settings.User{}, errNoCredential
	}

	stored, err := s.auth.Settings.PasswordHash(r.Context(), username)
	if err != nil || stored == "" {
		_ = auth.VerifyPassword(password, decoyHash())
		return settings.User{}, errNoCredential
	}
	if err := auth.VerifyPassword(password, stored); err != nil {
		return settings.User{}, err
	}
	if auth.NeedsRehash(stored) {
		s.rehash(r.Context(), user.ID, password)
	}
	return user, nil
}

// rehash replaces an older hash while the password is at hand; a failure leaves the old one and never the sign-in.
func (s *Server) rehash(ctx context.Context, userID int64, password string) {
	hashed, err := auth.HashPassword(password)
	if err == nil {
		err = s.auth.Settings.SetPassword(ctx, userID, hashed)
	}
	if err != nil {
		s.logger.Warn("a password hash could not be renewed", slog.Int64("user_id", userID), slog.Any("error", err))
	}
}

// passwordChecks bounds the password checks running at once to the processors there are to run them.
var passwordChecks = make(chan struct{}, max(2, runtime.GOMAXPROCS(0)))

// decoyHash is a genuine argon2id hash of a random value, so verifying against it costs the
// same as verifying a real password.
var decoyHash = sync.OnceValue(func() string {
	filler := make([]byte, 32)
	if _, err := rand.Read(filler); err != nil {
		// Falling back to a fixed value still costs a full argon2id run, which
		// is the only property that matters here.
		return mustHash("solarr-decoy")
	}
	return mustHash(string(filler))
})

func mustHash(value string) string {
	hashed, err := auth.HashPassword(value)
	if err != nil {
		panic("apiserver: cannot hash the login decoy: " + err.Error())
	}
	return hashed
}

// Logout clears the session cookie.
func (s *Server) Logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, s.sessionCookie("", -1, r))
	writeJSON(w, s.logger, http.StatusOK, map[string]string{"status": "signed-out"})
}

// sessionCookie builds the cookie consistently for setting and clearing.
func (s *Server) sessionCookie(value string, maxAge int, r *http.Request) *http.Cookie {
	return &http.Cookie{
		Name:  s.auth.Sessions.CookieName(),
		Value: value,
		Path:  "/",
		// The session token is only ever read by the server, so JavaScript has
		// no reason to see it and cross-site scripting has no way to steal it.
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		// Secure only over TLS: a self-hosted instance on plain HTTP inside a
		// LAN would otherwise silently fail to log in. TLS ended at a trusted
		// reverse proxy counts, or the cookie would never be Secure there.
		Secure: s.overTLS(r),
		// Zero omits Max-Age entirely, making it a session cookie; -1 expires it.
		MaxAge: maxAge,
	}
}

// overTLS says whether the browser reached this instance over TLS: directly, or through a trusted reverse proxy that
// says so. The header is believed only from a proxy, as X-Forwarded-For is.
func (s *Server) overTLS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !s.fromTrustedNetwork(r.RemoteAddr) {
		return false
	}
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}
