package music_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

func TestEnrichJob_RecordsWhetherAnEditionIsExplicit(t *testing.T) {
	for _, one := range []struct {
		name, comment  string
		explicit, fail bool
		asked          []string
		want           string
	}{
		{"the comment answers", "clean", true, false, nil, "clean"},
		{"the barcode's pressing is explicit", "", true, false, []string{"5000000000012"}, "explicit"},
		{"a pressing not marked is unknown, not clean", "", false, false, []string{"5000000000012"}, ""},
		{"a lookup that fails records nothing", "", false, true, []string{"5000000000012"}, ""},
	} {
		t.Run(one.name, func(t *testing.T) {
			source := &fakeSource{
				rg: musicbrainz.ReleaseGroup{MBID: "rg-1", Title: "KI Pecezinu", PrimaryType: "Album"},
				release: musicbrainz.Release{
					MBID: "rel-1", Title: "KI Pecezinu", Status: "official", Barcode: "5000000000012", Disambiguation: one.comment,
					Media: []musicbrainz.Medium{{Position: 1, Tracks: []musicbrainz.Track{{Position: 1, Title: "Sesoge"}}}},
				},
			}
			var asked []string
			job, opened, _ := newEnrichJobRealigning(t, source, nil, nil, nil, func(config *music.EnrichJobConfig) {
				config.Explicit = func(_ context.Context, barcode string) (bool, error) {
					asked = append(asked, barcode)
					if one.fail {
						return false, errors.New("no answer")
					}
					return one.explicit, nil
				}
			})
			createPlaceholder(t, opened, "rg-1", "rel-1")
			if err := job.Run(t.Context(), jobs.Job{Type: music.EnrichJobType}); err != nil {
				t.Fatal(err)
			}
			known, found, err := library.NewIdentity(opened).KnownWork(t.Context(), music.ProviderReleaseGroup, "rg-1")
			if err != nil || !found {
				t.Fatal(found, err)
			}
			detail, err := library.NewWorks(opened).Detail(t.Context(), known.WorkID)
			if err != nil || len(detail.Editions) != 1 {
				t.Fatal(len(detail.Editions), err)
			}
			if got := detail.Editions[0].Advisory; got != one.want || !slices.Equal(asked, one.asked) {
				t.Errorf("advisory %q after asking %v, want %q after %v", got, asked, one.want, one.asked)
			}
		})
	}
}
