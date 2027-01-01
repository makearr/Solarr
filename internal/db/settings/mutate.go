package settings

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// Reference is one kind of thing holding on to an entity, and how many there are (§6).
type Reference struct {
	Kind  string
	Count int64
}

// InUseError reports a refused deletion and everything that caused it.
type InUseError struct {
	Entity string
	ID     int64
	// Name is what the user calls the entity; the message shows it instead of the internal id when set.
	Name       string
	References []Reference
	// Hint says what to do instead, when there is something.
	Hint string
}

func (e *InUseError) Error() string {
	parts := make([]string, 0, len(e.References))
	for _, reference := range e.References {
		parts = append(parts, fmt.Sprintf("%d %s", reference.Count, reference.Kind))
	}
	subject := strconv.FormatInt(e.ID, 10)
	if e.Name != "" {
		subject = strconv.Quote(e.Name)
	}
	message := fmt.Sprintf("settings: %s %s is still referenced by %s", e.Entity, subject, strings.Join(parts, " and "))
	if e.Hint != "" {
		message += "; " + e.Hint
	}
	return message
}

func (e *InUseError) Unwrap() error { return ErrInUse }

// CreateCategory adds a category and grants every administrator manage on it (ADR-27).
func (c *Cache) CreateCategory(ctx context.Context, mediaType, name string, priorityRank int64) (Category, error) {
	return c.createCategory(ctx, mediaType, name, "", priorityRank, 0)
}

// createCategory adds a library, or with libraryID a further media type of that one, which takes its access instead of the new-library grants.
func (c *Cache) createCategory(ctx context.Context, mediaType, name, kind string, priorityRank, libraryID int64) (Category, error) {
	if problems := validateCategory(mediaType, name, priorityRank); len(problems) > 0 {
		return Category{}, problems
	}
	snapshot := c.Snapshot()
	// Checked here because the UNIQUE(media_type, name, kind) constraint's raw error maps to nothing writeError can say; the setup wizard hit it re-submitting an existing category.
	for _, existing := range snapshot.Categories() {
		if existing.MediaType == mediaType && existing.Name == name && existing.Kind == kind {
			return Category{}, config.Problems{{
				Path: "name", Value: name,
				Expectation: fmt.Sprintf("a name not already used by another %s category", mediaType),
			}}
		}
	}
	grants := snapshot.grantsForNewCategory(libraryID)

	var id int64
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		row, err := queries.CreateCategory(ctx, settingsdb.CreateCategoryParams{
			MediaType: mediaType, Name: name, PriorityRank: priorityRank, Kind: kind,
		})
		if err != nil {
			return err
		}
		id = row.ID
		if err := grantCategory(ctx, queries, id, grants); err != nil {
			return err
		}
		if libraryID == 0 {
			return nil
		}
		if err := queries.SetCategoryLibrary(ctx, settingsdb.SetCategoryLibraryParams{LibraryID: sql.NullInt64{Int64: libraryID, Valid: true}, ID: id}); err != nil {
			return err
		}
		return syncLibraryMembers(ctx, queries, snapshot, libraryID, []int64{id})
	})
	if err != nil {
		return Category{}, fmt.Errorf("settings: create category %q: %w", name, err)
	}
	created, _ := c.Snapshot().Category(id)
	return created, nil
}

func grantCategory(ctx context.Context, queries *settingsdb.Queries, id int64, grants map[int64]Permission) error {
	for userID, permission := range grants {
		if err := queries.SetCategoryAccess(ctx, settingsdb.SetCategoryAccessParams{
			UserID: userID, CategoryID: id, Permission: string(permission),
		}); err != nil {
			return err
		}
	}
	return nil
}

// UpdateCategory renames, re-ranks and sets default profiles and monitor policy in one write, because a handler writing each then reading its request-frozen Access back would see stale values; media_type never changes; nil profile ids clear the default.
func (c *Cache) UpdateCategory(
	ctx context.Context, id int64, name string, priorityRank int64,
	qualityProfileID, languageProfileID *int64, monitorDiscovered string,
) (Category, error) {
	snapshot := c.Snapshot()
	existing, found := snapshot.Category(id)
	if !found {
		return Category{}, fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	var problems config.Problems
	problems = append(problems, validateCategory(existing.MediaType, name, priorityRank)...)
	problems = append(problems, validateMonitorDiscovered(monitorDiscovered)...)
	if len(problems) > 0 {
		return Category{}, problems
	}
	if qualityProfileID != nil {
		if _, found := snapshot.QualityProfile(*qualityProfileID); !found {
			return Category{}, fmt.Errorf("%w: quality profile %d", ErrNotFound, *qualityProfileID)
		}
	}
	if languageProfileID != nil {
		if _, found := snapshot.LanguageProfile(*languageProfileID); !found {
			return Category{}, fmt.Errorf("%w: language profile %d", ErrNotFound, *languageProfileID)
		}
	}
	for _, other := range snapshot.Categories() {
		if other.ID != id && other.MediaType == existing.MediaType && other.Name == name && other.Kind == existing.Kind {
			return Category{}, config.Problems{{
				Path: "name", Value: name,
				Expectation: fmt.Sprintf("a name not already used by another %s category", existing.MediaType),
			}}
		}
	}

	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.UpdateCategory(ctx, settingsdb.UpdateCategoryParams{
			Name: name, PriorityRank: priorityRank, ID: id,
		}); err != nil {
			return err
		}
		if existing.QualityProfilesInherited && qualityProfileID != nil && *qualityProfileID == existing.QualityProfileIDs[0] {
			qualityProfileID = nil
		}
		if existing.LanguageProfileInherited && languageProfileID != nil && *languageProfileID == *existing.LanguageProfileID {
			languageProfileID = nil
		}
		if err := storeQualityList(ctx, queries, id, withFirst(ownQualityProfileIDs(existing), qualityProfileID),
			existing.QualityCutoffID); err != nil {
			return err
		}
		if err := storeLanguageProfile(ctx, queries, id, languageProfileID); err != nil {
			return err
		}
		return putLibrarySetting(ctx, queries, id, MonitorDiscoveredKey.def.Key, monitorDiscovered)
	})
	if err != nil {
		return Category{}, fmt.Errorf("settings: update category %d: %w", id, err)
	}
	updated, ok := c.Snapshot().Category(id)
	if !ok {
		return Category{}, fmt.Errorf("settings: category %d vanished after update", id)
	}
	return updated, nil
}

// SetCategoryMonitorDiscovered sets what a scan does with an album it finds on
// disk that nobody asked for (section 19.6, todo 4.4) -- chosen per category,
// not globally, so the live and test libraries can differ.
func (c *Cache) SetCategoryMonitorDiscovered(ctx context.Context, id int64, policy string) error {
	if _, found := c.Snapshot().Category(id); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	if problems := validateMonitorDiscovered(policy); len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return putLibrarySetting(ctx, queries, id, MonitorDiscoveredKey.def.Key, policy)
	})
}

// CategorySearch is a library's part in the automatic searches: its weight in the total budget and how that part splits.
type CategorySearch struct {
	Share int64
	Split SearchSplit
	// UseDefault follows the general split (and the general old-missing switch) instead of Split.
	UseDefault bool
}

// EffectiveSplit is the split a library's part of the budget goes by: the general one, or its own.
func (c Category) EffectiveSplit(general SearchSplit) SearchSplit {
	if c.SearchSplitDefault {
		return general
	}
	return c.SearchSplit
}

// SetCategorySearch sets a library's share of the search budget and its own split, each 0 (none) to 100.
func (c *Cache) SetCategorySearch(ctx context.Context, id int64, search CategorySearch) error {
	if _, found := c.Snapshot().Category(id); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	problems := append(searchWeightProblem("search_share", search.Share), validateSplitWeights(search.Split)...)
	if len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := putLibrarySetting(ctx, queries, id, SearchShareKey.def.Key, search.Share); err != nil {
			return err
		}
		return queries.SetCategorySearchSplit(ctx, settingsdb.SetCategorySearchSplitParams{
			SearchSplitNew: search.Split.New, SearchSplitGap: search.Split.Gap,
			SearchSplitUpgrade: search.Split.Upgrade, SearchSplitDefault: boolToInt(search.UseDefault), ID: id,
		})
	})
}

func validateSplitWeights(split SearchSplit) config.Problems {
	return slices.Concat(searchWeightProblem("search_split_new", split.New), searchWeightProblem("search_split_gap", split.Gap), searchWeightProblem("search_split_upgrade", split.Upgrade))
}

func searchWeightProblem(path string, weight int64) config.Problems {
	if weight >= 0 && weight <= maxSearchShare {
		return nil
	}
	return config.Problems{{Path: path, Value: strconv.FormatInt(weight, 10), Expectation: "0 (none) to " + strconv.Itoa(maxSearchShare)}}
}

// SetCategorySearchShare changes only a library's weight in the search budget; its split stays as it was.
func (c *Cache) SetCategorySearchShare(ctx context.Context, id, share int64) error {
	category, found := c.Snapshot().Category(id)
	if !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	return c.SetCategorySearch(ctx, id, CategorySearch{Share: share, Split: category.SearchSplit, UseDefault: category.SearchSplitDefault})
}

// maxSearchShare bounds a library's search share; a weight, so only the ratios matter.
const maxSearchShare = 100

// SetCategoryKind records a library's kind; which kinds a media type has is its own declaration, checked by the caller.
func (c *Cache) SetCategoryKind(ctx context.Context, id int64, kind string) (Category, error) {
	before, found := c.Snapshot().Category(id)
	if !found {
		return Category{}, fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	if problems := validateKind(kind); len(problems) > 0 {
		return Category{}, problems
	}
	for _, other := range c.Snapshot().Categories() {
		if other.ID != id && other.MediaType == before.MediaType && other.Name == before.Name && other.Kind == kind {
			return Category{}, config.Problems{{Path: "kind", Value: kind, Expectation: "a kind the library's name does not already have for this media type"}}
		}
	}
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.SetCategoryKind(ctx, settingsdb.SetCategoryKindParams{Kind: kind, ID: id}); err != nil {
			return err
		}
		// A library still following its type's order keeps following it under the new kind (anime asks AniList first).
		if len(before.MetadataSources) == 0 {
			return queries.DeleteCategoryMetadataSources(ctx, id)
		}
		return nil
	})
	if err != nil {
		return Category{}, err
	}
	updated, _ := c.Snapshot().Category(id)
	return updated, nil
}

// AddLibraryType gives a library a further media type, or a further kind of one it holds (a section): a member category
// with the library's name, priority, rating limit, search share and access, its own settings otherwise (plan 10-libraries L4).
func (c *Cache) AddLibraryType(ctx context.Context, libraryID int64, mediaType, kind string) (Category, error) {
	snapshot := c.Snapshot()
	head, found := snapshot.Category(libraryID)
	if !found || head.LibraryID != 0 {
		return Category{}, fmt.Errorf("%w: library %d", ErrNotFound, libraryID)
	}
	for _, existing := range snapshot.LibraryCategories(libraryID) {
		if existing.MediaType == mediaType && existing.Kind == kind {
			return Category{}, config.Problems{{Path: "media_type", Value: mediaType, Expectation: "a media type, or a kind of one, the library does not hold yet"}}
		}
	}
	return c.createCategory(ctx, mediaType, head.Name, kind, head.PriorityRank, libraryID)
}

// OrderLibraries ranks the libraries in the order given, ten apart; a library's further media types follow its rank.
func (c *Cache) OrderLibraries(ctx context.Context, ids []int64) error {
	snapshot := c.Snapshot()
	seen := map[int64]bool{}
	for _, id := range ids {
		if _, found := snapshot.Category(id); !found || snapshot.LibraryOf(id) != id || seen[id] {
			return config.Problems{{Path: "ids", Value: strconv.FormatInt(id, 10), Expectation: "each library once"}}
		}
		seen[id] = true
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for index, id := range ids {
			if err := queries.SetCategoryRank(ctx, settingsdb.SetCategoryRankParams{PriorityRank: int64(index+1) * 10, ID: id}); err != nil {
				return err
			}
			if err := queries.SyncLibraryMembers(ctx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// SyncLibrary makes a library's members follow it again after the library itself changed.
func (c *Cache) SyncLibrary(ctx context.Context, libraryID int64) error {
	snapshot := c.Snapshot()
	var members []int64
	for _, category := range snapshot.LibraryCategories(libraryID)[1:] {
		members = append(members, category.ID)
	}
	if len(members) == 0 {
		return nil
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return syncLibraryMembers(ctx, queries, snapshot, libraryID, members)
	})
}

// syncLibraryMembers copies the library's shared settings and every account's access to it onto members.
func syncLibraryMembers(ctx context.Context, queries *settingsdb.Queries, snapshot *Snapshot, libraryID int64, members []int64) error {
	if err := queries.SyncLibraryMembers(ctx, libraryID); err != nil {
		return err
	}
	if err := queries.DeleteLibraryMemberSharedSettings(ctx, sql.NullInt64{Int64: libraryID, Valid: true}); err != nil {
		return err
	}
	if err := queries.CopyLibrarySharedSettingsToMembers(ctx, libraryID); err != nil {
		return err
	}
	for userID, granted := range snapshot.accessByUser {
		permission, found := granted[libraryID]
		if !found {
			continue
		}
		for _, member := range members {
			if err := queries.SetCategoryAccess(ctx, settingsdb.SetCategoryAccessParams{
				UserID: userID, CategoryID: member, Permission: string(permission),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRules(rules []LibraryRule) config.Problems {
	var problems config.Problems
	for i, rule := range rules {
		if len(rule.Conditions) == 0 {
			problems = append(problems, config.Problem{Path: fmt.Sprintf("rules[%d]", i), Expectation: "at least one condition"})
		}
		for j, condition := range rule.Conditions {
			path := fmt.Sprintf("rules[%d].conditions[%d]", i, j)
			switch {
			case !slices.Contains(RuleFields, condition.Field):
				problems = append(problems, config.Problem{Path: path + ".field", Value: string(condition.Field), Expectation: "genre, language, country, anilist, keyword or unmatched"})
			case condition.Field != RuleAniList && condition.Field != RuleUnmatched && strings.TrimSpace(condition.Value) == "":
				problems = append(problems, config.Problem{Path: path + ".value", Expectation: "a value"})
			}
		}
	}
	return problems
}

// SetCategoryRules stores a library's own rules for suggesting it, or with nil returns it to its kind's shipped rules.
func (c *Cache) SetCategoryRules(ctx context.Context, id int64, rules []LibraryRule) (Category, error) {
	if _, found := c.Snapshot().Category(id); !found {
		return Category{}, fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	if problems := validateRules(rules); len(problems) > 0 {
		return Category{}, problems
	}
	stored := sql.NullString{}
	if rules != nil {
		encoded, err := json.Marshal(rules)
		if err != nil {
			return Category{}, fmt.Errorf("settings: encode rules: %w", err)
		}
		stored = sql.NullString{String: string(encoded), Valid: true}
	}
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetCategoryRules(ctx, settingsdb.SetCategoryRulesParams{RulesJson: stored, ID: id})
	})
	if err != nil {
		return Category{}, err
	}
	updated, _ := c.Snapshot().Category(id)
	return updated, nil
}

// SetCategoryRatingLimit sets a library's maximum rating as an age (nil for none) and whether unrated works may be in it.
func (c *Cache) SetCategoryRatingLimit(ctx context.Context, id int64, maxAge *int64, allowUnrated bool) (Category, error) {
	if _, found := c.Snapshot().Category(id); !found {
		return Category{}, fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	if maxAge != nil && (*maxAge < 0 || *maxAge > maxRatingAge) {
		return Category{}, config.Problems{{Path: "rating_limit.max_age", Value: strconv.FormatInt(*maxAge, 10),
			Expectation: "an age from 0 to " + strconv.Itoa(maxRatingAge) + ", or none"}}
	}
	age := int64(-1)
	if maxAge != nil {
		age = *maxAge
	}
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := putLibrarySetting(ctx, queries, id, MaxAgeKey.def.Key, age); err != nil {
			return err
		}
		return putLibrarySetting(ctx, queries, id, AllowUnratedKey.def.Key, allowUnrated)
	})
	if err != nil {
		return Category{}, err
	}
	updated, _ := c.Snapshot().Category(id)
	return updated, nil
}

// maxRatingAge is the oldest age a rating names (R21).
const maxRatingAge = 21

// SetCategoryTVMonitor sets what a scan monitors of a series it finds in a TV library, answering the category as written.
func (c *Cache) SetCategoryTVMonitor(ctx context.Context, id int64, policy string) (Category, error) {
	if _, found := c.Snapshot().Category(id); !found {
		return Category{}, fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	if problems := validateTVMonitor(policy); len(problems) > 0 {
		return Category{}, problems
	}
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return putLibrarySetting(ctx, queries, id, TVMonitorKey.def.Key, policy)
	})
	if err != nil {
		return Category{}, err
	}
	updated, _ := c.Snapshot().Category(id)
	return updated, nil
}

// DeleteCategory removes a category, or refuses and says what still uses it (Invariant 41).
func (c *Cache) DeleteCategory(ctx context.Context, id int64) error {
	return c.deleteCategory(ctx, id, false)
}

// RemoveCategory removes a library whose records are already ended: its root folders detach and its access grants are revoked, the rest still refuses.
func (c *Cache) RemoveCategory(ctx context.Context, id int64) error {
	return c.deleteCategory(ctx, id, true)
}

func (c *Cache) deleteCategory(ctx context.Context, id int64, detach bool) error {
	if _, found := c.Snapshot().Category(id); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, id)
	}

	var references []Reference
	if !detach {
		roots, err := c.queries.CountRootFoldersInCategory(ctx, id)
		if err != nil {
			return fmt.Errorf("settings: count roots for category %d: %w", id, err)
		}
		grants, err := c.queries.CountUsersWithCategoryAccess(ctx, id)
		if err != nil {
			return fmt.Errorf("settings: count access for category %d: %w", id, err)
		}
		if roots > 0 {
			references = append(references, Reference{Kind: "attached root folders", Count: roots})
		}
		if grants > 0 {
			references = append(references, Reference{Kind: "user access grants", Count: grants})
		}
	}
	if members := len(c.Snapshot().LibraryCategories(id)) - 1; members > 0 && c.Snapshot().LibraryOf(id) == id {
		references = append(references, Reference{Kind: "further media types of the library", Count: int64(members)})
	}
	used, err := c.categoryRowCounts(ctx, id)
	if err != nil {
		return err
	}
	references = append(references, used...)
	if len(references) > 0 {
		return &InUseError{Entity: "category", ID: id, References: references}
	}

	current, err := c.queries.GetCategory(ctx, id)
	if err != nil {
		return fmt.Errorf("settings: read category %d: %w", id, err)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		// Remembered placements are a cache of past choices nobody can see or remove.
		if err := queries.DropPlacementAffinity(ctx, id); err != nil {
			return err
		}
		if detach {
			if err := queries.DropCategoryRootFolders(ctx, id); err != nil {
				return err
			}
			if err := queries.DropCategoryAccess(ctx, id); err != nil {
				return err
			}
		}
		if err := queries.DeleteExclusionPatternsForCategory(ctx, sql.NullInt64{Int64: id, Valid: true}); err != nil {
			return err
		}
		if err := queries.DeleteCategory(ctx, id); err != nil {
			return err
		}
		// A library's naming profile is its own; it goes with the library.
		if current.NamingProfileID.Valid {
			return queries.DeleteNamingProfile(ctx, current.NamingProfileID.Int64)
		}
		return nil
	})
}

// CheckRemoveCategory says whether RemoveCategory would go through, so nothing is ended in the library file for a refused removal.
func (c *Cache) CheckRemoveCategory(ctx context.Context, id int64) error {
	snapshot := c.Snapshot()
	if _, found := snapshot.Category(id); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	var references []Reference
	if members := len(snapshot.LibraryCategories(id)) - 1; members > 0 && snapshot.LibraryOf(id) == id {
		references = append(references, Reference{Kind: "further media types of the library", Count: int64(members)})
	}
	used, err := c.categoryRowCounts(ctx, id)
	if err != nil {
		return err
	}
	references = append(references, used...)
	if len(references) > 0 {
		return &InUseError{Entity: "category", ID: id, References: references}
	}
	return nil
}

// CreateQualityProfile validates only what settings.db must never hold (a name and syntactically valid JSON, ADR-44); deep shape validation belongs to internal/identify/score.
func (c *Cache) CreateQualityProfile(ctx context.Context, name, rulesJSON, upgradeJSON string) (QualityProfile, error) {
	return c.CreateQualityProfileFor(ctx, UnstatedProfileMediaType, name, rulesJSON, upgradeJSON)
}

// CreateQualityProfileFor adds a quality profile judging one media type.
func (c *Cache) CreateQualityProfileFor(
	ctx context.Context, mediaType, name, rulesJSON, upgradeJSON string,
) (QualityProfile, error) {
	problems := validateQualityProfile(name, rulesJSON, upgradeJSON)
	if !slices.Contains(MediaTypes, mediaType) {
		problems = append(problems, config.Problem{Path: "media_type", Value: mediaType, Expectation: "one of " + strings.Join(MediaTypes, ", ")})
	}
	if len(problems) > 0 {
		return QualityProfile{}, problems
	}

	var created settingsdb.QualityProfile
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		row, err := queries.CreateQualityProfile(ctx, settingsdb.CreateQualityProfileParams{
			Name: name, RulesJson: rulesJSON, UpgradeJson: upgradeJSON, MediaType: mediaType,
		})
		created = row
		return err
	})
	if err != nil {
		return QualityProfile{}, fmt.Errorf("settings: create quality profile %q: %w", name, err)
	}
	return QualityProfile{ID: created.ID, Name: created.Name, RulesJSON: created.RulesJson,
		UpgradeJSON: created.UpgradeJson, MediaType: created.MediaType,
		SubtitleForced: created.SubtitleForced, SubtitleHearing: created.SubtitleHearingImpaired}, nil
}

// The values a profile's subtitle rules take.
var (
	subtitleForcedRules  = []string{"keep", "keep_search", "drop"}
	subtitleHearingRules = []string{"keep", "drop", "prefer", "fallback"}
)

// subtitleRuleProblems checks the subtitle rules, an empty one being the default.
func subtitleRuleProblems(forced, hearing string) config.Problems {
	var problems config.Problems
	if forced != "" && !slices.Contains(subtitleForcedRules, forced) {
		problems = append(problems, config.Problem{Path: "subtitle_forced", Value: forced, Expectation: "keep, keep_search or drop"})
	}
	if hearing != "" && !slices.Contains(subtitleHearingRules, hearing) {
		problems = append(problems, config.Problem{Path: "subtitle_hearing_impaired", Value: hearing, Expectation: "keep, drop, prefer or fallback"})
	}
	return problems
}

// SetQualityProfileSubtitles sets which subtitles a profile keeps; an empty value leaves that one as it is.
func (c *Cache) SetQualityProfileSubtitles(ctx context.Context, id int64, forced, hearing string) error {
	profile, found := c.Snapshot().QualityProfile(id)
	if !found {
		return fmt.Errorf("%w: quality profile %d", ErrNotFound, id)
	}
	if problems := subtitleRuleProblems(forced, hearing); len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetQualityProfileSubtitles(ctx, settingsdb.SetQualityProfileSubtitlesParams{
			SubtitleForced: cmp.Or(forced, profile.SubtitleForced), SubtitleHearingImpaired: cmp.Or(hearing, profile.SubtitleHearing), ID: id,
		})
	})
}

// UpdateQualityProfile replaces a quality profile's policy.
func (c *Cache) UpdateQualityProfile(ctx context.Context, id int64, name, rulesJSON, upgradeJSON string) error {
	if _, found := c.Snapshot().QualityProfile(id); !found {
		return fmt.Errorf("%w: quality profile %d", ErrNotFound, id)
	}
	if problems := validateQualityProfile(name, rulesJSON, upgradeJSON); len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateQualityProfile(ctx, settingsdb.UpdateQualityProfileParams{
			Name: name, RulesJson: rulesJSON, UpgradeJson: upgradeJSON, ID: id,
		})
	})
}

// DeleteQualityProfile refuses and names the categories still defaulting to it; a desired_item in library.db may also reference it, which ADR-25 stops this check from seeing.
func (c *Cache) DeleteQualityProfile(ctx context.Context, id int64) error {
	profile, found := c.Snapshot().QualityProfile(id)
	if !found {
		return fmt.Errorf("%w: quality profile %d", ErrNotFound, id)
	}
	if used := c.Snapshot().choosing(RefQualityProfile, id); len(used) > 0 {
		return &InUseError{Entity: "quality profile", ID: id, Name: profile.Name, References: used}
	}
	lists, err := c.queries.CountImportListsUsingQualityProfile(ctx, sql.NullInt64{Int64: id, Valid: true})
	if err != nil {
		return fmt.Errorf("settings: count import lists for quality profile %d: %w", id, err)
	}
	var pinned, tagged int64
	if c.libraryUsage != nil {
		if pinned, err = c.libraryUsage.ItemsPinnedToProfile(ctx, id); err != nil {
			return fmt.Errorf("settings: items on quality profile %d: %w", id, err)
		}
		if tagged, err = c.libraryUsage.TagsOnProfile(ctx, id); err != nil {
			return fmt.Errorf("settings: tags on quality profile %d: %w", id, err)
		}
	}
	references := countedReferences(Reference{"import lists", lists}, Reference{"items pinned to it", pinned}, Reference{"tags choosing it", tagged})
	if len(references) > 0 {
		return &InUseError{Entity: "quality profile", ID: id, Name: profile.Name, References: references}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteQualityProfile(ctx, id)
	})
}

// ReplaceQualityProfile deletes a quality profile after moving the items and import lists that named it onto another of
// the same media type; a library that still lists it refuses, as in DeleteQualityProfile.
func (c *Cache) ReplaceQualityProfile(ctx context.Context, id, replacementID int64) error {
	from, found := c.Snapshot().QualityProfile(id)
	if !found {
		return fmt.Errorf("%w: quality profile %d", ErrNotFound, id)
	}
	to, found := c.Snapshot().QualityProfile(replacementID)
	if !found || replacementID == id || to.MediaType != from.MediaType {
		return fmt.Errorf("%w: replacement quality profile %d must be another %s profile", ErrNotFound, replacementID, from.MediaType)
	}
	if used := c.Snapshot().choosing(RefQualityProfile, id); len(used) > 0 {
		return &InUseError{Entity: "quality profile", ID: id, Name: from.Name, References: used}
	}
	if c.libraryUsage != nil {
		if err := c.libraryUsage.RepointProfile(ctx, id, replacementID); err != nil {
			return err
		}
	}
	if err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.RepointImportListsQualityProfile(ctx, settingsdb.RepointImportListsQualityProfileParams{
			ToID: sql.NullInt64{Int64: replacementID, Valid: true}, FromID: sql.NullInt64{Int64: id, Valid: true},
		})
	}); err != nil {
		return err
	}
	return c.DeleteQualityProfile(ctx, id)
}

// ReplaceQualityTarget deletes a quality target after moving the items that chose it onto another of the same media type.
func (c *Cache) ReplaceQualityTarget(ctx context.Context, id, replacementID int64) error {
	from, found := c.Snapshot().QualityTarget(id)
	if !found {
		return fmt.Errorf("%w: quality target %d", ErrNotFound, id)
	}
	to, found := c.Snapshot().QualityTarget(replacementID)
	if !found || replacementID == id || to.MediaType != from.MediaType {
		return fmt.Errorf("%w: replacement quality target %d must be another %s target", ErrNotFound, replacementID, from.MediaType)
	}
	if err := c.Snapshot().targetInUse(id); err != nil {
		return err
	}
	if c.libraryUsage != nil {
		if err := c.libraryUsage.RepointTarget(ctx, id, replacementID); err != nil {
			return err
		}
	}
	return c.DeleteQualityTarget(ctx, id)
}

// targetInUse refuses a target a library, or a media type's defaults, still aim for.
func (s *Snapshot) targetInUse(id int64) error {
	for _, category := range s.categories {
		if category.QualityTarget != nil && category.QualityTarget.ID == id {
			return fmt.Errorf("%w: library %s still aims for this target", ErrInUse, category.Name)
		}
	}
	for mediaType, defaults := range s.typeDefaultsAll() {
		if derefInt64(defaults.TargetID) == id {
			return fmt.Errorf("%w: the defaults of %s libraries still aim for this target", ErrInUse, mediaType)
		}
	}
	return nil
}

// CreateLanguageProfile adds a language profile (section 19.8).
func (c *Cache) CreateLanguageProfile(ctx context.Context, profile LanguageProfile) (LanguageProfile, error) {
	if problems := validateLanguageProfile(profile.Name); len(problems) > 0 {
		return LanguageProfile{}, problems
	}
	var created settingsdb.LanguageProfile
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		row, err := queries.CreateLanguageProfile(ctx, profile.createParams())
		created = row
		return err
	})
	if err != nil {
		return LanguageProfile{}, fmt.Errorf("settings: create language profile %q: %w", profile.Name, err)
	}
	saved, found := c.Snapshot().LanguageProfile(created.ID)
	if !found {
		return LanguageProfile{}, fmt.Errorf("settings: language profile %d vanished after create", created.ID)
	}
	return saved, nil
}

// UpdateLanguageProfile replaces a language profile's policy.
func (c *Cache) UpdateLanguageProfile(ctx context.Context, id int64, profile LanguageProfile) error {
	if _, found := c.Snapshot().LanguageProfile(id); !found {
		return fmt.Errorf("%w: language profile %d", ErrNotFound, id)
	}
	if problems := validateLanguageProfile(profile.Name); len(problems) > 0 {
		return problems
	}
	params := profile.createParams()
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateLanguageProfile(ctx, settingsdb.UpdateLanguageProfileParams{
			Name: params.Name, AudioPreferredJson: params.AudioPreferredJson, AudioRequiredJson: params.AudioRequiredJson,
			SubtitlePreferredJson: params.SubtitlePreferredJson, SubtitleRequiredJson: params.SubtitleRequiredJson,
			PreferOriginalAudio: params.PreferOriginalAudio, RejectDubbed: params.RejectDubbed, ID: id,
		})
	})
}

// createParams is the profile as a new row; an empty list stores null, but audio_preferred always holds a list.
func (p LanguageProfile) createParams() settingsdb.CreateLanguageProfileParams {
	list := func(values []string) string {
		encoded, _ := json.Marshal(nonNil(values)) // a list of strings always encodes
		return string(encoded)
	}
	optional := func(values []string) sql.NullString {
		return sql.NullString{String: list(values), Valid: len(values) > 0}
	}
	return settingsdb.CreateLanguageProfileParams{
		Name: p.Name, AudioPreferredJson: list(p.AudioPreferred), AudioRequiredJson: optional(p.AudioRequired),
		SubtitlePreferredJson: optional(p.SubtitlePreferred), SubtitleRequiredJson: optional(p.SubtitleRequired),
		PreferOriginalAudio: boolToInt(p.PreferOriginalAudio), RejectDubbed: boolToInt(p.RejectDubbed),
	}
}

// DeleteLanguageProfile removes a language profile, or refuses and says which
// categories still default to it.
func (c *Cache) DeleteLanguageProfile(ctx context.Context, id int64) error {
	profile, found := c.Snapshot().LanguageProfile(id)
	if !found {
		return fmt.Errorf("%w: language profile %d", ErrNotFound, id)
	}
	if used := c.Snapshot().choosing(RefLanguageProfile, id); len(used) > 0 {
		return &InUseError{Entity: "language profile", ID: id, Name: profile.Name, References: used}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteLanguageProfile(ctx, id)
	})
}

// SetCategoryQualityProfile sets or clears (nil) a category's default quality profile.
func (c *Cache) SetCategoryQualityProfile(ctx context.Context, categoryID int64, profileID *int64) error {
	snapshot := c.Snapshot()
	if _, found := snapshot.Category(categoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	if profileID != nil {
		if _, found := snapshot.QualityProfile(*profileID); !found {
			return fmt.Errorf("%w: quality profile %d", ErrNotFound, *profileID)
		}
	}
	category, _ := snapshot.Category(categoryID)
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return storeQualityList(ctx, queries, categoryID, withFirst(ownQualityProfileIDs(category), profileID),
			category.QualityCutoffID)
	})
}

// SetCategoryQualityUpgrades turns a library's upgrades on or off.
func (c *Cache) SetCategoryQualityUpgrades(ctx context.Context, categoryID int64, allowed bool) error {
	if _, found := c.Snapshot().Category(categoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	return c.SetLibrarySettings(ctx, categoryID, map[string]json.RawMessage{QualityUpgradesKey.def.Key: json.RawMessage(strconv.FormatBool(allowed))})
}

// SetCategoryProtocolDelay saves a library's delay profile: protocol is "usenet", "torrent" or "" for none.
func (c *Cache) SetCategoryProtocolDelay(ctx context.Context, categoryID int64, protocol string, minutes int64) error {
	protocolJSON, _ := json.Marshal(protocol)
	return c.SetLibrarySettings(ctx, categoryID, map[string]json.RawMessage{
		PreferredProtocolKey.def.Key:    protocolJSON,
		ProtocolDelayMinutesKey.def.Key: json.RawMessage(strconv.FormatInt(minutes, 10)),
	})
}

// SetCategoryQuality saves a library's quality: the profiles it accepts in priority order, the
// cutoff (one of them), and the id of the quality target it aims for, nil for none. Every problem is reported at once.
func (c *Cache) SetCategoryQuality(
	ctx context.Context, categoryID int64, profileIDs []int64, cutoffID *int64, targetID *int64,
) error {
	snapshot := c.Snapshot()
	category, found := snapshot.Category(categoryID)
	if !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	var problems config.Problems
	seen := make(map[int64]bool, len(profileIDs))
	for index, id := range profileIDs {
		where := fmt.Sprintf("profiles[%d]", index)
		if profile, found := snapshot.QualityProfile(id); !found {
			problems = append(problems, config.Problem{Path: where, Value: strconv.FormatInt(id, 10),
				Expectation: "an existing quality profile"})
		} else if profile.MediaType != category.MediaType {
			problems = append(problems, config.Problem{Path: where, Value: profile.Name,
				Expectation: "a " + category.MediaType + " quality profile"})
		}
		if seen[id] {
			problems = append(problems, config.Problem{Path: where, Value: strconv.FormatInt(id, 10),
				Expectation: "a profile listed once"})
		}
		seen[id] = true
	}
	if cutoffID != nil && !seen[*cutoffID] {
		problems = append(problems, config.Problem{Path: "cutoff", Value: strconv.FormatInt(*cutoffID, 10),
			Expectation: "one of the library's own profiles"})
	}
	if targetID != nil {
		if target, found := snapshot.QualityTarget(*targetID); !found {
			problems = append(problems, config.Problem{Path: "target", Value: strconv.FormatInt(*targetID, 10), Expectation: "an existing quality target"})
		} else if target.MediaType != TargetFamily(category.MediaType) {
			problems = append(problems, config.Problem{Path: "target", Value: target.Name, Expectation: "a " + TargetFamily(category.MediaType) + " quality target"})
		}
	}
	if len(problems) > 0 {
		return problems
	}

	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := storeQualityList(ctx, queries, categoryID, profileIDs, cutoffID); err != nil {
			return err
		}
		if err := queries.ClearCategoryTargetAuto(ctx, categoryID); err != nil {
			return err
		}
		if targetID == nil {
			return queries.ClearCategoryTarget(ctx, categoryID)
		}
		return queries.SetCategoryTarget(ctx, settingsdb.SetCategoryTargetParams{CategoryID: categoryID, TargetID: *targetID})
	})
}

// SetCategoryTargetAuto makes a library aim for the average of its first quality profile (or stops it); a stored target
// the library picked is dropped when it does.
func (c *Cache) SetCategoryTargetAuto(ctx context.Context, categoryID int64, auto bool) error {
	if _, found := c.Snapshot().Category(categoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if !auto {
			return queries.ClearCategoryTargetAuto(ctx, categoryID)
		}
		if err := queries.ClearCategoryTarget(ctx, categoryID); err != nil {
			return err
		}
		return queries.SetCategoryTargetAuto(ctx, categoryID)
	})
}

// CreateQualityTarget adds a named target a library may aim for; every problem is reported at once.
func (c *Cache) CreateQualityTarget(ctx context.Context, target QualityTarget) (QualityTarget, error) {
	target.MediaType = TargetFamily(target.MediaType)
	target.SubtitleForced, target.SubtitleHearing = cmp.Or(target.SubtitleForced, "keep"), cmp.Or(target.SubtitleHearing, "fallback")
	if problems := c.validateTargetName(target, 0); len(problems) > 0 {
		return QualityTarget{}, problems
	}
	var id int64
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		created, err := queries.CreateQualityTarget(ctx, target.createParams())
		id = created
		return err
	})
	if err != nil {
		return QualityTarget{}, fmt.Errorf("settings: create quality target %q: %w", target.Name, err)
	}
	target.ID = id
	return target, nil
}

// UpdateQualityTarget replaces a target; the libraries that picked it follow.
func (c *Cache) UpdateQualityTarget(ctx context.Context, target QualityTarget) error {
	existing, found := c.Snapshot().QualityTarget(target.ID)
	if !found {
		return fmt.Errorf("%w: quality target %d", ErrNotFound, target.ID)
	}
	target.MediaType = existing.MediaType
	// An edit that names neither leaves the subtitle rules as they are.
	target.SubtitleForced, target.SubtitleHearing = cmp.Or(target.SubtitleForced, existing.SubtitleForced), cmp.Or(target.SubtitleHearing, existing.SubtitleHearing)
	if problems := c.validateTargetName(target, target.ID); len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateQualityTarget(ctx, target.updateParams())
	})
}

// DeleteQualityTarget removes a target no library uses.
func (c *Cache) DeleteQualityTarget(ctx context.Context, id int64) error {
	if _, found := c.Snapshot().QualityTarget(id); !found {
		return fmt.Errorf("%w: quality target %d", ErrNotFound, id)
	}
	if err := c.Snapshot().targetInUse(id); err != nil {
		return err
	}
	if c.libraryUsage != nil {
		pinned, err := c.libraryUsage.ItemsPinnedToTarget(ctx, id)
		if err != nil {
			return fmt.Errorf("settings: items on quality target %d: %w", id, err)
		}
		if pinned > 0 {
			return &InUseError{Entity: "quality target", ID: id, References: []Reference{{Kind: "items pinned to it", Count: pinned}}}
		}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteQualityTarget(ctx, id)
	})
}

// validateTargetName is validateQualityTargetNamed plus the name being free among the media type's targets.
func (c *Cache) validateTargetName(target QualityTarget, selfID int64) config.Problems {
	problems := validateQualityTargetNamed(&target)
	for _, other := range c.Snapshot().QualityTargets() {
		if other.ID != selfID && other.MediaType == target.MediaType && strings.EqualFold(other.Name, target.Name) {
			problems = append(problems, config.Problem{Path: "target.name", Value: target.Name, Expectation: "a name no other " + target.MediaType + " target has"})
		}
	}
	return problems
}

// validateQualityTargetNamed also asks for a name and a known media type.
func validateQualityTargetNamed(target *QualityTarget) config.Problems {
	var problems config.Problems
	if strings.TrimSpace(target.Name) == "" {
		problems = append(problems, config.Problem{Path: "target.name", Expectation: "a name"})
	}
	if !slices.Contains(MediaTypes, target.MediaType) && !slices.Contains(TargetFamilies, target.MediaType) {
		problems = append(problems, config.Problem{Path: "target.media_type", Value: target.MediaType, Expectation: "one of " + strings.Join(TargetFamilies, ", ") + " or a media type"})
	}
	return append(problems, validateQualityTarget(target)...)
}

// maxTargetTolerancePct keeps "fuzzy" a range around the bitrate rather than any bitrate at all.
const maxTargetTolerancePct = 50

func validateQualityTarget(target *QualityTarget) config.Problems {
	if target == nil {
		return nil
	}
	var problems config.Problems
	video := target.IsVideo()
	document := DocumentMediaTypes[target.MediaType]
	if !video && !document && strings.TrimSpace(target.AudioCodec) == "" {
		problems = append(problems, config.Problem{Path: "target.audio_codec", Expectation: "a codec, e.g. aac (or a resolution or video codec for a video library)"})
	}
	if !video && strings.TrimSpace(target.Container) == "" {
		problems = append(problems, config.Problem{Path: "target.container", Expectation: "a file type, e.g. m4a"})
	}
	if target.BitrateKbps != nil && *target.BitrateKbps <= 0 {
		problems = append(problems, config.Problem{Path: "target.bitrate_kbps",
			Value: strconv.FormatInt(*target.BitrateKbps, 10), Expectation: "a bitrate above 0, or none for lossless"})
	}
	for path, kbps := range map[string]*int64{"target.audio_bitrate_kbps": target.AudioBitrateKbps, "target.video_bitrate_kbps": target.VideoBitrateKbps} {
		if kbps != nil && *kbps <= 0 {
			problems = append(problems, config.Problem{Path: path, Value: strconv.FormatInt(*kbps, 10), Expectation: "a bitrate above 0, or none"})
		}
	}
	if target.SampleRateHz < 0 || target.SampleRateHz > 384000 {
		problems = append(problems, config.Problem{Path: "target.sample_rate_hz", Value: strconv.FormatInt(target.SampleRateHz, 10), Expectation: "a sample rate up to 384000 Hz, or none"})
	}
	if target.BitDepth < 0 || target.BitDepth > 32 {
		problems = append(problems, config.Problem{Path: "target.bit_depth", Value: strconv.FormatInt(target.BitDepth, 10), Expectation: "a bit depth up to 32, or none"})
	}
	if target.MaxFrameRate < 0 || target.MaxFrameRate > 240 {
		problems = append(problems, config.Problem{Path: "target.max_frame_rate", Value: strconv.FormatFloat(target.MaxFrameRate, 'f', -1, 64), Expectation: "frames a second up to 240, or none"})
	}
	if target.CRF < 0 || target.CRF > 51 {
		problems = append(problems, config.Problem{Path: "target.crf", Value: strconv.FormatFloat(target.CRF, 'f', -1, 64), Expectation: "a CRF from 0 to 51, or none"})
	}
	if target.FrameRate < 0 || target.FrameRate > 240 {
		problems = append(problems, config.Problem{Path: "target.frame_rate", Value: strconv.FormatFloat(target.FrameRate, 'f', -1, 64), Expectation: "frames a second up to 240, or none"})
	}
	for path, languages := range map[string][]string{"target.audio_languages": target.AudioLanguages, "target.subtitle_languages": target.SubtitleLanguages} {
		for _, language := range languages {
			if len(language) < 2 || len(language) > 3 {
				problems = append(problems, config.Problem{Path: path, Value: language, Expectation: "language codes such as en or de"})
			}
		}
	}
	for _, problem := range subtitleRuleProblems(target.SubtitleForced, target.SubtitleHearing) {
		problem.Path = "target." + problem.Path
		problems = append(problems, problem)
	}
	if target.TolerancePct < 0 || target.TolerancePct > maxTargetTolerancePct {
		problems = append(problems, config.Problem{Path: "target.tolerance_pct",
			Value: strconv.FormatInt(target.TolerancePct, 10), Expectation: "0 to 50 percent"})
	}
	return problems
}

// withFirst puts profileID at the head of the list, keeping the rest in order; nil clears it.
func withFirst(list []int64, profileID *int64) []int64 {
	if profileID == nil {
		return nil
	}
	ordered := []int64{*profileID}
	for _, id := range list {
		if id != *profileID {
			ordered = append(ordered, id)
		}
	}
	return ordered
}

// SetCategoryLanguageProfile sets or clears (nil) a category's default language profile.
func (c *Cache) SetCategoryLanguageProfile(ctx context.Context, categoryID int64, profileID *int64) error {
	snapshot := c.Snapshot()
	if _, found := snapshot.Category(categoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	if profileID != nil {
		if _, found := snapshot.LanguageProfile(*profileID); !found {
			return fmt.Errorf("%w: language profile %d", ErrNotFound, *profileID)
		}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return storeLanguageProfile(ctx, queries, categoryID, profileID)
	})
}

func validateRenameMode(profile NamingProfile) error {
	switch profile.RenameMode() {
	case RenameExistingNever, RenameExistingOnRequest, RenameExistingAutomatic:
		return nil
	default:
		return fmt.Errorf("%w: unknown rename_existing %q", ErrInvalidNaming, profile.RenameExisting)
	}
}

// SetCategoryNaming saves a library's naming, creating its own profile on first save.
func (c *Cache) SetCategoryNaming(ctx context.Context, categoryID int64, profile NamingProfile) error {
	category, found := c.Snapshot().Category(categoryID)
	if !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	if err := validateRenameMode(profile); err != nil {
		return err
	}
	if c.validateNaming != nil {
		if err := c.validateNaming(category.MediaType, profile); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidNaming, err)
		}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return writeCategoryNaming(ctx, queries, categoryID, profile)
	})
}

// writeCategoryNaming is SetCategoryNaming's write, shared with Import: the library's own
// profile is updated, or created and attached on first save; its formats are replaced.
func writeCategoryNaming(
	ctx context.Context, queries *settingsdb.Queries, categoryID int64, profile NamingProfile,
) error {
	current, err := queries.GetCategory(ctx, categoryID)
	if err != nil {
		return fmt.Errorf("settings: read category %d: %w", categoryID, err)
	}
	profileID := current.NamingProfileID.Int64
	if current.NamingProfileID.Valid {
		err := queries.UpdateNamingProfile(ctx, settingsdb.UpdateNamingProfileParams{
			RenameFiles:              boolToInt(profile.RenameFiles),
			ReplaceIllegalCharacters: boolToInt(profile.ReplaceIllegalCharacters),
			ColonReplacement:         profile.ColonReplacement,
			RenameExisting:           profile.RenameMode(),
			ID:                       profileID,
		})
		if err != nil {
			return fmt.Errorf("settings: update naming profile %d: %w", profileID, err)
		}
	} else {
		created, err := queries.CreateNamingProfile(ctx, settingsdb.CreateNamingProfileParams{
			Name:                     fmt.Sprintf("library-%d", categoryID),
			RenameFiles:              boolToInt(profile.RenameFiles),
			ReplaceIllegalCharacters: boolToInt(profile.ReplaceIllegalCharacters),
			ColonReplacement:         profile.ColonReplacement,
			RenameExisting:           profile.RenameMode(),
		})
		if err != nil {
			return fmt.Errorf("settings: create naming profile for category %d: %w", categoryID, err)
		}
		profileID = created
		err = queries.SetCategoryNamingProfile(ctx, settingsdb.SetCategoryNamingProfileParams{
			NamingProfileID: sql.NullInt64{Int64: profileID, Valid: true}, ID: categoryID,
		})
		if err != nil {
			return fmt.Errorf("settings: attach naming profile to category %d: %w", categoryID, err)
		}
	}

	if err := queries.DeleteNamingFormats(ctx, profileID); err != nil {
		return fmt.Errorf("settings: clear naming formats %d: %w", profileID, err)
	}
	for _, slot := range slices.Sorted(maps.Keys(profile.Formats)) {
		err := queries.InsertNamingFormat(ctx, settingsdb.InsertNamingFormatParams{
			NamingProfileID: profileID, Slot: slot, Template: profile.Formats[slot],
		})
		if err != nil {
			return fmt.Errorf("settings: save naming format %s: %w", slot, err)
		}
	}
	return nil
}

// CreateRootFolder adds a root folder.
func (c *Cache) CreateRootFolder(ctx context.Context, path, label string) (RootFolder, error) {
	if problems := validateRootFolder(path); len(problems) > 0 {
		return RootFolder{}, problems
	}

	var created settingsdb.RootFolder
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		row, err := queries.CreateRootFolder(ctx, settingsdb.CreateRootFolderParams{
			Path:         path,
			Label:        sql.NullString{String: label, Valid: label != ""},
			Online:       1,
			MinFreeBytes: DefaultMinFreeBytes,
		})
		created = row
		return err
	})
	if err != nil {
		return RootFolder{}, fmt.Errorf("settings: create root folder %q: %w", path, err)
	}
	return convertRootFolder(created), nil
}

// SetRootFolderPolicy writes the user's placement policy (read_only, allow_rename, reserve); the capacity job never touches it (section 11.7, Invariant 69).
func (c *Cache) SetRootFolderPolicy(ctx context.Context, id int64, readOnly, allowRename bool, minFreeBytes, minFreePercent int64) error {
	if _, found := c.Snapshot().RootFolder(id); !found {
		return fmt.Errorf("%w: root folder %d", ErrNotFound, id)
	}
	if problems := validateRootFolderPolicy(minFreeBytes, minFreePercent); len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetRootFolderPolicy(ctx, settingsdb.SetRootFolderPolicyParams{
			ReadOnly: boolToInt(readOnly), AllowRename: boolToInt(allowRename),
			MinFreeBytes: minFreeBytes, MinFreePercent: minFreePercent, ID: id,
		})
	})
}

// RootFolderCapacity groups what one capacity probe found so SetRootFolderCapacity takes one value, not seven positional ones.
type RootFolderCapacity struct {
	Writable         bool
	WritableReason   string
	TotalBytes       int64
	FreeBytes        int64
	CheckedAt        int64
	FSID             string
	VolumeID         string
	CapabilitiesJSON string
	LibraryBytes     int64
}

// SetRootFolderCapacity is the capacity job's only write (writable, total, free, fs_id), kept apart from SetRootFolderPolicy so the two never race on columns (section 11.7).
func (c *Cache) SetRootFolderCapacity(ctx context.Context, id int64, capacity RootFolderCapacity) error {
	return c.writeFact(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetRootFolderCapacity(ctx, settingsdb.SetRootFolderCapacityParams{
			Writable:          boolToInt(capacity.Writable),
			WritableReason:    sql.NullString{String: capacity.WritableReason, Valid: capacity.WritableReason != ""},
			TotalBytes:        sql.NullInt64{Int64: capacity.TotalBytes, Valid: true},
			FreeBytes:         sql.NullInt64{Int64: capacity.FreeBytes, Valid: true},
			CapacityCheckedAt: sql.NullInt64{Int64: capacity.CheckedAt, Valid: true},
			FsID:              sql.NullString{String: capacity.FSID, Valid: capacity.FSID != ""},
			CapabilitiesJson:  sql.NullString{String: capacity.CapabilitiesJSON, Valid: capacity.CapabilitiesJSON != ""},
			LibraryBytes:      capacity.LibraryBytes,
			VolumeID:          sql.NullString{String: capacity.VolumeID, Valid: capacity.VolumeID != ""},
			ID:                id,
		})
	})
}

// SetAcceptsNewForRootFolder flips accepts_new on every attached category because a drain evacuates the whole disk (ADR-51), keeping each attachment's ord and weight.
func (c *Cache) SetAcceptsNewForRootFolder(ctx context.Context, rootFolderID int64, acceptsNew bool) error {
	attachments := slices.DeleteFunc(slices.Clone(c.Snapshot().CategoryRoots()), func(attachment CategoryRoot) bool { return attachment.RootFolderID != rootFolderID })
	if len(attachments) == 0 {
		return nil
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for _, attachment := range attachments {
			attachment.AcceptsNew = acceptsNew
			if err := attachRoot(ctx, queries, attachment); err != nil {
				return fmt.Errorf("settings: set accepts_new for root folder %d, category %d: %w", rootFolderID, attachment.CategoryID, err)
			}
		}
		return nil
	})
}

// SetRootFolderDrainState records ADR-51's own drain state machine.
// drainJobID is library.db's move_job id (no FK, cross-db), nil once a
// drain finishes, is cancelled, or never started (DrainStateNone).
func (c *Cache) SetRootFolderDrainState(ctx context.Context, id int64, state string, drainJobID *int64) error {
	if _, found := c.Snapshot().RootFolder(id); !found {
		return fmt.Errorf("%w: root folder %d", ErrNotFound, id)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetRootFolderDrainState(ctx, settingsdb.SetRootFolderDrainStateParams{
			DrainState: state, DrainJobID: nullInt64(drainJobID), ID: id,
		})
	})
}

// PlacementAffinity answers what an affinity key last resolved to (section
// 11.7's COMMIT step) -- placement.Resolve is pure, so this lookup and
// SetPlacementAffinity below are what a caller runs around it.
func (c *Cache) PlacementAffinity(ctx context.Context, categoryID int64, affinityKey string) (int64, bool, error) {
	rootFolderID, err := c.queries.GetPlacementAffinity(ctx, settingsdb.GetPlacementAffinityParams{
		CategoryID: categoryID, AffinityKey: affinityKey,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("settings: placement affinity %q: %w", affinityKey, err)
	}
	return rootFolderID, true, nil
}

// PlacementCounts answers how many placements of a library each root folder holds.
func (c *Cache) PlacementCounts(ctx context.Context, categoryID int64) (map[int64]int64, error) {
	rows, err := c.queries.CountPlacements(ctx, categoryID)
	if err != nil {
		return nil, fmt.Errorf("settings: placements of category %d: %w", categoryID, err)
	}
	counts := make(map[int64]int64, len(rows))
	for _, row := range rows {
		counts[row.RootFolderID] = row.Placements
	}
	return counts, nil
}

// SetPlacementAffinity commits Resolve's choice for an affinity key, so the
// next item sharing it lands on the same root.
func (c *Cache) SetPlacementAffinity(ctx context.Context, categoryID int64, affinityKey string, rootFolderID, updatedAt int64) error {
	// Called on every placement, and the snapshot holds no affinity: unchanged is no write, changed is no reload or backup.
	if current, found, err := c.PlacementAffinity(ctx, categoryID, affinityKey); err == nil && found && current == rootFolderID {
		return nil
	}
	return c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return c.queries.WithTx(tx).SetPlacementAffinity(ctx, settingsdb.SetPlacementAffinityParams{
			CategoryID: categoryID, AffinityKey: affinityKey, RootFolderID: rootFolderID, UpdatedAt: updatedAt,
		})
	})
}

// DeleteRootFolder removes a root folder, or refuses and says which categories
// still point at it.
func (c *Cache) DeleteRootFolder(ctx context.Context, id int64) error {
	if _, found := c.Snapshot().RootFolder(id); !found {
		return fmt.Errorf("%w: root folder %d", ErrNotFound, id)
	}

	categories, err := c.queries.CountCategoriesUsingRootFolder(ctx, id)
	if err != nil {
		return fmt.Errorf("settings: count categories for root folder %d: %w", id, err)
	}
	if categories > 0 {
		return &InUseError{Entity: "root folder", ID: id,
			References: []Reference{{Kind: "categories", Count: categories}}}
	}
	if c.libraryUsage != nil {
		files, recycled, queued, err := c.libraryUsage.RootFolderRows(ctx, id)
		if err != nil {
			return fmt.Errorf("settings: library rows on root folder %d: %w", id, err)
		}
		references := countedReferences(Reference{"files in the library", files}, Reference{"recycle bin entries", recycled},
			Reference{"files waiting to be identified", queued})
		if len(references) > 0 {
			return &InUseError{Entity: "root folder", ID: id, References: references}
		}
	}

	// Remembered placements are a cache of past choices; a row left behind would refuse the delete and then point at a reused id.
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.DeletePlacementAffinityOfRootFolder(ctx, id); err != nil {
			return err
		}
		return queries.DeleteRootFolder(ctx, id)
	})
}

// SetRootFolderOnline records the user's durable online/offline call, never overwritten by a probe (Invariant 87); an offline root is unavailable, never free space (Invariant 20a).
func (c *Cache) SetRootFolderOnline(ctx context.Context, id int64, online bool) error {
	if _, found := c.Snapshot().RootFolder(id); !found {
		return fmt.Errorf("%w: root folder %d", ErrNotFound, id)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetRootFolderOnline(ctx, settingsdb.SetRootFolderOnlineParams{
			Online: boolToInt(online), ID: id,
		})
	})
}

// RecordRootFolderReach marks an unreachable online root offline as Solarr's own declaration and only such a root comes back online; a user-declared offline root is left alone (Invariant 87); only whether entries is empty is kept, so a new folder is not a backed-up settings change.
func (c *Cache) RecordRootFolderReach(ctx context.Context, id int64, reached bool, reason string, entries int64) error {
	root, found := c.Snapshot().RootFolder(id)
	if !found {
		return fmt.Errorf("%w: root folder %d", ErrNotFound, id)
	}
	if !root.Online && !root.OfflineAuto {
		return nil
	}
	online, auto, why, seen := false, true, reason, root.SeenEntries
	if reached {
		online, auto, why, seen = true, false, "", min(entries, 1)
	}
	if online == root.Online && auto == root.OfflineAuto && why == root.OfflineReason && seen == root.SeenEntries {
		return nil
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetRootFolderReachability(ctx, settingsdb.SetRootFolderReachabilityParams{
			Online: boolToInt(online), OfflineAuto: boolToInt(auto),
			OfflineReason: sql.NullString{String: why, Valid: why != ""}, SeenEntries: seen, ID: id,
		})
	})
}

// AttachRootFolder puts a root folder into a category, or updates its ordering.
func (c *Cache) AttachRootFolder(ctx context.Context, attachment CategoryRoot) error {
	snapshot := c.Snapshot()
	if _, found := snapshot.Category(attachment.CategoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, attachment.CategoryID)
	}
	if _, found := snapshot.RootFolder(attachment.RootFolderID); !found {
		return fmt.Errorf("%w: root folder %d", ErrNotFound, attachment.RootFolderID)
	}
	// A root folder belongs to at most one library (user, 2026-09-30); the types of one library may share it (user, 2026-12-04).
	for _, existing := range snapshot.CategoryRoots() {
		if existing.RootFolderID == attachment.RootFolderID && snapshot.LibraryOf(existing.CategoryID) != snapshot.LibraryOf(attachment.CategoryID) {
			return fmt.Errorf("%w: root folder %d already belongs to library %d; remove it from there first",
				ErrInUse, attachment.RootFolderID, existing.CategoryID)
		}
	}

	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return attachRoot(ctx, queries, attachment)
	})
}

// RootShare is one root folder of a library and its share of new items under the weighted strategy.
type RootShare struct{ RootFolderID, Weight int64 }

// maxRootWeight bounds a root folder's share.
const maxRootWeight = 1000

// OrderRootFolders sets the order of a library's root folders, as given, and their weights. Every one must be named once.
func (c *Cache) OrderRootFolders(ctx context.Context, categoryID int64, shares []RootShare) error {
	attached := map[int64]bool{}
	for _, attachment := range c.Snapshot().CategoryRoots() {
		if attachment.CategoryID == categoryID {
			attached[attachment.RootFolderID] = true
		}
	}
	var problems config.Problems
	for _, share := range shares {
		if !attached[share.RootFolderID] {
			problems = append(problems, config.Problem{Path: "folders", Value: strconv.FormatInt(share.RootFolderID, 10), Expectation: "a root folder of the library, named once"})
		}
		delete(attached, share.RootFolderID)
		if share.Weight < 1 || share.Weight > maxRootWeight {
			problems = append(problems, config.Problem{Path: "folders.weight", Value: strconv.FormatInt(share.Weight, 10), Expectation: "between 1 and " + strconv.Itoa(maxRootWeight)})
		}
	}
	if len(attached) > 0 {
		problems = append(problems, config.Problem{Path: "folders", Expectation: "every root folder of the library"})
	}
	if len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for index, share := range shares {
			if _, err := queries.OrderCategoryRootFolder(ctx, settingsdb.OrderCategoryRootFolderParams{
				Ord: int64(index), Weight: share.Weight, CategoryID: categoryID, RootFolderID: share.RootFolderID,
			}); err != nil {
				return fmt.Errorf("settings: order root folder %d of category %d: %w", share.RootFolderID, categoryID, err)
			}
		}
		return nil
	})
}

func attachRoot(ctx context.Context, queries *settingsdb.Queries, attachment CategoryRoot) error {
	return queries.AttachRootFolderToCategory(ctx, settingsdb.AttachRootFolderToCategoryParams{
		CategoryID:   attachment.CategoryID,
		RootFolderID: attachment.RootFolderID,
		Ord:          attachment.Order,
		Weight:       attachment.Weight,
		AcceptsNew:   boolToInt(attachment.AcceptsNew),
	})
}

// DetachRootFolder removes a root folder from a category.
func (c *Cache) DetachRootFolder(ctx context.Context, categoryID, rootFolderID int64) error {
	if c.libraryUsage != nil {
		files, err := c.libraryUsage.CategoryFilesOnRoot(ctx, categoryID, rootFolderID)
		if err != nil {
			return fmt.Errorf("settings: files of library %d on root folder %d: %w", categoryID, rootFolderID, err)
		}
		if files > 0 {
			return &InUseError{Entity: "root folder", ID: rootFolderID, References: []Reference{{Kind: "files of this library (move them first)", Count: files}}}
		}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DetachRootFolderFromCategory(ctx,
			settingsdb.DetachRootFolderFromCategoryParams{
				CategoryID: categoryID, RootFolderID: rootFolderID,
			})
	})
}

// SetPassword replaces an account's password hash. An empty hash leaves the
// account unable to sign in, which is what an open-access install stores.
func (c *Cache) SetPassword(ctx context.Context, userID int64, passwordHash string) error {
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetUserPasswordHash(ctx, settingsdb.SetUserPasswordHashParams{
			ID:           userID,
			PasswordHash: sql.NullString{String: passwordHash, Valid: passwordHash != ""},
		})
	})
}

// CreateUser adds an account with the default limits and no grants beyond an administrator's.
func (c *Cache) CreateUser(ctx context.Context, cl clock.Clock, username, passwordHash string, role Role) (User, error) {
	return c.CreateAccount(ctx, cl, NewAccount{
		Username: username, PasswordHash: passwordHash, Role: role, Limits: c.DefaultLimits(role),
	})
}

// DeleteUser removes an account.
func (c *Cache) DeleteUser(ctx context.Context, id int64) error {
	c.administrators.Lock()
	defer c.administrators.Unlock()
	user, found := c.Snapshot().User(id)
	if !found {
		return fmt.Errorf("%w: user %d", ErrNotFound, id)
	}
	if err := c.wouldStrandTheInstance(user, RoleReadonly); err != nil {
		return err
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteUser(ctx, id)
	})
}

// SetRole changes what a user may do outside any one category.
func (c *Cache) SetRole(ctx context.Context, id int64, role Role) error {
	c.administrators.Lock()
	defer c.administrators.Unlock()
	user, found := c.Snapshot().User(id)
	if !found {
		return fmt.Errorf("%w: user %d", ErrNotFound, id)
	}
	if err := c.wouldStrandTheInstance(user, role); err != nil {
		return err
	}
	categories := c.Snapshot().Categories()
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.SetUserRole(ctx, settingsdb.SetUserRoleParams{ID: id, Role: string(role)}); err != nil {
			return err
		}
		if role != RoleAdmin || user.Role == RoleAdmin {
			return nil
		}
		// A promoted administrator manages every library, as one created as administrator does.
		for _, category := range categories {
			if err := queries.SetCategoryAccess(ctx, settingsdb.SetCategoryAccessParams{
				UserID: id, CategoryID: category.ID, Permission: string(PermissionManage),
			}); err != nil {
				return err
			}
		}
		return queries.SetUserLimits(ctx, settingsdb.SetUserLimitsParams{
			ID: id, UiTierDefault: string(user.Limits.TierDefault), UiTierMax: string(user.Limits.TierMax),
			NewLibraryPermission: string(PermissionManage), AutoApprove: boolToInt(user.Limits.AutoApprove), MaxAge: nullInt64(user.Limits.MaxAge),
		})
	})
}

// SetUserTier is self-service, unlike SetRole: it changes only what is displayed, so wouldStrandTheInstance has nothing to guard.
func (c *Cache) SetUserTier(ctx context.Context, id int64, tier Tier) error {
	user, found := c.Snapshot().User(id)
	if !found {
		return fmt.Errorf("%w: user %d", ErrNotFound, id)
	}
	if !tier.valid() {
		return config.Problems{{Path: "tier", Value: string(tier), Expectation: "normal, advanced or expert"}}
	}
	if !user.Limits.TierMax.AtLeast(tier) {
		return config.Problems{{Path: "tier", Value: string(tier),
			Expectation: fmt.Sprintf("at most %s, the level an administrator allows this account", user.Limits.TierMax)}}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetUserTier(ctx, settingsdb.SetUserTierParams{ID: id, UiTier: string(tier)})
	})
}

// RevokeCategoryAccess removes a grant entirely. An absent row denies, so this
// is not the same as storing "none" -- it returns the user to the default.
func (c *Cache) RevokeCategoryAccess(ctx context.Context, userID, categoryID int64) error {
	categories := c.Snapshot().LibraryCategories(categoryID)
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for _, category := range categories {
			if err := queries.RevokeCategoryAccess(ctx, settingsdb.RevokeCategoryAccessParams{UserID: userID, CategoryID: category.ID}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ErrLastAdministrator reports a change that would leave nobody able to
// administer the instance.
var ErrLastAdministrator = errors.New("settings: that would leave no administrator")

// wouldStrandTheInstance refuses removing or demoting the only administrator, since only the database file could restore the role (ADR-44).
func (c *Cache) wouldStrandTheInstance(user User, becoming Role) error {
	if user.Role != RoleAdmin || becoming == RoleAdmin {
		return nil
	}
	if len(c.administratorIDs()) > 1 {
		return nil
	}
	return fmt.Errorf("%w: %q is the only one", ErrLastAdministrator, user.Username)
}

// SetCategoryAccess grants or changes a user's permission on one category.
func (c *Cache) SetCategoryAccess(ctx context.Context, userID, categoryID int64, permission Permission) error {
	snapshot := c.Snapshot()
	if _, found := snapshot.User(userID); !found {
		return fmt.Errorf("%w: user %d", ErrNotFound, userID)
	}
	if _, found := snapshot.Category(categoryID); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}

	// A library's access is one: every media type of it is granted alike.
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		for _, category := range snapshot.LibraryCategories(categoryID) {
			if err := queries.SetCategoryAccess(ctx, settingsdb.SetCategoryAccessParams{
				UserID: userID, CategoryID: category.ID, Permission: string(permission),
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetUserBlockedTags makes tags the whole list of tags the account is kept from.
func (c *Cache) SetUserBlockedTags(ctx context.Context, userID int64, tags []UserBlockedTag) error {
	if _, found := c.Snapshot().User(userID); !found {
		return fmt.Errorf("%w: user %d", ErrNotFound, userID)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.DeleteUserBlockedTags(ctx, userID); err != nil {
			return err
		}
		for _, tag := range tags {
			if err := queries.InsertUserBlockedTag(ctx, settingsdb.InsertUserBlockedTagParams{UserID: userID, TagID: tag.TagID, TagName: tag.Name}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MoveUserBlockedTag points every account's block on a merged tag at the tag it was merged into.
func (c *Cache) MoveUserBlockedTag(ctx context.Context, fromTagID, intoTagID int64, intoName string) error {
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := queries.CopyUserBlockedTag(ctx, settingsdb.CopyUserBlockedTagParams{IntoTagID: intoTagID, IntoName: intoName, FromTagID: fromTagID}); err != nil {
			return err
		}
		return queries.DeleteUserBlockedTagsOfTag(ctx, fromTagID)
	})
}

// PasswordHash reads a user's stored hash.
func (c *Cache) PasswordHash(ctx context.Context, username string) (string, error) {
	row, err := c.queries.GetUserByUsername(ctx, username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: user %q", ErrNotFound, username)
	}
	if err != nil {
		return "", fmt.Errorf("settings: read password hash: %w", err)
	}
	return row.PasswordHash.String, nil
}

// CreateExclusionPattern adds an unwanted-file pattern (ADR-53 part 1).
// Builtin is always false here -- only the shipped migration defaults are
// ever marked builtin, so a pattern the user adds is never mistaken for one.
func (c *Cache) CreateExclusionPattern(ctx context.Context, pattern ExclusionPattern) (ExclusionPattern, error) {
	if problems := validateExclusionPattern(pattern.Pattern, pattern.Action, pattern.MediaType,
		pattern.CategoryID, c.categoryExists); len(problems) > 0 {
		return ExclusionPattern{}, problems
	}

	var created settingsdb.ExclusionPattern
	err := c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		row, err := queries.CreateExclusionPattern(ctx, settingsdb.CreateExclusionPatternParams{
			Pattern: pattern.Pattern, Action: pattern.Action, MediaType: sql.NullString{String: pattern.MediaType, Valid: pattern.MediaType != ""},
			CategoryID: nullInt64(pattern.CategoryID), Note: pattern.Note,
			Builtin: 0, Enabled: boolToInt(pattern.Enabled),
		})
		created = row
		return err
	})
	if err != nil {
		return ExclusionPattern{}, fmt.Errorf("settings: create exclusion pattern %q: %w", pattern.Pattern, err)
	}
	return convertExclusionPatterns([]settingsdb.ExclusionPattern{created})[0], nil
}

// UpdateExclusionPattern replaces a pattern's content -- Builtin never
// changes after creation, only what a builtin pattern says and whether it is
// enabled (still editable and removable, per ADR-53's own text).
func (c *Cache) UpdateExclusionPattern(ctx context.Context, id int64, pattern ExclusionPattern) error {
	if _, found := c.Snapshot().ExclusionPattern(id); !found {
		return fmt.Errorf("%w: exclusion pattern %d", ErrNotFound, id)
	}
	if problems := validateExclusionPattern(pattern.Pattern, pattern.Action, pattern.MediaType,
		pattern.CategoryID, c.categoryExists); len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateExclusionPattern(ctx, settingsdb.UpdateExclusionPatternParams{
			Pattern: pattern.Pattern, Action: pattern.Action, MediaType: sql.NullString{String: pattern.MediaType, Valid: pattern.MediaType != ""},
			CategoryID: nullInt64(pattern.CategoryID), Note: pattern.Note,
			Enabled: boolToInt(pattern.Enabled), ID: id,
		})
	})
}

// DeleteExclusionPattern removes a pattern outright, builtin or not -- ADR-53
// is explicit that a shipped default stays "editable and removable", never
// protected from deletion the way an in-use quality profile is.
func (c *Cache) DeleteExclusionPattern(ctx context.Context, id int64) error {
	if _, found := c.Snapshot().ExclusionPattern(id); !found {
		return fmt.Errorf("%w: exclusion pattern %d", ErrNotFound, id)
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteExclusionPattern(ctx, id)
	})
}

// categoryExists adapts Snapshot().Category for validateExclusionPattern's
// own injected lookup, so the validator stays a pure function of its
// arguments rather than reaching into Cache state itself.
func (c *Cache) categoryExists(id int64) bool {
	_, found := c.Snapshot().Category(id)
	return found
}

func boolToInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// administratorIDs lists the administrator accounts.
func (c *Cache) administratorIDs() []int64 {
	var ids []int64
	for _, user := range c.Snapshot().Users() {
		if user.Role == RoleAdmin {
			ids = append(ids, user.ID)
		}
	}
	return ids
}

// UserPreferences reads from the database, not the snapshot: preferences scale with users times screens and only the asking request needs them.
func (c *Cache) UserPreferences(ctx context.Context, userID int64) (map[string]string, error) {
	rows, err := c.queries.ListPreferencesForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("settings: preferences for user %d: %w", userID, err)
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Key] = row.ValueJson
	}
	return out, nil
}

// A preference is a small interface setting: a bounded key and value, and a bounded number per account.
const (
	maxPreferenceBytes    = 8 << 10
	maxPreferencesPerUser = 200
)

var preferenceKey = regexp.MustCompile(`^[a-z][a-z0-9_.:-]{0,95}$`)

// SetUserPreference stores one interface preference. Self-service, like
// SetUserTier: nothing here changes behaviour, only what the caller sees.
func (c *Cache) SetUserPreference(ctx context.Context, userID int64, key, valueJSON string) error {
	if _, found := c.Snapshot().User(userID); !found {
		return fmt.Errorf("%w: user %d", ErrNotFound, userID)
	}
	if !preferenceKey.MatchString(key) {
		return config.Problems{{Path: "key", Value: key, Expectation: "a lower-case key of letters, digits and . _ : -, up to 96 characters"}}
	}
	if !json.Valid([]byte(valueJSON)) {
		return config.Problems{{Path: "value", Value: valueJSON, Expectation: "a JSON value"}}
	}
	if len(valueJSON) > maxPreferenceBytes {
		return config.Problems{{Path: "value", Expectation: fmt.Sprintf("at most %d bytes", maxPreferenceBytes)}}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		// An update of a key already kept is exempt from the count.
		_, err := queries.GetPreference(ctx, settingsdb.GetPreferenceParams{UserID: userID, Key: key})
		if errors.Is(err, sql.ErrNoRows) {
			stored, err := queries.CountPreferencesForUser(ctx, userID)
			if err != nil {
				return err
			}
			if stored >= maxPreferencesPerUser {
				return config.Problems{{Path: "key", Value: key, Expectation: fmt.Sprintf("room for it: an account keeps at most %d preferences", maxPreferencesPerUser)}}
			}
		} else if err != nil {
			return err
		}
		return queries.SetPreference(ctx, settingsdb.SetPreferenceParams{
			UserID: userID, Key: key, ValueJson: valueJSON,
		})
	})
}

// SetCategoryMonitorReleaseTypes chooses which release types a monitored
// artist in this library brings in (2026-09-19). A subscription that names
// its own types overrides this for that one artist.
func (c *Cache) SetCategoryMonitorReleaseTypes(ctx context.Context, id int64, types []string) error {
	if _, found := c.Snapshot().Category(id); !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, id)
	}
	if len(types) == 0 {
		return config.Problems{{
			Path: "monitor_release_types", Expectation: "at least one release type",
		}}
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return putLibrarySetting(ctx, queries, id, MonitorReleaseTypesKey.def.Key, types)
	})
}

// CheckMergeCategory says whether library from can be merged into library into: both exist, of one media type, and
// nothing but its folders and access grants still names from. It changes nothing.
func (c *Cache) CheckMergeCategory(ctx context.Context, from, into int64) error {
	snapshot := c.Snapshot()
	source, found := snapshot.Category(from)
	if !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, from)
	}
	target, found := snapshot.Category(into)
	if !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, into)
	}
	if from == into || source.MediaType != target.MediaType {
		return config.Problems{{Path: "into_category_id", Value: strconv.FormatInt(into, 10), Expectation: "another library of the same media type"}}
	}
	var references []Reference
	if members := len(snapshot.LibraryCategories(from)) - 1; members > 0 && snapshot.LibraryOf(from) == from {
		references = append(references, Reference{Kind: "further media types of the library", Count: int64(members)})
	}
	clash, err := c.queries.CountArrInstancesClashing(ctx, settingsdb.CountArrInstancesClashingParams{
		FromCategoryID: sql.NullInt64{Int64: from, Valid: true}, IntoCategoryID: sql.NullInt64{Int64: into, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("settings: count linked *Arr clashes for category %d: %w", from, err)
	}
	if clash > 0 {
		references = append(references, Reference{Kind: "linked *Arr instances of a kind the target library already links (unlink one first)", Count: clash})
	}
	if len(references) > 0 {
		return &InUseError{Entity: "category", ID: from, References: references}
	}
	return nil
}

// categoryRowCounts names what in settings.db still belongs to a library besides its folders, grants and jobs.
func (c *Cache) categoryRowCounts(ctx context.Context, id int64) ([]Reference, error) {
	nullable := sql.NullInt64{Int64: id, Valid: true}
	folders, err := c.queries.CountDownloadFoldersForCategory(ctx, nullable)
	if err != nil {
		return nil, fmt.Errorf("settings: count download folders for category %d: %w", id, err)
	}
	arrs, err := c.queries.CountArrInstancesForCategory(ctx, nullable)
	if err != nil {
		return nil, fmt.Errorf("settings: count *Arr instances for category %d: %w", id, err)
	}
	lists, err := c.queries.CountImportListsForCategory(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("settings: count import lists for category %d: %w", id, err)
	}
	return countedReferences(Reference{"download folders", folders}, Reference{"linked *Arr instances", arrs},
		Reference{"import lists", lists}), nil
}

// MergeCategory is the settings half of merging library from into library into, after what the library holds has moved:
// its root folders go to into, its access grants are dropped, and the library is removed.
func (c *Cache) MergeCategory(ctx context.Context, from, into int64) error {
	if err := c.CheckMergeCategory(ctx, from, into); err != nil {
		return err
	}
	err := c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := c.queries.WithTx(tx)
		into64, from64 := sql.NullInt64{Int64: into, Valid: true}, sql.NullInt64{Int64: from, Valid: true}
		steps := []func() error{
			func() error {
				return queries.MoveCategoryRootFolders(ctx, settingsdb.MoveCategoryRootFoldersParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error { return queries.DropCategoryRootFolders(ctx, from) },
			func() error { return queries.DropCategoryAccess(ctx, from) },
			func() error {
				return queries.MoveImportLists(ctx, settingsdb.MoveImportListsParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error {
				return queries.RenameLeftoverImportLists(ctx, settingsdb.RenameLeftoverImportListsParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error {
				return queries.MoveDownloadFolders(ctx, settingsdb.MoveDownloadFoldersParams{IntoCategoryID: into64, FromCategoryID: from64})
			},
			func() error {
				return queries.MoveArrInstances(ctx, settingsdb.MoveArrInstancesParams{IntoCategoryID: into64, FromCategoryID: from64})
			},
			func() error {
				return queries.MoveExclusionPatterns(ctx, settingsdb.MoveExclusionPatternsParams{IntoCategoryID: into64, FromCategoryID: from64})
			},
			func() error {
				return queries.MovePlacementAffinity(ctx, settingsdb.MovePlacementAffinityParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error { return queries.DropPlacementAffinity(ctx, from) },
			func() error {
				return queries.MoveMediaServerLibraries(ctx, settingsdb.MoveMediaServerLibrariesParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error {
				return queries.MoveWebhookLibraries(ctx, settingsdb.MoveWebhookLibrariesParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error {
				return queries.MoveRuleLibraries(ctx, settingsdb.MoveRuleLibrariesParams{IntoCategoryID: into, FromCategoryID: from})
			},
			func() error {
				return queries.MoveWebhookInboundLibraries(ctx, settingsdb.MoveWebhookInboundLibrariesParams{IntoCategoryID: into, FromCategoryID: from})
			},
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("settings: merge category %d into %d: %w", from, into, err)
	}
	if err := c.Reload(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	return c.DeleteCategory(ctx, from)
}

// countedReferences keeps the references that count for something.
func countedReferences(all ...Reference) []Reference {
	var kept []Reference
	for _, reference := range all {
		if reference.Count > 0 {
			kept = append(kept, reference)
		}
	}
	return kept
}
