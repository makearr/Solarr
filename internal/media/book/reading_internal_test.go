package book

import (
	"fmt"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

func TestPickCandidate_AmongReadingsOfOneBookTheKnownOneWins(t *testing.T) {
	info := parsebook.Info{Author: "Mara Quell", Title: "Invented Tale"}
	reading := func(asin string, change func(*Candidate)) Candidate {
		c := Candidate{IDs: IDs{ASIN: asin}, Title: "Invented Tale", Author: "Mara Quell"}
		change(&c)
		return c
	}
	synthetic := reading("B1", func(c *Candidate) { c.Synthetic = true })
	abridged := reading("B2", func(c *Candidate) { c.Abridged, c.Votes = true, 900 })
	little := reading("B3", func(c *Candidate) { c.Votes = 3 })
	known := reading("B4", func(c *Candidate) { c.Votes, c.RuntimeMin = 4000, 600 })
	close := reading("B5", func(c *Candidate) { c.Votes, c.RuntimeMin = 1500, 200 })
	tests := []struct {
		name string
		hits []Candidate
		read parsebook.Info
		want string
	}{
		{"a synthetic voice loses to a person", []Candidate{synthetic, little}, info, "B3"},
		{"an abridged reading loses to a whole one", []Candidate{abridged, little}, info, "B3"},
		{"an abridged copy takes the abridged reading", []Candidate{abridged, little}, parsebook.Info{Author: info.Author, Title: info.Title, Abridged: true}, "B2"},
		{"the far better known one wins", []Candidate{little, known}, info, "B4"},
		{"a near one keeps the source's order", []Candidate{close, known}, info, "B5"},
		{"the running time decides", []Candidate{close, known}, parsebook.Info{Author: info.Author, Title: info.Title, RuntimeMs: 610 * 60_000}, "B4"},
		{"the only one there is stays", []Candidate{synthetic}, info, "B1"},
	}
	for _, test := range tests {
		got, _, ok := pickCandidate(test.hits, test.read)
		if !ok || got.IDs.ASIN != test.want {
			t.Errorf("%s: picked %q (%v), want %q", test.name, got.IDs.ASIN, ok, test.want)
		}
	}
}

func TestConfidenceOf_AContradictingRunningTimeIsNotPlacedByItself(t *testing.T) {
	resolver := Resolver{}
	pick := found{ok: true, confidence: model.FolderExactMatch, picked: Candidate{RuntimeMin: 100}}
	tests := map[string]struct {
		read   parsebook.Info
		placed bool
	}{
		"much longer files":             {parsebook.Info{RuntimeMs: 500 * 60_000}, false},
		"much shorter files":            {parsebook.Info{RuntimeMs: 40 * 60_000}, false},
		"one disc of the set":           {parsebook.Info{RuntimeMs: 40 * 60_000, RuntimePartial: true}, true},
		"one disc longer than the book": {parsebook.Info{RuntimeMs: 500 * 60_000, RuntimePartial: true}, false},
		"another narrator's pace":       {parsebook.Info{RuntimeMs: 120 * 60_000}, true},
		"length not known":              {parsebook.Info{}, true},
	}
	for name, test := range tests {
		if got := model.AcceptsFolderMatch(resolver.confidenceOf(pick, test.read, IDs{}), resolver.Threshold); got != test.placed {
			t.Errorf("%s: placed %v, want %v", name, got, test.placed)
		}
	}
}

func TestRuntimeOf_AddsUpTheFilesAndKnowsALoneDisc(t *testing.T) {
	scanned := func(minutes ...int) batch.MatchRequest {
		request := batch.MatchRequest{Scanned: map[string]batch.ScannedFile{}}
		for i, length := range minutes {
			var observed batch.ScannedFile
			observed.Probe.Measured.Duration = time.Duration(length) * time.Minute
			request.Scanned[fmt.Sprintf("Tale/CD%d/01.mp3", i+1)] = observed
		}
		return request
	}
	matcher := Matcher{Resolver: Resolver{Service: Service{Format: Audiobook}}}
	for name, test := range map[string]struct {
		minutes []int
		files   int
		total   int64
		partial bool
	}{
		"both discs":         {[]int{60, 50}, 2, 110, false},
		"one disc alone":     {[]int{60}, 1, 60, true},
		"a length not known": {[]int{60, 0}, 2, 0, false},
	} {
		request := scanned(test.minutes...)
		var files []inspect.File
		for i := range test.files {
			files = append(files, inspect.File{RelPath: fmt.Sprintf("Tale/CD%d/01.mp3", i+1)})
		}
		total, partial := matcher.runtimeOf(t.Context(), request, files)
		if total != test.total*60_000 || partial != test.partial {
			t.Errorf("%s: %d ms partial %v", name, total, partial)
		}
	}
}
