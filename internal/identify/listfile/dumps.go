package listfile

import (
	"bufio"
	"io"
	"strings"
)

const maxDumpLine = 1 << 16

// ReadAniDB reads AniDB's anime-titles dump ("aid|type|language|title"), keeping every title of the anime keep names
// by id or main title, as the media type held. Titles of type 1 are the main ones and come first: the others are filed under them.
func ReadAniDB(source io.Reader, keep func(id, main string) (mediaType string, ok bool), take func(Entry)) (Report, error) {
	r := &reader{take: take, tally: tally{limit: maxDumpEntries}}
	lines := bufio.NewScanner(source)
	lines.Buffer(make([]byte, 0, maxDumpLine), maxDumpLine)
	var main, current, mediaType string
	held := false
	for number := 1; lines.Scan(); number++ {
		if strings.HasPrefix(lines.Text(), "#") {
			continue
		}
		parts := strings.SplitN(lines.Text(), "|", 4)
		if len(parts) != 4 {
			r.skip(number, ProblemRow)
			continue
		}
		if parts[0] != current {
			current, main = parts[0], ""
			mediaType, held = keep(parts[0], "")
		}
		if parts[1] == "1" {
			main = parts[3]
			if !held {
				mediaType, held = keep(parts[0], main)
			}
		}
		if !held {
			continue
		}
		kind := "alias"
		if parts[1] == "3" {
			kind = "short"
		}
		if err := r.entry(number, Entry{Type: mediaType, Name: main, Provider: "anidb", ID: parts[0], Alias: parts[3], Language: parts[2], Kind: kind}); err != nil {
			return r.report, err
		}
	}
	return r.report, lines.Err()
}

// ReadIMDbAKAs reads IMDb's title.akas.tsv, keeping the rows of the titles keep names, as the media type held under them.
func ReadIMDbAKAs(source io.Reader, keep func(id string) (mediaType string, ok bool), take func(Entry)) (Report, error) {
	r := &reader{take: take, tally: tally{limit: maxDumpEntries}}
	lines := bufio.NewScanner(source)
	lines.Buffer(make([]byte, 0, maxDumpLine), maxDumpLine)
	for number := 1; lines.Scan(); number++ {
		id, rest, found := strings.Cut(lines.Text(), "\t")
		if !found || number == 1 {
			continue
		}
		mediaType, ok := keep(id)
		if !ok {
			continue
		}
		// ordering, title, region, language, types, attributes, isOriginalTitle
		parts := strings.Split(rest, "\t")
		if len(parts) < 4 {
			r.skip(number, ProblemRow)
			continue
		}
		language := parts[3]
		if language == `\N` {
			language = ""
		}
		if err := r.entry(number, Entry{Type: mediaType, Provider: "imdb", ID: id, Alias: parts[1], Language: language}); err != nil {
			return r.report, err
		}
	}
	return r.report, lines.Err()
}
