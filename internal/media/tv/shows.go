package tv

import (
	"context"
	"path"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type resolvedShow struct {
	id         int64
	external   *model.ExternalID
	candidates []model.Identification
}

// sharedShow is what the downloaded units named like one show are looked up by, once for all of them.
type sharedShow struct {
	folder   string
	relPaths []string
	media    []inspect.File

	once    sync.Once
	found   resolvedShow
	silence httpx.Silence
}

// resolve looks the show up once; a source that stayed silent then is silent for every unit that shares the answer.
func (s *sharedShow) resolve(ctx context.Context, lookUp func(context.Context) resolvedShow) resolvedShow {
	s.once.Do(func() {
		listening, silences := httpx.Listen(ctx)
		s.found = lookUp(listening)
		s.silence, _ = silences.Longest()
	})
	if s.silence.Source != "" {
		httpx.Tell(ctx, s.silence)
	}
	return s.found
}

// unitsOfOneShow groups the units whose numbered files name the same series and year.
func (m Matcher) unitsOfOneShow(request batch.MatchRequest) map[int]*sharedShow {
	byName := map[string][]int{}
	now := m.Clock.Now()
	for index, unit := range request.Units {
		info, ok := parsetv.ParsePath(firstMedia(unit), now)
		if !ok || info.SeriesTitle == "" || info.SeasonNumber == 0 || len(info.EpisodeNumbers) == 0 {
			continue
		}
		key := parsetv.CleanTitle(info.SeriesTitle) + "\x00" + strconv.Itoa(info.Year)
		// Units whose folders name another show than their files are told apart by the folder.
		if folder := m.unitFolder(request.SourcePath, unit); folder != "" {
			if named, ok := parsetv.Parse(folder, now); ok && named.SeriesTitle != "" {
				key += "\x00" + parsetv.CleanTitle(named.SeriesTitle)
			} else {
				key += "\x00" + folder
			}
		}
		byName[key] = append(byName[key], index)
	}
	shows := map[int]*sharedShow{}
	for _, indexes := range byName {
		if len(indexes) < 2 {
			continue
		}
		slices.SortFunc(indexes, func(a, b int) int {
			return compareBase(firstMedia(request.Units[a]), firstMedia(request.Units[b]))
		})
		show := &sharedShow{folder: m.unitFolder(request.SourcePath, request.Units[indexes[0]])}
		for _, index := range indexes {
			unit := request.Units[index]
			show.relPaths = append(show.relPaths, firstMedia(unit))
			show.media = append(show.media, unit.Media...)
			shows[index] = show
		}
	}
	return shows
}

func relPathsOf(media []inspect.File) []string {
	out := make([]string, len(media))
	for i, file := range media {
		out[i] = file.RelPath
	}
	return out
}

func compareBase(a, b string) int {
	return slices.Compare([]string{path.Base(a), a}, []string{path.Base(b), b})
}

// typicalRuntime is the middle one of the files' measured lengths, zero when none was measured.
func typicalRuntime(request batch.MatchRequest, media []inspect.File) time.Duration {
	var lengths []time.Duration
	for _, file := range media {
		if length := request.Scanned[file.RelPath].Probe.Measured.Duration; length >= sampleRuntime {
			lengths = append(lengths, length)
		}
	}
	if len(lengths) == 0 {
		return 0
	}
	slices.Sort(lengths)
	return lengths[len(lengths)/2]
}
