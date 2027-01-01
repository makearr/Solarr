package workcatalog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// WorkAdding satisfies apiserver.WorkAdder through the library's type's media.Adding, with the kinds it declares.
type WorkAdding struct {
	Categories settingsview.Categories
	Adding     func(mediaType string) (media.Adding, bool)
	// Describing answers a media type's preview of one lookup result; nil or false leaves it not wired.
	Describing func(mediaType string) (media.Describing, bool)
	// AddKinds answers a media type's declared add kinds, the first being its default.
	AddKinds func(mediaType string) []media.Choice
	// AfterAdd runs once something was added, so the library's counts follow at once; nil does nothing.
	AfterAdd func(ctx context.Context)
	// Suggest names the library a candidate belongs in by the libraries' rules; nil suggests none.
	Suggest func(ctx context.Context, mediaType string, traits media.Traits) (apiserver.LibrarySuggestion, bool, error)
	// Forget drops a recommendation of the added item from every pool; nil does nothing.
	Forget func(ctx context.Context, provider, externalID string) error
	// Placement records the root an add chose; nil ignores the choice.
	Placement *AddPlacement
	Logger    *slog.Logger
	// ListedNames are the names an alias list says a search term stands for; nil knows none.
	ListedNames func(ctx context.Context, mediaType string, categoryID int64, alias string) ([]string, error)
	// KnownNames hands over every name the type's works go by here and on the lists; nil knows none.
	KnownNames func(ctx context.Context, mediaType string, categoryID int64, take func(string)) error
}

// AddPlacement turns the root an add dialog chose into the work's placement affinity, so its first file lands there.
type AddPlacement struct {
	// Titled reads a stored work's title and year.
	Titled   func(ctx context.Context, mediaType string, categoryID, workID int64) (title string, year int64, err error)
	Affinity interface {
		SetPlacementAffinity(ctx context.Context, categoryID int64, affinityKey string, rootFolderID, updatedAt int64) error
	}
	Clock clock.Clock
	// Keys answers a media type's affinity key for a stored work's title and year; a type missing here ignores the choice.
	Keys map[string]func(title string, year int64) string
}

func (p AddPlacement) record(ctx context.Context, mediaType string, categoryID, workID, rootFolderID int64) error {
	keyOf, ok := p.Keys[mediaType]
	if !ok {
		return nil
	}
	title, year, err := p.Titled(ctx, mediaType, categoryID, workID)
	if err != nil {
		return fmt.Errorf("read added work: %w", err)
	}
	key := keyOf(title, year)
	if key == "" {
		return nil
	}
	return p.Affinity.SetPlacementAffinity(ctx, categoryID, key, rootFolderID, p.Clock.Now().Unix())
}

// adder resolves a library's type's add and the kind asked for, the type's first when none is.
func (a WorkAdding) adder(categoryID int64, kind string) (media.Adding, string, error) {
	mediaType, ok := a.Categories.MediaTypeOf(categoryID)
	if !ok {
		return nil, "", apiserver.ErrDiscoverUnsupportedMediaType
	}
	adding, ok := a.Adding(mediaType)
	kinds := a.AddKinds(mediaType)
	if !ok || len(kinds) == 0 {
		return nil, "", apiserver.ErrDiscoverUnsupportedMediaType
	}
	// A title's card names its type ("tv") where the type adds by another word ("series").
	if kind == "" || kind == mediaType {
		return adding, kinds[0].Key, nil
	}
	if !slices.ContainsFunc(kinds, func(choice media.Choice) bool { return choice.Key == kind }) {
		return nil, "", fmt.Errorf("%w: a %s library adds no %s", apiserver.ErrInvalidChoice, mediaType, kind)
	}
	return adding, kind, nil
}

// Lookup searches the library's type's sources.
func (a WorkAdding) Lookup(ctx context.Context, categoryID int64, kind, query string, limit int, catalogueLinks bool) ([]apiserver.AddCandidateRow, error) {
	adding, kind, err := a.adder(categoryID, kind)
	if err != nil {
		return nil, err
	}
	// The looser words share what the first answer leaves of the budget.
	bounded, cancel := context.WithTimeout(ctx, looserBudget)
	defer cancel()
	found, err := adding.LookupWorks(ctx, media.AddLookup{CategoryID: categoryID, Kind: kind, Query: query, Limit: limit, CatalogueLinks: catalogueLinks})
	if err != nil {
		return nil, lookupFailure(err)
	}
	mediaType, _ := a.Categories.MediaTypeOf(categoryID)
	lookup := media.AddLookup{CategoryID: categoryID, Kind: kind, Query: query, Limit: limit, CatalogueLinks: catalogueLinks}
	found = a.withListed(ctx, adding, lookup, mediaType, found)
	var searchedAs string
	if len(found) == 0 && settings.GetLibrary(a.Categories.Cache.Snapshot(), categoryID, settings.FuzzySearchKey) {
		found, searchedAs = a.looser(bounded, adding, lookup, mediaType)
	}
	match.ByQueryFit(found, cmp.Or(searchedAs, query), func(candidate media.AddCandidate) string { return candidate.Title })
	rows := make([]apiserver.AddCandidateRow, len(found))
	for i, candidate := range found {
		rows[i] = apiserver.AddCandidateRow{
			Kind: candidate.Kind, Provider: candidate.Provider, ExternalID: candidate.ExternalID, Title: candidate.Title,
			Subtitle: candidate.Subtitle, Overview: candidate.Overview, PosterURL: candidate.PosterURL, Status: candidate.Status,
			Year: candidate.Year, LibraryID: candidate.LibraryID, Refusal: candidate.Refusal, SearchedAs: searchedAs,
		}
		// A spoken recording a music library refuses goes to an audiobook library: the one its traits fit, else the first.
		if candidate.Refusal == media.RefusalSpokenWord {
			if suggestion, found := a.audiobookLibraryFor(ctx, candidate.Traits); found {
				rows[i].Suggestion = &suggestion
			}
			continue
		}
		if a.Suggest == nil {
			continue
		}
		suggestion, found, err := a.Suggest(ctx, mediaType, candidate.Traits)
		if err != nil {
			return nil, err
		}
		if found {
			rows[i].Suggestion = &suggestion
		}
	}
	return rows, nil
}

const (
	// looserBudget bounds how long a lookup that found nothing keeps asking.
	looserBudget = 6 * time.Second
	// maxAlikeNames bounds how many names Solarr holds are asked for one mistyped term.
	maxAlikeNames = 2
)

// looser asks again, first with names Solarr holds that the typed words resemble, then with fewer words, and says
// which words answered.
func (a WorkAdding) looser(ctx context.Context, adding media.Adding, lookup media.AddLookup, mediaType string) ([]media.AddCandidate, string) {
	typed := lookup.Query
	names, known := a.alikeNames(ctx, mediaType, lookup.CategoryID, typed)
	asked := map[string]bool{strings.ToLower(typed): true}
	ask := func(words string, checked bool) []media.AddCandidate {
		if asked[strings.ToLower(words)] || ctx.Err() != nil {
			return nil
		}
		asked[strings.ToLower(words)] = true
		lookup.Query = words
		found, err := adding.LookupWorks(ctx, lookup)
		if err != nil {
			a.warn(ctx, "looser search failed", err)
			return nil
		}
		// Words picked out of the term can match anything, so their answers have to resemble all of it.
		if checked {
			found = slices.DeleteFunc(found, func(candidate media.AddCandidate) bool {
				_, alike := match.NameAlike(typed, candidate.Title)
				return !alike
			})
		}
		return found
	}
	for _, name := range names {
		if found := ask(name, false); len(found) > 0 {
			return found, name
		}
	}
	for _, words := range releasefacts.LooserQueries(typed) {
		if found := ask(words, !strings.Contains(strings.ToLower(typed), strings.ToLower(words))); len(found) > 0 {
			return found, words
		}
	}
	for _, words := range releasefacts.FewerWords(typed, known) {
		if found := ask(words, true); len(found) > 0 {
			return found, words
		}
	}
	return nil, ""
}

// alikeNames are the closest of the names Solarr holds to the typed words, and whether any of them has a word.
func (a WorkAdding) alikeNames(ctx context.Context, mediaType string, categoryID int64, typed string) ([]string, func(string) bool) {
	type near struct {
		name    string
		penalty float64
	}
	var closest []near
	words := map[string]bool{}
	for _, word := range strings.Fields(strings.ToLower(releasefacts.CleanQuery(typed))) {
		words[word] = false
	}
	known := func(word string) bool { return words[word] }
	if a.KnownNames == nil {
		return nil, func(string) bool { return true }
	}
	pairs := letterPairs(typed)
	have := make(map[[2]rune]bool, len(pairs))
	for _, pair := range pairs {
		have[pair] = true
	}
	err := a.KnownNames(ctx, mediaType, categoryID, func(name string) {
		for _, word := range strings.Fields(strings.ToLower(releasefacts.CleanQuery(name))) {
			if _, typedToo := words[word]; typedToo {
				words[word] = true
			}
		}
		// Reading a name closely is slow and there are very many: one that is far longer or shares few letter pairs cannot pass.
		if len(name) > len(typed)*3/2+8 || strings.EqualFold(name, typed) || !sharesHalf(letterPairs(name), have) {
			return
		}
		penalty, alike := match.NameAlike(typed, name)
		if !alike || slices.ContainsFunc(closest, func(one near) bool { return strings.EqualFold(one.name, name) }) {
			return
		}
		closest = append(closest, near{name, penalty})
		slices.SortStableFunc(closest, func(a, b near) int { return cmp.Compare(a.penalty, b.penalty) })
		closest = closest[:min(len(closest), maxAlikeNames)]
	})
	if err != nil {
		a.warn(ctx, "names not read", err)
	}
	names := make([]string, len(closest))
	for i, one := range closest {
		names[i] = one.name
	}
	return names, known
}

// letterPairs are the neighbouring letters and digits of the words of text.
func letterPairs(text string) [][2]rune {
	var pairs [][2]rune
	previous := ' '
	for _, r := range text {
		r = unicode.ToLower(r)
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			previous = ' '
			continue
		}
		if previous != ' ' {
			pairs = append(pairs, [2]rune{previous, r})
		}
		previous = r
	}
	return pairs
}

func sharesHalf(pairs [][2]rune, have map[[2]rune]bool) bool {
	shared := 0
	for _, pair := range pairs {
		if have[pair] {
			shared++
		}
	}
	return shared*2 >= len(pairs)
}

// withListed adds what the sources answer for the names a list gives the search term; the term's own hits stay first.
func (a WorkAdding) withListed(ctx context.Context, adding media.Adding, lookup media.AddLookup, mediaType string, found []media.AddCandidate) []media.AddCandidate {
	if a.ListedNames == nil {
		return found
	}
	names, err := a.ListedNames(ctx, mediaType, lookup.CategoryID, lookup.Query)
	if err != nil {
		a.warn(ctx, "listed names not read", err)
		return found
	}
	seen := make(map[[2]string]bool, len(found))
	for _, candidate := range found {
		seen[[2]string{candidate.Provider, candidate.ExternalID}] = true
	}
	for _, name := range names {
		lookup.Query = name
		more, err := adding.LookupWorks(ctx, lookup)
		if err != nil {
			a.warn(ctx, "search by a listed name failed", err)
			continue
		}
		for _, candidate := range more {
			if key := [2]string{candidate.Provider, candidate.ExternalID}; !seen[key] {
				seen[key], found = true, append(found, candidate)
			}
		}
	}
	return found
}

func (a WorkAdding) warn(ctx context.Context, message string, err error) {
	if a.Logger != nil {
		a.Logger.WarnContext(ctx, message, slog.Any("error", err))
	}
}

// audiobookLibraryFor is the audiobook library a spoken recording belongs in: the one whose rules its traits fit (Audio drama,
// Children's), else the first audiobook library.
func (a WorkAdding) audiobookLibraryFor(ctx context.Context, traits media.Traits) (apiserver.LibrarySuggestion, bool) {
	audiobooks, registered := settings.SpokenRecordingType()
	if !registered {
		return apiserver.LibrarySuggestion{}, false
	}
	reason := "an audio drama or audiobook is not music"
	if a.Suggest != nil {
		if suggestion, found, err := a.Suggest(ctx, audiobooks, traits); err == nil && found {
			suggestion.Reason = reason
			return suggestion, true
		}
	}
	for _, category := range a.Categories.Cache.Snapshot().Categories() {
		if category.MediaType == audiobooks && category.LibraryID == 0 {
			return apiserver.LibrarySuggestion{CategoryID: category.ID, Name: category.Name, Reason: reason}, true
		}
	}
	return apiserver.LibrarySuggestion{}, false
}

// Describe asks the library's type to describe one lookup result; one with nothing to describe answers an empty preview.
func (a WorkAdding) Describe(ctx context.Context, categoryID int64, kind, provider, externalID string) (apiserver.WorkPreviewRow, error) {
	_, kind, err := a.adder(categoryID, kind)
	if err != nil {
		return apiserver.WorkPreviewRow{}, err
	}
	mediaType, _ := a.Categories.MediaTypeOf(categoryID)
	var describing media.Describing
	ok := false
	if a.Describing != nil {
		describing, ok = a.Describing(mediaType)
	}
	// Only the type's works have a preview; its other kinds are people, added from what the search answered.
	if !ok || kind != a.AddKinds(mediaType)[0].Key {
		return apiserver.WorkPreviewRow{}, nil
	}
	preview, err := describing.DescribeWork(ctx, media.DescribeRequest{CategoryID: categoryID, Kind: kind, Provider: provider, ExternalID: externalID})
	if errors.Is(err, media.ErrNotWired) {
		return apiserver.WorkPreviewRow{}, nil
	}
	if err != nil {
		return apiserver.WorkPreviewRow{}, notWired(err)
	}
	row := apiserver.WorkPreviewRow{
		Title: preview.Title, Subtitle: preview.Subtitle, Tagline: preview.Tagline, Overview: preview.Overview, PosterURL: preview.PosterURL,
		Status: preview.Status, Year: preview.Year, Genres: preview.Genres,
	}
	for _, fact := range preview.Facts {
		row.Facts = append(row.Facts, apiserver.PreviewFactRow{Key: fact.Key, Value: fact.Value})
	}
	for _, rating := range preview.Ratings {
		row.Ratings = append(row.Ratings, apiserver.PreviewRatingRow{Provider: rating.Provider, Score: rating.Score, Votes: rating.Votes})
	}
	for _, person := range preview.People {
		row.People = append(row.People, apiserver.PreviewPersonRow{Name: person.Name, Role: person.Role, Character: person.Character, ImageURL: person.ImageURL})
	}
	for _, group := range preview.Groups {
		out := apiserver.PreviewGroupRow{Number: group.Number, Title: group.Title}
		for _, part := range group.Parts {
			out.Parts = append(out.Parts, apiserver.PreviewPartRow{Number: part.Number, Title: part.Title, Date: part.Date, DurationSec: part.DurationSec})
		}
		row.Groups = append(row.Groups, out)
	}
	return row, nil
}

// Add adds one candidate through the library's type.
func (a WorkAdding) Add(ctx context.Context, request apiserver.AddWorkRequest) (apiserver.AddWorkResult, error) {
	adding, kind, err := a.adder(request.CategoryID, request.Kind)
	if err != nil {
		return apiserver.AddWorkResult{}, err
	}
	result, err := adding.AddWork(ctx, media.AddRequest{
		CategoryID: request.CategoryID, UserID: request.UserID, Kind: kind, Provider: request.Provider, ExternalID: request.ExternalID,
		Monitored: request.Monitored, Option: request.MonitorOption, Specials: request.Specials, ProfileID: request.ProfileID, Search: request.Search, RootFolderID: request.RootFolderID,
	})
	if err != nil {
		return apiserver.AddWorkResult{}, notWired(err)
	}
	if mediaType, found := a.Categories.MediaTypeOf(request.CategoryID); found && a.Placement != nil && request.RootFolderID != nil && result.WorkID != 0 {
		if err := a.Placement.record(ctx, mediaType, request.CategoryID, result.WorkID, *request.RootFolderID); err != nil {
			a.Logger.Warn("the root folder chosen for an added work was not recorded", slog.Int64("work_id", result.WorkID), slog.Any("error", err))
		}
	}
	if a.Forget != nil {
		if err := a.Forget(ctx, request.Provider, request.ExternalID); err != nil {
			a.Logger.Warn("an added work stays among the recommendations", slog.Int64("work_id", result.WorkID), slog.Any("error", err))
		}
	}
	if a.AfterAdd != nil {
		a.AfterAdd(ctx)
	}
	return apiserver.AddWorkResult{Kind: result.Kind, WorkID: result.WorkID, PersonID: result.PersonID, Searching: result.Searching}, nil
}

// lookupFailure is notWired for a lookup, where an error no sentinel names means the provider did not answer; it names the provider.
func lookupFailure(err error) error {
	if !errors.Is(err, media.ErrNotWired) && !errors.Is(err, media.ErrUnknownCandidate) && !errors.Is(err, media.ErrInvalidAdd) &&
		!errors.Is(err, media.ErrQueryTooShort) && !errors.Is(err, media.ErrSourceUnavailable) {
		return fmt.Errorf("%w: %w", apiserver.ErrSeriesSourceUnavailable, err)
	}
	return notWired(err)
}

func notWired(err error) error {
	switch {
	case errors.Is(err, media.ErrNotWired):
		return apiserver.ErrDiscoverUnsupportedMediaType
	case errors.Is(err, media.ErrSourceUnavailable):
		return fmt.Errorf("%w: %w", apiserver.ErrSeriesSourceUnavailable, err)
	case errors.Is(err, media.ErrUnknownCandidate):
		return fmt.Errorf("%w: %w", apiserver.ErrCandidateNotFound, err)
	case errors.Is(err, media.ErrSpokenWord):
		return apiserver.ErrAddSpokenWord
	case errors.Is(err, media.ErrInvalidAdd):
		return fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	case errors.Is(err, media.ErrQueryTooShort):
		return fmt.Errorf("%w: %w", apiserver.ErrQueryTooShort, err)
	}
	return err
}
