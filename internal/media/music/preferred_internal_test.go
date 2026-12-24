package music

import (
	"context"
	"database/sql"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

func pseudoOf(id, title, language, script string, titles ...string) musicbrainz.Release {
	tracks := make([]musicbrainz.Track, len(titles))
	for i, one := range titles {
		tracks[i] = musicbrainz.Track{RecordingMBID: []string{"r1", "r2"}[i], Title: one}
	}
	return musicbrainz.Release{MBID: id, Title: title, Status: "pseudo-release", Language: language, Script: script, Media: []musicbrainz.Medium{{Tracks: tracks}}}
}

// Titles come only from a pseudo release of the style; the fullest one, and the same one every time.
func TestTitlesOf(t *testing.T) {
	official := pseudoOf("a", "Official", "eng", "Latn", "One", "Two")
	official.Status = "official"
	releases := []musicbrainz.Release{
		official,
		pseudoOf("e2", "Harbour Light", "eng", "Latn", "Lamp", "Tide"),
		pseudoOf("e1", "Harbor Light", "eng", "Latn", "Lamp", "Tide"),
		pseudoOf("e0", "Short", "eng", "Latn", "Lamp"),
		pseudoOf("j1", "Minato no Akari", "jpn", "Latn", "Akari", "Shio"),
		pseudoOf("j0", "Kana", "jpn", "Jpan", "Kana", "Kana"),
	}
	for style, want := range map[string]struct {
		album  string
		tracks map[string]string
	}{
		settings.NamesEnglish:   {"Harbor Light", map[string]string{"r1": "Lamp", "r2": "Tide"}},
		settings.NamesRomanised: {"Minato no Akari", map[string]string{"r1": "Akari", "r2": "Shio"}},
	} {
		album, tracks := titlesOf(releases, style)
		if album != want.album || !reflect.DeepEqual(tracks, want.tracks) {
			t.Errorf("titlesOf(%s) = %q %v, want %q %v", style, album, tracks, want.album, want.tracks)
		}
	}
}

// An artist whose own name is in another script, in MusicBrainz's usual shape: no romanised alias, a primary English
// one among stage names, a legal name and a search hint.
func TestAliasOf(t *testing.T) {
	alias := func(name, locale, kind string, primary bool) musicbrainz.LocalisedName {
		return musicbrainz.LocalisedName{Name: name, Locale: locale, Type: kind, Primary: primary}
	}
	const kana = "灯台みなと"
	usual := []musicbrainz.LocalisedName{
		alias("Lamp Side Project", "en", "Artist name", false),
		alias("Minato Legal", "en", "Legal name", true),
		alias("minatotodai", "en", "Search hint", false),
		alias("Minato Todai UK", "en_GB", "Artist name", true),
		alias("Minato Todai", "en", "Artist name", true),
		alias("Choeur", "enx", "", true),
	}
	romanised := append([]musicbrainz.LocalisedName{alias("Todai Minato", "ja_Latn", "Artist name", true)}, usual...)
	for name, one := range map[string]struct {
		artist         string
		aliases        []musicbrainz.LocalisedName
		english, latin string
	}{
		"usual shape":                  {kana, usual, "Minato Todai", "Minato Todai"},
		"a romanised alias leads":      {kana, romanised, "Minato Todai", "Todai Minato"},
		"a Latin name keeps itself":    {"Minato", usual, "Minato Todai", ""},
		"one unmarked candidate":       {kana, []musicbrainz.LocalisedName{alias("Minato", "en", "", false)}, "Minato", "Minato"},
		"two and none primary":         {kana, []musicbrainz.LocalisedName{alias("Minato", "en", "", false), alias("Lamp", "en", "", false)}, "", ""},
		"an English alias not Latin":   {kana, []musicbrainz.LocalisedName{alias("みなと", "en", "", true)}, "みなと", ""},
		"only a legal name and a hint": {kana, usual[1:3], "", ""},
	} {
		artist := musicbrainz.Artist{Name: one.artist, Localised: one.aliases}
		if got := aliasOf(artist, settings.NamesEnglish); got != one.english {
			t.Errorf("%s: english = %q, want %q", name, got, one.english)
		}
		if got := aliasOf(artist, settings.NamesRomanised); got != one.latin {
			t.Errorf("%s: romanised = %q, want %q", name, got, one.latin)
		}
	}
}

func renameWorkDetail() library.WorkDetail {
	var detail library.WorkDetail
	detail.Work.CanonicalTitle = "Minato"
	detail.Credits = []library.Credit{{PersonName: "Gasshodan", Role: CreditRoleArtist}}
	part := library.PartDetail{ExternalIDs: []librarydb.WorkPartExternalID{{Provider: ProviderRecording, ExternalID: "r1"}}}
	part.Part.Title = sql.NullString{String: "Akari", Valid: true}
	detail.Parts = []library.PartDetail{part}
	return detail
}

// Naming reads the preferred names from a copy: the work itself keeps its own.
func TestPreferDetail_LeavesTheWorkAsItWas(t *testing.T) {
	detail := renameWorkDetail()
	before := renameWorkDetail()
	got := preferDetail(detail, library.PreferredNames{Album: "Harbor", Artist: "Choir", Tracks: map[string]string{"r1": "Lamp"}})
	if got.Work.CanonicalTitle != "Harbor" || got.Credits[0].PersonName != "Choir" || got.Parts[0].Part.Title.String != "Lamp" {
		t.Errorf("preferred = %+v", got)
	}
	if !reflect.DeepEqual(detail, before) {
		t.Errorf("the work was changed: %+v", detail)
	}
}

type sameNames struct{}

func (sameNames) Releases(context.Context, musicbrainz.Priority, string) ([]musicbrainz.Release, error) {
	return []musicbrainz.Release{pseudoOf("p", "Minato", "eng", "Latn")}, nil
}

func (sameNames) Artist(context.Context, musicbrainz.Priority, string) (musicbrainz.Artist, error) {
	return musicbrainz.Artist{Name: "Gasshodan", Localised: []musicbrainz.LocalisedName{{Name: "Gasshodan", Locale: "en"}}}, nil
}

// A title or name equal to the album's own is no other name, or the page would show it twice.
func TestNameFetch_DropsANameThatIsTheSame(t *testing.T) {
	names, err := NameFetch{Source: sameNames{}}.ask(t.Context(), library.NamesToAsk{Title: "Minato", ArtistID: "a"}, settings.NamesEnglish)
	if err != nil || names.Album != "" || names.Artist != "" {
		t.Errorf("names = %+v, %v; want none", names, err)
	}
}
