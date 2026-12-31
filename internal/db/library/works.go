package library

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

// workColumns is the sqlc model's field order, which the scan depends on (documentation/contributing/sql-and-sqlc.md); qualified with "work." because the joined person has id and added_at too.
const workColumns = `work.id, work.media_type, work.canonical_title, work.sort_title, work.original_language,
       work.year, work.runtime_ms, work.added_at, work.updated_at, work.added_by`

// workArtistColumn reads work.lead_person_id (migration 0021) via a plain
// LEFT JOIN -- a correlated subquery here used to force SQLite to sort the
// whole result regardless of index (ADR-28; see notes.md for the story).
const workArtistColumn = `COALESCE(lead_person.shown_name, lead_person.name) AS artist`

// workArtistJoin is workArtistColumn's join, appended to every list query's
// FROM clause. "lead_person" avoids colliding with any other query in this
// file that might alias person differently.
const workArtistJoin = `
LEFT JOIN person lead_person ON lead_person.id = work.lead_person_id`

// listedWhileWanted keeps a work with no tracks yet off the wanted list, videos apart; it reads work and desired_item di.
const listedWhileWanted = "(EXISTS (SELECT 1 FROM work_part tracklist WHERE tracklist.work_id = work.id)" +
	" OR (work.subtype IN (SELECT value FROM json_each(?)) AND di.category_id IN (SELECT value FROM json_each(?))))"

// narratorsColumn lists a work's narrators in credit order, empty for anything but an audiobook.
const narratorsColumn = `CAST(COALESCE((SELECT GROUP_CONCAT(name, ', ') FROM (SELECT DISTINCT COALESCE(pe.shown_name, pe.name) AS name FROM credit cr
      JOIN person pe ON pe.id = cr.person_id WHERE cr.work_id = work.id AND cr.role = 'narrator' ORDER BY cr.ord, pe.id)), '') AS TEXT) AS narrators`

// workStateColumn is the work's album-level state: its monitored SET item first, a track's own
// SINGLE only when there is no SET -- the oldest item was once taken, so a track wanted before
// its album made a complete album read MISSING. A scalar subquery keeps one row per work.
const workStateColumn = `(SELECT di.state FROM desired_item di
      WHERE di.work_id = work.id AND di.monitored = 1
      ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1) AS wanted_state`

// workElsewhereSQL is the schema's rule for a work the paired instance keeps.
const workElsewhereSQL = "EXISTS (SELECT 1 FROM work_elsewhere ew WHERE ew.work_id = work.id)"

const workElsewhereColumn = "CAST(" + workElsewhereSQL + " AS INTEGER) AS elsewhere"

// WorkSort selects which column the list is ordered by. The zero value sorts
// by title, matching every caller that does not set it.
type WorkSort string

// The columns the list can be ordered by.
const (
	WorkSortTitle WorkSort = ""
	WorkSortYear  WorkSort = "year"
	WorkSortAdded WorkSort = "added"
	// WorkSortArtist orders by primary artist, then title, which is what the
	// Albums view groups by (asked for 2026-09-17).
	WorkSortArtist WorkSort = "artist"
	// WorkSortSearched orders by when the album was last searched, never-searched first.
	WorkSortSearched WorkSort = "searched"
	// WorkSortImported orders by when the newest file arrived, and lists only works with files.
	WorkSortImported WorkSort = "imported"
	// The Radarr-style columns (M1g 1.4): size on disk, quality profile, status, genre and tag.
	WorkSortSize    WorkSort = "size"
	WorkSortProfile WorkSort = "profile"
	WorkSortStatus  WorkSort = "status"
	WorkSortGenre   WorkSort = "genre"
	WorkSortTag     WorkSort = "tag"
	// WorkSortFacet orders by WorkFilter.SortFacet, one of the type's own facets (a series' network).
	WorkSortFacet WorkSort = "facet"
)

// SortDirection is which way WorkSort orders. The zero value is ascending.
type SortDirection string

// The directions a WorkSort can order in.
const (
	SortAscending  SortDirection = ""
	SortDescending SortDirection = "desc"
)

// WorkFilter is what the library list can narrow on. A zero field is not a filter, so
// it never reaches the SQL (section 21.2).
type WorkFilter struct {
	MediaType string
	// MediaTypes keeps only works of these types; nil any.
	MediaTypes []string
	// Subtypes keeps only works of these subtypes, nil any; ExceptSubtypes leaves those out (a work without a subtype stays).
	Subtypes, ExceptSubtypes []string
	// PersonID keeps only works the person is credited on; 0 any.
	PersonID int64
	// Linked keeps only works holding a provider id that starts with one of these prefixes; nil any.
	Linked []LinkedID
	// FavoriteUserID keeps only the works this user hearted; 0 any.
	FavoriteUserID int64
	// Watched keeps the works with this watch status (yes, no, in_progress) as the WatchPairs saw them; "" any.
	Watched    string
	WatchPairs []PlaybackPair
	Language   string
	YearFrom   int64
	YearTo     int64
	// TitlePrefix matches the start of the sort title, which is already normalised
	// for ordering.
	TitlePrefix string
	// RootFolderIDs restricts to works recorded on these roots (on-disk half of ADR-27); nil is not applied, empty matches nothing, either half includes, and both nil is unfiltered.
	RootFolderIDs []int64
	// CategoryIDs restricts the list to works with a desired_item recorded
	// against any of these categories -- see RootFolderIDs' own doc comment.
	CategoryIDs []int64
	// FreshSince is ADR-55's freshness cutoff ("2006-01-02") resolved by the caller, as time.Now is forbidden here; empty is not applied, and year- or month-only dates never match since freshness needs day precision.
	FreshSince string
	// FreshRSSSince is ADR-55's other window as a Unix time: a work an RSS feed showed a release for since then is
	// fresh too. Read only when FreshSince is set.
	FreshRSSSince int64
	// Sort and Direction pick the list's order (section 21.2's configurable,
	// sortable columns).
	Sort      WorkSort
	Direction SortDirection
	// WantedOnly restricts to works with a monitored desired_item not yet COMPLETE (todo 4.13 Wanted screen), reusing this list's pagination, sort and visibility.
	WantedOnly bool
	// WantedVideos are the video works the wanted list includes without a tracklist.
	WantedVideos WantedVideos
	// Cause keeps the wanted works with an item missing for this reason, read at CauseClock; "" any.
	Cause      Cause
	CauseClock CauseClock
	// CutoffUnmetOnly restricts to works whose monitored album falls short of its cutoff (M1d, Lidarr's
	// Wanted -> Cutoff Unmet).
	CutoffUnmetOnly bool
	// Status keeps the works showing this availability (present, wanted, downloading, upcoming), and Now is the Unix time
	// "not out yet" is judged at; "" any.
	Status string
	Now    int64
	// TagIDs are tags a work must carry, each or one below it; ExcludedTagIDs tags it must carry neither of.
	TagIDs, ExcludedTagIDs []int64
	// AboveRating keeps only the works a library's maximum rating does not admit; nil does not filter.
	AboveRating *RatingLimit
	// HeldFromViewer leaves out the works an account's age limit keeps from it; nil does not filter.
	HeldFromViewer *ViewerAge
	// OwnProfileOnly keeps the works with an item that carries a quality profile of its own.
	OwnProfileOnly bool
	// Where are the conditions of a custom filter, all of which must hold.
	Where []listfilter.Condition
	// RootPaths are the root folders' paths by id, which a "path" condition is read against.
	RootPaths map[int64]string
	// Facets are the media type's facets a condition of Where may name.
	Facets []WorkFacet
	// SortFacet is the facet WorkSortFacet orders by.
	SortFacet WorkFacet
}

// WorkCursor is a position in the list: the id always breaks ties, since without it a
// page boundary inside a group sharing a sort value drops rows. Only the field matching
// the active WorkSort is read; the others are ignored.
type WorkCursor struct {
	SortTitle string
	SortYear  int64
	SortAdded int64
	// SortArtist is read, with SortTitle, only by WorkSortArtist.
	SortArtist   string
	SortSearched int64
	SortImported int64
	// SortNumber is read by the size and profile sorts, SortText by status, genre and tag.
	SortNumber int64
	SortText   string
	ID         int64
}

// WorkListRow is one row of the library list plus its primary artist credit
// and, when it has a monitored desired_item, that item's own state.
type WorkListRow struct {
	librarydb.Work
	Artist      sql.NullString
	WantedState sql.NullString
	// ArtistSortName is the primary artist's sort name, empty with none: what
	// WorkSortArtist orders on, and so what its next-page cursor carries.
	ArtistSortName string
	// PresentCount, RequiredCount, AvailableFrom and Downloading are what the
	// availability bar under a cover is drawn from (2026-09-19).
	PresentCount  sql.NullInt64
	RequiredCount sql.NullInt64
	AvailableFrom sql.NullInt64
	Downloading   bool
	// OnDisk reports a root folder link, so an album nothing wants but whose
	// files are present is not coloured as missing.
	OnDisk bool
	// Elsewhere says the paired instance keeps it: neither missing nor wanted here.
	Elsewhere bool
	// LastSearchedAt is when any of the work's desired items was last searched; 0 is never.
	LastSearchedAt int64
	// Unverified is an album known only by its own tags or folder: every id it has is local (D6).
	Unverified bool
	// CatalogueOnly is a release only a catalogue beside MusicBrainz lists so far.
	CatalogueOnly bool
	// ArrivedAt is when the work's newest file arrived; 0 with none.
	ArrivedAt int64
	// SortNumber and SortText are the value the size/profile and status/genre/tag sorts ordered this row by.
	SortNumber int64
	SortText   string
	// ArtistCover is an album with no cover of its own, shown by its primary artist's image instead.
	ArtistCover bool
	// NoArtwork says neither the work nor its lead has a cached picture, so a grid need not ask for one.
	NoArtwork bool
	// Monitored, Description and SizeBytes are what Radarr's poster, overview and table show (2026-09-30).
	Monitored   bool
	Description string
	SizeBytes   int64
	// PresentTotal, RequiredTotal and Upgradable sum the work's monitored SET items: one album, or every season.
	PresentTotal  int64
	RequiredTotal int64
	Upgradable    int64
	// Narrators are the audiobook readers, comma-joined in credit order; empty for any other work.
	Narrators string
}

// LinkedID is a provider id prefix a listed work must hold.
type LinkedID struct{ Provider, Prefix string }

// addLinked keeps the works holding any one of the provider ids (the prefix is compared by substr, never as a pattern).
func addLinked(predicates *store.Predicates, linked []LinkedID) {
	if len(linked) == 0 {
		return
	}
	var alternatives []string
	var arguments []any
	for _, id := range linked {
		alternatives = append(alternatives, "(x.provider = ? AND substr(x.external_id, 1, ?) = ?)")
		arguments = append(arguments, id.Provider, len(id.Prefix), id.Prefix)
	}
	predicates.Add("EXISTS (SELECT 1 FROM work_external_id x WHERE x.work_id = work.id AND ("+strings.Join(alternatives, " OR ")+"))", arguments...)
}

// Works reads the library list surface.
type Works struct {
	store *store.Store
}

// NewWorks builds a reader over an open library store.
func NewWorks(opened *store.Store) Works { return Works{store: opened} }

// listPredicates are the conditions a filter puts on the works, whatever the order and page.
func listPredicates(filter WorkFilter) store.Predicates {
	var predicates store.Predicates
	predicates.AddIf(filter.MediaType != "", "media_type = ?", filter.MediaType)
	if filter.MediaTypes != nil {
		fragment, arguments, _ := membershipStrings("media_type IN (%s)", filter.MediaTypes)
		predicates.Add(fragment, arguments...)
	}
	if filter.Subtypes != nil {
		fragment, arguments, _ := membershipStrings("subtype IN (%s)", filter.Subtypes)
		predicates.Add(fragment, arguments...)
	}
	if len(filter.ExceptSubtypes) > 0 {
		fragment, arguments, _ := membershipStrings("(subtype IS NULL OR subtype NOT IN (%s))", filter.ExceptSubtypes)
		predicates.Add(fragment, arguments...)
	}
	predicates.AddIf(filter.PersonID != 0, "EXISTS (SELECT 1 FROM credit pc WHERE pc.work_id = work.id AND pc.person_id = ?)", filter.PersonID)
	addLinked(&predicates, filter.Linked)
	predicates.AddIf(filter.FavoriteUserID != 0, favoriteSQL(FavoriteWork, "work.id"), filter.FavoriteUserID)
	addWatched(&predicates, filter.Watched, filter.WatchPairs)
	predicates.AddIf(filter.Language != "", "original_language = ?", filter.Language)
	predicates.AddIf(filter.YearFrom != 0, "year >= ?", filter.YearFrom)
	predicates.AddIf(filter.YearTo != 0, "year <= ?", filter.YearTo)
	addPrefix(&predicates, filter.TitlePrefix)
	addVisibility(&predicates, filter.RootFolderIDs, filter.CategoryIDs)
	addWorkConditions(&predicates, addFacetConditions(&predicates, filter.Where, filter.Facets, filter.Now), filter.RootPaths)
	for _, id := range filter.TagIDs {
		predicates.Add("EXISTS "+workTagTree, id)
	}
	for _, id := range filter.ExcludedTagIDs {
		predicates.Add("NOT EXISTS "+workTagTree, id)
	}
	if limit := filter.AboveRating; limit != nil {
		predicates.Add(aboveRatingSQL, boolToInt(limit.AllowUnrated), limit.MaxAge)
	}
	if limit := filter.HeldFromViewer; limit != nil {
		held, arguments := limit.heldFromViewerSQL()
		predicates.Add("NOT "+held, arguments...)
	}
	predicates.AddIf(filter.OwnProfileOnly,
		"EXISTS (SELECT 1 FROM desired_item odi JOIN desired_profile_override opo ON opo.desired_item_id = odi.id WHERE odi.work_id = work.id)")
	predicates.AddIf(filter.FreshSince != "",
		"(EXISTS (SELECT 1 FROM work_date wd WHERE wd.work_id = work.id AND wd.kind = ? AND wd.date >= ?)"+
			" OR EXISTS (SELECT 1 FROM rss_sighting rs JOIN desired_item fdi ON fdi.id = rs.desired_item_id"+
			" WHERE fdi.work_id = work.id AND rs.seen_at >= ?))",
		WorkDateStreet, filter.FreshSince, filter.FreshRSSSince)
	// A work with no tracks yet is waiting for metadata, not missing: Lidarr never calls an album
	// missing before it knows its tracks (answered 2026-09-28).
	if filter.WantedOnly {
		videoCategories, videoSubtypes, _ := filter.WantedVideos.encoded()
		predicates.Add("EXISTS (SELECT 1 FROM desired_item di WHERE di.work_id = work.id AND di.monitored = 1 AND di.state IN ('MISSING', 'PARTIAL')"+
			" AND "+listedWhileWanted+")",
			videoSubtypes, videoCategories)
	}
	addStatus(&predicates, filter.Status, filter.Now)
	predicates.AddIf(filter.CutoffUnmetOnly,
		"EXISTS (SELECT 1 FROM desired_item cu WHERE cu.work_id = work.id AND cu.monitored = 1 AND cu.state = 'UPGRADABLE')")
	addCause(&predicates, filter)
	return predicates
}

// composeList assembles SQL from the filters set because an optional predicate in static SQL loses the index (31x slower, documentation/internals/benchmarks.md); one function so Explain describes what List runs.
func composeList(filter WorkFilter, after WorkCursor, pageSize int) (string, []any) {
	predicates := listPredicates(filter)
	operator := ">"
	orderDirection := ""
	if filter.Direction == SortDescending {
		operator = "<"
		orderDirection = " DESC"
	}

	// The id tie-break follows the sort direction: a row-value cursor compares the tuple one way, so a mismatched tie-break silently drops rows inside a tie group. Row values also let SQLite seek an index (notes.md 8.17), which the old OR form could not.
	var orderBy string
	from, join := "work", workArtistJoin
	// numberColumn and textColumn are computed sort values; sortNumber and sortText are what the cursor reads.
	numberColumn, textColumn, sortNumber, sortText := "0", "''", "", ""
	switch filter.Sort {
	case WorkSortImported:
		// CROSS JOIN pins arrival as the outer table: without a cursor the planner otherwise scans and sorts every work.
		from = "work_arrival arrival CROSS JOIN work ON work.id = arrival.work_id"
		predicates.AddIf(after.ID != 0,
			"(arrival.arrived_at, arrival.work_id) "+operator+" (?, ?)", after.SortImported, after.ID)
		orderBy = "arrival.arrived_at" + orderDirection + ", arrival.work_id" + orderDirection
	case WorkSortArtist:
		predicates.AddIf(after.ID != 0,
			"("+leadSortExpression+", work.sort_title, work.id) "+operator+" ("+leadSortCursor+", ?, ?)",
			after.SortArtist, after.SortTitle, after.ID)
		orderBy = leadSortExpression + orderDirection + ", work.sort_title" + orderDirection +
			", work.id" + orderDirection
	case WorkSortStatus, WorkSortProfile, WorkSortGenre, WorkSortTag:
		// CROSS JOIN pins the stored keys as the outer table, so the page walks their index.
		from = "work_sort_key ws CROSS JOIN work ON work.id = ws.work_id"
		predicates.AddIf(filter.MediaType != "", "ws.key_type = ?", filter.MediaType)
		key := "ws." + string(filter.Sort)
		cursorValue := any(after.SortText)
		if filter.Sort == WorkSortProfile {
			cursorValue, sortNumber = after.SortNumber, key
		} else {
			sortText = key
		}
		predicates.AddIf(after.ID != 0, "("+key+", ws.work_id) "+operator+" (?, ?)", cursorValue, after.ID)
		orderBy = key + orderDirection + ", ws.work_id" + orderDirection
	case WorkSortSize:
		numberColumn = sizeSortColumn
		predicates.AddIf(after.ID != 0, "("+numberColumn+", work.id) "+operator+" (?, ?)", after.SortNumber, after.ID)
		orderBy = numberColumn + orderDirection + ", work.id" + orderDirection
	case WorkSortFacet:
		textColumn = facetSortColumn(filter.SortFacet, filter.Now)
		predicates.AddIf(after.ID != 0, "("+textColumn+", work.id) "+operator+" (?, ?)", after.SortText, after.ID)
		orderBy = textColumn + orderDirection + ", work.id" + orderDirection
	default:
		column, cursorValue := sortColumn(filter.Sort, after)
		predicates.AddIf(after.ID != 0,
			"("+column+", work.id) "+operator+" (?, ?)", cursorValue, after.ID)
		orderBy = column + orderDirection + ", work.id" + orderDirection
	}

	if sortNumber == "" {
		sortNumber = numberColumn
	}
	if sortText == "" {
		sortText = textColumn
	}
	query := "SELECT " + workColumns + ",\n       " + workArtistColumn + ",\n       " + workStateColumn +
		",\n       " + discographyStatusColumns +
		",\n       EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id WHERE wf.work_id = work.id AND lp.missing_since IS NULL) AS on_disk" +
		",\n       COALESCE(work.lead_person_sort_name, '') AS artist_sort" +
		",\n       " + lastSearchedColumn + " AS last_searched" +
		",\n       " + unverifiedColumn + " AS unverified" +
		",\n       " + catalogueOnlyColumn + " AS catalogue_only" +
		",\n       COALESCE((SELECT a.arrived_at FROM work_arrival a WHERE a.work_id = work.id), 0) AS arrived_at" +
		",\n       (work.lead_person_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM artwork aw" +
		" WHERE aw.subject_type = 'work' AND aw.subject_id = work.id AND aw.cache_key <> '')" +
		" AND NOT EXISTS (SELECT 1 FROM work_field pf WHERE pf.work_id = work.id AND pf.field = 'images' AND pf.value <> '')) AS artist_cover" +
		",\n       (NOT EXISTS (SELECT 1 FROM artwork own WHERE own.subject_type = 'work' AND own.subject_id = work.id AND own.cache_key <> '')" +
		" AND NOT EXISTS (SELECT 1 FROM artwork lead WHERE lead.subject_type = 'person' AND lead.subject_id = work.lead_person_id" +
		" AND lead.cache_key <> ''))" +
		" AS no_artwork" +
		",\n       EXISTS (SELECT 1 FROM desired_item mon WHERE mon.work_id = work.id AND mon.monitored = 1" +
		" AND mon.satisfaction_kind = 'SET') AS monitored" +
		",\n       COALESCE(work.description, '') AS description" +
		",\n       CAST(" + sortNumber + " AS INTEGER) AS sort_number, CAST(" + sortText + " AS TEXT) AS sort_text" +
		",\n       CAST(COALESCE((SELECT SUM(mo.size_bytes) FROM work_file wf JOIN media_object mo ON mo.id = wf.media_object_id" +
		" WHERE wf.work_id = work.id), 0) AS INTEGER) AS size_bytes" +
		",\n       " + setTotalsColumns + ", work.lead_person_id" +
		",\n       " + narratorsColumn +
		"\nFROM " + from + join
	// A sort on a computed value visits every work: pick the page's ids first, so only those pay for the columns.
	if textColumn != "''" || numberColumn != "0" {
		query += "\nWHERE work.id IN (SELECT work.id FROM " + from + join + predicates.Where() + " ORDER BY " + orderBy + " LIMIT ?)" +
			"\nORDER BY " + orderBy
	} else {
		query += predicates.Where() + "\nORDER BY " + orderBy + "\nLIMIT ?"
	}
	return query, predicates.Args(pageSize)
}

// yearSortExpression is the year sort's column: a NULL year compares as nothing in a row-value cursor (index 0095).
const yearSortExpression = "COALESCE(work.year, 0)"

// leadSortExpression is the lead-person order, exactly as migration 0072 indexes it: a work without a lead sorts last.
const leadSortExpression = "COALESCE(NULLIF(lead_person_sort_name, ''), char(1114111)) COLLATE NOCASE"

// leadSortCursor compares a cursor's sort name the same way; the cursor carries "" for a work without a lead.
const leadSortCursor = "COALESCE(NULLIF(?, ''), char(1114111))"

// sortColumn maps a WorkSort to its SQL column and the cursor value to compare
// it against. Qualified with "work." -- workArtistColumn's join makes "added_at"
// otherwise ambiguous against person's own column of the same name.
func sortColumn(sort WorkSort, after WorkCursor) (column string, cursorValue any) {
	switch sort {
	case WorkSortYear:
		return yearSortExpression, after.SortYear
	case WorkSortAdded:
		return "work.added_at", after.SortAdded
	case WorkSortSearched:
		return lastSearchedColumn, after.SortSearched
	default:
		return "work.sort_title", after.SortTitle
	}
}

// sizeSortColumn is what a size sort orders by; not stored: it is a view the user asks for, and the list stays paged.
const sizeSortColumn = "CAST(COALESCE((SELECT SUM(mo.size_bytes) FROM work_file wf JOIN media_object mo ON mo.id = wf.media_object_id" +
	" WHERE wf.work_id = work.id), 0) AS INTEGER)"

// workTagTree is "the work carries this tag or one below it", one join over the materialised closure (ADR-33).
const workTagTree = "(SELECT 1 FROM tag_assignment ta JOIN tag_closure tc ON tc.descendant_id = ta.tag_id" +
	" WHERE ta.subject_type = 'work' AND ta.subject_id = work.id AND tc.ancestor_id = ?)"

// setTotalsColumns sum a work's monitored SET items, what a list shows for a work of many groups.
const setTotalsColumns = `CAST(COALESCE((SELECT SUM(st.present_count) FROM desired_item st
      WHERE st.work_id = work.id AND st.monitored = 1 AND st.satisfaction_kind = 'SET'), 0) AS INTEGER) AS present_total,
   CAST(COALESCE((SELECT SUM(st.required_count) FROM desired_item st
      WHERE st.work_id = work.id AND st.monitored = 1 AND st.satisfaction_kind = 'SET'), 0) AS INTEGER) AS required_total,
   CAST((SELECT COUNT(*) FROM desired_item st
      WHERE st.work_id = work.id AND st.monitored = 1 AND st.satisfaction_kind = 'SET' AND st.state = 'UPGRADABLE') AS INTEGER) AS upgradable`

// unverifiedColumn is D6's "only local ids", over the per-work external-id index.
const unverifiedColumn = "(EXISTS (SELECT 1 FROM work_external_id ux WHERE ux.work_id = work.id) AND " +
	"NOT EXISTS (SELECT 1 FROM work_external_id vx WHERE vx.work_id = work.id AND vx.provider NOT LIKE 'local:%'))"

// catalogueOnlyColumn is a work with a catalogue's id and none of MusicBrainz's.
const catalogueOnlyColumn = "(EXISTS (SELECT 1 FROM work_external_id cx WHERE cx.work_id = work.id AND cx.provider LIKE 'catalogue:%') AND " +
	"NOT EXISTS (SELECT 1 FROM work_external_id mx WHERE mx.work_id = work.id AND mx.provider LIKE 'musicbrainz:%'))"

// secondaryTypesColumn is a work's secondary types joined by ";".
const secondaryTypesColumn = "COALESCE((SELECT GROUP_CONCAT(sc.value, ';') FROM work_classification sc" +
	" WHERE sc.work_id = work.id AND sc.kind = '" + SecondaryClassification + "'), '')"

// composerColumns are the composer of most of a work's recordings, as named and as sorted.
var composerColumns = "COALESCE(" + leadRecordingCredit("'composer'", "name") + ", '') AS composer, COALESCE(" +
	leadRecordingCredit("'composer'", "sort_name") + ", '') AS composer_sort"

// lastSearchedColumn is when the work was last searched, 0 for never. Not indexed: the only list
// sorting on it is Wanted, which holds the incomplete albums alone.
const lastSearchedColumn = "COALESCE((SELECT MAX(h.last_searched_at) FROM hunt_queue h " +
	"JOIN desired_item hd ON hd.id = h.desired_item_id WHERE hd.work_id = work.id), 0)"

// addPrefix filters on the start of the sort title as a range, so it stays a range scan
// on the index. LIKE 'x%' would not: SQLite only optimises that with a case-insensitive
// collation the column does not have.
func addPrefix(predicates *store.Predicates, prefix string) {
	if prefix == "" {
		return
	}
	upper, bounded := prefixUpperBound(prefix)
	if !bounded {
		predicates.Add("sort_title >= ?", prefix)
		return
	}
	predicates.Add("(sort_title >= ? AND sort_title < ?)", prefix, upper)
}

// containsPattern is a LIKE pattern, escaped with '\\', matching any lower-cased text containing search.
func containsPattern(search string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(search)) + "%"
}

// prefixUpperBound is the first string ordering after every string with this prefix.
// A prefix of nothing but 0xff bytes has no such bound, and then the lower one stands
// alone rather than a wrong upper one being invented.
func prefixUpperBound(prefix string) (string, bool) {
	raw := []byte(prefix)
	for index := len(raw) - 1; index >= 0; index-- {
		if raw[index] == 0xff {
			continue
		}
		raw[index]++
		return string(raw[:index+1]), true
	}
	return "", false
}

// addVisibility ORs ADR-27's root-folder and category halves (nil half contributes nothing, empty non-nil matches nothing); EXISTS correlated on work.id, since IN made SQLite drop the sort index (ADR-28).
func addVisibility(predicates *store.Predicates, rootFolderIDs, categoryIDs []int64) {
	fragment, arguments, applies := visibilityFragment("work.id", rootFolderIDs, categoryIDs)
	if applies {
		predicates.Add(fragment, arguments...)
	}
}

// visibilityFragment is addVisibility's OR-of-two-halves logic, shared with the Artists-level query so the subtle combination lives once.
func visibilityFragment(workIDExpr string, rootFolderIDs, categoryIDs []int64) (fragment string, arguments []any, applies bool) {
	rootFragment, rootArgs, rootApplies := membershipFragment(
		"EXISTS (SELECT 1 FROM work_root_folder wrf WHERE wrf.work_id = "+workIDExpr+" AND wrf.root_folder_id IN (%s))",
		rootFolderIDs)
	categoryFragment, categoryArgs, categoryApplies := membershipFragment(
		"EXISTS (SELECT 1 FROM desired_item di WHERE di.work_id = "+workIDExpr+" AND di.category_id IN (%s))",
		categoryIDs)

	switch {
	case !rootApplies && !categoryApplies:
		return "", nil, false
	case rootApplies && !categoryApplies:
		return rootFragment, rootArgs, true
	case !rootApplies && categoryApplies:
		return categoryFragment, categoryArgs, true
	default:
		return "(" + rootFragment + " OR " + categoryFragment + ")",
			append(append([]any{}, rootArgs...), categoryArgs...), true
	}
}

// membershipFragment builds one IN clause for ids; applies is false for nil ids (not asked), and an empty non-nil slice renders a clause matching nothing.
func membershipFragment(template string, ids []int64) (fragment string, arguments []any, applies bool) {
	if ids == nil {
		return "", nil, false
	}
	if len(ids) == 0 {
		return "0 = 1", nil, true
	}
	placeholders := make([]string, len(ids))
	arguments = make([]any, len(ids))
	for index, id := range ids {
		placeholders[index] = "?"
		arguments[index] = id
	}
	return fmt.Sprintf(template, strings.Join(placeholders, ",")), arguments, true
}

// List returns one page of the library list.
func (w Works) List(ctx context.Context, filter WorkFilter, after WorkCursor, pageSize int) ([]WorkListRow, error) {
	query, arguments := composeList(filter, after, pageSize)

	rows, err := w.store.Read().QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("library: list works: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var works []WorkListRow
	for rows.Next() {
		var work WorkListRow
		if err := rows.Scan(&work.ID, &work.MediaType, &work.CanonicalTitle, &work.SortTitle,
			&work.OriginalLanguage, &work.Year, &work.RuntimeMs, &work.AddedAt,
			&work.UpdatedAt, &work.AddedBy, &work.Artist, &work.WantedState,
			&work.PresentCount, &work.RequiredCount, &work.AvailableFrom, &work.Downloading, &work.Elsewhere,
			&work.OnDisk, &work.ArtistSortName, &work.LastSearchedAt, &work.Unverified, &work.CatalogueOnly, &work.ArrivedAt, &work.ArtistCover, &work.NoArtwork,
			&work.Monitored, &work.Description, &work.SortNumber, &work.SortText, &work.SizeBytes,
			&work.PresentTotal, &work.RequiredTotal, &work.Upgradable, &work.LeadPersonID, &work.Narrators); err != nil {
			return nil, fmt.Errorf("library: scan work: %w", err)
		}
		works = append(works, work)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: list works: %w", err)
	}
	return works, nil
}

// ExplainList returns SQLite's plan for the query List would run, so a test can assert
// that a filter reaches an index rather than only that it returns the right rows.
func (w Works) ExplainList(ctx context.Context, filter WorkFilter, after WorkCursor, pageSize int) (string, error) {
	query, arguments := composeList(filter, after, pageSize)
	return w.store.ExplainQueryPlan(ctx, query, arguments...)
}

// PersonAliases are the other names a person goes by: earlier names, stage names, transliterations.
func (w Works) PersonAliases(ctx context.Context, personID int64) ([]string, error) {
	rows, err := librarydb.New(w.store.Read()).ListAliasesForPeople(ctx, []int64{personID})
	if err != nil {
		return nil, fmt.Errorf("library: aliases of person %d: %w", personID, err)
	}
	aliases := make([]string, 0, len(rows))
	for _, row := range rows {
		aliases = append(aliases, row.Alias)
	}
	return aliases, nil
}

// AlternateTitles answers a work's alias, original and transliterated titles: work_title except "primary", and the
// aliases each provider delivered as a work field.
func (w Works) AlternateTitles(ctx context.Context, workID int64) ([]string, error) {
	rows, err := librarydb.New(w.store.Read()).ListWorkTitles(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: alternate titles for work %d: %w", workID, err)
	}
	titles := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Kind == "primary" {
			continue
		}
		titles = append(titles, row.Title)
	}
	fields, err := librarydb.New(w.store.Read()).ListWorkFields(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: alias fields of work %d: %w", workID, err)
	}
	for _, field := range fields {
		if field.Field != WorkFieldAliases {
			continue
		}
		for _, alias := range strings.Split(field.Value.String, "\n") {
			if alias != "" && !slices.Contains(titles, alias) {
				titles = append(titles, alias)
			}
		}
	}
	queries := librarydb.New(w.store.Read())
	work, err := queries.GetWork(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: work %d: %w", workID, err)
	}
	listed, _, err := listedAliases(ctx, queries, workID, work.CanonicalTitle)
	if err != nil {
		return nil, err
	}
	for _, alias := range listed {
		if !slices.Contains(titles, alias) {
			titles = append(titles, alias)
		}
	}
	return titles, nil
}

// membershipStrings is membershipFragment for names: an empty list matches nothing.
func membershipStrings(template string, names []string) (string, []any, bool) {
	if len(names) == 0 {
		return "0 = 1", nil, true
	}
	arguments := make([]any, len(names))
	placeholders := make([]string, len(names))
	for index, name := range names {
		placeholders[index], arguments[index] = "?", name
	}
	return fmt.Sprintf(template, strings.Join(placeholders, ",")), arguments, true
}

// The pieces of a row's availability (apiserver.albumStatus) as SQL, over the same monitored item the list shows.
const (
	workAllHereSQL     = "(" + workStateExpression + " IN ('COMPLETE', 'UPGRADABLE'))"
	workUpcomingSQL    = "(COALESCE(" + workAvailableFromExpression + ", 0) > ? AND NOT " + workAllHereSQL + ")"
	workDownloadingSQL = "EXISTS (SELECT 1 FROM acquisition a JOIN desired_item adi ON adi.id = a.desired_item_id WHERE adi.work_id = work.id AND a.state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED'))"
	workPresentSQL     = "(" + workAllHereSQL + " OR (" + workStateExpression + " IS NULL AND EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id WHERE wf.work_id = work.id AND lp.missing_since IS NULL)))"
	// workMonitoredSQL is "has a monitored item" as the list's monitored filter reads it; the preset filters build on it.
	workMonitoredSQL = "EXISTS (SELECT 1 FROM desired_item mon WHERE mon.work_id = work.id AND mon.monitored = 1 AND mon.satisfaction_kind = 'SET')"
	// workOnDiskSQL is "some file of the work is on disk".
	workOnDiskSQL = "EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id WHERE wf.work_id = work.id AND lp.missing_since IS NULL)"
	// workNeedsTranscodeSQL is "a file of the work is judged to need converting".
	workNeedsTranscodeSQL = "EXISTS (SELECT 1 FROM work_file wf JOIN transcode_item ti ON ti.media_object_id = wf.media_object_id WHERE wf.work_id = work.id AND ti.state = 'needed')"
	workStateExpression   = "(SELECT di.state FROM desired_item di WHERE di.work_id = work.id AND di.monitored = 1 ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1)"

	workAvailableFromExpression = "(SELECT di.available_from FROM desired_item di WHERE di.work_id = work.id AND di.monitored = 1 ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1)"
)

// statusPredicate is the SQL over a work (alias work) that holds for one status or preset, with its arguments; false for none.
func statusPredicate(status string, now int64) (string, []any, bool) {
	switch status {
	case "upcoming":
		return workUpcomingSQL, []any{now}, true
	case "downloading":
		return "(" + "NOT " + workUpcomingSQL + " AND " + workDownloadingSQL + ")", []any{now}, true
	case "present":
		return "(" + "NOT " + workUpcomingSQL + " AND NOT " + workDownloadingSQL + " AND " + workPresentSQL + ")", []any{now}, true
	case "wanted":
		return "(" + workMonitoredSQL + " AND NOT " + workUpcomingSQL + " AND NOT " + workDownloadingSQL + " AND NOT " + workPresentSQL + " AND NOT " + workElsewhereSQL + ")", []any{now}, true
	case "missing":
		return "(NOT " + workOnDiskSQL + " AND NOT " + workElsewhereSQL + ")", nil, true
	case "elsewhere":
		return "(NOT " + workUpcomingSQL + " AND NOT " + workDownloadingSQL + " AND " + workElsewhereSQL + ")", []any{now}, true
	case "incomplete":
		return "(" + workStateExpression + " = 'PARTIAL')", nil, true
	case "unmonitored":
		return "(NOT " + workMonitoredSQL + " AND NOT " + workElsewhereSQL + ")", nil, true
	case "needs_transcode":
		return workNeedsTranscodeSQL, nil, true
	}
	return "", nil, false
}

// addStatus narrows the list to one availability or preset; upcoming outranks downloading, which outranks present, as on the rows.
func addStatus(predicates *store.Predicates, status string, now int64) {
	if fragment, arguments, ok := statusPredicate(status, now); ok {
		predicates.Add(fragment, arguments...)
	}
}
