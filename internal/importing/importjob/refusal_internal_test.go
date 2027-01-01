package importjob

import (
	"fmt"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
)

func TestRefusedReasonOfRules(t *testing.T) {
	err := fmt.Errorf("commit: %w", &importbatch.RejectedError{MediaType: "tv", Rejections: []model.Rejection{{Rule: "sample"}, {Rule: "sample"}}})
	if got, want := refusedReason(err), `REFUSED|rules|[{"rule":"sample"}]`; got != want {
		t.Errorf("refusedReason = %q, want %q", got, want)
	}
}
