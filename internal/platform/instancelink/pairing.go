package instancelink

import (
	"errors"
	"time"

	"github.com/makearr/Solarr/internal/platform/pathmatch"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

var (
	// ErrSelf is pairing with this very instance.
	ErrSelf = errors.New("instancelink: that is this instance")
	// ErrKnown is an instance already paired under another key.
	ErrKnown = errors.New("instancelink: that instance is already paired")
	// ErrState is an action the pairing's state does not allow.
	ErrState = errors.New("instancelink: the pairing is not in a state for that")
	// ErrOffline is a peer that is not answering; callers take the way they would without it.
	ErrOffline = errors.New("instancelink: the instance is offline")
	// ErrTooMany is more unanswered offers than are kept.
	ErrTooMany = errors.New("instancelink: too many pairing requests are waiting")
)

// OfferedPairing is a pairing request as it arrived.
type OfferedPairing struct {
	InstanceID, Name, URL string
	Key                   secrets.Secret
}

// Member is an instance as far as a provider can tell it apart: the address it calls from and what it asks.
type Member struct {
	IP        string
	Providers []string
}

// PeerStatus is how a peer stands.
type PeerStatus struct {
	// SameAddress is "same" or "different" when both public addresses are known, else empty.
	SameAddress                            string
	Online, Incompatible, Refused, Reverse bool
	Version                                string
	// Skew is set when the clocks disagree by more than is tolerated.
	Skew time.Duration
}

// OwnLibrary is a library as this instance describes it to a paired one.
type OwnLibrary struct {
	ID        int64
	Name      string
	MediaType string
	WorkCount int64
	Roots     []pathmatch.RootSample
}

// Suggestion is a library here that looks like one of a peer's, and why.
type Suggestion struct {
	CategoryID int64
	Reasons    []string
}

// RemoteLibrary is one of a peer's libraries with what resembles it here.
type RemoteLibrary struct {
	ID          int64
	Name        string
	MediaType   string
	WorkCount   int64
	Suggestions []Suggestion
}

// Detection is what was last found of a peer's libraries.
type Detection struct {
	At        time.Time
	Libraries []RemoteLibrary
}

// CachedAnswer is a provider's answer as one instance passes it to another.
type CachedAnswer struct {
	Source    string
	Body      string
	FetchedAt time.Time
}

// ErrFetching says a peer is asking the provider for it right now.
var ErrFetching = errors.New("instancelink: the peer is fetching it")

// FileKey names a file by its content, the same at every instance that holds it.
type FileKey struct {
	Size      int64
	QuickHash string
}

// FileFact is what an instance computed of one file, with the version of each way of computing it.
type FileFact struct {
	FileKey
	MediaObjectID                         int64
	StashPhash                            *uint64
	Fingerprint                           []byte
	StashPhashVersion, FingerprintVersion int64
	PreviewVersion                        int64
	HasFrame, HasSheet                    bool
}

// Item is a wanted item as one instance asks another about it.
type Item struct {
	MediaType   string
	ExternalIDs map[string]string
	MediaRef    string
}

// HeldFile is a file of an item and the parts it holds.
type HeldFile struct {
	MediaObjectID int64
	FileKey
	// RootFolderID and RelPath are where the holder has it, so a shared folder is used instead of a transfer.
	RootFolderID int64
	RelPath      string
	Parts        []string
	AddedAt      int64
}

// Having is what an instance has of one item and is getting of it.
type Having struct {
	Files        []HeldFile
	GettingWhole bool
	GettingParts []string
}

// ChangedWork is a work of a library that changed, by the other instance's id for it.
type ChangedWork struct {
	ID, Seq int64
	// Send says the other side asks for its files to be fetched.
	Send bool
}

// Field is one stored value of a work as its source stated it.
type Field struct {
	Field, Provider string
	// Value is nil where the source said there is none.
	Value     *string
	FetchedAt int64
}

// Work is what one instance tells another of a work it holds.
type Work struct {
	ID          int64
	MediaType   string
	Title       string
	Year        int
	ExternalIDs map[string]string
	Monitored   bool
	// Files is how many files the library holds of it, FilesAt when the newest was attached.
	FilesAt int64
	Files   int
	Fields  []Field
	Tags    []string
	Parts   []Part
}

// Part is an episode or a track of a work: by its ids, else its place in the work.
type Part struct {
	// ID is this instance's own, 0 for a peer's part.
	ID          int64
	Ref         string
	ExternalIDs map[string]string
	Monitored   bool
}

// Followed is a person an instance follows, by their provider ids.
type Followed struct{ ExternalIDs map[string]string }

// Removal is a work a person removed on another instance, by its provider ids.
type Removal struct {
	Seq         int64
	ExternalIDs map[string]string
}

// HeldRemovals is a wave of a paired instance's removals waiting for a person.
type HeldRemovals struct {
	PeerID, CategoryID, PeerCategoryID, Works int64
}

// Account is a user of another instance.
type Account struct {
	ID   int64
	Name string
}

// SharedAccount is one account as user sync carries it; API keys never travel.
type SharedAccount struct {
	ID                       int64
	Name, Role, PasswordHash string
	// Access is by the sender's library id.
	Access map[int64]string
	MaxAge *int64
	// Restricted says the account is kept from tagged items, which cannot be carried.
	Restricted bool
}

// Watch is what one user of another instance played of a work or one of its parts (no reference: the whole work).
type Watch struct {
	UserID       int64
	ExternalIDs  map[string]string
	MediaRef     string
	Played       bool
	PlayCount    int64
	PositionMS   int64
	DurationMS   int64
	LastPlayedAt int64
	UpdatedAt    int64
}

// WatchPage is one answer of watch state; Next is where the following one starts, 0 at the end.
type WatchPage struct {
	Rows []Watch
	Next int64
}

// ErrNoAccount is a user of another instance that is not known here.
var ErrNoAccount = errors.New("instancelink: no such user of the instance")

// SyncCounts is what a library sync pass did with the works it looked at.
type SyncCounts struct {
	At                                          time.Time
	Added, Updated, Declined, Ambiguous, Failed int
	NoIDs, Removed                              int
}

// Counters is what this instance took from one other: metadata answers since the start, and the files fetched.
type Counters struct{ MetadataAnswered, FactsAnswered, FilesFetched, BytesFetched int64 }

// PairFetches is what one peer has sent for a library's items and what is still to come.
type PairFetches struct{ Files, Bytes, Pending, Failed int64 }

// Transfer is one file on its way from a paired instance.
type Transfer struct {
	ID, PeerID, WorkID, CategoryID int64
	Title, Artist, File            string
	SizeBytes, ReceivedBytes       int64
	// Importing says the file is here and waits for the import.
	Importing bool
	// Failed says the file was given up; a changed one there is fetched anew.
	Failed  bool
	Problem string
	// Reason is the kind of Problem; empty when it is none the page words.
	Reason string
}

// Unreachable is an active pairing that has not worked for a while.
type Unreachable struct {
	PeerID       int64
	Since        time.Time
	Incompatible bool
}

// Pair names one linked pair of libraries.
type Pair struct{ PeerID, CategoryID, PeerCategoryID int64 }
