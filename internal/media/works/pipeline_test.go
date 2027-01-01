package works_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/placer"
	"github.com/makearr/Solarr/internal/media/works"
)

// fakeType proposes one decision per unit and answers PLACE from a table by the unit's folder.
type fakeType struct {
	units  []works.Identified[string]
	order  []int
	placed map[string]*library.Placement
	errs   map[string]error
	visits *[]string
}

func (f fakeType) IdentifyBatch(context.Context, batch.Request) (works.IdentifiedBatch[string], error) {
	return works.IdentifiedBatch[string]{Units: f.units, Order: f.order}, nil
}

func (f fakeType) PlaceUnit(_ context.Context, _ batch.Request, unit inspect.Unit, identified works.Identified[string]) (*library.Placement, error) {
	*f.visits = append(*f.visits, identified.Plan)
	return f.placed[unit.Directory], f.errs[unit.Directory]
}

func committed(unitID, workID int64) works.Identified[string] {
	return works.Identified[string]{
		Decision: library.UnitDecision{UnitID: unitID, Decision: library.UnitCommit, Confidence: 0.95, CandidatesJSON: "[]"},
		WorkID:   workID, Plan: fmt.Sprint("unit ", unitID),
	}
}

func unitsIn(directories ...string) ([]inspect.Unit, []int64) {
	units := make([]inspect.Unit, len(directories))
	ids := make([]int64, len(directories))
	for index, directory := range directories {
		units[index], ids[index] = inspect.Unit{Directory: directory}, int64(index+1)
	}
	return units, ids
}

// Every way PLACE can fail says one thing for every media type: the decision the pipeline records for it.
func TestPipeline_EachPlacingOutcomeIsOneDecisionForEveryType(t *testing.T) {
	directories := []string{"placed", "nothing", "blocked", "skipped", "refused", "noroot-work", "noroot-new", "broken", "unplaced", "held", "waiting"}
	units, ids := unitsIn(directories...)
	identified := make([]works.Identified[string], len(units))
	for index := range units {
		identified[index] = committed(ids[index], 0)
	}
	identified[5].WorkID, identified[10].WorkID = 60, 61
	placement := &library.Placement{WorkID: 70}
	blocked := fmt.Errorf("%w: invented reason", placer.ErrBlockedContent)
	refused := &batch.RejectedError{MediaType: "movie", Rejections: []model.Rejection{{Rule: "size"}}}
	noRoot := fmt.Errorf("%w: every root is full", placer.ErrNoRoot)
	var visits []string
	var told []int64
	fake := fakeType{
		units: identified, visits: &visits,
		placed: map[string]*library.Placement{"placed": placement},
		errs: map[string]error{
			"nothing": batch.ErrNothingToPlace, "blocked": blocked, "skipped": &batch.SkipError{Reason: library.UnitReasonBelowProfile},
			"refused": refused, "noroot-work": noRoot, "noroot-new": noRoot, "broken": errors.New("disk on fire"),
			"held": &batch.HoldError{Reason: "which one is it"}, "waiting": fmt.Errorf("title TBA: %w", batch.ErrWaitToPlace),
		},
	}
	pipeline := works.Pipeline[string]{Type: fake, MediaType: "test", AfterPlacing: func(_ context.Context, _, workID int64) { told = append(told, workID) }}
	// A download: a refusal for anything but losing to the held file still waits for a person.
	acquisitionID := int64(1)
	result, err := pipeline.ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, AcquisitionID: &acquisitionID})
	if err != nil {
		t.Fatal(err)
	}
	resolved := batch.WaitToPlace(library.UnitDecision{UnitID: 6, Decision: library.UnitCommit, Confidence: 0.95}, 60, noRoot)
	want := []library.UnitDecision{
		{UnitID: 1, Decision: library.UnitCommit, Confidence: 0.95, CandidatesJSON: "[]"},
		{UnitID: 2, Decision: library.UnitSkip, Reason: batch.ReasonNothingNew, Confidence: 0.95, CandidatesJSON: "[]"},
		{UnitID: 3, Decision: library.UnitSkip, Reason: blocked.Error()},
		{UnitID: 4, Decision: library.UnitSkip, Reason: library.UnitReasonBelowProfile},
		{UnitID: 5, Decision: library.UnitQueue, Reason: `REFUSED|rules|[{"rule":"size"}]`, Confidence: 0.95, CandidatesJSON: "[]"},
		resolved,
		{UnitID: 7, Decision: library.UnitCommit, Reason: noRoot.Error(), Confidence: 0.95, CandidatesJSON: "[]"},
		{UnitID: 8, Decision: library.UnitFailed, Reason: "disk on fire", Confidence: 0.95, CandidatesJSON: "[]"},
		{UnitID: 9, Decision: library.UnitCommit, Confidence: 0.95, CandidatesJSON: "[]"},
		{UnitID: 10, Decision: library.UnitQueue, Reason: "which one is it", Confidence: 0.95, CandidatesJSON: "[]"},
		batch.WaitToPlace(library.UnitDecision{UnitID: 11, Decision: library.UnitCommit, Confidence: 0.95}, 61, fmt.Errorf("title TBA: %w", batch.ErrWaitToPlace)),
	}
	if !reflect.DeepEqual(result.Decisions, want) {
		t.Errorf("decisions =\n%+v\nwant\n%+v", result.Decisions, want)
	}
	wantPlacements := make([]*library.Placement, len(units))
	wantPlacements[0] = placement
	if !reflect.DeepEqual(result.Placements, wantPlacements) {
		t.Errorf("placements = %+v, want only the first", result.Placements)
	}
	if !reflect.DeepEqual(told, []int64{70}) {
		t.Errorf("told of works %v, want [70]", told)
	}
}

// DECIDE is the pipeline's: only a commit is placed, the names stage vetoes an unasserted unit, a preview holds the rest,
// a batch without a library places nothing, and PLACE visits units in the type's order.
func TestPipeline_DecideBeforePlace(t *testing.T) {
	units, ids := unitsIn("queued", "vetoed", "asserted", "first")
	queued := committed(1, 0)
	queued.Decision.Decision = library.UnitQueue
	vetoed, asserted := committed(2, 41), committed(3, 41)
	asserted.Asserted = true
	identified := []works.Identified[string]{queued, vetoed, asserted, committed(4, 0)}
	names := []batch.UnitMatch{{}, {WorkID: 7, Confidence: 1}, {WorkID: 7, Confidence: 1}, {}}

	var visits []string
	fake := fakeType{units: identified, order: []int{3, 2, 1, 0}, visits: &visits}
	result, err := works.Pipeline[string]{Type: fake}.ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, Names: names})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := visits, []string{"unit 4", "unit 3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("placed %v, want %v", got, want)
	}
	if got := result.Decisions[1]; got.Decision != library.UnitQueue || got.Reason != batch.ReasonNameDisagrees {
		t.Errorf("vetoed = %+v, want queued as %q", got, batch.ReasonNameDisagrees)
	}

	visits = nil
	preview, err := works.Pipeline[string]{Type: fake}.ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(visits) != 0 || preview.Decisions[3].Decision != library.UnitQueue || preview.Decisions[3].Reason != batch.ReasonPreview {
		t.Errorf("preview placed %v, decision %+v; want nothing placed, held as %q", visits, preview.Decisions[3], batch.ReasonPreview)
	}

	unassigned, err := works.Pipeline[string]{Type: fake}.ImportBatch(t.Context(), batch.Request{Units: units, UnitIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	if len(visits) != 0 || unassigned.Decisions[3].Decision != library.UnitCommit {
		t.Errorf("without a library placed %v, decision %+v; want identified and placed nowhere", visits, unassigned.Decisions[3])
	}
}

// A unit that is not what the download was grabbed for is placed unless a library holds that work whole; a unit that may
// be the wanted work leaves the whole download as it is.
func TestPipeline_AnotherWorkThanGrabbedIsPlacedOnlyWhenMissing(t *testing.T) {
	const wanted, held, missing = 41, 50, 51
	queued := committed(2, 0)
	queued.Decision.Decision = library.UnitQueue
	clip := committed(2, 0)
	clip.Decision.Decision, clip.Decision.Reason = library.UnitSkip, batch.ReasonClip
	byID := committed(1, 0)
	byID.External = &model.ExternalID{Provider: "test", ExternalID: "held"}
	for name, test := range map[string]struct {
		units   []works.Identified[string]
		target  int64
		skipped map[int]int64
	}{
		"held whole":                 {units: []works.Identified[string]{committed(1, held)}, target: wanted, skipped: map[int]int64{0: held}},
		"held whole, known by id":    {units: []works.Identified[string]{byID}, target: wanted, skipped: map[int]int64{0: held}},
		"missing":                    {units: []works.Identified[string]{committed(1, missing)}, target: wanted},
		"two others, one missing":    {units: []works.Identified[string]{committed(1, held), committed(2, missing)}, target: wanted, skipped: map[int]int64{0: held}},
		"beside the wanted work":     {units: []works.Identified[string]{committed(1, held), committed(2, wanted)}, target: wanted},
		"beside one held for review": {units: []works.Identified[string]{committed(1, held), queued}, target: wanted},
		"beside a small clip":        {units: []works.Identified[string]{committed(1, held), clip}, target: wanted, skipped: map[int]int64{0: held}},
		"nothing to compare with":    {units: []works.Identified[string]{committed(1, held)}},
	} {
		t.Run(name, func(t *testing.T) {
			units, ids := unitsIn([]string{"a", "b"}[:len(test.units)]...)
			var visits, want []string
			var target *batch.Target
			if test.target != 0 {
				target = &batch.Target{WorkID: test.target, Held: func(_ context.Context, workID int64, external *model.ExternalID) (int64, bool) {
					if external != nil && external.ExternalID == "held" {
						workID = held
					}
					return workID, workID == held
				}}
			}
			result, err := works.Pipeline[string]{Type: fakeType{units: test.units, visits: &visits}}.ImportBatch(t.Context(),
				batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, Target: target})
			if err != nil {
				t.Fatal(err)
			}
			for index, unit := range test.units {
				decision := result.Decisions[index]
				workID, skipped := test.skipped[index]
				if got := decision.Reason == library.UnitReasonHeldElsewhere; got != skipped {
					t.Errorf("unit %d = %+v, want held elsewhere %v", index, decision, skipped)
				} else if skipped && (decision.Decision != library.UnitSkip || decision.WorkID == nil || *decision.WorkID != workID) {
					t.Errorf("unit %d = %+v, want skipped as work %d", index, decision, workID)
				}
				if !skipped && unit.Decision.Decision == library.UnitCommit {
					want = append(want, unit.Plan)
				}
			}
			if !reflect.DeepEqual(visits, want) {
				t.Errorf("placed %v, want %v", visits, want)
			}
		})
	}
}

// ensuringType is a fakeType that names its work by provider id, which ENSURE adds.
type ensuringType struct {
	fakeType
	ensured *[]string
	added   int64
	// held says the work was there already, so this call created nothing.
	held bool
}

func (e ensuringType) EnsureUnit(_ context.Context, _ batch.Request, _ inspect.Unit, external model.ExternalID) (int64, bool, error) {
	*e.ensured = append(*e.ensured, external.ExternalID)
	if e.added <= 0 {
		return e.added, false, errors.New("provider down")
	}
	return e.added, !e.held, nil
}

// A work the type names by provider id is added after the preview and DECIDE; a preview adds nothing and shows it as a candidate.
func TestPipeline_AWorkNamedByIdIsAddedOnlyWhenItIsPlaced(t *testing.T) {
	named := works.Identified[string]{
		Decision: library.UnitDecision{UnitID: 1, Decision: library.UnitCommit, Confidence: 1}, Plan: "unit 1",
		External: &model.ExternalID{Provider: "test", ExternalID: "x1", Confidence: 0.92, Title: "Harbour Lights", Date: "1999"},
	}
	units, ids := unitsIn("film")
	if preview, _ := (works.Pipeline[string]{Type: ensuringType{fakeType: fakeType{units: []works.Identified[string]{named}, visits: new([]string)}, ensured: new([]string), added: 5}}).ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: []inspect.Unit{{Directory: "film"}}, UnitIDs: []int64{1}, Preview: true}); !strings.Contains(preview.Decisions[0].CandidatesJSON, `"title":"Harbour Lights"`) || !strings.Contains(preview.Decisions[0].CandidatesJSON, `"date":"1999"`) {
		t.Errorf("a held preview shows %s, want the candidate's title and date", preview.Decisions[0].CandidatesJSON)
	}
	for _, c := range []struct {
		name       string
		preview    bool
		added      int64
		ensured    []string
		visited    []string
		decision   string
		withWorkID bool
	}{
		{"preview", true, 5, nil, nil, library.UnitQueue, false},
		{"placed", false, 5, []string{"x1"}, []string{"unit 1"}, library.UnitCommit, true},
		{"cannot be added", false, 0, []string{"x1"}, nil, library.UnitQueue, false},
	} {
		var visits, ensured []string
		fake := ensuringType{
			fakeType: fakeType{units: []works.Identified[string]{named}, visits: &visits, placed: map[string]*library.Placement{"film": {WorkID: 5}}},
			ensured:  &ensured, added: c.added,
		}
		result, err := works.Pipeline[string]{Type: fake, MediaType: "test"}.ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, Preview: c.preview})
		if err != nil {
			t.Fatal(err)
		}
		decision := result.Decisions[0]
		if !reflect.DeepEqual(ensured, c.ensured) || !reflect.DeepEqual(visits, c.visited) || decision.Decision != c.decision || (decision.WorkID != nil) != c.withWorkID {
			t.Errorf("%s: ensured %v, placed %v, decision %+v; want ensured %v, placed %v, %s with work id %v", c.name, ensured, visits, decision, c.ensured, c.visited, c.decision, c.withWorkID)
		}
	}
}

// A revert removes only works the import created: the placement says whether ENSURE added the work or found it held.
func TestPipeline_APlacementRecordsWhetherTheImportCreatedItsWork(t *testing.T) {
	named := works.Identified[string]{
		Decision: library.UnitDecision{UnitID: 1, Decision: library.UnitCommit, Confidence: 1}, Plan: "unit 1",
		External: &model.ExternalID{Provider: "test", ExternalID: "x1", Confidence: 0.92},
	}
	units, ids := unitsIn("film")
	for _, c := range []struct {
		name string
		held bool
		want bool
	}{{"added by the import", false, true}, {"held already", true, false}} {
		fake := ensuringType{
			fakeType: fakeType{units: []works.Identified[string]{named}, visits: new([]string), placed: map[string]*library.Placement{"film": {WorkID: 5}}},
			ensured:  new([]string), added: 5, held: c.held,
		}
		result, err := works.Pipeline[string]{Type: fake, MediaType: "test"}.ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids})
		if err != nil || result.Placements[0] == nil || result.Placements[0].WorkCreated != c.want {
			t.Errorf("%s: placement %+v, %v; want WorkCreated %v", c.name, result.Placements[0], err, c.want)
		}
	}
}

// releaser records the works a failed placement gave back.
type releaser struct{ released *[]int64 }

func (r releaser) ReleaseUnplacedWork(_ context.Context, workID int64) (bool, error) {
	*r.released = append(*r.released, workID)
	return true, nil
}

// A work ENSURE created for a unit that placed nothing is given back; one that was held, or whose unit placed, is not.
func TestPipeline_AWorkTheImportCreatedIsReleasedWhenNothingOfItWasPlaced(t *testing.T) {
	named := works.Identified[string]{
		Decision: library.UnitDecision{UnitID: 1, Decision: library.UnitCommit, Confidence: 1}, Plan: "unit 1",
		External: &model.ExternalID{Provider: "test", ExternalID: "x1", Confidence: 0.92},
	}
	units, ids := unitsIn("film")
	for _, c := range []struct {
		name   string
		held   bool
		placed map[string]*library.Placement
		errs   map[string]error
		want   []int64
	}{
		{"created and the placement failed", false, nil, map[string]error{"film": errors.New("disk full")}, []int64{5}},
		{"created and nothing was placed", false, nil, nil, []int64{5}},
		{"held and the placement failed", true, nil, map[string]error{"film": errors.New("disk full")}, nil},
		{"created and placed", false, map[string]*library.Placement{"film": {WorkID: 5}}, nil, nil},
	} {
		var released []int64
		fake := ensuringType{
			fakeType: fakeType{units: []works.Identified[string]{named}, visits: new([]string), placed: c.placed, errs: c.errs},
			ensured:  new([]string), added: 5, held: c.held,
		}
		if _, err := (works.Pipeline[string]{Type: fake, MediaType: "test", Releaser: releaser{&released}}).ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(released, c.want) {
			t.Errorf("%s: released %v, want %v", c.name, released, c.want)
		}
	}
}

// ruledType is a fakeType that states each unit's facts and records the library PLACE was handed.
type ruledType struct {
	fakeType
	placedIn map[string]int64
}

func (r ruledType) UnitFacts(_ context.Context, _ batch.Request, unit inspect.Unit, _ works.Identified[string]) batch.Facts {
	return batch.Facts{Title: unit.Directory}
}

func (r ruledType) PlaceUnit(_ context.Context, request batch.Request, unit inspect.Unit, _ works.Identified[string]) (*library.Placement, error) {
	r.placedIn[unit.Directory] = request.CategoryID
	return &library.Placement{WorkID: 70}, nil
}

func TestPipeline_TheRulesLibraryIsWhereAUnitIsPlaced(t *testing.T) {
	units, ids := unitsIn("claimed", "unclaimed")
	var visits []string
	placedIn := map[string]int64{}
	fake := ruledType{fakeType: fakeType{units: []works.Identified[string]{committed(ids[0], 1), committed(ids[1], 2)}, visits: &visits}, placedIn: placedIn}
	var told []int64
	pipeline := works.Pipeline[string]{Type: fake, MediaType: "test", AfterPlacing: func(_ context.Context, categoryID, _ int64) { told = append(told, categoryID) }}
	var asked []int64
	route := func(_ context.Context, unitID int64, facts batch.Facts) int64 {
		asked = append(asked, unitID)
		if facts.Title == "claimed" {
			return 9
		}
		return 0
	}
	if _, err := pipeline.ImportBatch(t.Context(), batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, Route: route}); err != nil {
		t.Fatal(err)
	}
	if want := map[string]int64{"claimed": 9, "unclaimed": 3}; !reflect.DeepEqual(placedIn, want) {
		t.Errorf("placed in %v, want %v", placedIn, want)
	}
	if !reflect.DeepEqual(told, []int64{9, 3}) || !reflect.DeepEqual(asked, ids) {
		t.Errorf("told %v of units asked %v", told, asked)
	}
}

type knownIDs map[string]bool

func (k knownIDs) KnownWork(_ context.Context, _, id string) (library.KnownWorkNaming, bool, error) {
	return library.KnownWorkNaming{}, k[id], nil
}

// With adding unknown items off, an item nothing tracks waits with the library it was routed to; a tracked one, or one
// added while it is on, is placed.
func TestPipeline_AnUntrackedItemWaitsWhenAddingIsOff(t *testing.T) {
	named := works.Identified[string]{
		Decision: library.UnitDecision{UnitID: 1, Decision: library.UnitCommit, Confidence: 1}, Plan: "unit 1",
		External: &model.ExternalID{Provider: "test", ExternalID: "x1", Confidence: 0.92, Title: "Harbour Lights"},
	}
	units, ids := unitsIn("film")
	for _, c := range []struct {
		name    string
		hold    bool
		known   knownIDs
		ensured []string
		want    string
	}{
		{"off", true, knownIDs{}, nil, library.UnitQueue},
		{"off but tracked", true, knownIDs{"x1": true}, []string{"x1"}, library.UnitCommit},
		{"on", false, knownIDs{}, []string{"x1"}, library.UnitCommit},
	} {
		var visits, ensured []string
		fake := ensuringType{
			fakeType: fakeType{units: []works.Identified[string]{named}, visits: &visits, placed: map[string]*library.Placement{"film": {WorkID: 5}}},
			ensured:  &ensured, added: 5,
		}
		result, err := works.Pipeline[string]{Type: fake, Known: c.known}.ImportBatch(t.Context(),
			batch.Request{CategoryID: 3, Units: units, UnitIDs: ids, Unknown: batch.Unknown{Hold: c.hold}})
		if err != nil {
			t.Fatal(err)
		}
		decision := result.Decisions[0]
		if decision.Decision != c.want || !slices.Equal(ensured, c.ensured) {
			t.Errorf("%s: %s with %v added, want %s with %v", c.name, decision.Decision, ensured, c.want, c.ensured)
		}
		if c.want == library.UnitQueue && (decision.Reason != works.ReasonUnknownItem || !strings.Contains(decision.CandidatesJSON, `"title":"Harbour Lights"`)) {
			t.Errorf("%s: held as %q with %s, want the unknown-item reason and the candidate", c.name, decision.Reason, decision.CandidatesJSON)
		}
	}
}
