package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/metadata/metaresolve"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ErrSeriesNotFound reports a series id that is not a TV series visible in the category asked about.
var ErrSeriesNotFound = errors.New("library: series not found")

// EditionRef names a work that holds a part on behalf of others.
type EditionRef struct {
	WorkID int64
	Title  string
}

// SeriesCounts are the episode counts of a series or a season. Present counts monitored episodes with a file.
type SeriesCounts struct {
	Total, Monitored, Present, AiredMissing int64
}

// SeasonSummary is one season item of a series.
type SeasonSummary struct {
	Number        int
	DesiredItemID int64
	ProfileID     int64
	Monitored     bool
	Counts        SeriesCounts
}

// SeriesSummary is a series as a list row shows it.
type SeriesSummary struct {
	WorkID      int64
	Title       string
	SortTitle   string
	Year        int64
	Description string
	AddedAt     int64
	// Fields are the merged provider fields (status, network, air_time, ...): a person's own value, else the first provider's.
	Fields map[string]string
	Genres []string
	// Seasons lists regular seasons then specials; Counts leave specials out.
	Seasons       []SeasonSummary
	Counts        SeriesCounts
	NextAvailable int64
	ProfileID     int64
	Monitored     bool
}

// SeriesEpisode is one part of a series with its coverage.
type SeriesEpisode struct {
	// File is the first file that covers the episode, with what the probe measured; nil without one.
	File   *EpisodeFile
	PartID int64
	// MediaRef is the part's own reference ("s2:e5", "issue:5"); Season and Number are what a TV ref says.
	MediaRef       string
	Season, Number int
	Title          string
	Date           string
	RuntimeMs      int64
	Monitored      bool
	Present        bool
	// InEdition is the held collected edition that stands for this part, when one does.
	InEdition           *EditionRef
	AvailableAt         int64
	AvailableConfidence string
	// AvailableGrace is how long after its time or date it is waited for.
	AvailableGrace time.Duration
	Absolute       string
	// Scene is the media ref scene releases number the episode by and SceneAbsolute their absolute; empty unless TheXEM maps it.
	Scene, SceneAbsolute string
	// AltTitles are the episode's titles in other languages.
	AltTitles []string
	// Orders is the episode's place in each other ordering where it differs from MediaRef, by ordering key.
	Orders map[string]string
}

// SeriesCreditRow is one person's credit on a series; PartID is the episode of an episode-scoped credit, 0 for the series.
type SeriesCreditRow struct {
	PersonID  int64
	Name      string
	ImageURL  string
	Role      string
	Character string
	Order     int64
	PartID    int64
}

// SeriesDetailRow is a series with every episode, alias and external id.
type SeriesDetailRow struct {
	Summary   SeriesSummary
	Aliases   []string
	Episodes  []SeriesEpisode
	IDs       map[string]string
	Language  string
	RuntimeMs int64
	Credits   []SeriesCreditRow
}

// SeriesReader answers the TV screens' questions.
type SeriesReader struct {
	store  *store.Store
	titles *TitleIndex
}

// NewSeriesReader builds it over an open library store.
func NewSeriesReader(opened *store.Store) SeriesReader {
	reader := SeriesReader{store: opened}
	reader.titles = &TitleIndex{source: reader, clock: clock.NewSystem()}
	return reader
}

// Get returns one series of a category with every episode; ErrSeriesNotFound when it is not there.
func (r SeriesReader) Get(ctx context.Context, categoryID, workID int64, now time.Time) (SeriesDetailRow, error) {
	return r.GetOf(ctx, "tv", categoryID, workID, now)
}

// GetOf reads one work of the media type as Get reads a series; movies have no episodes, so only the work is read.
func (r SeriesReader) GetOf(ctx context.Context, mediaType string, categoryID, workID int64, now time.Time) (SeriesDetailRow, error) {
	queries := librarydb.New(r.store.Read())
	row, err := queries.GetSeriesInCategory(ctx, librarydb.GetSeriesInCategoryParams{ID: workID, CategoryID: categoryID, MediaType: mediaType})
	if errors.Is(err, sql.ErrNoRows) {
		return SeriesDetailRow{}, ErrSeriesNotFound
	}
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: get series: %w", err)
	}
	summaries := []SeriesSummary{{
		WorkID: row.ID, Title: row.CanonicalTitle, SortTitle: row.SortTitle, Year: row.Year.Int64,
		Description: row.Description.String, AddedAt: row.AddedAt,
	}}
	if err := r.fill(ctx, queries, summaries, []int64{workID}, now); err != nil {
		return SeriesDetailRow{}, err
	}
	detail := SeriesDetailRow{Summary: summaries[0], Language: row.OriginalLanguage.String, RuntimeMs: row.RuntimeMs.Int64, IDs: map[string]string{}}

	externals, err := queries.ListWorkExternalIDs(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: series ids: %w", err)
	}
	for _, external := range externals {
		if _, have := detail.IDs[external.Provider]; !have {
			detail.IDs[external.Provider] = external.ExternalID
		}
	}
	titles, err := queries.ListWorkTitles(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: series aliases: %w", err)
	}
	for _, title := range titles {
		detail.Aliases = append(detail.Aliases, title.Title)
	}

	if detail.Credits, err = r.credits(ctx, workID); err != nil {
		return SeriesDetailRow{}, err
	}
	parts, err := queries.ListWorkParts(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: series parts: %w", err)
	}
	covered, err := queries.CoveredPartRefs(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: covered parts: %w", err)
	}
	hasFile := make(map[string]bool, len(covered))
	for _, ref := range covered {
		hasFile[ref] = true
	}
	editions, err := queries.ListHeldCoverageOfWork(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: coverage: %w", err)
	}
	editionOf := make(map[string]*EditionRef, len(editions))
	for _, edition := range editions {
		if _, taken := editionOf[edition.CoveredRef]; !taken {
			editionOf[edition.CoveredRef] = &EditionRef{WorkID: edition.EditionWorkID, Title: edition.EditionTitle}
		}
	}
	numbersOf := map[string]map[int64]string{}
	for _, scheme := range []string{"absolute", AltSchemeScene, AltSchemeSceneAbsolute} {
		numbers, err := queries.ListAltNumbersForWork(ctx, librarydb.ListAltNumbersForWorkParams{WorkID: workID, Scheme: scheme})
		if err != nil {
			return SeriesDetailRow{}, fmt.Errorf("library: %s numbers: %w", scheme, err)
		}
		numbersOf[scheme] = make(map[int64]string, len(numbers))
		for _, alt := range numbers {
			numbersOf[scheme][alt.PartID] = alt.AltRef
		}
	}
	orderRows, err := queries.ListOrderNumbersForWork(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: other orderings: %w", err)
	}
	ordersOf := map[int64]map[string]string{}
	for _, row := range orderRows {
		if ordersOf[row.PartID] == nil {
			ordersOf[row.PartID] = map[string]string{}
		}
		ordersOf[row.PartID][strings.TrimPrefix(row.Scheme, AltSchemeOrderPrefix)] = row.AltRef
	}
	altTitles, err := queries.ListWorkPartTitlesForWork(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, fmt.Errorf("library: alt titles: %w", err)
	}
	altOf := make(map[int64][]string, len(altTitles))
	for _, alt := range altTitles {
		altOf[alt.PartID] = append(altOf[alt.PartID], alt.Title)
	}
	files, err := r.episodeFiles(ctx, workID)
	if err != nil {
		return SeriesDetailRow{}, err
	}
	for _, part := range parts {
		season, number := parseSeriesRef(part.MediaRef)
		file := files[part.MediaRef]
		detail.Episodes = append(detail.Episodes, SeriesEpisode{File: file,
			PartID: part.ID, MediaRef: part.MediaRef, Season: season, Number: number, Absolute: numbersOf["absolute"][part.ID],
			Scene: numbersOf[AltSchemeScene][part.ID], SceneAbsolute: numbersOf[AltSchemeSceneAbsolute][part.ID], Orders: ordersOf[part.ID], Title: part.Title.String, Date: part.Date.String,
			RuntimeMs: part.RuntimeMs.Int64, Monitored: part.Monitored == 1, Present: hasFile[part.MediaRef], InEdition: editionOf[part.MediaRef],
			AvailableAt: part.AvailableAt.Int64, AvailableConfidence: part.AvailableConfidence,
			AvailableGrace: PartGrace(part.AvailableGrace, part.AvailableConfidence), AltTitles: altOf[part.ID],
		})
	}
	return detail, nil
}

func (r SeriesReader) credits(ctx context.Context, workID int64) ([]SeriesCreditRow, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT c.person_id, p.name, COALESCE(json_extract(p.fields_json, '$.image_url'), ''), c.role, c.character, COALESCE(c.ord, 0), c.part_id
FROM credit c JOIN person p ON p.id = c.person_id
WHERE c.work_id = ? ORDER BY c.part_id != 0, c.ord, p.name COLLATE NOCASE, p.id`, workID)
	if err != nil {
		return nil, fmt.Errorf("library: series credits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var credits []SeriesCreditRow
	for rows.Next() {
		var credit SeriesCreditRow
		if err := rows.Scan(&credit.PersonID, &credit.Name, &credit.ImageURL, &credit.Role, &credit.Character, &credit.Order, &credit.PartID); err != nil {
			return nil, fmt.Errorf("library: scan series credit: %w", err)
		}
		credits = append(credits, credit)
	}
	return credits, rows.Err()
}

func (r SeriesReader) fill(ctx context.Context, queries *librarydb.Queries, summaries []SeriesSummary, ids []int64, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	counts, err := queries.SeriesPartCounts(ctx, librarydb.SeriesPartCountsParams{
		Today: sql.NullString{String: now.UTC().Format("2006-01-02"), Valid: true}, Now: sql.NullInt64{Int64: now.Unix(), Valid: true}, WorkIds: ids,
	})
	if err != nil {
		return fmt.Errorf("library: series counts: %w", err)
	}
	countsByWork := make(map[int64]librarydb.SeriesPartCountsRow, len(counts))
	for _, row := range counts {
		countsByWork[row.WorkID] = row
	}
	items, err := queries.SeasonItemsForWorks(ctx, ids)
	if err != nil {
		return fmt.Errorf("library: season items: %w", err)
	}
	itemsByWork := map[int64][]librarydb.SeasonItemsForWorksRow{}
	for _, item := range items {
		itemsByWork[item.WorkID] = append(itemsByWork[item.WorkID], item)
	}

	for i := range summaries {
		summary := &summaries[i]
		row := countsByWork[summary.WorkID]
		summary.NextAvailable = row.NextAvailable
		summary.Counts.Total = row.Total
		var present int64
		for _, item := range itemsByWork[summary.WorkID] {
			number, _ := parseSeriesRef(item.MediaRef + ":")
			season := SeasonSummary{
				Number: number, DesiredItemID: item.ID, ProfileID: item.ProfileID, Monitored: item.Monitored == 1,
				Counts: SeriesCounts{Monitored: item.RequiredCount.Int64, Present: item.PresentCount},
			}
			summary.Seasons = append(summary.Seasons, season)
			if number == 0 {
				continue
			}
			present += item.PresentCount
			summary.Monitored = summary.Monitored || season.Monitored
			if summary.ProfileID == 0 {
				summary.ProfileID = item.ProfileID
			}
		}
		summary.Counts.Monitored = row.Monitored
		summary.Counts.Present = present
		summary.Counts.AiredMissing = max(0, row.MonitoredAired-present)

		fields, err := queries.ListWorkFields(ctx, summary.WorkID)
		if err != nil {
			return fmt.Errorf("library: series fields: %w", err)
		}
		summary.Fields = mergeFields(fields)
		genres, err := queries.ListGenreTagsOfWork(ctx, summary.WorkID)
		if err != nil {
			return fmt.Errorf("library: series genres: %w", err)
		}
		summary.Genres = genres
	}
	return nil
}

// mergeFields picks one value per field by metaresolve's rule.
func mergeFields(fields []librarydb.WorkField) map[string]string {
	values := make([]metaresolve.Value, 0, len(fields))
	for _, field := range fields {
		if field.Value.Valid {
			values = append(values, metaresolve.Value{Field: field.Field, Provider: field.Provider, Value: field.Value.String, FetchedAt: field.FetchedAt})
		}
	}
	merged := map[string]string{}
	for name, value := range metaresolve.Resolve(values) {
		merged[name] = value.Value
	}
	return merged
}

// parseSeriesRef reads "s03:e10" (or a season item's "s03:") into season and episode; zero when absent.
func parseSeriesRef(ref string) (season, episode int) {
	head, tail, _ := strings.Cut(ref, ":")
	season, _ = strconv.Atoi(strings.TrimPrefix(head, "s"))
	episode, _ = strconv.Atoi(strings.TrimPrefix(tail, "e"))
	return season, episode
}

// InCategory reports whether the series is a TV series held by the category.
func (r SeriesReader) InCategory(ctx context.Context, categoryID, workID int64) error {
	_, err := librarydb.New(r.store.Read()).GetSeriesInCategory(ctx, librarydb.GetSeriesInCategoryParams{ID: workID, CategoryID: categoryID, MediaType: "tv"})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSeriesNotFound
	}
	return err
}

// ProviderIDs answers a series' provider ids (tvdb, tvmaze, ...), for a refresh that must find it again.
func (r SeriesReader) ProviderIDs(ctx context.Context, workID int64) (map[string]string, error) {
	rows, err := librarydb.New(r.store.Read()).ListWorkExternalIDs(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: series ids: %w", err)
	}
	ids := make(map[string]string, len(rows))
	for _, row := range rows {
		if _, have := ids[row.Provider]; !have {
			ids[row.Provider] = row.ExternalID
		}
	}
	return ids, nil
}

// ProviderIDsOf is ProviderIDs for several works in one read, so a page over many credits asks the database once.
func (r SeriesReader) ProviderIDsOf(ctx context.Context, workIDs []int64) (map[int64]map[string]string, error) {
	out := make(map[int64]map[string]string, len(workIDs))
	if len(workIDs) == 0 {
		return out, nil
	}
	raw, err := json.Marshal(workIDs)
	if err != nil {
		return nil, fmt.Errorf("library: series ids of works: %w", err)
	}
	rows, err := librarydb.New(r.store.Read()).ListWorkExternalIDsOfWorks(ctx, string(raw))
	if err != nil {
		return nil, fmt.Errorf("library: series ids of works: %w", err)
	}
	for _, row := range rows {
		ids := out[row.WorkID]
		if ids == nil {
			ids = map[string]string{}
			out[row.WorkID] = ids
		}
		if _, have := ids[row.Provider]; !have {
			ids[row.Provider] = row.ExternalID
		}
	}
	return out, nil
}

// SeriesTitle is one name a series answers to.
type SeriesTitle struct {
	WorkID int64
	Title  string
	Year   int64
	// Canonical is the work's own title, not one of its aliases.
	Canonical bool
}

// Titles lists every canonical and alias title of a category's series.
func (r SeriesReader) Titles(ctx context.Context, categoryID int64) ([]SeriesTitle, error) {
	return r.TitlesOf(ctx, "tv", categoryID)
}

// TitlesOf is Titles for the works of one media type: a movie library's titles and aliases, for matching a folder.
func (r SeriesReader) TitlesOf(ctx context.Context, mediaType string, categoryID int64) ([]SeriesTitle, error) {
	rows, err := librarydb.New(r.store.Read()).ListSeriesTitles(ctx, librarydb.ListSeriesTitlesParams{MediaType: mediaType, CategoryID: categoryID})
	if err != nil {
		return nil, fmt.Errorf("library: series titles: %w", err)
	}
	titles := make([]SeriesTitle, len(rows))
	for i, row := range rows {
		titles[i] = SeriesTitle{WorkID: row.WorkID, Title: row.Title, Year: row.Year.Int64, Canonical: row.Canonical == 1}
	}
	return titles, nil
}

// CreditedNames are the people credited on the work itself in the role, in credit order.
func (r SeriesReader) CreditedNames(ctx context.Context, workID int64, role string) ([]string, error) {
	rows, err := librarydb.New(r.store.Read()).ListCreditsForWorkWithPerson(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: credits of work %d: %w", workID, err)
	}
	var names []string
	for _, row := range rows {
		if row.Role == role {
			names = append(names, row.PersonName)
		}
	}
	return names, nil
}

// TitlesMatching is TitlesOf for the few works whose normalised title (key, one normaliser per media type) is one of
// wanted, from titles read once per category: what matching a folder to the library asks for every file of a scan.
func (r SeriesReader) TitlesMatching(ctx context.Context, mediaType string, categoryID int64, key func(string) string, wanted []string) ([]SeriesTitle, error) {
	return r.titles.Lookup(ctx, mediaType, categoryID, key, wanted)
}

// TitlesHeld is TitlesOf from titles read at most once per few seconds, for callers that ask once per item of a feed.
func (r SeriesReader) TitlesHeld(ctx context.Context, mediaType string, categoryID int64) ([]SeriesTitle, error) {
	return r.titles.All(ctx, mediaType, categoryID)
}

// ForgetTitles drops the titles held for matching, after a work was added to the category.
func (r SeriesReader) ForgetTitles(mediaType string, categoryID int64) {
	r.titles.Invalidate(mediaType, categoryID)
}

// SeasonMonitoring answers each season item's monitored flag, by season number (specials are 0).
func (r SeriesReader) SeasonMonitoring(ctx context.Context, workID int64) (map[int]bool, error) {
	items, err := librarydb.New(r.store.Read()).ListDesiredItemsForWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: season items: %w", err)
	}
	monitored := make(map[int]bool, len(items))
	for _, item := range items {
		if item.SatisfactionKind == "SET" && item.MediaRef != "" {
			season, _ := parseSeriesRef(item.MediaRef + ":")
			monitored[season] = item.Monitored == 1
		}
	}
	return monitored, nil
}

// RefreshCandidate is a series whose providers have not been asked lately.
type RefreshCandidate struct {
	WorkID     int64
	CategoryID int64
	// Fresh says an item of the work is wanted and released within the fresh window, so its refresh is new content's.
	Fresh bool
}

// The fresh window (user, 2026-11-05): what came out in the last two days or comes out within the next week.
const (
	FreshAired = 48 * time.Hour
	FreshAhead = 7 * 24 * time.Hour
)

// DueForRefresh lists the series last written longer ago than their status asks: those not known to have ended after
// continuing, an ended one after endedAfter. The oldest come first.
func (r SeriesReader) DueForRefresh(ctx context.Context, now time.Time, continuing, ended time.Duration, limit int) ([]RefreshCandidate, error) {
	return r.DueForRefreshOf(ctx, "tv", "ended", now, continuing, ended, limit)
}

// DueForRefreshOf is DueForRefresh for the works of one media type: those whose status is the settled one (an ended
// series, a released movie) are read again as often as settled, the rest as often as active.
func (r SeriesReader) DueForRefreshOf(ctx context.Context, mediaType, settledStatus string, now time.Time, active, settled time.Duration, limit int) ([]RefreshCandidate, error) {
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT w.id, COALESCE((SELECT d.category_id FROM desired_item d WHERE d.work_id = w.id ORDER BY d.id LIMIT 1), 0),
  EXISTS (SELECT 1 FROM desired_item d JOIN hunt_queue h ON h.desired_item_id = d.id
          WHERE d.work_id = w.id AND h.release_date BETWEEN ? AND ?) AS fresh
FROM work w
WHERE w.media_type = ?
  AND w.updated_at < ? - CASE WHEN COALESCE((SELECT f.value FROM work_field f WHERE f.work_id = w.id AND f.field = 'status'
                                             ORDER BY f.provider = '__manual__' DESC LIMIT 1), '') = ? THEN ? ELSE ? END
ORDER BY fresh DESC, w.updated_at, w.id LIMIT ?`,
		now.Add(-FreshAired).Unix(), now.Add(FreshAhead).Unix(), mediaType, now.Unix(), settledStatus, int64(settled.Seconds()), int64(active.Seconds()), limit)
	if err != nil {
		return nil, fmt.Errorf("library: series due for refresh: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var due []RefreshCandidate
	for rows.Next() {
		var candidate RefreshCandidate
		if err := rows.Scan(&candidate.WorkID, &candidate.CategoryID, &candidate.Fresh); err != nil {
			return nil, fmt.Errorf("library: scan refresh candidate: %w", err)
		}
		due = append(due, candidate)
	}
	return due, rows.Err()
}

// WantedSeason is a monitored season that still wants something: an episode it lacks or one below the cutoff.
type WantedSeason struct {
	ID     int64
	WorkID int64
}

// WantedSeasonItems lists the wanted seasons of the given series, in the works' order and each work's season order.
func (r SeriesReader) WantedSeasonItems(ctx context.Context, workIDs []int64) ([]WantedSeason, error) {
	if len(workIDs) == 0 {
		return nil, nil
	}
	rows, err := librarydb.New(r.store.Read()).SeasonItemsForWorks(ctx, workIDs)
	if err != nil {
		return nil, fmt.Errorf("library: wanted seasons: %w", err)
	}
	byWork := map[int64][]WantedSeason{}
	for _, row := range rows {
		if row.Monitored != 1 || (row.State != "MISSING" && row.State != "PARTIAL" && row.State != "UPGRADABLE") {
			continue
		}
		byWork[row.WorkID] = append(byWork[row.WorkID], WantedSeason{ID: row.ID, WorkID: row.WorkID})
	}
	var wanted []WantedSeason
	for _, workID := range workIDs {
		wanted = append(wanted, byWork[workID]...)
	}
	return wanted, nil
}

// ManualFields answers the series' fields the user set themselves, by field.
func (r SeriesReader) ManualFields(ctx context.Context, workID int64) (map[string]string, error) {
	return Works{store: r.store}.ManualFields(ctx, workID)
}

// FieldSourcesOf is the provider names a work's refresh was built from, as the merge recorded them; empty before one did.
func (r SeriesReader) FieldSourcesOf(ctx context.Context, workID int64) ([]string, error) {
	fields, err := librarydb.New(r.store.Read()).ListWorkFields(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: fields of work %d: %w", workID, err)
	}
	for _, field := range fields {
		if field.Field == FieldSources && field.Provider == "merge" && field.Value.Valid && field.Value.String != "" {
			return strings.Split(field.Value.String, ","), nil
		}
	}
	return nil, nil
}

// FieldSources is the work field that holds the providers a record was built from.
const FieldSources = "sources"

// PartPath is one file of a part: where it lies, and the part's title, date, runtime and one provider's id.
type PartPath struct {
	MediaRef, Title, Date string
	RuntimeMs             int64
	RootFolderID          int64
	RelPath               string
	ExternalID            string
	MediaObjectID         int64
}

// PartPaths answers the files of a work's parts still on disk, with provider's id of each part.
func (r SeriesReader) PartPaths(ctx context.Context, workID int64, provider string) ([]PartPath, error) {
	rows, err := librarydb.New(r.store.Read()).ListPartPaths(ctx, librarydb.ListPartPathsParams{Provider: provider, WorkID: workID})
	if err != nil {
		return nil, fmt.Errorf("library: part paths of work %d: %w", workID, err)
	}
	paths := make([]PartPath, len(rows))
	for i, row := range rows {
		paths[i] = PartPath(row)
	}
	return paths, nil
}

// WorksOnRoot answers up to pageSize works of mediaType after afterID with a file on the root; a root may hold several types.
func (r SeriesReader) WorksOnRoot(ctx context.Context, mediaType string, rootFolderID, afterID, pageSize int64) ([]int64, error) {
	works, err := librarydb.New(r.store.Read()).ListWorksOnRoot(ctx, librarydb.ListWorksOnRootParams{
		MediaType: mediaType, RootFolderID: rootFolderID, AfterID: afterID, PageSize: pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("library: works on root %d: %w", rootFolderID, err)
	}
	return works, nil
}

// FirstCategory answers the first library the series is wanted in.
func (r SeriesReader) FirstCategory(ctx context.Context, workID int64) (int64, error) {
	_, categories, err := Works{store: r.store}.Places(ctx, workID)
	if err != nil {
		return 0, err
	}
	if len(categories) == 0 {
		return 0, fmt.Errorf("%w: work %d is in no library", ErrSeriesNotFound, workID)
	}
	return categories[0], nil
}

// WantedItem is a work's one wanted item that still wants something: a movie with no file, or one below the cutoff.
type WantedItem struct {
	ID     int64
	WorkID int64
}

// WantedItemsOf lists the monitored whole-work items (a movie's) of the given works that are missing or upgradable and
// already out, in the works' order.
func (r SeriesReader) WantedItemsOf(ctx context.Context, workIDs []int64, now time.Time) ([]WantedItem, error) {
	if len(workIDs) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(workIDs)), ",")
	args := make([]any, 0, len(workIDs)+1)
	for _, id := range workIDs {
		args = append(args, id)
	}
	args = append(args, now.Unix())
	rows, err := r.store.Read().QueryContext(ctx,
		`SELECT id, work_id FROM desired_item
WHERE work_id IN (`+marks+`) AND monitored = 1 AND satisfaction_kind = 'SET' AND media_ref = '' AND edition_id IS NULL
  AND state IN ('MISSING', 'UPGRADABLE') AND (available_from IS NULL OR available_from <= ?)
ORDER BY work_id, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("library: wanted items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var wanted []WantedItem
	for rows.Next() {
		var item WantedItem
		if err := rows.Scan(&item.ID, &item.WorkID); err != nil {
			return nil, fmt.Errorf("library: scan wanted item: %w", err)
		}
		wanted = append(wanted, item)
	}
	return wanted, rows.Err()
}

// WorkBasics is what a search names a work by: its title, year, runtime and every alias.
type WorkBasics struct {
	Title     string
	Year      int64
	RuntimeMs int64
	// ReleasedOn is the work's earliest release date ("2006-01-02"), empty when it has none.
	ReleasedOn string
	// Fields are the work's fields as the list shows them, the user's own first.
	Fields  map[string]string
	Aliases []string
}

// Basics reads a work's title, year, runtime and aliases.
func (r SeriesReader) Basics(ctx context.Context, workID int64) (WorkBasics, error) {
	queries := librarydb.New(r.store.Read())
	work, err := queries.GetWork(ctx, workID)
	if err != nil {
		return WorkBasics{}, fmt.Errorf("library: work %d: %w", workID, err)
	}
	titles, err := queries.ListWorkTitles(ctx, workID)
	if err != nil {
		return WorkBasics{}, fmt.Errorf("library: titles of work %d: %w", workID, err)
	}
	basics := WorkBasics{Title: work.CanonicalTitle, Year: work.Year.Int64, RuntimeMs: work.RuntimeMs.Int64}
	for _, title := range titles {
		basics.Aliases = append(basics.Aliases, title.Title)
	}
	fields, err := queries.ListWorkFields(ctx, workID)
	if err != nil {
		return WorkBasics{}, fmt.Errorf("library: fields of work %d: %w", workID, err)
	}
	basics.Fields = mergeFields(fields)
	dates, err := queries.ListWorkDates(ctx, workID)
	if err != nil {
		return WorkBasics{}, fmt.Errorf("library: dates of work %d: %w", workID, err)
	}
	for _, date := range dates {
		if date.Kind == "release" && len(date.Date) >= 10 && (basics.ReleasedOn == "" || date.Date[:10] < basics.ReleasedOn) {
			basics.ReleasedOn = date.Date[:10]
		}
	}
	return basics, nil
}

// NamingFacts are what a file's name may hold beside a work's basics: its certification and the franchise it is in.
type NamingFacts struct{ Certification, Franchise string }

// NamingFacts reads them, the franchise being the one the source named; either is empty when the work has none.
func (r SeriesReader) NamingFacts(ctx context.Context, workID int64, franchiseSource string) (NamingFacts, error) {
	queries := librarydb.New(r.store.Read())
	var facts NamingFacts
	rating, err := queries.GetWorkCertification(ctx, workID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return NamingFacts{}, fmt.Errorf("library: certification of work %d: %w", workID, err)
	}
	facts.Certification = rating.Rating
	collections, err := queries.ListCollectionsForWork(ctx, workID)
	if err != nil {
		return NamingFacts{}, fmt.Errorf("library: collections of work %d: %w", workID, err)
	}
	for _, collection := range collections {
		if collection.Source == baseProvider(franchiseSource) {
			facts.Franchise = collection.Name
			break
		}
	}
	return facts, nil
}

// NameFacts are what the probe measured of a file, as far as its name can say it; the subtitles are the embedded ones.
type NameFacts struct {
	Resolution, VideoCodec, HDR, AudioCodec, AudioChannels string
	AudioLanguages, SubtitleLanguages                      []string
}

// NameFacts reads them for some files, by media object; a file never probed is left out.
func (r SeriesReader) NameFacts(ctx context.Context, mediaObjectIDs []int64) (map[int64]NameFacts, error) {
	ids, err := json.Marshal(mediaObjectIDs)
	if err != nil {
		return nil, fmt.Errorf("library: name facts: %w", err)
	}
	rows, err := librarydb.New(r.store.Read()).ListNameFacts(ctx, string(ids))
	if err != nil {
		return nil, fmt.Errorf("library: name facts: %w", err)
	}
	facts := make(map[int64]NameFacts, len(rows))
	for _, row := range rows {
		facts[row.ID] = NameFacts{
			Resolution: row.Resolution.String, VideoCodec: row.VideoCodec.String, HDR: row.Hdr.String,
			AudioCodec: row.AudioCodec.String, AudioChannels: row.AudioChannels.String,
			AudioLanguages: jsonStrings(row.Languages), SubtitleLanguages: jsonStrings(nullString(row.SubtitleLanguages)),
		}
	}
	return facts, nil
}

// WorkOfFolder answers the one work of a media type whose files already sit under a folder of a root; found is false
// when there is none or the folder holds files of several.
func (r SeriesReader) WorkOfFolder(ctx context.Context, mediaType string, rootFolderID int64, folder string) (workID int64, found bool, err error) {
	ids, err := librarydb.New(r.store.Read()).ListWorksOfFolder(ctx, librarydb.ListWorksOfFolderParams{
		RootFolderID: rootFolderID, MediaType: mediaType, Prefix: folder + "/", PrefixEnd: folder + "0",
	})
	if err != nil {
		return 0, false, fmt.Errorf("library: works of folder: %w", err)
	}
	if len(ids) != 1 {
		return 0, false, nil
	}
	return ids[0], true, nil
}

// CoveredRefs are the media refs of a work's parts that have a file.
func (r SeriesReader) CoveredRefs(ctx context.Context, workID int64) (map[string]bool, error) {
	refs, err := librarydb.New(r.store.Read()).CoveredPartRefs(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: covered parts: %w", err)
	}
	covered := make(map[string]bool, len(refs))
	for _, ref := range refs {
		covered[ref] = true
	}
	return covered, nil
}
