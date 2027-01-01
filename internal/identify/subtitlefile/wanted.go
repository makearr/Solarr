package subtitlefile

import "slices"

// Rules are what is wanted of each file: the library's languages in order of preference, and the kinds its quality
// profile keeps.
type Rules struct {
	Languages []string
	Policy    Policy
}

// Want is one subtitle a file lacks.
type Want struct {
	Language string
	Forced   bool
}

// Missing lists what the rules want that the file's tracks do not give, in the rules' language order. A forced track is
// wanted besides the regular one only when the profile searches for them; a hearing impaired track counts unless it drops those.
func Missing(rules Rules, have []Track) []Want {
	var missing []Want
	for _, language := range rules.Languages {
		if !slices.ContainsFunc(have, func(track Track) bool { return countsFor(rules.Policy, track, language, false) }) {
			missing = append(missing, Want{Language: language})
		}
		if rules.Policy.SearchForced && !slices.ContainsFunc(have, func(track Track) bool { return countsFor(rules.Policy, track, language, true) }) {
			missing = append(missing, Want{Language: language, Forced: true})
		}
	}
	return missing
}

func countsFor(policy Policy, track Track, language string, forced bool) bool {
	if track.Language != language || track.Forced != forced {
		return false
	}
	return forced || !track.HearingImpaired || policy.HearingImpaired != Drop
}

// Preferred says whether a subtitle is of the kind the profile asks for first: Fallback and Drop ask for the regular one,
// Prefer for the hearing impaired one and Keep takes either.
func (p Policy) Preferred(hearingImpaired bool) bool {
	switch p.HearingImpaired {
	case Keep:
		return true
	case Prefer:
		return hearingImpaired
	}
	return !hearingImpaired
}
