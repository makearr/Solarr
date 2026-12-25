package federation

import (
	"context"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// ErrNoAccount is a peer's user that is not known here.
var ErrNoAccount = instancelink.ErrNoAccount

// Watched says what users here played in a library.
func (s *Service) Watched(ctx context.Context, categoryID, since, after int64) (instancelink.WatchPage, error) {
	return s.config.Catalog.Watched(ctx, categoryID, since, after)
}

// Users lists who a paired instance may match its own users to.
func (s *Service) Users() []instancelink.Account {
	var accounts []instancelink.Account
	for _, user := range s.snapshot().Users() {
		accounts = append(accounts, instancelink.Account{ID: user.ID, Name: user.Username})
	}
	return accounts
}

// MapAccounts is the peer's users as stored: a known one keeps its choice, a new one stands for the user of the same
// name here, if there is one.
func MapAccounts(peerID int64, theirs []instancelink.Account, stored []settings.PeerUser, ours []settings.User) []settings.PeerUser {
	mapped := make([]settings.PeerUser, len(theirs))
	for at, account := range theirs {
		mapped[at] = settings.PeerUser{PeerID: peerID, PeerUserID: account.ID, PeerUsername: account.Name}
		if known := slices.IndexFunc(stored, func(one settings.PeerUser) bool { return one.PeerUserID == account.ID }); known >= 0 {
			mapped[at].UserID = stored[known].UserID
		} else if same := slices.IndexFunc(ours, func(user settings.User) bool { return strings.EqualFold(user.Username, account.Name) }); same >= 0 {
			mapped[at].UserID = ours[same].ID
		}
	}
	return mapped
}

// Accounts asks a peer for its users and keeps whom each stands for here; an unreachable peer answers what is stored.
func (s *Service) Accounts(ctx context.Context, peerID int64) ([]settings.PeerUser, error) {
	stored, err := s.config.Settings.PeerUsers(ctx, peerID)
	if err != nil {
		return nil, err
	}
	var theirs []instancelink.Account
	if err := s.Call(ctx, peerID, func(ctx context.Context, remote Remote) error {
		theirs, err = remote.Accounts(ctx)
		return err
	}); err != nil {
		s.config.Logger.Debug("the users of a paired instance were not read", "error", err)
		return stored, nil
	}
	mapped := MapAccounts(peerID, theirs, stored, s.snapshot().Users())
	for _, one := range mapped {
		if slices.Contains(stored, one) {
			continue
		}
		if err := s.config.Settings.SetPeerUser(ctx, one); err != nil {
			return nil, err
		}
	}
	return mapped, nil
}

// SetAccount says who a user of a peer is here; 0 is nobody.
func (s *Service) SetAccount(ctx context.Context, peerID, peerUserID, userID int64) error {
	stored, err := s.config.Settings.PeerUsers(ctx, peerID)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(stored, func(one settings.PeerUser) bool { return one.PeerUserID == peerUserID })
	if at < 0 {
		return ErrNoAccount
	}
	if stored[at].UserID == userID {
		return nil
	}
	user := stored[at]
	user.UserID = userID
	if err := s.config.Settings.SetPeerUser(ctx, user); err != nil {
		return err
	}
	if s.config.ForgetWatch == nil {
		return nil
	}
	// What was stored under the earlier user is read again for the new one.
	return s.config.ForgetWatch(ctx, peerID)
}
