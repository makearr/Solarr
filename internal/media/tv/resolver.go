package tv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
)

// Resolver finds the series a folder or file name is: a {tvdb-N} id, a title or alias of a series the library holds,
// or a single exact-title hit at the providers, which it adds (Sonarr's Existing monitoring).
type Resolver struct {
	Service          Service
	Reader           library.SeriesReader
	Clock            clock.Clock
	Logger           *slog.Logger
	DefaultProfileID int64
	// Enrich asks a created work's slow providers afterwards; nil asks none.
	Enrich func(ctx context.Context, workID int64)
	// Aliases are the names an alias list gives a work of a title; nil knows none.
	Aliases func(ctx context.Context, mediaType string, categoryID int64, title string) []string
	// Lists say what a name the library does not hold stands for; nil knows nothing.
	Lists works.ListedLookup
	// Locks serialises the folders of one name, so the season directories of a series a scan reads side by side ask
	// the providers once between them; nil means no serialising.
	Locks *keyedlock.Locks
	// Resolved remembers the series of each folder; nil remembers none.
	Resolved *FolderMemory
	// Threshold is import.auto_commit_confidence; nil takes its default.
	Threshold  func() float64
	Categories interface {
		Category(id int64) (settings.Category, bool)
		ProfileFor(category settings.Category, fallback int64) int64
	}
}

// releaseMarker is what a download's folder name has and a library's series folder does not.
var releaseMarker = regexp.MustCompile(`(?i)(?:^|[\s._-])(?:S\d{1,3}(?:E\d{1,4})?|\d{3,4}[pi]|WEB(?:-?DL|RIP)?|HDTV|BluRay|BDRip|DVDRip|x26[45]|H[. ]?26[45]|HEVC|AAC|DDP?\d|REPACK|PROPER|COMPLETE|NF|AMZN)(?:$|[\s._-])`)

// fansubGroupTag is the "[Group] " a fansub batch folder starts with, which no series folder does.
var fansubGroupTag = regexp.MustCompile(`^\s*\[[^\]]+\]\s+\S`)

// looksLikeRelease says whether a folder is named like a release rather than a series: "Around the World in 80
// Gardens" has a number in it and is not one.
func looksLikeRelease(name string) bool {
	return releaseMarker.MatchString(name) || fansubGroupTag.MatchString(name) || (!strings.Contains(name, " ") && strings.Count(name, ".") >= 3)
}

// FolderGuess is what a series folder's name says about the series.
type FolderGuess struct {
	Title  string
	Year   int
	TVDBID int64
	TMDBID int64
	IMDbID string
	// Path is the folder's full path, which keys what was remembered of it: two folders of one name in different places
	// are different series. Empty keys by the folder name alone.
	Path string
	// Suggested marks ids a media server matched to the folder, which unlike an id written in a name or nfo can be wrong.
	Suggested bool
	// Runtime is how long one of the files runs, typically; zero when none was measured.
	Runtime time.Duration
}

var (
	idInName   = regexp.MustCompile(`(?i)[\[{(]\s*tvdb(?:id)?[-= ]?(\d+)\s*[\]})]`)
	tmdbInName = regexp.MustCompile(`(?i)[\[{(]\s*tmdb(?:id)?[-= ]?(\d+)\s*[\]})]`)
	imdbInName = regexp.MustCompile(`(?i)[\[{(]\s*imdb(?:id)?[-= ]?(tt\d+)\s*[\]})]`)
	yearInName = regexp.MustCompile(`\s*[\[(]((?:19|20)\d{2})[\])]\s*$`)
	// seasonInName is a season ("Show - Season 3", "Show S03", "Show (Season 3)") or a whole run ("Show Complete Series") a folder adds to the series' title.
	seasonInName = regexp.MustCompile(`(?i)[\s._-]*[\[(]?\s*(?:(?:season|series|saison|staffel)[\s._-]*\d{1,2}|s\d{1,2}|complete(?:[\s._-]*series)?)\s*[\])]?\s*$`)
	bracketIDs   = regexp.MustCompile(`(?i)\s*[\[{(]\s*(?:tvdb|tmdb|imdb|tvmaze)(?:id)?[-= ]?[\w]+\s*[\]})]`)
)

// GuessFolder reads a series folder name: the title, a trailing year and an embedded TheTVDB, TMDB or IMDb id
// ({tvdb-123}, [tmdbid-123], {imdb-tt123}), as Sonarr, Jellyfin and Plex write them.
func GuessFolder(name string) FolderGuess {
	guess := FolderGuess{}
	if m := idInName.FindStringSubmatch(name); m != nil {
		guess.TVDBID, _ = strconv.ParseInt(m[1], 10, 64)
	}
	if m := tmdbInName.FindStringSubmatch(name); m != nil {
		guess.TMDBID, _ = strconv.ParseInt(m[1], 10, 64)
	}
	if m := imdbInName.FindStringSubmatch(name); m != nil {
		guess.IMDbID = strings.ToLower(m[1])
	}
	title := strings.TrimSpace(bracketIDs.ReplaceAllString(name, ""))
	if m := yearInName.FindStringSubmatch(title); m != nil {
		guess.Year, _ = strconv.Atoi(m[1])
		title = strings.TrimSpace(yearInName.ReplaceAllString(title, ""))
	}
	if stripped := strings.TrimRight(seasonInName.ReplaceAllString(title, ""), " ._-"); stripped != "" {
		title = stripped
	}
	guess.Title = title
	return guess
}

// ExcludedSeries is what Resolve answers for a series the user deleted and asked not to see again: not a place to put
// the file, and not something to queue for review either.
const ExcludedSeries int64 = -1

// ResolveFolder is the series a folder is: the one held, or the id of the one ENSURE adds; neither lists the candidates.
// The files' episode numbers settle a title listed twice; named holds the ids of the folder's tvshow.nfo, which an id in its name outranks.
// judged are all the videos the answer is for, where relPaths, which the lookup reads, are only some of them.
func (c Resolver) ResolveFolder(ctx context.Context, categoryID int64, folder string, relPaths []string, named FolderGuess, judged ...string) (int64, *model.ExternalID, []model.Identification) {
	key := strconv.FormatInt(categoryID, 10) + "|" + strings.ToLower(cmp.Or(named.Path, folder))
	if c.Locks != nil {
		defer c.Locks.Lock(key)()
	}
	if folder == "" {
		return c.resolveFolder(ctx, categoryID, folder, relPaths, named, judged...)
	}
	if id, external, known := c.recall(ctx, key); known {
		return id, external, nil
	}
	id, external, candidates := c.resolveFolder(ctx, categoryID, folder, relPaths, named, judged...)
	// An excluded series is no place to put files, and removing the exclusion must take effect at once.
	if id > 0 || external != nil {
		c.Resolved.remember(key, id, external, c.now())
	}
	return id, external, candidates
}

func (c Resolver) now() time.Time {
	if c.Clock == nil {
		return time.Time{}
	}
	return c.Clock.Now()
}

// recall answers the series a folder was placed on, or the one it is to be added as, unless the memory is stale or the series is gone.
func (c Resolver) recall(ctx context.Context, key string) (int64, *model.ExternalID, bool) {
	id, external, known := c.Resolved.recall(key, c.now())
	if !known {
		return 0, nil, false
	}
	if external != nil {
		if held, found, err := c.Service.Series.WorkByProviderID(ctx, MediaType, external.Provider, external.ExternalID); err == nil && found {
			c.Resolved.remember(key, held, nil, c.now())
			return held, nil, true
		}
		return 0, external, true
	}
	if _, err := c.Reader.Basics(ctx, id); err != nil {
		c.Resolved.forget(key)
		return 0, nil, false
	}
	return id, nil, true
}

// folderMemoryLife is how long a folder's series is remembered: one scan or import run, not the life of the process.
const folderMemoryLife = 10 * time.Minute

// FolderMemory is the series each folder was placed on, so a directory of specials that alone cannot tell the series
// (its episodes were what decided the rest of the folder) is placed with the others.
type FolderMemory struct {
	mu     sync.Mutex
	series map[string]rememberedSeries
}

type rememberedSeries struct {
	id       int64
	external *model.ExternalID
	at       time.Time
}

func (m *FolderMemory) recall(key string, now time.Time) (int64, *model.ExternalID, bool) {
	if m == nil {
		return 0, nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	found, known := m.series[key]
	if known && now.Sub(found.at) > folderMemoryLife {
		delete(m.series, key)
		return 0, nil, false
	}
	return found.id, found.external, known
}

func (m *FolderMemory) remember(key string, id int64, external *model.ExternalID, now time.Time) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.series == nil {
		m.series = map[string]rememberedSeries{}
	}
	m.series[key] = rememberedSeries{id: id, external: external, at: now}
}

func (m *FolderMemory) forget(key string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.series, key)
}

func (c Resolver) resolveFolder(ctx context.Context, categoryID int64, folder string, relPaths []string, named FolderGuess, judged ...string) (int64, *model.ExternalID, []model.Identification) {
	relPath := ""
	if len(relPaths) > 0 {
		relPath = relPaths[0]
	}
	name := folder
	if name == "" {
		if info, ok := parsetv.Parse(path.Base(relPath), c.Clock.Now()); ok {
			name = info.SeriesTitle
		}
	}
	// A download folder is a release name, not a series folder: its own title is what the series is called.
	if info, ok := parsetv.Parse(name, c.Clock.Now()); ok && info.SeriesTitle != "" && looksLikeRelease(name) {
		if info.Year > 0 {
			name = info.TitleWithoutYear + " (" + strconv.Itoa(info.Year) + ")"
		} else {
			name = info.SeriesTitle
		}
	}
	guess := GuessFolder(name)
	guess.Runtime = named.Runtime
	unnamed := guess.TVDBID == 0 && guess.TMDBID == 0 && guess.IMDbID == ""
	if unnamed && (!named.Suggested || !c.yearsContradict(ctx, named, guess.Year)) {
		guess.TVDBID, guess.TMDBID, guess.IMDbID = named.TVDBID, named.TMDBID, named.IMDbID
	}
	if guess.Title == "" && guess.TVDBID == 0 && guess.TMDBID == 0 && guess.IMDbID == "" {
		return 0, nil, nil
	}

	if guess.TVDBID > 0 {
		if id, held, err := c.Service.Series.WorkByProviderID(ctx, MediaType, ProviderTVDB, strconv.FormatInt(guess.TVDBID, 10)); err == nil && held {
			return id, nil, nil
		}
		id, external := c.seriesByIDs(ctx, IDs{TVDB: guess.TVDBID}, 1, guess.Title, guess.Year)
		return id, external, nil
	}
	if id, external := c.byNamedID(ctx, guess); id != 0 || external != nil { // -1 is an excluded series, kept as such
		return id, external, nil
	}

	if id, found := c.inLibrary(ctx, categoryID, guess); found {
		return id, nil, nil
	}
	candidates, err := c.search(ctx, categoryID, guess)
	if err != nil {
		c.Logger.Warn("tv series lookup failed", slog.String("folder", folder), slog.Any("error", err))
		return 0, nil, nil
	}
	if len(candidates) == 0 {
		return 0, nil, c.offeredByFewerWords(ctx, categoryID, guess)
	}
	// With a source silent, only a title that is the name's own places: the series it lacks may be the one meant.
	_, silent := httpx.Unanswered(ctx)
	if pick, confidence, ok := c.pick(ctx, candidates, guess, relPaths); ok && model.AcceptsFolderMatch(confidence, c.Threshold) && (!silent || plainlyNamed(pick, guess)) {
		if id, external := c.seriesByIDs(ctx, IDs{TVDB: pick.TVDBID, TMDB: pick.TMDBID}, confidence, pick.Title, pick.Year); id != 0 || external != nil {
			return id, external, nil
		}
	}
	offered := fitted(candidates, guess, silent)
	// A name in another language places when it is one series' alone, every source answered and the episode is in it;
	// a series that name raised without both is left to a person, however far it leads.
	checked := map[int64]parts{}
	partsOf := func(candidate Candidate) parts {
		held, done := checked[candidate.TVDBID]
		if !done || candidate.TVDBID == 0 {
			held = c.partsOf(ctx, candidate, relPaths, judged)
			checked[candidate.TVDBID] = held
		}
		return held
	}
	doubted := func(candidate Candidate) bool {
		held := partsOf(candidate)
		_, unheard := httpx.Unanswered(ctx)
		return unheard || held == partsMissing
	}
	if sole, ok := c.refit(ctx, candidates, guess, offered, doubted); ok && len(titleMatches(candidates, guess)) == 0 && model.AcceptsFolderMatch(model.FolderLooseMatch, c.Threshold) {
		if partsOf(sole) == partsHeld {
			if id, external := c.seriesByIDs(ctx, IDs{TVDB: sole.TVDBID, TMDB: sole.TMDBID}, model.FolderLooseMatch, sole.Title, sole.Year); id != 0 || external != nil {
				return id, external, nil
			}
		}
	}
	return 0, nil, offered
}

// parts is what a series says of the episodes a unit's files are numbered as.
type parts int

const (
	// partsUnnumbered is files that name no episode.
	partsUnnumbered parts = iota
	// partsHeld is every numbered episode listed by the series.
	partsHeld
	// partsMissing is one it does not list, or a series that cannot be asked.
	partsMissing
)

// partsOf looks the files' episode numbers up in the series. Samples, extras and files named as another show than the
// first do not count.
func (c Resolver) partsOf(ctx context.Context, candidate Candidate, relPaths, files []string) parts {
	if len(files) == 0 {
		files = relPaths
	}
	own := ""
	if len(relPaths) > 0 {
		if info, ok := parsetv.ParsePath(relPaths[0], c.Clock.Now()); ok {
			own = parsetv.CleanTitle(info.SeriesTitle)
		}
	}
	var numbered []parsetv.Info
	for _, relPath := range files {
		info, ok := parsetv.ParsePath(relPath, c.Clock.Now())
		if !ok || info.Special || !filekind.IsFeature(relPath) || len(info.EpisodeNumbers)+len(info.AbsoluteNumbers) == 0 {
			continue
		}
		if title := parsetv.CleanTitle(info.SeriesTitle); title != "" && own != "" && title != own {
			continue
		}
		numbered = append(numbered, info)
	}
	if len(numbered) == 0 {
		return partsUnnumbered
	}
	if candidate.TVDBID == 0 || c.Service.Skyhook == nil {
		return partsMissing
	}
	show, err := c.Service.Skyhook.Series(ctx, candidate.TVDBID)
	if err != nil {
		c.undecided(ctx, candidate, err)
		return partsMissing
	}
	type numbering struct{ season, episode int }
	seen, absolute := map[numbering]bool{}, map[int]bool{}
	for _, episode := range show.Episodes {
		seen[numbering{episode.SeasonNumber, episode.EpisodeNumber}] = true
		if episode.AbsoluteEpisodeNumber != nil {
			absolute[*episode.AbsoluteEpisodeNumber] = true
		}
	}
	for _, info := range numbered {
		for _, number := range info.EpisodeNumbers {
			if !seen[numbering{info.SeasonNumber, number}] {
				return partsMissing
			}
		}
		if len(info.EpisodeNumbers) == 0 {
			for _, number := range info.AbsoluteNumbers {
				if !absolute[number] {
					return partsMissing
				}
			}
		}
	}
	return partsHeld
}

// yearsContradict says the series a media server suggests first aired years from the year the folder gives: servers file
// a remake under the original. A year that cannot be learned contradicts nothing.
func (c Resolver) yearsContradict(ctx context.Context, suggested FolderGuess, folderYear int) bool {
	if folderYear == 0 || suggested.TVDBID == 0 {
		return false
	}
	var first int
	if id, held, err := c.Service.Series.WorkByProviderID(ctx, MediaType, ProviderTVDB, strconv.FormatInt(suggested.TVDBID, 10)); err == nil && held {
		basics, err := c.Reader.Basics(ctx, id)
		if err != nil {
			return false
		}
		first = int(basics.Year)
	} else if c.Service.Skyhook != nil {
		show, err := c.Service.Skyhook.Series(ctx, suggested.TVDBID)
		if err != nil {
			return false
		}
		first = yearOf(show.FirstAired)
	}
	if first == 0 || (first-folderYear >= -1 && first-folderYear <= 1) {
		return false
	}
	c.Logger.Warn("tv: a media server's series ignored: its year is not the folder's", slog.Int64("tvdb_id", suggested.TVDBID), slog.Int("series_year", first), slog.Int("folder_year", folderYear))
	return true
}

// byNamedID places a folder that names a TMDB or IMDb id: the series held under it, else the id to add it from; neither
// falls back to searching by title, as when TMDB is not configured to map an IMDb id.
func (c Resolver) byNamedID(ctx context.Context, guess FolderGuess) (int64, *model.ExternalID) {
	if guess.TMDBID > 0 {
		if id, held, err := c.Service.Series.WorkByProviderID(ctx, MediaType, ProviderTMDB, strconv.FormatInt(guess.TMDBID, 10)); err == nil && held {
			return id, nil
		}
		return c.seriesByIDs(ctx, IDs{TMDB: guess.TMDBID}, 1, guess.Title, guess.Year)
	}
	if guess.IMDbID != "" {
		if id, held, err := c.Service.Series.WorkByProviderID(ctx, MediaType, ProviderIMDb, guess.IMDbID); err == nil && held {
			return id, nil
		}
		return c.seriesByIDs(ctx, IDs{IMDb: guess.IMDbID}, 1, guess.Title, guess.Year)
	}
	return 0, nil
}

// searchLimit is how many hits one search keeps; a short list hides the right series behind its namesakes.
const searchLimit = 20

// search asks the providers for the folder's title and, when the folder gives a year, for the title with the year in
// brackets as TheTVDB names such a series: that puts "Forever (2014)" first where "Forever" buries it.
func (c Resolver) search(ctx context.Context, categoryID int64, guess FolderGuess) ([]Candidate, error) {
	found, err := c.Service.Search(ctx, guess.Title, guess.Year, searchLimit)
	asked := 1
	failed := 0
	if err != nil {
		failed++
	}
	merge := func(term string) {
		more, moreErr := c.Service.Search(ctx, term, guess.Year, searchLimit)
		asked++
		if moreErr != nil {
			failed++
		}
		for _, candidate := range more {
			if !slices.ContainsFunc(found, func(have Candidate) bool {
				return (candidate.TVDBID != 0 && have.TVDBID == candidate.TVDBID) || (candidate.TVDBID == 0 && have.TMDBID == candidate.TMDBID)
			}) {
				found = append(found, candidate)
			}
		}
	}
	if guess.Year > 0 {
		merge(guess.Title + " (" + strconv.Itoa(guess.Year) + ")")
	}
	// Sonarr writes "Title - Subtitle" for TheTVDB's "Title: Subtitle".
	if len(titleMatches(found, guess)) == 0 && strings.Contains(guess.Title, " - ") {
		merge(strings.ReplaceAll(guess.Title, " - ", ": "))
	}
	if failed == asked {
		return nil, err
	}
	standing := works.ListsSay(ctx, c.Lists, MediaType, categoryID, works.ListedWork, guess.Title).
		And(guess.Title, releasename.WithoutLanguageTail(guess.Title))
	for _, name := range standing.Names() {
		merge(name)
	}
	standing.Mark(len(found), func(i int) works.Candidate { return found[i].listedAs() }, func(i int, said string) {
		found[i].Known = append(found[i].Known, said)
	})
	if c.Aliases != nil {
		for i := range found {
			found[i].Listed = c.Aliases(ctx, MediaType, categoryID, trailingBrackets.ReplaceAllString(found[i].Title, ""))
		}
	}
	return found, nil
}

func (c Resolver) inLibrary(ctx context.Context, categoryID int64, guess FolderGuess) (int64, bool) {
	titles, err := c.Reader.TitlesOf(ctx, MediaType, categoryID)
	if err != nil {
		c.Logger.Warn("tv series titles unreadable", slog.Any("error", err))
		return 0, false
	}
	want := parsetv.CleanTitle(guess.Title)
	seen := map[int64]int64{}
	qualified := map[int64]bool{}
	unqualified := map[int64]bool{}
	for _, title := range titles {
		// An alias names another series as well ("Tzul Suxc: Jzari Suxc" is TVmaze's for The Clone Wars of 2008, which is not the 2003 series).
		if !title.Canonical {
			continue
		}
		if parsetv.CleanTitle(title.Title) == want || parsetv.CleanTitle(trailingBrackets.ReplaceAllString(title.Title, "")) == want {
			seen[title.WorkID] = title.Year
			qualified[title.WorkID] = qualified[title.WorkID] || (guess.Year > 0 && strings.Contains(title.Title, "("+strconv.Itoa(guess.Year)+")"))
			unqualified[title.WorkID] = unqualified[title.WorkID] || plainTitleKey(title.Title) == plainTitleKey(guess.Title)
		}
	}
	// A title matched as written and then set aside is a decision, which the second comparison does not reopen.
	named := len(seen) > 0
	// An alias names another series as well, so it decides only where no series is called so and the year agrees.
	if !named && guess.Year > 0 {
		for _, title := range titles {
			if !title.Canonical && parsetv.CleanTitle(title.Title) == want && title.Year != 0 && title.Year-int64(guess.Year) >= -1 && title.Year-int64(guess.Year) <= 1 {
				seen[title.WorkID], qualified[title.WorkID], unqualified[title.WorkID] = title.Year, false, true
			}
		}
		named = len(seen) > 0
	}
	if guess.Year == 0 {
		// A yearless folder is not shown to be a namesake that differs in a qualifier or an article ("Title (2024)",
		// "The Title"): the other may be unheld, so the providers' list and the episodes decide.
		for id := range seen {
			if !unqualified[id] {
				delete(seen, id)
			}
		}
	}
	if guess.Year > 0 {
		// A year within one of the first-aired year, or TheTVDB's own "(2003)" qualifier, is the folder's year.
		for id, year := range seen {
			if !qualified[id] && (year == 0 || year-int64(guess.Year) < -1 || year-int64(guess.Year) > 1) {
				delete(seen, id)
			}
		}
	}
	if !named {
		return works.FuzzyHeld(ctx, c.Reader, MediaType, categoryID, []string{guess.Title}, func(held library.SeriesTitle) bool {
			// Without a year an article is all that may tell two series apart.
			if guess.Year == 0 {
				return held.Canonical && hasArticle(held.Title) == hasArticle(guess.Title)
			}
			return held.Canonical && (held.Year == 0 || held.Year-int64(guess.Year) >= -1 && held.Year-int64(guess.Year) <= 1)
		})
	}
	if len(seen) != 1 {
		return 0, false
	}
	for id := range seen {
		return id, true
	}
	return 0, false
}

// seriesByIDs is ExcludedSeries for a series a person removed, else the id to add it from: the TVDB id when there is one.
func (c Resolver) seriesByIDs(ctx context.Context, ids IDs, confidence float64, title string, year int) (int64, *model.ExternalID) {
	if c.Service.IsExcluded(ctx, ids) {
		return ExcludedSeries, nil
	}
	date := ""
	if year > 0 {
		date = strconv.Itoa(year)
	}
	switch {
	case ids.TVDB > 0:
		return 0, &model.ExternalID{Provider: ProviderTVDB, ExternalID: strconv.FormatInt(ids.TVDB, 10), Confidence: confidence, Title: title, Date: date}
	case ids.TMDB > 0:
		return 0, &model.ExternalID{Provider: ProviderTMDB, ExternalID: strconv.FormatInt(ids.TMDB, 10), Confidence: confidence, Title: title, Date: date}
	case ids.IMDb != "":
		return 0, &model.ExternalID{Provider: ProviderIMDb, ExternalID: ids.IMDb, Confidence: confidence, Title: title, Date: date}
	}
	return 0, nil
}

// EnsureWork implements batch.WorkAdder: it stores the series with its episodes, with the library's profile and monitoring.
func (c Resolver) EnsureWork(ctx context.Context, categoryID int64, external model.ExternalID, asked string) (int64, bool, error) {
	asked = cmp.Or(asked, batch.AskedMonitor(ctx))
	var ids IDs
	switch external.Provider {
	case ProviderTVDB, ProviderTMDB:
		number, err := strconv.ParseInt(external.ExternalID, 10, 64)
		if err != nil || number <= 0 {
			return 0, false, fmt.Errorf("%w: %q", ErrNotASeriesID, external.ExternalID)
		}
		if external.Provider == ProviderTVDB {
			ids.TVDB = number
		} else {
			ids.TMDB = number
		}
	case ProviderIMDb:
		ids.IMDb = external.ExternalID
	default:
		return 0, false, fmt.Errorf("%w: %s %q", ErrNotASeriesID, external.Provider, external.ExternalID)
	}
	profile := c.DefaultProfileID
	monitor := MonitorExisting
	if category, ok := c.Categories.Category(categoryID); ok {
		profile = c.Categories.ProfileFor(category, profile)
		monitor = scanMonitor(category.TVMonitor)
	}
	switch asked {
	case batch.MonitorNone:
		monitor = MonitorNone
	case batch.MonitorAll:
		monitor = MonitorAll
	case batch.MonitorFuture:
		monitor = MonitorFuture
	case string(MonitorMissing), string(MonitorExisting), string(MonitorRecent), string(MonitorPilot), string(MonitorFirstSeason), string(MonitorLastSeason):
		monitor = MonitorOption(asked)
	}
	var result AddResult
	_, _, err := media.AddFast(ctx, c.Enrich, func(ctx context.Context) (int64, bool, error) {
		var err error
		result, err = c.Service.Add(ctx, AddRequest{IDs: ids, CategoryID: categoryID, ProfileID: profile, Monitor: monitor})
		return result.WorkID, result.Created, err
	})
	if err != nil {
		c.Logger.Warn("tv series could not be added", slog.String("external_id", external.ExternalID), slog.Any("error", err))
		return 0, false, err
	}
	return result.WorkID, result.Created, nil
}

var _ batch.WorkAdder = Resolver{}

// scanMonitor is the monitoring a scan gives a series it finds, from the library's own choice.
func scanMonitor(policy string) MonitorOption {
	switch policy {
	case settings.TVMonitorAll:
		return MonitorAll
	case settings.TVMonitorNone:
		return MonitorNone
	default:
		return MonitorExisting
	}
}

// pick chooses the candidate a folder is: the one with its title (and year), or the one whose episodes the folder's files
// fit; namesakes the episodes leave tied go by exact season episode counts. Anything less clear is a person's decision.
func (c Resolver) pick(ctx context.Context, candidates []Candidate, guess FolderGuess, relPaths []string) (Candidate, float64, bool) {
	matches := titleMatches(candidates, guess)
	if len(matches) == 1 {
		// A mark the name lacks says the title is one of several, whether or not the search returned the others.
		if markedOnly(matches[0], guess) && !c.vouched(ctx, matches[0], guess, relPaths) {
			return Candidate{}, 0, false
		}
		return matches[0], model.FolderExactMatch, true
	}
	if len(matches) > 1 {
		// A length that fits only one of them speaks before a count of numbers that several could hold.
		if picked, ok := c.byElimination(ctx, matches, guess, relPaths); ok {
			return picked, model.FolderSettledMatch, true
		}
		if picked, ok := c.byEpisodes(ctx, matches, relPaths, c.Clock.Now()); ok {
			return picked, model.FolderSettledMatch, true
		}
		picked, ok := c.bySeasonCounts(ctx, matches, relPaths, c.Clock.Now())
		return picked, model.FolderSettledMatch, ok
	}
	// A folder may name the form ("The Series") the provider's title leaves out, or the other way round.
	if formless := formlessMatches(candidates, guess); len(formless) == 1 {
		if guess.Year != 0 && formless[0].Year == guess.Year {
			return formless[0], model.FolderSettledMatch, true
		}
		return formless[0], model.FolderLooseMatch, true
	}
	matches = nearTitles(candidates, guess)
	if len(matches) == 0 && countNumbered(relPaths, c.Clock.Now()) >= episodesToTrustTheNumbers {
		// A folder named in another language still has its episode numbers: the top hits are judged by those alone.
		matches = candidates[:min(len(candidates), maxEpisodeJudged)]
	}
	picked, ok := c.byEpisodes(ctx, matches, relPaths, c.Clock.Now())
	return picked, model.FolderLooseMatch, ok
}

// titleMatches are the candidates named like the folder, ignoring TheTVDB's "(2014)" or "(US)" qualifier; a year the
// folder gives must be the candidate's, unless nothing has it and a candidate states none.
func titleMatches(candidates []Candidate, guess FolderGuess) []Candidate {
	want := parsetv.CleanTitle(guess.Title)
	var exact, yearless []Candidate
	for _, candidate := range candidates {
		if !hasTitle(candidate, want) && !match.NamesOneWork(guess.Title, candidate.names()) {
			continue
		}
		switch {
		case guess.Year == 0 || yearsAgree(candidate, guess.Year):
			exact = append(exact, candidate)
		case candidate.Year == 0:
			yearless = append(yearless, candidate)
		}
	}
	if len(exact) == 0 {
		return yearless
	}
	// CleanTitle drops articles, so "Tzul Suxc: Jzari Suxc" and "Tzul Suxc: The Clone Wars" are alike to it.
	if len(exact) > 1 {
		var plain []Candidate
		for _, candidate := range exact {
			if plainTitleKey(candidate.Title) == plainTitleKey(guess.Title) || plainTitleKey(trailingBrackets.ReplaceAllString(candidate.Title, "")) == plainTitleKey(guess.Title) {
				plain = append(plain, candidate)
			}
		}
		if len(plain) > 0 {
			return plain
		}
	}
	return exact
}

// formlessMatches are the candidates named like the folder but for what form either says the work is.
func formlessMatches(candidates []Candidate, guess FolderGuess) []Candidate {
	var found []Candidate
	for _, candidate := range candidates {
		if guess.Year != 0 && !yearsAgree(candidate, guess.Year) {
			continue
		}
		if slices.ContainsFunc(append([]string{candidate.Title}, candidate.AltTitles...), func(title string) bool {
			return titlekey.SameButForForm(trailingBrackets.ReplaceAllString(title, ""), guess.Title)
		}) {
			found = append(found, candidate)
		}
	}
	return found
}

// plainTitleKey is a title's letters and digits alone, lower case and without accents, articles kept.
// hasArticle says title begins with "the", "a" or "an".
func hasArticle(title string) bool {
	return titlekey.Fold(title, titlekey.Words) != titlekey.Fold(title, titlekey.WordsNoArticle)
}

func plainTitleKey(title string) string { return titlekey.Fold(title, titlekey.Compact) }

// yearsAgree is a candidate first aired within a year of the folder's, or one whose own title carries that year in
// brackets: TheTVDB's first-aired date and a release's year differ by a year more often than they are wrong.
func yearsAgree(candidate Candidate, year int) bool {
	if candidate.Year-year >= -1 && candidate.Year-year <= 1 && candidate.Year != 0 {
		return true
	}
	return strings.Contains(candidate.Title, "("+strconv.Itoa(year)+")")
}

// hasTitle reports whether a title of the candidate, with or without TheTVDB's qualifier, is the wanted one.
func hasTitle(candidate Candidate, want string) bool {
	for _, title := range slices.Concat([]string{candidate.Title}, candidate.AltTitles, candidate.Known) {
		if parsetv.CleanTitle(title) == want || parsetv.CleanTitle(trailingBrackets.ReplaceAllString(title, "")) == want {
			return true
		}
	}
	return false
}

// nearTitles are the first few candidates whose title starts or ends with the folder's, for the episodes to judge.
func nearTitles(candidates []Candidate, guess FolderGuess) []Candidate {
	want := parsetv.CleanTitle(guess.Title)
	var near []Candidate
	for _, candidate := range candidates {
		have := parsetv.CleanTitle(candidate.Title)
		if len(want) >= 4 && (strings.HasPrefix(have, want) || strings.HasSuffix(have, want)) && (guess.Year == 0 || candidate.Year == guess.Year || candidate.Year == 0) {
			near = append(near, candidate)
		}
		if len(near) == maxEpisodeJudged {
			break
		}
	}
	return near
}

// episodesToTrustTheNumbers is how many numbered files a folder needs for its numbers to name a series by themselves.
const episodesToTrustTheNumbers = 8

func countNumbered(relPaths []string, now time.Time) int {
	count := 0
	for _, relPath := range relPaths {
		if info, ok := parsetv.ParsePath(relPath, now); ok && !info.Special && len(info.EpisodeNumbers) > 0 {
			count++
		}
	}
	return count
}

const (
	// maxEpisodeJudged bounds the series fetched to compare episodes with.
	maxEpisodeJudged = 4
	// episodeFit is the share of a folder's numbered files a series must have the episodes of, and episodeLead how far
	// ahead of the next one it must be.
	episodeFit  = 0.8
	episodeLead = 0.15
)

// byEpisodes picks the candidate whose episode list has the most of the folder's files' numbers.
func (c Resolver) byEpisodes(ctx context.Context, candidates []Candidate, relPaths []string, now time.Time) (Candidate, bool) {
	if len(candidates) == 0 || c.Service.Skyhook == nil {
		return Candidate{}, false
	}
	type numbering struct{ season, episode int }
	titles := map[numbering]string{}
	var seasonal []numbering
	var absolute []int
	for _, relPath := range relPaths {
		info, ok := parsetv.ParsePath(relPath, now)
		if !ok || info.Special || info.SeasonNumber == 0 && len(info.AbsoluteNumbers) == 0 {
			continue
		}
		for _, number := range info.EpisodeNumbers {
			seasonal = append(seasonal, numbering{info.SeasonNumber, number})
			if title := fileEpisodeTitle(relPath); title != "" && len(info.EpisodeNumbers) == 1 {
				titles[numbering{info.SeasonNumber, number}] = title
			}
		}
		if len(info.EpisodeNumbers) == 0 {
			absolute = append(absolute, info.AbsoluteNumbers...)
		}
	}
	total := len(seasonal) + len(absolute)
	if total < 2 {
		return Candidate{}, false
	}
	best, second, bestAt, bestNumbers := -1.0, -1.0, -1, 0.0
	judged, gone := 0, 0
	for index, candidate := range candidates {
		if candidate.TVDBID == 0 {
			continue
		}
		show, err := c.Service.Skyhook.Series(ctx, candidate.TVDBID)
		if errors.Is(err, skyhook.ErrNotFound) {
			// A listing the provider no longer has is no rival; the search index keeps such entries for years.
			gone++
			continue
		}
		if err != nil {
			// A namesake that cannot be judged leaves the others looking like the only fit.
			c.undecided(ctx, candidate, err)
			return Candidate{}, false
		}
		judged++
		seen := make(map[numbering]bool, len(show.Episodes))
		titleOf := make(map[numbering]string, len(show.Episodes))
		seenAbsolute := map[int]bool{}
		for _, episode := range show.Episodes {
			seen[numbering{episode.SeasonNumber, episode.EpisodeNumber}] = true
			titleOf[numbering{episode.SeasonNumber, episode.EpisodeNumber}] = episodeKey(episode.Title)
			if episode.AbsoluteEpisodeNumber != nil {
				seenAbsolute[*episode.AbsoluteEpisodeNumber] = true
			}
		}
		fits := 0
		for _, n := range seasonal {
			if seen[n] {
				fits++
			}
		}
		for _, n := range absolute {
			if seenAbsolute[n] {
				fits++
			}
		}
		numbersFit := float64(fits) / float64(total)
		fit := numbersFit
		if len(titles) >= 2 {
			// The names of the episodes break a tie the numbers cannot: two series both have an S01E01.
			same := 0
			for number, title := range titles {
				if titleOf[number] == title {
					same++
				}
			}
			fit = (numbersFit + float64(same)/float64(len(titles))) / 2
		}
		switch {
		case fit > best:
			best, second, bestAt, bestNumbers = fit, best, index, numbersFit
		case fit > second:
			second = fit
		}
	}
	// A namesake only TMDB lists has no episodes to compare here; enough numbered files that fit settle it for the other.
	alone := judged == 1 && total >= episodesToTrustTheNumbers && unlistedNamesake(candidates)
	if judged+gone < 2 && !alone || bestAt < 0 || bestNumbers < episodeFit || best-max(second, 0) < episodeLead {
		return Candidate{}, false
	}
	return candidates[bestAt], true
}

// unlistedNamesake is true when the candidates share one title and one of them has no TheTVDB id.
func unlistedNamesake(candidates []Candidate) bool {
	unlisted := false
	for _, candidate := range candidates {
		if plainTitleKey(candidate.Title) != plainTitleKey(candidates[0].Title) {
			return false
		}
		unlisted = unlisted || candidate.TVDBID == 0
	}
	return unlisted
}

// bySeasonCounts picks the namesake whose every season has exactly as many episodes as the folder's files; none or
// several fitting is a person's decision.
func (c Resolver) bySeasonCounts(ctx context.Context, candidates []Candidate, relPaths []string, now time.Time) (Candidate, bool) {
	if c.Service.Skyhook == nil {
		return Candidate{}, false
	}
	held := map[int]map[int]bool{}
	for _, relPath := range relPaths {
		info, ok := parsetv.ParsePath(relPath, now)
		if !ok || info.Special || info.SeasonNumber == 0 {
			continue
		}
		for _, number := range info.EpisodeNumbers {
			if held[info.SeasonNumber] == nil {
				held[info.SeasonNumber] = map[int]bool{}
			}
			held[info.SeasonNumber][number] = true
		}
	}
	counts := make(map[int]int, len(held))
	for season, numbers := range held {
		counts[season] = len(numbers)
	}
	var fitting []Candidate
	for _, candidate := range candidates {
		if candidate.TVDBID == 0 {
			continue
		}
		show, err := c.Service.Skyhook.Series(ctx, candidate.TVDBID)
		if errors.Is(err, skyhook.ErrNotFound) {
			continue
		}
		if err != nil {
			c.undecided(ctx, candidate, err)
			return Candidate{}, false
		}
		listed := map[int]int{}
		for _, episode := range show.Episodes {
			listed[episode.SeasonNumber]++
		}
		if seasonCountsMatch(counts, listed) {
			fitting = append(fitting, candidate)
		}
	}
	if len(fitting) != 1 {
		return Candidate{}, false
	}
	return fitting[0], true
}

// undecided says a comparison of namesakes was abandoned because one could not be read; the folder goes to Review and
// the next scan tries again.
func (c Resolver) undecided(ctx context.Context, candidate Candidate, err error) {
	if ctx.Err() == nil && c.Logger != nil {
		c.Logger.Warn("namesakes not compared: a series could not be read", "tvdb_id", candidate.TVDBID, "error", err)
	}
}

// seasonCountsMatch is true when the folder has at least one numbered season and each has the listed episode count.
func seasonCountsMatch(folder, listed map[int]int) bool {
	if len(folder) == 0 {
		return false
	}
	for season, count := range folder {
		if listed[season] != count {
			return false
		}
	}
	return true
}

// fitted are the hits a person picks from, each scored for the clear-lead rule; an id the folder gives that named no
// series speaks against every hit.
func fitted(candidates []Candidate, guess FolderGuess, silent bool) []model.Identification {
	out := identifications(candidates)
	claim := claimOf(guess)
	want, namesakes := parsetv.CleanTitle(guess.Title), 0
	for _, candidate := range candidates {
		if hasTitle(candidate, want) {
			namesakes++
		}
	}
	next := 0
	for _, candidate := range candidates {
		if candidate.TVDBID == 0 && candidate.TMDBID == 0 {
			continue
		}
		out[next].Fit = match.Fit(claim, listingOf(candidate))
		out[next].Fit.Unsure = namesakes > 1 && hasTitle(candidate, want) || markedOnly(candidate, guess) || silent && !plainlyNamed(candidate, guess)
		if guess.TVDBID > 0 || guess.TMDBID > 0 || guess.IMDbID != "" {
			out[next].Fit.Contradiction = "id"
		}
		next++
	}
	return out
}

// claimOf is what a folder says of its series.
func claimOf(guess FolderGuess) match.Facts {
	claim := match.Facts{Titles: []string{guess.Title}}
	if guess.Year > 0 {
		claim.Date = strconv.Itoa(guess.Year)
	}
	return claim
}

// listingOf is what a search hit lists of itself.
func listingOf(candidate Candidate) match.Facts {
	listing := match.Facts{Titles: slices.Concat([]string{candidate.Title}, candidate.AltTitles, candidate.Known), Also: candidate.Listed}
	if candidate.Year > 0 {
		listing.Date = strconv.Itoa(candidate.Year)
	}
	return listing
}

func identifications(candidates []Candidate) []model.Identification {
	out := make([]model.Identification, 0, len(candidates))
	for rank, candidate := range candidates {
		// A hit only TMDB lists has no TheTVDB id; named as one it could not be picked in Review.
		provider, externalID := ProviderTVDB, candidate.TVDBID
		if externalID == 0 {
			provider, externalID = ProviderTMDB, candidate.TMDBID
		}
		if externalID == 0 {
			continue
		}
		out = append(out, model.Identification{
			Strategy:    "parse",
			ProviderTop: rank == 0,
			ExternalID:  &model.ExternalID{Provider: provider, ExternalID: strconv.FormatInt(externalID, 10), Confidence: 1 - 0.05*float64(rank)},
			Precedence:  model.PrecedenceSearched,
			Confidence:  max(0.1, 0.6-0.05*float64(rank)),
			Evidence:    model.ExternalID{Title: candidate.Title, Date: model.YearDate(candidate.Year), Picture: candidate.Poster}.Evidence(),
		})
	}
	return out
}

var fileTitle = regexp.MustCompile(`(?i)s\d{1,3}e\d{1,3}\s*-\s*(.+?)(?:\.[a-z0-9]{2,4})?$`)

// fileEpisodeTitle is the episode title a Sonarr-style file name carries after its numbering, normalised.
func fileEpisodeTitle(relPath string) string {
	if m := fileTitle.FindStringSubmatch(path.Base(relPath)); m != nil {
		return episodeKey(m[1])
	}
	return ""
}

func episodeKey(title string) string { return parsetv.CleanTitle(parsetv.NormalizeEpisodeTitle(title)) }
