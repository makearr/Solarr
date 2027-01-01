package app

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media"
)

// Written out rather than read from the types: these are the keys works and people are stored under.
func TestPeerSync_EveryTypeAddsByItsStoredIDs(t *testing.T) {
	want := map[string][]string{
		"music/album":  {"musicbrainz:release-group"},
		"music/artist": {"musicbrainz:artist"},
		"movie/movie":  {"tmdb:movie", "imdb"},
		"tv/series":    {"tvdb", "tmdb"},
		"book/book":    {"openlibrary", "hardcover", "googlebooks", "goodreads", "fantlab", "bookbrainz", "dnb", "isbn"},
		"audiobook/audiobook": {
			"openlibrary:audiobook", "hardcover:audiobook", "googlebooks:audiobook", "goodreads:audiobook", "fantlab:audiobook",
			"bookbrainz:audiobook", "dnb:audiobook", "audible", "itunes:audiobook", "musicbrainz:release-group:audiobook", "isbn:audiobook",
		},
		"comic/series":    {"comicvine", "metron", "gcd", "anilist:manga", "mal:manga", "mangaupdates", "mangadex"},
		"adult/adult":     {"stashdb", "theporndb", "fansdb"},
		"adult/performer": {"stashdb:performer", "theporndb:performer", "fansdb:performer"},
	}
	registry := newGoldenServer(t).process.media
	seen := map[string]bool{}
	for _, descriptor := range registry.Descriptors() {
		if _, ok := media.Capability[media.Adding](registry, descriptor.Key); !ok {
			continue
		}
		for _, kind := range descriptor.AddKinds {
			name := string(descriptor.Key) + "/" + kind.Key
			seen[name] = true
			pass := peerSync{addIDs: descriptor.AddIDs}
			var keys []string
			for _, one := range descriptor.AddIDs[kind.Key] {
				keys = append(keys, one.Key)
				pass.sources = []string{one.Source}
				// Ids that name a part, an edition or an episode order are not the thing's.
				stored := map[string]string{one.Key: "7", "tvdb:dvd": "1", "tvdb:aired": "1", "musicbrainz:release": "1"}
				if got := pass.provider(kind.Key, stored); got != one.Key {
					t.Errorf("%s: an id stored under %q is added by %q", name, one.Key, got)
				}
			}
			if !reflect.DeepEqual(keys, want[name]) {
				t.Errorf("%s takes %q, want %q", name, keys, want[name])
			}
			if got := pass.provider(kind.Key, map[string]string{"tvdb:dvd": "1", "musicbrainz:release": "1"}); got != "" {
				t.Errorf("%s: added by %q with no id of its own", name, got)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("%s is not registered", name)
		}
	}
}
