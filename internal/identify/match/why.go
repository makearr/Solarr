package match

import (
	"math"

	"github.com/makearr/Solarr/internal/identify/model"
)

// explain records what one comparison did to a fit's score, as the log-odds between the score before and after it.
func explain(fit *model.Fit, kind Kind, agreement, before float64) {
	fit.Shares = append(fit.Shares, model.SignalShare{
		Kind: string(kind), Source: string(SourceName), Agreement: agreement, Reliability: 1,
		Share: logOdds(fit.Score) - logOdds(before),
	})
}

func logOdds(score float64) float64 {
	p := min(max(score, 0.01), 0.99)
	return math.Log(p / (1 - p))
}
