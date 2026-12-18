package subtitlefile

import "slices"

// Preference says how forced or hearing-impaired tracks count toward a profile.
type Preference string

// The preferences: Ignore never wants or counts such a track, Also wants it besides the regular one (forced only), Only wants nothing else (hearing impaired only), Any counts and accepts either kind.
const (
	Ignore Preference = "ignore"
	Also   Preference = "also"
	Only   Preference = "only"
	Any    Preference = "any"
)

// Rules are what a library wants of each file: its languages in order of preference and how forced and
// hearing-impaired tracks count.
type Rules struct {
	Languages       []string
	Forced          Preference
	HearingImpaired Preference
}

// Want is one subtitle a file lacks.
type Want struct {
	Language string
	Forced   bool
}

// Missing lists what the rules want that the file's tracks do not give, in the rules' language order. A track counts for
// a language when it is of it, is forced exactly when wanted forced, and its hearing-impaired mark fits the preference
// (Ignore and Only: it must not, respectively must, be one; Any takes either).
func Missing(rules Rules, have []Track) []Want {
	var missing []Want
	for _, language := range rules.Languages {
		if !slices.ContainsFunc(have, func(track Track) bool { return countsFor(rules, track, language, false) }) {
			missing = append(missing, Want{Language: language})
		}
		if rules.Forced == Also && !slices.ContainsFunc(have, func(track Track) bool { return countsFor(rules, track, language, true) }) {
			missing = append(missing, Want{Language: language, Forced: true})
		}
	}
	return missing
}

func countsFor(rules Rules, track Track, language string, forced bool) bool {
	if track.Language != language || track.Forced != forced {
		return false
	}
	if forced {
		return true
	}
	switch rules.HearingImpaired {
	case Ignore:
		return !track.HearingImpaired
	case Only:
		return track.HearingImpaired
	}
	return true
}
