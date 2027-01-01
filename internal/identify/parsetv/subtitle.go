package parsetv

import (
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/language"
)

// subtitleLanguage is the language a token between a video's name and a subtitle's extension states, "" when it states none.
func subtitleLanguage(token string) string {
	if token == "pt-br" || token == "ptbr" {
		return "pt-BR"
	}
	return language.Code(token)
}

// IsSubtitleSuffix reports whether what sits between a video's name and a subtitle's extension (".en.forced", "") is only
// language and flag claims, so ".Extended.en" after "Film.2010" marks another video's subtitle.
func IsSubtitleSuffix(middle string) bool {
	stated := false
	for _, token := range strings.FieldsFunc(middle, func(r rune) bool { return r == '.' || r == '_' || r == ' ' }) {
		// A number after the language tells two subtitles alike in all else apart (".en.2").
		if stated && len(token) <= 2 && strings.Trim(token, "0123456789") == "" {
			continue
		}
		switch token = strings.ToLower(token); token {
		case "forced", "sdh", "cc", "hi", "default":
			continue
		}
		if subtitleLanguage(token) == "" {
			return false
		}
		stated = true
	}
	return true
}

// CanonicalSubtitleSuffix rewrites what follows a video's name in a subtitle file (".eng.FORCED.srt") with the two-letter
// language and lower-case flags (".en.forced.srt"); tokens that claim nothing stay as written.
func CanonicalSubtitleSuffix(suffix string) string {
	extension := path.Ext(suffix)
	if filekind.Of(suffix) != filekind.Subtitle {
		return suffix
	}
	middle := strings.TrimPrefix(strings.TrimSuffix(suffix, extension), ".")
	if middle == "" {
		return suffix
	}
	tokens := strings.Split(middle, ".")
	for i, token := range tokens {
		lower := strings.ToLower(token)
		switch lower {
		case "forced", "sdh", "cc", "hi", "default":
			tokens[i] = lower
			continue
		}
		if code := subtitleLanguage(lower); code != "" {
			tokens[i] = code
		}
	}
	return "." + strings.Join(tokens, ".") + strings.ToLower(extension)
}
