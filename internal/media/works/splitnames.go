package works

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// NameReading is which work one file's name says it holds: its title and what tells namesakes apart, a year or a day.
type NameReading struct {
	Title, Stamp string
}

// NameSplit is how a type whose unit is one work tells two works in one folder apart by their files' names.
type NameSplit struct {
	// Read is a file name's reading; false for a name that says too little to stand for a work of its own.
	Read func(name string) (NameReading, bool)
	// Share is how large a file must be beside the folder's largest to start a unit: extras and clips stay with it.
	Share float64
}

// partToken is the number of one part of a work, which its other parts do not share.
var partToken = regexp.MustCompile(`(?i)\b(?:cd|dis[ck]|part|pt)[ ._-]*(?:\d+|i{1,3})\b`)

func titleWords(title string) []string {
	return strings.FieldsFunc(strings.ToLower(partToken.ReplaceAllString(title, " ")), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// sameWork says two readings can be one work: one stamp, and one title continuing the other by words, not by a number.
func sameWork(a, b NameReading) bool {
	if a.Stamp != b.Stamp {
		return false
	}
	short, long := titleWords(a.Title), titleWords(b.Title)
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) == 0 || !slices.Equal(short, long[:len(short)]) {
		return false
	}
	return len(short) == len(long) || strings.ContainsFunc(long[len(short)], unicode.IsLetter)
}

// SameNamed says two titles read from file names can be one work.
func SameNamed(a, b string) bool { return sameWork(NameReading{Title: a}, NameReading{Title: b}) }

// byWork groups the files of one folder by the works their names say; false unless they say two.
func (s NameSplit) byWork(relPaths []string, sizes []int64) (inspect.TagGroups, bool) {
	var largest int
	for index, size := range sizes {
		if size > sizes[largest] {
			largest = index
		}
	}
	var works []NameReading
	group := make([]int, len(relPaths))
	unread := []int{}
	for index, relPath := range relPaths {
		name := path.Base(relPath)
		reading, ok := s.Read(name)
		if !ok {
			unread = append(unread, index)
			continue
		}
		group[index] = slices.IndexFunc(works, func(held NameReading) bool { return sameWork(held, reading) })
		if group[index] >= 0 {
			continue
		}
		if float64(sizes[index]) < s.Share*float64(sizes[largest]) {
			unread = append(unread, index)
			continue
		}
		group[index] = len(works)
		works = append(works, reading)
	}
	if len(works) < 2 {
		return inspect.TagGroups{}, false
	}
	// A file that stands for no work of its own goes where the largest is, or with the first when that says nothing.
	home := 0
	if !slices.Contains(unread, largest) {
		home = group[largest]
	}
	for _, index := range unread {
		group[index] = home
	}
	split := inspect.TagGroups{Groups: make([][]int, len(works)), Signals: make([]inspect.Signal, len(works))}
	for index, work := range group {
		split.Groups[work] = append(split.Groups[work], index)
	}
	for work, reading := range works {
		split.Signals[work] = inspect.Signal{Kind: inspect.SignalNameReading, Detail: strings.TrimSpace(reading.Title + " " + reading.Stamp)}
	}
	return split, true
}

// InspectNames implements batch.NameEvidence: a folder whose files name different works is a unit for each.
func (i Importer) InspectNames(root string) inspect.TagGrouper {
	if i.config.Names.Read == nil || i.config.FS == nil {
		return nil
	}
	return NameGrouper(i.config.FS, root, i.config.Names)
}

// NameGrouper is the inspect.TagGrouper of a type that tells works apart by name; a file it cannot size leaves the
// folder whole.
func NameGrouper(fsys fsx.FS, root string, split NameSplit) inspect.TagGrouper {
	return func(relPaths []string) (inspect.TagGroups, bool) {
		sizes := make([]int64, len(relPaths))
		for index, relPath := range relPaths {
			info, err := fsys.Stat(path.Join(root, relPath))
			if err != nil {
				return inspect.TagGroups{}, false
			}
			sizes[index] = info.Size
		}
		return split.byWork(relPaths, sizes)
	}
}
