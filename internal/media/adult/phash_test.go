package adult

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/metadata/whisparr"
)

// listing is a scene a server holds with these PHASH fingerprints.
func listing(id, title string, phashes ...string) stashbox.Scene {
	scene := stashbox.Scene{ID: id, Title: title, ReleaseDate: "2020-05-14"}
	for _, phash := range phashes {
		scene.Fingerprints = append(scene.Fingerprints, stashbox.Fingerprint{Hash: phash, Algorithm: stashbox.AlgorithmPHash})
	}
	return scene
}

// A server's hit is as near as the nearest PHASH it lists for the scene; one too far, or listing none, is no hit.
func TestByPhashesMeasuresHowNearEachListedSceneIs(t *testing.T) {
	server := &fakeServer{byPrints: map[string]stashbox.Scene{
		"abc":  listing("exact", "Class Two", "ffff", "abc"),
		"f00":  listing("near", "Class Three", "f03"),
		"1":    listing("far", "Class Four", "fff1"),
		"2":    {ID: "unlisted", Title: "Class Five"},
		"beef": listing("first", "Class Six", "beef"),
	}, sharingPrints: map[string][]stashbox.Scene{"beef": {listing("second", "Class Seven", "beee")}}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}}

	found := service.ByPhashes(t.Context(), 0, []uint64{0xabc, 0xf00, 0x1, 0x2, 0xbeef, 0xabc})
	got := map[uint64][]string{}
	distances := map[uint64][]int{}
	for phash, hits := range found {
		for _, hit := range hits {
			got[phash] = append(got[phash], hit.Scene.IDs.StashDB)
			distances[phash] = append(distances[phash], hit.Distance)
		}
	}
	if want := map[uint64][]string{0xabc: {"exact"}, 0xf00: {"near"}, 0xbeef: {"first", "second"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("found = %v, want %v", got, want)
	}
	if want := map[uint64][]int{0xabc: {0}, 0xf00: {2}, 0xbeef: {0, 1}}; !reflect.DeepEqual(distances, want) {
		t.Errorf("distances = %v, want %v", distances, want)
	}
	if want := []int{5}; !reflect.DeepEqual(server.printCalls, want) {
		t.Errorf("queries = %v, want one naming each phash once", server.printCalls)
	}
}

// Whisparr's server is asked only by a library that asks it, about what no stash-box server knew, and its nearest scenes
// are read from the library's sources.
func TestByPhashesAsksWhisparrsServerAboutWhatTheServersDidNotKnow(t *testing.T) {
	known := stashScene()
	server := &fakeServer{scenes: []stashbox.Scene{known}}
	answer := []whisparr.FingerprintResult{{Key: "abc", Status: whisparr.FingerprintMatched, Candidates: []whisparr.FingerprintCandidate{
		{SceneID: "sb-far", Algorithm: stashbox.AlgorithmPHash, Distance: PhashNear + 1},
		{SceneID: "sb-1", Algorithm: stashbox.AlgorithmPHash, Distance: 0},
		{SceneID: "sb-os", Algorithm: stashbox.AlgorithmOSHash, Distance: 0},
	}}}
	service := Service{
		Servers:  map[string]Server{ProviderStashDB: server},
		Whisparr: fakeWhisparr{prints: map[string][]whisparr.FingerprintResult{whisparr.FingerprintSourceStashDB: answer}},
		Sources:  []string{ProviderStashDB, sourceWhisparr},
	}
	hits := service.ByPhashes(t.Context(), 0, []uint64{0xabc})[0xabc]
	if len(hits) != 1 || hits[0].Distance != 0 || hits[0].Scene.IDs.StashDB != "sb-1" || hits[0].Scene.Title != "Class Two" {
		t.Errorf("hits = %+v, want the one near PHASH candidate, read in full", hits)
	}
	service.Sources = []string{ProviderStashDB}
	if hits := service.ByPhashes(t.Context(), 0, []uint64{0xabc}); len(hits) != 0 {
		t.Errorf("a library that does not ask Whisparr's server found %+v", hits)
	}
}

// An exact phash places a file whose name and oshash do not: on the scene held under its id.
func TestAnExactPhashPlacesTheFile(t *testing.T) {
	service := newFilmService(t, &fakeServer{scenes: []stashbox.Scene{stashScene()}})
	added, err := service.Add(t.Context(), AddRequest{IDs: IDs{StashDB: "sb-1"}, CategoryID: 3, ProfileID: 1, Monitor: MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	resolver := Resolver{Service: service}
	near := []PhashHit{{Scene: Scene{IDs: IDs{StashDB: "sb-1"}, Title: "Class Two"}, Distance: 0}}
	if id, _, candidates := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{}, "", nil, near); id != added.WorkID || candidates != nil {
		t.Errorf("placed on %d with %+v, want the held scene %d", id, candidates, added.WorkID)
	}
	near[0].Distance = PhashLinks
	if id, _, candidates := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{}, "", nil, near); id != added.WorkID || candidates != nil {
		t.Errorf("at %d bits placed %d with %+v, want the held scene %d", PhashLinks, id, candidates, added.WorkID)
	}
	near[0].Distance = PhashLinks + 1
	id, _, candidates := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{}, "", nil, near)
	confidence := 0.8 - 0.05*float64(PhashLinks+1)
	want := []model.Identification{{
		Strategy: EvidencePhash, ExternalID: &model.ExternalID{Provider: ProviderStashDB, ExternalID: "sb-1", Confidence: confidence},
		Precedence: model.PrecedenceMatched, Confidence: confidence,
		Evidence: []model.MatchEvidence{{Kind: EvidencePhash, Detail: "3"}, {Kind: "parse", Detail: "Class Two"}},
	}}
	if id != 0 || !reflect.DeepEqual(candidates, want) {
		t.Errorf("a phash %d bits off placed %d with %+v, want review with %+v", PhashLinks+1, id, candidates, want)
	}
}

// A linking phash that names another scene than the oshash does leaves the file to a person, with both offered.
func TestAPhashContradictingTheOshashGoesToReview(t *testing.T) {
	byOSHash := Scene{IDs: IDs{StashDB: "sb-os"}, Title: "Class Two"}
	other := Scene{IDs: IDs{StashDB: "sb-ph"}, Title: "Class Three"}
	resolver := Resolver{}
	id, _, candidates := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{}, "os", map[string][]Scene{"os": {byOSHash}}, []PhashHit{{Scene: other}})
	var offered []string
	for _, candidate := range candidates {
		offered = append(offered, candidate.Strategy+":"+candidate.ExternalID.ExternalID)
	}
	if id != 0 || !reflect.DeepEqual(offered, []string{"parse:sb-os", "phash:sb-ph"}) {
		t.Errorf("placed %d, offered %v; want review of both", id, offered)
	}
}

func TestPhashContradicts(t *testing.T) {
	byOSHash := Scene{IDs: IDs{StashDB: "a", ThePornDB: "t"}}
	for name, test := range map[string]struct {
		exact []Scene
		want  bool
	}{
		"no exact phash":                {nil, false},
		"the same scene":                {[]Scene{{IDs: IDs{StashDB: "a"}}}, false},
		"the same scene at another one": {[]Scene{{IDs: IDs{ThePornDB: "t"}}}, false},
		"another scene":                 {[]Scene{{IDs: IDs{StashDB: "b"}}}, true},
		"another and the same":          {[]Scene{{IDs: IDs{StashDB: "b"}}, {IDs: IDs{StashDB: "a"}}}, false},
		"only a server not comparable":  {[]Scene{{IDs: IDs{FansDB: "f"}}}, false},
	} {
		if got := phashContradicts(byOSHash, test.exact); got != test.want {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}

// fakePhashes answers the phashes of paths.
type fakePhashes map[string]uint64

func (f fakePhashes) StashPhashesAt(_ context.Context, _ int64, relPaths []string) (map[string]uint64, error) {
	found := map[string]uint64{}
	for _, relPath := range relPaths {
		if phash, ok := f[relPath]; ok {
			found[relPath] = phash
		}
	}
	return found, nil
}

// A scan places a file it cannot read a name from by the phash the probe sweep took of it.
func TestAScanPlacesANamelessFileByItsPhash(t *testing.T) {
	listed := listing("sb-1", "Class Two", "abc")
	service := newFilmService(t, &fakeServer{scenes: []stashbox.Scene{stashScene()}, byPrints: map[string]stashbox.Scene{"abc": listed}})
	added, err := service.Add(t.Context(), AddRequest{IDs: IDs{StashDB: "sb-1"}, CategoryID: 3, ProfileID: 1, Monitor: MonitorNone})
	if err != nil {
		t.Fatal(err)
	}
	request := batch.MatchRequest{
		CategoryID: 3, RootFolderID: 1, InPlace: true,
		Units: []inspect.Unit{{Media: []inspect.File{{RelPath: "x.mp4"}}}, {Media: []inspect.File{{RelPath: "y.mp4"}}}},
	}
	matches := Matcher{Resolver: Resolver{Service: service}, Phashes: fakePhashes{"x.mp4": 0xabc}}.MatchUnits(t.Context(), request)
	if len(matches) != 2 || matches[0].WorkID != added.WorkID || matches[1].WorkID != 0 {
		t.Errorf("matches = %+v, want x placed on %d and y left", matches, added.WorkID)
	}
}

// A scene no provider knows is Review-only: identifying it names no work and no local identity (only books, audiobooks,
// comics and music keep an unverified work).
func TestASceneNoProviderKnowsHasNoIdentityToKeep(t *testing.T) {
	resolver := Resolver{Service: newFilmService(t, &fakeServer{})}
	id, external, _ := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{Title: "A Scene Nobody Lists"}, "", nil, nil)
	if id != 0 || external != nil {
		t.Errorf("work %d, identity %+v; want neither", id, external)
	}
}

// A scene a server knows and the library does not hold is named for ENSURE with its title, day and studio, so a held preview shows a person what it is.
func TestAnUnheldSceneIsNamedWithItsTitleDayAndStudio(t *testing.T) {
	resolver := Resolver{Service: newFilmService(t, &fakeServer{})}
	scene := Scene{IDs: IDs{StashDB: "sb-9"}, Title: "Class Nine", Studio: "Invented Studio", Date: "2020-05-06"}
	id, external, _ := resolver.ResolveKnown(t.Context(), 3, parseadult.Info{}, "os", map[string][]Scene{"os": {scene}}, nil)
	if id != 0 || external == nil || external.Title != "Class Nine" || external.Creator != "Invented Studio" || external.Date != "2020-05-06" {
		t.Errorf("work %d, identity %+v; want the scene named with its title, studio and day", id, external)
	}
}
