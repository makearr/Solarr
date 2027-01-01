package music

import (
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/listing"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// withSheets adds, from a folder's .cue, .m3u or .sfv, what neither a file's tags nor its name say: its position, its
// title and the record's name and artist. probes are the request's media files in order; the tags are copied, never
// written to.
func (i Importer) withSheets(request batch.Request, probes []mediatool.Probe) {
	if i.config.FS == nil {
		return
	}
	at := 0
	for _, unit := range request.Units {
		first := at
		at += len(unit.Media)
		// The first sheet that names a file speaks for it: a cue says more than a playlist.
		named := map[string]listedFile{}
		for _, extension := range listing.Extensions {
			for _, other := range unit.Other {
				if !strings.EqualFold(path.Ext(other.RelPath), extension) || other.SizeBytes > listing.MaxBytes {
					continue
				}
				sheet := i.readSheet(path.Join(request.SourcePath, other.RelPath), other.RelPath)
				for _, entry := range orderedEntries(sheet) {
					key := path.Join(strings.ToLower(path.Dir(other.RelPath)), entry.File)
					if _, taken := named[key]; !taken {
						named[key] = listedFile{entry: entry, album: sheet.Album, performer: sheet.Performer}
					}
				}
			}
		}
		for offset, file := range unit.Media {
			found, ok := named[strings.ToLower(file.RelPath)]
			if !ok || first+offset >= len(probes) || probes[first+offset].Err != nil {
				continue
			}
			probes[first+offset].Tags = found.fill(file.RelPath, probes[first+offset].Tags)
		}
	}
}

// readSheet is empty for a sheet that cannot be read: it is extra evidence only.
func (i Importer) readSheet(absolute, relPath string) listing.Sheet {
	file, err := i.config.FS.Open(absolute)
	if err != nil {
		return listing.Sheet{}
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, listing.MaxBytes))
	if err != nil {
		return listing.Sheet{}
	}
	return listing.Parse(relPath, data)
}

// orderedEntries drops the numbers of a playlist that lists its files alphabetically: a tool wrote down the folder,
// not the record's order.
func orderedEntries(sheet listing.Sheet) []listing.Entry {
	entries := slices.Clone(sheet.Entries)
	if len(entries) > 1 && slices.IsSortedFunc(entries, func(a, b listing.Entry) int { return strings.Compare(a.File, b.File) }) {
		for index := range entries {
			entries[index].Track = 0
		}
	}
	return entries
}

type listedFile struct {
	entry            listing.Entry
	album, performer string
}

func (l listedFile) fill(relPath string, tags mediatool.Tags) mediatool.Tags {
	filled := maps.Clone(tags)
	if filled == nil {
		filled = mediatool.Tags{}
	}
	set := func(name, value string, also ...string) {
		if value != "" && tags.First(append(also, name)...) == "" {
			filled[name] = value
		}
	}
	claimed := ReadTrackFile(0, relPath, tags)
	if l.entry.Track > 0 && claimed.Track == 0 && claimed.Side == 0 {
		filled["tracknumber"] = strconv.Itoa(l.entry.Track)
	}
	set("title", l.entry.Title)
	set("album", l.album)
	performer := l.entry.Performer
	if performer == "" {
		performer = l.performer
	}
	set("artist", performer, "album_artist", "albumartist")
	return filled
}
