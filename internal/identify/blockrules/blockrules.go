// Package blockrules says which entries of the block lists a release name carries, outside what the wanted title says
// itself. Pure: compiled from the entries, it reads nothing.
package blockrules

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// Entry is one block entry with the list that brought it.
type Entry struct {
	listfile.Block
	List string
}

// Release is what an offered release is held against the lists by.
type Release struct {
	Title, Group, Source, MediaType string
	// Wanted are every name the item goes by: titles, aliases, edition, artist or author. None of what they say counts.
	Wanted []string
}

type rule struct {
	Entry
	words   []string
	pattern *regexp.Regexp
}

// Set is the compiled lists.
type Set struct {
	// byWord holds word entries by their first word.
	byWord            map[string][]*rule
	patterns, sources []*rule
	byGroup           map[string][]*rule
	// allowed are the entries a person switched off, by media type ("" every type).
	allowed map[string]bool
}

// Compile takes the entries in order of precedence: of two alike the first counts, and an allowing one switches the
// entry off wherever else it stands.
func Compile(entries []Entry) *Set {
	set := &Set{byWord: map[string][]*rule{}, byGroup: map[string][]*rule{}, allowed: map[string]bool{}}
	seen := map[string]bool{}
	for _, entry := range entries {
		compiled := &rule{Entry: entry}
		switch entry.Match {
		case listfile.MatchWord:
			compiled.words = words(entry.Value)
			if len(compiled.words) == 0 {
				continue
			}
		case listfile.MatchPattern:
			var err error
			if compiled.pattern, err = regexp.Compile("(?i)" + entry.Value); err != nil {
				continue
			}
		}
		key := entry.Match + "\x00" + Key(entry.Match, entry.Value)
		if entry.Allow {
			set.allowed[entry.Type+"\x00"+key] = true
			continue
		}
		if seen[entry.Type+"\x00"+key] {
			continue
		}
		seen[entry.Type+"\x00"+key] = true
		switch entry.Match {
		case listfile.MatchSource:
			set.sources = append(set.sources, compiled)
		case listfile.MatchWord:
			set.byWord[compiled.words[0]] = append(set.byWord[compiled.words[0]], compiled)
		case listfile.MatchGroup:
			set.byGroup[strings.ToLower(entry.Value)] = append(set.byGroup[strings.ToLower(entry.Value)], compiled)
		case listfile.MatchPattern:
			set.patterns = append(set.patterns, compiled)
		}
	}
	return set
}

// Key is the form of a value two entries are the same by.
func Key(match, value string) string {
	switch match {
	case listfile.MatchWord:
		return strings.Join(words(value), " ")
	case listfile.MatchPattern:
		return value
	}
	return strings.ToLower(value)
}

type token struct {
	word string
	// start and end are byte offsets in the release name.
	start, end int
}

// tokens are the words of a name, folded; an apostrophe joins what stands on both sides of it.
func tokens(name string) []token {
	var out []token
	var word strings.Builder
	start, end := -1, 0
	flush := func() {
		if start >= 0 {
			out = append(out, token{word: titlekey.FoldAccents(word.String()), start: start, end: end})
			word.Reset()
			start = -1
		}
	}
	for index, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r):
			if start < 0 {
				start = index
			}
			word.WriteRune(unicode.ToLower(r))
			end = index + len(string(r))
		case r == '\'' || r == '’':
		default:
			flush()
		}
	}
	flush()
	return out
}

func words(name string) []string {
	found := tokens(name)
	out := make([]string, len(found))
	for i, one := range found {
		out[i] = one.word
	}
	return out
}

// index is where needle first stands in haystack from at on, -1 without.
func index(haystack, needle []string, at int) int {
	if len(needle) == 0 {
		return -1
	}
	for i := at; i+len(needle) <= len(haystack); i++ {
		if slices.Equal(haystack[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

var (
	// marker is an episode or season number, behind which the episode's own title may stand.
	marker = regexp.MustCompile(`^(?:s\d{1,4}(?:e\d{1,4})*|e\d{1,4}|\d{1,2}x\d{2,3})$`)
	// anchor is a word a title no longer reaches to, for a name the wanted title is not found in.
	anchor = regexp.MustCompile(`^(?:(?:19|20)\d{2}|s\d{1,2}(?:e\d{1,4})*|(?:480|576|720|1080|2160)[pi]|web|webrip|webdl|bluray|bdrip|brrip|dvdrip|hdtv)$`)
	// technical is a word no episode title holds, so what follows it is about the release again.
	technical = regexp.MustCompile(`^(?:(?:480|576|720|1080|2160)[pi]|4k|uhd|web|webrip|webdl|bluray|bdrip|brrip|dvdrip|dvd|hdtv|pdtv|x26[45]|h26[45]|hevc|avc|av1|xvid|divx|proper|repack|multi|dubbed|subbed|german|french|spanish|italian|dutch|nordic|hindi|korean|japanese)$`)
	date      = regexp.MustCompile(`^(?:19|20)\d{2}[ ._-]\d{2}[ ._-]\d{2}`)
)

// reading is a release name cut into what may be judged.
type reading struct {
	name  string
	words []token
	plain []string
	// said are the words of a wanted name, which never count.
	said []bool
	// tail is the first word behind the matched title and year; len(words) when nothing is.
	tail int
}

func read(release Release) reading {
	found := tokens(release.Title)
	out := reading{name: release.Title, words: found, plain: make([]string, len(found)), said: make([]bool, len(found)), tail: len(found)}
	for i, one := range found {
		out.plain[i] = one.word
	}
	end := -1
	for _, name := range release.Wanted {
		needle := words(name)
		at := index(out.plain, needle, 0)
		if at < 0 && len(needle) > 1 && slices.Contains([]string{"the", "a", "an"}, needle[0]) {
			needle = needle[1:]
			at = index(out.plain, needle, 0)
		}
		if at < 0 {
			continue
		}
		for i := at; i < at+len(needle); i++ {
			out.said[i] = true
		}
		end = max(end, at+len(needle))
	}
	if end < 0 {
		if at := slices.IndexFunc(out.plain, anchor.MatchString); at >= 0 {
			end = at
		}
	}
	if end >= 0 {
		out.tail = out.pastEpisodeTitle(end)
	}
	// A trailing release group is judged as a group, never as words.
	if group := words(release.Group); len(group) > 0 && len(group) <= len(found) {
		if from := len(found) - len(group); slices.Equal(out.plain[from:], group) {
			for i := from; i < len(found); i++ {
				out.said[i] = true
			}
		}
	}
	return out
}

// pastEpisodeTitle moves the tail over an episode's own title: behind a number, judging starts again at the first
// word of the release's quality.
func (r reading) pastEpisodeTitle(from int) int {
	numbered := -1
	for i := from; i < len(r.words); i++ {
		if marker.MatchString(r.plain[i]) {
			numbered = i
		} else if date.MatchString(r.name[r.words[i].start:]) && i+2 < len(r.words) {
			numbered = i + 2
		}
	}
	if numbered < 0 {
		return from
	}
	for i := numbered + 1; i < len(r.words); i++ {
		if technical.MatchString(r.plain[i]) {
			return i
		}
	}
	return len(r.words)
}

// segments are the stretches of unsaid words from the word at from on, as [first, past last).
func (r reading) segments(from int) [][2]int {
	var out [][2]int
	for i := from; i < len(r.words); i++ {
		if r.said[i] {
			continue
		}
		if len(out) > 0 && out[len(out)-1][1] == i {
			out[len(out)-1][1]++
			continue
		}
		out = append(out, [2]int{i, i + 1})
	}
	return out
}

// Match answers the entries the release carries, none twice.
func (s *Set) Match(release Release) []model.Block {
	if s == nil {
		return nil
	}
	var out []model.Block
	taken := map[*rule]bool{}
	take := func(one *rule, text string) {
		key := one.Match + "\x00" + Key(one.Match, one.Value)
		if taken[one] || s.allowed["\x00"+key] || s.allowed[release.MediaType+"\x00"+key] {
			return
		}
		taken[one] = true
		out = append(out, model.Block{Match: one.Match, Value: one.Value, Text: text, Name: one.Name, Category: one.Category, List: one.List})
	}
	applies := func(one *rule) bool { return one.Type == "" || one.Type == release.MediaType }

	for _, one := range s.sources {
		if applies(one) && strings.EqualFold(one.Value, release.Source) {
			take(one, release.Source)
		}
	}
	for _, one := range s.byGroup[strings.ToLower(release.Group)] {
		if applies(one) && release.Group != "" {
			take(one, release.Group)
		}
	}
	if len(s.byWord) == 0 && len(s.patterns) == 0 {
		return out
	}
	r := read(release)
	said := make([][]string, len(release.Wanted))
	for i, name := range release.Wanted {
		said[i] = words(name)
	}
	// Junk may stand in front of the title ("Summary of ..."); everything else is said behind it.
	from := func(one *rule) int {
		if one.Category == listfile.CategoryJunk {
			return 0
		}
		return r.tail
	}
	text := func(first, past int) string { return r.name[r.words[first].start:r.words[past-1].end] }
	for _, segment := range r.segments(0) {
		for i := segment[0]; i < segment[1]; i++ {
			for _, one := range s.byWord[r.plain[i]] {
				past := i + len(one.words)
				if applies(one) && i >= from(one) && past <= segment[1] && slices.Equal(r.plain[i:past], one.words) &&
					!slices.ContainsFunc(said, func(name []string) bool { return index(name, one.words, 0) >= 0 }) {
					take(one, text(i, past))
				}
			}
		}
	}
	for _, one := range s.patterns {
		if !applies(one) || slices.ContainsFunc(release.Wanted, one.pattern.MatchString) {
			continue
		}
		for _, segment := range r.segments(from(one)) {
			// The separator in front of the first word belongs to what a pattern reads.
			start := r.words[segment[0]].start
			if start > 0 {
				start--
			}
			stop := len(r.name)
			if segment[1] < len(r.words) {
				stop = r.words[segment[1]].start
			}
			if found := one.pattern.FindString(r.name[start:stop]); found != "" {
				take(one, strings.Trim(found, " ._-[]()"))
				break
			}
		}
	}
	return out
}
