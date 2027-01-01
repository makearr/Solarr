package score

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestPrereleaseSourcesAreRefusedUnlessAllowed(t *testing.T) {
	offered := func(source string) Facts {
		return Facts{Release: ReleaseFacts{Protocol: "usenet"}, File: FileFacts{Source: source}}
	}
	for name, run := range map[string]struct {
		profile Profile
		facts   Facts
		want    model.Outcome
	}{
		"refused by default":       {Profile{}, offered("cam"), model.OutcomeReject},
		"allowed by name":          {Profile{Require: Requirements{AllowSources: []string{"cam"}}}, offered("cam"), model.OutcomeAccept},
		"another one allowed":      {Profile{Require: Requirements{AllowSources: []string{"cam"}}}, offered("telesync"), model.OutcomeReject},
		"ranked counts as allowed": {Profile{Tiers: map[string][][]string{"source": {{"webdl"}, {"brdisk"}}}}, offered("brdisk"), model.OutcomeAccept},
		"ordinary source":          {Profile{}, offered("webdl"), model.OutcomeAccept},
		"a held file keeps":        {Profile{}, Facts{File: FileFacts{Source: "cam"}}, model.OutcomeAccept},
	} {
		if got := Evaluate(run.profile, run.facts, nil).Outcome; got != run.want {
			t.Errorf("%s: %v, want %v", name, got, run.want)
		}
	}
}
