package match

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Which titles name one recording. The vocabulary and the duration shares are SoulSync's (ATTRIBUTION.md).

// Vouch is what else says two titles are one recording; a provider often leaves a version out of a title.
type Vouch int

const (
	// VouchNone is titles alone: every version word counts.
	VouchNone Vouch = iota
	// VouchAudio is a fingerprint or an album's own context: a live named on one side only is the same recording,
	// MusicBrainz keeping the venue on the release.
	VouchAudio
	// VouchLength is a length that agrees as well: an edit named on one side only is the same recording too.
	VouchLength
)

type versionClass int

const (
	// classOther is a version no vouching excuses: a remix, an instrumental, another language.
	classOther versionClass = iota
	classLive
	classLength
)

// noiseWords describe a pressing and never tell two recordings apart.
var noiseWords = words("remaster remastered remastering album original single mono stereo explicit clean bonus " +
	"track digital deluxe edition anniversary expanded special lp main")

// versionWords mark a qualifier as naming a recording.
var versionWords = words("mix mixes remix remixes remixed rmx live acoustic unplugged instrumental inst karaoke " +
	"demo demos edit extended slowed reverb sped spedup speedup nightcore acapella acappella cappella club mashup " +
	"bootleg cover covers reprise session sessions duet rework dub vip radio alt alternate alternative orchestral " +
	"symphonic piano rerecorded rerecord recorded directo vivo version versions ver interlude intro outro skit " +
	"medley snippet freestyle english japanese german french spanish italian korean chinese size")

// liveWords and lengthWords are the two kinds vouching can excuse.
var (
	liveWords   = words("live recorded directo vivo")
	lengthWords = words("edit extended radio version versions ver")
)

// distinctTrackWords name another track under the same name, so a dash tail holding one is never cut off.
var distinctTrackWords = words("interlude intro outro skit medley snippet freestyle pt part vol ii iii iv vi vii viii")

var (
	tailPadding = words("the a an and or of with de la original official super ultra full new digital track album " +
		"studio master anniversary deluxe special limited expanded reissue up francaise francais italiana italiano " +
		"espanola espanol deutsche english japanese korean")
	performanceWords  = words("live recorded unplugged acoustic session sessions directo vivo")
	venuePrepositions = words("at from in on en desde em ao aus im")
	// fillWords carry nothing inside a qualifier: "Live at the Hall" is "live hall".
	fillWords   = words("the a an at in on from")
	creditWords = words("feat ft featuring with")
)

func words(list string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(list) {
		set[word] = true
	}
	return set
}

// phrases are spelled as one word before the title is split.
var phrases = strings.NewReplacer(
	"re-recorded", "rerecorded", "re recorded", "rerecorded", "sped up", "spedup", "speed up", "spedup", "a cappella", "acapella",
)

// cjkVersions are version words written without spaces; they stand for the English word.
var cjkVersions = strings.NewReplacer(
	"ライブ", " live ", "ライヴ", " live ", "インストゥルメンタル", " instrumental ", "インスト", " instrumental ",
	"オフボーカル", " karaoke ", "カラオケ", " karaoke ", "リミックス", " remix ", "アコースティック", " acoustic ",
	"ヴァージョン", " version ", "バージョン", " version ", "カバー", " cover ", "短縮版", " edit ", "生演奏", " live ",
	"現場", " live ", "现场", " live ", "純音樂", " instrumental ", "纯音乐", " instrumental ", "伴奏版", " karaoke ",
	"伴奏", " karaoke ", "라이브", " live ", "인스트", " instrumental ", "리믹스", " remix ", "노래방", " karaoke ", "반주", " karaoke ",
)

var possessiveVersion = regexp.MustCompile(`(?i)\w['’]s\s+ver(?:sion)?\b`)

var (
	wideDashes = strings.NewReplacer("－", " - ", "〜", "~", "～", "~", "（", "(", "）", ")", "［", "[", "］", "]")
	openers    = map[rune]bool{'(': true, '[': true, '{': true, '「': true, '『': true, '【': true, '〈': true, '《': true}
	closers    = map[rune]bool{')': true, ']': true, '}': true, '」': true, '』': true, '】': true, '〉': true, '》': true}
	tailMarks  = []string{" - ", " – ", " — ", "~"}
)

// splitTitle separates the song from its bracketed qualifiers and its dash or tilde version tails.
func splitTitle(title string) (core string, qualifiers []string) {
	var outside, inside strings.Builder
	depth := 0
	for _, r := range wideDashes.Replace(title) {
		switch {
		case openers[r]:
			depth++
			if depth == 1 {
				inside.Reset()
			}
			outside.WriteRune(' ')
		case closers[r] && depth > 0:
			if depth--; depth == 0 {
				qualifiers = append(qualifiers, inside.String())
			}
		case depth > 0:
			inside.WriteRune(r)
		default:
			outside.WriteRune(r)
		}
	}
	if depth > 0 {
		qualifiers = append(qualifiers, inside.String())
	}
	core = strings.Join(strings.Fields(outside.String()), " ")
	for {
		head, tail, found := cutLastTail(core)
		if !found || !versionTail(tail) {
			return core, qualifiers
		}
		core = head
		qualifiers = append(qualifiers, tail)
	}
}

// cutLastTail splits at the last dash or tilde mark that has a title before it and words after it.
func cutLastTail(title string) (head, tail string, found bool) {
	trimmed := strings.TrimRight(title, "~ ")
	at, width := -1, 0
	for _, mark := range tailMarks {
		if index := strings.LastIndex(trimmed, mark); index > at {
			at, width = index, len(mark)
		}
	}
	if at < 0 {
		return title, "", false
	}
	head, tail = strings.TrimRight(trimmed[:at], "~ "), strings.TrimSpace(trimmed[at+width:])
	return head, tail, head != "" && tail != ""
}

func qualifierWords(text string) []string {
	text = phrases.Replace(strings.ToLower(cjkVersions.Replace(text)))
	return strings.Fields(titlekey.Fold(text, titlekey.Words))
}

// versionTail says a dash tail describes a version rather than being part of the title ("Radio Ga Ga"):
// it ends in a version word, is version words and padding only, or is a performance at a venue.
func versionTail(tail string) bool {
	tokens := qualifierWords(tail)
	marker := func(word string) bool {
		return !distinctTrackWords[word] && (versionWords[word] || word == "remaster" || word == "remastered")
	}
	padding := func(word string) bool { return marker(word) || tailPadding[word] || isYear(word) }
	if len(tokens) == 0 || slices.ContainsFunc(tokens, func(word string) bool { return distinctTrackWords[word] }) {
		return false
	}
	if marker(tokens[len(tokens)-1]) {
		return true
	}
	if slices.ContainsFunc(tokens, marker) && !slices.ContainsFunc(tokens, func(word string) bool { return !padding(word) }) {
		return true
	}
	performed := false
	for index, word := range tokens {
		if venuePrepositions[word] && performed && !slices.ContainsFunc(tokens[:index], func(word string) bool {
			return !padding(word) && !venuePrepositions[word]
		}) {
			return true
		}
		performed = performed || performanceWords[word]
	}
	return false
}

type version struct {
	key   string
	class versionClass
}

// versionOf is what a title's qualifiers say about which recording it is; the zero value is the song itself.
func versionOf(title string) version {
	_, qualifiers := splitTitle(title)
	var keys []string
	live, length, other := false, false, false
	for _, qualifier := range qualifiers {
		var kept []string
		marked, remaster := false, false
		tokens := qualifierWords(qualifier)
		for _, word := range tokens {
			remaster = remaster || strings.HasPrefix(word, "remaster")
		}
		for index, word := range tokens {
			if creditWords[word] {
				break
			}
			// "Take 3" is a take, "Take Me Home" a title.
			take := word == "take" && index+1 < len(tokens) && allDigits(tokens[index+1])
			marked = marked || take || versionWords[word]
			if noiseWords[word] || fillWords[word] || (remaster && isYear(word)) {
				continue
			}
			kept = append(kept, word)
		}
		// A bare "version" says nothing: "Album Version" and "Single Version" are the song.
		if !marked || len(kept) == 0 || (len(kept) == 1 && (kept[0] == "version" || kept[0] == "ver")) {
			continue
		}
		keys = append(keys, strings.Join(kept, " "))
		switch {
		case slices.ContainsFunc(kept, func(word string) bool { return versionWords[word] && !lengthWords[word] && !liveWords[word] }):
			other = true
		case slices.ContainsFunc(kept, func(word string) bool { return liveWords[word] }):
			live = true
		// "Rilo's Version" is a re-recording; "(Studio Version)" is only a cut of the song.
		case possessiveVersion.MatchString(qualifier):
			other = true
		default:
			length = true
		}
	}
	slices.Sort(keys)
	found := version{key: strings.Join(slices.Compact(keys), "|")}
	switch {
	case found.key == "" || other:
	case live:
		found.class = classLive
	case length:
		found.class = classLength
	}
	return found
}

func (v version) excusedBy(vouch Vouch) bool {
	return v.class == classLive && vouch >= VouchAudio || v.class == classLength && vouch >= VouchLength
}

// AnotherRecording says two titles of one song name different recordings of it: another version, or another
// number ("Vol. 2" for "Vol. 3"). It says nothing about whether the song is the same.
func AnotherRecording(a, b string, vouch Vouch) bool {
	if numbersConflict(a, b) {
		return true
	}
	left, right := versionOf(a), versionOf(b)
	switch {
	case left.key == right.key:
		return false
	case left.key == "":
		return !right.excusedBy(vouch)
	case right.key == "":
		return !left.excusedBy(vouch)
	}
	// An unplaced "Live" is any live take once something else vouches.
	unplaced := left.key == "live" && right.class == classLive || right.key == "live" && left.class == classLive
	return !unplaced || vouch == VouchNone
}

// LacksVersion is AnotherRecording seen from what is wanted: a found title naming more than a plain wanted one
// passes, a file's tags often saying what a tracklist leaves out.
func LacksVersion(wanted, found string, vouch Vouch) bool {
	if versionOf(wanted).key == "" {
		return numbersConflict(wanted, found)
	}
	return AnotherRecording(wanted, found, vouch)
}

// SongCore is the title without its bracketed qualifiers and version tails, "" when nothing is left.
func SongCore(title string) string {
	core, _ := splitTitle(title)
	return core
}

// SongPenalty is EditPenalty of the titles as written or of the songs alone, whichever is closer.
func SongPenalty(a, b string) float64 {
	penalty := EditPenalty(a, b)
	if coreA, coreB := SongCore(a), SongCore(b); coreA != "" && coreB != "" && (coreA != a || coreB != b) {
		penalty = min(penalty, EditPenalty(coreA, coreB))
	}
	return penalty
}

// AnotherLength says a found length cannot be the wanted recording: over 15% and 10 s short (a clip, an edit)
// or over 25% and 30 s long (an extended mix, a medley). An unknown length says nothing.
func AnotherLength(wanted, found time.Duration) bool {
	if wanted <= 0 || found <= 0 {
		return false
	}
	difference := found - wanted
	if difference < 0 {
		return -difference > max(10*time.Second, wanted*15/100)
	}
	return difference > max(30*time.Second, wanted/4)
}

// numbersConflict: each title carries a number the other lacks. Years date a pressing and are ignored.
func numbersConflict(a, b string) bool {
	left, right := titleNumbers(a), titleNumbers(b)
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	lacks := func(from, in []int) bool {
		return slices.ContainsFunc(from, func(number int) bool { return !slices.Contains(in, number) })
	}
	return lacks(left, right) && lacks(right, left)
}

func titleNumbers(title string) []int {
	var numbers []int
	for _, run := range strings.FieldsFunc(title, func(r rune) bool { return r < '0' || r > '9' }) {
		if number, err := strconv.Atoi(run); err == nil && !isYear(run) {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

func allDigits(word string) bool {
	return word != "" && !strings.ContainsFunc(word, func(r rune) bool { return !unicode.IsDigit(r) })
}

func isYear(word string) bool {
	return len(word) == 4 && (strings.HasPrefix(word, "19") || strings.HasPrefix(word, "20")) && allDigits(word)
}
