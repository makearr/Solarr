package tv

import (
	"context"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

// otherTitles are a search hit's names beyond those the search answered with; none when TMDB cannot be asked.
func (s Service) otherTitles(ctx context.Context, candidate Candidate) []string {
	if s.TMDB == nil || !s.TMDB.Configured() {
		return nil
	}
	id := candidate.TMDBID
	if id == 0 {
		hit, err := s.TMDB.FindByTVDB(ctx, candidate.TVDBID)
		if err != nil {
			return nil
		}
		id = hit.ID
	}
	titles, err := s.TMDB.SeriesTitles(ctx, id)
	if err != nil {
		s.warn("tmdb", id, err)
	}
	return titles
}

// refit scores the hits again by their titles in other languages. A hit raised that way stays unsure where its listed
// title is another hit's too, or carries a country or year the name lacks, and where doubted says so. The answer is the one series another title
// alone names, if there is one.
func (c Resolver) refit(ctx context.Context, candidates []Candidate, guess FolderGuess, offered []model.Identification, doubted func(Candidate) bool) (Candidate, bool) {
	var listed []Candidate
	for _, candidate := range candidates {
		if candidate.TVDBID != 0 || candidate.TMDBID != 0 {
			listed = append(listed, candidate)
		}
	}
	before := make([]float64, len(offered))
	for i := range offered {
		before[i] = offered[i].Fit.Score
	}
	listing := func(i int) match.Facts { return listingOf(listed[i]) }
	named := match.Refit(claimOf(guess), offered, listing, func(i int) []string { return c.Service.otherTitles(ctx, listed[i]) },
		func(i int) bool { return doubted(listed[i]) })
	bare := func(title string) string { return parsetv.CleanTitle(trailingBrackets.ReplaceAllString(title, "")) }
	for i := range offered {
		if offered[i].Fit.Score <= before[i] {
			continue
		}
		namesakes := 0
		for _, candidate := range listed {
			if bare(candidate.Title) == bare(listed[i].Title) {
				namesakes++
			}
		}
		if namesakes > 1 || guess.Year == 0 && qualifierMark.MatchString(listed[i].Title) {
			offered[i].Fit.Unsure = true
		}
	}
	only, ok := match.SoleNamesake(claimOf(guess), offered, listing, named)
	if !ok {
		return Candidate{}, false
	}
	return listed[only], true
}
