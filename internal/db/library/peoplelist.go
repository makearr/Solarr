package library

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/listfilter"
)

// PersonFields are the fields a custom filter of a people list may name, role among the given ones.
func PersonFields(roles []string) map[string]listfilter.Field {
	return map[string]listfilter.Field{
		"name":         {Kind: listfilter.Text},
		"country":      {Kind: listfilter.Text},
		"gender":       {Kind: listfilter.Text},
		"nationality":  {Kind: listfilter.Text},
		"height":       {Kind: listfilter.Number},
		"weight":       {Kind: listfilter.Number},
		"measurements": {Kind: listfilter.Text},
		"hair_colour":  {Kind: listfilter.Text},
		"ethnicity":    {Kind: listfilter.Text},
		"status":       {Kind: listfilter.Enum, Choices: PersonStatuses},
		"tattoos":      {Kind: listfilter.Text},
		"piercings":    {Kind: listfilter.Text},
		"monitored":    {Kind: listfilter.Bool},
		"path":         {Kind: listfilter.Text},
		"size_mb":      {Kind: listfilter.Number},
		"photo":        {Kind: listfilter.Bool},
		"works":        {Kind: listfilter.Number},
		"wanted":       {Kind: listfilter.Number},
		"complete":     {Kind: listfilter.Number},
		"role":         {Kind: listfilter.Enum, Choices: roles},
	}
}

// People sort keys.
const (
	PeopleByName   = "name"
	PeopleByWorks  = "works"
	PeopleByLatest = "latest"
	PeopleByAdded  = "added"
)

// PeopleFilter is what the one people list narrows on, for every media type and for all libraries at once.
type PeopleFilter struct {
	// Visible are the libraries the viewer may read; nil is everyone, for a caller with no viewer.
	Visible []int64
	// Category narrows to one library; 0 is every visible one.
	Category int64
	// Roles narrow to people credited in any of them; empty is any role.
	Roles     []string
	Monitored *bool
	// FavoriteUserID narrows to the people this user hearted; 0 is everyone.
	FavoriteUserID int64
	// NameContains narrows to people whose name contains it, any case.
	NameContains string
	Where        []listfilter.Condition
	// RootPaths are the root folders' paths by id, which a "path" condition is read against.
	RootPaths map[int64]string
	// Status keeps the people with a work in the scope that shows this status or preset (the work list's own), so an
	// artist is "missing items" when one of their albums is; Now is the instant "not yet released" is read at.
	Status string
	Now    int64
	Sort   string
	Desc   bool
}

// PeopleCursor is a position in the list: the sort value (the name, or a number) and the id that breaks ties.
type PeopleCursor struct {
	Name  string
	Value int64
	ID    int64
	// Set is false for the first page.
	Set bool
}

// PersonEntry is one person of the list with what they did in the libraries it covers.
type PersonEntry struct {
	ID             int64
	Name           string
	SortName       string
	Disambiguation string
	Kind           string
	Country        string
	Born           string
	Died           string
	ImageURL       string
	Monitored      bool
	AddedAt        int64
	Roles          []string
	Works          int64
	Latest         int64
	// Character is the first part they played there, for a card's subtitle.
	Character string
	// Wanted and Complete count their monitored works there and the complete ones; Downloading is one in flight.
	Wanted      int64
	Complete    int64
	Downloading bool
	// NoArtwork says no picture is cached for them, so a grid need not ask for one.
	NoArtwork bool
}

// sqlPart is a fragment of SQL with its positional arguments.
type sqlPart struct {
	sql  string
	args []any
}

// peopleScope is the libraries a people list covers: the visible ones, narrowed to one when asked; nil is every one.
func peopleScope(filter PeopleFilter) []int64 {
	if filter.Category == 0 {
		return filter.Visible
	}
	if filter.Visible != nil && !slices.Contains(filter.Visible, filter.Category) {
		return []int64{}
	}
	return []int64{filter.Category}
}

// inScope renders "column IN (scope)", nothing for every library, and a false condition for none.
func inScope(column string, scope []int64) sqlPart {
	fragment, arguments, applies := membershipFragment(column+" IN (%s)", scope)
	if !applies {
		return sqlPart{sql: "1 = 1"}
	}
	return sqlPart{sql: fragment, args: arguments}
}

func placeholders(values []string) (string, []any) {
	arguments := make([]any, len(values))
	for i, value := range values {
		arguments[i] = value
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(values)), ","), arguments
}

// rollupRoles narrows person_library rows to the asked roles, or to the any-role row.
func rollupRoles(alias string, roles []string) sqlPart {
	if len(roles) == 0 {
		return sqlPart{sql: alias + ".role = ''"}
	}
	marks, arguments := placeholders(roles)
	return sqlPart{sql: alias + ".role IN (" + marks + ")", args: arguments}
}

// A person is listed and sorted under the name a style shows, else their own; shownSort is the index's expression.
const (
	shownName       = "COALESCE(p.shown_name, p.name)"
	shownSortColumn = "COALESCE(p.shown_name, p.sort_name)"
	shownSort       = shownSortColumn + " COLLATE NOCASE"
)

// peopleQuery holds the expressions every part of the list is built from.
type peopleQuery struct {
	scope  []int64
	roles  []string
	member sqlPart
	works  sqlPart
	latest sqlPart
	// rootPaths is the filter's own.
	rootPaths map[int64]string
}

func newPeopleQuery(filter PeopleFilter) peopleQuery {
	scope := peopleScope(filter)
	category := inScope("pl.category_id", scope)
	roles := rollupRoles("pl", filter.Roles)
	member := sqlPart{
		sql:  "EXISTS (SELECT 1 FROM person_library pl WHERE pl.person_id = p.id AND " + roles.sql + " AND " + category.sql + ")",
		args: append(slices.Clone(roles.args), category.args...),
	}
	// Someone followed into a library belongs there before any work credits them.
	followed := inScope("s.category_id", scope)
	member.sql = "(" + member.sql + " OR (p.monitored = 1 AND EXISTS (SELECT 1 FROM subscription s WHERE s.subject_type = 'person'" +
		" AND s.subject_id = p.id AND s.enabled = 1 AND " + followed.sql + ")))"
	member.args = append(member.args, followed.args...)
	rows := " FROM person_library pl WHERE pl.person_id = p.id AND " + roles.sql + " AND " + category.sql
	rowArgs := append(slices.Clone(roles.args), category.args...)
	query := peopleQuery{
		rootPaths: filter.RootPaths,
		scope:     scope, roles: filter.Roles, member: member,
		works:  sqlPart{sql: "CAST(COALESCE((SELECT SUM(pl.works)" + rows + "), 0) AS INTEGER)", args: rowArgs},
		latest: sqlPart{sql: "CAST(COALESCE((SELECT MAX(pl.latest)" + rows + "), 0) AS INTEGER)", args: rowArgs},
	}
	if len(filter.Roles) > 1 {
		// A person in two of the asked roles on one work counts it once.
		marks, roleArgs := placeholders(filter.Roles)
		wanted := inScope("d.category_id", scope)
		query.works = sqlPart{
			sql: "CAST((SELECT COUNT(DISTINCT c.work_id) FROM credit c WHERE c.person_id = p.id AND c.role IN (" + marks + ")" +
				" AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = c.work_id AND " + wanted.sql + ")) AS INTEGER)",
			args: append(roleArgs, wanted.args...),
		}
	}
	return query
}

// ledWorks opens the works a person leads that are wanted in a library the viewer sees; a scope condition closes it.
const ledWorks = "SELECT lw.id FROM work lw JOIN desired_item di ON di.work_id = lw.id WHERE lw.lead_person_id = p.id AND "

// coverage counts the person's wanted works in scope and the complete ones, from their monitored items: a set, or a whole-work single (a film, a scene).
func (q peopleQuery) coverage(complete bool) sqlPart {
	scope := inScope("di.category_id", q.scope)
	state := ""
	if complete {
		state = " AND di.state IN ('COMPLETE', 'UPGRADABLE')"
	}
	return sqlPart{
		sql: "CAST((SELECT COUNT(DISTINCT di.work_id) FROM credit c JOIN desired_item di ON di.work_id = c.work_id AND di.monitored = 1" +
			" AND (di.satisfaction_kind = 'SET' OR di.media_ref = '') AND " + scope.sql + " WHERE c.person_id = p.id" + state + ") AS INTEGER)",
		args: scope.args,
	}
}

func (q peopleQuery) inScopeCredit(alias string) sqlPart {
	scope := inScope("d.category_id", q.scope)
	return sqlPart{sql: "EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = " + alias + ".work_id AND " + scope.sql + ")", args: scope.args}
}

// attributeOfField is the stored attribute behind a filter field; only these names ever enter the SQL text.
var attributeOfField = map[string]string{
	"height": "height_cm", "weight": "weight_kg", "measurements": "measurements", "ethnicity": "ethnicity",
	"tattoos": "tattoos", "piercings": "piercings", "hair_colour": "hair_color",
}

// condition is one custom-filter condition as a predicate over the person p.
func (q peopleQuery) condition(condition listfilter.Condition) sqlPart {
	switch condition.Field {
	case "name":
		fragment, arguments := condition.SQL(listfilter.Text, shownName)
		return sqlPart{fragment, arguments}
	case "country":
		fragment, arguments := condition.SQL(listfilter.Text, "COALESCE(p.country, '')")
		return sqlPart{fragment, arguments}
	case "gender":
		fragment, arguments := condition.SQL(listfilter.Text, "COALESCE(p.gender, '')")
		return sqlPart{fragment, arguments}
	case "height", "weight":
		fragment, arguments := condition.SQL(listfilter.Number, "COALESCE("+personAttribute(attributeOfField[condition.Field])+", 0)")
		return sqlPart{fragment, arguments}
	case "nationality":
		fragment, arguments := condition.SQL(listfilter.Text, "COALESCE("+personAttribute("nationality")+", p.country, '')")
		return sqlPart{fragment, arguments}
	case "measurements", "ethnicity", "tattoos", "piercings", "hair_colour":
		fragment, arguments := condition.SQL(listfilter.Text, "COALESCE("+personAttribute(attributeOfField[condition.Field])+", '')")
		return sqlPart{fragment, arguments}
	case "status":
		fragment, arguments := condition.SQL(listfilter.Enum, "COALESCE("+personAttribute("status")+", CASE WHEN COALESCE(p.died, '') <> '' THEN 'deceased' ELSE 'active' END)")
		return sqlPart{fragment, arguments}
	case "path":
		// Theirs are the works they lead, an artist's albums, not every work that credits them.
		scope := inScope("di.category_id", q.scope)
		fragment, arguments := pathCondition(condition, q.rootPaths, "pf.work_id IN ("+ledWorks+scope.sql+")", scope.args...)
		return sqlPart{fragment, arguments}
	case "size_mb":
		scope := inScope("di.category_id", q.scope)
		fragment, arguments := condition.SQL(listfilter.Number, "CAST(COALESCE((SELECT SUM(mo.size_bytes) FROM work_file wf"+
			" JOIN media_object mo ON mo.id = wf.media_object_id WHERE wf.work_id IN ("+ledWorks+scope.sql+
			")), 0) AS INTEGER) / 1048576.0")
		return sqlPart{fragment, append(slices.Clone(scope.args), arguments...)}
	case "monitored":
		fragment, arguments := condition.SQL(listfilter.Bool, "p.monitored = 1")
		return sqlPart{fragment, arguments}
	case "photo":
		fragment, arguments := condition.SQL(listfilter.Bool,
			"(COALESCE(json_extract(p.fields_json, '$.image_url'), '') <> '' OR EXISTS (SELECT 1 FROM artwork a WHERE a.subject_type = 'person' AND a.subject_id = p.id AND a.cache_key <> ''))")
		return sqlPart{fragment, arguments}
	case "works", "wanted", "complete":
		expression := q.works
		if condition.Field != "works" {
			expression = q.coverage(condition.Field == "complete")
		}
		fragment, arguments := condition.SQL(listfilter.Number, expression.sql)
		return sqlPart{fragment, append(slices.Clone(expression.args), arguments...)}
	default:
		scope := inScope("pl.category_id", q.scope)
		holds := "EXISTS (SELECT 1 FROM person_library pl WHERE pl.person_id = p.id AND pl.role = ? AND " + scope.sql + ")"
		if condition.Op == "is_not" {
			holds = "NOT " + holds
		}
		return sqlPart{holds, append([]any{condition.Value}, scope.args...)}
	}
}

// composePeople assembles one page: driven by person's own sort-name index, each row checked against the rollup.
func composePeople(filter PeopleFilter, after PeopleCursor, pageSize int) (string, []any) {
	query := newPeopleQuery(filter)
	var predicates store.Predicates
	scoped := filter.Visible != nil || filter.Category != 0 || len(filter.Roles) > 0
	aggregated := scoped && len(filter.Roles) <= 1 && (filter.Sort == PeopleByWorks || filter.Sort == PeopleByLatest)
	predicates.AddIf(scoped && !aggregated, query.member.sql, query.member.args...)
	if filter.Monitored != nil {
		predicates.Add("p.monitored = ?", boolToInt(*filter.Monitored))
	}
	predicates.AddIf(filter.FavoriteUserID != 0, favoriteSQL(FavoritePerson, "p.id"), filter.FavoriteUserID)
	if filter.NameContains != "" {
		like := containsPattern(filter.NameContains)
		predicates.Add("(LOWER(p.name) LIKE ? ESCAPE '\\' OR LOWER(p.sort_name) LIKE ? ESCAPE '\\' OR EXISTS "+
			"(SELECT 1 FROM person_alias pa WHERE pa.person_id = p.id AND LOWER(pa.alias) LIKE ? ESCAPE '\\'))", like, like, like)
	}
	if fragment, arguments, ok := statusPredicate(filter.Status, filter.Now); ok {
		scope := inScope("d.category_id", query.scope)
		marks, roleArgs := placeholders(filter.Roles)
		roleClause, roleArguments := "", []any(nil)
		if len(filter.Roles) > 0 {
			roleClause, roleArguments = " AND sc.role IN ("+marks+")", roleArgs
		}
		predicates.Add("EXISTS (SELECT 1 FROM credit sc JOIN work ON work.id = sc.work_id WHERE sc.person_id = p.id"+roleClause+
			" AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = sc.work_id AND "+scope.sql+") AND "+fragment+")",
			append(append(roleArguments, scope.args...), arguments...)...)
	}
	for _, condition := range filter.Where {
		part := query.condition(condition)
		predicates.Add(part.sql, part.args...)
	}

	direction, compare := "", ">"
	if filter.Desc {
		direction, compare = " DESC", "<"
	}
	var key sqlPart
	source, sourceArgs := "person p", []any(nil)
	switch filter.Sort {
	case PeopleByWorks:
		key = query.works
	case PeopleByLatest:
		key = query.latest
	case PeopleByAdded:
		key = sqlPart{sql: "p.added_at"}
	default:
		key = sqlPart{sql: shownSort}
	}
	if aggregated {
		source, sourceArgs = query.rolledUp()
		key = sqlPart{sql: "a.works"}
		if filter.Sort == PeopleByLatest {
			key = sqlPart{sql: "a.latest"}
		}
	}
	order := key.sql + direction + ", p.id" + direction
	if after.Set {
		var value any = after.Value
		if key.sql == shownSort {
			value = after.Name
		}
		predicates.Add("("+key.sql+" "+compare+" ? OR ("+key.sql+" = ? AND p.id "+compare+" ?))",
			append(append(append(append(slices.Clone(key.args), value), key.args...), value), after.ID)...)
	}

	roleScope := inScope("pl.category_id", query.scope)
	character := query.inScopeCredit("c")
	wanted, complete := query.coverage(false), query.coverage(true)
	downloadScope := inScope("di.category_id", query.scope)
	columns := []sqlPart{
		{sql: "p.id, " + shownName + ", " + shownSortColumn + ", COALESCE(p.disambiguation, ''), COALESCE(p.kind, ''), COALESCE(p.country, ''), " +
			"COALESCE(p.born, ''), COALESCE(p.died, ''), COALESCE(json_extract(p.fields_json, '$.image_url'), ''), p.monitored, p.added_at"},
		{sql: "COALESCE((SELECT GROUP_CONCAT(DISTINCT pl.role) FROM person_library pl WHERE pl.person_id = p.id AND pl.role <> '' AND " +
			roleScope.sql + "), '')", args: roleScope.args},
		query.works,
		query.latest,
		{sql: "COALESCE((SELECT c.character FROM credit c WHERE c.person_id = p.id AND c.character <> '' AND " + character.sql +
			" ORDER BY c.ord LIMIT 1), '')", args: character.args},
		wanted,
		complete,
		{sql: "EXISTS (SELECT 1 FROM credit c JOIN desired_item di ON di.work_id = c.work_id AND " + downloadScope.sql +
			" JOIN acquisition a ON a.desired_item_id = di.id WHERE c.person_id = p.id" +
			" AND a.state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED'))", args: downloadScope.args},
		{sql: "NOT EXISTS (SELECT 1 FROM artwork aw WHERE aw.subject_type = 'person' AND aw.subject_id = p.id AND aw.cache_key <> '')"},
	}
	var selectList []string
	var arguments []any
	for _, column := range columns {
		selectList = append(selectList, column.sql)
		arguments = append(arguments, column.args...)
	}
	// The page is chosen first by id alone: left in one query, SQLite computes every column (coverage, downloads) for each
	// person before sorting, which took seconds on a library of tens of thousands. CROSS JOIN keeps the page's order without a second sort.
	sql := "SELECT " + strings.Join(selectList, ",\n       ") + "\nFROM (SELECT p.id FROM " + source + predicates.Where() +
		" ORDER BY " + order + " LIMIT ?) page CROSS JOIN person p ON p.id = page.id"
	return sql, append(append(arguments, sourceArgs...), predicates.Args(append(slices.Clone(key.args), pageSize)...)...)
}

// rolledUp is the list's members with their works and latest summed once from person_library, so a sort by either reads
// the rollup rows of the scope instead of looking each of tens of thousands of people up; followed people without a row there rank last.
func (q peopleQuery) rolledUp() (string, []any) {
	roles := rollupRoles("pl", q.roles)
	category := inScope("pl.category_id", q.scope)
	followed := inScope("s.category_id", q.scope)
	source := "(SELECT pl.person_id AS id, CAST(SUM(pl.works) AS INTEGER) AS works, CAST(COALESCE(MAX(pl.latest), 0) AS INTEGER) AS latest" +
		" FROM person_library pl WHERE " + roles.sql + " AND " + category.sql + " GROUP BY pl.person_id" +
		" UNION ALL SELECT DISTINCT s.subject_id, 0, 0 FROM subscription s WHERE s.subject_type = 'person' AND s.enabled = 1 AND " + followed.sql +
		" AND EXISTS (SELECT 1 FROM person m WHERE m.id = s.subject_id AND m.monitored = 1)" +
		" AND NOT EXISTS (SELECT 1 FROM person_library pl WHERE pl.person_id = s.subject_id AND " + roles.sql + " AND " + category.sql + ")" +
		") a CROSS JOIN person p ON p.id = a.id"
	var arguments []any
	arguments = append(arguments, roles.args...)
	arguments = append(arguments, category.args...)
	arguments = append(arguments, followed.args...)
	arguments = append(arguments, roles.args...)
	return source, append(arguments, category.args...)
}

// List answers one page of people: of one library, or of every library the viewer may see.
func (p People) List(ctx context.Context, filter PeopleFilter, after PeopleCursor, pageSize int) ([]PersonEntry, error) {
	query, arguments := composePeople(filter, after, pageSize)
	rows, err := p.store.Read().QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("library: list people: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var people []PersonEntry
	for rows.Next() {
		var entry PersonEntry
		var monitored int64
		var roles string
		if err := rows.Scan(&entry.ID, &entry.Name, &entry.SortName, &entry.Disambiguation, &entry.Kind, &entry.Country, &entry.Born, &entry.Died, &entry.ImageURL, &monitored, &entry.AddedAt,
			&roles, &entry.Works, &entry.Latest, &entry.Character, &entry.Wanted, &entry.Complete, &entry.Downloading, &entry.NoArtwork); err != nil {
			return nil, fmt.Errorf("library: scan person: %w", err)
		}
		entry.Monitored = monitored == 1
		if roles != "" {
			entry.Roles = strings.Split(roles, ",")
			slices.Sort(entry.Roles)
		}
		people = append(people, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: list people: %w", err)
	}
	return people, nil
}

// ExplainList answers SQLite's plan for the query List would run, so a test can assert it reaches an index.
func (p People) ExplainList(ctx context.Context, filter PeopleFilter, after PeopleCursor, pageSize int) (string, error) {
	query, arguments := composePeople(filter, after, pageSize)
	return p.store.ExplainQueryPlan(ctx, query, arguments...)
}

// visiblePerson is the rule a person exists by for a viewer: a library they may read credits or follows them.
func visiblePerson(personIDExpr string, visible []int64) sqlPart {
	if visible == nil {
		return sqlPart{sql: "1 = 1"}
	}
	member := inScope("pl.category_id", visible)
	followed := inScope("s.category_id", visible)
	return sqlPart{
		sql: "(EXISTS (SELECT 1 FROM person_library pl WHERE pl.person_id = " + personIDExpr + " AND " + member.sql + ")" +
			" OR EXISTS (SELECT 1 FROM subscription s WHERE s.subject_type = 'person' AND s.subject_id = " + personIDExpr +
			" AND s.enabled = 1 AND " + followed.sql + "))",
		args: append(slices.Clone(member.args), followed.args...),
	}
}

// personAttribute is the SQL for one attribute of a person: what they set by hand, else what the provider says; NULL when neither.
func personAttribute(key string) string {
	return "COALESCE(NULLIF(json_extract(p.fields_json, '$.attributes_hand." + key + "'), ''), NULLIF(json_extract(p.fields_json, '$.attributes." + key + "'), ''))"
}
