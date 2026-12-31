package tv

import (
	"context"
	"fmt"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// ProviderContinued names a Review choice for a file numbered past its season's end: its external id is the series'
// TheTVDB id, the season and the episode it really is ("78804:2:1").
const ProviderContinued = "tv:continued"

// shortestTitleKey keeps a name that normalises to almost nothing from matching an episode.
const shortestTitleKey = 4

// episodeLister reads a series' episodes for a second look at files its numbers could not place.
type episodeLister interface {
	GetOf(ctx context.Context, mediaType string, categoryID, workID int64, now time.Time) (library.SeriesDetailRow, error)
}

// secondLook reads one series' episodes once, for the files of a folder that its numbers did not place.
type secondLook struct {
	reader     episodeLister
	categoryID int64
	workID     int64
	now        time.Time
	read       bool
	detail     library.SeriesDetailRow
	// fs and root read a file's directory for sidecar subtitles; nil fs looks at none.
	fs   fsx.FS
	root string
	// placing holds the episode refs other files of the unit are matched to, held once the unit is placed.
	placing map[string]bool
	// titled are the series' episodes by each title they have, as episodeKey compares them.
	titled episodeTitles
}

// episodeTitles are episodes by each of their titles, normalised; the names of a folder's files are looked up in it.
type episodeTitles map[string][]library.SeriesEpisode

func titlesOf(episodes []library.SeriesEpisode) episodeTitles {
	titles := make(episodeTitles, len(episodes))
	for _, episode := range episodes {
		keys := []string{episodeKey(episode.Title)}
		for _, alt := range episode.AltTitles {
			if key := episodeKey(alt); !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		for _, key := range keys {
			if len(key) >= shortestTitleKey {
				titles[key] = append(titles[key], episode)
			}
		}
	}
	return titles
}

// regular is the one regular episode of a title; false when none has it or several do.
func (t episodeTitles) regular(key string) (library.SeriesEpisode, bool) {
	var found []library.SeriesEpisode
	for _, episode := range t[key] {
		if episode.Season > 0 {
			found = append(found, episode)
		}
	}
	if len(found) != 1 {
		return library.SeriesEpisode{}, false
	}
	return found[0], true
}

func (l *secondLook) series(ctx context.Context) library.SeriesDetailRow {
	if !l.read {
		l.read = true
		if l.workID != 0 && l.reader != nil {
			// A failed read only leaves the files in the queue.
			l.detail, _ = l.reader.GetOf(ctx, MediaType, l.categoryID, l.workID, l.now)
		}
	}
	return l.detail
}

func (l *secondLook) titles(ctx context.Context) episodeTitles {
	if l.titled == nil {
		l.titled = titlesOf(l.series(ctx).Episodes)
	}
	return l.titled
}

// byTitle is the episode an unnumbered file's name, or the title tag inside it, is the exact, unique title of (ADR-41:
// a folder of documentaries named after their episodes); a title several episodes share is settled by the file's
// runtime when exactly one of them runs that long. Nothing otherwise.
func (l *secondLook) byTitle(ctx context.Context, relPath, tagTitle string, duration time.Duration) []library.PartKey {
	titles := l.titles(ctx)
	stem := strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	names := []string{stem}
	if at := strings.LastIndex(stem, " - "); at >= 0 {
		names = append(names, stem[at+3:])
	}
	if tagTitle != "" {
		names = append(names, tagTitle)
	}
	for _, name := range names {
		key := episodeKey(name)
		found := titles[key]
		if len(found) > 1 {
			found = nearRuntime(found, duration)
		}
		if len(found) == 1 {
			return []library.PartKey{{MediaRef: MediaRef(found[0].Season, found[0].Number)}}
		}
	}
	return nil
}

// byTags is the episode a file's own season and episode tags name, when the series has it.
func (l *secondLook) byTags(ctx context.Context, tags mediatool.Tags) []library.PartKey {
	seasonText, episodeText := tags.First("season_number", "season"), tags.First("episode_sort", "episode_id", "episode")
	season, seasonErr := strconv.Atoi(seasonText)
	number, numberErr := strconv.Atoi(episodeText)
	if seasonErr != nil || numberErr != nil || season < 0 || number <= 0 {
		return nil
	}
	for _, episode := range l.series(ctx).Episodes {
		if episode.Season == season && episode.Number == number {
			return []library.PartKey{{MediaRef: MediaRef(season, number)}}
		}
	}
	return nil
}

// bySidecar is the episode the subtitle files beside a lone video name: a release folder whose video is named anything
// but whose subtitles carry the episode number. Several videos in the folder, or subtitles disagreeing, name nothing.
func (l *secondLook) bySidecar(relPath string, now time.Time) []library.PartKey {
	if l.fs == nil {
		return nil
	}
	dir := path.Dir(relPath)
	entries, err := l.fs.ReadDir(path.Join(l.root, dir))
	if err != nil {
		return nil
	}
	var keys []library.PartKey
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		name := path.Join(dir, entry.Name)
		switch {
		case name == relPath:
		case filekind.Of(name) == filekind.Video && filekind.IsFeature(name):
			return nil
		case filekind.Of(name) == filekind.Subtitle:
			info, ok := parsetv.ParsePath(strings.TrimSuffix(name, path.Ext(name)), now)
			found := partKeys(info)
			if !ok || len(found) == 0 || (keys != nil && !slices.Equal(keys, found)) {
				return nil
			}
			keys = found
		}
	}
	return keys
}

// runtimeTolerance is how far a file's length may be from an episode's listed runtime and still be that episode.
const runtimeTolerance = 0.15

// nearRuntime keeps the episodes whose listed runtime the file's length is within the tolerance of, when exactly one
// does; all of them otherwise, since a runtime that cannot tell them apart must not pick one.
func nearRuntime(episodes []library.SeriesEpisode, duration time.Duration) []library.SeriesEpisode {
	if duration <= 0 {
		return episodes
	}
	var near []library.SeriesEpisode
	for _, episode := range episodes {
		listed := float64(episode.RuntimeMs)
		if listed > 0 && math.Abs(float64(duration.Milliseconds())-listed) <= listed*runtimeTolerance {
			near = append(near, episode)
		}
	}
	if len(near) == 1 {
		return near
	}
	return episodes
}

// sampleRuntime is the length under which an unplaced video is a sample or a trailer, not an episode of anything.
const sampleRuntime = 2 * time.Minute

// episodeTitled is whether an episode's title, or one it has in another language, normalises to the key.
func episodeTitled(episode library.SeriesEpisode, key string) bool {
	if episodeKey(episode.Title) == key {
		return true
	}
	for _, alt := range episode.AltTitles {
		if episodeKey(alt) == key {
			return true
		}
	}
	return false
}

// runsPast is the episode a number past the end of its season counts on to: S01E19 of a first season of 18 is S02E01.
// False when the number is inside its season or the seasons end first.
func runsPast(episodes []library.SeriesEpisode, season, number int) (int, int, bool) {
	counts := map[int]int{}
	last := 0
	for _, episode := range episodes {
		if episode.Season > 0 {
			counts[episode.Season]++
			last = max(last, episode.Season)
		}
	}
	if counts[season] == 0 || number <= counts[season] {
		return 0, 0, false
	}
	for ; season <= last; season++ {
		if number <= counts[season] {
			return season, number, true
		}
		number -= counts[season]
	}
	return 0, 0, false
}

// continued is the Review choice for a numbered file its series has no such episode for, when counting on past the
// season's end lands on an episode. A release that numbers a whole show as one season duplicates the seasons held.
func (l *secondLook) continued(ctx context.Context, relPath string) (model.Identification, bool) {
	info, ok := parsetv.ParsePath(relPath, l.now)
	if !ok || info.Special || info.SeasonNumber == 0 || len(info.EpisodeNumbers) == 0 {
		return model.Identification{}, false
	}
	series := l.series(ctx)
	tvdb, known := series.IDs[ProviderTVDB]
	if !known {
		return model.Identification{}, false
	}
	group, parts, found := l.titles(ctx).titledEpisode(relPath)
	if !found {
		if group, parts, found = countedOn(series.Episodes, info); !found {
			return model.Identification{}, false
		}
	}
	return model.Identification{
		Strategy:   "numbering",
		ExternalID: &model.ExternalID{Provider: ProviderContinued, ExternalID: continuedID(tvdb, group, parts), Confidence: 1},
		Precedence: model.PrecedenceSearched,
		Confidence: 0.5,
		Evidence:   []model.MatchEvidence{{Kind: "parse", Detail: continuedDetail(series, l.placing, info.SeasonNumber, group, parts)}},
	}, true
}

// outranksNumber is the one episode a single-numbered file's name titles exactly when its number points to another
// episode: numbering is likelier wrong than the title. Nothing when the title is the numbered episode's own or names
// no unique episode.
func (t episodeTitles) outranksNumber(relPath string, keys []library.PartKey) ([]library.PartKey, bool) {
	if len(keys) != 1 || keys[0].MediaRef == "" {
		return nil, false
	}
	found, ok := t.regular(fileEpisodeTitle(relPath))
	if !ok {
		return nil, false
	}
	ref := MediaRef(found.Season, found.Number)
	if ref == keys[0].MediaRef {
		return nil, false
	}
	return []library.PartKey{{MediaRef: ref}}, true
}

// byTitleOverNumber is outranksNumber over the series this look reads.
func (l *secondLook) byTitleOverNumber(ctx context.Context, relPath string, keys []library.PartKey) []library.PartKey {
	if len(keys) != 1 || len(fileEpisodeTitle(relPath)) < shortestTitleKey {
		return keys
	}
	if own, found := l.titles(ctx).outranksNumber(relPath, keys); found {
		return own
	}
	return keys
}

// titledEpisode is the one episode the title a file's name carries after its number names, the stronger evidence.
func (t episodeTitles) titledEpisode(relPath string) (int, []int, bool) {
	found, ok := t.regular(fileEpisodeTitle(relPath))
	return found.Season, []int{found.Number}, ok
}

// countedOn is where a file's numbers count on to, all in one season.
func countedOn(episodes []library.SeriesEpisode, info parsetv.Info) (int, []int, bool) {
	group := 0
	var parts []int
	for _, number := range info.EpisodeNumbers {
		season, episode, past := runsPast(episodes, info.SeasonNumber, number)
		if !past || (group != 0 && season != group) {
			return 0, nil, false
		}
		group = season
		parts = append(parts, episode)
	}
	return group, parts, true
}

func continuedDetail(series library.SeriesDetailRow, placing map[string]bool, pastSeason, group int, parts []int) string {
	first := parts[0]
	label := fmt.Sprintf("S%02dE%02d", group, first)
	title, held := "", placing[MediaRef(group, first)]
	for _, episode := range series.Episodes {
		if episode.Season == group && episode.Number == first {
			title, held = episode.Title, held || episode.Present
		}
	}
	if held {
		return fmt.Sprintf("Duplicate episode: a second copy of %s %q, numbered on past season %d", label, title, pastSeason)
	}
	return fmt.Sprintf("%s %q, numbered on past season %d", label, title, pastSeason)
}

func continuedID(tvdb string, group int, parts []int) string {
	numbers := make([]string, len(parts))
	for index, part := range parts {
		numbers[index] = strconv.Itoa(part)
	}
	return tvdb + ":" + strconv.Itoa(group) + ":" + strings.Join(numbers, ",")
}

// ReadContinued reads a ProviderContinued external id.
func ReadContinued(externalID string) (tvdb string, group int, parts []int, ok bool) {
	fields := strings.Split(externalID, ":")
	if len(fields) != 3 {
		return "", 0, nil, false
	}
	group, err := strconv.Atoi(fields[1])
	if err != nil || group <= 0 {
		return "", 0, nil, false
	}
	for _, field := range strings.Split(fields[2], ",") {
		part, err := strconv.Atoi(field)
		if err != nil || part <= 0 {
			return "", 0, nil, false
		}
		parts = append(parts, part)
	}
	return fields[0], group, parts, true
}
