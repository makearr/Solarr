package settings

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// PeerState is where a pairing stands.
type PeerState string

const (
	// PeerOffered asked to pair with this instance and waits for an administrator here.
	PeerOffered PeerState = "offered"
	// PeerWaiting was added here and waits for an administrator there.
	PeerWaiting PeerState = "waiting"
	// PeerActive is paired on both sides.
	PeerActive PeerState = "active"
	// PeerDisabled was switched off here.
	PeerDisabled PeerState = "disabled"
)

// PeerIPMode says whether a peer leaves through this instance's public address.
type PeerIPMode string

// Whether the peer shares the address is worked out, or set by a person.
const (
	PeerIPAuto      PeerIPMode = "auto"
	PeerIPSame      PeerIPMode = "same"
	PeerIPDifferent PeerIPMode = "different"
)

// Peer is one paired instance; its key stays sealed until PeerKey asks.
type Peer struct {
	// Name is LocalName where one was given here, else ReportedName.
	ReportedName string
	LocalName    string
	// AnswersCursor is where the exchange of cached answers with it has come to.
	AnswersCursor    string
	ID               int64
	InstanceID, Name string
	// URL is empty for a peer that cannot be connected to.
	URL            string
	HasKey         bool
	InboundKeyID   int64
	State          PeerState
	AcceptsChanges bool
	IPMode         PeerIPMode
	ShareMetadata  bool
	ShareFacts     bool
	FetchFiles     bool
	SyncWatch      bool
	// FetchLimitKbps bounds what is fetched from this peer; 0 is no limit.
	FetchLimitKbps int
	// WorkFor runs this machine as a worker node for the peer.
	WorkFor bool
	// SyncUsers takes accounts over with the peer, which has to have it on too.
	SyncUsers bool
	CreatedAt time.Time

	sealed []byte
}

// PeerDirection is which way a linked pair syncs, seen from here.
type PeerDirection string

// The four ways a linked pair can sync.
const (
	PeerDirectionOff   PeerDirection = "off"
	PeerDirectionPull  PeerDirection = "pull"
	PeerDirectionServe PeerDirection = "serve"
	PeerDirectionBoth  PeerDirection = "both"
)

// Pulls says whether this side takes the peer's changes.
func (d PeerDirection) Pulls() bool { return d == PeerDirectionPull || d == PeerDirectionBoth }

// Serves says whether the peer may take this side's changes.
func (d PeerDirection) Serves() bool { return d == PeerDirectionServe || d == PeerDirectionBoth }

// PeerFiles is which of a peer's files a pair takes.
type PeerFiles string

// No files, the ones wanted here, or all of them.
const (
	PeerFilesNone   PeerFiles = "none"
	PeerFilesWanted PeerFiles = "wanted"
	PeerFilesAll    PeerFiles = "all"
)

// PeerAcquire is which side of a pair searches for a wanted item.
type PeerAcquire string

// Either side, this one, or the peer searches.
const (
	PeerAcquireEither PeerAcquire = "either"
	PeerAcquireMe     PeerAcquire = "me"
	PeerAcquirePeer   PeerAcquire = "peer"
)

// PeerLibrary is one library here linked to one of a peer's.
type PeerLibrary struct {
	PeerID, CategoryID, PeerCategoryID int64
	PeerName                           string
	Direction                          PeerDirection
	Files                              PeerFiles
	SyncRemovals                       bool
	Acquire                            PeerAcquire
	SyncWatch                          bool
	// SendNew asks the other side to fetch new files at once; AcceptNew lets its asking be followed here.
	SendNew, AcceptNew bool
	// KeepRemovals keeps what a person removes here from the other side.
	KeepRemovals bool
	// Cold keeps only the hot set of the library here; the rules below say what is hot.
	Cold                                              bool
	ColdNext, ColdNewDays, ColdWatchedDays, ColdLimit int
	// Cursor is the last change of the peer's library this side has taken.
	Cursor string
}

// PeerPathState says whether a peer's folder is this instance's too.
type PeerPathState string

// How a peer folder stands here.
const (
	PeerPathShared   PeerPathState = "shared"
	PeerPathUnique   PeerPathState = "unique"
	PeerPathUnknown  PeerPathState = "unknown"
	PeerPathDisabled PeerPathState = "disabled"
)

// PeerPathSource says who decided a folder's mapping.
type PeerPathSource string

// Detection decided a folder, or a person.
const (
	PeerPathAuto   PeerPathSource = "auto"
	PeerPathManual PeerPathSource = "manual"
)

// PeerPath is one root folder of a peer.
type PeerPath struct {
	PeerID, PeerRootID  int64
	PeerPath, LocalPath string
	Source              PeerPathSource
	State               PeerPathState
	CheckedAt           time.Time
	// Confirmed says a proof showed it is the very same folder.
	Confirmed bool
}

// PeerUser maps a peer's account to one here; UserID 0 is nobody.
type PeerUser struct {
	PeerID, PeerUserID int64
	PeerUsername       string
	UserID             int64
}

// Peers returns every paired instance, ordered by name.
func (s *Snapshot) Peers() []Peer { return s.peers }

// Peer looks up one by id.
func (s *Snapshot) Peer(id int64) (Peer, bool) {
	index := slices.IndexFunc(s.peers, func(peer Peer) bool { return peer.ID == id })
	if index < 0 {
		return Peer{}, false
	}
	return s.peers[index], true
}

// PeerByInstance looks up one by its instance id.
func (s *Snapshot) PeerByInstance(instanceID string) (Peer, bool) {
	index := slices.IndexFunc(s.peers, func(peer Peer) bool { return peer.InstanceID == instanceID })
	if index < 0 {
		return Peer{}, false
	}
	return s.peers[index], true
}

// PeerLibraries returns every linked pair.
func (s *Snapshot) PeerLibraries() []PeerLibrary { return s.peerLibraries }

func (c *Cache) loadPeers(ctx context.Context, snapshot *Snapshot) error {
	rows, err := c.queries.ListPeers(ctx)
	if err != nil {
		return fmt.Errorf("settings: list peers: %w", err)
	}
	for _, row := range rows {
		snapshot.peers = append(snapshot.peers, peerFromRow(row))
	}
	linked, err := c.queries.ListPeerLibraries(ctx)
	if err != nil {
		return fmt.Errorf("settings: list peer libraries: %w", err)
	}
	for _, row := range linked {
		snapshot.peerLibraries = append(snapshot.peerLibraries, PeerLibrary{
			PeerID: row.PeerID, CategoryID: row.CategoryID, PeerCategoryID: row.PeerCategoryID, PeerName: row.PeerName,
			Direction: PeerDirection(row.Direction), Files: PeerFiles(row.Files), SyncRemovals: row.SyncRemovals != 0,
			Acquire: PeerAcquire(row.Acquire), SyncWatch: row.SyncWatch != 0, Cursor: row.Cursor,
			SendNew: row.SendNew != 0, AcceptNew: row.AcceptNew != 0, KeepRemovals: row.KeepRemovals != 0,
			Cold: row.Cold != 0, ColdNext: int(row.ColdNext), ColdNewDays: int(row.ColdNewDays), ColdWatchedDays: int(row.ColdWatchedDays), ColdLimit: int(row.ColdLimitGb),
		})
	}
	return nil
}

func peerFromRow(row settingsdb.Peer) Peer {
	return Peer{
		ID: row.ID, InstanceID: row.InstanceID, Name: cmp.Or(row.LocalName, row.Name), ReportedName: row.Name, LocalName: row.LocalName, AnswersCursor: row.AnswersCursor, URL: row.Url, HasKey: len(row.KeySealed) > 0,
		InboundKeyID: row.InboundKeyID.Int64, State: PeerState(row.State), AcceptsChanges: row.AcceptsChanges != 0,
		IPMode: PeerIPMode(row.IpMode), ShareMetadata: row.ShareMetadata != 0, ShareFacts: row.ShareFacts != 0,
		FetchFiles: row.FetchFiles != 0, SyncWatch: row.SyncWatch != 0, FetchLimitKbps: int(row.FetchLimitKbps),
		WorkFor: row.WorkFor != 0, SyncUsers: row.SyncUsers != 0, CreatedAt: time.Unix(row.CreatedAt, 0).UTC(), sealed: row.KeySealed,
	}
}

// PeerKey opens the key this instance presents to the peer.
func (c *Cache) PeerKey(id int64) (secrets.Secret, error) {
	peer, found := c.Snapshot().Peer(id)
	if !found || len(peer.sealed) == 0 {
		return "", fmt.Errorf("%w: key of peer %d", ErrNotFound, id)
	}
	if c.cipher == nil {
		return "", ErrSecretsUnavailable
	}
	opened, err := c.cipher.Open(peer.sealed)
	if err != nil {
		return "", fmt.Errorf("settings: open the key of peer %d: %w", id, err)
	}
	return opened, nil
}

// NewPeer is a pairing to store, or the new state of one already known by its instance id.
type NewPeer struct {
	InstanceID, Name, URL string
	Key                   secrets.Secret
	InboundKeyID          int64
	State                 PeerState
	AcceptsChanges        bool
}

// SavePeer stores a pairing. The key is sealed, and storing one without a cipher is refused.
func (c *Cache) SavePeer(ctx context.Context, cl clock.Clock, peer NewPeer) (Peer, error) {
	if c.cipher == nil {
		return Peer{}, ErrSecretsUnavailable
	}
	sealed, err := c.cipher.Seal(peer.Key)
	if err != nil {
		return Peer{}, fmt.Errorf("settings: seal the key of peer %q: %w", peer.Name, err)
	}
	var saved settingsdb.Peer
	err = c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		saved, err = queries.UpsertPeer(ctx, settingsdb.UpsertPeerParams{
			InstanceID: peer.InstanceID, Name: peer.Name, Url: peer.URL, KeySealed: sealed,
			InboundKeyID: sql.NullInt64{Int64: peer.InboundKeyID, Valid: peer.InboundKeyID != 0},
			State:        string(peer.State), AcceptsChanges: boolToInt(peer.AcceptsChanges), CreatedAt: cl.Now().Unix(),
		})
		return err
	})
	if err != nil {
		return Peer{}, fmt.Errorf("settings: save peer %q: %w", peer.Name, err)
	}
	return peerFromRow(saved), nil
}

// SetPeerState moves a pairing on.
func (c *Cache) SetPeerState(ctx context.Context, id int64, state PeerState) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerState(ctx, settingsdb.SetPeerStateParams{State: string(state), ID: id})
	})
	if err != nil {
		return fmt.Errorf("settings: set the state of peer %d: %w", id, err)
	}
	return nil
}

// SetPeerHello keeps what the peer last said of itself; what a peer says is no settings change worth a backup.
func (c *Cache) SetPeerHello(ctx context.Context, id int64, name string, acceptsChanges bool) error {
	peer, found := c.Snapshot().Peer(id)
	if !found || (peer.ReportedName == name && peer.AcceptsChanges == acceptsChanges) {
		return nil
	}
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerHello(ctx, settingsdb.SetPeerHelloParams{Name: name, AcceptsChanges: boolToInt(acceptsChanges), ID: id})
	})
	if err != nil {
		return fmt.Errorf("settings: keep the hello of peer %d: %w", id, err)
	}
	return nil
}

// SetPeerAnswersCursor keeps where the exchange of cached answers came to; no settings change worth a backup.
func (c *Cache) SetPeerAnswersCursor(ctx context.Context, id int64, cursor string) error {
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerAnswersCursor(ctx, settingsdb.SetPeerAnswersCursorParams{AnswersCursor: cursor, ID: id})
	})
	if err != nil {
		return fmt.Errorf("settings: keep the answers cursor of peer %d: %w", id, err)
	}
	return nil
}

// SetPeerOptions saves what an administrator chose for a pairing.
func (c *Cache) SetPeerOptions(ctx context.Context, peer Peer) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdatePeerOptions(ctx, settingsdb.UpdatePeerOptionsParams{
			Url: peer.URL, IpMode: string(peer.IPMode), ShareMetadata: boolToInt(peer.ShareMetadata),
			ShareFacts: boolToInt(peer.ShareFacts), FetchFiles: boolToInt(peer.FetchFiles),
			SyncWatch: boolToInt(peer.SyncWatch), FetchLimitKbps: int64(peer.FetchLimitKbps), LocalName: peer.LocalName,
			WorkFor: boolToInt(peer.WorkFor), SyncUsers: boolToInt(peer.SyncUsers), ID: peer.ID,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: update peer %d: %w", peer.ID, err)
	}
	return nil
}

// DeletePeer removes a pairing; its folders, links and users go with the row.
func (c *Cache) DeletePeer(ctx context.Context, id int64) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeletePeer(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("settings: delete peer %d: %w", id, err)
	}
	return nil
}

// PeersUsingKey counts the pairings a key lets in.
func (c *Cache) PeersUsingKey(ctx context.Context, keyID int64) (int64, error) {
	count, err := c.queries.CountPeersOfKey(ctx, sql.NullInt64{Int64: keyID, Valid: true})
	if err != nil {
		return 0, fmt.Errorf("settings: count peers of key %d: %w", keyID, err)
	}
	return count, nil
}

// PeerPaths returns a peer's root folders.
func (c *Cache) PeerPaths(ctx context.Context, peerID int64) ([]PeerPath, error) {
	rows, err := c.queries.ListPeerPaths(ctx, peerID)
	if err != nil {
		return nil, fmt.Errorf("settings: list paths of peer %d: %w", peerID, err)
	}
	paths := make([]PeerPath, 0, len(rows))
	for _, row := range rows {
		paths = append(paths, PeerPath{
			PeerID: row.PeerID, PeerRootID: row.PeerRootID, PeerPath: row.PeerPath, LocalPath: row.LocalPath.String,
			Source: PeerPathSource(row.Source), State: PeerPathState(row.State), CheckedAt: unixOrZero(row.CheckedAt), Confirmed: row.Confirmed != 0,
		})
	}
	return paths, nil
}

// ConfirmPeerPath records whether a folder a person mapped is proven to be the same one.
func (c *Cache) ConfirmPeerPath(ctx context.Context, peerID, rootID int64, confirmed bool) error {
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.ConfirmPeerPath(ctx, settingsdb.ConfirmPeerPathParams{Confirmed: boolToInt(confirmed), PeerID: peerID, PeerRootID: rootID})
	})
	if err != nil {
		return fmt.Errorf("settings: confirm a folder of peer %d: %w", peerID, err)
	}
	return nil
}

// SetPeerPath stores one folder's mapping. An automatic finding never replaces a person's (G10).
func (c *Cache) SetPeerPath(ctx context.Context, path PeerPath) error {
	if path.Source == PeerPathAuto {
		known, err := c.PeerPaths(ctx, path.PeerID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(known, func(one PeerPath) bool {
			return one.PeerRootID == path.PeerRootID && one.Source == PeerPathManual
		}) {
			return nil
		}
	}
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerPath(ctx, settingsdb.SetPeerPathParams{
			PeerID: path.PeerID, PeerRootID: path.PeerRootID, PeerPath: path.PeerPath,
			LocalPath: sql.NullString{String: path.LocalPath, Valid: path.LocalPath != ""},
			Source:    string(path.Source), State: string(path.State), CheckedAt: unixOrNull(path.CheckedAt), Confirmed: boolToInt(path.Confirmed),
		})
	})
	if err != nil {
		return fmt.Errorf("settings: map a folder of peer %d: %w", path.PeerID, err)
	}
	return nil
}

// ForgetPeerPath drops a folder's mapping, so detection decides it again.
func (c *Cache) ForgetPeerPath(ctx context.Context, peerID, peerRootID int64) error {
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeletePeerPath(ctx, settingsdb.DeletePeerPathParams{PeerID: peerID, PeerRootID: peerRootID})
	})
	if err != nil {
		return fmt.Errorf("settings: forget a folder of peer %d: %w", peerID, err)
	}
	return nil
}

// ErrNoSuchLibrary reports a link naming a library this instance does not have.
var ErrNoSuchLibrary = errors.New("settings: no such library")

// SetPeerLibrary links a library to a peer's, keeping the cursor of a link already there.
func (c *Cache) SetPeerLibrary(ctx context.Context, link PeerLibrary) error {
	if _, found := c.Snapshot().Category(link.CategoryID); !found {
		return fmt.Errorf("%w: %d", ErrNoSuchLibrary, link.CategoryID)
	}
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerLibrary(ctx, settingsdb.SetPeerLibraryParams{
			PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID, PeerName: link.PeerName,
			Direction: string(link.Direction), Files: string(link.Files), SyncRemovals: boolToInt(link.SyncRemovals),
			Acquire: string(link.Acquire), SyncWatch: boolToInt(link.SyncWatch),
			SendNew: boolToInt(link.SendNew), AcceptNew: boolToInt(link.AcceptNew), KeepRemovals: boolToInt(link.KeepRemovals),
			Cold: boolToInt(link.Cold), ColdNext: int64(link.ColdNext), ColdNewDays: int64(link.ColdNewDays),
			ColdWatchedDays: int64(link.ColdWatchedDays), ColdLimitGb: int64(link.ColdLimit),
		})
	})
	if err != nil {
		return fmt.Errorf("settings: link library %d: %w", link.CategoryID, err)
	}
	return nil
}

// SetPeerCursor keeps how far a pair has been pulled; it moves with the library, so no backup.
func (c *Cache) SetPeerCursor(ctx context.Context, link PeerLibrary, cursor string) error {
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerLibraryCursor(ctx, settingsdb.SetPeerLibraryCursorParams{
			Cursor: cursor, PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: move the cursor of peer %d: %w", link.PeerID, err)
	}
	return nil
}

// DeletePeerLibrary unlinks a pair.
func (c *Cache) DeletePeerLibrary(ctx context.Context, peerID, categoryID, peerCategoryID int64) error {
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeletePeerLibrary(ctx, settingsdb.DeletePeerLibraryParams{
			PeerID: peerID, CategoryID: categoryID, PeerCategoryID: peerCategoryID,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: unlink library %d: %w", categoryID, err)
	}
	return nil
}

// PeerUsers returns a peer's accounts and whom each stands for here.
func (c *Cache) PeerUsers(ctx context.Context, peerID int64) ([]PeerUser, error) {
	rows, err := c.queries.ListPeerUsers(ctx, peerID)
	if err != nil {
		return nil, fmt.Errorf("settings: list users of peer %d: %w", peerID, err)
	}
	users := make([]PeerUser, 0, len(rows))
	for _, row := range rows {
		users = append(users, PeerUser{PeerID: row.PeerID, PeerUserID: row.PeerUserID, PeerUsername: row.PeerUsername, UserID: row.UserID.Int64})
	}
	return users, nil
}

// SetPeerUser stores one account's mapping.
func (c *Cache) SetPeerUser(ctx context.Context, user PeerUser) error {
	err := c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetPeerUser(ctx, settingsdb.SetPeerUserParams{
			PeerID: user.PeerID, PeerUserID: user.PeerUserID, PeerUsername: user.PeerUsername,
			UserID: sql.NullInt64{Int64: user.UserID, Valid: user.UserID != 0},
		})
	})
	if err != nil {
		return fmt.Errorf("settings: map a user of peer %d: %w", user.PeerID, err)
	}
	return nil
}

// InboundKey is a key a peer presents here: whose it is, what it is limited to, and its text for running a call the
// reverse link fetched as that peer.
func (c *Cache) InboundKey(ctx context.Context, keyID int64) (owner int64, purpose KeyPurpose, key secrets.Secret, err error) {
	row, err := c.queries.GetSealedAPIKey(ctx, keyID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", "", fmt.Errorf("%w: api key %d", ErrNotFound, keyID)
	}
	if err != nil {
		return 0, "", "", fmt.Errorf("settings: read api key %d: %w", keyID, err)
	}
	if len(row.KeySealed) > 0 && c.cipher != nil {
		if key, err = c.cipher.Open(row.KeySealed); err != nil {
			return 0, "", "", fmt.Errorf("settings: open api key %d: %w", keyID, err)
		}
	}
	return row.UserID, KeyPurpose(row.Purpose), key, nil
}
