package tv

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
)

// airedAhead is how far ahead of its listed date an episode is taken as out, time zones being what they are.
const airedAhead = 48 * time.Hour

// numbering reads a name's season and episode numbers by the series' own order (the scene's where TheXEM maps it); the
// other orderings stored for it speak where that order has no aired episode, or the name proves one of them.
type numbering struct {
	scene    sceneNumbers
	episodes map[Key]library.SeriesEpisode
	// moved is each other ordering's places that differ, place to own number.
	moved map[string]map[Key]Key
	// entries is each anime entry title's numbers, the entry's own to the series'.
	entries map[string]map[int]Key
	// latest is the last listed date that counts as aired; a release a day or two early is still the listed episode.
	latest string
}

func newNumbering(episodes []library.SeriesEpisode, now time.Time) numbering {
	n := numbering{scene: newSceneNumbers(episodes), episodes: make(map[Key]library.SeriesEpisode, len(episodes)), moved: map[string]map[Key]Key{}, entries: map[string]map[int]Key{}, latest: now.Add(airedAhead).Format(time.DateOnly)}
	for _, episode := range episodes {
		own := Key{episode.Season, episode.Number}
		n.episodes[own] = episode
		for order, ref := range episode.Orders {
			if title, entry := entryOrder(order); entry {
				if n.entries[title] == nil {
					n.entries[title] = map[int]Key{}
				}
				_, number := splitRef(ref)
				n.entries[title][number] = own
				continue
			}
			if n.moved[order] == nil {
				n.moved[order] = map[Key]Key{}
			}
			season, number := splitRef(ref)
			n.moved[order][Key{season, number}] = own
		}
	}
	return n
}

// has says the series' own order holds an episode in one of the seasons.
func (n numbering) has(seasons []int) bool {
	for own := range n.episodes {
		if slices.Contains(seasons, own.Season) {
			return true
		}
	}
	return false
}

// ownNumber is the series' own number of the episode an ordering places at place; false when it places none there.
func (n numbering) ownNumber(order string, place Key) (Key, bool) {
	if own, found := n.moved[order][place]; found {
		return own, true
	}
	episode, held := n.episodes[place]
	_, elsewhere := episode.Orders[order]
	return place, held && !elsewhere
}

// readings are the distinct sets of episodes a name's numbers can mean, the series' own order first. A number TheXEM
// maps is the scene's statement of what releases carry, so it has one reading.
func (n numbering) readings(info parsetv.Info) [][]Key {
	if len(info.EpisodeNumbers) == 0 || len(n.moved) == 0 {
		return nil
	}
	var own []Key
	for _, number := range info.EpisodeNumbers {
		place := Key{info.SeasonNumber, number}
		if _, mapped := n.scene.fromScene[place]; mapped {
			return nil
		}
		own = append(own, place)
	}
	var out [][]Key
	add := func(reading []Key) {
		slices.SortFunc(reading, compareKeys)
		if !slices.ContainsFunc(out, func(held []Key) bool { return slices.Equal(held, reading) }) {
			out = append(out, reading)
		}
	}
	if !slices.ContainsFunc(own, func(key Key) bool { _, held := n.episodes[key]; return !held }) {
		add(slices.Clone(own))
	}
	for _, order := range slices.Sorted(maps.Keys(n.moved)) {
		var reading []Key
		for _, place := range own {
			if key, found := n.ownNumber(order, place); found {
				reading = append(reading, key)
			}
		}
		if len(reading) == len(own) {
			add(reading)
		}
	}
	return out
}

func compareKeys(a, b Key) int {
	return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Number, b.Number))
}

// byEntry reads a release's running numbers as those of the anime entry its title names; false when it names none or
// the entry does not hold them all.
func (n numbering) byEntry(info parsetv.Info) ([]Key, bool) {
	if len(info.AbsoluteNumbers) == 0 || len(info.EpisodeNumbers) > 0 {
		return nil, false
	}
	for _, title := range append([]string{info.SeriesTitle}, info.AllTitles...) {
		numbers, named := n.entries[episodeKey(title)]
		if !named {
			continue
		}
		var out []Key
		for _, number := range info.AbsoluteNumbers {
			if own, held := numbers[number]; held {
				out = append(out, own)
			}
		}
		return out, len(out) == len(info.AbsoluteNumbers)
	}
	return nil, false
}

// read is the episodes a name covers; rivals are the readings nothing chooses between, keys then being the numbers as
// the series' own order would read them.
func (n numbering) read(info parsetv.Info, name string, duration time.Duration) (keys []library.PartKey, rivals [][]Key) {
	if own, named := n.byEntry(info); named {
		return refKeys(own), nil
	}
	reading, rivals := n.decide(info, name, duration)
	if reading != nil {
		return refKeys(reading), nil
	}
	return n.scene.partKeys(info), rivals
}

// decide picks the reading of a name's numbers: the one its title, date or length proves, else the series' own order
// where that has the episodes aired, else the others' where they agree. Neither is returned when no order knows them.
func (n numbering) decide(info parsetv.Info, name string, duration time.Duration) (reading []Key, rivals [][]Key) {
	readings := n.readings(info)
	switch len(readings) {
	case 0:
		return nil, nil
	case 1:
		return readings[0], nil
	}
	if chosen, found := n.choose(readings, info, name, duration); found {
		return chosen, nil
	}
	own := make([]Key, len(info.EpisodeNumbers))
	for index, number := range info.EpisodeNumbers {
		own[index] = Key{info.SeasonNumber, number}
	}
	slices.SortFunc(own, compareKeys)
	if n.aired(own) {
		return own, nil
	}
	others := slices.DeleteFunc(readings, func(one []Key) bool { return slices.Equal(one, own) })
	if len(others) == 1 {
		return others[0], nil
	}
	if chosen, found := n.choose(others, info, name, duration); found {
		return chosen, nil
	}
	return nil, others
}

// aired says the series' own order lists every one of the places and none of them as still to come.
func (n numbering) aired(places []Key) bool {
	return !slices.ContainsFunc(places, func(key Key) bool {
		episode, held := n.episodes[key]
		return !held || episode.Date > n.latest
	})
}

func refKeys(reading []Key) []library.PartKey {
	keys := make([]library.PartKey, len(reading))
	for index, key := range reading {
		keys[index] = library.PartKey{MediaRef: MediaRef(key.Season, key.Number)}
	}
	return keys
}

// choose picks between readings by the other things a name says: the episode title, the air date, the absolute number,
// and for a file its length. Each settles it only when it fits exactly one.
func (n numbering) choose(readings [][]Key, info parsetv.Info, name string, duration time.Duration) ([]Key, bool) {
	best, words := 0, wordsAfterNumbers(name)
	titled := make([]int, len(readings))
	for index, reading := range readings {
		for _, key := range reading {
			titled[index] = max(titled[index], titledWords(n.episodes[key], words))
		}
		best = max(best, titled[index])
	}
	only := func(fits func(index int, reading []Key) bool) ([]Key, bool) {
		var chosen []Key
		count := 0
		for index, reading := range readings {
			if fits(index, reading) {
				chosen, count = reading, count+1
			}
		}
		return chosen, count == 1
	}
	every := func(reading []Key, fits func(library.SeriesEpisode) bool) bool {
		return !slices.ContainsFunc(reading, func(key Key) bool { return !fits(n.episodes[key]) })
	}
	if best > 0 {
		if chosen, found := only(func(index int, _ []Key) bool { return titled[index] == best }); found {
			return chosen, true
		}
	}
	if info.AirDate != "" {
		if chosen, found := only(func(_ int, reading []Key) bool {
			return every(reading, func(e library.SeriesEpisode) bool { return e.Date == info.AirDate })
		}); found {
			return chosen, true
		}
	}
	if len(info.AbsoluteNumbers) > 0 {
		if chosen, found := only(func(_ int, reading []Key) bool {
			return every(reading, func(e library.SeriesEpisode) bool {
				absolute, err := strconv.Atoi(e.Absolute)
				return err == nil && slices.Contains(info.AbsoluteNumbers, absolute)
			})
		}); found {
			return chosen, true
		}
	}
	if duration > 0 {
		return only(func(_ int, reading []Key) bool {
			var listed time.Duration
			for _, key := range reading {
				runtime := n.episodes[key].RuntimeMs
				if runtime <= 0 {
					return false
				}
				listed += time.Duration(runtime) * time.Millisecond
			}
			return (duration - listed).Abs() <= time.Duration(float64(listed)*runtimeTolerance)
		})
	}
	return nil, false
}

// numbersRe finds the season and episode numbers a name carries; what follows is where an episode title sits.
var numbersRe = regexp.MustCompile(`(?i)s\d{1,4}[ ._-]?e\d{1,4}(?:[ ._-]?e\d{1,4}|-\d{1,4})*`)

func wordsAfterNumbers(name string) []string {
	base := path.Base(name)
	found := numbersRe.FindStringIndex(base)
	if found == nil {
		return nil
	}
	return strings.FieldsFunc(base[found[1]:], func(r rune) bool { return strings.ContainsRune(" ._-[]()", r) })
}

// titledWords is how many leading words spell one of the episode's titles, 0 for none.
func titledWords(episode library.SeriesEpisode, words []string) int {
	longest := 0
	for count := 1; count <= len(words); count++ {
		key := episodeKey(strings.Join(words[:count], " "))
		if len(key) >= shortestTitleKey && episodeTitled(episode, key) {
			longest = count
		}
	}
	return longest
}

// among keeps the reading a person or a grab already named: the only rival whose episodes are all in refs.
func among(rivals [][]Key, refs []string) ([]library.PartKey, bool) {
	var chosen []Key
	count := 0
	for _, reading := range rivals {
		if !slices.ContainsFunc(reading, func(key Key) bool { return !slices.Contains(refs, MediaRef(key.Season, key.Number)) }) {
			chosen, count = reading, count+1
		}
	}
	if count != 1 {
		return nil, false
	}
	return refKeys(chosen), true
}

// readingLabel is one reading as a person reads it: `S01E05 "The Title"`.
func (n numbering) readingLabel(reading []Key) string {
	labels := make([]string, len(reading))
	for index, key := range reading {
		labels[index] = fmt.Sprintf("S%02dE%02d", key.Season, key.Number)
		if title := n.episodes[key].Title; title != "" {
			labels[index] += fmt.Sprintf(" %q", title)
		}
	}
	return strings.Join(labels, " + ")
}

// ambiguity is the refusal of a name whose numbers mean different episodes, the readings as data.
func (n numbering) ambiguity(rivals [][]Key) model.Rejection {
	labels, choices := make([]string, len(rivals)), make([]model.PartChoice, len(rivals))
	for index, reading := range rivals {
		labels[index] = n.readingLabel(reading)
		choices[index] = model.PartChoice{Label: labels[index], Parts: make([]string, len(reading))}
		for at, key := range reading {
			choices[index].Parts[at] = MediaRef(key.Season, key.Number)
		}
	}
	return model.Rejection{
		Rule: model.RuleAmbiguousNumbering, Field: "episode", Wanted: labels[0], Got: strings.Join(labels[1:], " or "), Choices: choices,
	}
}

// choices are the readings as Review candidates, each naming its episodes so that picking one places the file there.
func (n numbering) choices(tvdb string, rivals [][]Key) []model.Identification {
	var out []model.Identification
	for _, reading := range rivals {
		parts := make([]int, len(reading))
		sameSeason := true
		for index, key := range reading {
			parts[index], sameSeason = key.Number, sameSeason && key.Season == reading[0].Season
		}
		// The id names one season; a reading across two is left to the person's own entry.
		if !sameSeason || tvdb == "" || reading[0].Season <= 0 {
			continue
		}
		label := n.readingLabel(reading)
		out = append(out, model.Identification{
			Strategy:   "numbering",
			ExternalID: &model.ExternalID{Provider: ProviderContinued, ExternalID: continuedID(tvdb, reading[0].Season, parts), Confidence: 1},
			Precedence: model.PrecedenceSearched,
			Confidence: 0.5,
			Evidence:   []model.MatchEvidence{{Kind: "parse", Detail: label}, {Kind: model.EvidencePartChoice, Detail: label}},
		})
	}
	return out
}
