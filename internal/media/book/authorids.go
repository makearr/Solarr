package book

import (
	"context"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
)

// authorRemoteIDs maps the sites Open Library lists an author's ids at to the provider names a person keeps them under.
var authorRemoteIDs = map[string]string{
	"goodreads": "goodreads:author", "viaf": "viaf", "imdb": "imdb", "isfdb": "isfdb:author", "storygraph": "storygraph:author",
}

// AuthorProfiles gives a book author the ids Open Library knows them by elsewhere, so the author's page links to them.
type AuthorProfiles struct {
	People library.People
	Source interface {
		Author(ctx context.Context, authorID string) (openlibrary.Author, error)
	}
}

// Read implements the person details step: nothing for a person never credited as an Open Library author.
func (a AuthorProfiles) Read(ctx context.Context, personID int64) error {
	if a.Source == nil {
		return nil
	}
	key, found, err := a.People.ExternalIDFor(ctx, personID, ProviderOpenLibraryAuthor)
	if err != nil || !found || key == "" {
		return err
	}
	author, err := a.Source.Author(ctx, key)
	if err != nil {
		return err
	}
	survivor := personID
	if qid := strings.TrimSpace(author.RemoteIDs["wikidata"]); qid != "" {
		if survivor, err = a.People.LinkWikidata(ctx, personID, qid); err != nil {
			return err
		}
	}
	for site, provider := range authorRemoteIDs {
		if id := strings.TrimSpace(author.RemoteIDs[site]); id != "" {
			if err := a.People.AddExternalID(ctx, survivor, provider, id); err != nil {
				return err
			}
		}
	}
	return nil
}
