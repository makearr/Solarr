package library_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/duplicates"
)

// releaseGroups answers what a source states of each album; one it does not list cannot be asked.
type releaseGroups map[string]musicbrainz.ReleaseGroup

func (r releaseGroups) Album(_ context.Context, _ musicbrainz.Priority, group, _ string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	found, ok := r[group]
	if !ok {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.New("the source is away")
	}
	return found, musicbrainz.Release{}, nil
}

func TestDuplicatePass_ReadsUndatedAlbumsBeforeJudgingThem(t *testing.T) {
	cases := []struct {
		name          string
		source        releaseGroups
		works         int64
		suggestions   int64
		keptSubtype   string
		keptFirstYear int64
	}{
		{"a single and the album of its name", releaseGroups{"rg-1": {PrimaryType: "Album"}, "rg-2": {PrimaryType: "Single"}}, 2, 0, "Album", 0},
		{"the source states neither", releaseGroups{"rg-1": {}, "rg-2": {}}, 1, 0, "", 0},
		{"the source states one year and form for both", releaseGroups{
			"rg-1": {PrimaryType: "Album", FirstReleaseDate: "2003-05-01"}, "rg-2": {PrimaryType: "Album", FirstReleaseDate: "2003-05-01"},
		}, 1, 0, "Album", 2003},
		{"the source cannot be asked", releaseGroups{"rg-1": {}}, 2, 1, "", 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			opened, _ := newLibrary(t)
			identity := library.NewIdentity(opened)
			run(t, opened, `INSERT INTO person (id, name, sort_name, added_at) VALUES (1, 'The Invented Band', 'invented band', 1)`)
			var ids []int64
			for _, group := range []string{"rg-1", "rg-2"} {
				work := createWork(t, opened, "music", "Paper Lanterns")
				ids = append(ids, work.ID)
				run(t, opened, `UPDATE work SET lead_person_id = 1 WHERE id = ?`, work.ID)
				run(t, opened, `INSERT INTO credit (work_id, person_id, role, ord) VALUES (?, 1, 'artist', 0)`, work.ID)
				run(t, opened, `INSERT INTO work_external_id (provider, external_id, work_id, confidence, first_seen_at) VALUES (?, ?, ?, 1, 1)`,
					music.ProviderReleaseGroup, group, work.ID)
			}
			registry, err := media.NewRegistry(music.Module{Details: music.Details{Albums: testCase.source, Identity: identity, Clock: clock.NewFakeAtEpoch()}})
			if err != nil {
				t.Fatalf("NewRegistry: %v", err)
			}
			service := duplicates.Service{Works: identity, Folder: revertible{identity}, Media: registry}
			for range 4 {
				if err := service.Run(t.Context(), jobs.Job{}); err != nil {
					t.Fatalf("Run: %v", err)
				}
			}
			got := []string{
				texts(t, opened, `SELECT COUNT(*) FROM work`),
				texts(t, opened, `SELECT COUNT(*) FROM work_merge_suggestion`),
				texts(t, opened, `SELECT COALESCE(subtype, '') || ' ' || COALESCE(year, 0) FROM work WHERE id = ?`, ids[0]),
			}
			wanted := []string{fmt.Sprint(testCase.works), fmt.Sprint(testCase.suggestions), fmt.Sprint(testCase.keptSubtype, " ", testCase.keptFirstYear)}
			if !reflect.DeepEqual(got, wanted) {
				t.Errorf("works, suggestions, kept = %v, want %v", got, wanted)
			}
		})
	}
}
