package arrimport

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/makearr/Solarr/internal/platform/parallel"
)

// ReadarrAuthor is GET /api/v1/author trimmed to what an import maps: the foreign id is the identity.
type ReadarrAuthor struct {
	ID                int64  `json:"id"`
	AuthorName        string `json:"authorName"`
	ForeignAuthorID   string `json:"foreignAuthorId"`
	Monitored         bool   `json:"monitored"`
	RootFolderPath    string `json:"rootFolderPath"`
	QualityProfileID  int64  `json:"qualityProfileId"`
	MetadataProfileID int64  `json:"metadataProfileId"`
	// Chaptarr keeps a folder and a profile per format instead.
	EbookRootFolderPath     string `json:"ebookRootFolderPath"`
	EbookQualityProfileID   int64  `json:"ebookQualityProfileId"`
	AudiobookRootFolderPath string `json:"audiobookRootFolderPath"`
	AudiobookQualityProfile int64  `json:"audiobookQualityProfileId"`
	// Read only to add a book by.
	EbookMetadataProfileID     int64 `json:"ebookMetadataProfileId"`
	AudiobookMetadataProfileID int64 `json:"audiobookMetadataProfileId"`
}

// ReadarrBook is GET /api/v1/book trimmed to what an import maps. The foreign ids are the ones the instance's own book
// source names: a work's, and the edition it picked.
type ReadarrBook struct {
	ID               int64  `json:"id"`
	Title            string `json:"title"`
	AuthorTitle      string `json:"authorTitle"`
	ForeignBookID    string `json:"foreignBookId"`
	ForeignEditionID string `json:"foreignEditionId"`
	Monitored        bool   `json:"monitored"`
	ReleaseDate      string `json:"releaseDate"`
	// Chaptarr lists a book once per format, "ebook" or "audiobook", with ids that name their source ("hc:12").
	MediaType          string `json:"mediaType"`
	GoodreadsWorkID    string `json:"goodreadsWorkId"`
	HardcoverBookID    string `json:"hardcoverBookId"`
	EbookMonitored     bool   `json:"ebookMonitored"`
	AudiobookMonitored bool   `json:"audiobookMonitored"`
	Author             struct {
		ID               int64  `json:"id"`
		AuthorName       string `json:"authorName"`
		ForeignAuthorID  string `json:"foreignAuthorId"`
		RootFolderPath   string `json:"rootFolderPath"`
		QualityProfileID int64  `json:"qualityProfileId"`
	} `json:"author"`
	Statistics struct {
		BookFileCount int64 `json:"bookFileCount"`
	} `json:"statistics"`
}

// Year is the release year, 0 when the instance gives no date.
func (b ReadarrBook) Year() int {
	if len(b.ReleaseDate) < 4 {
		return 0
	}
	year := 0
	for _, digit := range b.ReleaseDate[:4] {
		if digit < '0' || digit > '9' {
			return 0
		}
		year = year*10 + int(digit-'0')
	}
	return year
}

// BookName is one id a book goes by, under the source that gave it.
type BookName struct{ Provider, ID string }

// Names answers the ids a book can be found by, the best first: an unprefixed id is Readarr's own Goodreads one.
func (b ReadarrBook) Names() []BookName {
	var names []BookName
	add := func(value, unprefixed string) {
		prefix, id, found := strings.Cut(value, ":")
		if !found {
			prefix, id = unprefixed, value
		}
		provider := map[string]string{"hc": "hardcover", "gr": "goodreads"}[prefix]
		if provider != "" && id != "" && !slices.Contains(names, BookName{provider, id}) {
			names = append(names, BookName{provider, id})
		}
	}
	add(b.HardcoverBookID, "hc")
	add(b.ForeignBookID, "gr")
	add(b.GoodreadsWorkID, "gr")
	return names
}

// inFormat gives a Chaptarr book the folder, profile and monitoring of its own format.
func (b ReadarrBook) inFormat(author ReadarrAuthor) ReadarrBook {
	b.Author.ID, b.Author.AuthorName, b.Author.ForeignAuthorID = author.ID, author.AuthorName, author.ForeignAuthorID
	switch {
	case b.MediaType == "ebook":
		b.Author.RootFolderPath, b.Author.QualityProfileID = author.EbookRootFolderPath, author.EbookQualityProfileID
		b.Monitored = b.Monitored && b.EbookMonitored
	case b.MediaType != "":
		// The only other format Chaptarr lists is the audiobook.
		b.Author.RootFolderPath, b.Author.QualityProfileID = author.AudiobookRootFolderPath, author.AudiobookQualityProfile
		b.Monitored = b.Monitored && b.AudiobookMonitored
	}
	return b
}

// ReadarrClient is the REST client for one Readarr v0.4 instance (API v1): API key only (ADR-52); reads, plus the few
// writes of a companion.
type ReadarrClient struct {
	app
	// Reading is told how many authors' books have been read where the list is read author by author; optional.
	Reading func(done, total int64)
}

// Readarr reads the same instance as a Readarr: the transport and key are shared.
func (c LidarrClient) Readarr() ReadarrClient {
	return ReadarrClient{app: app{inner: c, version: "v1"}}
}

// Authors answers every author in the instance.
func (c ReadarrClient) Authors(ctx context.Context) ([]ReadarrAuthor, error) {
	return read[[]ReadarrAuthor](ctx, c.inner, "/api/v1/author")
}

// authorReads is how many authors' books are read side by side: one at a time takes over a minute for a hundred authors.
const authorReads = 4

// Books answers every book in the instance, each with its author. Chaptarr's whole list is too large and slow for one
// call, so it is read author by author.
func (c ReadarrClient) Books(ctx context.Context) ([]ReadarrBook, error) {
	status, err := c.SystemStatus(ctx)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(status.AppName, "Chaptarr") {
		return read[[]ReadarrBook](ctx, c.inner, "/api/v1/book")
	}
	authors, err := c.Authors(ctx)
	if err != nil {
		return nil, err
	}
	byAuthor := make([][]ReadarrBook, len(authors))
	var done atomic.Int64
	if c.Reading != nil {
		c.Reading(0, int64(len(authors)))
	}
	failures := parallel.Do(ctx, len(authors), authorReads, func(ctx context.Context, index int) error {
		var err error
		byAuthor[index], err = read[[]ReadarrBook](ctx, c.inner, "/api/v1/book?authorId="+strconv.FormatInt(authors[index].ID, 10))
		if c.Reading != nil {
			c.Reading(done.Add(1), int64(len(authors)))
		}
		return err
	})
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	var books []ReadarrBook
	for index, of := range byAuthor {
		for _, book := range of {
			books = append(books, book.inFormat(authors[index]))
		}
	}
	return books, nil
}

// BooksByID answers the books named and no others, without their authors: enough to compare what is monitored.
func (c ReadarrClient) BooksByID(ctx context.Context, ids []int64) ([]ReadarrBook, error) {
	books, err := byIDs[ReadarrBook](ctx, c.inner, "/api/v1/book", "bookIds", ids)
	if err != nil {
		return nil, err
	}
	for index, book := range books {
		books[index] = book.inFormat(ReadarrAuthor{})
	}
	return books, nil
}

// MetadataProfiles answers the instance's metadata profiles.
func (c ReadarrClient) MetadataProfiles(ctx context.Context) ([]LidarrMetadataProfile, error) {
	return read[[]LidarrMetadataProfile](ctx, c.inner, "/api/v1/metadataprofile")
}

// LookupBook finds a book by the id its source names (a Goodreads work id); the id is Readarr's when it holds the book.
func (c ReadarrClient) LookupBook(ctx context.Context, foreignID string) (map[string]any, int64, bool, error) {
	found, err := c.inner.lookup(ctx, "/api/v1/book/lookup", "work:"+foreignID)
	if err != nil || len(found) == 0 {
		return nil, 0, false, err
	}
	return found[0], idOf(found[0]), true, nil
}

// AddBook adds the looked-up book, and its author when Readarr lacks it, as chosen; it answers Readarr's id.
func (c ReadarrClient) AddBook(ctx context.Context, book map[string]any, defaults AddDefaults) (int64, error) {
	delete(book, "id")
	author, _ := book["author"].(map[string]any)
	if author == nil {
		author = map[string]any{}
	}
	delete(author, "id")
	author["qualityProfileId"], author["metadataProfileId"] = defaults.QualityProfileID, defaults.MetadataProfileID
	author["rootFolderPath"], author["monitored"], author["monitorNewItems"] = defaults.RootFolderPath, true, "none"
	book["author"], book["monitored"] = author, defaults.Monitored
	book["addOptions"] = map[string]any{"addType": "automatic", "searchForNewBook": defaults.Search}
	body, err := c.inner.post(ctx, "/api/v1/book", book)
	if err != nil {
		return 0, err
	}
	return created(body)
}

// SearchBook has Readarr search for a book it already holds.
func (c ReadarrClient) SearchBook(ctx context.Context, id int64) error {
	return c.inner.command(ctx, "/api/v1/command", map[string]any{"name": "BookSearch", "bookIds": []int64{id}})
}

// LookupTerm answers what Chaptarr finds for a term such as "hc:12": one result per format, with its id when held.
func (c ReadarrClient) LookupTerm(ctx context.Context, term string) ([]map[string]any, error) {
	return c.inner.lookup(ctx, "/api/v1/book/lookup", term)
}

// AddFormatBook is AddBook for one format of a Chaptarr book: the profiles, folder and flags are that format's own.
func (c ReadarrClient) AddFormatBook(ctx context.Context, book map[string]any, format string, defaults AddDefaults) (int64, error) {
	delete(book, "id")
	author, _ := book["author"].(map[string]any)
	if author == nil {
		author = map[string]any{}
	}
	delete(author, "id")
	author[format+"QualityProfileId"], author[format+"MetadataProfileId"] = defaults.QualityProfileID, defaults.MetadataProfileID
	author[format+"RootFolderPath"], author[format+"Monitored"], author[format+"MonitorFuture"] = defaults.RootFolderPath, true, false
	author["monitored"] = true
	book["author"], book["mediaType"] = author, format
	book["monitored"], book[format+"Monitored"] = defaults.Monitored, defaults.Monitored
	book["addOptions"] = map[string]any{"addType": "automatic", "searchForNewBook": defaults.Search}
	body, err := c.inner.post(ctx, "/api/v1/book", book)
	if err != nil {
		return 0, err
	}
	return created(body)
}
