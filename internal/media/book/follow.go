package book

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
)

const (
	// followBatch bounds what one run adds for one follow in one bounded write; the rest follows on the next run.
	followBatch = 200
)

// Following is a book format's part of a follow, Readarr's author monitoring: the author's books at Open Library, those
// first published from the year of the follow on, or every one for a back-catalogue follow.
type Following struct {
	Authors AuthorWorks
	Catalog Catalog
	// Hardcover lists an author's books as a second source beside Open Library; nil lists none.
	Hardcover interface {
		AuthorBooks(ctx context.Context, name string, limit int) ([]hardcover.AuthorBook, error)
	}
	// Audible lists an audiobook author's titles as a further source; nil lists none, and only a by-folder format asks it.
	Audible interface {
		AuthorProducts(ctx context.Context, name string, limit int) ([]audible.Product, error)
	}
}

// audibleBooksPerFollow bounds what one follow reads from Audible.
const audibleBooksPerFollow = 200

// hardcoverBooksPerFollow bounds what one follow reads from Hardcover.
const hardcoverBooksPerFollow = 500

// FollowLimit implements media.Following.
func (Following) FollowLimit(media.Follow) int {
	return followBatch
}

// FollowCandidates implements media.Following: only an author is followed, since Open Library lists books by author.
func (f Following) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if follow.SubjectType != "person" || (len(follow.Roles) > 0 && !slices.Contains(follow.Roles, RoleAuthor)) || f.Authors.Source == nil {
		return nil, nil
	}
	person, err := f.Authors.People.Person(ctx, follow.SubjectID)
	if err != nil {
		return nil, err
	}
	key, err := f.Authors.authorKey(ctx, person.ID)
	if err != nil {
		return nil, err
	}
	since := 0
	if !follow.BackCatalogue {
		since = time.Unix(follow.CreatedAt, 0).UTC().Year()
	}
	var preferred []string
	if f.Authors.Languages != nil {
		preferred = f.Authors.Languages(follow.CategoryID)
	}
	docs, err := f.Authors.writtenBy(ctx, person.Name, key, authorQuery{since: since, languages: preferred})
	if err != nil {
		return nil, fmt.Errorf("book: follow %s: %w", person.Name, err)
	}
	held := map[string]bool{}
	if titles, err := f.Authors.Reader.TitlesHeld(ctx, f.Authors.Format.MediaType, follow.CategoryID); err == nil {
		for _, one := range titles {
			held[foldTitle(one.Title)] = true
		}
	}
	source := catalogSource{f.Catalog.Service}
	var candidates []media.FollowCandidate
	for _, doc := range docs {
		if since > 0 && doc.FirstPublishYear < since {
			continue
		}
		provider := f.Authors.Format.Provider(ProviderOpenLibrary)
		_, heldByID, err := source.Held(ctx, provider, doc.WorkID())
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, media.FollowCandidate{
			Provider: provider, ExternalID: doc.WorkID(), Title: doc.Title, Year: int64(doc.FirstPublishYear),
			PosterURL: openlibrary.CoverURL(doc.CoverID), Role: RoleAuthor, Held: heldByID || held[foldTitle(doc.Title)],
		})
	}
	if f.Hardcover != nil {
		listed, err := f.Hardcover.AuthorBooks(ctx, person.Name, hardcoverBooksPerFollow)
		// A source that cannot answer leaves the other's list whole; the next sweep asks again.
		if err != nil {
			listed = nil
		}
		var more []media.FollowCandidate
		provider := f.Authors.Format.Provider(ProviderHardcover)
		for _, one := range listed {
			if since > 0 && one.Year < since {
				continue
			}
			id := strconv.FormatInt(one.ID, 10)
			_, heldByID, err := source.Held(ctx, provider, id)
			if err != nil {
				return nil, err
			}
			more = append(more, media.FollowCandidate{
				Provider: provider, ExternalID: id, Title: one.Title, Year: int64(one.Year), Role: RoleAuthor, Held: heldByID || held[foldTitle(one.Title)],
			})
		}
		candidates = works.UnionFollowCandidates(candidates, more)
	}
	if f.Audible != nil && f.Authors.Format.ByFolder {
		more, err := f.audibleCandidates(ctx, person.Name, since, held, source)
		if err != nil {
			return nil, err
		}
		candidates = works.UnionFollowCandidates(candidates, more)
	}
	slices.SortStableFunc(candidates, func(a, b media.FollowCandidate) int { return int(b.Year - a.Year) })
	return candidates, nil
}

// audibleCandidates are the author's audiobooks in Audible's store; a source that cannot answer leaves the others' list whole.
func (f Following) audibleCandidates(ctx context.Context, name string, since int, held map[string]bool, source catalogSource) ([]media.FollowCandidate, error) {
	listed, err := f.Audible.AuthorProducts(ctx, name, audibleBooksPerFollow)
	if err != nil {
		return nil, nil //nolint:nilerr // a source that cannot answer leaves the other lists whole; the next sweep asks again
	}
	provider := f.Authors.Format.Provider(ProviderAudible)
	var out []media.FollowCandidate
	for _, one := range listed {
		released := strings.TrimSpace(one.ReleaseDate)
		year, _ := strconv.Atoi(released[:min(4, len(released))])
		if since > 0 && year > 0 && year < since {
			continue
		}
		_, heldByID, err := source.Held(ctx, provider, one.ASIN)
		if err != nil {
			return nil, err
		}
		out = append(out, media.FollowCandidate{
			Provider: provider, ExternalID: one.ASIN, Title: one.Title, Year: int64(year), PosterURL: one.Cover(), Role: RoleAuthor, Held: heldByID || held[foldTitle(one.Title)],
		})
	}
	return out, nil
}

// AddFollowed implements media.Following: added as the add dialog adds it, monitored, but never past an exclusion.
func (f Following) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	catalog := works.Catalog{Source: catalogSource{f.Catalog.Service}, Categories: f.Catalog.Categories, DefaultProfileID: f.Catalog.DefaultProfileID}
	_, err := catalog.AddWork(ctx, media.AddRequest{
		CategoryID: follow.CategoryID, Kind: f.Authors.Format.MediaType, Provider: candidate.Provider, ExternalID: candidate.ExternalID, Monitored: true,
	})
	return err
}
