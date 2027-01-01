// Package listing reads the sheets that travel with a set of audio files: a .cue sheet, an .m3u playlist and an .sfv
// checksum list. They say which files belong, in which order and what they are called.
package listing

import (
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Entry is one file a sheet names, by its base name in lower case.
type Entry struct {
	File             string
	Track            int
	Title, Performer string
}

// Sheet is what one file says of its folder.
type Sheet struct {
	Album, Performer string
	Entries          []Entry
}

// MaxBytes is more than any sheet of a real folder holds.
const MaxBytes = 256 << 10

// Extensions are the sheets read, the one that says most first.
var Extensions = []string{".cue", ".m3u8", ".m3u", ".sfv"}

// Parse reads a sheet by its file name; an .sfv gives no order, and a cue of one file for the whole record names no
// track's own file, so neither numbers anything.
func Parse(name string, data []byte) Sheet {
	text := decode(data)
	switch strings.ToLower(path.Ext(name)) {
	case ".cue":
		return parseCue(text)
	case ".m3u", ".m3u8":
		return parsePlaylist(text)
	case ".sfv":
		return parseChecksums(text)
	}
	return Sheet{}
}

// decode takes the text as UTF-8, else as Latin-1, which older rippers wrote.
func decode(data []byte) string {
	text := strings.TrimPrefix(string(data), "\ufeff")
	if utf8.ValidString(text) {
		return text
	}
	runes := make([]rune, len(data))
	for index, one := range data {
		runes[index] = rune(one)
	}
	return string(runes)
}

func lines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// baseName is the file a line points at, wherever the ripper's disk had it.
func baseName(file string) string {
	return strings.ToLower(path.Base(strings.ReplaceAll(file, `\`, "/")))
}

func quoted(value string) string {
	value = strings.TrimSpace(value)
	if start := strings.IndexByte(value, '"'); start >= 0 {
		if end := strings.LastIndexByte(value, '"'); end > start {
			return value[start+1 : end]
		}
	}
	return value
}

func parseCue(text string) Sheet {
	var sheet Sheet
	file, track := "", -1
	seen := map[string]int{}
	for _, line := range lines(text) {
		word, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(word) {
		case "FILE":
			if at := strings.LastIndexByte(rest, ' '); at > 0 {
				rest = rest[:at]
			}
			file = baseName(quoted(rest))
		case "TRACK":
			number, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
			value, err := strconv.Atoi(number)
			if err != nil || file == "" {
				track = -1
				continue
			}
			seen[file]++
			sheet.Entries = append(sheet.Entries, Entry{File: file, Track: value})
			track = len(sheet.Entries) - 1
		case "TITLE":
			if track >= 0 {
				sheet.Entries[track].Title = quoted(rest)
			} else {
				sheet.Album = quoted(rest)
			}
		case "PERFORMER":
			if track >= 0 {
				sheet.Entries[track].Performer = quoted(rest)
			} else {
				sheet.Performer = quoted(rest)
			}
		}
	}
	// A file holding several tracks is an image of the record, not one of its tracks.
	var own []Entry
	for _, entry := range sheet.Entries {
		if seen[entry.File] == 1 {
			own = append(own, entry)
		}
	}
	sheet.Entries = own
	return sheet
}

func parsePlaylist(text string) Sheet {
	var sheet Sheet
	performer, title := "", ""
	for _, line := range lines(text) {
		if info, found := strings.CutPrefix(line, "#EXTINF:"); found {
			_, name, _ := strings.Cut(info, ",")
			performer, title, found = strings.Cut(name, " - ")
			if !found {
				performer, title = "", name
			}
			continue
		}
		if strings.HasPrefix(line, "#") || strings.Contains(line, "://") {
			continue
		}
		sheet.Entries = append(sheet.Entries, Entry{File: baseName(line), Track: len(sheet.Entries) + 1, Title: strings.TrimSpace(title), Performer: strings.TrimSpace(performer)})
		performer, title = "", ""
	}
	return sheet
}

func parseChecksums(text string) Sheet {
	var sheet Sheet
	for _, line := range lines(text) {
		at := strings.LastIndexByte(line, ' ')
		if strings.HasPrefix(line, ";") || at < 0 || len(line)-at-1 != 8 {
			continue
		}
		sheet.Entries = append(sheet.Entries, Entry{File: baseName(strings.TrimSpace(line[:at]))})
	}
	return sheet
}
