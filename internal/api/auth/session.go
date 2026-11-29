package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

var (
	// ErrInvalidSession reports a cookie that was not issued by this key, or was tampered with.
	ErrInvalidSession = errors.New("auth: session is not valid")

	// ErrSessionExpired reports a session past its lifetime.
	ErrSessionExpired = errors.New("auth: session has expired")
)

// cookiePrefix starts every session cookie name; the rest comes from the instance key.
const cookiePrefix = "solarr_session_"

// DefaultSessionTTL is how long a login without "stay signed in" is honoured by the server.
const DefaultSessionTTL = 30 * 24 * time.Hour

// RememberedSessionTTL is how long a "stay signed in" login lasts, renewed on use.
const RememberedSessionTTL = 365 * 24 * time.Hour

// Sessions issues and verifies signed session tokens.
type Sessions struct {
	key        []byte
	cookieName string
	clock      clock.Clock
	ttl        time.Duration
}

// Claims is what a verified token says.
type Claims struct {
	UserID   int64
	Stamp    string
	Remember bool
	Expires  time.Time
}

// NewSessions derives a signing key and a cookie name from the encryption key.
func NewSessions(encryptionKey []byte, cl clock.Clock, ttl time.Duration) *Sessions {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	derived := hmac.New(sha256.New, encryptionKey)
	derived.Write([]byte("solarr:session:v1"))
	named := hmac.New(sha256.New, encryptionKey)
	named.Write([]byte("solarr:session-cookie:v1"))
	return &Sessions{
		key:        derived.Sum(nil),
		cookieName: cookiePrefix + hex.EncodeToString(named.Sum(nil))[:10],
		clock:      cl,
		ttl:        ttl,
	}
}

// CookieName differs per instance: cookies ignore the port, so two instances on one host would otherwise overwrite each other's.
func (s *Sessions) CookieName() string { return s.cookieName }

// Issue returns a signed token for a user; stamp ties it to the account's current password, so a new one ends it.
func (s *Sessions) Issue(userID int64, stamp string, remember bool) string {
	expires := s.clock.Now().Add(s.Lifetime(remember)).Unix()
	flag := 0
	if remember {
		flag = 1
	}
	claims := fmt.Sprintf("%d.%d.%d.%s", userID, expires, flag, stamp)
	return claims + "." + s.sign(claims)
}

// Lifetime reports how long a token lasts, for the cookie's Max-Age.
func (s *Sessions) Lifetime(remember bool) time.Duration {
	if remember {
		return RememberedSessionTTL
	}
	return s.ttl
}

// Verify checks a token's signature and expiry.
func (s *Sessions) Verify(token string) (Claims, error) {
	claims, signature := reverseCut(token)
	if signature == "" {
		return Claims{}, ErrInvalidSession
	}
	if !hmac.Equal([]byte(signature), []byte(s.sign(claims))) {
		return Claims{}, ErrInvalidSession
	}
	parts := strings.SplitN(claims, ".", 4)
	if len(parts) != 4 {
		return Claims{}, ErrInvalidSession
	}
	userID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return Claims{}, ErrInvalidSession
	}
	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return Claims{}, ErrInvalidSession
	}
	if s.clock.Now().Unix() >= expires {
		return Claims{}, ErrSessionExpired
	}
	return Claims{UserID: userID, Stamp: parts[3], Remember: parts[2] == "1", Expires: time.Unix(expires, 0)}, nil
}

func (s *Sessions) sign(claims string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(claims))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// reverseCut splits at the last separator, so the claims keep their own dot.
func reverseCut(token string) (string, string) {
	index := strings.LastIndex(token, ".")
	if index < 0 {
		return token, ""
	}
	return token[:index], token[index+1:]
}
