package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// listAliasChunk keeps one write of a list short (ADR-4).
const listAliasChunk = 200

// AliasKey is the form two spellings of one name share in the alias lists.
func AliasKey(name string) string { return titlekey.Fold(name, titlekey.WordsNoArticle) }

// The kinds of organisation row that name a child of the organisation rather than the organisation itself.
const (
	ListedImprint  = "imprint"
	ListedSublabel = "sublabel"
)

// ListAlias is one other name a list gives a work, one of its parts or a person.
type ListAlias struct {
	MediaType, Entity     string
	Name                  string
	Provider, ExternalID  string
	PartRef               string
	Alias, Language, Kind string
	Confidence            float64
	// Rank is whose word counts when two lists disagree; the zero value is an added list's.
	Rank int
}

// The ranks of a list's rows.
const (
	RankShipped = -1
	RankListed  = 0
	RankOwn     = 1
)

// ListAliases are the rows of the user's alias lists and the title dumps.
type ListAliases struct{ store *store.Store }

// NewListAliases builds it over the open library store.
func NewListAliases(opened *store.Store) ListAliases { return ListAliases{store: opened} }

// Replace drops a list's rows and writes these, for the library category the list is limited to (0 for every one).
func (l ListAliases) Replace(ctx context.Context, listID, categoryID int64, entries []ListAlias) error {
	if err := l.Delete(ctx, listID); err != nil {
		return err
	}
	for chunk := range slices.Chunk(entries, listAliasChunk) {
		err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, entry := range chunk {
				name := AliasKey(entry.Name)
				if err := queries.AddListAlias(ctx, librarydb.AddListAliasParams{
					ListID: listID, CategoryID: categoryID, MediaType: entry.MediaType, Entity: entry.Entity, Name: entry.Name, NameKey: name,
					Provider: entry.Provider, ExternalID: entry.ExternalID, PartRef: entry.PartRef, Alias: entry.Alias,
					AliasKey: AliasKey(entry.Alias), Language: entry.Language, Kind: entry.Kind, Confidence: entry.Confidence, Rank: int64(entry.Rank),
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: add aliases of list %d: %w", listID, err)
		}
	}
	return nil
}

// Delete removes a list's rows, nothing another source stored.
func (l ListAliases) Delete(ctx context.Context, listID int64) error {
	for {
		var removed int64
		err := l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
			var err error
			removed, err = librarydb.New(tx).DeleteListAliasChunk(ctx, librarydb.DeleteListAliasChunkParams{ListID: listID, Chunk: listAliasChunk})
			return err
		})
		if err != nil {
			return fmt.Errorf("library: remove aliases of list %d: %w", listID, err)
		}
		if removed < listAliasChunk {
			return nil
		}
	}
}

// HeldExternalIDs are the ids of one provider the library holds works under, with each work's media type.
func (l ListAliases) HeldExternalIDs(ctx context.Context, provider string) (map[string]string, error) {
	rows, err := librarydb.New(l.store.Read()).ListHeldExternalIDs(ctx, provider)
	if err != nil {
		return nil, fmt.Errorf("library: held %s ids: %w", provider, err)
	}
	held := make(map[string]string, len(rows))
	for _, row := range rows {
		held[row.ExternalID] = row.MediaType
	}
	return held, nil
}

// HeldTitleKeys are the keys of the names the works of a media type are stored under.
func (l ListAliases) HeldTitleKeys(ctx context.Context, mediaType string) (map[string]bool, error) {
	titles, err := librarydb.New(l.store.Read()).ListCanonicalTitlesOfType(ctx, mediaType)
	if err != nil {
		return nil, fmt.Errorf("library: %s titles: %w", mediaType, err)
	}
	keys := make(map[string]bool, len(titles))
	for _, title := range titles {
		keys[AliasKey(title)] = true
	}
	return keys, nil
}

// listedTitles adds what the lists call the works of a category to their titles. A listed name that is another work's
// own name, or that several works are given, decides nothing and is left out.
func listedTitles(ctx context.Context, queries *librarydb.Queries, mediaType string, categoryID int64, titles []SeriesTitle) ([]SeriesTitle, error) {
	byID, err := queries.ListTitlesByListedID(ctx, librarydb.ListTitlesByListedIDParams{MediaType: mediaType, CategoryID: categoryID})
	if err != nil {
		return nil, fmt.Errorf("library: listed titles by id: %w", err)
	}
	owners := map[string][]int64{}
	years := map[int64]int64{}
	for _, title := range titles {
		if !title.Canonical {
			continue
		}
		key := AliasKey(title.Title)
		owners[key] = append(owners[key], title.WorkID)
		years[title.WorkID] = title.Year
	}
	keys, err := json.Marshal(slices.Collect(func(yield func(string) bool) {
		for key := range owners {
			if key != "" && !yield(key) {
				return
			}
		}
	}))
	if err != nil {
		return nil, fmt.Errorf("library: listed titles: %w", err)
	}
	byName, err := queries.ListTitlesByListedName(ctx, librarydb.ListTitlesByListedNameParams{MediaType: mediaType, CategoryID: categoryID, NameKeys: string(keys)})
	if err != nil {
		return nil, fmt.Errorf("library: listed titles by name: %w", err)
	}
	listed := map[string]map[int64]string{}
	add := func(workID int64, alias string) {
		key := AliasKey(alias)
		if listed[key] == nil {
			listed[key] = map[int64]string{}
		}
		listed[key][workID] = alias
	}
	for _, row := range byID {
		add(row.WorkID, row.Alias)
		years[row.WorkID] = row.Year.Int64
	}
	conflicts, err := providerConflicts(ctx, queries, byName, owners)
	if err != nil {
		return nil, err
	}
	for _, row := range byName {
		// A name two works share files its aliases under neither.
		if works := owners[row.NameKey]; len(works) == 1 && !conflicts(works[0], row.Provider, row.ExternalID) {
			add(works[0], row.Alias)
		}
	}
	for key, works := range listed {
		if len(works) != 1 {
			continue
		}
		for workID, alias := range works {
			if own := owners[key]; len(own) > 0 && !slices.Contains(own, workID) {
				continue
			}
			titles = append(titles, SeriesTitle{WorkID: workID, Title: alias, Year: years[workID]})
		}
	}
	return titles, nil
}

// providerConflicts says whether a work holds another id of the provider a row names: a namesake, not the row's work.
func providerConflicts(ctx context.Context, queries *librarydb.Queries, rows []librarydb.ListTitlesByListedNameRow,
	owners map[string][]int64) (func(workID int64, provider, externalID string) bool, error) {
	var asked []int64
	for _, row := range rows {
		if works := owners[row.NameKey]; row.Provider != "" && len(works) == 1 {
			asked = append(asked, works[0])
		}
	}
	data, err := json.Marshal(asked)
	if err != nil {
		return nil, fmt.Errorf("library: listed titles: %w", err)
	}
	ids, err := queries.ListExternalIDsOfWorks(ctx, string(data))
	if err != nil {
		return nil, fmt.Errorf("library: ids of listed works: %w", err)
	}
	return func(workID int64, provider, externalID string) bool {
		return slices.ContainsFunc(ids, func(id librarydb.ListExternalIDsOfWorksRow) bool {
			return id.WorkID == workID && id.Provider == provider && id.ExternalID != externalID
		})
	}, nil
}

// listedAliases are what the lists call one work ("") and its parts, by part reference.
func listedAliases(ctx context.Context, queries *librarydb.Queries, workID int64, canonical string) (work []string, parts map[string][]string, err error) {
	byID, err := queries.ListListedAliasesByID(ctx, workID)
	if err != nil {
		return nil, nil, fmt.Errorf("library: listed aliases of work %d: %w", workID, err)
	}
	byName, err := queries.ListListedAliasesByName(ctx, librarydb.ListListedAliasesByNameParams{NameKey: AliasKey(canonical), WorkID: workID})
	if err != nil {
		return nil, nil, fmt.Errorf("library: listed aliases of work %d by name: %w", workID, err)
	}
	parts = map[string][]string{}
	add := func(entity, ref, alias string) {
		switch {
		case entity == "part":
			if !slices.Contains(parts[ref], alias) {
				parts[ref] = append(parts[ref], alias)
			}
		case !slices.Contains(work, alias):
			work = append(work, alias)
		}
	}
	for _, row := range byID {
		add(row.Entity, row.PartRef, row.Alias)
	}
	for _, row := range byName {
		add(row.Entity, row.PartRef, row.Alias)
	}
	return work, parts, nil
}

// anyType marks an exported person alias: people are one across the media types.
const anyType = "any"

// exportPage bounds one read of the export.
const exportPage = 500

// Own hands every alias the library stored itself to take, a page at a time, in the shape a list gives them.
func (l ListAliases) Own(ctx context.Context, take func(ListAlias) error) error {
	queries := librarydb.New(l.store.Read())
	ids := map[int64][]librarydb.ListExternalIDsOfWorksRow{}
	identify := func(workIDs []int64) error {
		data, err := json.Marshal(workIDs)
		if err != nil {
			return err
		}
		rows, err := queries.ListExternalIDsOfWorks(ctx, string(data))
		if err != nil {
			return err
		}
		clear(ids)
		for _, row := range rows {
			ids[row.WorkID] = append(ids[row.WorkID], row)
		}
		return nil
	}
	emit := func(workID int64, entry ListAlias) error {
		if own := ids[workID]; len(own) > 0 {
			entry.Provider, entry.ExternalID = own[0].Provider, own[0].ExternalID
		}
		entry.Kind, entry.Confidence = cmp.Or(entry.Kind, "alias"), 1
		return take(entry)
	}
	for after := int64(0); ; {
		rows, err := queries.ExportWorkAliases(ctx, librarydb.ExportWorkAliasesParams{AfterID: after, Page: exportPage})
		if err != nil {
			return fmt.Errorf("library: export work aliases: %w", err)
		}
		works := make([]int64, len(rows))
		for i, row := range rows {
			works[i] = row.WorkID
		}
		if err := identify(works); err != nil {
			return fmt.Errorf("library: export work ids: %w", err)
		}
		for _, row := range rows {
			after = row.ID
			if err := emit(row.WorkID, ListAlias{MediaType: row.MediaType, Entity: "work", Name: row.CanonicalTitle, Alias: row.Title, Language: row.Language, Kind: row.Kind}); err != nil {
				return err
			}
		}
		if len(rows) < exportPage {
			break
		}
	}
	for after := int64(0); ; {
		rows, err := queries.ExportPartAliases(ctx, librarydb.ExportPartAliasesParams{AfterID: after, Page: exportPage})
		if err != nil {
			return fmt.Errorf("library: export part aliases: %w", err)
		}
		works := make([]int64, len(rows))
		for i, row := range rows {
			works[i] = row.WorkID
		}
		if err := identify(works); err != nil {
			return fmt.Errorf("library: export work ids: %w", err)
		}
		for _, row := range rows {
			after = row.ID
			if err := emit(row.WorkID, ListAlias{MediaType: row.MediaType, Entity: "part", Name: row.CanonicalTitle, PartRef: row.MediaRef, Alias: row.Title, Language: row.Language}); err != nil {
				return err
			}
		}
		if len(rows) < exportPage {
			break
		}
	}
	for afterWork, afterProvider := int64(0), ""; ; {
		rows, err := queries.ExportFieldAliases(ctx, librarydb.ExportFieldAliasesParams{Field: WorkFieldAliases, AfterWork: afterWork, AfterProvider: afterProvider, Page: exportPage})
		if err != nil {
			return fmt.Errorf("library: export alias fields: %w", err)
		}
		works := make([]int64, len(rows))
		for i, row := range rows {
			works[i] = row.WorkID
		}
		if err := identify(works); err != nil {
			return fmt.Errorf("library: export work ids: %w", err)
		}
		for _, row := range rows {
			afterWork, afterProvider = row.WorkID, row.Provider
			for _, alias := range strings.Split(row.Value.String, "\n") {
				if alias == "" || alias == row.CanonicalTitle {
					continue
				}
				if err := emit(row.WorkID, ListAlias{MediaType: row.MediaType, Entity: "work", Name: row.CanonicalTitle, Alias: alias}); err != nil {
					return err
				}
			}
		}
		if len(rows) < exportPage {
			break
		}
	}
	afterPerson, afterAlias := int64(0), ""
	for {
		rows, err := queries.ExportPersonAliases(ctx, librarydb.ExportPersonAliasesParams{AfterPerson: afterPerson, AfterAlias: afterAlias, Page: exportPage})
		if err != nil {
			return fmt.Errorf("library: export person aliases: %w", err)
		}
		for _, row := range rows {
			afterPerson, afterAlias = row.PersonID, row.Alias
			if err := take(ListAlias{MediaType: anyType, Entity: "person", Name: row.Name, Alias: row.Alias, Kind: "alias", Confidence: 1}); err != nil {
				return err
			}
		}
		if len(rows) < exportPage {
			return nil
		}
	}
}

// NamesFor are the names a list says alias stands for in a library.
func (l ListAliases) NamesFor(ctx context.Context, mediaType string, categoryID int64, alias string) ([]string, error) {
	names, err := librarydb.New(l.store.Read()).ListNamesByListedAlias(ctx, librarydb.ListNamesByListedAliasParams{
		AliasKey: AliasKey(alias), MediaType: mediaType, CategoryID: categoryID,
	})
	if err != nil {
		return nil, fmt.Errorf("library: names for an alias: %w", err)
	}
	return names, nil
}

// EachName hands over every name a work of the type goes by, in the library or on a list; one may come twice.
func (l ListAliases) EachName(ctx context.Context, mediaType string, categoryID int64, take func(string)) error {
	queries := librarydb.New(l.store.Read())
	canonical, err := queries.ListCanonicalTitlesOfType(ctx, mediaType)
	if err != nil {
		return fmt.Errorf("library: %s titles: %w", mediaType, err)
	}
	for _, title := range canonical {
		take(title)
	}
	for after := int64(0); ; {
		rows, err := queries.ListTitlePageOfType(ctx, librarydb.ListTitlePageOfTypeParams{MediaType: mediaType, AfterID: after, Page: exportPage})
		if err != nil {
			return fmt.Errorf("library: %s titles after %d: %w", mediaType, after, err)
		}
		for _, row := range rows {
			take(row.Title)
			after = row.ID
		}
		if len(rows) < exportPage {
			break
		}
	}
	for after := int64(0); ; {
		rows, err := queries.ListListedNamePage(ctx, librarydb.ListListedNamePageParams{MediaType: mediaType, CategoryID: categoryID, AfterID: after, Page: exportPage})
		if err != nil {
			return fmt.Errorf("library: listed %s names after %d: %w", mediaType, after, err)
		}
		for _, row := range rows {
			take(row.Name)
			take(row.Alias)
			after = row.ID
		}
		if len(rows) < exportPage {
			return nil
		}
	}
}

// AliasesOf are what the lists call a work of this name; none when they cannot be read, which only costs a match.
func (l ListAliases) AliasesOf(ctx context.Context, mediaType string, categoryID int64, name string) []string {
	aliases, err := librarydb.New(l.store.Read()).ListListedAliasesOfName(ctx, librarydb.ListListedAliasesOfNameParams{MediaType: mediaType, NameKey: AliasKey(name), CategoryID: categoryID})
	if err != nil {
		return nil
	}
	return aliases
}

// Standing is one work or person a list says a name stands for: its name, its id at a source, or both.
type Standing struct{ Name, Provider, ExternalID string }

// StandingFor are what the lists say a name stands for; none when they cannot be read, which only costs a match.
func (l ListAliases) StandingFor(ctx context.Context, mediaType string, categoryID int64, entity, name string) []Standing {
	key := AliasKey(name)
	if key == "" {
		return nil
	}
	rows, err := librarydb.New(l.store.Read()).ListListedStandingFor(ctx, librarydb.ListListedStandingForParams{Entity: entity, AliasKey: key, MediaType: mediaType, CategoryID: categoryID})
	if err != nil {
		return nil
	}
	out := make([]Standing, len(rows))
	for i, row := range rows {
		out[i] = Standing{Name: row.Name, Provider: row.Provider, ExternalID: row.ExternalID}
	}
	return out
}

// MergedAlias is one name of one thing with every list that brings it.
type MergedAlias struct {
	ListAlias
	ListIDs []int64
	// OwnID is the row of the entries typed here, 0 when only other lists bring it.
	OwnID int64
	// Key and FirstID are where the next page starts behind it.
	Key     string
	FirstID int64
}

// Merged reads a page of every list's names as one, by alias; search is a part of the alias or of the name.
func (l ListAliases) Merged(ctx context.Context, search, afterKey string, afterID int64, page int) ([]MergedAlias, error) {
	rows, err := librarydb.New(l.store.Read()).ListMergedAliases(ctx, librarydb.ListMergedAliasesParams{
		AfterKey: afterKey, AfterID: afterID, Search: AliasKey(search), Page: int64(page),
	})
	if err != nil {
		return nil, fmt.Errorf("library: merged aliases: %w", err)
	}
	out := make([]MergedAlias, len(rows))
	for i, row := range rows {
		out[i] = MergedAlias{Key: row.AliasKey, FirstID: row.FirstID, OwnID: row.OwnID, ListAlias: ListAlias{
			MediaType: row.MediaType, Entity: row.Entity, Name: row.Name, Provider: row.Provider, ExternalID: row.ExternalID,
			PartRef: row.PartRef, Alias: row.Alias, Language: row.Language, Kind: row.Kind,
		}}
		for _, text := range strings.Split(row.ListIds, ",") {
			if id, err := strconv.ParseInt(text, 10, 64); err == nil {
				out[i].ListIDs = append(out[i].ListIDs, id)
			}
		}
	}
	return out, nil
}

// AliasRow is one name of one thing as a person sees it, whatever the media types and ids the lists give it for.
type AliasRow struct {
	// ListAlias is the row's name; its MediaType is the first of Types.
	ListAlias
	Types   []string
	ListIDs []int64
	// OwnIDs are the entries typed here.
	OwnIDs []int64
	// Behind, Key and FirstID are where the next page starts after this row.
	Behind  int64
	Key     string
	FirstID int64
}

// Rows reads a page of every list's names, the ones typed here first, then by alias; search is a part of the alias or of
// the name. A page starts after the row whose three marks are given, or at the start with zero values.
func (l ListAliases) Rows(ctx context.Context, search string, after AliasRow, page int) ([]AliasRow, error) {
	rows, err := librarydb.New(l.store.Read()).ListAliasRows(ctx, librarydb.ListAliasRowsParams{
		Search: AliasKey(search), AfterBehind: after.Behind, AfterKey: after.Key, AfterID: after.FirstID, Page: int64(page),
	})
	if err != nil {
		return nil, fmt.Errorf("library: alias rows: %w", err)
	}
	ids := func(joined string) []int64 {
		var out []int64
		for _, text := range strings.Split(joined, ",") {
			if id, err := strconv.ParseInt(text, 10, 64); err == nil {
				out = append(out, id)
			}
		}
		return out
	}
	out := make([]AliasRow, len(rows))
	for i, row := range rows {
		types := strings.Split(row.MediaTypes, ",")
		slices.Sort(types)
		out[i] = AliasRow{Behind: row.Behind, Key: row.AliasKey, FirstID: row.FirstID, Types: types, ListIDs: ids(row.ListIds), OwnIDs: ids(row.OwnIds),
			ListAlias: ListAlias{MediaType: types[0], Entity: row.Entity, Name: row.Name, Provider: row.Provider, ExternalID: row.ExternalID,
				PartRef: row.PartRef, Alias: row.Alias, Language: row.Language, Kind: row.Kind}}
	}
	return out, nil
}

// SaveOwn adds an entry to the list typed here (id 0) or changes one; adding one that is there already changes it.
func (l ListAliases) SaveOwn(ctx context.Context, listID, id int64, entries ...ListAlias) error {
	for chunk := range slices.Chunk(entries, listAliasChunk) {
		err := l.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
			queries := librarydb.New(tx)
			for _, entry := range chunk {
				row := id
				name, alias := AliasKey(entry.Name), AliasKey(entry.Alias)
				if row == 0 {
					found, err := queries.FindListAlias(ctx, librarydb.FindListAliasParams{
						ListID: listID, AliasKey: alias, MediaType: entry.MediaType, Entity: entry.Entity, NameKey: name,
						Provider: entry.Provider, ExternalID: entry.ExternalID, PartRef: entry.PartRef,
					})
					if err != nil && !errors.Is(err, sql.ErrNoRows) {
						return err
					}
					row = found
				}
				if row == 0 {
					if err := queries.AddListAlias(ctx, librarydb.AddListAliasParams{
						ListID: listID, MediaType: entry.MediaType, Entity: entry.Entity, Name: entry.Name, NameKey: name,
						Provider: entry.Provider, ExternalID: entry.ExternalID, PartRef: entry.PartRef, Alias: entry.Alias, AliasKey: alias,
						Language: entry.Language, Kind: entry.Kind, Confidence: entry.Confidence, Rank: RankOwn,
					}); err != nil {
						return err
					}
					continue
				}
				changed, err := queries.UpdateListAlias(ctx, librarydb.UpdateListAliasParams{
					MediaType: entry.MediaType, Entity: entry.Entity, Name: entry.Name, NameKey: name, Provider: entry.Provider,
					ExternalID: entry.ExternalID, PartRef: entry.PartRef, Alias: entry.Alias, AliasKey: alias, Language: entry.Language,
					Kind: entry.Kind, Confidence: entry.Confidence, ID: row, ListID: listID,
				})
				if err != nil {
					return err
				}
				if changed == 0 {
					return sql.ErrNoRows
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("library: own aliases: %w", err)
		}
	}
	return nil
}

// DeleteOwn removes one entry typed here.
func (l ListAliases) DeleteOwn(ctx context.Context, listID, id int64) error {
	err := l.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		removed, err := librarydb.New(tx).DeleteListAlias(ctx, librarydb.DeleteListAliasParams{ID: id, ListID: listID})
		if err == nil && removed == 0 {
			return sql.ErrNoRows
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("library: remove own alias %d: %w", id, err)
	}
	return nil
}

// Count is how many names a list holds.
func (l ListAliases) Count(ctx context.Context, listID int64) (int64, error) {
	count, err := librarydb.New(l.store.Read()).CountListAliases(ctx, listID)
	if err != nil {
		return 0, fmt.Errorf("library: count aliases of list %d: %w", listID, err)
	}
	return count, nil
}
