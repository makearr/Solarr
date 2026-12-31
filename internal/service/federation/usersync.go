package federation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// SyncsUsers says whether accounts may move between this instance and a peer, as far as this side can tell.
func SyncsUsers(peer settings.Peer) bool {
	return peer.State == settings.PeerActive && peer.SyncUsers && (peer.URL == "" || instancelink.SecureAddress(peer.URL))
}

var roleRank = map[settings.Role]int{settings.RoleReadonly: 1, settings.RoleUser: 2, settings.RoleAdmin: 3}

// accountHere is an account of this instance as the sync compares it.
type accountHere struct {
	user   settings.User
	access map[int64]settings.Permission
}

// accountStep is what one account of a peer asks of this instance.
type accountStep struct {
	create    bool
	name      string
	role      settings.Role
	setHash   string
	setRole   settings.Role
	setAccess bool
	access    map[int64]settings.Permission
	maxAge    *int64
	state     settings.PeerAccount
}

// planAccount compares one account of a peer with here. linked maps the peer's library ids to the ones here, and
// onlyAdmin says the target is the one administrator there is.
func planAccount(theirs instancelink.SharedAccount, state *settings.PeerAccount, here *accountHere, linked map[int64]int64) (accountStep, bool) {
	their := map[int64]settings.Permission{}
	for library, permission := range theirs.Access {
		if mine, found := linked[library]; found {
			their[mine] = settings.Permission(permission)
		}
	}
	// A restriction by tag cannot be carried, so such an account gets no library rather than too much.
	if theirs.Restricted {
		their = map[int64]settings.Permission{}
	}
	wanted := settings.Role(theirs.Role)
	if roleRank[wanted] == 0 || theirs.PasswordHash == "" {
		return accountStep{}, false
	}
	next := settings.PeerAccount{
		PeerUserID: theirs.ID, TheirHash: settings.HashStamp(theirs.PasswordHash), TheirRole: theirs.Role, TheirAccess: accessDigest(their),
	}
	if here == nil {
		if state != nil {
			// Deleted here: it stays deleted.
			return accountStep{}, false
		}
		role := wanted
		if role == settings.RoleAdmin {
			role, next.OfferedRole = settings.RoleUser, settings.RoleAdmin
		}
		next.Created, next.OurHash, next.OurRole, next.OurAccess = true, next.TheirHash, string(role), next.TheirAccess
		return accountStep{create: true, name: theirs.Name, role: role, setHash: theirs.PasswordHash, access: their, maxAge: theirs.MaxAge, state: next}, true
	}
	mine := map[int64]settings.Permission{}
	for _, library := range linked {
		if permission := here.access[library]; permission != "" && permission != settings.PermissionNone {
			mine[library] = permission
		}
	}
	next.UserID = here.user.ID
	next.OurHash, next.OurRole, next.OurAccess = here.user.SessionStamp, string(here.user.Role), accessDigest(mine)
	if roleRank[wanted] > roleRank[here.user.Role] {
		next.OfferedRole = wanted
	}
	step := accountStep{state: next}
	if state == nil || state.UserID != here.user.ID {
		// Seen for the first time: nothing of an account that was here already is changed.
		return step, true
	}
	step.state.Created = state.Created
	// An administrator of this instance's own making is not the peer's to change.
	if here.user.Role == settings.RoleAdmin && !state.Created {
		return step, true
	}
	// Only what changed there, and not here, since the last pass.
	if next.TheirHash != state.TheirHash && next.OurHash == state.OurHash && next.TheirHash != next.OurHash {
		step.setHash, step.state.OurHash = theirs.PasswordHash, next.TheirHash
	}
	if next.TheirRole != state.TheirRole && next.OurRole == state.OurRole && roleRank[wanted] < roleRank[here.user.Role] {
		step.setRole, step.state.OurRole = wanted, theirs.Role
	}
	if here.user.Role != settings.RoleAdmin && next.TheirAccess != state.TheirAccess && next.OurAccess == state.OurAccess {
		step.setAccess, step.access, step.state.OurAccess = true, their, next.TheirAccess
	}
	return step, true
}

func accessDigest(access map[int64]settings.Permission) string {
	rows := make([]string, 0, len(access))
	for library, permission := range access {
		rows = append(rows, strconv.FormatInt(library, 10)+":"+string(permission))
	}
	slices.Sort(rows)
	return strings.Join(rows, ",")
}

// SyncUsers takes over what changed of the accounts of one peer.
func (s *Service) SyncUsers(ctx context.Context, peerID int64) error {
	peer, found := s.snapshot().Peer(peerID)
	if !found || !SyncsUsers(peer) {
		return nil
	}
	var theirs []instancelink.SharedAccount
	if err := s.Call(ctx, peerID, func(ctx context.Context, remote Remote) (err error) {
		theirs, err = remote.SharedAccounts(ctx)
		return err
	}); err != nil {
		if errors.Is(err, instancelink.ErrNotShared) {
			return nil
		}
		return fmt.Errorf("federation: accounts of %s: %w", peer.Name, err)
	}
	states, err := s.config.Settings.PeerAccounts(ctx, peerID)
	if err != nil {
		return err
	}
	mapped, err := s.config.Settings.PeerUsers(ctx, peerID)
	if err != nil {
		return err
	}
	linked := map[int64]int64{}
	for _, link := range s.snapshot().PeerLibraries() {
		if link.PeerID == peerID {
			linked[link.PeerCategoryID] = link.CategoryID
		}
	}
	var failed []error
	for _, one := range theirs {
		if err := s.syncAccount(ctx, peerID, one, states, mapped, linked); err != nil {
			failed = append(failed, fmt.Errorf("federation: account %d of %s: %w", one.ID, peer.Name, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) syncAccount(ctx context.Context, peerID int64, theirs instancelink.SharedAccount, states []settings.PeerAccount, mapped []settings.PeerUser, linked map[int64]int64) error {
	snapshot := s.snapshot()
	users := snapshot.Users()
	var state *settings.PeerAccount
	if at := slices.IndexFunc(states, func(one settings.PeerAccount) bool { return one.PeerUserID == theirs.ID }); at >= 0 {
		state = &states[at]
	}
	// The mapping a person chose wins over what the sync took last, and that over the name.
	var target int64
	row := slices.IndexFunc(mapped, func(one settings.PeerUser) bool { return one.PeerUserID == theirs.ID })
	if row >= 0 {
		target = mapped[row].UserID
	}
	named := slices.IndexFunc(users, func(user settings.User) bool { return strings.EqualFold(user.Username, theirs.Name) })
	switch {
	case state != nil:
		target = cmp.Or(target, state.UserID)
	case target == 0 && named >= 0:
		// Mapped to nobody although the name is here: left to the person who said so.
		if row >= 0 {
			return nil
		}
		target = users[named].ID
	}
	var here *accountHere
	if user, found := snapshot.User(target); found {
		if user.Role == settings.RoleAdmin && administrators(users) < 2 {
			return nil
		}
		here = &accountHere{user: user, access: map[int64]settings.Permission{}}
		for _, library := range linked {
			here.access[library] = snapshot.Permission(user.ID, library)
		}
	}
	step, act := planAccount(theirs, state, here, linked)
	if !act {
		return nil
	}
	step.state.PeerID = peerID
	cache := s.config.Settings
	if step.create {
		limits := cache.DefaultLimits(step.role)
		limits.MaxAge = step.maxAge
		user, err := cache.CreateAccount(ctx, s.config.Clock, settings.NewAccount{
			Username: step.name, PasswordHash: step.setHash, Role: step.role, Limits: limits, Access: step.access,
		})
		if err != nil {
			return err
		}
		step.state.UserID = user.ID
		if err := cache.SetPeerUser(ctx, settings.PeerUser{PeerID: peerID, PeerUserID: theirs.ID, PeerUsername: theirs.Name, UserID: user.ID}); err != nil {
			return err
		}
		return cache.SetPeerAccount(ctx, step.state)
	}
	if row < 0 {
		if err := cache.SetPeerUser(ctx, settings.PeerUser{PeerID: peerID, PeerUserID: theirs.ID, PeerUsername: theirs.Name, UserID: here.user.ID}); err != nil {
			return err
		}
	}
	patch := settings.AccountPatch{}
	if step.setHash != "" {
		patch.PasswordHash = &step.setHash
	}
	if step.setRole != "" {
		patch.Role = &step.setRole
	}
	if patch.PasswordHash != nil || patch.Role != nil {
		if err := cache.UpdateAccount(ctx, here.user.ID, patch); err != nil {
			return err
		}
	}
	if step.setAccess {
		for _, library := range linked {
			var err error
			if permission := step.access[library]; permission != "" && permission != settings.PermissionNone {
				err = cache.SetCategoryAccess(ctx, here.user.ID, library, permission)
			} else {
				err = cache.RevokeCategoryAccess(ctx, here.user.ID, library)
			}
			if err != nil {
				return err
			}
		}
	}
	return cache.SetPeerAccount(ctx, step.state)
}

func administrators(users []settings.User) int {
	count := 0
	for _, user := range users {
		if user.Role == settings.RoleAdmin {
			count++
		}
	}
	return count
}

// ErrNoOffer is a role that is not waiting for an answer.
var ErrNoOffer = instancelink.ErrNoOffer

// AcceptRole gives an account the higher role the peer has, on an administrator's word.
func (s *Service) AcceptRole(ctx context.Context, peerID, peerUserID int64) error {
	states, err := s.config.Settings.PeerAccounts(ctx, peerID)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(states, func(one settings.PeerAccount) bool { return one.PeerUserID == peerUserID })
	if at < 0 || states[at].OfferedRole == "" || states[at].UserID == 0 {
		return ErrNoOffer
	}
	state := states[at]
	role := state.OfferedRole
	if err := s.config.Settings.UpdateAccount(ctx, state.UserID, settings.AccountPatch{Role: &role}); err != nil {
		return err
	}
	state.OurRole, state.OfferedRole = string(role), ""
	return s.config.Settings.SetPeerAccount(ctx, state)
}

// OfferedRoles are the raises waiting for an administrator, by the peer's user.
func (s *Service) OfferedRoles(ctx context.Context, peerID int64) (map[int64]settings.Role, error) {
	states, err := s.config.Settings.PeerAccounts(ctx, peerID)
	if err != nil {
		return nil, err
	}
	offered := map[int64]settings.Role{}
	for _, state := range states {
		if state.OfferedRole != "" && state.UserID != 0 {
			offered[state.PeerUserID] = state.OfferedRole
		}
	}
	return offered, nil
}
