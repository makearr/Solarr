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
	Unsupported   Reason = "unsupported"
	CastAsTitle   Reason = "cast_as_title"
	Compilation   Reason = "compilation"
)

// Verdict is a judged pair.
type Verdict struct {
	Level   Level
	Reasons []Reason
}

// Policy is which facts of a media type tell works apart or bring them together; the zero value never calls two the same.
type Policy struct {
	// MakerIsIdentity says the lead person wrote or performs the work: another one is another work, the same one supports.
	MakerIsIdentity bool
	// CastTellsApart says two casts with nobody in common are two works.
	CastTellsApart bool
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
	// firstPart is the "1" a first part may carry or leave out.
	firstPart = regexp.MustCompile(` 1$`)
)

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
	shared := overlaps(a.Cast, b.Cast)
	if policy.CastTellsApart && len(a.Cast) > 0 && len(b.Cast) > 0 && !shared {
		return Verdict{}
	}
	var against, support []Reason
	if !known || yearsApart != 0 {
		against = append(against, OtherYear)
	}
	runtimes := a.RuntimeMs > 0 && b.RuntimeMs > 0
	close3 := runtimes && within(a.RuntimeMs, b.RuntimeMs, 3)
	sameCast := len(a.Cast) > 0 && contains(a.Cast, b.Cast) && contains(b.Cast, a.Cast)
	if policy.DaysApart > 0 && apart(a.Date, b.Date, policy.DaysApart) && !close3 && (!sameCast || runtimes) {
		against = append(against, OtherDate)
	}
	// One studio's film and a scene of it share a title and a performer: the run time tells them apart all the same.
	if runtimes && !within(a.RuntimeMs, b.RuntimeMs, 10) {
		against = append(against, OtherRuntime)
	}
	if len(a.Cast) > 0 && len(b.Cast) > 0 &&
		(policy.CastContained && !contains(a.Cast, b.Cast) && !contains(b.Cast, a.Cast) || policy.CastEqual && !sameCast) {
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
	case len(support) == 0:
		return Verdict{Level: Weak, Reasons: append(against, Unsupported)}
	case len(against) > 0:
		return Verdict{Level: Weak, Reasons: against}
	}
	return Verdict{Level: Same, Reasons: support}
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

func contains(all, some []int64) bool {
	return !slices.ContainsFunc(some, func(id int64) bool { return !slices.Contains(all, id) })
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
