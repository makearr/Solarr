package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
)

// providerEvidence is how many corrections away from another source suggest the one chosen for the library.
const providerEvidence = 3

// Learned keeps what a person's corrections taught.
type Learned struct{ store *store.Store }

// NewLearned builds it over an open library store.
func NewLearned(opened *store.Store) Learned { return Learned{store: opened} }

// Teaching is one thing a person said about names: they are, or are not, a work.
type Teaching struct {
	CategoryID int64
	// Names are the file, folder or release names the person looked at.
	Names []string
	// Alone are the lone file names, which a refusal of a work of parts speaks for instead of Names.
	Alone                []string
	Provider, ExternalID string
	WorkID               int64
	Title                string
	Refuses              bool
	// Over is the provider of the reading passed over, "" when there was none.
	Over   string
	Origin learned.Origin
}

// WorkPaths is the files of a work, for what a correction of it says of their names.
func (l Learned) WorkPaths(ctx context.Context, workID int64) ([]string, error) {
	paths, err := librarydb.New(l.store.Read()).LearnedWorkPaths(ctx, workID)
	if err != nil {
		return nil, fmt.Errorf("read the files of work %d: %w", workID, err)
	}
	return paths, nil
}

// FolderPaths is the matched files under a folder of a root, by work.
func (l Learned) FolderPaths(ctx context.Context, rootFolderID int64, directory string) (map[int64][]string, error) {
	rows, err := librarydb.New(l.store.Read()).LearnedFolderPaths(ctx, librarydb.LearnedFolderPathsParams{
		RootFolderID: rootFolderID, FromPath: directory + "/", ToPath: directory + "0",
	})
	if err != nil {
		return nil, fmt.Errorf("read the files of a folder: %w", err)
	}
	byWork := map[int64][]string{}
	for _, row := range rows {
		byWork[row.WorkID] = append(byWork[row.WorkID], row.RelPath)
	}
	return byWork, nil
}

// named fills in the title and a provider id of a correction that named the library's work only.
func named(ctx context.Context, queries *librarydb.Queries, c Teaching) (Teaching, error) {
	if c.WorkID == 0 {
		return c, nil
	}
	if c.Title == "" {
		title, err := queries.LearnedWorkTitle(ctx, c.WorkID)
		if err != nil {
			return c, fmt.Errorf("read work %d: %w", c.WorkID, err)
		}
		c.Title = title
	}
	if c.ExternalID == "" {
		ids, err := queries.ListWorkExternalIDs(ctx, c.WorkID)
		if err != nil {
			return c, fmt.Errorf("read the ids of work %d: %w", c.WorkID, err)
		}
		if len(ids) > 0 {
			c.Provider, c.ExternalID = ids[0].Provider, ids[0].ExternalID
		}
	}
	return c, nil
}

// Teach stores what a correction says of each name, replacing what an earlier one said, and suggests a wider rule where
// several agree.
func (l Learned) Teach(ctx context.Context, at time.Time, correction Teaching) error {
	if correction.ExternalID == "" && correction.WorkID == 0 || len(correction.Names) == 0 {
		return nil
	}
	return l.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		correction, err := named(ctx, queries, correction)
		if err != nil {
			return err
		}
		parted := false
		if correction.WorkID != 0 {
			count, err := queries.CountWorkParts(ctx, correction.WorkID)
			if err != nil {
				return fmt.Errorf("count parts of work %d: %w", correction.WorkID, err)
			}
			parted = count > 1
		}
		names := correction.Names
		// Taking one episode back says nothing of the series' other files, whatever folder or stem they share.
		if correction.Refuses && parted && len(correction.Alone) > 0 {
			names = correction.Alone
		}
		for _, name := range names {
			key := learned.NameKey(name)
			if key == "" {
				continue
			}
			keys := []learnedKey{{learned.KindName, key}}
			source, parts := learned.Stems(key)
			switch {
			case correction.Refuses && parted:
				// The exact name only.
			case parted && parts != "":
				keys = append(keys, learnedKey{learned.KindPattern, parts})
			case source != "":
				keys = append(keys, learnedKey{learned.KindPattern, source})
			}
			for _, k := range keys {
				if err := teach(ctx, queries, at, correction, name, k); err != nil {
					return fmt.Errorf("learn %q: %w", name, err)
				}
			}
		}
		if err := suggestAlias(ctx, queries, at, correction); err != nil {
			return err
		}
		return suggestProvider(ctx, queries, at, correction)
	})
}

type learnedKey struct {
	kind learned.Kind
	key  string
}

func teach(ctx context.Context, queries *librarydb.Queries, at time.Time, c Teaching, shown string, k learnedKey) error {
	held, err := queries.LearnedRulesByKey(ctx, []string{k.key})
	if err != nil {
		return err
	}
	elsewhere := 0
	for _, row := range held {
		rule := learnedRule(row)
		if rule.Kind != k.kind {
			continue
		}
		same := rule.Targets(c.Provider, c.ExternalID, c.WorkID)
		if rule.CategoryID == nil {
			// A wider rule that says otherwise loses to the library's own, so it stays.
			continue
		}
		if *rule.CategoryID != c.CategoryID {
			if same && !rule.Refuses && rule.State == learned.StateActive {
				elsewhere++
			}
			continue
		}
		// The newest word wins: what says otherwise, or the same again, goes.
		if same || !c.Refuses && !rule.Refuses {
			if _, err := queries.DeleteLearnedRule(ctx, rule.ID); err != nil {
				return err
			}
		}
	}
	params := librarydb.InsertLearnedRuleParams{
		CategoryID: nullableID(c.CategoryID), Kind: string(k.kind), Key: k.key, Shown: shown, Refuses: flag(c.Refuses),
		Provider: c.Provider, ExternalID: c.ExternalID, WorkID: nullableID(c.WorkID), Title: c.Title, OverProvider: c.Over,
		Origin: string(c.Origin), State: string(learned.StateActive), CreatedAt: at.Unix(),
	}
	if _, err := queries.InsertLearnedRule(ctx, params); err != nil {
		return err
	}
	if c.Refuses || elsewhere == 0 || slices.ContainsFunc(held, func(row librarydb.LearnedRule) bool {
		rule := learnedRule(row)
		return rule.CategoryID == nil && rule.Kind == k.kind && rule.Targets(c.Provider, c.ExternalID, c.WorkID)
	}) {
		return nil
	}
	params.CategoryID, params.State, params.Origin = sql.NullInt64{}, string(learned.StateSuggested), string(learned.OriginSuggestion)
	_, err = queries.InsertLearnedRule(ctx, params)
	return err
}

// suggestAlias asks whether the artist or author a corrected name gave is another name of the work's own.
func suggestAlias(ctx context.Context, queries *librarydb.Queries, at time.Time, c Teaching) error {
	if c.Refuses || c.WorkID == 0 {
		return nil
	}
	maker, err := queries.LearnedMaker(ctx, c.WorkID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	known, err := queries.ListAliasesForPerson(ctx, maker.ID)
	if err != nil {
		return err
	}
	for _, name := range c.Names {
		other := learned.MakerOf(name, c.Title)
		key := learned.NameKey(other)
		if key == "" || slices.ContainsFunc(append(known, maker.Name), func(n string) bool { return normalizedAlias(n) == normalizedAlias(other) }) {
			continue
		}
		rows, err := queries.LearnedRulesByKey(ctx, []string{key})
		if err != nil {
			return err
		}
		if slices.ContainsFunc(rows, func(row librarydb.LearnedRule) bool { return learned.Kind(row.Kind) == learned.KindAlias }) {
			continue
		}
		_, err = queries.InsertLearnedRule(ctx, librarydb.InsertLearnedRuleParams{
			CategoryID: nullableID(c.CategoryID), Kind: string(learned.KindAlias), Key: key, Shown: other, WorkID: nullableID(c.WorkID),
			Title: maker.Name, Origin: string(learned.OriginSuggestion), State: string(learned.StateSuggested), CreatedAt: at.Unix(),
		})
		return err
	}
	return nil
}

// TeachNumbering keeps where a person placed a file whose own numbers say otherwise; a group's newest word wins.
func (l Learned) TeachNumbering(ctx context.Context, at time.Time, rule learned.Rule) error {
	return l.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		rows, err := queries.LearnedRulesByKey(ctx, []string{rule.Key})
		if err != nil {
			return err
		}
		for _, row := range rows {
			old := learnedRule(row)
			if old.Kind == learned.KindNumbering && old.WorkID == rule.WorkID && old.CategoryID != nil && rule.CategoryID != nil && *old.CategoryID == *rule.CategoryID {
				if _, err := queries.DeleteLearnedRule(ctx, old.ID); err != nil {
					return err
				}
			}
		}
		var categoryID int64
		if rule.CategoryID != nil {
			categoryID = *rule.CategoryID
		}
		title, err := queries.LearnedWorkTitle(ctx, rule.WorkID)
		if err != nil {
			return err
		}
		_, err = queries.InsertLearnedRule(ctx, librarydb.InsertLearnedRuleParams{
			CategoryID: nullableID(categoryID), Kind: string(learned.KindNumbering), Key: rule.Key, Shown: rule.Shown,
			WorkID: nullableID(rule.WorkID), Title: title, Origin: string(learned.OriginReview), State: string(learned.StateActive),
			CreatedAt: at.Unix(), PartGroup: int64(rule.PartGroup), Part: int64(rule.Part),
		})
		return err
	})
}

// suggestProvider asks to prefer a source once enough corrections in a library chose it over another.
func suggestProvider(ctx context.Context, queries *librarydb.Queries, at time.Time, c Teaching) error {
	if c.Refuses || c.Provider == "" || c.Over == "" || c.Over == c.Provider {
		return nil
	}
	rows, err := queries.ListLearnedRules(ctx, librarydb.ListLearnedRulesParams{Before: math.MaxInt64, Page: 500})
	if err != nil {
		return err
	}
	// Three corrections of one naming convention say something of the source for such names, not for every name.
	chosen := map[string]map[string]bool{}
	held := map[string]bool{}
	for _, row := range rows {
		rule := learnedRule(row)
		if rule.CategoryID == nil || *rule.CategoryID != c.CategoryID {
			continue
		}
		if rule.Kind == learned.KindProvider && rule.Key == c.Provider {
			held[rule.Shown] = true
		}
		if rule.Kind == learned.KindName && !rule.Refuses && rule.Provider == c.Provider && rule.Over != "" && rule.Over != c.Provider {
			convention := learned.Convention(rule.Key)
			if chosen[convention] == nil {
				chosen[convention] = map[string]bool{}
			}
			chosen[convention][rule.Key] = true
		}
	}
	convention := ""
	for _, one := range slices.Sorted(maps.Keys(chosen)) {
		if len(chosen[one]) >= providerEvidence && !held[one] {
			convention = one
		}
	}
	if convention == "" {
		return nil
	}
	_, err = queries.InsertLearnedRule(ctx, librarydb.InsertLearnedRuleParams{
		CategoryID: nullableID(c.CategoryID), Kind: string(learned.KindProvider), Key: c.Provider, Shown: convention, Provider: c.Provider,
		Origin: string(learned.OriginSuggestion), State: string(learned.StateSuggested), CreatedAt: at.Unix(),
	})
	return err
}

// Lookup is the active rules of a library that any of these keys, or a provider preference, brings to bear.
func (l Learned) Lookup(ctx context.Context, categoryID int64, keys []string) ([]learned.Rule, error) {
	queries := librarydb.New(l.store.Read())
	rows, err := queries.ActiveProviderRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("read learned provider rules: %w", err)
	}
	if len(keys) > 0 {
		named, err := queries.LearnedRulesByKey(ctx, keys)
		if err != nil {
			return nil, fmt.Errorf("read learned rules: %w", err)
		}
		rows = append(rows, slices.DeleteFunc(named, func(row librarydb.LearnedRule) bool { return row.Kind == string(learned.KindProvider) })...)
	}
	rules := make([]learned.Rule, 0, len(rows))
	for _, row := range rows {
		rule := learnedRule(row)
		if rule.State == learned.StateActive && (rule.CategoryID == nil || *rule.CategoryID == categoryID) {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}

// Applied counts a use of each rule.
func (l Learned) Applied(ctx context.Context, at time.Time, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return l.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		for _, id := range ids {
			if err := librarydb.New(tx).MarkLearnedRuleApplied(ctx, librarydb.MarkLearnedRuleAppliedParams{At: at.Unix(), ID: id}); err != nil {
				return fmt.Errorf("mark learned rule %d applied: %w", id, err)
			}
		}
		return nil
	})
}

// List is the rules of a filter, newest first, those below before (0 for the first page).
func (l Learned) List(ctx context.Context, filter learned.Filter, before int64, page int) ([]learned.Rule, error) {
	if before == 0 {
		before = math.MaxInt64
	}
	rows, err := librarydb.New(l.store.Read()).ListLearnedRules(ctx, librarydb.ListLearnedRulesParams{
		Before: before, Page: int64(page), State: string(filter.State), CategoryID: filter.CategoryID, Words: strings.ToLower(filter.Words),
	})
	if err != nil {
		return nil, fmt.Errorf("list learned rules: %w", err)
	}
	rules := make([]learned.Rule, len(rows))
	for index, row := range rows {
		rules[index] = learnedRule(row)
	}
	return rules, nil
}

// Get is one rule.
func (l Learned) Get(ctx context.Context, id int64) (learned.Rule, error) {
	row, err := librarydb.New(l.store.Read()).GetLearnedRule(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return learned.Rule{}, learned.ErrNoRule
	}
	if err != nil {
		return learned.Rule{}, fmt.Errorf("read learned rule %d: %w", id, err)
	}
	return learnedRule(row), nil
}

// Forget undoes a rule: it applies no more.
func (l Learned) Forget(ctx context.Context, id int64) error {
	return l.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := unalias(ctx, queries, id); err != nil {
			return err
		}
		return oneRule(queries.DeleteLearnedRule(ctx, id))
	})
}

// aliasOf is the rule and the person an alias rule speaks of; ok is false for any other rule or a work with no maker.
func aliasOf(ctx context.Context, queries *librarydb.Queries, id int64) (rule learned.Rule, personID int64, ok bool, err error) {
	row, err := queries.GetLearnedRule(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return rule, 0, false, nil
	}
	if err != nil || learned.Kind(row.Kind) != learned.KindAlias {
		return rule, 0, false, err
	}
	rule = learnedRule(row)
	maker, err := queries.LearnedMaker(ctx, rule.WorkID)
	if errors.Is(err, sql.ErrNoRows) {
		return rule, 0, false, nil
	}
	return rule, maker.ID, err == nil, err
}

// unalias takes back the other name a confirmed rule added.
func unalias(ctx context.Context, queries *librarydb.Queries, id int64) error {
	rule, personID, ok, err := aliasOf(ctx, queries, id)
	if !ok {
		return err
	}
	return queries.DeleteCorrectionAlias(ctx, librarydb.DeleteCorrectionAliasParams{PersonID: personID, Alias: rule.Shown})
}

// Answer confirms or refuses a suggested rule.
func (l Learned) Answer(ctx context.Context, id int64, confirm bool) error {
	state := learned.StateRefused
	if confirm {
		state = learned.StateActive
	}
	return l.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		if err := oneRule(queries.SetLearnedRuleState(ctx, librarydb.SetLearnedRuleStateParams{State: string(state), ID: id})); err != nil || !confirm {
			return err
		}
		rule, personID, ok, err := aliasOf(ctx, queries, id)
		if !ok {
			return err
		}
		return queries.AddPersonAlias(ctx, librarydb.AddPersonAliasParams{
			PersonID: personID, Alias: rule.Shown, Normalized: normalizedAlias(rule.Shown), Source: "correction",
		})
	})
}

func oneRule(rows int64, err error) error {
	if err == nil && rows == 0 {
		return learned.ErrNoRule
	}
	return err
}

func learnedRule(row librarydb.LearnedRule) learned.Rule {
	rule := learned.Rule{
		ID: row.ID, Kind: learned.Kind(row.Kind), Key: row.Key, Shown: row.Shown,
		Refuses: row.Refuses != 0, Provider: row.Provider, ExternalID: row.ExternalID, Title: row.Title,
		Over: row.OverProvider, Origin: learned.Origin(row.Origin), State: learned.State(row.State),
		CreatedAt: row.CreatedAt, Applied: row.AppliedCount, AppliedAt: row.AppliedAt,
		PartGroup: int(row.PartGroup), Part: int(row.Part),
	}
	rule.WorkID = row.WorkID.Int64
	if row.CategoryID.Valid {
		rule.CategoryID = &row.CategoryID.Int64
	}
	return rule
}

// Kin says of each candidate what it has in common with the works recognised beside it.
func (l Learned) Kin(ctx context.Context, candidates []model.Identification, others []int64) ([]learned.Tie, error) {
	queries := librarydb.New(l.store.Read())
	works := make([]int64, len(candidates))
	byProvider := map[string][]string{}
	for index, candidate := range candidates {
		switch {
		case candidate.WorkID != nil:
			works[index] = *candidate.WorkID
		case candidate.ExternalID != nil:
			byProvider[candidate.ExternalID.Provider] = append(byProvider[candidate.ExternalID.Provider], candidate.ExternalID.ExternalID)
		}
	}
	for provider, ids := range byProvider {
		encoded, err := json.Marshal(ids)
		if err != nil {
			return nil, err
		}
		rows, err := queries.ListWorkIDsByExternalIDs(ctx, librarydb.ListWorkIDsByExternalIDsParams{Provider: provider, ExternalIds: string(encoded)})
		if err != nil {
			return nil, fmt.Errorf("read the candidates' works: %w", err)
		}
		for _, row := range rows {
			for index, candidate := range candidates {
				if works[index] == 0 && candidate.ExternalID != nil && candidate.ExternalID.Provider == provider && candidate.ExternalID.ExternalID == row.ExternalID {
					works[index] = row.WorkID
				}
			}
		}
	}
	wanted, err := json.Marshal(works)
	if err != nil {
		return nil, err
	}
	beside, err := json.Marshal(others)
	if err != nil {
		return nil, err
	}
	related, err := queries.WorksRelatedTo(ctx, librarydb.WorksRelatedToParams{Works: string(wanted), Others: string(beside)})
	if err != nil {
		return nil, fmt.Errorf("read related works: %w", err)
	}
	made, err := queries.WorksOfTheSameMaker(ctx, librarydb.WorksOfTheSameMakerParams{Works: string(wanted), Others: string(beside)})
	if err != nil {
		return nil, fmt.Errorf("read works of one maker: %w", err)
	}
	parted, err := queries.WorksWithParts(ctx, string(wanted))
	if err != nil {
		return nil, fmt.Errorf("read the works with parts: %w", err)
	}
	ties := make([]learned.Tie, len(candidates))
	for index, work := range works {
		if work != 0 {
			ties[index] = learned.Tie{Work: work, Parted: slices.Contains(parted, work), Related: slices.Contains(related, work), Maker: slices.Contains(made, work)}
		}
	}
	return ties, nil
}
