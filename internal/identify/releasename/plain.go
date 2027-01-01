package releasename

import (
	"html"
	"regexp"
	"strings"
)

var (
	// joinedDashRe is a long dash written between two words with no space, which separates them as " - " does.
	joinedDashRe = regexp.MustCompile(`(\pL)[–—―](\pL)`)
	dashes       = strings.NewReplacer("‐", "-", "‑", "-", "‒", "-", "–", "-", "—", "-", "―", "-", "−", "-")
)

// Plain is a name as every parser reads it: character codes decoded, and each kind of dash the one releases use.
func Plain(name string) string {
	return dashes.Replace(joinedDashRe.ReplaceAllString(html.UnescapeString(name), "$1 - $2"))
}
