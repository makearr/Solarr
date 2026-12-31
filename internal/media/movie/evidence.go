package movie

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

// filmProfile is what each comparison is worth for a film, fitted on the tuning half of a labelled library
// (documentation/internals/recognition.md).
var filmProfile = match.Profile{Bias: -3.01, Weights: map[match.Kind]match.Weight{
	match.KindTitle:   {Agree: 3.89},
	match.KindDate:    {Agree: 2.12, Disagree: 2.27},
	match.KindRuntime: {Agree: 2.93, Disagree: 1.61},
}}

const (
	// weighedPerFilm bounds the candidates asked for their running time.
	weighedPerFilm = 4
	// runtimeSpread is how far off a length still says something for the film.
	runtimeSpread = 0.1
	// runtimeCorroborates is the runtime agreement that outweighs a year the name has wrong.
	runtimeCorroborates = 0.7
	// namedClosely is how like the listed title a name must be before other sources are weighed for it: a length never
	// makes up for a title the file does not name.
	namedClosely = 0.9
)

// weighRuntimes scores the likeliest hits again with the file's length beside the name: two sources that agree
// outweigh one that does not. A hit whose length no source gives keeps the score of its name.
func (r Resolver) weighRuntimes(ctx context.Context, categoryID int64, candidates []Candidate, out []model.Identification, info parsemovie.Info) {
	if info.DurationSec < 60 {
		return
	}
	order := make([]int, len(out))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(out[b].Fit.Score, out[a].Fit.Score) })
	namesakes := 0
	for _, candidate := range candidates {
		if titleSimilarity(info, candidate) >= namedClosely {
			namesakes++
		}
	}
	for _, index := range order[:min(weighedPerFilm, len(order))] {
		if titleSimilarity(info, candidates[index]) < namedClosely {
			continue
		}
		listed, err := r.Service.FetchFor(ctx, categoryID, IDs{TMDB: candidates[index].TMDBID, IMDb: candidates[index].IMDbID})
		if err != nil || listed.RuntimeMin <= 0 {
			continue
		}
		// Between namesakes a year that names none of them stays a person's question.
		weigh(out[index].Fit, filmSignals(info, candidates[index], float64(info.DurationSec)/float64(listed.RuntimeMin*60)), namesakes == 1)
	}
}

// titleSimilarity is how like the listed title the closest reading of the name is.
func titleSimilarity(info parsemovie.Info, candidate Candidate) float64 {
	similarity := 0.0
	for _, claimed := range append([]string{info.Title}, info.AllTitles...) {
		for _, listed := range []string{candidate.Title, candidate.OriginalTitle} {
			if claimed != "" && listed != "" {
				similarity = max(similarity, match.TitleSimilarity(claimed, listed))
			}
		}
	}
	return similarity
}

// filmSignals compares one hit with what the name says and how long the file runs against its listed length.
func filmSignals(info parsemovie.Info, candidate Candidate, lengthRatio float64) []match.Signal {
	similarity := titleSimilarity(info, candidate)
	signals := []match.Signal{
		{Kind: match.KindTitle, Source: match.SourceName, Agreement: similarity * similarity * similarity, Reliability: 1},
		{Kind: match.KindRuntime, Source: match.SourceProbe, Agreement: max(0, 1-math.Abs(lengthRatio-1)/runtimeSpread), Reliability: 1},
	}
	if info.Year > 0 && candidate.Year > 0 {
		agreement := 0.0
		switch info.Year - candidate.Year {
		case 0:
			agreement = 1
		case -1, 1:
			agreement = 0.6
		}
		signals = append(signals, match.Signal{Kind: match.KindDate, Source: match.SourceName, Agreement: agreement, Reliability: 1})
	}
	return signals
}

// weigh replaces a name's score with what all the signals say together; a hard contradiction stays one.
func weigh(fit *model.Fit, signals []match.Signal, soleOfTitle bool) {
	verdict := match.Combine(filmProfile, signals)
	fit.Score, fit.Shares = verdict.Confidence, verdict.Shares
	if fit.Contradiction == "year" && soleOfTitle && slices.ContainsFunc(signals, func(s match.Signal) bool {
		return s.Kind == match.KindRuntime && s.Agreement >= runtimeCorroborates
	}) {
		fit.Contradiction = ""
	}
}
