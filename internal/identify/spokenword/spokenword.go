// Package spokenword tells spoken recordings (audio dramas, audiobooks, read-aloud stories) from music, by what sources say of them.
package spokenword

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Signals are what a source states of an album or an artist; the caller fills what it has.
type Signals struct {
	// SecondaryTypes are MusicBrainz release group secondary types.
	SecondaryTypes []string
	// Genres are genre and tag names of the album, as any source names them.
	Genres []string
	// ArtistGenres are the genre and tag names of the credited artists: an artist known for audio plays makes each album of theirs one.
	ArtistGenres []string
	// Title is the album's own title: a numbered episode ("Folge 12") is a series of recordings read aloud.
	Title string
	// SiblingTitles are the titles of the credited artists' other albums: many numbered episodes mark an audio drama series.
	SiblingTitles []string
	// MeanTrackLength is the mean length of the recording's own files, 0 when not measured: an album's tracks run minutes, a read book's hours.
	MeanTrackLength time.Duration
}

// spokenTrackLength is the mean file length from which a recording is read aloud and not sung: chapters run far longer than songs.
const spokenTrackLength = 20 * time.Minute

// siblingEpisodesNeeded is how many numbered albums of one artist make the artist an audio drama series.
const siblingEpisodesNeeded = 3

// episodeTitle matches a title numbered as an episode in the vocabularies audio dramas are published in.
var episodeTitle = regexp.MustCompile(`(?i)(?:^|[^\pL\pN])(folge|episode|episodio|épisode|aflevering|afsnit|avsnitt|odcinek|teil)\s+(\d{1,4})\b`)

// NumberedEpisode reads the episode number a title carries ("Folge 012: ..." is "12").
func NumberedEpisode(title string) (string, bool) {
	found := episodeTitle.FindStringSubmatch(title)
	if found == nil {
		return "", false
	}
	number, err := strconv.Atoi(found[2])
	return strconv.Itoa(number), err == nil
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
		containsAny(signals.Genres, spokenGenres) || containsAny(signals.ArtistGenres, spokenGenres) ||
		signals.MeanTrackLength >= spokenTrackLength || episodeTitle.MatchString(signals.Title) || numberedEpisodes(signals.SiblingTitles) >= siblingEpisodesNeeded
	if !spoken {
		return Verdict{}
	}
	return Verdict{Spoken: true, ForChildren: containsAny(signals.Genres, childrenGenres) || containsAny(signals.ArtistGenres, childrenGenres)}
}

func numberedEpisodes(titles []string) int {
	count := 0
	for _, title := range titles {
		if episodeTitle.MatchString(title) {
			count++
		}
	}
	return count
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
