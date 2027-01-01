package batch

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
)

func TestRejectedReason(t *testing.T) {
	short := model.Rejection{Rule: "sample", Field: "runtime", Got: "2 min", Wanted: "45 min"}
	plain := model.Rejection{Rule: "sample", Field: "runtime", Got: "a sample", Wanted: "a full-length file"}
	for name, test := range map[string]struct {
		rejections         []model.Rejection
		reason, text, logs string
	}{
		"one rule once": {
			[]model.Rejection{plain, plain},
			`REFUSED|rules|[{"rule":"sample"}]`,
			"refused by the import rules: sample", "tv: refused by the import rules: sample",
		},
		"the lengths are kept": {
			[]model.Rejection{plain, short, {Rule: "no-audio"}},
			`REFUSED|rules|[{"rule":"sample","got":"2 min","wanted":"45 min"},{"rule":"no-audio"}]`,
			"refused by the import rules: length does not fit: file 2 min, expected 45 min, no-audio",
			"tv: refused by the import rules: length does not fit: file 2 min, expected 45 min, no-audio",
		},
		"the audio check keeps its sentence": {
			[]model.Rejection{{Rule: model.RuleAudioCorrupt, Got: "a.flac: 3 decode errors"}},
			"the audio check failed: damaged (a.flac: 3 decode errors)",
			"the audio check failed: damaged (a.flac: 3 decode errors)",
			"the audio check failed: damaged (a.flac: 3 decode errors)",
		},
	} {
		refused := &RejectedError{MediaType: "tv", Rejections: test.rejections}
		if got := refused.Reason(); got != test.reason {
			t.Errorf("%s: Reason = %q, want %q", name, got, test.reason)
		}
		if got := ReasonText(refused.Reason()); got != test.text {
			t.Errorf("%s: ReasonText = %q, want %q", name, got, test.text)
		}
		if got := refused.Error(); got != test.logs {
			t.Errorf("%s: Error = %q, want %q", name, got, test.logs)
		}
	}
	if got := ReasonText("held for review"); got != "held for review" {
		t.Errorf("ReasonText = %q, want it unchanged", got)
	}
}
