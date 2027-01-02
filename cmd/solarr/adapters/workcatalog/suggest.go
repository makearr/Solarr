package workcatalog

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/importjob"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/language"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// Suggester answers which library a work belongs in by the libraries' rules (plan 10-libraries L5, ADR-56): a library
// that can hold its type and admits its rating, whose rule matching the most facts wins, its priority breaking ties.
type Suggester struct {
	Registry *media.Registry
	Settings *settings.Cache
	People   library.People
	Works    library.Works
	// Unidentified and FitFile let a library's own waiting files vote for a type it does not hold; both nil leaves that out.
	Unidentified library.Unidentified
	// Identity tells a work already held from a new one, for RouteImport; its zero value is never asked without External.
	Identity library.Identity
	// FitFile is how well a file suits a media type on the import scale (0 not at all, 1 decisively).
	FitFile func(mediaType, relPath string) float64
	// ScreenType and ScreenPath let a library's works whose file names the screening type claims be listed as belonging
	// to its library; Paths reads one file path per work. Any nil leaves the screen out.
	ScreenType string
	ScreenPath func(ctx context.Context, relPath string, identified bool) string
	Paths      func(ctx context.Context, categoryID int64) (map[int64]string, error)
	// Now is the clock a Keep is stamped by.
	Now func() int64
}

// facts are what a suggestion reads of a work, from a lookup or from what the library holds.
type facts struct {
	genres    map[string]bool
	language  string
	countries []string
	aniList   bool
	// ratingAge is the youngest age its certification admits; ratingKnown false leaves the rating limits out.
	ratingAge   int64
	ratingKnown bool
	// title and leadName are what a keyword is looked for in; unmatched says no metadata source knows the work.
	title, leadName string
	unmatched       bool
}

// ForCandidate is the library a looked-up work of the media type belongs in; false when no library's rule says.
func (s Suggester) ForCandidate(ctx context.Context, mediaType string, traits media.Traits) (apiserver.LibrarySuggestion, bool, error) {
	module, found := s.Registry.Module(media.Key(mediaType))
	if !found {
		return apiserver.LibrarySuggestion{}, false, nil
	}
	genres, err := s.People.GenreTree(ctx, module.Descriptor().GenreTree.Key, traits.Genres)
	if err != nil {
		return apiserver.LibrarySuggestion{}, false, err
	}
	known := facts{genres: genres, language: traits.OriginalLanguage, countries: traits.OriginCountries, aniList: traits.AniList, ratingAge: -1}
	if rating, ok := media.Capability[media.Rating](s.Registry, media.Key(mediaType)); ok && traits.Rating != "" {
		known.ratingAge, known.ratingKnown = -1, true
		if age, read := rating.RatingAge(traits.Rating); read {
			known.ratingAge = age
		}
	}
	suggestion, score := s.best(s.Settings.Snapshot(), mediaType, known)
	return suggestion, score > 0, nil
}

// Admits says a work of the traits belongs in the library: a library of a kind with rules takes what its rules name.
func (s Suggester) Admits(ctx context.Context, category settings.Category, traits media.Traits) (bool, error) {
	snapshot := s.Settings.Snapshot()
	if len(s.KindRules(category.MediaType, category.Kind)) == 0 {
		return true, nil
	}
	module, found := s.Registry.Module(media.Key(category.MediaType))
	if !found {
		return true, nil
	}
	genres, err := s.People.GenreTree(ctx, module.Descriptor().GenreTree.Key, traits.Genres)
	if err != nil {
		return false, err
	}
	known := facts{genres: genres, language: traits.OriginalLanguage, countries: traits.OriginCountries, aniList: traits.AniList, ratingAge: -1}
	return bestRule(s.rulesOf(snapshot, category), known) != nil, nil
}

// RouteImport is the library of the type an identified unit of a Best match import goes to: the one already holding
// the work, else the one whose rules its facts fit; 0 when neither says.
func (s Suggester) RouteImport(ctx context.Context, mediaType string, unit batch.Facts) (int64, error) {
	snapshot := s.Settings.Snapshot()
	if unit.External != nil {
		known, found, err := s.Identity.KnownWork(ctx, unit.External.Provider, unit.External.ExternalID)
		if err != nil {
			return 0, err
		}
		if found {
			held, err := s.Works.CategoriesOfWork(ctx, known.WorkID)
			if err != nil {
				return 0, err
			}
			var winner int64
			for _, id := range held {
				category, ok := snapshot.Category(id)
				if ok && category.MediaType == mediaType && (winner == 0 || s.rank(snapshot, snapshot.LibraryOf(id)) < s.rank(snapshot, snapshot.LibraryOf(winner))) {
					winner = id
				}
			}
			if winner != 0 {
				return winner, nil
			}
		}
	}
	module, found := s.Registry.Module(media.Key(mediaType))
	if !found {
		return 0, nil
	}
	genres, err := s.People.GenreTree(ctx, module.Descriptor().GenreTree.Key, unit.Genres)
	if err != nil {
		return 0, err
	}
	// An import knows no certification, so the unit counts as unrated against a library's maximum rating.
	suggestion, score := s.best(snapshot, mediaType, facts{genres: genres, title: unit.Title, leadName: unit.Artist, ratingAge: -1, ratingKnown: true})
	if score == 0 {
		return 0, nil
	}
	return suggestion.CategoryID, nil
}

// best is the library of the type the facts fit best, with how many facts its winning rule matched (0 for none).
func (s Suggester) best(snapshot *settings.Snapshot, mediaType string, known facts) (apiserver.LibrarySuggestion, int) {
	var winner settings.Category
	var winning []settings.RuleCondition
	for _, category := range snapshot.Categories() {
		if category.MediaType != mediaType || known.ratingKnown && !category.AdmitsAge(known.ratingAge) {
			continue
		}
		matched := bestRule(s.rulesOf(snapshot, category), known)
		if matched == nil {
			continue
		}
		if len(matched) > len(winning) || len(matched) == len(winning) && s.preferred(snapshot, known, category, winner) {
			winner, winning = category, matched
		}
	}
	if winning == nil {
		return apiserver.LibrarySuggestion{}, 0
	}
	return apiserver.LibrarySuggestion{CategoryID: winner.ID, Name: winner.Name, Reason: reasonOf(winning)}, len(winning)
}

// preferred says a tied candidate beats the current winner: a library limited to children's ages for a work made for
// children, else the better-ranked one.
func (s Suggester) preferred(snapshot *settings.Snapshot, known facts, candidate, winner settings.Category) bool {
	if known.forChildren() && kidsLibrary(candidate) != kidsLibrary(winner) {
		return kidsLibrary(candidate)
	}
	return s.rank(snapshot, snapshot.LibraryOf(candidate.ID)) < s.rank(snapshot, snapshot.LibraryOf(winner.ID))
}

// kidsMaxAge is the highest age limit that makes a library a children's one.
const kidsMaxAge = 12

func kidsLibrary(category settings.Category) bool {
	return category.MaxAge != nil && *category.MaxAge <= kidsMaxAge
}

// forChildren says the work's genres name it as made for children.
func (f facts) forChildren() bool { return f.genres["children's"] || f.genres["kids"] }

func (s Suggester) rank(snapshot *settings.Snapshot, categoryID int64) int64 {
	if category, found := snapshot.Category(categoryID); found {
		return category.PriorityRank
	}
	return 1 << 31
}

// rulesOf is a library's own rules, else its kind's shipped ones; a further media type follows its library, a further
// kind of the library's own type (a section) has its own.
func (s Suggester) rulesOf(snapshot *settings.Snapshot, category settings.Category) []settings.LibraryRule {
	head := category
	if first, found := snapshot.Category(snapshot.LibraryOf(category.ID)); found && first.MediaType != category.MediaType {
		head = first
	}
	if head.Rules != nil {
		return head.Rules
	}
	return s.KindRules(category.MediaType, cmp.Or(head.Kind, category.Kind))
}

// GeneralLibraryFitsBetter says the category is a specialised library (its kind has rules) while another library of the
// type takes everything its rules leave over: an item no rule claims belongs in that one, not here.
func (s Suggester) GeneralLibraryFitsBetter(category settings.Category) bool {
	snapshot := s.Settings.Snapshot()
	if len(s.rulesOf(snapshot, category)) == 0 {
		return false
	}
	for _, other := range snapshot.Categories() {
		if other.ID != category.ID && other.MediaType == category.MediaType && len(s.rulesOf(snapshot, other)) == 0 {
			return true
		}
	}
	return false
}

// KindRules are the rules a media type ships for a kind of library.
func (s Suggester) KindRules(mediaType, kind string) []settings.LibraryRule {
	for _, declared := range (MediaTypes{Registry: s.Registry}).descriptor(mediaType).Kinds {
		if declared.Key == kind {
			return declared.Rules
		}
	}
	return nil
}

// bestRule is the matching rule with the most conditions, nil when none matches.
func bestRule(rules []settings.LibraryRule, known facts) []settings.RuleCondition {
	var best []settings.RuleCondition
	for _, rule := range rules {
		if len(rule.Conditions) > len(best) && matches(rule, known) {
			best = rule.Conditions
		}
	}
	return best
}

func matches(rule settings.LibraryRule, known facts) bool {
	for _, condition := range rule.Conditions {
		value := strings.ToLower(strings.TrimSpace(condition.Value))
		switch condition.Field {
		case settings.RuleGenre:
			if !known.genres[value] {
				return false
			}
		case settings.RuleLanguage:
			if !language.Same(known.language, value) {
				return false
			}
		case settings.RuleCountry:
			if !slices.ContainsFunc(known.countries, func(country string) bool { return sameCountry(country, value) }) {
				return false
			}
		case settings.RuleAniList:
			if !known.aniList {
				return false
			}
		case settings.RuleKeyword:
			if !hasWords(known.title, value) && !hasWords(known.leadName, value) {
				return false
			}
		case settings.RuleUnmatched:
			if !known.unmatched {
				return false
			}
		default:
			return false
		}
	}
	return len(rule.Conditions) > 0
}

// hasWords says text holds the phrase as whole words, ignoring case and punctuation ("art" is not in "Heart").
func hasWords(text, phrase string) bool {
	split := func(s string) string {
		words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' })
		return " " + strings.Join(words, " ") + " "
	}
	want := split(phrase)
	return strings.TrimSpace(want) != "" && strings.Contains(split(text), want)
}

// sameCountry compares two country codes, a two-letter one equal to its three-letter one ("jp" and "jpn").
func sameCountry(have, want string) bool {
	have, want = strings.ToLower(strings.TrimSpace(have)), strings.ToLower(want)
	return have != "" && (have == want || countryCodes[want] == have || countryCodes[have] == want)
}

// countryCodes are the three-letter codes of the two-letter ones rules are written in.
var countryCodes = map[string]string{"jp": "jpn", "us": "usa", "gb": "gbr", "kr": "kor", "cn": "chn", "de": "deu", "fr": "fra"}

// reasonOf says why a rule matched, in its conditions' words: "Animation, language ja".
func reasonOf(conditions []settings.RuleCondition) string {
	parts := make([]string, len(conditions))
	for i, condition := range conditions {
		switch condition.Field {
		case settings.RuleGenre:
			parts[i] = condition.Value
		case settings.RuleLanguage:
			parts[i] = "original language " + condition.Value
		case settings.RuleCountry:
			parts[i] = "from " + strings.ToUpper(condition.Value)
		case settings.RuleAniList:
			parts[i] = "on AniList"
		case settings.RuleKeyword:
			parts[i] = "named " + condition.Value
		case settings.RuleUnmatched:
			parts[i] = "no metadata match"
		}
	}
	return strings.Join(parts, ", ")
}

// Check lists a library's works whose rules point to another library, and the kinds of library that do not exist yet
// although works it holds would go there (plan 10-libraries L5).
func (s Suggester) Check(ctx context.Context, categoryID int64) (apiserver.LibraryCheck, error) {
	snapshot := s.Settings.Snapshot()
	var result apiserver.LibraryCheck
	missing := map[string]*apiserver.MissingKind{}
	// A work in two categories of the library is one suggestion.
	seen := map[int64]bool{}
	for _, category := range snapshot.LibraryCategories(categoryID) {
		works, err := s.Works.TraitsInCategory(ctx, category.ID)
		if err != nil {
			return apiserver.LibraryCheck{}, err
		}
		claimed, err := s.Screened(ctx, category, works)
		if err != nil {
			return apiserver.LibraryCheck{}, err
		}
		own := s.rulesOf(snapshot, category)
		for _, work := range works {
			if seen[work.WorkID] {
				continue
			}
			seen[work.WorkID] = true
			if suggestion, isClaimed := claimed[work.WorkID]; isClaimed {
				result.Misplaced = append(result.Misplaced, apiserver.MisplacedWork{
					WorkID: work.WorkID, Title: work.Title, MediaType: work.MediaType, FromCategoryID: category.ID, Suggestion: suggestion,
				})
				continue
			}
			known := factsOf(work)
			suggestion, score := s.best(snapshot, work.MediaType, known)
			if score > len(bestRule(own, known)) && suggestion.CategoryID != category.ID {
				result.Misplaced = append(result.Misplaced, apiserver.MisplacedWork{
					WorkID: work.WorkID, Title: work.Title, MediaType: work.MediaType, FromCategoryID: category.ID, Suggestion: suggestion,
				})
			}
			s.countMissingKinds(snapshot, work.MediaType, known, missing)
		}
	}
	kept, err := s.Works.KeptWorkIDs(ctx)
	if err != nil {
		return apiserver.LibraryCheck{}, err
	}
	isKept := make(map[int64]bool, len(kept))
	for _, workID := range kept {
		isKept[workID] = true
	}
	result.Misplaced = slices.DeleteFunc(result.Misplaced, func(work apiserver.MisplacedWork) bool { return isKept[work.WorkID] })
	for _, kind := range missing {
		result.MissingKinds = append(result.MissingKinds, *kind)
	}
	slices.SortFunc(result.MissingKinds, func(a, b apiserver.MissingKind) int {
		return cmp.Or(cmp.Compare(b.Works, a.Works), cmp.Compare(a.MediaType, b.MediaType), cmp.Compare(a.Kind, b.Kind))
	})
	return result, nil
}

// factsOf is what the rules read of a work the library holds.
func factsOf(work library.WorkTraits) facts {
	known := facts{
		genres: work.Genres, language: work.Language, aniList: work.AniList, ratingAge: work.RatingAge, ratingKnown: true,
		title: work.Title, leadName: work.LeadName, unmatched: !work.Matched,
	}
	if work.Country != "" {
		known.countries = []string{work.Country}
	}
	return known
}

// Screened is the works of a library of another type whose file names the screening type claims, each with the library
// of that type it belongs in; empty without such a library.
func (s Suggester) Screened(ctx context.Context, category settings.Category, works []library.WorkTraits) (map[int64]apiserver.LibrarySuggestion, error) {
	snapshot := s.Settings.Snapshot()
	targets := snapshot.CategoryIDsOf(s.ScreenType)
	if s.ScreenPath == nil || s.Paths == nil || len(targets) == 0 || category.MediaType == s.ScreenType {
		return nil, nil
	}
	target, found := snapshot.Category(targets[0])
	if !found {
		return nil, nil
	}
	paths, err := s.Paths(ctx, category.ID)
	if err != nil {
		return nil, err
	}
	identified := make(map[int64]bool, len(works))
	for _, work := range works {
		identified[work.WorkID] = work.Matched
	}
	claimed := map[int64]apiserver.LibrarySuggestion{}
	for workID, relPath := range paths {
		if why := s.ScreenPath(ctx, relPath, identified[workID]); why != "" {
			claimed[workID] = apiserver.LibrarySuggestion{CategoryID: target.ID, Name: target.Name, Reason: why}
		}
	}
	return claimed, nil
}

// countMissingKinds counts the work toward each kind of library its type ships rules for, matches, and has none of.
func (s Suggester) countMissingKinds(snapshot *settings.Snapshot, mediaType string, known facts, missing map[string]*apiserver.MissingKind) {
	for _, kind := range (MediaTypes{Registry: s.Registry}).descriptor(mediaType).Kinds {
		if len(kind.Rules) == 0 || bestRule(kind.Rules, known) == nil || s.hasKind(snapshot, mediaType, kind.Key) {
			continue
		}
		key := mediaType + "/" + kind.Key
		if missing[key] == nil {
			missing[key] = &apiserver.MissingKind{MediaType: mediaType, Kind: kind.Key, Label: kind.Label}
		}
		missing[key].Works++
	}
}

// hasKind says a library of the type and kind exists, its own kind or its library's.
func (s Suggester) hasKind(snapshot *settings.Snapshot, mediaType, kind string) bool {
	for _, category := range snapshot.Categories() {
		if category.MediaType != mediaType {
			continue
		}
		head, _ := snapshot.Category(snapshot.LibraryOf(category.ID))
		if category.Kind == kind || head.Kind == kind {
			return true
		}
	}
	return false
}

// ImportLibraries are every library a Best match import may route to: general where neither rules nor a rating limit
// narrow it, so a unit no work is known for yet goes to the library that takes anything of its type.
func (s Suggester) ImportLibraries() []importjob.Library {
	snapshot := s.Settings.Snapshot()
	categories := snapshot.Categories()
	libraries := make([]importjob.Library, len(categories))
	for i, category := range categories {
		libraries[i] = importjob.Library{
			CategoryID: category.ID, LibraryID: snapshot.LibraryOf(category.ID), MediaType: category.MediaType, Rank: s.rank(snapshot, snapshot.LibraryOf(category.ID)),
			General: len(s.rulesOf(snapshot, category)) == 0 && category.MaxAge == nil,
		}
	}
	return libraries
}

// SuggestTypes names the media types a library does not hold yet although works that sit in other libraries match its
// rules: an Anime library of series asked for the anime films a general movie library holds. The same facts and rules
// as Check, read the other way round; a type whose kind carries no rules is never suggested from data.
func (s Suggester) SuggestTypes(ctx context.Context, libraryID int64) ([]apiserver.TypeSuggestion, error) {
	snapshot := s.Settings.Snapshot()
	head, found := snapshot.Category(snapshot.LibraryOf(libraryID))
	if !found {
		return nil, nil
	}
	held := map[string]bool{}
	for _, member := range snapshot.LibraryCategories(head.ID) {
		held[member.MediaType] = true
	}
	matched := map[string]*apiserver.TypeSuggestion{}
	for _, category := range snapshot.Categories() {
		if held[category.MediaType] || snapshot.LibraryOf(category.ID) == head.ID {
			continue
		}
		rules := head.Rules
		if rules == nil {
			rules = s.KindRules(category.MediaType, head.Kind)
		}
		if len(rules) == 0 {
			continue
		}
		works, err := s.Works.TraitsInCategory(ctx, category.ID)
		if err != nil {
			return nil, err
		}
		for _, work := range works {
			known := factsOf(work)
			if bestRule(rules, known) == nil {
				continue
			}
			if matched[category.MediaType] == nil {
				kind := ""
				if s.kindDeclared(category.MediaType, head.Kind) {
					kind = head.Kind
				}
				matched[category.MediaType] = &apiserver.TypeSuggestion{MediaType: category.MediaType, Kind: kind, FromLibrary: category.Name}
			}
			matched[category.MediaType].Works++
		}
	}
	files, err := s.typesOfOwnFiles(ctx, snapshot, head, held)
	if err != nil {
		return nil, err
	}
	for mediaType, count := range files {
		if matched[mediaType] == nil {
			kind := ""
			if s.kindDeclared(mediaType, head.Kind) {
				kind = head.Kind
			}
			matched[mediaType] = &apiserver.TypeSuggestion{MediaType: mediaType, Kind: kind}
		}
		matched[mediaType].Files = count
	}
	result := make([]apiserver.TypeSuggestion, 0, len(matched))
	for _, suggestion := range matched {
		result = append(result, *suggestion)
	}
	slices.SortFunc(result, func(a, b apiserver.TypeSuggestion) int {
		return cmp.Or(int(b.Works+b.Files-a.Works-a.Files), strings.Compare(a.MediaType, b.MediaType))
	})
	return result, nil
}

func (s Suggester) kindDeclared(mediaType, kind string) bool {
	return slices.ContainsFunc((MediaTypes{Registry: s.Registry}).descriptor(mediaType).Kinds, func(declared media.LibraryKind) bool { return declared.Key == kind })
}

// ownFileScan bounds how many waiting files of a library are asked about one suggestion.
const ownFileScan = 2000

// fitFloor is the fit a file needs for a type it is not held under to count: what the import router calls likely.
const fitFloor = 0.6

// typesOfOwnFiles counts the files waiting in the library's own folders that suit a media type it does not hold better
// than any type it does, by the same fit the import router uses.
func (s Suggester) typesOfOwnFiles(ctx context.Context, snapshot *settings.Snapshot, head settings.Category, held map[string]bool) (map[string]int64, error) {
	if s.FitFile == nil {
		return nil, nil
	}
	var roots []int64
	for _, member := range snapshot.LibraryCategories(head.ID) {
		for _, root := range snapshot.RootFoldersForCategory(member.ID) {
			if !slices.Contains(roots, root.ID) {
				roots = append(roots, root.ID)
			}
		}
	}
	if len(roots) == 0 {
		return nil, nil
	}
	var offered []string
	for _, descriptor := range s.Registry.Descriptors() {
		if !held[string(descriptor.Key)] {
			offered = append(offered, string(descriptor.Key))
		}
	}
	counts := map[string]int64{}
	var after paginate.Cursor
	for scanned := 0; scanned < ownFileScan; {
		rows, err := s.Unidentified.List(ctx, roots, after, 200)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			ownFit := 0.0
			for mediaType := range held {
				ownFit = max(ownFit, s.FitFile(mediaType, row.RelPath))
			}
			bestType, bestFit := "", ownFit
			for _, mediaType := range offered {
				if fit := s.FitFile(mediaType, row.RelPath); fit >= fitFloor && fit > bestFit {
					bestType, bestFit = mediaType, fit
				}
			}
			if bestType != "" {
				counts[bestType]++
			}
		}
		scanned += len(rows)
		last := rows[len(rows)-1]
		after = paginate.Cursor{Sort: last.FirstSeenAt, ID: last.MediaObjectID}
	}
	return counts, nil
}

// Keep implements apiserver.LibrarySuggester: the works' files stay in their library, and Check says nothing more of them.
func (s Suggester) Keep(ctx context.Context, workIDs []int64) error {
	return s.Works.KeepWorksInPlace(ctx, workIDs, settingsview.Instant(s.Now))
}

// Unkeep implements apiserver.LibrarySuggester.
func (s Suggester) Unkeep(ctx context.Context, workIDs []int64) error {
	return s.Works.ForgetKeptWorks(ctx, workIDs)
}

// Kept implements apiserver.LibrarySuggester.
func (s Suggester) Kept(ctx context.Context, libraryID int64, after paginate.Cursor, limit int64) ([]apiserver.KeptWork, error) {
	var categories []int64
	for _, category := range s.Settings.Snapshot().LibraryCategories(libraryID) {
		categories = append(categories, category.ID)
	}
	rows, err := s.Works.ListKeptWorks(ctx, categories, after, limit)
	if err != nil {
		return nil, err
	}
	out := make([]apiserver.KeptWork, len(rows))
	for i, row := range rows {
		out[i] = apiserver.KeptWork{WorkID: row.WorkID, CategoryID: row.CategoryID, KeptAt: row.KeptAt, Title: row.Title, MediaType: row.MediaType}
	}
	return out, nil
}
