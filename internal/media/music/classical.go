package music

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// classicalGenres are the tree's classical names; a genre ending in one of the unambiguous words counts too.
var classicalGenres = map[string]bool{
	"classical": true, "classical music": true, "baroque": true, "opera": true, "romantic": true,
	"contemporary classical": true, "classical crossover": true,
}

var classicalWords = []string{" classical", " baroque", " opera"}

// classicalApplies says an album's files take classical tags under the library's mode.
func classicalApplies(mode, genres string) bool {
	switch mode {
	case settings.ClassicalOn:
		return true
	case settings.ClassicalAuto:
		for genre := range strings.SplitSeq(strings.ToLower(genres), ";") {
			genre = strings.TrimSpace(genre)
			if classicalGenres[genre] {
				return true
			}
			for _, word := range classicalWords {
				// "rock opera" is rock.
				if strings.HasSuffix(genre, word) && genre != "rock opera" {
					return true
				}
			}
		}
	}
	return false
}

// structuredTitle is "Work: II. Movement", the colon or a spaced dash before a roman numeral.
var structuredTitle = regexp.MustCompile(`^(.+?)(?::|\s[–-])\s*([IVXL]+)\.\s+(.+)$`)

// parseMovement reads a work and movement out of a track title, for a recording the source relates to no work.
func parseMovement(title string) (library.RecordingWork, bool) {
	parts := structuredTitle.FindStringSubmatch(title)
	if parts == nil {
		return library.RecordingWork{}, false
	}
	number := romanValue(parts[2])
	if number == 0 {
		return library.RecordingWork{}, false
	}
	return library.RecordingWork{Work: strings.TrimSpace(parts[1]), Number: number, Movement: strings.TrimSpace(parts[3])}, true
}

// romanValue reads a movement number up to XXXIX; anything else is 0, not a number.
func romanValue(roman string) int {
	for value := 1; value < 40; value++ {
		written := strings.Repeat("X", value/10) + []string{"", "I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX"}[value%10]
		if written == roman {
			return value
		}
	}
	return 0
}

// classicalTags are the work and movement fields of one composition.
func classicalTags(composed library.RecordingWork) map[string]string {
	tags := map[string]string{"work": composed.Work, "musicbrainz_workid": composed.WorkID}
	if composed.Number > 0 {
		tags["grouping"] = composed.Work
		tags["movement"] = strconv.Itoa(composed.Number)
		tags["movementname"] = composed.Movement
		if composed.Total > 0 {
			tags["movementtotal"] = strconv.Itoa(composed.Total)
		}
	}
	return tags
}
