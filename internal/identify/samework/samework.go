// Package samework says whether two works a source lists under two ids are one work (documentation/reference/duplicate-works.md).
package samework

import (
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Level is how sure two works are one.
type Level int

// The levels, weakest first. Version names one work in another edition or packaging, which is folded as a sub-item.
const (
	Other Level = iota
	Weak
	Version
	Same
)

// Reason is one fact a verdict rests on.
type Reason string

// The facts a pair is called the same for, and those that keep a pair with one title apart or unsure.
const (
	SameCast      Reason = "cast"
	SameOrg       Reason = "studio"
	SameRuntime   Reason = "runtime"
	SameMaker     Reason = "author"
	OtherYear     Reason = "year"
	OtherDate     Reason = "release_date"
	OtherCast     Reason = "other_cast"
	OtherRuntime  Reason = "other_runtime"
	OtherStudio   Reason = "other_studio"
	OtherTracks   Reason = "other_tracks"
	OtherForm     Reason = "other_form"
	Disambiguated Reason = "disambiguated"
	MakerName     Reason = "maker_name"
	SameYear      Reason = "same_year"
	CastAsTitle   Reason = "cast_as_title"
	Compilation   Reason = "compilation"
)

// Rule names which agreement made two works one, for the record of a measurement.
type Rule string

// The rules two works are called the same by.
const (
	// AllAgrees is a shared fact with nothing speaking against it.
	AllAgrees Rule = "all_agrees"
	// SharedCasts is one title and most of one cast: shops differ in dates, studios, tags and descriptions.
	SharedCasts Rule = "shared_cast"
	// NumberedTitle is SharedCasts for a numbered part stated with years apart.
	NumberedTitle Rule = "numbered_title"
	// MakerTitle is SharedCasts for a title one record opens with its maker's name.
	MakerTitle Rule = "maker_name"
)

// Verdict is a judged pair.
type Verdict struct {
	Level   Level
	Reasons []Reason
	Rule    Rule
}

// Policy is which facts of a media type tell works apart or bring them together; the zero value never calls two the same.
type Policy struct {
	// MakerIsIdentity says the lead person wrote or performs the work: another one is another work, the same one supports.
	MakerIsIdentity bool
	// CastTellsApart says two casts with nobody in common are two works.
	CastTellsApart bool
	// ReleasesRepeatTitles says one artist reuses a title across releases: another form or year is no lead at all.
	ReleasesRepeatTitles bool
	// SharedCast makes two works of one title and most of one cast one work, whatever else the records state differently.
	SharedCast bool
	// CastContained leaves two casts unsure unless one holds all of the other; CastEqual unless they are the same.
	CastContained, CastEqual bool
	// CastAsTitleUnsure leaves a title made of nothing but its people's names unsure: one person has many such works.
	CastAsTitleUnsure bool
	// OrgsTellUnsure leaves two works with studios and none in common unsure.
	OrgsTellUnsure bool
	// CastSupports, OrgSupports and RuntimeSupports say which shared facts are enough beside title and year.
	CastSupports, OrgSupports, RuntimeSupports bool
	// OrgWithRuntime says a shared studio is enough only together with an agreeing run time.
	OrgWithRuntime bool
	// DaysApart, when set, leaves two works released further apart than it unsure unless the run times agree, or the casts
	// are the same and a run time is unknown: shops state their own dates.
	DaysApart int
}

// Facts is what is known of one work.
type Facts struct {
	ID    int64
	Title string
	// Year is 0 and Date "" when unknown; Date is yyyy-mm-dd.
	Year      int
	Date      string
	RuntimeMs int64
	// Maker is the lead person; MakerNames are the names a title may carry before it (author, director, studio).
	Maker      int64
	MakerName  string
	MakerNames []string
	Cast, Orgs []int64
	CastNames  []string
	// CastKeys are the folded names each of Cast is known by, in the order of PersonKey.
	CastKeys [][]string
	// Kind is the work's form (album, single, live ...); two forms are two works.
	Kind           string
	Disambiguation string
	Tracks         int
}

// generic is how many works of one title make the title say little: beyond it nothing merges and nothing is suggested.
const generic = 6

var (
	// versionEnding names another packaging or cut of the same work, not another work; "live", "remix" and "acoustic" are
	// other recordings and are not here.
	versionEnding = regexp.MustCompile(` (?:(?:the )?(?:collectors|special|limited|deluxe|anniversary|expanded|definitive|ultimate|extended|remastered) (?:edition|version|cut)|single disc(?: edition)?|(?:2|two) disc (?:edition|set)|directors cut|remastered|deluxe)$`)
	// mixEnding is a bracketed mix of a single at the end of a title; "remix" is another recording and does not match.
	mixEnding = regexp.MustCompile(`(?i)\s*[(\[][^()\[\]]*\bmix\b[^()\[\]]*[)\]]\s*$`)
	// compilation is a title every artist's label reuses for another selection.
	compilation = regexp.MustCompile(`\b(?:best of|greatest hits|very best|essential|anthology|collection)\b`)
	// numbered is a title ending in the number of a part.
	numbered = regexp.MustCompile(` [0-9]+$`)
	// firstPart is the "1" a first part may carry or leave out.
	firstPart = regexp.MustCompile(` 1$`)
)

// PersonKey folds a name so that two spellings of it are equal; "" for one that is nothing.
func PersonKey(name string) string {
	return strings.ReplaceAll(titlekey.Fold(name, titlekey.Words), " ", "")
}

// Keys are what a title is compared by: strong for titles that are one name, weak also without a leading maker's name,
// and base without the words naming a version. Weak and base are "" when they add nothing.
func Keys(title string, makers []string) (strong, weak, base string) {
	strong = firstPart.ReplaceAllString(titlekey.Fold(title, titlekey.Words), "")
	for _, maker := range makers {
		words := strings.Fields(titlekey.Fold(maker, titlekey.Words))
		if len(words) == 0 {
			continue
		}
		prefixes := []string{strings.Join(words, " ")}
		if last := words[len(words)-1]; len(words) > 1 && len(last) > 2 {
			prefixes = append(prefixes, last)
		}
		for _, prefix := range prefixes {
			// "Maker's Title": the apostrophe is gone by now.
			if rest, ok := strings.CutPrefix(strong, prefix+"s "); ok && weak == "" && rest != "" {
				weak = rest
			}
		}
	}
	if cut := versionEnding.ReplaceAllString(strong, ""); cut != strong {
		base = firstPart.ReplaceAllString(cut, "")
	} else if unmixed := mixEnding.ReplaceAllString(title, ""); unmixed != title {
		base = firstPart.ReplaceAllString(titlekey.Fold(unmixed, titlekey.Words), "")
	}
	return strong, weak, base
}

// Unstated says neither work states the year or form that would tell a release from another of its title.
func Unstated(policy Policy, a, b Facts) bool {
	return policy.ReleasesRepeatTitles && a.Year == 0 && b.Year == 0 && a.Kind == "" && b.Kind == ""
}

// Judge says whether a and b, whose titles share a key, are one work. group is how many works carry that title.
func Judge(policy Policy, a, b Facts, group int) Verdict {
	aStrong, aWeak, aBase := Keys(a.Title, a.MakerNames)
	bStrong, bWeak, bBase := Keys(b.Title, b.MakerNames)
	exact := aStrong != "" && aStrong == bStrong
	weakly := !exact && (aWeak != "" && (aWeak == bStrong || aWeak == bWeak) || bWeak != "" && bWeak == aStrong)
	version := !exact && !weakly && (aBase != "" && aBase == bStrong || bBase != "" && bBase == aStrong || aBase != "" && aBase == bBase)
	if !exact && !weakly && !version {
		return Verdict{}
	}
	if policy.MakerIsIdentity && a.Maker != b.Maker && a.Maker != 0 && b.Maker != 0 {
		return Verdict{}
	}
	// A single and the album of its name are two works; a form only one of them states leaves it to a person.
	if a.Kind != b.Kind && a.Kind != "" && b.Kind != "" {
		return Verdict{}
	}
	yearsApart := a.Year - b.Year
	if yearsApart < 0 {
		yearsApart = -yearsApart
	}
	known := a.Year > 0 && b.Year > 0
	// A remake, and an artist's album named after them, are other works however alike.
	if known && yearsApart > 5 || yearsApart != 0 && selfTitled(a, aStrong) {
		return Verdict{}
	}
	ofA, ofB := matched(a, b), matched(b, a)
	shared := ofA > 0
	if policy.CastTellsApart && len(a.Cast) > 0 && len(b.Cast) > 0 && !shared {
		return Verdict{}
	}
	if policy.ReleasesRepeatTitles && !version && (a.Kind != b.Kind || a.Year > 0 && b.Year > 0 && a.Year != b.Year ||
		yearsApart == 0 && (a.Year == 0 || b.Year == 0) && (compilation.MatchString(aStrong) || selfTitled(a, aStrong))) {
		return Verdict{}
	}
	var against, support []Reason
	// A catalogue's release without a year, beside another without one, states nothing different.
	bothUndated := policy.ReleasesRepeatTitles && a.Year == 0 && b.Year == 0
	if !known && !bothUndated || known && yearsApart != 0 {
		against = append(against, OtherYear)
	}
	runtimes := a.RuntimeMs > 0 && b.RuntimeMs > 0
	close3 := runtimes && within(a.RuntimeMs, b.RuntimeMs, 3)
	sameCast := len(a.Cast) > 0 && ofA == len(a.Cast) && ofB == len(b.Cast)
	// One cast holds the other where every person of it is found in the other's.
	contained := ofA == len(a.Cast) || ofB == len(b.Cast)
	if policy.DaysApart > 0 && apart(a.Date, b.Date, policy.DaysApart) && !close3 && (!sameCast || runtimes) {
		against = append(against, OtherDate)
	}
	// One studio's film and a scene of it share a title and a performer: the run time tells them apart all the same.
	if runtimes && !within(a.RuntimeMs, b.RuntimeMs, 10) {
		against = append(against, OtherRuntime)
	}
	if len(a.Cast) > 0 && len(b.Cast) > 0 && (policy.CastContained && !contained || policy.CastEqual && !sameCast) {
		against = append(against, OtherCast)
	}
	if policy.OrgsTellUnsure && len(a.Orgs) > 0 && len(b.Orgs) > 0 && !overlaps(a.Orgs, b.Orgs) {
		against = append(against, OtherStudio)
	}
	if policy.CastAsTitleUnsure && (onlyNames(aStrong, a.CastNames) || onlyNames(bStrong, b.CastNames)) {
		against = append(against, CastAsTitle)
	}
	if policy.MakerIsIdentity && compilation.MatchString(aStrong) && (a.Tracks == 0 || b.Tracks == 0) {
		against = append(against, Compilation)
	}
	if a.Tracks > 0 && b.Tracks > 0 && !within(int64(a.Tracks), int64(b.Tracks), 20) {
		against = append(against, OtherTracks)
	}
	if a.Kind != b.Kind {
		against = append(against, OtherForm)
	}
	if a.Disambiguation != b.Disambiguation {
		against = append(against, Disambiguated)
	}
	if weakly {
		against = append(against, MakerName)
	}
	if policy.CastSupports && shared {
		support = append(support, SameCast)
	}
	org := overlaps(a.Orgs, b.Orgs)
	if org && (policy.OrgSupports || policy.OrgWithRuntime && close3) {
		support = append(support, SameOrg)
	}
	if policy.RuntimeSupports && close3 {
		support = append(support, SameRuntime)
	}
	if policy.MakerIsIdentity && a.Maker != 0 && a.Maker == b.Maker && !nobody(a.MakerName) {
		support = append(support, SameMaker)
	}
	switch {
	case version:
		return Verdict{Level: Version, Reasons: append(support, against...)}
	// A title many works share is no lead worth a person's time.
	case group > generic:
		return Verdict{}
	case len(support) > 0 && len(against) == 0:
		return Verdict{Level: Same, Reasons: support, Rule: AllAgrees}
	}
	// Two titles that each lose a different maker's name are two makers' works of one series.
	sameName := exact || aWeak == bStrong || bWeak == aStrong
	if rule := sharedCast(policy, a, b, aStrong, weakly); sameName && rule != "" {
		return Verdict{Level: Same, Reasons: support, Rule: rule}
	}
	// A suggestion is worth a person's time only with something beside the title, and nothing that plainly speaks of two.
	sameYear := known && yearsApart == 0
	facts := shared || org || close3 || !policy.ReleasesRepeatTitles && policy.MakerIsIdentity && a.Maker != 0 && a.Maker == b.Maker ||
		policy.ReleasesRepeatTitles && a.Maker != 0 && a.Maker == b.Maker || sameYear && specific(aStrong, group)
	// Far longer or shorter is a scene beside its film; years apart need the length or a second shared person.
	apartly := slices.Contains(against, OtherRuntime) && (!shared || !within(a.RuntimeMs, b.RuntimeMs, 25)) ||
		known && yearsApart > 1 && !close3 && ofA < 2 && !policy.MakerIsIdentity ||
		slices.Contains(against, CastAsTitle) && (slices.Contains(against, OtherRuntime) || slices.Contains(against, OtherDate))
	if !facts || apartly {
		return Verdict{}
	}
	var leads []Reason
	if shared {
		leads = append(leads, SameCast)
	}
	if org {
		leads = append(leads, SameOrg)
	}
	if close3 {
		leads = append(leads, SameRuntime)
	}
	if policy.MakerIsIdentity && a.Maker != 0 && a.Maker == b.Maker {
		leads = append(leads, SameMaker)
	}
	if sameYear {
		leads = append(leads, SameYear)
	}
	return Verdict{Level: Weak, Reasons: append(leads, against...)}
}

// sharedCast answers the rule by which the casts of two works of one title make them one, "" for none.
func sharedCast(policy Policy, a, b Facts, key string, weakly bool) Rule {
	if !policy.SharedCast {
		return ""
	}
	fewer, more, ofFewer := len(a.Cast), len(b.Cast), matched(a, b)
	if more < fewer {
		fewer, more, ofFewer = more, fewer, matched(b, a)
	}
	runtimes := a.RuntimeMs > 0 && b.RuntimeMs > 0
	switch {
	case ofFewer < 2 || 2*ofFewer < fewer:
		return ""
	// Far longer or shorter is a scene beside its film.
	case runtimes && !within(a.RuntimeMs, b.RuntimeMs, 10):
		return ""
	// Without both lengths a scene's few people must not pass for most of a film's.
	case !runtimes && 2*ofFewer < more:
		return ""
	// A title of nothing but its people's names is one of many of theirs.
	case (onlyNames(key, a.CastNames) || onlyNames(key, b.CastNames)) && (!runtimes || !within(a.RuntimeMs, b.RuntimeMs, 3)) && (a.Date == "" || a.Date != b.Date):
		return ""
	}
	years := a.Year - b.Year
	switch {
	case a.Year == 0 || b.Year == 0 || years == 0:
		if weakly {
			return MakerTitle
		}
		return SharedCasts
	// Shops date a numbered part years apart; another work of the title would carry another number.
	case !weakly && numbered.MatchString(key):
		return NumberedTitle
	}
	return ""
}

// specific says a title is long and rare enough that it and the year alone are a lead.
func specific(key string, group int) bool {
	return len(key) >= 12 && len(strings.Fields(key)) >= 3 && group <= 3
}

// Strength orders suggestions: what agrees counts up, what stands against it down.
func Strength(reasons []Reason) (score int) {
	for _, reason := range reasons {
		switch reason {
		case SameCast, SameRuntime:
			score += 3
		case SameOrg, SameMaker, SameYear:
			score += 2
		case OtherRuntime:
			score -= 3
		default:
			score--
		}
	}
	return score
}

// onlyNames says a title is its people's names, their first names and the words joining them.
func onlyNames(key string, names []string) bool {
	known := map[string]bool{"and": true, "in": true, "with": true, "solo": true}
	for _, name := range names {
		for _, word := range strings.Fields(titlekey.Fold(name, titlekey.Words)) {
			known[word] = true
		}
	}
	words := strings.Fields(key)
	return len(words) > 0 && !slices.ContainsFunc(words, func(word string) bool { return !known[word] })
}

// nobody is a catalogue's stand-in for an unknown or mixed maker, which two works may share without being one.
func nobody(name string) bool {
	switch strings.ToLower(name) {
	case "", "[unknown]", "unknown", "various artists", "various", "[anonymous]", "[traditional]", "[no artist]":
		return true
	}
	return false
}

// matched counts a's people found in b's cast, by person or by a name either is known by.
func matched(a, b Facts) (n int) {
	for at, id := range a.Cast {
		switch {
		case slices.Contains(b.Cast, id):
			n++
		case at < len(a.CastKeys) && slices.ContainsFunc(b.CastKeys, func(keys []string) bool { return sharesKey(a.CastKeys[at], keys) }):
			n++
		case at < len(a.CastNames) && slices.ContainsFunc(b.CastNames, func(name string) bool { return SamePerson(a.CastNames[at], name) }):
			n++
		}
	}
	return n
}

// SamePerson says two names are one person's: equal once folded, or a first name of five letters or more one letter
// apart before the same surname. It is only asked about the people of works already sharing a title.
func SamePerson(a, b string) bool {
	left, right := strings.Fields(titlekey.Fold(a, titlekey.Words)), strings.Fields(titlekey.Fold(b, titlekey.Words))
	if strings.Join(left, "") == strings.Join(right, "") {
		return len(left) > 0
	}
	if len(left) < 2 || len(left) != len(right) || !slices.Equal(left[1:], right[1:]) {
		return false
	}
	return oneLetterApart([]rune(left[0]), []rune(right[0]))
}

func oneLetterApart(a, b []rune) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < 5 || len(b)-len(a) > 1 {
		return false
	}
	at := 0
	for at < len(a) && a[at] == b[at] {
		at++
	}
	if len(a) == len(b) {
		return at < len(a) && slices.Equal(a[at+1:], b[at+1:])
	}
	return slices.Equal(a[at:], b[at+1:])
}

func sharesKey(a, b []string) bool {
	return slices.ContainsFunc(a, func(key string) bool { return slices.Contains(b, key) })
}

func selfTitled(a Facts, key string) bool {
	return a.MakerName != "" && key == titlekey.Fold(a.MakerName, titlekey.Words)
}

func overlaps(a, b []int64) bool {
	return slices.ContainsFunc(a, func(id int64) bool { return slices.Contains(b, id) })
}

func within(a, b int64, percent int64) bool {
	difference := a - b
	if difference < 0 {
		difference = -difference
	}
	return difference*100 <= max(a, b)*percent
}

// apart says two full dates are more than days from each other; a partial or unknown date says nothing.
func apart(a, b string, days int) bool {
	left, leftOK := dayNumber(a)
	right, rightOK := dayNumber(b)
	return leftOK && rightOK && (left-right > days || right-left > days)
}

// dayNumber counts a yyyy-mm-dd date in days, near enough to compare two of them.
func dayNumber(date string) (int, bool) {
	if len(date) < 10 || date[4] != '-' || date[7] != '-' {
		return 0, false
	}
	number := func(text string) (n int) {
		for _, r := range text {
			n = n*10 + int(r-'0')
		}
		return n
	}
	return number(date[:4])*365 + number(date[5:7])*30 + number(date[8:10]), true
}
