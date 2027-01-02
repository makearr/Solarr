package book

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Catalog is the book module's add and refresh: the shared works.Catalog over the format's providers.
type Catalog struct {
	Service          Service
	Categories       Categories
	DefaultProfileID int64
	// AllowAgain lifts the exclusion of a book a person removed and now adds on purpose; nil lifts nothing.
	AllowAgain func(ctx context.Context, provider, externalID string) error
}

var _ media.Adding = Catalog{}

func (c Catalog) shared() works.Catalog {
	return works.Catalog{Source: catalogSource{c.Service}, Categories: c.Categories, DefaultProfileID: c.DefaultProfileID, AllowAgain: c.AllowAgain, Overrides: c.Service.Desired}
}

// LookupWorks implements media.Adding.
func (c Catalog) LookupWorks(ctx context.Context, lookup media.AddLookup) ([]media.AddCandidate, error) {
	return c.shared().LookupWorks(ctx, lookup)
}

// AddWork implements media.Adding: the book with Readarr's Monitor choice.
func (c Catalog) AddWork(ctx context.Context, request media.AddRequest) (media.AddResult, error) {
	return c.shared().AddWork(ctx, request)
}

// catalogSource is works.Source for a book format.
type catalogSource struct{ service Service }

// Lookup implements works.Source: the sources' books for a title, "Title by Author" or "Author - Title" narrowing it
// to a writer.
func (s catalogSource) Lookup(ctx context.Context, lookup media.AddLookup) ([]media.AddCandidate, error) {
	query := strings.TrimSpace(lookup.Query)
	title, author := query, ""
	if info, ok := parsebook.Parse(query); ok && info.Author != "" && (strings.Contains(query, " by ") || strings.Contains(query, " - ")) {
		title, author = info.Title, info.Author
	}
	// The first source that lists the words asked for answers; one with only other books does not hide the next.
	wanted := foldTitle(title)
	listed := func(hits []Candidate) bool {
		// A source that has only summaries of the book does not hide the next.
		return slices.ContainsFunc(hits, func(hit Candidate) bool {
			return strings.Contains(foldTitle(hit.Title), wanted) && !match.AboutBook(query, hit.Title, hit.Author)
		})
	}
	found, err := s.service.SearchUntil(ctx, lookup.CategoryID, title, author, lookup.Limit, listed)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	// Summaries, guides and companions go below the books; none is dropped.
	about := func(hit Candidate) int {
		if match.AboutBook(query, hit.Title, hit.Author) {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(found, func(a, b Candidate) int { return about(a) - about(b) })
	format := s.service.Format
	candidates := make([]media.AddCandidate, 0, len(found))
	seen := map[[2]string]string{}
	for _, book := range found {
		provider, externalID := format.CandidateID(book.IDs)
		if externalID == "" {
			continue
		}
		// The same book from a later source is one entry; two of one source are two books to choose between.
		key := [2]string{foldTitle(book.Title), parsebook.AuthorKey(book.Author)}
		if first, listed := seen[key]; listed && first != provider {
			continue
		}
		seen[key] = provider
		candidates = append(candidates, media.AddCandidate{
			Kind: format.MediaType, Provider: provider, ExternalID: externalID, Title: book.Title, Subtitle: book.Author,
			Overview: book.Overview, PosterURL: book.Cover, Year: int64(book.Year), Traits: book.Traits,
		})
	}
	return candidates, nil
}

// Held implements works.Source.
func (s catalogSource) Held(ctx context.Context, provider, externalID string) (int64, bool, error) {
	ids, ok := s.service.Format.NamedIDs(provider, externalID)
	if !ok {
		return 0, false, nil
	}
	return s.service.HeldByIDs(ctx, ids)
}

// HeldWorks implements works.HeldAmong: one read per provider for the whole page.
func (s catalogSource) HeldWorks(ctx context.Context, candidates []media.AddCandidate) (map[int]int64, error) {
	format := s.service.Format
	keys := func(candidate media.AddCandidate) []works.Key {
		ids, ok := format.NamedIDs(candidate.Provider, candidate.ExternalID)
		if !ok {
			return nil
		}
		var out []works.Key
		for _, write := range format.idWrites(ids) {
			out = append(out, works.Key{Provider: write.Provider, ExternalID: write.ExternalID})
		}
		return out
	}
	return works.HeldByKeys(ctx, candidates, keys, func(provider string, externalIDs []string) (map[string]int64, error) {
		return s.service.Series.WorksByProviderIDs(ctx, format.MediaType, provider, externalIDs)
	})
}

// Monitor implements works.Source: Readarr's three choices.
func (catalogSource) Monitor() (string, string, func(string) bool) {
	return string(MonitorBook), string(MonitorNone), func(option string) bool { return MonitorOption(option).Valid() }
}

// Add implements works.Source.
func (s catalogSource) Add(ctx context.Context, request works.Add) (media.AddResult, error) {
	format := s.service.Format
	ids, ok := format.NamedIDs(request.Provider, request.ExternalID)
	if !ok {
		return media.AddResult{}, fmt.Errorf("%w: %s %q is not a book id", media.ErrInvalidAdd, request.Provider, request.ExternalID)
	}
	var fallback *Book
	var hint Hint
	if request.Fallback != nil {
		known := ids
		for provider, id := range request.Fallback.ExternalIDs {
			if more, ok := format.NamedIDs(provider, id); ok {
				known = Merge(Book{IDs: known}, Book{IDs: more}).IDs
			}
		}
		hint = Hint{Title: request.Fallback.Title, Author: request.Fallback.Author}
		fallback = &Book{IDs: known, Title: request.Fallback.Title, Year: request.Fallback.Year}
		if request.Fallback.Author != "" {
			fallback.Credits = []Credit{{Name: request.Fallback.Author, Role: RoleAuthor}}
		}
	}
	result, err := s.service.Add(ctx, AddRequest{
		IDs: ids, CategoryID: request.CategoryID, ProfileID: request.ProfileID, Monitor: MonitorOption(request.Option),
		AddedBy: request.AddedBy, Fallback: fallback, Hint: hint,
	})
	if errors.Is(err, ErrNoSource) {
		return media.AddResult{}, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	if err != nil {
		return media.AddResult{}, err
	}
	return media.AddResult{Kind: format.MediaType, WorkID: result.WorkID, Created: result.Created}, nil
}

// Refresh re-reads one book from the sources; monitoring and the person's own fields stay as they are.
func (c Catalog) Refresh(ctx context.Context, categoryID, workID int64) error {
	_, err := c.Service.Refresh(ctx, categoryID, workID)
	if errors.Is(err, ErrNoSource) {
		return fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	return err
}

// NewFiles is the format's media.PlacingFiles, the shared one with the book a person names; an audiobook's queued
// chapters go with the one named.
func NewFiles(resolver Resolver, unidentified library.Unidentified, clock clock.Clock, identity *library.Identity, allowAgain func(ctx context.Context, provider, externalID string) error) works.Files {
	format := resolver.Service.Format
	return works.Files{
		Series: resolver.Service.Series, Categories: resolver.Categories, Unidentified: unidentified, Clock: clock, Identity: identity, AllowAgain: allowAgain, WholeFolder: format.ByFolder,
		Resolve: func(ctx context.Context, categoryID int64, placement media.Placement) (int64, error) {
			ids, ok := format.NamedIDs(placement.Provider, placement.ExternalID)
			if !ok {
				return 0, fmt.Errorf("%w: %s %q is not a book id", media.ErrInvalidAdd, placement.Provider, placement.ExternalID)
			}
			return resolver.ByIDs(ctx, categoryID, ids, placement.Seen)
		},
	}
}
