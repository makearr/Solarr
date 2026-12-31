package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// PersonProfile is one person's own fields, as every library shows them.
type PersonProfile struct {
	ID             int64
	Name           string
	SortName       string
	Disambiguation string
	Kind           string
	Gender         string
	Country        string
	Born           string
	Died           string
	ImageURL       string
	Biography      string
	// Extras are the media type's own facts, links and further pictures of the person.
	Extras PersonExtras
	// Attributes are the provider's and the person's own, merged.
	Attributes PersonAttributes
	Monitored  bool
	AddedAt    int64
	Aliases    []string
	// IDs maps provider to the person's id there.
	IDs map[string]string
	// Genres are tagged on any of their works; a person carries none of their own (ADR-32).
	Genres []string
	// GenreTags are the same genres with the tag each is, for a link to everything carrying it.
	GenreTags []PersonGenre
	// Libraries are where the viewer finds them, by role.
	Libraries []PersonLibrary
}

// PersonGenre is a genre tagged on a person's works.
type PersonGenre struct {
	TagID int64
	Name  string
}

// PersonLibrary is a person's place in one library: a role and how many works they hold it on.
type PersonLibrary struct {
	CategoryID int64
	Role       string
	Works      int64
}

// PersonCredit is one thing a person did on one work of one library; Parts are the parts of a part-scoped role.
type PersonCredit struct {
	CategoryID int64
	Role       string
	Character  string
	Parts      []string
	DiscographyRow
}

// Get answers one person as the viewer may see them; ErrPersonNotFound when no library they may read knows of them.
func (p People) Get(ctx context.Context, id int64, visible []int64) (PersonProfile, error) {
	reader := p.store.Read()
	rule := visiblePerson("person.id", visible)
	var seen int
	if err := reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM person WHERE person.id = ? AND "+rule.sql,
		append([]any{id}, rule.args...)...).Scan(&seen); err != nil {
		return PersonProfile{}, fmt.Errorf("library: person %d: %w", id, err)
	}
	if seen == 0 {
		return PersonProfile{}, ErrPersonNotFound
	}
	queries := librarydb.New(reader)
	person, err := queries.GetPerson(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return PersonProfile{}, ErrPersonNotFound
	}
	if err != nil {
		return PersonProfile{}, fmt.Errorf("library: person %d: %w", id, err)
	}
	profile := PersonProfile{
		ID: person.ID, Name: person.Name, SortName: person.SortName, Disambiguation: person.Disambiguation.String,
		Kind: person.Kind.String, Gender: person.Gender.String, Country: person.Country.String,
		Born: person.Born.String, Died: person.Died.String, Monitored: person.Monitored == 1, AddedAt: person.AddedAt,
		ImageURL: imageFromFields(person.FieldsJson), Biography: biographyFromFields(person.FieldsJson),
		Extras: extrasFromFields(person.FieldsJson), Attributes: attributesFromFields(person.FieldsJson, person.Died.String),
	}
	if profile.Aliases, err = queries.ListAliasesForPerson(ctx, id); err != nil {
		return PersonProfile{}, fmt.Errorf("library: person %d aliases: %w", id, err)
	}
	// Listed under a style's name, the page still says what they are called.
	if person.ShownName.Valid {
		profile.Name, profile.SortName = person.ShownName.String, person.ShownName.String
		profile.Aliases = slices.DeleteFunc(profile.Aliases, func(alias string) bool { return alias == profile.Name })
		if !slices.Contains(profile.Aliases, person.Name) {
			profile.Aliases = append([]string{person.Name}, profile.Aliases...)
		}
	}
	genres, err := queries.ListGenresForPersonDiscography(ctx, id)
	if err != nil {
		return PersonProfile{}, fmt.Errorf("library: person %d genres: %w", id, err)
	}
	for _, genre := range genres {
		profile.Genres = append(profile.Genres, genre.TagName)
		profile.GenreTags = append(profile.GenreTags, PersonGenre{TagID: genre.TagID, Name: genre.TagName})
	}
	externals, err := queries.ListPersonExternalIDs(ctx, id)
	if err != nil {
		return PersonProfile{}, fmt.Errorf("library: person %d ids: %w", id, err)
	}
	profile.IDs = make(map[string]string, len(externals))
	for _, external := range externals {
		profile.IDs[external.Provider] = external.ExternalID
	}
	scope := inScope("category_id", visible)
	rows, err := reader.QueryContext(ctx,
		"SELECT category_id, role, works FROM person_library WHERE person_id = ? AND role <> '' AND "+scope.sql+
			" ORDER BY category_id, works DESC, role", append([]any{id}, scope.args...)...)
	if err != nil {
		return PersonProfile{}, fmt.Errorf("library: person %d libraries: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var place PersonLibrary
		if err := rows.Scan(&place.CategoryID, &place.Role, &place.Works); err != nil {
			return PersonProfile{}, fmt.Errorf("library: person %d libraries: %w", id, err)
		}
		profile.Libraries = append(profile.Libraries, place)
	}
	return profile, rows.Err()
}

// CreditCursor is a position in a person's or organisation's credits: the sort key of the last group a page ended on.
// An organisation's credits have no Character and sort the year newest first, so SortYear holds the negated year there.
type CreditCursor struct {
	CategoryID int64
	Role       string
	SortYear   int64
	SortTitle  string
	WorkID     int64
	Character  string
}

func (c CreditCursor) arguments(width int) []any {
	all := []any{c.CategoryID, c.Role, c.SortYear, c.SortTitle, c.WorkID, c.Character}
	return all[:width]
}

// creditKeys reads the sort keys of one page of credit groups after a cursor, newest to oldest as the columns say, and the
// cursor to continue from (nil on the last page). from is the FROM and WHERE of the groups, args its arguments.
func creditKeys(ctx context.Context, reader *sql.DB, columns []string, from string, args []any, after *CreditCursor, limit int) ([]CreditCursor, *CreditCursor, error) {
	list := strings.Join(columns, ", ")
	query := from
	if after != nil {
		query += " AND (" + list + ") > (" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ")"
		args = append(slices.Clone(args), after.arguments(len(columns))...)
	}
	rows, err := reader.QueryContext(ctx, "SELECT DISTINCT "+list+" "+query+" ORDER BY "+list+" LIMIT ?", append(slices.Clone(args), limit+1)...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []CreditCursor
	for rows.Next() {
		var key CreditCursor
		destinations := []any{&key.CategoryID, &key.Role, &key.SortYear, &key.SortTitle, &key.WorkID, &key.Character}[:len(columns)]
		if err := rows.Scan(destinations...); err != nil {
			return nil, nil, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(keys) > limit {
		keys = keys[:limit]
		next := keys[limit-1]
		return keys, &next, nil
	}
	return keys, nil, nil
}

// CreditsPage answers up to limit of what a person did in the libraries the viewer may read, from the cursor on: by
// library, role, then oldest work first. The cursor to continue from is nil on the last page.
func (p People) CreditsPage(ctx context.Context, id int64, visible []int64, after *CreditCursor, limit int) ([]PersonCredit, *CreditCursor, error) {
	scope := inScope("d.category_id", visible)
	columns := []string{"d.category_id", "c.role", "COALESCE(work.year, 0)", "work.sort_title", "work.id", "c.character"}
	from := `FROM credit c JOIN work ON work.id = c.work_id JOIN desired_item d ON d.work_id = c.work_id AND ` + scope.sql + ` WHERE c.person_id = ?`
	args := append(slices.Clone(scope.args), id)
	keys, next, err := creditKeys(ctx, p.store.Read(), columns, from, args, after, limit)
	if err != nil {
		return nil, nil, fmt.Errorf("library: person %d credit page: %w", id, err)
	}
	if len(keys) == 0 {
		return nil, nil, nil
	}
	first, last := keys[0], keys[len(keys)-1]
	list := strings.Join(columns, ", ")
	query := `SELECT DISTINCT d.category_id, c.role, c.character, COALESCE(pt.media_ref, ''), COALESCE(pt.sort_key, ''),
       ` + workColumns + `, work.subtype,
       ` + workStateColumn + `,
       CAST(EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id WHERE wf.work_id = work.id AND lp.missing_since IS NULL) AS INTEGER) AS on_disk_count,
       ` + discographyStatusColumns + `,
       ` + unverifiedColumn + ` AS unverified,
       ` + catalogueOnlyColumn + ` AS catalogue_only,
       ` + secondaryTypesColumn + ` AS secondary_types,
       ` + composerColumns + `
FROM credit c
JOIN work ON work.id = c.work_id
JOIN desired_item d ON d.work_id = c.work_id AND ` + scope.sql + `
LEFT JOIN work_part pt ON pt.id = c.part_id AND c.part_id != 0
WHERE c.person_id = ? AND (` + list + `) >= (?,?,?,?,?,?) AND (` + list + `) <= (?,?,?,?,?,?)
ORDER BY ` + list + `, COALESCE(pt.sort_key, '')`
	arguments := append(append(slices.Clone(scope.args), id), first.arguments(6)...)
	arguments = append(arguments, last.arguments(6)...)
	rows, err := p.store.Read().QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, nil, fmt.Errorf("library: person %d credits: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	var credits []PersonCredit
	for rows.Next() {
		var credit PersonCredit
		var part, sortKey string
		row := &credit.DiscographyRow
		if err := rows.Scan(&credit.CategoryID, &credit.Role, &credit.Character, &part, &sortKey,
			&row.ID, &row.MediaType, &row.CanonicalTitle, &row.SortTitle, &row.OriginalLanguage, &row.Year, &row.RuntimeMs,
			&row.AddedAt, &row.UpdatedAt, &row.AddedBy, &row.Subtype, &row.WantedState, &row.OnDiskCount,
			&row.PresentCount, &row.RequiredCount, &row.AvailableFrom, &row.Downloading, &row.Elsewhere, &row.Unverified, &row.CatalogueOnly, &row.SecondaryTypes, &row.Composer, &row.ComposerSort); err != nil {
			return nil, nil, fmt.Errorf("library: scan person %d credit: %w", id, err)
		}
		last := len(credits) - 1
		if last >= 0 && credits[last].CategoryID == credit.CategoryID && credits[last].ID == credit.ID &&
			credits[last].Role == credit.Role && credits[last].Character == credit.Character {
			if part != "" {
				credits[last].Parts = append(credits[last].Parts, part)
			}
			continue
		}
		if part != "" {
			credit.Parts = []string{part}
		}
		credits = append(credits, credit)
	}
	return credits, next, rows.Err()
}

// workImage is one picture a provider holds for a work, as the "images" field stores them.
type workImage struct {
	Kind string `json:"kind"`
	URL  string `json:"url"`
}

// Posters answers each work's poster from its stored provider pictures, the user's own choice first; a work with
// none is left out.
func (w Works) Posters(ctx context.Context, workIDs []int64) (map[int64]string, error) {
	posters := make(map[int64]string, len(workIDs))
	reader := librarydb.New(w.store.Read())
	for chunk := range slices.Chunk(unique(workIDs), pendingChunk) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return nil, fmt.Errorf("library: poster ids: %w", err)
		}
		fields, err := reader.ListWorkFieldsOf(ctx, string(raw))
		if err != nil {
			return nil, fmt.Errorf("library: pictures of %d works: %w", len(chunk), err)
		}
		byWork := map[int64][]librarydb.WorkField{}
		for _, field := range fields {
			byWork[field.WorkID] = append(byWork[field.WorkID], field)
		}
		for id, own := range byWork {
			if poster, ok := picturesOf(own)["poster"]; ok {
				posters[id] = poster
			}
		}
	}
	return posters, nil
}

// Pictures answers a work's stored provider pictures, the first of each kind (poster, fanart, logo).
func (w Works) Pictures(ctx context.Context, workID int64) (map[string]string, error) {
	fields, err := librarydb.New(w.store.Read()).ListWorkFields(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("library: pictures of work %d: %w", workID, err)
	}
	return picturesOf(fields), nil
}

// picturesOf reads the first picture of each kind from a work's merged "images" field.
func picturesOf(fields []librarydb.WorkField) map[string]string {
	pictures := map[string]string{}
	var images []workImage
	if raw := mergeFields(fields)["images"]; raw == "" || json.Unmarshal([]byte(raw), &images) != nil {
		return pictures // A work with no pictures, or unreadable ones, shows none.
	}
	for _, image := range images {
		if _, have := pictures[image.Kind]; !have && image.URL != "" {
			pictures[image.Kind] = image.URL
		}
	}
	return pictures
}

// RatingAges answers the youngest age each work's certification admits; a work with no understood rating is absent.
func (w Works) RatingAges(ctx context.Context, workIDs []int64) (map[int64]int64, error) {
	ids := unique(workIDs)
	ages := make(map[int64]int64, len(ids))
	if len(ids) == 0 {
		return ages, nil
	}
	fragment, arguments, _ := membershipFragment(
		"SELECT work_id, MAX(age) FROM work_certification WHERE age >= 0 AND work_id IN (%s) GROUP BY work_id", ids)
	rows, err := w.store.Read().QueryContext(ctx, fragment, arguments...)
	if err != nil {
		return nil, fmt.Errorf("library: ratings of %d works: %w", len(ids), err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	for rows.Next() {
		var id, age int64
		if err := rows.Scan(&id, &age); err != nil {
			return nil, fmt.Errorf("library: scan a work's rating: %w", err)
		}
		ages[id] = age
	}
	return ages, rows.Err()
}

// Credits answers every credit of a person in the libraries the viewer may read, for the callers that need them all
// (the page of a person reads CreditsPage); it reads them a page at a time.
func (p People) Credits(ctx context.Context, id int64, visible []int64) ([]PersonCredit, error) {
	var all []PersonCredit
	var after *CreditCursor
	for {
		page, next, err := p.CreditsPage(ctx, id, visible, after, 500)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if next == nil {
			return all, nil
		}
		after = next
	}
}
