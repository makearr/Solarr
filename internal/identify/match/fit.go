package match

import (
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Facts is what a file says, or what a provider lists, of one work. A blank field says nothing.
type Facts struct {
	// Titles are the names it goes by, the main one first.
	Titles []string
	// Date is "yyyy", "yyyy-mm" or "yyyy-mm-dd".
	Date string
	// Maker is the studio, author or artist.
	Maker   string
	Seconds int
}

const (
	exactTitleFit = 0.8
	// formlessSimilarity is a title exact but for "The Movie" or "The Series".
	formlessSimilarity = 0.99
	// madeThatDayFit is what the same maker on the same day is worth before the title says anything.
	madeThatDayFit = 0.85
	// A length outside these shares of the listed one is another cut or another work.
	shortestLength, longestLength = 0.6, 1.6
)

// Fit scores how well a listing matches the claim, the one scale the clear-lead rule compares.
func Fit(claim, listing Facts) *model.Fit {
	similarity, name, title := 0.0, "", ""
	numbersDiffer := true
	for _, listed := range listing.Titles {
		if listed == "" {
			continue
		}
		for _, claimed := range claim.Titles {
			if claimed == "" {
				continue
			}
			similarity = max(similarity, TitleSimilarity(claimed, listed))
			if titlekey.SameButForForm(claimed, listed) {
				// A little under the exact title, so a work named exactly still leads.
				similarity = max(similarity, formlessSimilarity)
			}
			numbersDiffer = numbersDiffer && differentNumbers(normalizeTitle(claimed), normalizeTitle(listed))
		}
		if name == "" {
			name, title = normalizeTitle(listed), listed
		}
	}
	// Cubed, so only a near title stays near: a longer title that merely holds the claimed one falls away.
	fit := &model.Fit{Score: exactTitleFit * similarity * similarity * similarity, Work: name, Title: title}
	explain(fit, KindTitle, similarity, 0.5)
	if numbersDiffer && name != "" {
		fit.Contradiction = "number"
		explain(fit, KindNumber, 0, fit.Score)
	}
	year, listedYear := yearOf(claim.Date), yearOf(listing.Date)
	if year != 0 {
		fit.Work += "|" + strconv.Itoa(listedYear)
	}
	sameMaker := false
	if claim.Maker != "" && listing.Maker != "" {
		if sameMaker = TitleSimilarity(claim.Maker, listing.Maker) >= 0.85; !sameMaker {
			fit.Contradiction = "maker"
			explain(fit, KindMaker, 0, fit.Score)
		}
	}
	dateAgreement, dated, before := 1.0, year != 0 && listedYear != 0, fit.Score
	switch {
	case year == 0 || listedYear == 0:
	case len(claim.Date) >= 10 && strings.HasPrefix(listing.Date, claim.Date):
		fit.Score += 0.15
		if sameMaker {
			fit.Score = max(fit.Score, madeThatDayFit+0.1*similarity)
		}
	case len(claim.Date) >= 7 && strings.HasPrefix(listing.Date, claim.Date[:7]), len(claim.Date) == 4 && year == listedYear:
		// A month or a bare year is partial evidence: enough to lead with, not to place by itself.
		fit.Score += 0.08
	case year == listedYear:
		dateAgreement = 0.5
	case year-listedYear == 1 || listedYear-year == 1:
		fit.Score, dateAgreement = fit.Score+0.05, 0.5
	default:
		fit.Contradiction, dateAgreement = "year", 0
	}
	if dated {
		explain(fit, KindDate, dateAgreement, before)
	}
	if sameMaker {
		before = fit.Score
		fit.Score += 0.1
		explain(fit, KindMaker, 1, before)
	}
	if claim.Seconds > 0 && listing.Seconds > 0 {
		if ratio := float64(claim.Seconds) / float64(listing.Seconds); ratio < shortestLength || ratio > longestLength {
			fit.Contradiction = "length"
			explain(fit, KindRuntime, 0, fit.Score)
		} else {
			explain(fit, KindRuntime, 1, fit.Score)
		}
	}
	fit.Score = min(fit.Score, 0.99)
	return fit
}

func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return year
}
