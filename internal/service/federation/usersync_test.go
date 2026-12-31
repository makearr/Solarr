package federation

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

func TestPlanAccount(t *testing.T) {
	linked := map[int64]int64{7: 1}
	theirs := func(role, hash string) instancelink.SharedAccount {
		return instancelink.SharedAccount{ID: 3, Name: "kim", Role: role, PasswordHash: hash, Access: map[int64]string{7: "read", 8: "manage"}}
	}
	seen := func(step accountStep) *settings.PeerAccount { state := step.state; return &state }
	account := func(role settings.Role, stamp string) *accountHere {
		return &accountHere{user: settings.User{ID: 9, Username: "kim", Role: role, SessionStamp: stamp}, access: map[int64]settings.Permission{1: "read"}}
	}

	made, _ := planAccount(theirs("admin", "h1"), nil, nil, linked)
	if !made.create || made.role != settings.RoleUser || made.state.OfferedRole != settings.RoleAdmin || len(made.access) != 1 || made.access[1] != "read" {
		t.Errorf("a new account = %+v", made)
	}
	if _, act := planAccount(theirs("user", "h1"), seen(made), nil, linked); act {
		t.Error("an account deleted here is made again")
	}
	restricted := theirs("user", "h1")
	restricted.Restricted = true
	if step, _ := planAccount(restricted, nil, nil, linked); len(step.access) != 0 {
		t.Errorf("a restricted account was given %v", step.access)
	}

	first, _ := planAccount(theirs("admin", "h1"), nil, account(settings.RoleUser, "own"), linked)
	if first.setHash != "" || first.setRole != "" || first.setAccess || first.state.OfferedRole != settings.RoleAdmin {
		t.Errorf("first sight of an account that was here = %+v", first)
	}
	plain, _ := planAccount(theirs("user", "h1"), nil, account(settings.RoleUser, "own"), linked)
	raised, _ := planAccount(theirs("admin", "h1"), seen(plain), account(settings.RoleUser, "own"), linked)
	if raised.setRole != "" || raised.state.OfferedRole != settings.RoleAdmin {
		t.Errorf("a role raised there was applied here: %+v", raised)
	}
	changed, _ := planAccount(theirs("readonly", "h2"), seen(first), account(settings.RoleUser, "own"), linked)
	if changed.setHash != "h2" || changed.setRole != settings.RoleReadonly {
		t.Errorf("a change there = %+v", changed)
	}
	both, _ := planAccount(theirs("user", "h2"), seen(first), account(settings.RoleUser, "changed here"), linked)
	if both.setHash != "" {
		t.Errorf("a password changed here was overwritten: %+v", both)
	}
	admin, _ := planAccount(theirs("readonly", "h2"), seen(first), account(settings.RoleAdmin, "own"), linked)
	if admin.setHash != "" || admin.setRole != "" || admin.setAccess {
		t.Errorf("an administrator of this instance was changed: %+v", admin)
	}
}

func TestSyncsUsers(t *testing.T) {
	on := settings.Peer{State: settings.PeerActive, SyncUsers: true, URL: "https://solarr.example.org"}
	for name, one := range map[string]struct {
		change func(*settings.Peer)
		want   bool
	}{
		"both":      {func(*settings.Peer) {}, true},
		"off":       {func(peer *settings.Peer) { peer.SyncUsers = false }, false},
		"disabled":  {func(peer *settings.Peer) { peer.State = settings.PeerDisabled }, false},
		"plain":     {func(peer *settings.Peer) { peer.URL = "http://solarr.example.org" }, false},
		"no dialed": {func(peer *settings.Peer) { peer.URL = "" }, true},
	} {
		peer := on
		one.change(&peer)
		if got := SyncsUsers(peer); got != one.want {
			t.Errorf("%s = %t, want %t", name, got, one.want)
		}
	}
}
