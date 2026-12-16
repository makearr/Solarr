package adult

import (
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func TestSceneDocumentCarriesWhatKodiReadsAndOnlyPerformersAsActors(t *testing.T) {
	detail := library.SeriesDetailRow{
		Summary: library.SeriesSummary{
			Title: "A Scene", Year: 2020, Description: "Plot.", Genres: []string{"tag one"},
			Fields: map[string]string{FieldRelease: "2020-05-06", FieldStudio: "Example Studio", FieldDirector: "Dana Ray"},
		},
		RuntimeMs: 45 * 60_000,
		IDs:       map[string]string{ProviderStashDB: "abc", ProviderFansDB: "def"},
		Credits: []library.SeriesCreditRow{
			{Name: "Performer One", Role: RolePerformer, Character: "Alias"}, {Name: "Dana Ray", Role: RoleDirector},
		},
	}
	got, err := sceneDocument(detail)
	if err != nil {
		t.Fatal(err)
	}
	const want = `<movie>
  <title>A Scene</title>
  <year>2020</year>
  <premiered>2020-05-06</premiered>
  <plot>Plot.</plot>
  <runtime>45</runtime>
  <studio>Example Studio</studio>
  <director>Dana Ray</director>
  <genre>tag one</genre>
  <actor>
    <name>Performer One</name>
    <role>Alias</role>
  </actor>
  <uniqueid type="stashdb" default="true">abc</uniqueid>
  <uniqueid type="fansdb">def</uniqueid>
</movie>`
	if !strings.Contains(string(got), want) {
		t.Errorf("nfo = %s\nwant it to contain %s", got, want)
	}
}
