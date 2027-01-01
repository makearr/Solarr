package movie

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

func TestASearchRefusesATrailerAndTakesAFilmWithItsExtras(t *testing.T) {
	want := wanted{title: "Zorblats", year: 2009, titles: parsetv.CleanTitleSet("Zorblats", nil)}
	for title, refused := range map[string]bool{
		"Zorblats (2009) Trailer 2 1080p WEB-DL x264-GRP":          true,
		"Zorblats (2009) The Ultimate Cut + Featurettes 1080p-GRP": false,
		"Zorblats.2009.1080p.BluRay.x264-GRP":                      false,
	} {
		release, taken := movieSpec{}.Read(want, indexer.RawItem{Title: title}, judge.Conn{}, time.Time{})
		if !taken {
			t.Errorf("%q is not listed", title)
			continue
		}
		decision := model.Decision{Outcome: model.OutcomeAccept}
		if release.Plausible != nil {
			release.Plausible(&decision)
		}
		if got := decision.Outcome == model.OutcomeReject; got != refused {
			t.Errorf("%q refused = %t", title, got)
		}
		if refused && (len(decision.Rejections) != 1 || decision.Rejections[0].Rule != model.RuleBonusMaterial) {
			t.Errorf("%q rejections = %+v", title, decision.Rejections)
		}
	}
}
