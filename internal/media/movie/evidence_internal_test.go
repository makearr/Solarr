package movie

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

func TestALengthThatAgreesOutweighsAWrongYearForOneFilmOnly(t *testing.T) {
	info := parsemovie.Info{Title: "Blue Harbor", Year: 2001}
	film := Candidate{Title: "Blue Harbor", Year: 2008}
	scored := func(candidate Candidate, lengthRatio float64, sole bool) *model.Fit {
		fit := &model.Fit{Score: 0.8, Contradiction: "year"}
		weigh(fit, filmSignals(info, candidate, lengthRatio), sole)
		return fit
	}
	if fit := scored(film, 1.0, true); fit.Contradiction != "" || fit.Score < model.ClearLeadFloor {
		t.Errorf("same length, only film of the title: %+v; want it placeable", fit)
	}
	if fit := scored(film, 1.0, false); fit.Contradiction != "year" {
		t.Errorf("two films of the title: %+v; want the year to keep speaking", fit)
	}
	if fit := scored(film, 1.2, true); fit.Contradiction != "year" || fit.Score >= model.ClearLeadFloor {
		t.Errorf("another length: %+v; want it left to a person", fit)
	}
}
