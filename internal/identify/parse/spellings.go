package parse

import (
	"regexp"
	"strings"
)

// spellings rewrite what releases write for a technical claim into the one form the vocabulary reads, in order
// (shapes from Lidarr's QualityParser, ATTRIBUTION.md).
var spellings = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)\bwebflac\b`), "WEB~FLAC"},
	// "FLAC24", "FLAC24bit" and "FLAC24-44.1" are the codec and a depth.
	{regexp.MustCompile(`(?i)\b(flac|alac|wav)(16|24|32)(?:[ _.-]?bit\b|\b)`), "$1~${2}bit"},
	{regexp.MustCompile(`(?i)(^|[^a-z0-9])(8|16|24|32)[_.]bit($|[^a-z])`), "$1${2}bit$3"},
	{regexp.MustCompile(`(?i)\b(8|16|24|32)bit(\d{2,3}(?:\.\d)?)khz\b`), "${1}bit~${2}khz"},
	{regexp.MustCompile(`(?i)\b(8|16|24|32)bit[ ]?-[ ]?(44\.1|48|88\.2|96|176\.4|192)\b`), "${1}bit~${2}khz"},
	// Ogg's quality steps as the bitrates they aim at.
	{regexp.MustCompile(`(?i)\bogg(?:[ ._-]?vorbis)?[ ._-]?q(?:uality)?[ ._-]?10\b`), "[OGG/500kbps]"},
	{regexp.MustCompile(`(?i)\bogg(?:[ ._-]?vorbis)?[ ._-]?q(?:uality)?[ ._-]?9\b`), "[OGG/320kbps]"},
	{regexp.MustCompile(`(?i)\bogg(?:[ ._-]?vorbis)?[ ._-]?q(?:uality)?[ ._-]?8\b`), "[OGG/256kbps]"},
	{regexp.MustCompile(`(?i)\bogg(?:[ ._-]?vorbis)?[ ._-]?q(?:uality)?[ ._-]?7\b`), "[OGG/224kbps]"},
	{regexp.MustCompile(`(?i)\bogg(?:[ ._-]?vorbis)?[ ._-]?q(?:uality)?[ ._-]?6\b`), "[OGG/192kbps]"},
	{regexp.MustCompile(`(?i)\bogg(?:[ ._-]?vorbis)?[ ._-]?q(?:uality)?[ ._-]?5\b`), "[OGG/160kbps]"},
	{regexp.MustCompile(`(?i)\bogg[ ._-]vorbis\b`), "OGG"},
	{regexp.MustCompile(`(?i)\bitunes[ ._-]plus[ ._-]aac(?:[ ._-]m4a)?\b`), "AAC~256kbps"},
	{regexp.MustCompile(`(^|\s)@(128|160|192|224|256|320)\b`), "$1${2}kbps"},
	// "-GROUP [TAG]": a tracker's own tag behind the group, sometimes cut off.
	{regexp.MustCompile(`(-[A-Za-z0-9]{2,12}) \[[A-Z]{2,5}\]?$`), "$1"},
	// A ruTracker head: the genre in parentheses before the "[CD]" or "[WEB]" that names the medium.
	{regexp.MustCompile(`(?i)^\([^()]*\)\s*(\[(?:cd|web|lp|vinyl|sacd|tr24)[^\]]*\])`), "$1"},
	{regexp.MustCompile(`\[OF\]`), " "},
	{regexp.MustCompile(`(?i)\[wv\]`), "[WavPack]"},
}

// trackerTagRe is a lower-case word in brackets glued to the technical bracket before it ("[mp3-256-2011][tracker]").
var trackerTagRe = regexp.MustCompile(`(?i)(\[[^\]]*\b(?:mp3|flac|aac|web|cd)\b[^\]]*\])\[[a-z]{3,12}\]$`)

// discographyRe is a discography named by an artist with nothing between ("Artist Discografia Completa").
var discographyRe = regexp.MustCompile(`(?i)^([^-]+?) +(?:discograf(?:i|í)a|discographie|diskografie)(?: +(?:completa|complete|complet|komplett))?\b`)

// groupTwiceRe is "Title-GRP-2005-GRP", saying its group twice.
var groupTwiceRe = regexp.MustCompile(`-([A-Z]{2,6})-((?:19|20)\d\d)-([A-Z]{2,6})$`)

// genreListRe is a closing list of genres ("(Pop-Punk | Alternative Rock)").
var genreListRe = regexp.MustCompile(`\s*\(([^()]*\|[^()]*)\)$`)

// spelled is name with every technical claim written the one way.
func spelled(name string) string {
	name = discographyRe.ReplaceAllString(name, "$1 - Discography")
	name = trackerTagRe.ReplaceAllString(name, "$1")
	if found := groupTwiceRe.FindStringSubmatch(name); found != nil && found[1] == found[3] {
		name = strings.TrimSuffix(name, found[0]) + "-" + found[2] + "-" + found[3]
	}
	if found := genreListRe.FindStringSubmatch(name); found != nil && genreHeading(found[1]) {
		name = strings.TrimSuffix(name, found[0])
	}
	// A word inserted is set off as the name sets its words off, so a dotted name stays one.
	separator := "."
	if strings.ContainsAny(name, " _") {
		separator = " "
	}
	for _, one := range spellings {
		name = one.re.ReplaceAllString(name, strings.ReplaceAll(one.with, "~", separator))
	}
	return strings.TrimSpace(name)
}
