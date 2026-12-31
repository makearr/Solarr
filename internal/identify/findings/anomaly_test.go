package findings

import "testing"

func TestRenamed(t *testing.T) {
	for name, c := range map[string]struct {
		old     string
		oldYear int64
		title   string
		names   []string
		year    int64
		want    bool
	}{
		"another work":             {"Harbour Lights", 1990, "Paper Moth", nil, 2015, true},
		"a shared word":            {"Harbour Lights", 1990, "The Harbour", nil, 2015, false},
		"the old name kept":        {"Harbour Lights", 1990, "Hafenlichter", []string{"Harbour Lights"}, 2015, false},
		"a translation, same year": {"Harbour Lights", 1990, "Hafenlichter", nil, 1991, false},
		"no year to tell":          {"Harbour Lights", 0, "Paper Moth", nil, 2015, false},
	} {
		if got := Renamed(c.old, c.oldYear, c.title, c.names, c.year); got != c.want {
			t.Errorf("%s = %v", name, got)
		}
	}
}

func TestEvaluateWork(t *testing.T) {
	failing := func(work WorkFacts) (out []Key) {
		for _, verdict := range EvaluateWork(work) {
			if verdict.Failing {
				out = append(out, verdict.Check)
			}
		}
		return out
	}
	if got := failing(WorkFacts{Year: 1700, CurrentYear: 2026, ListedMs: 6_000_000, MeasuredMs: 1_000_000}); len(got) != 2 {
		t.Errorf("an impossible year and a sixth of the length = %v", got)
	}
	if got := failing(WorkFacts{Year: 2030, CurrentYear: 2026, ListedMs: 6_000_000, MeasuredMs: 5_500_000}); got != nil {
		t.Errorf("an announced year and a near length = %v", got)
	}
	if got := failing(WorkFacts{Year: 2040, CurrentYear: 2026}); len(got) != 1 {
		t.Errorf("a year beyond anything announced = %v", got)
	}
	if got := failing(WorkFacts{CurrentYear: 2026, Parted: true, BadDate: "0001-01-01", ListedMs: 6_000_000, MeasuredMs: 100}); len(got) != 1 {
		t.Errorf("an issue dated before print, its length not judged = %v", got)
	}
	if got := EvaluateWork(WorkFacts{CurrentYear: 2026, ListedMs: 120_000, MeasuredMs: 10_000}); got != nil {
		t.Errorf("unknown year and a short work are judged: %v", got)
	}
}
