package apiserver

import (
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// sharesAccounts says whether this request may be handed password hashes: the pairing has user sync on here, its key
// is an administrator's, and neither the way in nor the way there is plain HTTP beyond a private network.
func (s *Server) sharesAccounts(r *http.Request) (settings.Peer, bool) {
	access, err := authz.FromContext(r.Context())
	if err != nil || s.federation == nil || access.Role() != settings.RoleAdmin {
		return settings.Peer{}, false
	}
	found, ok := s.federation.PeerFor(access.KeyID(), r.Header.Get(instancelink.HeaderInstance))
	if !ok || found.State != settings.PeerActive || !found.SyncUsers || (found.URL != "" && !instancelink.SecureAddress(found.URL)) {
		return settings.Peer{}, false
	}
	return found, s.overTLS(r) || instancelink.PrivateRemote(s.resolvedClientAddress(r).String())
}

// ListFederationAccounts hands the accounts to a paired instance with user sync on both sides.
func (s *Server) ListFederationAccounts(w http.ResponseWriter, r *http.Request) {
	peer, ok := s.sharesAccounts(r)
	if !ok {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "accounts are not shared with this instance")
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	answer := gen.FederationSharedAccounts{Accounts: []gen.FederationSharedAccount{}}
	for _, user := range snapshot.Users() {
		hash, err := s.auth.Settings.PasswordHash(r.Context(), user.Username)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		if hash == "" {
			continue
		}
		one := gen.FederationSharedAccount{Id: user.ID, Name: user.Username, Role: gen.FederationSharedAccountRole(user.Role), PasswordHash: hash,
			MaxAge: user.Limits.MaxAge, Restricted: len(snapshot.UserBlockedTags(user.ID)) > 0, Access: []gen.FederationSharedGrant{}}
		for _, link := range snapshot.PeerLibraries() {
			if permission := snapshot.Permission(user.ID, link.CategoryID); link.PeerID == peer.ID && permission != settings.PermissionNone {
				one.Access = append(one.Access, gen.FederationSharedGrant{LibraryId: link.CategoryID, Permission: string(permission)})
			}
		}
		answer.Accounts = append(answer.Accounts, one)
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// AcceptPeerRole raises an account to the role it has on the other instance. Administrator only.
func (s *Server) AcceptPeerRole(w http.ResponseWriter, r *http.Request, id, peerUserID int64) {
	paired, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	err := paired.AcceptRole(r.Context(), id, peerUserID)
	if errors.Is(err, instancelink.ErrNoOffer) {
		s.notFound(w, "no role is waiting")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
