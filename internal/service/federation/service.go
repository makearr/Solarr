// Package federation pairs this instance with others and carries its calls to them. Every change to an instance is made by
// that instance pulling: a peer only ever serves and hints.
package federation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/boundedio"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// The refusals, as the API names them.
var (
	ErrSelf    = instancelink.ErrSelf
	ErrKnown   = instancelink.ErrKnown
	ErrState   = instancelink.ErrState
	ErrOffline = instancelink.ErrOffline
	ErrTooMany = instancelink.ErrTooMany
)

// maxOffered bounds the pairing requests nobody has answered.
const maxOffered = 20

// Remote is what this instance asks of one other; *instancelink.Client is it.
type Remote interface {
	Hello(ctx context.Context) (gen.FederationHello, error)
	Offer(ctx context.Context, offer gen.FederationOffer) (bool, error)
	Accepted(ctx context.Context) error
	LinkPoll(ctx context.Context) ([]instancelink.Request, error)
	LinkAnswer(ctx context.Context, id string, status int, header http.Header, body io.Reader) error
	Libraries(ctx context.Context) ([]gen.FederationLibrary, error)
	LibrarySample(ctx context.Context, libraryID int64) ([]map[string]string, error)
	Metadata(ctx context.Context, kind, externalID string) (instancelink.CachedAnswer, bool, error)
	Answers(ctx context.Context, after instancelink.AnswerPlace) ([]instancelink.KeptAnswer, error)
	Picture(ctx context.Context, address string) ([]byte, bool, error)
	Facts(ctx context.Context, keys []instancelink.FileKey) ([]instancelink.FileFact, error)
	Preview(ctx context.Context, mediaObjectID int64, kind string) ([]byte, string, bool, error)
	Have(ctx context.Context, items []instancelink.Item) ([]instancelink.Having, error)
	File(ctx context.Context, mediaObjectID, from int64) (instancelink.Incoming, error)
	Changes(ctx context.Context, libraryID, after int64) ([]instancelink.ChangedWork, error)
	Works(ctx context.Context, libraryID int64, ids []int64) ([]instancelink.Work, error)
	Followed(ctx context.Context, libraryID int64) ([]instancelink.Followed, error)
	Removals(ctx context.Context, libraryID, after int64) ([]instancelink.Removal, error)
	Accounts(ctx context.Context) ([]instancelink.Account, error)
	Digest(ctx context.Context, mediaObjectID int64) (int64, string, error)
	SeesBeside(ctx context.Context, mediaObjectID int64, proof pathmatch.Proof) (bool, error)
	SharedAccounts(ctx context.Context) ([]instancelink.SharedAccount, error)
	Watched(ctx context.Context, libraryID, since, after int64) (instancelink.WatchPage, error)
	Notify(ctx context.Context, libraryID int64) error
	Export(ctx context.Context) (string, error)
	Secrets(ctx context.Context, confirmPlain bool) (instancelink.SecretSet, error)
}

// Dialing is one way to reach a peer.
type Dialing struct {
	BaseURL string
	Key     secrets.Secret
	// Transport is the reverse link; nil connects to BaseURL.
	Transport http.RoundTripper
	Timeout   time.Duration
}

// Config is what a Service needs.
type Config struct {
	Settings *settings.Cache
	Clock    clock.Clock
	Logger   *slog.Logger
	// Name is this instance's name as others see it.
	Name func() string
	Dial func(Dialing) (Remote, error)
	// NewKey mints an API key: its text and the hash that is stored.
	NewKey func() (secrets.Secret, string, error)
	// Changed is told when what a peer's row shows has changed.
	Changed func(peerID int64)
	// Returned runs when a peer starts answering, the first time since the start included.
	Returned func(peerID int64)
	// Forget drops what the library keeps about a removed peer.
	Forget func(ctx context.Context, peerID int64) error
	// Providers, CanDownload and PublicIP are what this instance says of itself; Divide applies the split of its paces.
	Providers   func() []string
	CanDownload func(context.Context) bool
	PublicIP    func(context.Context) string
	Divide      func(map[string]int)
	// Kept pages the cached answers for a peer, and Keep stores a page taken from one; optional.
	Kept func(ctx context.Context, after instancelink.AnswerPlace) ([]instancelink.KeptAnswer, error)
	Keep func(ctx context.Context, page []instancelink.KeptAnswer) error
	// KeptPicture reads the picture cache for a peer's question; optional.
	KeptPicture func(ctx context.Context, address string) ([]byte, bool)
	// Answers reads the metadata cache for a peer's question.
	Answers func(ctx context.Context, kind, externalID string) (instancelink.CachedAnswer, bool)
	// ForgetWatch drops what was taken over of a peer's watch state, when who is who changes.
	ForgetWatch func(ctx context.Context, peerID int64) error
	// Notified is told when a peer says one of its libraries changed.
	Notified func(peerID int64)
	// Work runs this machine as a worker node for one peer until ctx ends; optional.
	Work func(ctx context.Context, peerID int64, baseURL string, key secrets.Secret)
	// Catalog is the library database as pairing needs it; FS and Hash look a peer's files up here.
	Catalog Catalog
	FS      fsx.FS
	Hash    pathmatch.Hasher
	// Prove writes a proof into a root folder, nil where this instance may not write there.
	Prove func(settings.RootFolder) *pathmatch.Proof
}

// Service is this instance's side of every pairing.
type Service struct {
	config Config

	mu    sync.Mutex
	peers map[int64]*peerState
	// ownIP and parts are the last split of the provider paces.
	ownIP string
	parts map[string]int
	// detected is what was last found of each peer's libraries, gone at a restart.
	detected map[int64]instancelink.Detection
	// fetching counts the provider requests in flight by key, and borrowed what peers answered of this instance's questions.
	fetching map[string]int
	claimed  claims
	// started stands in for the last answer of a peer not heard from since.
	started time.Time
	reports syncReports
	// paces holds each peer's transfers to its speed limit.
	paces    map[int64]*boundedio.Pace
	borrowed map[int64]Borrowing
	clients  map[clientKey]Remote
}

// New builds it.
func New(config Config) *Service {
	if config.Logger == nil {
		config.Logger = slog.New(slog.DiscardHandler)
	}
	if config.Returned == nil {
		config.Returned = func(int64) {}
	}
	if config.Changed == nil {
		config.Changed = func(int64) {}
	}
	return &Service{config: config, peers: map[int64]*peerState{}, clients: map[clientKey]Remote{}, detected: map[int64]instancelink.Detection{},
		fetching: map[string]int{}, borrowed: map[int64]Borrowing{}, started: now(config.Clock)}
}

func (s *Service) snapshot() *settings.Snapshot { return s.config.Settings.Snapshot() }

// Offer stores another instance's request and answers whether it is approved. keyID is the key it came in with.
func (s *Service) Offer(ctx context.Context, offer instancelink.OfferedPairing, keyID int64) (bool, error) {
	if offer.InstanceID == s.snapshot().InstanceID() {
		return false, ErrSelf
	}
	state := settings.PeerOffered
	known, found := s.snapshot().PeerByInstance(offer.InstanceID)
	switch {
	case found && (known.State == settings.PeerActive || known.State == settings.PeerDisabled):
		// Another key cannot redirect a pairing to another address.
		if known.InboundKeyID != keyID {
			return false, ErrKnown
		}
		state = known.State
	case !found:
		waiting := 0
		for _, peer := range s.snapshot().Peers() {
			if peer.State == settings.PeerOffered {
				waiting++
			}
		}
		if waiting >= maxOffered {
			return false, ErrTooMany
		}
	}
	// An offer repeated after a restart carries no address; the one first given still holds.
	if offer.URL == "" && found {
		offer.URL = known.URL
	}
	saved, err := s.config.Settings.SavePeer(ctx, s.config.Clock, settings.NewPeer{
		InstanceID: offer.InstanceID, Name: offer.Name, URL: offer.URL, Key: offer.Key, InboundKeyID: keyID,
		State: state, AcceptsChanges: true,
	})
	if err != nil {
		return false, err
	}
	s.config.Changed(saved.ID)
	return state == settings.PeerActive, nil
}

// Accepted turns a pairing this instance offered into an active one.
func (s *Service) Accepted(ctx context.Context, instanceID string, keyID int64) error {
	peer, found := s.snapshot().PeerByInstance(instanceID)
	if !found || peer.InboundKeyID != keyID || peer.State != settings.PeerWaiting && peer.State != settings.PeerActive {
		return ErrState
	}
	return s.setState(ctx, peer.ID, settings.PeerActive)
}

func (s *Service) setState(ctx context.Context, id int64, state settings.PeerState) error {
	if err := s.config.Settings.SetPeerState(ctx, id, state); err != nil {
		return err
	}
	s.config.Changed(id)
	return nil
}

// Add offers a pairing to the instance at address, using its key. ownURL is where it reaches this one, empty when it
// cannot; keyOwner owns the key made for it, and so decides what it sees.
func (s *Service) Add(ctx context.Context, address string, key secrets.Secret, ownURL string, keyOwner int64) (settings.Peer, error) {
	remote, err := s.config.Dial(Dialing{BaseURL: address, Key: key, Timeout: s.snapshot().PeerTimeout()})
	if err != nil {
		return settings.Peer{}, err
	}
	hello, err := remote.Hello(ctx)
	if err != nil {
		return settings.Peer{}, err
	}
	if hello.Id == s.snapshot().InstanceID() {
		return settings.Peer{}, ErrSelf
	}
	if _, found := s.snapshot().PeerByInstance(hello.Id); found {
		return settings.Peer{}, ErrKnown
	}
	plaintext, hash, err := s.config.NewKey()
	if err != nil {
		return settings.Peer{}, err
	}
	inbound, err := s.config.Settings.CreateAPIKey(ctx, s.config.Clock, settings.NewAPIKey{
		UserID: keyOwner, Name: "Instance " + hello.Name, Hash: hash, Key: plaintext, Purpose: settings.KeyFederation,
	})
	if err != nil {
		return settings.Peer{}, err
	}
	// Stored before the offer goes out, so the other side's answer finds it.
	saved, err := s.config.Settings.SavePeer(ctx, s.config.Clock, settings.NewPeer{
		InstanceID: hello.Id, Name: hello.Name, URL: address, Key: key, InboundKeyID: inbound.ID,
		State: settings.PeerWaiting, AcceptsChanges: hello.AcceptChanges,
	})
	if err != nil {
		return settings.Peer{}, errors.Join(err, s.config.Settings.DeleteAPIKey(ctx, keyOwner, inbound.ID))
	}
	accepted, err := remote.Offer(ctx, s.offer(plaintext, ownURL))
	if err != nil {
		return settings.Peer{}, errors.Join(err, s.config.Settings.DeletePeer(ctx, saved.ID), s.config.Settings.DeleteAPIKey(ctx, keyOwner, inbound.ID))
	}
	s.mu.Lock()
	s.stateLocked(saved.ID).ownURL = ownURL
	s.mu.Unlock()
	if accepted {
		if err := s.setState(ctx, saved.ID, settings.PeerActive); err != nil {
			return settings.Peer{}, err
		}
	}
	s.record(saved.ID, &hello, nil)
	saved, _ = s.snapshot().Peer(saved.ID)
	return saved, nil
}

func (s *Service) offer(key secrets.Secret, ownURL string) gen.FederationOffer {
	offer := gen.FederationOffer{Key: key.Reveal()}
	offer.Instance.Id, offer.Instance.Name, offer.Instance.Url = s.snapshot().InstanceID(), s.config.Name(), ownURL
	return offer
}

// Approve accepts an offered pairing and tells the other side where it can be reached.
func (s *Service) Approve(ctx context.Context, id int64) error {
	peer, found := s.snapshot().Peer(id)
	if !found {
		return fmt.Errorf("%w: peer %d", settings.ErrNotFound, id)
	}
	if peer.State != settings.PeerOffered {
		return ErrState
	}
	if err := s.setState(ctx, id, settings.PeerActive); err != nil {
		return err
	}
	// One that cannot be reached asks again itself and finds out then.
	if peer.URL != "" {
		peer.State = settings.PeerActive
		if remote, err := s.remote(peer, false, s.snapshot().PeerTimeout()); err == nil {
			if err := remote.Accepted(ctx); err != nil {
				s.config.Logger.Info("the paired instance was not told of the approval; it asks again", slog.String("instance", peer.Name), slog.Any("error", err))
			} else {
				// It reads as online and can be asked at once, not only after the next round of greetings.
				s.greet(ctx, peer)
			}
		}
	}
	return nil
}

// SetEnabled stops or resumes using a pairing.
func (s *Service) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	defer s.Reshare(ctx)
	peer, found := s.snapshot().Peer(id)
	if !found {
		return fmt.Errorf("%w: peer %d", settings.ErrNotFound, id)
	}
	switch {
	case enabled && peer.State == settings.PeerDisabled:
		if err := s.setState(ctx, id, settings.PeerActive); err != nil {
			return err
		}
		peer.State = settings.PeerActive
		s.greet(ctx, peer)
		return nil
	case !enabled && peer.State == settings.PeerActive:
		s.drop(id)
		return s.setState(ctx, id, settings.PeerDisabled)
	case enabled && peer.State == settings.PeerActive, !enabled && peer.State == settings.PeerDisabled:
		return nil
	}
	return ErrState
}

// Remove ends a pairing: what the library keeps about it first, then the row, then the key made for it alone.
func (s *Service) Remove(ctx context.Context, id int64) error {
	defer s.Reshare(ctx)
	peer, found := s.snapshot().Peer(id)
	if !found {
		return fmt.Errorf("%w: peer %d", settings.ErrNotFound, id)
	}
	if s.config.Forget != nil {
		if err := s.config.Forget(ctx, id); err != nil {
			return err
		}
	}
	if err := s.config.Settings.DeletePeer(ctx, id); err != nil {
		return err
	}
	s.drop(id)
	s.config.Changed(id)
	if peer.InboundKeyID == 0 {
		return nil
	}
	// A full key is the user's own and may serve other things; only one limited to pairing goes with the pairing.
	owner, purpose, _, err := s.config.Settings.InboundKey(ctx, peer.InboundKeyID)
	if err != nil || purpose != settings.KeyFederation {
		return nil //nolint:nilerr // a key already gone needs no revoking
	}
	others, err := s.config.Settings.PeersUsingKey(ctx, peer.InboundKeyID)
	if err != nil || others > 0 {
		return err
	}
	return s.config.Settings.DeleteAPIKey(ctx, owner, peer.InboundKeyID)
}

// PeerFor is the active pairing a call comes from: the key it presented and the instance it names.
func (s *Service) PeerFor(keyID int64, instanceID string) (settings.Peer, bool) {
	peer, found := s.snapshot().PeerByInstance(instanceID)
	if !found || keyID == 0 || peer.InboundKeyID != keyID || peer.State != settings.PeerActive {
		return settings.Peer{}, false
	}
	return peer, true
}

// now is the zero time where a test wires no clock.
func now(c clock.Clock) time.Time {
	if c == nil {
		return time.Time{}
	}
	return c.Now()
}
