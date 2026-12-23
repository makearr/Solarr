package mediatool

import (
	"cmp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/platform/language"
)

// LanguageCode3 answers a two-letter code as the three-letter one a muxer writes; any other text comes back unchanged.
func LanguageCode3(code string) string {
	if three, known := language.Three(code); known {
		return three
	}
	return code
}

// undetermined are the codes that say no language is stated.
var undetermined = map[string]bool{"und": true, "zxx": true, "mul": true, "xxx": true, "": true}

// normaliseLanguage answers a language tag as a two-letter code, or "" when none is stated.
func normaliseLanguage(raw string) string {
	code := strings.ToLower(strings.TrimSpace(raw))
	if undetermined[code] {
		return ""
	}
	return cmp.Or(language.Code(code), code)
}

// LanguageCode answers a language tag or file-name token as a two-letter code, or "" when it is not one that says a language.
func LanguageCode(raw string) string {
	code := normaliseLanguage(raw)
	if len(code) == 2 || len(code) == 3 {
		return code
	}
	return ""
}

// lyricsLanguages reads the language the lyrics are in: ID3's USLT shows up as "lyrics-<code>", a Vorbis
// comment as LYRICS beside a LANGUAGE tag.
func lyricsLanguages(tags Tags) []string {
	var found []string
	add := func(raw string) {
		if code := normaliseLanguage(raw); code != "" && !slices.Contains(found, code) {
			found = append(found, code)
		}
	}
	hasLyrics := false
	for key, value := range tags {
		if value == "" {
			continue
		}
		for _, prefix := range []string{"lyrics-", "unsyncedlyrics-", "unsynced lyrics-"} {
			if strings.HasPrefix(key, prefix) {
				hasLyrics = true
				add(strings.TrimPrefix(key, prefix))
			}
		}
		if key == "lyrics" || key == "unsyncedlyrics" {
			hasLyrics = true
		}
	}
	if hasLyrics && len(found) == 0 {
		add(tags["language"])
	}
	return found
}

// audioLanguages reads the language an audio stream or the file declares.
func audioLanguages(streamLanguages []string, tags Tags) []string {
	var found []string
	for _, raw := range append(streamLanguages, tags["language"]) {
		if code := normaliseLanguage(raw); code != "" && !slices.Contains(found, code) {
			found = append(found, code)
		}
	}
	return found
}
