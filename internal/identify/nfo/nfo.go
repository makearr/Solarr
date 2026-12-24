// Package nfo reads the provider ids a Kodi or Jellyfin nfo file names, for a film and a series alike.
package nfo

import (
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/xmltext"
)

// maxBytes bounds an nfo that is read; a real one is a few kilobytes.
const maxBytes = 1 << 20

// IDs are the ids a file names; zero and empty are none.
type IDs struct {
	TVDB, TMDB int64
	IMDb       string
}

// document is the current form (uniqueid) and the tags older tools write.
type document struct {
	UniqueIDs []struct {
		Type  string `xml:"type,attr"`
		Value string `xml:",chardata"`
	} `xml:"uniqueid"`
	TVDBID     string `xml:"tvdbid"`
	TMDBID     string `xml:"tmdbid"`
	IMDbID     string `xml:"imdbid"`
	IMDbSeries string `xml:"imdb_id"`
	ID         string `xml:"id"`
}

// Read answers the ids a file names; a missing or unreadable one names none. mediaType is what the file describes, whose
// word TMDB has in the addresses of its pages.
func Read(fsys fsx.FS, name, mediaType string) IDs {
	file, err := fsys.Open(name)
	if err != nil {
		return IDs{}
	}
	defer func() { _ = file.Close() }()
	source, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || len(source) > maxBytes {
		return IDs{}
	}
	var doc document
	if xmltext.NewDecoder(source).Decode(&doc) == nil {
		if ids := doc.ids(); ids != (IDs{}) {
			return ids
		}
	}
	return linked(string(source), mediaType)
}

func (d document) ids() IDs {
	ids := IDs{TVDB: number(d.TVDBID), TMDB: number(d.TMDBID)}
	for _, text := range []string{d.IMDbID, d.IMDbSeries, d.ID} {
		if ids.IMDb == "" {
			ids.IMDb = imdb(text)
		}
	}
	for _, unique := range d.UniqueIDs {
		switch strings.ToLower(unique.Type) {
		case "tvdb":
			ids.TVDB = max(ids.TVDB, number(unique.Value))
		case "tmdb":
			ids.TMDB = max(ids.TMDB, number(unique.Value))
		case "imdb":
			if ids.IMDb == "" {
				ids.IMDb = imdb(unique.Value)
			}
		}
	}
	return ids
}

var (
	tvdbLink = regexp.MustCompile(`(?i)thetvdb\.com/(?:dereferrer/series/|\?tab=series&(?:amp;)?id=)(\d+)`)
	tmdbLink = regexp.MustCompile(`(?i)themoviedb\.org/([a-z]+)/(\d+)`)
	imdbLink = regexp.MustCompile(`(?i)imdb\.com/title/(tt\d+)`)
)

// linked reads the form Kodi calls a parsing nfo: the address of the provider's page and nothing else.
func linked(text, mediaType string) IDs {
	var ids IDs
	if match := tvdbLink.FindStringSubmatch(text); match != nil {
		ids.TVDB = number(match[1])
	}
	if match := tmdbLink.FindStringSubmatch(text); match != nil && strings.EqualFold(match[1], mediaType) {
		ids.TMDB = number(match[2])
	}
	if match := imdbLink.FindStringSubmatch(text); match != nil {
		ids.IMDb = imdb(match[1])
	}
	return ids
}

func number(text string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil {
		return 0
	}
	return max(id, 0)
}

func imdb(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	if digits, found := strings.CutPrefix(text, "tt"); found && number(digits) > 0 {
		return text
	}
	return ""
}
