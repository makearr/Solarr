package adult

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/theporndb"
	"github.com/makearr/Solarr/internal/metadata/whisparr"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// The studio's and the network's id belong to one server: another's id is never stored under its name.
func TestMergeKeepsStudioIDsWithTheServerTheyComeFrom(t *testing.T) {
	stash, tpdb := studioProvider(ProviderStashDB), studioProvider(ProviderThePornDB)
	type ids struct{ provider, studio, network, networkID string }
	for name, c := range map[string]struct {
		first, second Scene
		want          ids
	}{
		"the first's own ids stay": {
			Scene{Studio: "S", StudioID: "a", StudioProvider: stash}, Scene{Studio: "S", StudioID: "b", StudioProvider: tpdb, Network: "N", NetworkID: "n"},
			ids{stash, "a", "N", ""},
		},
		"without an id the second's pair is taken": {
			Scene{Studio: "S", StudioProvider: stash}, Scene{Studio: "S", StudioID: "b", StudioProvider: tpdb, Network: "N", NetworkID: "n"},
			ids{tpdb, "b", "N", "n"},
		},
		"the same server fills what is missing": {
			Scene{Studio: "S", StudioProvider: stash, Network: "N", NetworkID: "n"}, Scene{Studio: "S", StudioID: "a", StudioProvider: stash},
			ids{stash, "a", "N", "n"},
		},
		"another network's id is not taken": {
			Scene{Studio: "S", StudioID: "a", StudioProvider: stash, Network: "N"}, Scene{Studio: "S", StudioID: "a", StudioProvider: stash, Network: "O", NetworkID: "o"},
			ids{stash, "a", "N", ""},
		},
	} {
		got := Merge(c.first, c.second)
		if have := (ids{got.StudioProvider, got.StudioID, got.Network, got.NetworkID}); have != c.want {
			t.Errorf("%s: %+v, want %+v", name, have, c.want)
		}
	}
}

func TestATitleOfWhisparrsServerCarriesTheServerItsIdsAreOf(t *testing.T) {
	entry := entryOfItem(whisparr.Item{
		Title: "Night Class", Studio: &whisparr.ItemStudio{Title: "Night Studio", ForeignIDs: whisparr.ForeignIDs{StashID: "st"}},
		Credits: []whisparr.ItemCredit{
			{Performer: whisparr.Performer{Name: "Ada Vale", ForeignIDs: whisparr.ForeignIDs{StashID: "p-1"}}},
			{Performer: whisparr.Performer{Name: "Bo Rend", ForeignIDs: whisparr.ForeignIDs{StashID: "p-2", TpdbID: "tp-2"}}},
		},
	})
	if entry.Scene.StudioID != "st" || entry.Scene.StudioProvider != "stashdb:studio" {
		t.Errorf("studio = %q of %q", entry.Scene.StudioID, entry.Scene.StudioProvider)
	}
	var credits []string
	for _, credit := range entry.Scene.Credits {
		credits = append(credits, credit.Provider+"/"+credit.ExternalID)
	}
	if want := []string{"stashdb:performer/p-1", "theporndb:performer/tp-2"}; !reflect.DeepEqual(credits, want) {
		t.Errorf("credits = %v, want %v", credits, want)
	}
	if none := entryOfItem(whisparr.Item{Title: "X", Studio: &whisparr.ItemStudio{Title: "Night Studio"}}); none.Scene.StudioProvider != "" {
		t.Errorf("a studio without an id names the server %q", none.Scene.StudioProvider)
	}
}

func TestTheMemoDropsExpiredAnswersAndKeepsTheNewestCatalogs(t *testing.T) {
	cl := clock.NewFakeAtEpoch()
	memo := NewSearchMemo(cl)
	memoStore(memo, "a", "one", 1)
	cl.Advance(searchMemoTTL + time.Second)
	memoStore(memo, "a", "two", 2)
	if len(memo.answers) != 1 || !memoHolds(memo, "a", "two") {
		t.Errorf("held = %v, want the expired answer gone", memo.answers)
	}
	for i := range memoCatalogs + 1 {
		memo.keepCatalog(strconv.Itoa(i), WalkedCatalog{Complete: true})
		memo.keepCatalog("0", WalkedCatalog{Complete: true})
	}
	if !memoHolds(memo, memoCatalog, "0") || memoHolds(memo, memoCatalog, "1") || !memoHolds(memo, memoCatalog, "2") || !memoHolds(memo, memoCatalog, strconv.Itoa(memoCatalogs)) {
		t.Errorf("catalogs held = %v, want the newest %d", memo.catalogs, memoCatalogs)
	}
	(*SearchMemo)(nil).keepCatalog("0", WalkedCatalog{})
}

// ThePornDB's own lists cover what Whisparr's server did not give, so the walk is whole and remembered.
func TestAWalkIsCompleteWhenThePornDBsListsStandInForWhisparrs(t *testing.T) {
	service := Service{Movies: fakeMovies{lists: map[theporndb.Kind][]theporndb.Movie{theporndb.KindMovies: {{ID: "m-1", Title: "A Film", Type: "Movie"}}}}}
	subject := CatalogSubject{Performer: true, IDs: map[string]string{ProviderThePornDB: "tp-p"}}
	if walked := (SubjectCatalog{Service: service}).Walk(t.Context(), subject); !walked.Complete {
		t.Error("the walk read every list and calls itself incomplete")
	}
	if walked := (SubjectCatalog{}).Walk(t.Context(), subject); walked.Complete {
		t.Error("with nothing to list from the walk calls itself complete")
	}
}

type limitServer struct {
	*fakeServer
	limits []int
}

func (s *limitServer) SearchScenes(_ context.Context, _ string, limit int) ([]stashbox.Scene, error) {
	s.limits = append(s.limits, limit)
	return nil, nil
}

func TestASearchWithALargerLimitIsNotAnsweredByTheShorterOne(t *testing.T) {
	server := &limitServer{fakeServer: &fakeServer{}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}, Memo: NewSearchMemo(clock.NewFakeAtEpoch())}
	for _, limit := range []int{searchLimit, 40, 40, searchLimit} {
		if _, err := service.Search(t.Context(), 0, Query{Title: "Class Two"}, limit); err != nil {
			t.Fatal(err)
		}
	}
	if want := []int{searchLimit, 40}; !reflect.DeepEqual(server.limits, want) {
		t.Errorf("limits asked = %v, want %v", server.limits, want)
	}
}

// unsteadyServer fails its first search and answers from then on.
type unsteadyServer struct {
	*fakeServer
	failed bool
}

func (s *unsteadyServer) ScenesOnDate(context.Context, string, string, int) ([]stashbox.Scene, error) {
	return nil, stashbox.ErrUnsupported
}

func (s *unsteadyServer) SearchScenes(context.Context, string, int) ([]stashbox.Scene, error) {
	if !s.failed {
		s.failed = true
		return nil, errors.New("busy")
	}
	return s.scenes, nil
}

func TestASourceThatAnswersInTheSecondRoundIsNotCountedFailed(t *testing.T) {
	service := Service{
		Servers: map[string]Server{
			ProviderStashDB: &unsteadyServer{fakeServer: &fakeServer{scenes: []stashbox.Scene{stashScene()}}}, ProviderFansDB: &fakeServer{scenes: []stashbox.Scene{stashScene()}},
		},
		Sources: []string{ProviderStashDB, ProviderFansDB},
	}
	scene, err := service.FetchFor(t.Context(), 0, IDs{}, Hint{Title: "Class Two"})
	if err != nil || len(scene.Failed) != 0 || scene.IDs.StashDB != "sb-1" {
		t.Errorf("scene ids %+v, failed %v, %v; want both answers and no failure", scene.IDs, scene.Failed, err)
	}
}

type silentServer struct{ *fakeServer }

func (silentServer) FindPerformer(context.Context, string) (stashbox.Performer, error) {
	return stashbox.Performer{}, errors.New("down")
}

type refreshTimes struct {
	peopleRecorder
	at []int64
}

func (r *refreshTimes) RecordRefresh(_ context.Context, _, at int64) error {
	r.at = append(r.at, at)
	return nil
}

func TestAPerformerNoServerAnsweredForIsAskedAgainTheNextDay(t *testing.T) {
	now := clock.NewFakeAtEpoch()
	for name, c := range map[string]struct {
		server Server
		again  time.Duration
	}{"down": {silentServer{&fakeServer{}}, works.RetryUnavailableAfter}, "unknown": {&fakeServer{}, detailsRefresh}} {
		people := &refreshTimes{}
		sweep := Performers{Service: Service{Servers: map[string]Server{ProviderStashDB: c.server}}, People: people, Clock: now, Logger: slog.New(slog.DiscardHandler)}
		if err := sweep.Run(t.Context(), jobs.Job{}); err != nil {
			t.Fatal(err)
		}
		if want := []int64{now.Now().Add(c.again - detailsRefresh).Unix()}; !reflect.DeepEqual(people.at, want) {
			t.Errorf("%s: recorded %v, want %v", name, people.at, want)
		}
	}
}
