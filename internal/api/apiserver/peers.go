package apiserver

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// Federation is this instance's side of its pairings; the federation service implements it.
type Federation interface {
	Add(ctx context.Context, address string, key secrets.Secret, ownURL string, keyOwner int64) (settings.Peer, error)
	Offer(ctx context.Context, offer instancelink.OfferedPairing, keyID int64) (bool, error)
	Accepted(ctx context.Context, instanceID string, keyID int64) error
	Approve(ctx context.Context, id int64) error
	SetEnabled(ctx context.Context, id int64, enabled bool) error
	Remove(ctx context.Context, id int64) error
	Status(id int64) instancelink.PeerStatus
	PeerFor(keyID int64, instanceID string) (settings.Peer, bool)
	Link(peerID int64) *instancelink.Reverse
	Fetched(ctx context.Context, peerID int64) ([]instancelink.Request, error)
	// Self is this instance's public address, providers and whether it can download; Reshare splits the paces anew.
	Self(ctx context.Context) (instancelink.Member, bool)
	Reshare(ctx context.Context)
	SharedWith(provider string) int
	Libraries(ctx context.Context, categories []settings.Category) ([]instancelink.OwnLibrary, error)
	SampleLibrary(ctx context.Context, categoryID int64) ([]map[string]string, error)
	Detected(ctx context.Context, peerID int64, again bool) (instancelink.Detection, error)
	Answer(ctx context.Context, kind, externalID string) (answer instancelink.CachedAnswer, found, fetching bool)
	Facts(ctx context.Context, keys []instancelink.FileKey, rootFolderIDs []int64) ([]instancelink.FileFact, error)
	Having(ctx context.Context, items []instancelink.Item, categoryIDs []int64) ([]instancelink.Having, error)
	Changes(ctx context.Context, categoryID, after int64) ([]instancelink.ChangedWork, error)
	Works(ctx context.Context, categoryID int64, ids []int64) ([]instancelink.Work, error)
	Followed(ctx context.Context, categoryID int64) ([]instancelink.Followed, error)
	Notified(peerID int64)
	Removals(ctx context.Context, categoryID, after int64) ([]instancelink.Removal, error)
	Watched(ctx context.Context, categoryID, since, after int64) (instancelink.WatchPage, error)
	Users() []instancelink.Account
	Accounts(ctx context.Context, peerID int64) ([]settings.PeerUser, error)
	AcceptRole(ctx context.Context, peerID, peerUserID int64) error
	OfferedRoles(ctx context.Context, peerID int64) (map[int64]settings.Role, error)
	SetAccount(ctx context.Context, peerID, peerUserID, userID int64) error
	LastSync(pair instancelink.Pair) (instancelink.SyncCounts, bool)
	Counters(ctx context.Context, peerID int64) (instancelink.Counters, error)
	Transfers(ctx context.Context) ([]instancelink.Transfer, error)
	RetryTransfers(ctx context.Context, id int64) (int, error)
	Pulled(peerID, categoryID int64)
	Export(ctx context.Context, peerID int64) (string, error)
	Secrets(ctx context.Context, peerID int64, adminKey secrets.Secret, confirmPlain bool) (instancelink.SecretSet, error)
	Migrating(peerID int64, pairs []instancelink.Pair)
	Skipped(ctx context.Context, peerID, categoryID int64, afterTitle string, afterID int64) (instancelink.Skipped, error)
	Compare(ctx context.Context, peerID, categoryID int64, side, afterTitle string, afterID int64) (instancelink.Compared, error)
	Kept(ctx context.Context, after instancelink.AnswerPlace) ([]instancelink.KeptAnswer, error)
	KeptPicture(ctx context.Context, address string) ([]byte, bool)
	SkipAgain(ctx context.Context, peerID, categoryID, peerWorkID int64) error
	Migration(ctx context.Context, peerID int64) ([]instancelink.Migrated, error)
	HeldRemovals(ctx context.Context) ([]instancelink.HeldRemovals, error)
	DecideRemovals(ctx context.Context, held instancelink.HeldRemovals, keep bool) (bool, error)
}

const maxPeerBody = 64 << 10

// federation answers the service, or 503 where this instance has none.
func (s *Server) federationOr(w http.ResponseWriter) (Federation, bool) {
	if s.federation == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Service Unavailable", "pairing is not available on this instance")
		return nil, false
	}
	return s.federation, true
}

// pairedAccess is the active pairing a federation call comes from: a key alone is not enough to be served.
func (s *Server) pairedAccess(w http.ResponseWriter, r *http.Request) (settings.Peer, bool) {
	federation, ok := s.federationOr(w)
	if !ok {
		return settings.Peer{}, false
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return settings.Peer{}, false
	}
	peer, found := federation.PeerFor(access.KeyID(), r.Header.Get(instancelink.HeaderInstance))
	if !found {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "this instance is not paired with the caller")
		return settings.Peer{}, false
	}
	return peer, true
}

// pairedCall says the caller is an active pairing.
func (s *Server) pairedCall(r *http.Request) bool {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		return false
	}
	_, found := s.federation.PeerFor(access.KeyID(), r.Header.Get(instancelink.HeaderInstance))
	return found
}

func (s *Server) peerAccess(w http.ResponseWriter, r *http.Request) (Federation, bool) {
	if !s.requireAdministrator(w, r) {
		return nil, false
	}
	return s.federationOr(w)
}

func (s *Server) peerView(peer settings.Peer) gen.Peer {
	view := gen.Peer{
		Id: peer.ID, InstanceId: peer.InstanceID, Name: peer.Name, ReportedName: peer.ReportedName, WorkFor: peer.WorkFor, SyncUsers: peer.SyncUsers, Url: peer.URL, State: gen.PeerState(peer.State),
		AcceptsChanges: peer.AcceptsChanges, IpMode: gen.PeerIPMode(peer.IPMode), ShareMetadata: peer.ShareMetadata,
		ShareFacts: peer.ShareFacts, FetchFiles: peer.FetchFiles, SyncWatch: peer.SyncWatch, FetchLimitKbps: peer.FetchLimitKbps,
	}
	status := s.federation.Status(peer.ID)
	view.Online, view.Incompatible, view.Refused, view.Reverse = status.Online, status.Incompatible, status.Refused, status.Reverse
	if status.Version != "" {
		view.Version = &status.Version
	}
	if status.Skew != 0 {
		seconds := int64(status.Skew.Seconds())
		view.ClockSkewSeconds = &seconds
	}
	view.SameAddress = gen.PeerSameAddressUnknown
	if status.SameAddress != "" {
		view.SameAddress = gen.PeerSameAddress(status.SameAddress)
	}
	return view
}

func (s *Server) writePeer(w http.ResponseWriter, status int, id int64) {
	peer, found := s.auth.Settings.Snapshot().Peer(id)
	if !found {
		s.notFound(w, "no such instance")
		return
	}
	writeJSON(w, s.logger, status, s.peerView(peer))
}

// peerError names a pairing refusal; anything else is what the other instance or the store did.
func (s *Server) peerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, settings.ErrNotFound):
		s.notFound(w, "no such instance")
	case errors.Is(err, instancelink.ErrSelf):
		writeProblem(w, s.logger, http.StatusConflict, TypePeerSelf, "Conflict", "that address is this instance")
	case errors.Is(err, instancelink.ErrKnown):
		writeProblem(w, s.logger, http.StatusConflict, TypePeerKnown, "Conflict", "that instance is already paired; approve or remove it first")
	case errors.Is(err, instancelink.ErrState):
		writeProblem(w, s.logger, http.StatusConflict, TypePeerState, "Conflict", "the pairing is not in a state for that")
	case errors.Is(err, instancelink.ErrTooMany):
		writeProblem(w, s.logger, http.StatusTooManyRequests, TypePeerBusy, "Too Many Requests", "too many pairing requests are waiting")
	case errors.Is(err, instancelink.ErrRefused):
		writeProblem(w, s.logger, http.StatusBadGateway, TypePeerRefused, "Bad Gateway", "the other instance refused the key")
	case errors.Is(err, instancelink.ErrIncompatible):
		writeProblem(w, s.logger, http.StatusBadGateway, TypePeerIncompatible, "Bad Gateway", "the other instance speaks another protocol version")
	default:
		writeProblem(w, s.logger, http.StatusBadGateway, TypePeerUnreachable, "Bad Gateway", "the other instance could not be reached")
		s.logger.Info("pairing call failed", "error", err)
	}
}

// ListPeers is the paired instances. Administrator only.
func (s *Server) ListPeers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.peerAccess(w, r); !ok {
		return
	}
	held, err := s.federation.HeldRemovals(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := []gen.Peer{}
	links := s.auth.Settings.Snapshot().PeerLibraries()
	for _, peer := range s.auth.Settings.Snapshot().Peers() {
		view := s.peerView(peer)
		view.HeldRemovals = heldViews(peer.ID, held, links)
		counters, err := s.federation.Counters(r.Context(), peer.ID)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		view.MetadataAnswered, view.FactsAnswered = &counters.MetadataAnswered, &counters.FactsAnswered
		view.FilesFetched, view.BytesFetched = &counters.FilesFetched, &counters.BytesFetched
		views = append(views, view)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// AddPeer offers a pairing to another instance. Administrator only.
func (s *Server) AddPeer(w http.ResponseWriter, r *http.Request) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return
	}
	var body gen.PeerAdd
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with url and key") {
		return
	}
	address, key := strings.TrimSpace(body.Url), strings.TrimSpace(body.Key)
	if address == "" || key == "" {
		s.badRequest(w, "url and key are required")
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	ownURL := ""
	if body.OwnUrl != nil {
		ownURL = strings.TrimSpace(*body.OwnUrl)
	}
	peer, err := federation.Add(r.Context(), address, secrets.Secret(key), ownURL, access.UserID())
	if err != nil {
		s.peerError(w, err)
		return
	}
	s.writePeer(w, http.StatusCreated, peer.ID)
}

// ApprovePeer accepts an offered pairing. Administrator only.
func (s *Server) ApprovePeer(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return
	}
	if err := federation.Approve(r.Context(), id); err != nil {
		s.peerError(w, err)
		return
	}
	s.writePeer(w, http.StatusOK, id)
}

// EnablePeer uses a disabled pairing again. Administrator only.
func (s *Server) EnablePeer(w http.ResponseWriter, r *http.Request, id int64) {
	s.setPeerEnabled(w, r, id, true)
}

// DisablePeer stops using a pairing. Administrator only.
func (s *Server) DisablePeer(w http.ResponseWriter, r *http.Request, id int64) {
	s.setPeerEnabled(w, r, id, false)
}

func (s *Server) setPeerEnabled(w http.ResponseWriter, r *http.Request, id int64, enabled bool) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return
	}
	if err := federation.SetEnabled(r.Context(), id, enabled); err != nil {
		s.peerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RemovePeer declines or ends a pairing. Administrator only.
func (s *Server) RemovePeer(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return
	}
	if err := federation.Remove(r.Context(), id); err != nil {
		s.peerError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UpdatePeer changes what is shared with a paired instance. Administrator only.
func (s *Server) UpdatePeer(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.peerAccess(w, r); !ok {
		return
	}
	var body gen.PeerChange
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object") {
		return
	}
	peer, found := s.auth.Settings.Snapshot().Peer(id)
	if !found {
		s.notFound(w, "no such instance")
		return
	}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		if len([]rune(name)) > maxInstanceName {
			s.badRequest(w, "name is at most 80 characters")
			return
		}
		peer.LocalName = name
	}
	if body.Url != nil {
		peer.URL = strings.TrimSpace(*body.Url)
	}
	if body.IpMode != nil {
		switch mode := settings.PeerIPMode(*body.IpMode); mode {
		case settings.PeerIPAuto, settings.PeerIPSame, settings.PeerIPDifferent:
			peer.IPMode = mode
		default:
			s.badRequest(w, "ip_mode is auto, same or different")
			return
		}
	}
	for _, change := range []struct {
		to   *bool
		from *bool
	}{{&peer.ShareMetadata, body.ShareMetadata}, {&peer.ShareFacts, body.ShareFacts}, {&peer.FetchFiles, body.FetchFiles}, {&peer.SyncWatch, body.SyncWatch}, {&peer.WorkFor, body.WorkFor}, {&peer.SyncUsers, body.SyncUsers}} {
		if change.from != nil {
			*change.to = *change.from
		}
	}
	if body.FetchLimitKbps != nil {
		if *body.FetchLimitKbps < 0 {
			s.badRequest(w, "fetch_limit_kbps is 0 or more")
			return
		}
		peer.FetchLimitKbps = *body.FetchLimitKbps
	}
	if err := s.auth.Settings.SetPeerOptions(r.Context(), peer); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.federation != nil {
		s.federation.Reshare(r.Context())
	}
	s.writePeer(w, http.StatusOK, id)
}
