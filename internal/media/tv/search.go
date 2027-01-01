package tv

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
)

// ErrNotSearchable reports a desired item the TV search does not handle on its own (a single episode item).
var ErrNotSearchable = media.Refusal("tv: search: only season items are searched on their own")

// idParamNames are the structured id parameters tried after tvdbid, in order, for the providers a series is known by.
var idParamNames = []struct{ provider, param string }{
	{ProviderTVmaze, "tvmazeid"}, {ProviderTVRage, "rid"}, {ProviderIMDb, "imdbid"}, {ProviderTMDB, "tmdbid"},
}

// idTierParams are every id parameter a search asks by, one tier each.
func idTierParams() []string {
	params := []string{"tvdbid"}
	for _, one := range idParamNames {
		params = append(params, one.param)
	}
	return params
}

// ItemSearchResult is one season item's search; the shared result under TV's name.
type ItemSearchResult = judge.Result

// IndexerError is one indexer's own failure; the shared type under TV's name.
type IndexerError = judge.IndexerError

// Search is the TV candidate pipeline over one season item at a time.
type Search struct {
	works.Deps
	Series library.SeriesReader
	// InFlight, when set, answers the media refs of a season's episodes already being downloaded, which are not asked for again.
	InFlight func(ctx context.Context, itemID int64) (map[string]bool, error)
	// Broadcasts, when set, answers the parts of other series that are the same broadcast as these parts.
	Broadcasts func(ctx context.Context, partIDs []int64) ([]library.SameContent, error)
}

// wanted is what a season item is missing: the monitored episodes that have aired and have no file.
type wanted struct {
	season   int
	missing  map[int]library.SeriesEpisode // by episode number
	allCount int
	title    string
	aliases  []string
	tvdb     string
	// otherIDs are the series' ids by query parameter ("tvmazeid", "rid", ...) for indexers that lack tvdbid.
	otherIDs map[string]string
	year     int64
	// anime series are also searched by the absolute number releases carry; absolute maps it to the episode number.
	anime    bool
	absolute map[int]int
	// daily series are released under their air date, which is what their searches carry.
	daily bool
	// runtimeMs is an episode's usual length, to turn a release's size into a bitrate; zero when nothing says.
	runtimeMs int64
	// owned is, for an upgrade, what the file each wanted episode has now is: a release must strictly beat it.
	owned map[int]score.Facts
	// names are every title a release may call the series by, cleaned for comparison.
	names map[string]bool
	// anotherWork says a title reads as a different held series.
	anotherWork func(string) bool
	// scene reads a release's numbers as the scene's where TheXEM maps the series.
	scene sceneNumbers
	// numbers reads a release by every stored ordering.
	numbers numbering
	// broadcasts are the other series that air what this season holds, by the title their releases carry.
	broadcasts []broadcastNumbering
}

// broadcastNumbering is another series' own numbering of the episodes this season shares with it: a release named after
// that series is this season's episode that its season and number translate to.
type broadcastNumbering struct {
	title   string
	names   map[string]bool
	numbers map[Key]int
}

func seasonNumber(mediaRef string) (int, bool) {
	number, err := strconv.Atoi(strings.TrimPrefix(mediaRef, "s"))
	return number, err == nil && strings.HasPrefix(mediaRef, "s")
}

func (s Search) wantedFor(ctx context.Context, item librarydb.DesiredItem, only int) (wanted, error) {
	if item.SatisfactionKind != "SET" {
		return wanted{}, ErrNotSearchable
	}
	season, ok := seasonNumber(item.MediaRef)
	if !ok {
		return wanted{}, ErrNotSearchable
	}
	now := s.Clock.Now()
	var inFlight map[string]bool
	if s.InFlight != nil {
		var err error
		if inFlight, err = s.InFlight(ctx, item.ID); err != nil {
			return wanted{}, fmt.Errorf("series %d: %w", item.WorkID, err)
		}
	}
	detail, err := s.Series.GetOf(ctx, MediaType, item.CategoryID, item.WorkID, now)
	if err != nil {
		return wanted{}, fmt.Errorf("series %d: %w", item.WorkID, err)
	}
	w := wanted{
		season: season, missing: map[int]library.SeriesEpisode{}, title: detail.Summary.Title, aliases: detail.Aliases,
		tvdb: detail.IDs[ProviderTVDB], otherIDs: otherQueryIDs(detail.IDs), year: detail.Summary.Year, absolute: map[int]int{},
		anime: SeriesType(detail.Summary.Fields["series_type"]) == SeriesAnime,
		daily: SeriesType(detail.Summary.Fields["series_type"]) == SeriesDaily, scene: newSceneNumbers(detail.Episodes), numbers: newNumbering(detail.Episodes, now),
	}
	var runtimeSum, runtimeCount int64
	for _, episode := range detail.Episodes {
		if episode.Season != season {
			continue
		}
		w.allCount++
		if episode.RuntimeMs > 0 {
			runtimeSum, runtimeCount = runtimeSum+episode.RuntimeMs, runtimeCount+1
		}
		if absolute, err := strconv.Atoi(episode.Absolute); err == nil && absolute > 0 {
			w.absolute[absolute] = episode.Number
		}
		// An episode with neither a time nor a date is not asked for, whatever its row says of being announced.
		aired := (episode.AvailableAt > 0 || episode.Date != "") &&
			library.PartOut(episode.AvailableAt, episode.AvailableGrace, episode.Date, "", now)
		if inFlight[MediaRef(season, episode.Number)] {
			continue
		}
		switch {
		case only > 0:
			if episode.Number == only {
				w.missing[episode.Number] = episode
			}
		case episode.Monitored && !episode.Present && aired:
			w.missing[episode.Number] = episode
		}
	}
	// What is still downloading is the season's gap being filled, not a season with nothing left to fetch.
	if len(inFlight) == 0 {
		if err := s.addUpgrades(ctx, item, only, detail, &w); err != nil {
			return wanted{}, err
		}
	}
	w.names = parsetv.CleanTitleSet(w.title, w.aliases)
	w.anotherWork = func(title string) bool {
		id, held := works.FuzzyHeld(ctx, s.Series, MediaType, item.CategoryID, []string{title}, func(library.SeriesTitle) bool { return true })
		return held && id != item.WorkID
	}
	if err := s.addBroadcasts(ctx, season, detail, &w); err != nil {
		return wanted{}, err
	}
	switch {
	case runtimeCount > 0:
		w.runtimeMs = runtimeSum / runtimeCount
	default:
		w.runtimeMs = detail.RuntimeMs
	}
	return w, nil
}

// addBroadcasts reads the same-broadcast links of the season's episodes, so a release numbered by the other series is
// understood in this one's numbering.
func (s Search) addBroadcasts(ctx context.Context, season int, detail library.SeriesDetailRow, w *wanted) error {
	if s.Broadcasts == nil {
		return nil
	}
	numberOfPart := map[int64]int{}
	var partIDs []int64
	for _, episode := range detail.Episodes {
		if episode.Season == season && episode.PartID != 0 {
			numberOfPart[episode.PartID] = episode.Number
			partIDs = append(partIDs, episode.PartID)
		}
	}
	if len(partIDs) == 0 {
		return nil
	}
	links, err := s.Broadcasts(ctx, partIDs)
	if err != nil {
		return fmt.Errorf("series %d: same-broadcast links: %w", detail.Summary.WorkID, err)
	}
	byWork := map[int64]*broadcastNumbering{}
	for _, link := range links {
		otherSeason, otherNumber, ok := ParseMediaRef(link.OtherRef)
		if !ok {
			continue
		}
		entry := byWork[link.OtherWorkID]
		if entry == nil {
			entry = &broadcastNumbering{title: link.OtherWorkTitle, names: parsetv.CleanTitleSet(link.OtherWorkTitle, nil), numbers: map[Key]int{}}
			byWork[link.OtherWorkID] = entry
		}
		entry.numbers[Key{otherSeason, otherNumber}] = numberOfPart[link.PartID]
	}
	// In a fixed order, as only the first few episodes are asked for by these names.
	for _, workID := range slices.Sorted(maps.Keys(byWork)) {
		w.broadcasts = append(w.broadcasts, *byWork[workID])
	}
	return nil
}

// broadcastCoverage is the wanted episodes of this season a release holds when it is named after another series that
// airs them, read in that series' numbering; false when the release is this series' own or no such series' episode.
func (w wanted) broadcastCoverage(info parsetv.Info) ([]int, bool) {
	if len(w.broadcasts) == 0 || len(info.EpisodeNumbers) == 0 || info.SeasonExtra || w.titled(info) {
		return nil, false
	}
	var numbers []int
	for _, other := range w.broadcasts {
		if !other.names[parsetv.CleanTitle(info.SeriesTitle)] && !other.names[parsetv.CleanTitle(info.TitleWithoutYear)] {
			continue
		}
		for _, number := range info.EpisodeNumbers {
			if mine, linked := other.numbers[Key{info.SeasonNumber, number}]; linked {
				if _, missing := w.missing[mine]; missing && !slices.Contains(numbers, mine) {
					numbers = append(numbers, mine)
				}
			}
		}
	}
	slices.Sort(numbers)
	return numbers, len(numbers) > 0
}

// ReleaseParts are the media refs of the wanted episodes a release holds, so a download can be told from another of the
// same season; empty when it holds none that can be named.
func (s Search) ReleaseParts(ctx context.Context, itemID int64, release library.ReleaseCandidate) []string {
	item, err := s.Desired.Get(ctx, itemID)
	if err != nil {
		return nil
	}
	w, err := s.wantedFor(ctx, item, 0)
	if err != nil {
		return nil
	}
	info, ok := parsetv.Parse(release.Title, s.Clock.Now())
	if !ok {
		return nil
	}
	// The release was judged for this season, often by the indexer's ids, so its title need not name the series.
	numbers, covered := w.coverageOf(info, true, release.Title)
	if !covered {
		return nil
	}
	refs := make([]string, len(numbers))
	for i, number := range numbers {
		refs[i] = MediaRef(w.season, number)
	}
	return refs
}

// addUpgrades makes the monitored episodes whose file misses the library's cutoff the wanted ones when the season has
// no aired gap left to fill: an UPGRADABLE season, or one that is only partial because episodes have yet to air.
func (s Search) addUpgrades(ctx context.Context, item librarydb.DesiredItem, only int, detail library.SeriesDetailRow, w *wanted) error {
	if only > 0 || len(w.missing) > 0 || s.Settings == nil || (item.State != ItemStateUpgradable && item.State != "PARTIAL") {
		return nil
	}
	files, err := seasonFiles(ctx, s.Series, item.ID)
	if err != nil {
		return err
	}
	below := works.BelowCutoff(s.Settings.Snapshot(), item.CategoryID, files)
	for _, episode := range detail.Episodes {
		if file, isBelow := below[strconv.Itoa(episode.Number)]; isBelow && episode.Season == w.season && episode.Monitored {
			w.missing[episode.Number] = episode
			if w.owned == nil {
				w.owned = map[int]score.Facts{}
			}
			w.owned[episode.Number] = file.Facts
		}
	}
	return nil
}

// seasonFiles are a season item's files as the cutoff check and the upgrade search judge them, one per episode a file
// holds; Ref is the episode's number within the season.
func seasonFiles(ctx context.Context, reader library.SeriesReader, itemID int64) ([]works.File, error) {
	files, err := reader.SeasonFiles(ctx, itemID)
	if err != nil {
		return nil, err
	}
	out := make([]works.File, len(files))
	for index, file := range files {
		out[index] = works.File{
			MediaObjectID: file.File.MediaObjectID, Ref: strconv.Itoa(file.Episode), AddedAt: file.AddedAt, Measured: file.Measured,
			Monitored: file.Monitored, Facts: FileFacts(file.File),
		}
	}
	return out, nil
}

// otherQueryIDs maps a series' ids to the parameters an indexer takes them by; imdbid goes without its "tt".
func otherQueryIDs(ids map[string]string) map[string]string {
	out := map[string]string{}
	for _, one := range idParamNames {
		if id := strings.TrimPrefix(ids[one.provider], "tt"); id != "" {
			out[one.param] = id
		}
	}
	return out
}

// maxSceneSeasons bounds the scene seasons one TheTVDB season is asked as.
const maxSceneSeasons = 3

// sceneSeasons are the seasons the scene releases the missing episodes under, lowest first: the season itself unless
// TheXEM maps the series.
func (w wanted) sceneSeasons() []int {
	var seasons []int
	for number := range w.missing {
		seasons = append(seasons, w.scene.scene(Key{w.season, number}).Season)
	}
	slices.Sort(seasons)
	seasons = slices.Compact(seasons)
	return seasons[:min(len(seasons), maxSceneSeasons)]
}

// maxEpisodeQueries bounds the per-episode searches a season may cost; the lowest numbers go first, so repeated hunts
// walk the season as the ones found drop out.
const maxEpisodeQueries = 5

// maxDailyQueries bounds the air-date searches of a daily series, newest first.
const maxDailyQueries = 5

// queries builds the tiers of one season's search: a daily series by air date, then the id query, then text in the
// spellings releases use. The numbers asked are the scene's, which is what indexers hold releases by.
func (w wanted) queries() [][]judge.Query {
	names := append([]string{w.title}, w.aliases...)
	if len(names) > 3 {
		names = names[:3]
	}
	// A release often leaves the leading article out, and an indexer wants every word asked for.
	if bare, cut := strings.CutPrefix(w.title, "The "); cut && !slices.Contains(names, bare) {
		names = append(slices.Clip(names), bare)
	}
	tiers := w.dailyQueries(names)
	tiers = append(tiers, w.numberedQueries(names)...)
	if broadcast := w.broadcastQueries(); len(broadcast) > 0 {
		tiers = append(tiers, broadcast)
	}
	return tiers
}

// broadcastQueries ask for the missing episodes by the name and numbering of the other series that airs them, last
// because a release named so is found only by text.
func (w wanted) broadcastQueries() []judge.Query {
	var queries []judge.Query
	for _, other := range w.broadcasts {
		keys := slices.SortedFunc(maps.Keys(other.numbers), func(a, b Key) int {
			return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Number, b.Number))
		})
		for _, key := range keys {
			if _, missing := w.missing[other.numbers[key]]; missing && len(queries) < maxEpisodeQueries {
				queries = append(queries, judge.Query{Function: "search", Text: fmt.Sprintf("%s S%02dE%02d", releasefacts.CleanQuery(other.title), key.Season, key.Number)})
			}
		}
	}
	return queries
}

// perEpisode says whether episodes are asked for one by one: when one is missing, or when fewer than half of the season
// is, since a season search answers a page of the newest releases and would never reach the older episodes.
func (w wanted) perEpisode() bool {
	return len(w.missing) == 1 || (len(w.missing) != w.allCount && len(w.missing)*2 < w.allCount)
}

// chosenEpisodes are the missing episodes a per-episode search asks for, lowest first.
func (w wanted) chosenEpisodes() []SceneNumber {
	numbers := slices.Sorted(maps.Keys(w.missing))
	numbers = numbers[:min(len(numbers), maxEpisodeQueries)]
	chosen := make([]SceneNumber, len(numbers))
	for i, number := range numbers {
		chosen[i] = w.scene.scene(Key{w.season, number})
	}
	return chosen
}

func (w wanted) idParams() map[string]string {
	idQueries := map[string]string{"tvdbid": w.tvdb}
	for param, id := range w.otherIDs {
		idQueries[param] = id
	}
	return idQueries
}

// dailyQueries ask for the newest missing episodes by air date: Newznab's convention is the year as the season and
// MM/DD as the episode, and releases are named "Show 2024 05 01".
func (w wanted) dailyQueries(names []string) [][]judge.Query {
	if !w.daily {
		return nil
	}
	var dated []time.Time
	for _, episode := range w.missing {
		if day, err := time.Parse(time.DateOnly, episode.Date); err == nil {
			dated = append(dated, day)
		}
	}
	slices.SortFunc(dated, func(a, b time.Time) int { return b.Compare(a) })
	dated = dated[:min(len(dated), maxDailyQueries)]
	if len(dated) == 0 {
		return nil
	}
	var tiers [][]judge.Query
	idQueries := w.idParams()
	for _, param := range idTierParams() {
		if idQueries[param] == "" {
			continue
		}
		var byID []judge.Query
		for _, day := range dated {
			byID = append(byID, judge.Query{
				Function: "tvsearch", Extra: map[string]string{param: idQueries[param], "season": day.Format("2006"), "ep": day.Format("01/02")},
				Needs: []string{param, "season", "ep"},
			})
		}
		tiers = append(tiers, byID)
	}
	var text []judge.Query
	for _, name := range names {
		for _, day := range dated {
			text = append(text, judge.Query{Function: "search", Text: releasefacts.CleanQuery(name) + " " + day.Format("2006 01 02")})
		}
	}
	return append(tiers, text)
}

// numberedQueries are the season and episode forms of the search.
func (w wanted) numberedQueries(names []string) [][]judge.Query {
	perEpisode := w.perEpisode()
	chosen := w.chosenEpisodes()
	seasons := w.sceneSeasons()
	// One missing episode is asked for alone; several add the season forms last, where a pack is still found.
	trailingSeason := perEpisode && len(w.missing) > 1

	var tiers [][]judge.Query
	idQueries := w.idParams()
	for _, param := range idTierParams() {
		if idQueries[param] == "" {
			continue
		}
		var byID []judge.Query
		if perEpisode {
			for _, episode := range chosen {
				byID = append(byID, judge.Query{
					Function: "tvsearch", Extra: map[string]string{param: idQueries[param], "season": strconv.Itoa(episode.Season), "ep": strconv.Itoa(episode.Number)},
					Needs: []string{param, "season", "ep"},
				})
			}
		} else {
			for _, season := range seasons {
				byID = append(byID, judge.Query{
					Function: "tvsearch", Extra: map[string]string{param: idQueries[param], "season": strconv.Itoa(season)}, Needs: []string{param, "season"},
				})
			}
		}
		tiers = append(tiers, byID)
	}

	var text, spelled, trailing []judge.Query
	for _, name := range names {
		clean := releasefacts.CleanQuery(name)
		if perEpisode {
			for _, episode := range chosen {
				text = append(text, judge.Query{Function: "search", Text: fmt.Sprintf("%s S%02dE%02d", clean, episode.Season, episode.Number)})
			}
		}
		for _, season := range seasons {
			if !perEpisode {
				text = append(text, judge.Query{Function: "search", Text: fmt.Sprintf("%s S%02d", clean, season)})
			} else if trailingSeason {
				trailing = append(trailing, judge.Query{Function: "search", Text: fmt.Sprintf("%s S%02d", clean, season)})
			}
			spelled = append(spelled, judge.Query{Function: "search", Text: fmt.Sprintf("%s Season %d", clean, season)})
		}
	}
	tiers = append(tiers, text)
	if w.anime {
		tiers = append(tiers, w.absoluteQueries(names))
	}
	if trailingSeason {
		var seasonIDs []judge.Query
		for _, param := range idTierParams() {
			if idQueries[param] == "" {
				continue
			}
			for _, season := range seasons {
				seasonIDs = append(seasonIDs, judge.Query{
					Function: "tvsearch", Extra: map[string]string{param: idQueries[param], "season": strconv.Itoa(season)}, Needs: []string{param, "season"},
				})
			}
		}
		if len(seasonIDs) > 0 {
			tiers = append(tiers, seasonIDs)
		}
		tiers = append(tiers, trailing)
	}
	tiers = append(tiers, spelled)
	if w.anime {
		for _, tier := range tiers {
			for index := range tier {
				tier[index].MoreCategories = []int{animeCategory}
			}
		}
	}
	return tiers
}

// animeCategory is Newznab's TV/Anime, where indexers file what Sonarr searches as its anime categories.
const animeCategory = 5070

// maxAbsoluteQueries bounds the per-episode searches an anime season may cost.
const maxAbsoluteQueries = 5

// absoluteQueries are the text searches anime releases answer to: "Title 062", one per missing episode that has an
// absolute number, the lowest first.
func (w wanted) absoluteQueries(names []string) []judge.Query {
	var numbers []int
	for absolute, number := range w.absolute {
		if _, missing := w.missing[number]; missing {
			if scene := w.scene.scene(Key{w.season, number}); scene.Absolute > 0 {
				absolute = scene.Absolute
			}
			numbers = append(numbers, absolute)
		}
	}
	slices.Sort(numbers)
	var queries []judge.Query
	for _, absolute := range numbers[:min(len(numbers), maxAbsoluteQueries)] {
		queries = append(queries, judge.Query{Function: "search", Text: fmt.Sprintf("%s %03d", releasefacts.CleanQuery(names[0]), absolute)})
	}
	return queries
}

func (s Search) shared() works.Search[wanted] {
	return works.Search[wanted]{
		Name: "tv", Spec: seasonSpec{s}, Deps: s.Deps,
	}
}

// SearchItem searches one season item: tiers widen until one finds a release that covers a missing episode, and every
// release that did is judged and recorded (a REJECT or DEFER is a finding, not silence).
func (s Search) SearchItem(ctx context.Context, itemID int64, conns []judge.Conn, at time.Time) (ItemSearchResult, error) {
	return s.shared().SearchPart(ctx, itemID, 0, conns, at)
}

// SearchEpisode is SearchItem for one episode of the season, whether or not it is monitored or already on disk; zero
// searches what the season is missing.
func (s Search) SearchEpisode(ctx context.Context, itemID int64, episode int, conns []judge.Conn, at time.Time) (ItemSearchResult, error) {
	return s.shared().SearchPart(ctx, itemID, episode, conns, at)
}

// SearchPart implements works.Searcher: a part of a season is an episode.
func (s Search) SearchPart(ctx context.Context, itemID int64, part int, conns []judge.Conn, at time.Time) (ItemSearchResult, error) {
	return s.shared().SearchPart(ctx, itemID, part, conns, at)
}

// JudgeFeed judges releases a feed listed against one wanted season, exactly as a search's would be; nothing is
// searched and the season's search record is left alone.
func (s Search) JudgeFeed(ctx context.Context, itemID int64, conn judge.Conn, raws []indexer.RawItem, at time.Time) (ItemSearchResult, error) {
	return s.shared().JudgeFeed(ctx, itemID, conn, raws, at)
}

// seasonSpec is works.Spec for a season item: its parts are its episodes, numbered within the season.
type seasonSpec struct{ search Search }

// Wanted implements works.Spec: the monitored episodes that have aired and lack a file, else those below the cutoff.
func (t seasonSpec) Wanted(ctx context.Context, item librarydb.DesiredItem, episode int, _ time.Time) (wanted, bool, error) {
	w, err := t.search.wantedFor(ctx, item, episode)
	return w, len(w.missing) > 0, err
}

// Queries implements works.Spec.
func (seasonSpec) Queries(w wanted) [][]judge.Query { return w.queries() }

// Names implements works.Spec: the series' names and the titles of the episodes asked for.
func (seasonSpec) Names(w wanted) []string {
	names := append([]string{w.title}, w.aliases...)
	for _, episode := range w.missing {
		names = append(names, episode.Title)
	}
	return names
}

// Owned implements works.Spec.
func (seasonSpec) Owned(w wanted) map[int]score.Facts { return w.owned }

// Read implements works.Spec: a release is wanted when it names the series and holds a wanted episode of the season.
func (seasonSpec) Read(w wanted, raw indexer.RawItem, conn judge.Conn, now time.Time) (works.Release, bool) {
	info, ok := parsetv.Parse(raw.Title, now)
	if !ok {
		return works.Release{}, false
	}
	// The indexer's own ids outrank the title: the same id is the series whatever the release calls it, another is not.
	verdict := works.CompareIDs(raw.IDs, w.providerIDs())
	numbers, broadcast := w.broadcastCoverage(info)
	if !broadcast {
		if verdict == works.IDsDiffer {
			return works.Release{}, false
		}
		if numbers, ok = w.coverageOf(info, verdict == works.IDsSame, raw.Title); !ok {
			return works.Release{}, false
		}
	}
	return w.release(info, raw, conn, numbers, broadcast), true
}

// titled says whether the release names this series. A bare title the release dates is accepted only when its year is
// the series' (a year late or early is tolerated): the namesake of another decade is not this show.
func (w wanted) titled(info parsetv.Info) bool {
	// A release named exactly like another held series is that one's: "Show" for the plain show, not for "Show (US)".
	if w.anotherWork != nil && parsetv.CleanTitle(info.SeriesTitle) != parsetv.CleanTitle(w.title) && w.anotherWork(info.SeriesTitle) {
		return false
	}
	if w.names[parsetv.CleanTitle(info.SeriesTitle)] {
		return true
	}
	bare := w.names[parsetv.CleanTitle(info.TitleWithoutYear)]
	for _, title := range info.AllTitles {
		bare = bare || w.names[parsetv.CleanTitle(title)]
	}
	if !bare || w.year == 0 || info.Year == 0 || info.AirDate != "" || info.SeasonNumber == info.Year {
		return bare
	}
	return int(w.year)-info.Year >= -1 && int(w.year)-info.Year <= 1
}

// coverage says which of the wanted episodes the release holds; false when it is not this series, this season or
// anything wanted.
func (w wanted) coverage(info parsetv.Info) ([]int, bool) { return w.coverageOf(info, false, "") }

// providerIDs are the series' ids by provider, as releases state theirs.
func (w wanted) providerIDs() map[string]string {
	return map[string]string{
		"tvdb": w.tvdb, "tvmaze": w.otherIDs["tvmazeid"], "tmdb": w.otherIDs["tmdbid"], "imdb": w.otherIDs["imdbid"],
	}
}

// coverageOf is coverage; titleKnown says the indexer's ids already settled that the release is this series.
func (w wanted) coverageOf(info parsetv.Info, titleKnown bool, name string) ([]int, bool) {
	if numbers, ok := w.broadcastCoverage(info); ok {
		return numbers, true
	}
	if !titleKnown && !w.titled(info) {
		return nil, false
	}
	if info.SeasonExtra {
		return nil, false
	}
	switch {
	case info.FullSeason || info.MultiSeason && len(info.EpisodeNumbers) == 0:
		// A pack holds the episodes the scene releases under its seasons, which for a mapped series need not be ours.
		packSeasons := append([]int{info.SeasonNumber}, info.Seasons...)
		numbers := w.packCoverage(packSeasons)
		return numbers, len(numbers) > 0
	case len(info.EpisodeNumbers) > 0:
		numbers, _ := w.numberCoverage(info, name)
		return numbers, len(numbers) > 0
	case len(info.AbsoluteNumbers) > 0 && w.anime:
		var numbers []int
		if own, named := w.numbers.byEntry(info); named {
			numbers, _ := w.covered([][]Key{own})
			return numbers, len(numbers) > 0
		}
		for _, absolute := range info.AbsoluteNumbers {
			number, known := w.absolute[absolute]
			if episode, scene := w.scene.fromAbsolute[absolute]; scene {
				number, known = episode.Number, episode.Season == w.season
			}
			if _, missing := w.missing[number]; known && missing {
				numbers = append(numbers, number)
			}
		}
		return numbers, len(numbers) > 0
	case info.AirDate != "":
		numbers := w.airedOn(info.AirDate)
		return numbers, len(numbers) > 0
	}
	return nil, false
}

// numberCoverage is the wanted episodes a release numbering its episodes holds; rivals are the readings nothing in the
// name chooses between, the coverage then being all of theirs.
func (w wanted) numberCoverage(info parsetv.Info, name string) (numbers []int, rivals [][]Key) {
	reading, readings := w.numbers.decide(info, name, 0)
	if reading != nil {
		readings = [][]Key{reading}
	}
	if len(readings) == 0 {
		var own []Key
		for _, number := range info.EpisodeNumbers {
			own = append(own, w.scene.episode(info.SeasonNumber, number))
		}
		readings = [][]Key{own}
	}
	return w.covered(readings)
}

// packCoverage is the wanted episodes of a season pack, by the series' own order (the scene's where mapped), so a
// series whose orders cut seasons differently still gets its packs; each file is read by both orders at import. Another
// order is asked only for a season the series' own does not have.
func (w wanted) packCoverage(seasons []int) []int {
	var numbers []int
	for number := range w.missing {
		if slices.Contains(seasons, w.scene.scene(Key{w.season, number}).Season) {
			numbers = append(numbers, number)
		}
	}
	slices.Sort(numbers)
	// TheXEM's own statement of a mapped series' seasons stands alone.
	if w.scene.mapped() || w.numbers.has(seasons) {
		return numbers
	}
	for _, order := range slices.Sorted(maps.Keys(w.numbers.moved)) {
		var reading []Key
		for own, episode := range w.numbers.episodes {
			ref, moved := episode.Orders[order]
			if season, _ := splitRef(ref); moved && slices.Contains(seasons, season) {
				reading = append(reading, own)
			}
		}
		if len(reading) > 0 {
			numbers, _ = w.covered([][]Key{reading})
			return numbers
		}
	}
	return numbers
}

// covered is the wanted episodes of this season the readings hold; they are rivals only when those differ.
func (w wanted) covered(readings [][]Key) (numbers []int, rivals [][]Key) {
	var first []int
	differ := false
	for index, reading := range readings {
		var held []int
		for _, key := range reading {
			if _, missing := w.missing[key.Number]; missing && key.Season == w.season {
				held = append(held, key.Number)
			}
		}
		if index == 0 {
			first = held
		}
		differ = differ || !slices.Equal(held, first)
		for _, number := range held {
			if !slices.Contains(numbers, number) {
				numbers = append(numbers, number)
			}
		}
	}
	slices.Sort(numbers)
	if differ {
		rivals = readings
	}
	return numbers, rivals
}

// ambiguousNumbering are the readings of a release nothing chooses between, nil when it means one thing.
func (w wanted) ambiguousNumbering(info parsetv.Info, name string) [][]Key {
	if info.SeasonExtra || info.FullSeason || info.MultiSeason && len(info.EpisodeNumbers) == 0 || len(info.EpisodeNumbers) == 0 {
		return nil
	}
	_, rivals := w.numberCoverage(info, name)
	return rivals
}

// airedOn are the missing episodes a release dated day holds: every one aired that day (a double bill), else the only
// one aired a day either side, since the provider's air date and the release's can differ by a time zone.
func (w wanted) airedOn(day string) []int {
	var exact, near []int
	released, err := time.Parse(time.DateOnly, day)
	for number, episode := range w.missing {
		if episode.Date == day {
			exact = append(exact, number)
			continue
		}
		if aired, parsed := time.Parse(time.DateOnly, episode.Date); err == nil && parsed == nil &&
			aired.Sub(released).Abs() == 24*time.Hour {
			near = append(near, number)
		}
	}
	slices.Sort(exact)
	if len(exact) > 0 {
		return exact
	}
	if len(near) == 1 {
		return near
	}
	return nil
}

// packSize is how many episodes the seasons a pack names have together, this season's when they are not the series' own.
func (w wanted) packSize(info parsetv.Info) int {
	if !info.MultiSeason {
		return w.allCount
	}
	count := 0
	for own := range w.numbers.episodes {
		if slices.Contains(info.Seasons, own.Season) {
			count++
		}
	}
	return max(count, w.allCount)
}

// releaseEpisodes is how many episodes a release holds: the ones its name numbers, else the season it is a pack of.
func releaseEpisodes(info parsetv.Info, covered, seasonEpisodes int) int {
	switch {
	case len(info.EpisodeNumbers) > 0:
		return len(info.EpisodeNumbers)
	case info.FullSeason || info.MultiSeason:
		return max(seasonEpisodes, covered)
	}
	return max(covered, 1)
}

// release is what a release holding these episodes claims to be.
func (w wanted) release(info parsetv.Info, raw indexer.RawItem, conn judge.Conn, numbers []int, broadcast bool) works.Release {
	facts := releasefacts.FromRelease(info.Claims, info.ReleaseGroup, raw, conn.Impl)
	held := releaseEpisodes(info, len(numbers), w.packSize(info))
	releasefacts.EstimateBitrate(&facts, raw.SizeBytes, held, w.runtimeMs)
	release := works.Release{
		Facts: facts, ReleaseGroup: info.ReleaseGroup, Revision: info.Claims.Version, Parts: numbers, Held: held,
		Share: float64(len(numbers)) / float64(len(w.missing)),
	}
	// Named after the other series, the release is numbered by it alone and this one's orderings have no say.
	if rivals := w.ambiguousNumbering(info, raw.Title); rivals != nil && !broadcast {
		rejection := w.numbers.ambiguity(rivals)
		release.Plausible = func(decision *model.Decision) {
			decision.Outcome = model.OutcomeReject
			decision.Rejections = append(decision.Rejections, rejection)
		}
	}
	return release
}

// ReadFuzzy implements works.FuzzySpec: the series under a title written or typed differently, in its year when the
// release names one; which episodes it holds is read as ever.
func (seasonSpec) ReadFuzzy(w wanted, raw indexer.RawItem, conn judge.Conn, now time.Time) (works.Release, string, bool) {
	info, ok := parsetv.Parse(raw.Title, now)
	if !ok || works.CompareIDs(raw.IDs, w.providerIDs()) == works.IDsDiffer {
		return works.Release{}, "", false
	}
	title := info.SeriesTitle
	if info.Year > 0 {
		title = info.TitleWithoutYear
		if w.year > 0 && (int(w.year)-info.Year < -1 || int(w.year)-info.Year > 1) {
			return works.Release{}, "", false
		}
	}
	hit, found := match.Fuzzy(title, append([]string{w.title}, w.aliases...), nil)
	// Without a year an article is all that may tell two series apart.
	if !found || info.Year == 0 && hasArticle(title) != hasArticle(hit.Title) || w.anotherWork != nil && w.anotherWork(title) {
		return works.Release{}, "", false
	}
	numbers, ok := w.coverageOf(info, true, raw.Title)
	if !ok {
		return works.Release{}, "", false
	}
	return w.release(info, raw, conn, numbers, false), strings.Join(hit.Reasons, ", "), true
}

// WiderNames implements works.FuzzySpec.
func (seasonSpec) WiderNames(w wanted) []string { return append([]string{w.title}, w.aliases...) }
