package music

import (
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
)

// advisoryScoreDelta is what a matching mark adds to a release's score and an opposite one takes: it ranks, never rejects.
const advisoryScoreDelta = 10

func advisoryWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func advisoryIn(words []string) settings.Advisory {
	explicit := slices.Contains(words, string(settings.AdvisoryExplicit))
	clean := slices.Contains(words, string(settings.AdvisoryClean))
	switch {
	case explicit && !clean:
		return settings.AdvisoryExplicit
	case clean && !explicit:
		return settings.AdvisoryClean
	}
	return ""
}

// advisoryOf reads an edition's own comment, "clean" or "explicit, deluxe".
func advisoryOf(disambiguation string) settings.Advisory {
	return advisoryIn(advisoryWords(disambiguation))
}

// releaseAdvisory reads a release name's mark once the artist's and the album's own words are taken out of it.
func releaseAdvisory(name, artist, album string) settings.Advisory {
	words := advisoryWords(name)
	for _, own := range advisoryWords(artist + " " + album) {
		if at := slices.Index(words, own); at >= 0 {
			words = slices.Delete(words, at, at+1)
		}
	}
	return advisoryIn(words)
}

// withAdvisoryPreference scores a release name against the library's preference.
func withAdvisoryPreference(decision model.Decision, prefer, have settings.Advisory) model.Decision {
	if prefer == "" || have == "" {
		return decision
	}
	delta := float64(advisoryScoreDelta)
	if have != prefer {
		delta = -delta
	}
	decision.Components = append(decision.Components, model.ScoreComponent{Rule: "advisory", Label: "Marked " + string(have), Delta: delta})
	return decision
}

// advisoryMark is the naming token's value.
func advisoryMark(advisory settings.Advisory) string {
	switch advisory {
	case settings.AdvisoryExplicit:
		return "[E]"
	case settings.AdvisoryClean:
		return "[C]"
	}
	return ""
}
