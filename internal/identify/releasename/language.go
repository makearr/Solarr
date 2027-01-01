package releasename

import "strings"

// languageTags are the words a release adds after a title to say which language it carries.
var languageTags = map[string]bool{
	"french": true, "truefrench": true, "vof": true, "vff": true, "vfq": true, "vfi": true, "vostfr": true, "german": true, "nordic": true,
	"swedish": true, "danish": true, "norwegian": true, "finnish": true, "dutch": true, "italian": true, "spanish": true,
	"latino": true, "castellano": true, "portuguese": true, "dual": true, "multi": true, "russian": true, "polish": true, "turkish": true,
}

// soundTags follow a language word in a name's technical tail ("German DL AC3"); alone they may be a title's word.
var soundTags = map[string]bool{"dl": true, "ml": true, "ac3": true, "ac3d": true, "eac3": true, "dts": true, "md": true, "ld": true, "dubbed": true}

// WithoutLanguageTail cuts the language and dub words a title ends in ("Title German DL"); the first word always stays.
func WithoutLanguageTail(title string) string {
	words := strings.Fields(title)
	cut := len(words)
	for at := len(words) - 1; at > 0; at-- {
		word := strings.ToLower(strings.Trim(words[at], ".-_()[]"))
		if languageTags[word] {
			cut = at
		} else if !soundTags[word] {
			break
		}
	}
	if cut == len(words) {
		return title
	}
	return strings.Join(words[:cut], " ")
}
