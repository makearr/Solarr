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

// An artist is renamed only by an alias marked with the style's locale, a primary one first.
func TestAliasOf(t *testing.T) {
	aliases := []musicbrainz.LocalisedName{
		{Name: "Kana Name", Locale: "ja"},
		{Name: "Other English", Locale: "en_GB"},
		{Name: "Harbour Choir", Locale: "en", Primary: true},
		{Name: "Minato Gasshodan", Locale: "ja_Latn"},
		{Name: "Choeur", Locale: "enx"},
	}
	for style, want := range map[string]string{settings.NamesEnglish: "Harbour Choir", settings.NamesRomanised: "Minato Gasshodan"} {
		if got := aliasOf(aliases, style); got != want {
			t.Errorf("aliasOf(%s) = %q, want %q", style, got, want)
		}
	}
	if got := aliasOf(aliases[:1], settings.NamesRomanised); got != "" {
		t.Errorf("aliasOf without a Latin alias = %q, want none", got)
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
