package tv_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
)

// listingTVmaze offers one DVD list naming the episodes by date: season 1 traded round.
type listingTVmaze struct {
	fakeTVmaze
	places []tvmaze.AlternateEpisode
}

func (listingTVmaze) AlternateLists(context.Context, int64) ([]tvmaze.AlternateList, error) {
	return []tvmaze.AlternateList{{ID: 7, DVDRelease: true}}, nil
}

func (l listingTVmaze) AlternateEpisodes(context.Context, int64) ([]tvmaze.AlternateEpisode, error) {
	return l.places, nil
}

func alternate(season, number int, title, date string) tvmaze.AlternateEpisode {
	out := tvmaze.AlternateEpisode{Season: season, Number: &number}
	out.Embedded.Episodes = []tvmaze.Episode{{Name: title, Airdate: date}}
	return out
}

func titledFixture() skyhook.Series {
	series := fixtureSkyhook()
	for index, title := range []string{"Special", "Harbor Lights", "Salt Road", "Paper Gulls", "Night Ferry", "Long Tide"} {
		series.Episodes[index].Title = title
	}
	return series
}

// Another source's list is previewed with what it could not match, applied by date and title, kept by a refresh and
// undone by going back to the aired order.
func TestAnotherSourcesListRenumbersByDateAndTitleAndGoesBack(t *testing.T) {
	cache := settingsCache(t)
	source := listingTVmaze{
		fakeTVmaze: fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}},
		places: []tvmaze.AlternateEpisode{
			alternate(1, 2, "Harbor Lights", "2025-01-05"), alternate(1, 1, "Salt Road", "2025-01-12"),
			alternate(2, 1, "Paper Gulls", "2026-09-20"), alternate(2, 2, "Night Ferry", "2026-10-05"),
		},
	}
	service, opened := newService(t, fakeSkyhook{series: titledFixture()}, source.fakeTVmaze)
	service.TVmaze = source
	service.Reader, service.Orderings = library.NewSeriesReader(opened), switchableOrderings{}
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234, TVmaze: 42}, CategoryID: 7, ProfileID: profileID(t, cache, "Any"), Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, profileID(t, cache, "Any"))
	choices, _, err := service.NumberingChoices(t.Context(), added.WorkID)
	if err != nil || choices[len(choices)-1] != (media.Choice{Key: "tvmaze:list:7", Label: "DVD release (TVmaze)"}) {
		t.Fatalf("choices = %+v, %v", choices, err)
	}
	plan, err := service.PlanNumbering(t.Context(), added.WorkID, "tvmaze:list:7")
	if err != nil {
		t.Fatal(err)
	}
	moves := []media.NumberingMove{{Title: "Harbor Lights", From: "S01E01", To: "S01E02"}, {Title: "Salt Road", From: "S01E02", To: "S01E01"}}
	if !reflect.DeepEqual(plan.Moves, moves) || plan.Unchanged != 2 || len(plan.Unmatched) != 2 || plan.Blocked != nil || plan.SetAside != nil {
		t.Fatalf("plan = %+v", plan)
	}
	refresh := tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 7, ProfileID: profileID(t, cache, "Any")}
	if _, err := service.ApplyNumbering(t.Context(), refresh, "tvmaze:list:7"); err != nil {
		t.Fatal(err)
	}
	titleAt := func(ref string) string {
		t.Helper()
		part, err := librarydb.New(opened.Read()).FindWorkPart(t.Context(), librarydb.FindWorkPartParams{WorkID: added.WorkID, MediaRef: ref})
		if err != nil {
			t.Fatal(err)
		}
		return part.Title.String
	}
	if _, err := service.Refresh(t.Context(), refresh); err != nil {
		t.Fatal(err)
	}
	if titleAt(tv.MediaRef(1, 1)) != "Salt Road" || titleAt(tv.MediaRef(1, 2)) != "Harbor Lights" || len(partMonitoring(t, opened, added.WorkID)) != 6 {
		t.Errorf("after the refresh: E1 %q E2 %q, parts %v", titleAt(tv.MediaRef(1, 1)), titleAt(tv.MediaRef(1, 2)), partMonitoring(t, opened, added.WorkID))
	}
	if _, err := service.ApplyNumbering(t.Context(), refresh, "tvdb:aired"); err != nil {
		t.Fatal(err)
	}
	if titleAt(tv.MediaRef(1, 1)) != "Harbor Lights" || titleAt(tv.MediaRef(1, 2)) != "Salt Road" {
		t.Errorf("back to aired: E1 %q E2 %q", titleAt(tv.MediaRef(1, 1)), titleAt(tv.MediaRef(1, 2)))
	}
}

// An episode with a file the list cannot name, whose place another would take, stops the whole change.
func TestAListThatWouldTakeAFilesPlaceChangesNothing(t *testing.T) {
	cache := settingsCache(t)
	source := listingTVmaze{
		fakeTVmaze: fakeTVmaze{show: tvmaze.Show{ID: 42, Name: "Example Show"}},
		places:     []tvmaze.AlternateEpisode{alternate(1, 1, "Salt Road", "2025-01-12")},
	}
	service, opened := newService(t, fakeSkyhook{series: titledFixture()}, source.fakeTVmaze)
	service.TVmaze = source
	service.Reader, service.Orderings = library.NewSeriesReader(opened), switchableOrderings{}
	added, err := service.Add(t.Context(), tv.AddRequest{IDs: tv.IDs{TVDB: 1234, TVmaze: 42}, CategoryID: 7, ProfileID: profileID(t, cache, "Any"), Monitor: tv.MonitorAll})
	if err != nil {
		t.Fatal(err)
	}
	pinProfile(t, opened, added.WorkID, profileID(t, cache, "Any"))
	registered, err := library.NewPhysical(opened).RegisterBatch(t.Context(), 9, []library.PhysicalFile{{RelPath: "Example Show/Season 1/e1.mkv", SizeBytes: 1, QuickHash: "e1", FirstSeenAt: addNow}})
	if err != nil {
		t.Fatal(err)
	}
	links := []library.SeriesFileLink{{MediaObjectID: registered[0].MediaObjectID, Parts: []library.PartKey{{MediaRef: tv.MediaRef(1, 1)}}}}
	if _, err := library.NewSeries(opened).AttachFiles(t.Context(), addNow, added.WorkID, 9, links); err != nil {
		t.Fatal(err)
	}
	plan, err := service.ApplyNumbering(t.Context(), tv.RefreshRequest{WorkID: added.WorkID, CategoryID: 7, ProfileID: profileID(t, cache, "Any")}, "tvmaze:list:7")
	if !errors.Is(err, media.ErrNumberingBlocked) || len(plan.Blocked) != 1 || plan.Blocked[0].Title != "Harbor Lights" {
		t.Fatalf("plan = %+v, %v; want Harbor Lights blocking", plan, err)
	}
	part, err := librarydb.New(opened.Read()).FindWorkPart(t.Context(), librarydb.FindWorkPartParams{WorkID: added.WorkID, MediaRef: tv.MediaRef(1, 2)})
	if err != nil || part.Title.String != "Salt Road" {
		t.Errorf("S01E02 = %q, %v; want it untouched", part.Title.String, err)
	}
}
