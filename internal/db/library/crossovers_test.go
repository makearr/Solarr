package library_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

// One broadcast listed under two series is held once: linking the two lets the file of one cover the other.
func TestLinkSameContent_OneFileCoversBothSeries(t *testing.T) {
	opened, queries := newLibrary(t)
	crossovers := library.NewCrossovers(opened)
	first := createWork(t, opened, "tv", "Invented Show")
	second := createWork(t, opened, "tv", "Invented Spinoff")
	held := createPart(t, opened, first.ID, "s01:e01", "s01:e01", "Pilot")
	listed := createPart(t, opened, second.ID, "s02:e05", "s02:e05", "Pilot")
	firstItem := createDesired(t, opened, first.ID, "SET", 1)
	secondItem := createDesired(t, opened, second.ID, "SET", 1)
	object := createObject(t, opened, "broadcast", 1)
	attach(t, opened, firstItem.ID, object.ID, "primary", "s01:e01")

	if err := crossovers.LinkSameContent(t.Context(), held.ID, listed.ID); err != nil {
		t.Fatal(err)
	}
	item, err := queries.GetDesiredItem(t.Context(), secondItem.ID)
	if err != nil || item.PresentCount != 1 || item.State != "COMPLETE" {
		t.Errorf("the spinoff's season = %+v, %v; want its episode held by the one file", item, err)
	}
	links, err := crossovers.SameContentOf(t.Context(), []int64{listed.ID})
	want := []library.SameContent{{PartID: listed.ID, OtherPartID: held.ID, OtherWorkID: first.ID, OtherRef: "s01:e01", OtherWorkTitle: "Invented Show"}}
	if err != nil || !reflect.DeepEqual(links, want) {
		t.Errorf("links = %+v, %v; want %+v", links, err, want)
	}
}

// An event keeps its parts in watch order across series, and is found from every series it touches.
func TestCrossover_KeepsItsPartsInOrderAndIsFoundFromEachSeries(t *testing.T) {
	opened, _ := newLibrary(t)
	crossovers := library.NewCrossovers(opened)
	first := createWork(t, opened, "tv", "Invented Show")
	second := createWork(t, opened, "tv", "Invented Spinoff")
	opening := createPart(t, opened, first.ID, "s03:e09", "s03:e09", "Night One")
	closing := createPart(t, opened, second.ID, "s01:e08", "s01:e08", "Night Two")

	id, err := crossovers.Create(t.Context(), "tv", "Invented Event", []int64{opening.ID, closing.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, workID := range []int64{first.ID, second.ID} {
		events, err := crossovers.ForWork(t.Context(), workID)
		if err != nil || len(events) != 1 || events[0].ID != id {
			t.Fatalf("work %d's events = %+v, %v", workID, events, err)
		}
	}
	if err := crossovers.Update(t.Context(), id, "Invented Event (Director's Order)", []int64{closing.ID, opening.ID}); err != nil {
		t.Fatal(err)
	}
	event, err := crossovers.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, member := range event.Members {
		order = append(order, member.WorkTitle+" "+member.MediaRef+" "+member.PartTitle)
	}
	if event.Name != "Invented Event (Director's Order)" || !reflect.DeepEqual(order, []string{"Invented Spinoff s01:e08 Night Two", "Invented Show s03:e09 Night One"}) {
		t.Errorf("event = %q %v", event.Name, order)
	}
	if err := crossovers.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := crossovers.Get(t.Context(), id); !errors.Is(err, library.ErrNotACrossover) {
		t.Errorf("after delete: %v, want ErrNotACrossover", err)
	}
}

// The same members in another order keep the event as it is: its name and monitoring stay, only the order changes.
func TestCrossover_ReordersTheSameMembersInPlace(t *testing.T) {
	opened, _ := newLibrary(t)
	crossovers := library.NewCrossovers(opened)
	first := createWork(t, opened, "tv", "Invented Show")
	second := createWork(t, opened, "tv", "Invented Spinoff")
	opening := createPart(t, opened, first.ID, "s03:e09", "s03:e09", "Night One")
	closing := createPart(t, opened, second.ID, "s01:e08", "s01:e08", "Night Two")
	id, err := crossovers.Create(t.Context(), "tv", "Invented Event", []int64{opening.ID, closing.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := crossovers.Update(t.Context(), id, "Invented Event", []int64{closing.ID, opening.ID}); err != nil {
		t.Fatal(err)
	}
	event, err := crossovers.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var order []int64
	for _, member := range event.Members {
		order = append(order, member.PartID)
	}
	if event.Name != "Invented Event" || !reflect.DeepEqual(order, []int64{closing.ID, opening.ID}) {
		t.Errorf("event = %q %v, want the same event with the parts reversed", event.Name, order)
	}
}

// One grab satisfies both wants: while a download brings an episode for one series, the other series' want for the
// same broadcast is not sent again, and an unrelated episode still goes.
func TestConflicts_AnEpisodeTheOtherSeriesIsAlreadyDownloadingIsNotSentTwice(t *testing.T) {
	opened, _ := newLibrary(t)
	first := createWork(t, opened, "tv", "Invented Show")
	second := createWork(t, opened, "tv", "Invented Spinoff")
	listed := createPart(t, opened, first.ID, "s01:e01", "s01:e01", "Pilot")
	other := createPart(t, opened, second.ID, "s02:e05", "s02:e05", "Pilot")
	createPart(t, opened, second.ID, "s02:e06", "s02:e06", "Next")
	firstItem := createDesired(t, opened, first.ID, "SET", 1)
	secondItem := createDesired(t, opened, second.ID, "SET", 2)
	if err := library.NewCrossovers(opened).LinkSameContent(t.Context(), listed.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	acquisitions := library.NewAcquisitions(opened)
	conflicts := func(parts ...string) bool {
		t.Helper()
		got, err := acquisitions.Conflicts(t.Context(), secondItem.ID, parts)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if conflicts("s02:e05") {
		t.Fatal("conflict with nothing on its way")
	}
	if _, err := acquisitions.Create(t.Context(), library.NewAcquisition{
		DesiredItemID: &firstItem.ID, DownloaderID: 1, DownloadClientRef: "nzo-1", Protocol: "usenet", State: "DOWNLOADING",
		CreatedAt: 1, UpdatedAt: 1, Parts: []string{"s01:e01"},
	}); err != nil {
		t.Fatal(err)
	}
	if !conflicts("s02:e05") {
		t.Error("the linked episode is on its way for the other series, want a conflict")
	}
	if conflicts("s02:e06") {
		t.Error("an episode no series' download brings conflicts")
	}
	if conflicts() {
		t.Error("a whole-item download is judged by its own item only")
	}
}

// A season item may have one download for each of its episodes running together; a release that brings any episode
// already on its way is not sent, so no episode is downloaded twice, whether the running one came alone or in a pack.
func TestConflicts_SeveralDownloadsOfOneSeasonRunTogetherButNeverTheSameEpisodeTwice(t *testing.T) {
	opened, _ := newLibrary(t)
	show := createWork(t, opened, "tv", "Invented Show")
	for _, ref := range []string{"s01:e01", "s01:e02", "s01:e03", "s01:e04"} {
		createPart(t, opened, show.ID, ref, ref, "Episode")
	}
	season := createDesired(t, opened, show.ID, "SET", 1)
	acquisitions := library.NewAcquisitions(opened)
	send := func(ref string, parts ...string) {
		t.Helper()
		if _, err := acquisitions.Create(t.Context(), library.NewAcquisition{
			DesiredItemID: &season.ID, DownloaderID: 1, DownloadClientRef: ref, Protocol: "usenet", State: "DOWNLOADING", CreatedAt: 1, UpdatedAt: 1, Parts: parts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	conflicts := func(parts ...string) bool {
		t.Helper()
		got, err := acquisitions.Conflicts(t.Context(), season.ID, parts)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	send("one", "s01:e01")
	if conflicts("s01:e02") {
		t.Error("a second episode may run beside the first")
	}
	send("two", "s01:e02")
	for _, c := range []struct {
		name  string
		parts []string
		want  bool
	}{
		{"an episode already running", []string{"s01:e01"}, true},
		{"a pack covering only running episodes", []string{"s01:e01", "s01:e02"}, true},
		{"a pack that also brings a running episode", []string{"s01:e02", "s01:e03"}, true},
		{"an episode nothing brings", []string{"s01:e04"}, false},
		{"the whole season", nil, true},
	} {
		if got := conflicts(c.parts...); got != c.want {
			t.Errorf("%s: conflict = %v, want %v", c.name, got, c.want)
		}
	}
}
