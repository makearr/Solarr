package instancelink

import "errors"

// ErrNoSkipped reports a title that is not listed as removed here.
var ErrNoSkipped = errors.New("instancelink: no title removed here by that id")

// SkippedTitle is one title of a paired instance that a library here does not take.
type SkippedTitle struct {
	PeerWorkID    int64
	Title, Reason string
	Year          int
	Asked         bool
}

// Skipped is a page of a pair's passed-over titles, with the counts over all of them and the files still to come.
type Skipped struct {
	Titles                             []SkippedTitle
	More                               bool
	Declined, Ambiguous, NoIDs, Failed int64
	FilesPending                       int64
}
