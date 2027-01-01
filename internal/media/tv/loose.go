package tv

import (
	"context"
	"log/slog"
	"regexp"

	"github.com/makearr/Solarr/internal/identify/model"
)

// seasonTail is what a pack's or a special's name puts behind the show's: a season said in words, or a quality.
var seasonTail = regexp.MustCompile(`(?i)[ ._-]+(?:(?:[ivxl]+|\d{1,2}(?:st|nd|rd|th)?)[ ._-]+)?` +
	`(?:the[ ._-]+\w+[ ._-]+season|season|2160p|1080p|720p|480p|hdtv|web[ ._-]?(?:dl|rip)|bluray)\b.*$`)

// looseFit is the most a series found by fewer words fits: offered in Review, never placed.
const looseFit = 0.6

// offeredByFewerWords are the series of a name that numbers no episode and found nothing as written.
func (c Resolver) offeredByFewerWords(ctx context.Context, categoryID int64, guess FolderGuess) []model.Identification {
	shorter := seasonTail.ReplaceAllString(guess.Title, "")
	if shorter == "" || shorter == guess.Title {
		return nil
	}
	guess.Title = shorter
	candidates, err := c.search(ctx, categoryID, guess)
	if err != nil {
		c.Logger.Warn("tv series lookup failed", slog.String("title", shorter), slog.Any("error", err))
		return nil
	}
	offered := fitted(candidates, guess, false)
	for i := range offered {
		if fit := offered[i].Fit; fit != nil {
			fit.Score = min(fit.Score, looseFit)
		}
	}
	return offered
}
