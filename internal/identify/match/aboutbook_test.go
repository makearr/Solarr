package match_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/match"
)

func TestAboutBook(t *testing.T) {
	for _, c := range []struct {
		query, title, credit string
		about                bool
	}{
		{"The Lantern Keeper", "The Lantern Keeper", "Mara Quell", false},
		{"The Lantern Keeper", "Summary of The Lantern Keeper", "Someone", true},
		{"The Lantern Keeper", "Summary: The Lantern Keeper", "Someone", true},
		{"The Lantern Keeper", "The Lantern Keeper: Study Guide", "Someone", true},
		{"The Lantern Keeper", "The Lantern Keeper (Summary)", "Someone", true},
		{"The Lantern Keeper", "The Lantern Keeper - An Unofficial Companion", "Someone", true},
		{"The Lantern Keeper", "An Analysis of Mara Quell's The Lantern Keeper", "Someone", true},
		{"The Lantern Keeper", "A Companion to The Lantern Keeper", "Someone", true},
		{"Lantern", "Lantern Companion", "Someone", true},
		{"The Lantern Keeper", "The Lantern Keeper", "SuperSummary", true},
		{"The Lantern Keeper study guide", "The Lantern Keeper: Study Guide", "Someone", false},
		{"lantern summary", "Summary: Lantern", "Someone", false},
		// Books that only sound like one.
		{"The Companion", "The Companion", "Mara Quell", false},
		{"Summary Justice", "Summary Justice", "Mara Quell", false},
		{"justice", "Summary Justice", "Mara Quell", false},
		{"the lady", "The Lady's Companion", "Mara Quell", false},
		{"lantern", "Analysis and the Lantern", "Mara Quell", false},
		{"Quell", "The Quell Companions", "Mara Quell", false},
		{"lantern", "The Lantern Keeper: A Novel", "Mara Quell", false},
		{"lantern", "The Lantern Keeper (with a reading guide)", "Mara Quell", false},
	} {
		if got := match.AboutBook(c.query, c.title, c.credit); got != c.about {
			t.Errorf("AboutBook(%q, %q, %q) = %v", c.query, c.title, c.credit, got)
		}
	}
}
