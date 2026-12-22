package apiserver_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"

	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/db/settings"
)

// A hash made with older parameters is replaced by the sign-in that proves the password, which still works.
func TestLogin_RenewsAnOlderPasswordHash(t *testing.T) {
	fixture := newWorksFixture(t)
	salt := []byte("abcdefghijklmnop")
	old := "$argon2id$v=19$m=8,t=1,p=1$" + base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(testPassword), salt, 1, 8, 1, 32))
	if _, err := fixture.cache.CreateUser(t.Context(), fixture.clock, "older", old, settings.RoleAdmin); err != nil {
		t.Fatal(err)
	}

	fixture.signIn(t, "older")

	stored, err := fixture.cache.PasswordHash(t.Context(), "older")
	if err != nil || !strings.Contains(stored, "$m=19456,t=2,p=1$") || auth.VerifyPassword(testPassword, stored) != nil {
		t.Fatalf("stored %q, %v; want a current hash of the same password", stored, err)
	}
	fixture.signIn(t, "older")
	if again, err := fixture.cache.PasswordHash(t.Context(), "older"); err != nil || again != stored {
		t.Errorf("a current hash was replaced again: %v", err)
	}
}
