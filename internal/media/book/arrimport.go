package book

import (
	"context"
	"errors"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
)

// ReadarrImport adds Readarr's books, four at once, each by the Goodreads work id Readarr names it by. A book Solarr
// already holds is matched and left as it is; one it creates takes Readarr's monitored flag and the quality profile
// the import's mapping names. Readarr's own record (title, author, year) stands in when no source knows the book.
type ReadarrImport struct {
	// Adding is each book media type's add, by type: the library a book's root folder belongs to decides which.
	Adding map[string]media.Adding
	Cache  *settings.Cache
	// MediaTypeOf answers a library's media type; nil asks the cache, and without one a library is books.
	MediaTypeOf func(categoryID int64) string
	Monitors    arrmap.Monitors
}

// Import walks Readarr's books.
func (r ReadarrImport) Import(ctx context.Context, run arrmap.Run) (library.ArrImportCounts, error) {
	return arrmap.Walk(ctx, run, r.source(run))
}

func (r ReadarrImport) source(run arrmap.Run) arrmap.Source[arrimport.ReadarrBook] {
	client := run.Client.Readarr()
	var profileNames map[int64]string
	return arrmap.Source[arrimport.ReadarrBook]{
		Connect: func(ctx context.Context) error {
			if len(r.Adding) == 0 {
				return errors.New("no book service")
			}
			_, err := client.SystemStatus(ctx)
			return err
		},
		List: func(ctx context.Context) ([]arrimport.ReadarrBook, error) {
			profileNames = readarrProfileNames(ctx, client)
			client.Reading = run.Reading
			return client.Books(ctx)
		},
		Describe: func(book arrimport.ReadarrBook) arrmap.Item {
			return arrmap.Item{Name: book.Title, RootFolder: book.Author.RootFolderPath, Monitored: book.Monitored, HasFiles: book.Statistics.BookFileCount > 0}
		},
		Workers: 4,
		Monitor: func(ctx context.Context, categoryID int64, book arrimport.ReadarrBook) (library.ArrImportCounts, error) {
			mediaType := r.mediaTypeOf(categoryID)
			for _, name := range book.Names() {
				workID, held, err := r.Monitors.Work(ctx, categoryID, mediaType, formatOfType(mediaType).Provider(name.Provider), name.ID, book.Monitored)
				if held || err != nil {
					if err == nil {
						run.Link(ctx, arrmap.LinkBook, book.ID, "work", workID)
					}
					return arrmap.Found(held, err)
				}
			}
			return arrmap.Found(false, nil)
		},
		Sync: func(ctx context.Context, categoryID int64, book arrimport.ReadarrBook) (library.ArrImportCounts, error) {
			return arrmap.Tally(r.syncBook(ctx, run, categoryID, book, profileNames))
		},
	}
}

// mediaTypeOf is the media type of the library an import item belongs to: books or audiobooks.
func (r ReadarrImport) mediaTypeOf(categoryID int64) string {
	if r.MediaTypeOf != nil {
		return r.MediaTypeOf(categoryID)
	}
	if r.Cache != nil {
		if category, ok := r.Cache.Snapshot().Category(categoryID); ok {
			return category.MediaType
		}
	}
	return Ebook.MediaType
}

func readarrProfileNames(ctx context.Context, client arrimport.ReadarrClient) map[int64]string {
	return arrmap.ProfileNames(ctx, client.QualityProfiles, func(profile arrimport.ScoredProfile) (int64, string) {
		return profile.ID, profile.Name
	})
}

func (r ReadarrImport) syncBook(ctx context.Context, run arrmap.Run, categoryID int64, book arrimport.ReadarrBook, profileNames map[int64]string) (bool, error) {
	names := book.Names()
	if len(names) == 0 {
		return false, errors.New("no Hardcover or Goodreads id")
	}
	request := media.AddRequest{
		CategoryID: categoryID, Provider: names[0].Provider, ExternalID: names[0].ID, Monitored: book.Monitored,
		Fallback: &media.Fallback{Title: book.Title, Year: book.Year(), Author: book.Author.AuthorName},
	}
	if profile, ok := r.bookProfile(categoryID, book, profileNames, run.Options.ProfileMap); ok {
		request.ProfileID = &profile
	}
	adding, known := r.Adding[r.mediaTypeOf(categoryID)]
	if !known {
		return false, errors.New("no book service for this library")
	}
	result, err := adding.AddWork(ctx, request)
	if err != nil {
		return false, err
	}
	workID := result.WorkID
	if err := run.Record(ctx, library.NewArrImportItem{
		Kind: library.ArrImportItemBook, SourceID: strconv.FormatInt(book.ID, 10), Title: book.Title, WorkID: &workID, WorkCreated: result.Created,
	}); err != nil {
		return false, err
	}
	run.Link(ctx, arrmap.LinkBook, book.ID, "work", workID)
	return result.Created, nil
}

// bookProfile is the Solarr profile the import's mapping names for the book's Readarr profile, else the one of the same
// name; none leaves the library's own.
func (r ReadarrImport) bookProfile(categoryID int64, book arrimport.ReadarrBook, profileNames map[int64]string, profileMap map[int64]*int64) (int64, bool) {
	id, mapped := profileMap[book.Author.QualityProfileID]
	if !mapped && r.Cache != nil {
		id = arrmap.SameNameProfile(r.Cache.Snapshot().QualityProfiles(), r.mediaTypeOf(categoryID), profileNames[book.Author.QualityProfileID])
	}
	if id == nil {
		return 0, false
	}
	return *id, true
}

// Preview reads Readarr's books.
func (r ReadarrImport) Preview(ctx context.Context, client arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	readarr := client.Readarr()
	source := arrmap.PreviewSource{ItemKind: "books", MediaType: Ebook.MediaType}
	books, err := readarr.Books(ctx)
	if err != nil {
		return arrmap.PreviewSource{}, err
	}
	for _, book := range books {
		item := arrmap.PreviewItem{RootFolder: book.Author.RootFolderPath, Monitored: book.Monitored, ProfileID: book.Author.QualityProfileID}
		if names := book.Names(); len(names) > 0 {
			item.Provider, item.ExternalID = names[0].Provider, names[0].ID
		}
		source.Items = append(source.Items, item)
	}
	return arrmap.ReadPreview(ctx, source, readarr, readarrProfileNames(ctx, readarr))
}

// formatOfType is the book format of a library's media type.
func formatOfType(mediaType string) Format {
	if mediaType == Audiobook.MediaType {
		return Audiobook
	}
	return Ebook
}

// NamingFor implements arrmap.NamingByType: Chaptarr names ebooks apart from audiobooks.
func (r ReadarrImport) NamingFor(mediaType string, all arrimport.Naming) arrimport.Naming {
	if mediaType == Ebook.MediaType && all.Ebook != nil {
		return *all.Ebook
	}
	return all
}
