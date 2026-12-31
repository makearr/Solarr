package findings

import (
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Accepted is the resolution of a held change a person accepted: the same change then applies.
const Accepted = "accepted"

// Renamed says a refresh reads like another work under the same id: the new title shares no word with the old one, the
// old one is among none of the new names, and the year moved too. A translation or a respelling keeps one of the three.
func Renamed(oldTitle string, oldYear int64, newTitle string, newNames []string, newYear int64) bool {
	if oldYear == 0 || newYear == 0 || max(oldYear-newYear, newYear-oldYear) <= 1 {
		return false
	}
	old := titlekey.Fold(oldTitle, titlekey.WordsNoArticle)
	if old == "" {
		return false
	}
	words := strings.Fields(old)
	for _, name := range append([]string{newTitle}, newNames...) {
		key := titlekey.Fold(name, titlekey.WordsNoArticle)
		if slices.ContainsFunc(strings.Fields(key), func(word string) bool { return slices.Contains(words, word) }) {
			return false
		}
	}
	return true
}

// The first year of film, and how far ahead a work is announced.
const (
	EarliestYear = 1870
	Announced    = 10
	// A file under half or over twice its listed length is another cut at the least; short works vary more.
	runtimeLeast, runtimeMost = 0.5, 2.0
	shortestJudged            = 10 * 60 * 1000
)

// WorkFacts is what the anomaly checks read of one work with files; a zero is unknown.
type WorkFacts struct {
	Year, CurrentYear    int64
	ListedMs, MeasuredMs int64
	// Parted is a work of episodes or issues, and BadDate one of their dates outside those years.
	Parted  bool
	BadDate string
}

// EvaluateWork answers the checks that can tell.
func EvaluateWork(work WorkFacts) []Verdict {
	var out []Verdict
	if work.Year != 0 || work.Parted {
		bad := work.Year != 0 && (work.Year < EarliestYear || work.Year > work.CurrentYear+Announced)
		evidence := []Fact{{"year", strconv.FormatInt(work.Year, 10)}}
		if !bad && work.BadDate != "" {
			evidence = []Fact{{"year", work.BadDate}}
		}
		out = append(out, Verdict{Check: DateImpossible, Failing: bad || work.BadDate != "", Evidence: evidence})
	}
	if !work.Parted && work.ListedMs >= shortestJudged && work.MeasuredMs > 0 {
		share := float64(work.MeasuredMs) / float64(work.ListedMs)
		out = append(out, Verdict{Check: RuntimeImplausible, Failing: share < runtimeLeast || share > runtimeMost,
			Evidence: []Fact{{"measured", clockText(work.MeasuredMs)}, {"known", clockText(work.ListedMs)}}})
	}
	return out
}

// The facts that carry a source's id of the title a switched file would move to, and of the one it is on. They are for
// the action, not for reading.
const (
	FactNewID = "id_new"
	FactOldID = "id_old"
)

// ID is one source's id of a title.
type ID struct{ Provider, ExternalID string }

// IDFact keeps a source's id as evidence; no provider name holds a space.
func IDFact(key, provider, externalID string) Fact {
	return Fact{Key: key, Value: provider + " " + externalID}
}

// IDs are the ids the evidence keeps under key.
func IDs(evidence []Fact, key string) []ID {
	var ids []ID
	for _, fact := range evidence {
		if provider, externalID, found := strings.Cut(fact.Value, " "); found && fact.Key == key {
			ids = append(ids, ID{provider, externalID})
		}
	}
	return ids
}

// Hidden says a fact is not for a person to read.
func Hidden(fact Fact) bool { return fact.Key == FactNewID || fact.Key == FactOldID }
