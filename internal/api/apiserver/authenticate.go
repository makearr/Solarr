package apiserver

import (
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/origin"
)

// APIKeyHeader is the non-interactive credential header.
const APIKeyHeader = "X-Api-Key"

// AuthMode mirrors config's, so apiserver does not depend on config parsing.
type AuthMode string

// The authentication modes of ADR-14.
const (
	// AuthLocal accepts sessions and API keys.
	AuthLocal AuthMode = "local"
	// AuthProxy additionally trusts a header set by a reverse proxy on a
	// trusted network. This is what most self-hosted deployments actually use.
	AuthProxy AuthMode = "proxy"
	// AuthAPIKeyOnly disables interactive login.
	AuthAPIKeyOnly AuthMode = "apikey_only"
	// AuthNone asks for no credential at all (config.AuthNone).
	AuthNone AuthMode = "none"
)

// AuthConfig wires authentication.
type AuthConfig struct {
	Mode     AuthMode
	Sessions *auth.Sessions
	// Transport opens secrets the browser sealed; nil accepts only plain values.
	Transport *auth.Transport
	Settings  *settings.Cache
	// Registry (ADR-26) is reused for every scalar setting Settings.Cache writes directly: auth, network and import policy.
	Registry *settings.Registry
	Clock    clock.Clock
	// ProxyHeader carries the username when Mode is proxy.
	ProxyHeader string
	// ProxyNetworks are the only sources whose ProxyHeader is believed.
	ProxyNetworks []netip.Prefix
	// SafeMode is the instance flag reported to the web interface; the jobs enforce it themselves.
	SafeMode bool
}

// authenticate resolves a request's identity and attaches an authz.Access.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, err := s.identify(r)
		if err != nil {
			s.refuseCredential(w, err)
			return
		}

		s.renewSession(w, r)
		access := authz.ForUser(s.auth.Settings.Snapshot(), who.user).WithKey(who.keyID, who.purpose)
		next.ServeHTTP(w, r.WithContext(origin.With(authz.WithAccess(r.Context(), access), "user "+who.user.Username)))
	})
}

// refuseCredential answers a request identify turned down: a valid key in the wrong place is told why.
func (s *Server) refuseCredential(w http.ResponseWriter, err error) {
	if errors.Is(err, errKeyPurpose) {
		writeProblem(w, s.logger, http.StatusForbidden, TypeKeyPurpose,
			"Forbidden", "this API key is limited to another purpose")
		return
	}
	// Nothing distinguishes an unknown user from a bad password, an expired session or a revoked key.
	writeProblem(w, s.logger, http.StatusUnauthorized, TypeUnauthorized,
		"Unauthorized", "valid credentials are required")
}

// purposeAllows says whether a key of a purpose may reach route, a pattern below the API prefix.
func purposeAllows(purpose settings.KeyPurpose, route string) bool {
	switch purpose {
	case settings.KeyFull:
		return true
	case settings.KeyNode:
		// Hello is how a node learns who it is talking to before it registers.
		return strings.HasPrefix(route, "/node/") || route == "/federation/hello"
	case settings.KeyFederation:
		// The node routes further ask for an active pairing with an administrator's key.
		return strings.HasPrefix(route, "/federation/") || strings.HasPrefix(route, "/node/")
	}
	return false
}

// apiRoute is the matched route below the API prefix, not the typed path, so no spelling of a path slips past a purpose.
func apiRoute(r *http.Request) string {
	routed := chi.RouteContext(r.Context())
	if routed == nil {
		return ""
	}
	_, below, _ := strings.Cut(routed.RoutePattern(), APIPrefix)
	return below
}

// renewSession pushes a "stay signed in" cookie a day further out once a day, so use keeps it alive for good.
func (s *Server) renewSession(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(s.auth.Sessions.CookieName())
	if err != nil {
		return
	}
	claims, err := s.auth.Sessions.Verify(cookie.Value)
	if err != nil || !claims.Remember {
		return
	}
	if claims.Expires.Sub(s.auth.Clock.Now()) > auth.RememberedSessionTTL-24*time.Hour {
		return
	}
	lifetime := s.auth.Sessions.Lifetime(true)
	http.SetCookie(w, s.sessionCookie(s.auth.Sessions.Issue(claims.UserID, claims.Stamp, true), int(lifetime.Seconds()), r))
}

var (
	errNoCredential = errors.New("apiserver: no credential presented")
	errKeyPurpose   = errors.New("apiserver: the api key is limited to another purpose")
)

// caller is who a request is and, when an API key said so, which key.
type caller struct {
	user    settings.User
	keyID   int64
	purpose settings.KeyPurpose
}

// authMode is the mode in force now, not the one config.yml booted with. Auth
// can be switched off from the interface (ADR-21), so this is read per request
// rather than captured at construction.
func (s *Server) authMode() AuthMode {
	if !s.auth.Settings.Snapshot().AuthRequired() {
		return AuthNone
	}
	return s.auth.Mode
}

func (s *Server) identify(r *http.Request) (caller, error) {
	if s.authMode() == AuthNone {
		// Open access grants everything, so a key only says which key it was.
		who, _ := s.identifyByAPIKey(r)
		user, err := s.administrator()
		return caller{user: user, keyID: who.keyID, purpose: who.purpose}, err
	}
	if user, err := s.identifyBySession(r); err == nil {
		return caller{user: user}, nil
	}
	refused := errNoCredential
	if who, err := s.identifyByAPIKey(r); err == nil {
		if purposeAllows(who.purpose, apiRoute(r)) {
			return who, nil
		}
		refused = errKeyPurpose
	}
	if user, err := s.identifyByProxy(r); err == nil {
		return caller{user: user}, nil
	}
	return caller{}, refused
}

// administrator is who everyone is when authentication is off. The account is
// real and created at startup, so user_id on a job or a request still names
// somebody and multi-user (ADR-27) needs no special case later.
func (s *Server) administrator() (settings.User, error) {
	for _, user := range s.auth.Settings.Snapshot().Users() {
		if user.Role == settings.RoleAdmin {
			return user, nil
		}
	}
	return settings.User{}, errNoCredential
}

func (s *Server) identifyBySession(r *http.Request) (settings.User, error) {
	if s.authMode() == AuthAPIKeyOnly {
		return settings.User{}, errNoCredential
	}
	cookie, err := r.Cookie(s.auth.Sessions.CookieName())
	if err != nil {
		return settings.User{}, errNoCredential
	}
	claims, err := s.auth.Sessions.Verify(cookie.Value)
	if err != nil {
		return settings.User{}, err
	}
	user, found := s.auth.Settings.Snapshot().User(claims.UserID)
	if !found || subtle.ConstantTimeCompare([]byte(claims.Stamp), []byte(user.SessionStamp)) != 1 {
		// A user since deleted, or a session from before the password last changed.
		return settings.User{}, errNoCredential
	}
	return user, nil
}

func (s *Server) identifyByAPIKey(r *http.Request) (caller, error) {
	presented := r.Header.Get(APIKeyHeader)
	if presented == "" {
		presented = bearerToken(r.Header.Get("Authorization"))
	}
	if !auth.LooksLikeAPIKey(presented) {
		return caller{}, errNoCredential
	}

	authenticated, err := s.auth.Settings.UserByAPIKeyHash(r.Context(), s.auth.Clock, auth.HashAPIKey(presented))
	if err != nil {
		return caller{}, err
	}
	// Bookkeeping, written at most every few minutes and off the request.
	if err := s.auth.Settings.TouchAPIKey(r.Context(), s.auth.Clock, authenticated.APIKeyID); err != nil {
		s.logger.Debug("could not record api key use", slog.Any("error", err))
	}
	return caller{user: authenticated.User, keyID: authenticated.APIKeyID, purpose: authenticated.Purpose}, nil
}

func (s *Server) identifyByProxy(r *http.Request) (settings.User, error) {
	if s.authMode() != AuthProxy || s.auth.ProxyHeader == "" {
		return settings.User{}, errNoCredential
	}
	if !s.fromTrustedNetwork(r.RemoteAddr) {
		// The header is only evidence when it cannot have come from the client.
		return settings.User{}, errNoCredential
	}

	username := strings.TrimSpace(r.Header.Get(s.auth.ProxyHeader))
	if username == "" {
		return settings.User{}, errNoCredential
	}
	user, found := s.auth.Settings.Snapshot().UserByUsername(username)
	if !found {
		return settings.User{}, errNoCredential
	}
	return user, nil
}

// fromTrustedNetwork reports whether the immediate peer is a configured proxy.
func (s *Server) fromTrustedNetwork(remoteAddr string) bool {
	peer, ok := peerAddress(remoteAddr)
	if !ok {
		return false
	}
	return s.trustedProxy(peer)
}

// peerAddress parses the socket's own remote address, unmapped to its plain
// v4 or v6 form so it compares directly against a configured CIDR.
func peerAddress(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return peer.Unmap(), true
}

// resolvedClientAddress is the socket peer, promoted to X-Forwarded-For's
// claim only from a trusted proxy -- else the header is decoration (Inv. 89).
func (s *Server) resolvedClientAddress(r *http.Request) netip.Addr {
	peer, ok := peerAddress(r.RemoteAddr)
	if !ok {
		return netip.Addr{}
	}
	if !s.fromTrustedNetwork(r.RemoteAddr) {
		return peer
	}

	forwarded := r.Header.Get("X-Forwarded-For")
	if forwarded == "" {
		return peer
	}
	// Proxies append, so only the entries right of the last untrusted hop are vouched for; anything left of it is the client's own claim.
	hops := strings.Split(forwarded, ",")
	client := peer
	for index := len(hops) - 1; index >= 0; index-- {
		claimed, err := netip.ParseAddr(strings.TrimSpace(hops[index]))
		if err != nil {
			return client
		}
		client = claimed.Unmap()
		if !s.trustedProxy(client) {
			return client
		}
	}
	return client
}

func (s *Server) trustedProxy(address netip.Addr) bool {
	for _, network := range s.auth.ProxyNetworks {
		if network.Contains(address) {
			return true
		}
	}
	return false
}

func bearerToken(header string) string {
	token, found := strings.CutPrefix(header, "Bearer ")
	if !found {
		return ""
	}
	return strings.TrimSpace(token)
}
