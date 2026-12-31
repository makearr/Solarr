package match

import (
	"fmt"
	"strconv"
	"strings"
)

// Dimension names, shared between DistancePart.Dimension and Weights keys.
const (
	DimensionExternalID = "external_id"
	DimensionTitle      = "title"
	DimensionYear       = "year"
	// DimensionTrackCount is the one "item count" dimension for every media type:
	// tracks for an album, episodes for a season. Splitting it per media type
	// would duplicate identical distance code for no behavioural difference.
	DimensionTrackCount = "track_count"
	DimensionNumbering  = "numbering"
	DimensionAlias      = "alias"
	DimensionPath       = "path"
)

// Weights lets a caller override section 10.2's default per-dimension weight --
// a dimension not present here falls back to DefaultWeights. Anime needs its own
// numbers; a movie profile does not.
type Weights map[string]float64

// DefaultWeights is section 10.2's table, verbatim.
func DefaultWeights() Weights {
	return Weights{
		DimensionExternalID: 5.0,
		DimensionTitle:      3.0,
		DimensionYear:       2.0,
		DimensionTrackCount: 2.0,
		DimensionNumbering:  2.0,
		DimensionAlias:      1.0,
		DimensionPath:       1.5,
	}
}

func resolveWeights(weights Weights) Weights {
	resolved := DefaultWeights()
	for dimension, weight := range weights {
		resolved[dimension] = weight
	}
	return resolved
}

// Distance is Compute's answer for one candidate: every dimension that had data
// on both sides, and the weighted total (ADR-10 house style -- data, not a
// formatted verdict).
type Distance struct {
	Parts []DistancePart
	Total float64 // sum(distance*weight) / sum(weight) over Parts; lower is better
}

// DistancePart is one dimension's contribution. A dimension with no data on
// either side has no DistancePart at all -- it never appears with a zero weight,
// so Parts always shows exactly what evidence existed.
type DistancePart struct {
	Dimension string
	Distance  float64 // 0 = perfect, 1 = no agreement
	Weight    float64
	Detail    string
	// matched is the alias an alias part agreed on.
	matched string
}

// Compute measures the Distance between a claimed identity and a candidate; a dimension with no data on either side is skipped with its weight, disagreement counts, and nothing comparable gives Total 1.
func Compute(claimed Claimed, candidate Candidate, weights Weights) Distance {
	resolved := resolveWeights(weights)
	var parts []DistancePart

	add := func(part DistancePart, ok bool) {
		if !ok {
			return
		}
		part.Weight = resolved[part.Dimension]
		parts = append(parts, part)
	}

	add(externalIDDistance(claimed.ExternalIDs, candidate.ExternalIDs))
	alias, aliased := aliasDistance(claimed, candidate)
	// A name the work is known by is its title too: judged against the canonical one alone, a matched alias still loses.
	title := candidate.Title
	if aliased && alias.Distance == 0 {
		title = alias.matched
	}
	add(titleDistance(claimed.Title, title))
	add(yearDistance(claimed.Year, candidate.Year))
	add(itemCountDistance(claimed.ItemCount, candidate.ItemCount))
	add(setDistance(DimensionNumbering, claimed.Numbering, candidate.Numbering))
	add(alias, aliased)
	add(setDistance(DimensionPath, claimed.PathSegments, candidate.PathSegments))

	var weightedSum, weightSum float64
	for _, part := range parts {
		weightedSum += part.Distance * part.Weight
		weightSum += part.Weight
	}
	total := 1.0
	if weightSum > 0 {
		total = weightedSum / weightSum
	}
	return Distance{Parts: parts, Total: total}
}

// externalIDDistance only applies when both sides carry at least one external id
// -- a candidate simply lacking any external id is not evidence against it, only
// a disagreeing id is.
func externalIDDistance(claimed, candidate []ExternalID) (DistancePart, bool) {
	if len(claimed) == 0 || len(candidate) == 0 {
		return DistancePart{}, false
	}
	for _, c := range claimed {
		for _, k := range candidate {
			if c.Provider == k.Provider && c.ID == k.ID {
				return DistancePart{Dimension: DimensionExternalID, Distance: 0,
					Detail: fmt.Sprintf("%s %s matched", c.Provider, c.ID)}, true
			}
		}
	}
	return DistancePart{Dimension: DimensionExternalID, Distance: 1,
		Detail: "external id present on both sides but none matched"}, true
}

// titleDistance takes the better (lower-distance) of token-set overlap and
// Jaro-Winkler similarity, per section 10.2.
func titleDistance(claimed, candidate string) (DistancePart, bool) {
	if claimed == "" || candidate == "" {
		return DistancePart{}, false
	}
	cross := crossScript(claimed, candidate)
	claimed, candidate = bridge(claimed, candidate)
	normalizedClaimed, normalizedCandidate := normalizeTitle(claimed), normalizeTitle(candidate)
	similarity, method := bestNormalizedSimilarity(claimed, candidate, normalizedClaimed, normalizedCandidate)
	if distinctive, ok := distinctiveSimilarity(normalizedClaimed, normalizedCandidate); ok && distinctive < similarity {
		similarity, method = distinctive, "distinctive words"
	}
	if differentNumbers(normalizedClaimed, normalizedCandidate) {
		similarity, method = min(similarity, differentNumbersSimilarity), "different numbers"
	}
	// Two writing systems that no reading brings together say nothing about each other.
	if cross && similarity < 1-bridgedPenalty {
		return DistancePart{}, false
	}
	return DistancePart{Dimension: DimensionTitle, Distance: 1 - similarity,
		Detail: fmt.Sprintf("title %.2f %s", similarity, method)}, true
}

// differentNumbersSimilarity caps two titles that differ in their sequel number: "Wijdt Sirtuvz 2" and
// "Wijdt Sirtuvz 3", "The Best of X" and "The Best of X Volume 2", are neighbours in spelling and different albums.
const differentNumbersSimilarity = 0.4

var romanNumerals = map[string]int{"ii": 2, "iii": 3, "iv": 4, "v": 5, "vi": 6, "vii": 7, "viii": 8, "ix": 9, "x": 10}

// sequelNumbers are the standalone numbers of a title: one to three digits or a roman numeral from II, never a
// year and never a disc number. A title with none is the first of its series, so it reads as {1}.
func sequelNumbers(normalized string) map[int]bool {
	tokens := strings.Fields(normalized)
	found := map[int]bool{}
	for index, token := range tokens {
		number, err := strconv.Atoi(token)
		if err != nil || len(token) > 3 {
			number = romanNumerals[token]
		}
		if number == 0 || (index > 0 && discWords[tokens[index-1]]) {
			continue
		}
		found[number] = true
	}
	if len(found) == 0 {
		found[1] = true
	}
	return found
}

var discWords = map[string]bool{"disc": true, "disk": true, "cd": true, "dvd": true}

func differentNumbers(a, b string) bool {
	setA, setB := sequelNumbers(a), sequelNumbers(b)
	if len(setA) != len(setB) {
		return true
	}
	for number := range setA {
		if !setB[number] {
			return true
		}
	}
	return false
}

// bestTitleSimilarity is the shared "best of token-set overlap and Jaro-Winkler"
// comparison behind both titleDistance and TitleSimilarity.
func bestTitleSimilarity(a, b string) (score float64, method string) {
	a, b = bridge(a, b)
	return bestNormalizedSimilarity(a, b, normalizeTitle(a), normalizeTitle(b))
}

// bestNormalizedSimilarity is bestTitleSimilarity for titles already normalised, so a caller that normalised them
// once does not do it again; the raw titles are only for the symbol-only fallback.
func bestNormalizedSimilarity(a, b, normalizedA, normalizedB string) (score float64, method string) {
	// Normalising empties a title of symbols ("+", "÷"): those are equal only as written, never all alike.
	if normalizedA == "" || normalizedB == "" {
		if symbolTitlesEqual(a, b) {
			return 1, "exact"
		}
		return 0, "exact"
	}
	tokenSimilarity := jaccardWords(normalizedA, normalizedB)
	jaroWinklerSimilarity := jaroWinkler(normalizedA, normalizedB)

	score, method = tokenSimilarity, "token-set"
	if jaroWinklerSimilarity > tokenSimilarity {
		score, method = jaroWinklerSimilarity, "jaro-winkler"
	}
	if fusedPrefix(normalizedA, normalizedB) {
		score = min(score, fusedPrefixCap)
	}
	return score, method
}

// fusedPrefixCap keeps a title with a word fused onto the front of the other ("RESail" for "Sail") below the 0.75 title gate.
const fusedPrefixCap = 0.6

// fusedPrefix reports whether one title is the other with letters glued on in front, no word boundary between.
func fusedPrefix(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= 3 && len(a) < len(b) && strings.HasSuffix(b, a) && b[len(b)-len(a)-1] != ' '
}

// descriptorWords say what kind of release a title is, not which one: two soundtracks share "original motion
// picture soundtrack" and are different albums (a Trainspotting release was accepted for Wijdt Sirtuvz 3, 2026-10-02).
var descriptorWords = map[string]bool{
	"the": true, "of": true, "and": true, "from": true, "original": true, "motion": true, "picture": true,
	"soundtrack": true, "music": true, "ost": true, "score": true, "deluxe": true, "edition": true, "expanded": true,
	"remastered": true, "special": true, "version": true, "bonus": true, "tracks": true, "album": true, "cd": true,
	"ep": true, "single": true,
}

// distinctiveSimilarity compares two normalised titles by the words that are not descriptors. ok is false when either
// has none left, in which case the whole title is all there is to compare.
func distinctiveSimilarity(a, b string) (float64, bool) {
	strip := func(normalized string) string {
		var kept []string
		for _, word := range strings.Fields(normalized) {
			if !descriptorWords[word] {
				kept = append(kept, word)
			}
		}
		return strings.Join(kept, " ")
	}
	strippedA, strippedB := strip(a), strip(b)
	if strippedA == "" || strippedB == "" {
		return 0, false
	}
	score, _ := bestNormalizedSimilarity(strippedA, strippedB, strippedA, strippedB)
	return score, true
}

// ExtraDistinctiveWords reports whether claimed holds every distinctive (non-descriptor) word of wanted and at least
// one more: "I Am Happy" for "I Am". It says nothing about whether that matters; the caller decides.
func ExtraDistinctiveWords(wanted, claimed string) bool {
	distinctive := func(title string) map[string]bool {
		words := map[string]bool{}
		for _, word := range strings.Fields(normalizeTitle(title)) {
			if !descriptorWords[word] {
				words[word] = true
			}
		}
		return words
	}
	wantedWords, claimedWords := distinctive(wanted), distinctive(claimed)
	if len(wantedWords) == 0 || len(claimedWords) <= len(wantedWords) {
		return false
	}
	for word := range wantedWords {
		if !claimedWords[word] {
			return false
		}
	}
	return true
}

// TitleSimilarity is section 10.2's title comparison (best of token-set and Jaro-Winkler over normalised titles), exported for callers matching two titles directly, such as tracklist alignment (section 19.6).
func TitleSimilarity(a, b string) float64 {
	score, _ := bestTitleSimilarity(a, b)
	return score
}

// yearDistanceScale is how many years apart before the year dimension saturates
// at maximum distance.
const yearDistanceScale = 5.0

// laterYearFactor is how much a claimed year after the candidate's counts: a reissue carries its
// own later year, as Lidarr accepts (2026-09-29). An earlier year counts fully -- nothing predates
// its own work.
const laterYearFactor = 0.2

func yearDistance(claimed, candidate int) (DistancePart, bool) {
	if claimed == 0 || candidate == 0 {
		return DistancePart{}, false
	}
	diff := claimed - candidate
	factor := laterYearFactor
	if diff < 0 {
		diff, factor = -diff, 1
	}
	distance := min(float64(diff)/yearDistanceScale, 1) * factor
	return DistancePart{Dimension: DimensionYear, Distance: distance,
		Detail: fmt.Sprintf("year %d vs %d", claimed, candidate)}, true
}

// itemCountDistance is relative, not absolute: a difference of one track matters
// far more on a 3-track EP than a 20-track compilation.
func itemCountDistance(claimed, candidate int) (DistancePart, bool) {
	if claimed <= 0 || candidate <= 0 {
		return DistancePart{}, false
	}
	diff := claimed - candidate
	if diff < 0 {
		diff = -diff
	}
	denominator := max(claimed, candidate)
	distance := min(float64(diff)/float64(denominator), 1)
	return DistancePart{Dimension: DimensionTrackCount, Distance: distance,
		Detail: fmt.Sprintf("count %d vs %d", claimed, candidate)}, true
}

// setDistance is a Jaccard distance over whole normalized elements, shared by numbering and path comparisons where the element, not the word, is the unit.
func setDistance(dimension string, claimed, candidate []string) (DistancePart, bool) {
	if len(claimed) == 0 || len(candidate) == 0 {
		return DistancePart{}, false
	}
	claimedSet := normalizeElements(claimed)
	candidateSet := normalizeElements(candidate)

	var intersect int
	for element := range claimedSet {
		if _, ok := candidateSet[element]; ok {
			intersect++
		}
	}
	union := len(claimedSet) + len(candidateSet) - intersect

	var similarity float64
	if union > 0 {
		similarity = float64(intersect) / float64(union)
	}
	return DistancePart{Dimension: dimension, Distance: 1 - similarity,
		Detail: fmt.Sprintf("%d/%d elements agree", intersect, union)}, true
}

func normalizeElements(elements []string) map[string]struct{} {
	set := make(map[string]struct{}, len(elements))
	for _, element := range elements {
		normalized := normalizeTitle(element)
		if normalized == "" {
			continue
		}
		set[normalized] = struct{}{}
	}
	return set
}

// aliasDistance applies only when the candidate carries known aliases at all --
// a work with no recorded alternate titles offers no evidence either way. It
// checks claimed's title and its own alternates against every candidate alias.
func aliasDistance(claimed Claimed, candidate Candidate) (DistancePart, bool) {
	if len(candidate.AlternateTitles) == 0 {
		return DistancePart{}, false
	}

	claimedForms := claimed.AlternateTitles
	if claimed.Title != "" {
		claimedForms = append([]string{claimed.Title}, claimedForms...)
	}

	for _, form := range claimedForms {
		normalized := normalizeTitle(form)
		if normalized == "" {
			continue
		}
		for _, alias := range candidate.AlternateTitles {
			if normalizeTitle(alias) == normalized {
				return DistancePart{Dimension: DimensionAlias, Distance: 0, matched: alias,
					Detail: fmt.Sprintf("alias %q matched", alias)}, true
			}
		}
	}
	return DistancePart{Dimension: DimensionAlias, Distance: 1, Detail: "no alias in common"}, true
}
