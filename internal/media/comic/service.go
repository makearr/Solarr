package comic

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/parallel"
)

// Service looks comic series up at the providers of a library's order, stores them and keeps them current.
type Service struct {
	Sources
	// KindOf answers a library's kind; ProvidersOf the enabled providers of its order, best first.
	KindOf      func(categoryID int64) string
	ProvidersOf func(categoryID int64) []string
	// OptionOf answers one of the library's own settings (module options), or the fallback while it has none.
	OptionOf   func(categoryID int64, key, fallback string) string
	Series     library.Series
	Exclusions library.Exclusions
	Reader     library.SeriesReader
	Desired    library.Desired
	Clock      clock.Clock
	// ProfileFor is the quality profile a library's new wanted items take; nil leaves a series without items until one exists.
	ProfileFor func(categoryID int64) int64
}

func (s Service) kind(categoryID int64) string {
	if s.KindOf == nil {
		return KindComics
	}
	return s.KindOf(categoryID)
}

func (s Service) option(categoryID int64, key, fallback string) string {
	if s.OptionOf == nil {
		return fallback
	}
	return s.OptionOf(categoryID, key, fallback)
}

func (s Service) coverDates(categoryID int64) bool {
	return s.option(categoryID, string(media.FileDateType), DateTypeStore) == DateTypeCover
}

func (s Service) order(categoryID int64) []string {
	if s.ProvidersOf != nil {
		return s.ProvidersOf(categoryID)
	}
	return ProviderKeys(s.kind(categoryID))
}

// Fetch reads a series from the library's providers.
func (s Service) Fetch(ctx context.Context, categoryID int64, ids map[string]string, hint Hint) (Series, error) {
	return s.fetch(ctx, categoryID, s.kind(categoryID), media.FastAddOrder(ctx, s.order(categoryID)), ids, hint)
}

// Candidate is one series a lookup found, with the ids every provider that named it gave.
type Candidate struct {
	// Provider and ID are what an add names it by: the first provider of the order that knows it.
	Provider, ID, Title, Publisher, Overview, Cover string
	// Language is the edition's language (ISO 639-1, lower case), empty when the provider does not say.
	Language string
	// Stated is the language a source itself states, never the one Solarr assumes for a source.
	Stated string
	// Shape is shapeIssues or shapeCollected where the source's format or binding says which.
	Shape       string
	Year, Count int
	// End is the last year the series came out, 0 while it runs or unsaid; Entries counts what a source lists of it, variants included.
	End, Entries int
	Adult        bool
	IDs          map[string]string
	// house is what Publisher is also known as, looked up before a pick.
	house house
	// Known are the names of the files that a list says this series goes by.
	Known []string
}

// Search looks a title up at every provider of the library's order, one candidate per series: a provider that names
// another's id (Metron's ComicVine id, MangaDex's AniList id) joins that candidate. An adult result is left out of a
// kind that is not adult.
func (s Service) Search(ctx context.Context, categoryID int64, query string, limit int) ([]Candidate, error) {
	kind := s.kind(categoryID)
	var found []Candidate
	var failure error
	asks, widened := append([]string{query}, spellings(query)...), false
	for i := 0; i < len(asks); i++ {
		asked := asks[i]
		for key, answer := range s.askSources(ctx, s.order(categoryID), kind, asked, limit > firstLook) {
			if answer.err != nil {
				s.warn(s.order(categoryID)[key], asked, answer.err)
				failure = answer.err
			}
			for _, candidate := range answer.found {
				found = joinCandidate(found, candidate)
			}
		}
		// Another spelling is asked only when every source answered and none knows this one.
		if len(found) > 0 || failure != nil {
			break
		}
		if i == len(asks)-1 && !widened {
			widened = true
			asks = append(asks, s.knownSpellings(ctx, query)...)
		}
	}
	if len(found) == 0 && failure != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoSource, failure)
	}
	var out []Candidate
	for _, candidate := range found {
		if candidate.Adult && !isAdultKind(kind) {
			continue
		}
		candidate.Provider, candidate.ID = firstID(candidate.IDs, s.order(categoryID))
		if candidate.ID == "" {
			continue
		}
		out = append(out, candidate)
	}
	if len(found) == 0 && !s.anyUsable(categoryID) {
		return nil, ErrNoSource
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// firstLook is what a search page first asks for; its More asks for a longer answer and waits for every page.
const firstLook = 20

// sourceAnswer is one source's hits for one query.
type sourceAnswer struct {
	found []Candidate
	err   error
}

// askSources asks every source at once, each having its own pace, and answers them in the order given, which is the
// order they are joined in.
func (s Service) askSources(ctx context.Context, keys []string, kind, query string, all bool) []sourceAnswer {
	answers := make([]sourceAnswer, len(keys))
	panics := parallel.Do(ctx, len(keys), 0, func(ctx context.Context, i int) error {
		answers[i].found, answers[i].err = s.searchOne(ctx, keys[i], kind, query, all)
		return nil
	})
	for i, err := range panics {
		answers[i].err = cmp.Or(answers[i].err, err)
	}
	return answers
}

// knownSpellings is how Wikidata writes a single word no source knows ("xmen"), which no rule can split.
func (s Service) knownSpellings(ctx context.Context, query string) []string {
	if s.Wikidata == nil || len([]rune(query)) < 4 || strings.ContainsAny(query, " -") {
		return nil
	}
	names, err := s.Wikidata.NamesSpelt(ctx, query)
	if err != nil {
		s.warn(settings.SourceWikidata, query, err)
		return nil
	}
	names = slices.DeleteFunc(names, func(name string) bool { return strings.EqualFold(name, query) })
	return names[:min(len(names), 1)]
}

// compoundName ends a name such as "Spiderman" or "Spider Man", which the sources list hyphenated.
var compoundName = regexp.MustCompile(`(?i)\b([a-z]{3,}?)( ?)(woman|man|men|girl|boy)\b`)

var (
	hyphenWord = regexp.MustCompile(`(\p{L}{2,})-(\p{L}{2,})`)
	camelWord  = regexp.MustCompile(`(\p{Ll}{2,})(\p{Lu}\p{Ll}{2,})`)
)

// maxSpellings bounds the extra searches a name nothing was found for costs.
const maxSpellings = 3

// spellings are the query with a word split, joined or hyphenated the other way, the likeliest first.
func spellings(query string) []string {
	var out []string
	add := func(at []int, separators ...string) {
		for _, separator := range separators {
			// at holds the ends of the first word and the start of the second.
			spelled := query[:at[0]] + separator + query[at[1]:]
			if spelled != query && len(out) < maxSpellings && !slices.Contains(out, spelled) {
				out = append(out, spelled)
			}
		}
	}
	if at := compoundName.FindStringSubmatchIndex(query); at != nil {
		other := " "
		if at[5] > at[4] {
			other = ""
		}
		add([]int{at[3], at[6]}, "-", other)
	}
	if at := hyphenWord.FindStringSubmatchIndex(query); at != nil {
		add([]int{at[3], at[4]}, "", " ")
	}
	if at := camelWord.FindStringSubmatchIndex(query); at != nil {
		add([]int{at[3], at[4]}, " ", "-")
	}
	words := strings.Split(query, " ")
	for i := len(words) - 2; i >= 0; i-- {
		if joinable(words[i]) && joinable(words[i+1]) {
			end := len(strings.Join(words[:i+1], " "))
			add([]int{end, end + 1}, "", "-")
		}
	}
	return out
}

// joinable says a word can be half of a compound: letters only, and not one of the small words a title is strung with.
func joinable(word string) bool {
	switch strings.ToLower(word) {
	case "the", "and", "for", "from", "with":
		return false
	}
	return len([]rune(word)) >= 3 && strings.IndexFunc(word, func(r rune) bool { return !unicode.IsLetter(r) }) < 0
}

// joinCandidate adds a provider's candidate to those found: to each it shares an id with, which are then one, else as another.
func joinCandidate(found []Candidate, candidate Candidate) []Candidate {
	into := -1
	for i := 0; i < len(found); i++ {
		switch {
		case into < 0 && joins(found[i].IDs, candidate.IDs):
			found[i].fillFrom(candidate)
			into = i
		case into >= 0 && joins(found[into].IDs, found[i].IDs):
			found[into].fillFrom(found[i])
			found = slices.Delete(found, i, i+1)
			i--
		}
	}
	if into < 0 {
		found = append(found, candidate)
	}
	return found
}

// fillFrom takes what the candidate lacks from another provider's answer for the same series.
func (c *Candidate) fillFrom(other Candidate) {
	for provider, id := range other.IDs {
		if c.IDs[provider] == "" {
			c.IDs[provider] = id
		}
	}
	c.Overview, c.Cover = firstNonEmpty(c.Overview, other.Overview), firstNonEmpty(c.Cover, other.Cover)
	c.Publisher, c.Language = firstNonEmpty(c.Publisher, other.Publisher), firstNonEmpty(c.Language, other.Language)
	c.Stated, c.Shape = firstNonEmpty(c.Stated, other.Stated), firstNonEmpty(c.Shape, other.Shape)
	c.Year, c.Count = firstInt(c.Year, other.Year), firstInt(c.Count, other.Count)
	c.End, c.Entries = firstInt(c.End, other.End), firstInt(c.Entries, other.Entries)
	c.Adult = c.Adult || other.Adult
}

// anyUsable says a provider of the order is switched on and wired, so an empty search is "nothing found", not "no source".
func (s Service) anyUsable(categoryID int64) bool {
	for _, key := range s.order(categoryID) {
		switch {
		case key == settings.ComicSourceComicVine && s.ComicVine != nil && s.ComicVine.Configured(),
			key == settings.ComicSourceMetron && s.Metron != nil && s.Metron.Configured(),
			key == settings.ComicSourceGCD && s.GCD != nil,
			key == settings.TVSourceAniList && s.AniList != nil,
			key == settings.ComicSourceMangaUpdates && s.MangaUpdates != nil,
			key == settings.ComicSourceMangaDex && s.MangaDex != nil,
			s.recordProvider(key) != nil:
			return true
		}
	}
	return false
}

func joins(held, other map[string]string) bool {
	for provider, id := range other {
		if id != "" && held[provider] == id {
			return true
		}
	}
	return false
}

func firstID(ids map[string]string, order []string) (provider, id string) {
	for _, key := range order {
		if name := idKey(key); ids[name] != "" {
			return name, ids[name]
		}
	}
	return "", ""
}

// idKey is the key a source's ids are stored under.
func idKey(source string) string {
	if key, compiled := idKeyOfSource[source]; compiled {
		return key
	}
	return source
}

// namesSeries says ids of the provider name a series: one Solarr has a client for, or a definition in use.
func (s Service) namesSeries(provider string) bool {
	return slices.Contains(seriesProviders, provider) || s.recordProvider(provider) != nil
}

// definitionsOf are the definitions in use among the ids, in the order of their keys.
func (s Service) definitionsOf(ids map[string]string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(ids)), func(key string) bool {
		return slices.Contains(seriesProviders, key) || s.recordProvider(key) == nil
	})
}

func (s Service) searchOne(ctx context.Context, key, kind, query string, all bool) ([]Candidate, error) {
	var out []Candidate
	var failure error
	switch key {
	case settings.ComicSourceComicVine:
		if s.ComicVine == nil || !s.ComicVine.Configured() || isMangaKind(kind) {
			return nil, nil
		}
		found, err := s.ComicVine.SearchSeries(ctx, query, 0)
		failure = err
		for _, one := range found {
			out = append(out, Candidate{Title: one.Name, Publisher: one.Publisher, Overview: stripMarkup(one.Description), Cover: one.CoverURL, Year: one.StartYear, Count: one.IssueCount,
				IDs: map[string]string{ProviderComicVine: strconv.Itoa(one.ID)}})
		}
	case settings.ComicSourceMetron:
		if s.Metron == nil || !s.Metron.Configured() || isMangaKind(kind) {
			return nil, nil
		}
		found, err := s.Metron.SearchSeries(ctx, query, 0)
		failure = err
		for _, one := range found {
			ids := map[string]string{ProviderMetron: strconv.Itoa(one.ID)}
			if one.ComicVineID > 0 {
				ids[ProviderComicVine] = strconv.Itoa(one.ComicVineID)
			}
			if one.GCDID > 0 {
				ids[ProviderGCD] = strconv.Itoa(one.GCDID)
			}
			out = append(out, Candidate{Title: one.Name, Publisher: one.Publisher, Overview: one.Summary, Year: one.YearBegan, Count: one.IssueCount, Language: "en", Shape: shapeOf(one.Type, ""), IDs: ids})
		}
	case settings.ComicSourceGCD:
		if s.GCD == nil || isMangaKind(kind) {
			return nil, nil
		}
		stop := func() func(gcd.Series) bool {
			if all {
				return nil
			}
			return pastTheTitle(query)
		}
		found, err := s.searchGCD(ctx, query, stop, func(one gcd.Series) bool { return sameSeriesTitle(one.Name, query) })
		failure = err
		for _, one := range found {
			stated := strings.ToLower(strings.TrimSpace(one.Language))
			out = append(out, Candidate{Title: one.Name, Publisher: one.Publisher, Year: one.YearBegan, End: one.YearEnded, Entries: one.IssueCount, Language: stated, Stated: stated, Shape: shapeOf(one.Format, one.Binding), IDs: map[string]string{ProviderGCD: strconv.Itoa(one.ID)}})
		}
	case settings.TVSourceAniList:
		if s.AniList == nil || !isMangaKind(kind) {
			return nil, nil
		}
		found, _, err := s.AniList.SearchManga(ctx, query, 1)
		failure = err
		for _, one := range found {
			ids := map[string]string{ProviderAniListManga: strconv.FormatInt(one.ID, 10)}
			if one.IDMal > 0 {
				ids[ProviderMAL] = strconv.FormatInt(one.IDMal, 10)
			}
			out = append(out, Candidate{Title: firstNonEmpty(one.Title.English, one.Title.Romaji, one.Title.Native), Overview: stripMarkup(one.Description),
				Cover: one.CoverImage.ExtraLarge, Year: one.StartDate.Year, Count: one.Volumes, Adult: one.IsAdult, IDs: ids})
		}
	case settings.ComicSourceMangaUpdates:
		if s.MangaUpdates == nil || !isMangaKind(kind) {
			return nil, nil
		}
		found, _, err := s.MangaUpdates.SearchSeries(ctx, query, 1)
		failure = err
		for _, one := range found {
			out = append(out, Candidate{Title: one.Title, Overview: stripMarkup(one.Description), Cover: one.CoverURL, Year: one.Year, Count: one.Volumes,
				IDs: map[string]string{ProviderMangaUpdates: strconv.FormatInt(one.ID, 10)}})
		}
	case settings.ComicSourceMangaDex:
		if s.MangaDex == nil || !isMangaKind(kind) {
			return nil, nil
		}
		ratings := mangaDexRatings.safe
		if isAdultKind(kind) {
			ratings = mangaDexRatings.adult
		}
		found, _, err := s.MangaDex.SearchManga(ctx, query, 1, ratings)
		failure = err
		for _, one := range found {
			ids := idsOfMangaDex(one)
			out = append(out, Candidate{Title: one.Title, Overview: stripMarkup(one.Description), Year: one.Year, Count: one.LastVolume,
				Adult: one.ContentRating == "pornographic", IDs: ids})
		}
	default:
		return s.searchRecords(ctx, key, query)
	}
	return out, failure
}

// AddRequest is one add.
type AddRequest struct {
	IDs        map[string]string
	Hint       Hint
	CategoryID int64
	ProfileID  int64
	Monitor    MonitorOption
	AddedBy    *int64
	// Fallback is stored when no provider knows the series; nil refuses the add then.
	Fallback *Series
}

// AddResult is what an add stored.
type AddResult struct {
	WorkID  int64
	Created bool
	Series  Series
}

// Add stores a series, its parts and its one wanted item. Adding what the library already holds is not an error: the
// series is read again and its item left as it is (Invariant 71).
func (s Service) Add(ctx context.Context, request AddRequest) (AddResult, error) {
	monitor := request.Monitor
	if monitor == "" {
		monitor = MonitorAll
	}
	if !monitor.Valid() {
		return AddResult{}, fmt.Errorf("comic: unknown monitor option %q", monitor)
	}
	listening, silences := httpx.Listen(ctx)
	series, err := s.Fetch(listening, request.CategoryID, request.IDs, request.Hint)
	silence, silent := silences.Longest()
	if silent {
		httpx.Tell(ctx, silence)
		// Nobody waits at a screen for a scan, so it keeps no half a series: its files wait and are asked about again.
		if err == nil && series.Partial && httpx.PriorityFrom(ctx) > httpx.PriorityUser {
			return AddResult{}, fmt.Errorf("comic: %w: %s did not list every issue of %q", media.ErrSourceUnavailable, silence.Source, series.Title)
		}
	}
	if errors.Is(err, ErrNoSource) && request.Fallback != nil {
		series, err = *request.Fallback, nil
	}
	if err != nil {
		return AddResult{}, err
	}
	if series.Adult && !isAdultKind(s.kind(request.CategoryID)) {
		return AddResult{}, fmt.Errorf("%w: %q is adult content, which only an adult kind of library takes", media.ErrInvalidAdd, series.Title)
	}
	now := s.Clock.Now()
	stored, err := s.Series.Upsert(ctx, now, ToWrite(series, WriteOptions{Monitor: monitor, Now: now, CoverDate: s.coverDates(request.CategoryID)}))
	if err != nil {
		return AddResult{}, err
	}
	if err := s.ensureItems(ctx, stored.WorkID, request.CategoryID, request.ProfileID, request.AddedBy, series.primaryKind(), series.Parts, Monitored(series.Parts, monitor, now), monitor != MonitorNone); err != nil {
		return AddResult{}, err
	}
	if monitor == MonitorFuture {
		if err := s.awaitNewParts(ctx, stored.WorkID); err != nil {
			return AddResult{}, err
		}
	}
	// A series a person added with half its issues is read again with the next sweeps, not in a month.
	if series.Partial {
		if err := s.Series.MarkRefreshAttempt(ctx, now.Add(RetryPartialAfter-settledRefresh), stored.WorkID); err != nil {
			return AddResult{}, err
		}
	}
	return AddResult{WorkID: stored.WorkID, Created: stored.Created, Series: series}, nil
}

// ensureItems gives the series one wanted item for each kind of part it holds (issues, annuals, volumes, loose chapters),
// as a TV series has one per season: a file covers parts of the item its kind names. An item that exists keeps its
// own monitoring (Invariant 71).
func (s Service) ensureItems(ctx context.Context, workID, categoryID, profileID int64, addedBy *int64, primary string, parts []Part, wanted map[string]bool, unlistedMonitored bool) error {
	// The series' main kind of part always has an item, so a series whose parts no provider lists yet is still in its library.
	monitored := map[string]bool{}
	if primary != "" {
		// A series no provider lists parts of has nothing to monitor but its main item, which follows the choice.
		monitored[primary] = unlistedMonitored && len(parts) == 0
	}
	for _, part := range parts {
		monitored[part.Kind] = monitored[part.Kind] || wanted[part.Ref()]
	}
	if profileID == 0 && len(monitored) > 0 {
		return nil
	}
	for kind, any := range monitored {
		if _, err := s.Desired.EnsureSeasonItem(ctx, library.SeasonRequest{
			WorkID: workID, MediaRef: kind, SortKey: SortKey(kind, "0"), CategoryID: categoryID, ProfileID: profileID, Monitored: any, AddedBy: addedBy,
		}); err != nil {
			return fmt.Errorf("comic: wanted item: %w", err)
		}
	}
	return nil
}

// profileOf is the profile the series' items already follow, else the library's.
func (s Service) profileOf(ctx context.Context, workID, categoryID int64) int64 {
	if items, err := s.Desired.AlbumItemsForWork(ctx, workID); err == nil && len(items) > 0 {
		return items[0].ProfileID
	}
	if s.ProfileFor != nil {
		return s.ProfileFor(categoryID)
	}
	return 0
}

// Refresh reads a held series again. A part it creates is monitored when the series is; monitoring of the parts it
// already holds and the person's own fields are untouched.
func (s Service) Refresh(ctx context.Context, categoryID, workID int64) (Series, error) {
	provider, err := s.Reader.ProviderIDs(ctx, workID)
	if err != nil {
		return Series{}, err
	}
	basics, err := s.Reader.Basics(ctx, workID)
	if err != nil {
		return Series{}, err
	}
	parts, err := s.Desired.AllParts(ctx, workID)
	if err != nil {
		return Series{}, err
	}
	held := make(map[string]bool, len(parts))
	for _, part := range parts {
		held[part.MediaRef] = true
	}
	series, err := s.Fetch(ctx, categoryID, provider, Hint{Title: basics.Title, Year: int(basics.Year), Held: held})
	if err != nil {
		return Series{}, err
	}
	for _, failed := range series.Failed {
		if holdsID(provider, failed) {
			return Series{}, fmt.Errorf("comic %d: refresh skipped, %s did not answer: %w", workID, failed, media.ErrSourceUnavailable)
		}
	}
	if series.Partial {
		return Series{}, fmt.Errorf("comic %d: refresh skipped, not every issue could be read: %w", workID, media.ErrSourceUnavailable)
	}
	monitored, err := s.monitoredNow(ctx, workID)
	if err != nil {
		return Series{}, err
	}
	now := s.Clock.Now()
	write := ToWrite(series, WriteOptions{Now: now, CoverDate: s.coverDates(categoryID), NewPart: func(part Part) bool { return monitored && part.Kind != PartChapter }})
	write.RefreshOf = workID
	if _, err := s.Series.Upsert(ctx, now, write); errors.Is(err, library.ErrWorkGone) {
		return Series{}, nil
	} else if err != nil {
		return Series{}, err
	}
	// A kind of part the series gains (its first annual) gets an item beside the others, under the same profile.
	kept := map[string]bool{}
	for _, part := range series.Parts {
		kept[part.Ref()] = monitored && part.Kind != PartChapter
	}
	if err := s.ensureItems(ctx, workID, categoryID, s.profileOf(ctx, workID, categoryID), nil, series.primaryKind(), series.Parts, kept, false); err != nil {
		return Series{}, err
	}
	return series, nil
}

func holdsID(ids map[string]string, source string) bool { return ids[idKey(source)] != "" }

// awaitNewParts keeps the series' main item monitored while none of its parts is: Future on a series whose listed issues
// are all out still wants the next one.
func (s Service) awaitNewParts(ctx context.Context, workID int64) error {
	items, err := s.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.MediaRef == PartIssue || item.MediaRef == PartVolume {
			return s.Desired.SetItemMonitored(ctx, item.ID, true)
		}
	}
	return nil
}

// monitoredNow says something of the series is monitored: an item, or a part of one.
func (s Service) monitoredNow(ctx context.Context, workID int64) (bool, error) {
	items, err := s.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(items, func(item librarydb.DesiredItem) bool { return item.Monitored != 0 }) {
		return true, nil
	}
	parts, err := s.Desired.AllParts(ctx, workID)
	if err != nil {
		return false, err
	}
	for _, part := range parts {
		if part.Monitored != 0 {
			return true, nil
		}
	}
	return false, nil
}

// ApplyMonitor re-applies a monitor option to a series the library holds.
func (s Service) ApplyMonitor(ctx context.Context, workID int64, option MonitorOption) error {
	if !option.Valid() {
		return fmt.Errorf("comic: unknown monitor option %q", option)
	}
	parts, err := s.Desired.AllParts(ctx, workID)
	if err != nil {
		return err
	}
	held := make([]Part, len(parts))
	for i, part := range parts {
		kind, number, _ := strings.Cut(part.MediaRef, ":")
		held[i] = Part{Kind: kind, Number: number}
		if part.Date.Valid {
			held[i].Store = part.Date.String
		}
	}
	wants := Monitored(held, option, s.Clock.Now())
	byPart := make(map[int64]bool, len(parts))
	for i, part := range parts {
		byPart[part.ID] = wants[held[i].Ref()]
	}
	if err := s.Desired.ApplyPartMonitoring(ctx, workID, byPart); err != nil || option != MonitorFuture {
		return err
	}
	return s.awaitNewParts(ctx, workID)
}

// WorkByIDs finds the held series any of the provider ids names.
func (s Service) WorkByIDs(ctx context.Context, ids map[string]string) (int64, bool) {
	id, held, _ := s.HeldByIDs(ctx, ids)
	return id, held
}

// HeldByIDs is WorkByIDs that says a failed read instead of answering "not held".
func (s Service) HeldByIDs(ctx context.Context, ids map[string]string) (int64, bool, error) {
	for _, provider := range append(slices.Clone(seriesProviders), s.definitionsOf(ids)...) {
		if ids[provider] == "" {
			continue
		}
		id, found, err := s.Series.WorkByProviderID(ctx, MediaType, provider, ids[provider])
		if err != nil {
			return 0, false, err
		}
		if found {
			return id, true, nil
		}
	}
	return 0, false, nil
}

// IsExcluded says a person removed a series by one of these ids and asked not to see it again.
func (s Service) IsExcluded(ctx context.Context, ids map[string]string) bool {
	writes := idWrites(ids)
	for _, key := range s.definitionsOf(ids) {
		writes = append(writes, library.ExternalIDWrite{Provider: key, ExternalID: ids[key]})
	}
	excluded, err := s.Exclusions.Excluded(ctx, writes)
	if err != nil {
		s.warn("exclusions", "", err)
		return false
	}
	return excluded
}

// onlyPart is the one issue or volume of a series that has no other, which a file without a number is: a graphic novel's
// or a one-shot's name states none. Nil for a series of several, or none.
func (s Service) onlyPart(ctx context.Context, workID int64) []library.PartKey {
	parts, err := s.Desired.AllParts(ctx, workID)
	if err != nil {
		s.warn("parts", strconv.FormatInt(workID, 10), err)
		return nil
	}
	var only []library.PartKey
	for _, part := range parts {
		if kind, _, _ := strings.Cut(part.MediaRef, ":"); kind != PartChapter {
			only = append(only, library.PartKey{MediaRef: part.MediaRef})
		}
	}
	if len(only) != 1 {
		return nil
	}
	return only
}

// EnsureParts makes the parts a file names that no provider listed: a volume of a series whose count is unknown, a
// chapter no volume holds, an issue of a series no provider listed issues of. Parts appear as files or providers reveal them.
func (s Service) EnsureParts(ctx context.Context, categoryID, workID int64, keys []library.PartKey) {
	var missing []Part
	for _, key := range keys {
		kind, number, _ := strings.Cut(key.MediaRef, ":")
		// An issue past a provider's list is made from the file's own claim, marked local; a refresh that lists it adopts it.
		if kind != PartChapter && kind != PartVolume && kind != PartIssue {
			continue
		}
		if _, absent, _ := s.Series.ResolveParts(ctx, workID, []library.PartKey{key}); absent > 0 {
			missing = append(missing, Part{Kind: kind, Number: number})
		}
	}
	if len(missing) == 0 {
		return
	}
	basics, err := s.Reader.Basics(ctx, workID)
	if err != nil {
		return
	}
	ids, err := s.Reader.ProviderIDs(ctx, workID)
	if err != nil {
		return
	}
	write := library.SeriesWrite{Work: library.WorkIdentity{MediaType: MediaType, CanonicalTitle: basics.Title, SortTitle: library.SortTitle(basics.Title)}, RefreshOf: workID, IDs: idWrites(ids), CertificationAge: -1}
	for _, part := range missing {
		made := partWrite(part, false, s.coverDates(categoryID))
		made.Local = true
		write.Parts = append(write.Parts, made)
	}
	if _, err := s.Series.Upsert(ctx, s.Clock.Now(), write); err != nil {
		s.warn("parts", strconv.FormatInt(workID, 10), err)
		return
	}
	profile := s.profileOf(ctx, workID, categoryID)
	if err := s.ensureItems(ctx, workID, categoryID, profile, nil, "", missing, map[string]bool{}, false); err != nil {
		s.warn("part items", strconv.FormatInt(workID, 10), err)
	}
}
