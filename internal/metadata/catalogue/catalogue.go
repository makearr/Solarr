// Package catalogue is what a release catalogue beside MusicBrainz answers, one shape for every source.
package catalogue

import "errors"

// ErrNotFound means the catalogue holds no such thing.
var ErrNotFound = errors.New("not found")

// ArtistHit is one artist of a name search.
type ArtistHit struct {
	ID   int64
	Name string
}

// Entry is one release of an artist's list, which carries no barcode and no tracks. ID is the source's own.
type Entry struct {
	ID    int64
	Title string
	// ReleaseDate is "2006-01-02" or the year alone, and RecordType "album", "ep", "single", "compile" or "" when the list does not say.
	ReleaseDate, RecordType string
}

// Pressing is one release with what only its own pages answer.
type Pressing struct {
	Entry
	UPC, Artist string
	Tracks      []Track
}

// Track is one track of a pressing.
type Track struct {
	Disc, Position int
	Title, ISRC    string
	Seconds        int64
}
