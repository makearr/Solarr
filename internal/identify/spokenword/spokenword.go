// Package spokenword tells spoken recordings (audio dramas, audiobooks, read-aloud stories) from music, by what sources say of them.
package spokenword

import "strings"

// Signals are what a source states of an album or an artist; the caller fills what it has.
type Signals struct {
	// SecondaryTypes are MusicBrainz release group secondary types.
	SecondaryTypes []string
	// Genres are genre and tag names of the album, as any source names them.
	Genres []string
	// ArtistGenres are the genre and tag names of the credited artists: an artist known for audio plays makes each album of theirs one.
	ArtistGenres []string
}

// Verdict is whether the recording is spoken word, and whether it is made for children.
type Verdict struct {
	Spoken, ForChildren bool
}

var spokenSecondaryTypes = []string{"audiobook", "audio drama", "spokenword", "spoken word"}

var spokenGenres = []string{
	"audiobook", "audio book", "hörbuch", "hoerbuch", "audio drama", "audio play", "audioplay", "hörspiel", "hoerspiel",
	"spoken word", "spokenword", "radio play", "radio drama", "story telling", "storytelling",
}

var childrenGenres = []string{"kids", "children", "kinder", "enfants", "niños", "bambini", "barn"}

// Classify reads the signals: a spoken-word secondary type, a spoken-word genre on the album or its artists makes the
// recording spoken; a children's genre beside it makes it a children's one. A children's genre alone is music for children.
func Classify(signals Signals) Verdict {
	spoken := containsAny(signals.SecondaryTypes, spokenSecondaryTypes) ||
		containsAny(signals.Genres, spokenGenres) || containsAny(signals.ArtistGenres, spokenGenres)
	if !spoken {
		return Verdict{}
	}
	return Verdict{Spoken: true, ForChildren: containsAny(signals.Genres, childrenGenres) || containsAny(signals.ArtistGenres, childrenGenres)}
}

func containsAny(names, wanted []string) bool {
	for _, name := range names {
		lower := strings.ToLower(strings.TrimSpace(name))
		for _, want := range wanted {
			if strings.Contains(lower, want) {
				return true
			}
		}
	}
	return false
}
