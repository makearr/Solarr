package arrimport_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/importing/arrimport"
)

func TestReadarrReadsAuthorsAndBooksByTheirForeignIds(t *testing.T) {
	transport := &recordingTransport{responses: map[string]string{
		"/api/v1/system/status": `{"version":"0.4.0"}`,
		"/api/v1/rootfolder":    `[{"path":"/shelf/books"}]`,
		"/api/v1/author":        `[{"id":3,"authorName":"Ada Quill","foreignAuthorId":"a-77","monitored":true,"rootFolderPath":"/shelf/books","qualityProfileId":2,"metadataProfileId":1}]`,
		"/api/v1/book": `[{"id":11,"title":"The Quiet Pier","authorTitle":"Quill, Ada The Quiet Pier","foreignBookId":"b-5","foreignEditionId":"e-9","monitored":true,"releaseDate":"2019-04-02T00:00:00Z",
			"author":{"id":3,"authorName":"Ada Quill","foreignAuthorId":"a-77","rootFolderPath":"/shelf/books","qualityProfileId":2},"statistics":{"bookFileCount":1}},
			{"id":12,"title":"Undated","foreignBookId":"b-6","monitored":false}]`,
	}, puts: map[string]string{}}
	client := arrimport.NewLidarrClient(newTestClient(t, transport), "http://readarr.local", "key").Readarr()
	if _, err := client.SystemStatus(t.Context()); err != nil {
		t.Fatal(err)
	}
	roots, err := client.RootFolders(t.Context())
	if err != nil || len(roots) != 1 || roots[0].Path != "/shelf/books" {
		t.Errorf("roots = %+v, %v", roots, err)
	}
	authors, err := client.Authors(t.Context())
	if err != nil || len(authors) != 1 || authors[0].ForeignAuthorID != "a-77" || !authors[0].Monitored || authors[0].MetadataProfileID != 1 {
		t.Errorf("authors = %+v, %v", authors, err)
	}
	books, err := client.Books(t.Context())
	if err != nil || len(books) != 2 {
		t.Fatalf("books = %+v, %v", books, err)
	}
	first := books[0]
	if first.ForeignBookID != "b-5" || first.ForeignEditionID != "e-9" || first.Year() != 2019 || first.Author.AuthorName != "Ada Quill" || first.Statistics.BookFileCount != 1 || first.Author.RootFolderPath != "/shelf/books" {
		t.Errorf("first book = %+v", first)
	}
	if books[1].Year() != 0 || books[1].Monitored {
		t.Errorf("second book = %+v, want no year and not monitored", books[1])
	}
}

func TestReadarrSetMonitoredWritesTheBookBackWithOnlyTheFlagChanged(t *testing.T) {
	transport := &recordingTransport{responses: map[string]string{"/api/v1/book/11": `{"id":11,"title":"Keep","monitored":false,"editions":[{"id":1}]}`}, puts: map[string]string{}}
	client := arrimport.NewLidarrClient(newTestClient(t, transport), "http://readarr.local", "key").Readarr()
	if err := client.SetMonitored(t.Context(), "/api/v1/book", 11, true); err != nil {
		t.Fatal(err)
	}
	if got := transport.puts["/api/v1/book/11"]; got != `{"editions":[{"id":1}],"id":11,"monitored":true,"title":"Keep"}` {
		t.Errorf("put = %s", got)
	}
}

// Chaptarr's whole book list is too large for one call, so its books are read author by author.
func TestChaptarrBooksAreReadByAuthor(t *testing.T) {
	transport := &recordingTransport{responses: map[string]string{
		"/api/v1/system/status": `{"appName":"Chaptarr","version":"0.9"}`,
		"/api/v1/author":        `[{"id":3,"authorName":"Ada Quill","ebookRootFolderPath":"/shelf/ebooks","ebookQualityProfileId":1}]`,
		"/api/v1/book":          `[{"id":11,"title":"The Quiet Pier","mediaType":"ebook","foreignBookId":"hc:5","monitored":true,"ebookMonitored":true}]`,
	}, puts: map[string]string{}}
	client := arrimport.NewLidarrClient(newTestClient(t, transport), "http://chaptarr.local", "key").Readarr()
	var told [][2]int64
	client.Reading = func(done, total int64) { told = append(told, [2]int64{done, total}) }
	books, err := client.Books(t.Context())
	if err != nil || len(books) != 1 {
		t.Fatalf("books = %+v, %v", books, err)
	}
	if !slices.Equal(told, [][2]int64{{0, 1}, {1, 1}}) {
		t.Errorf("reading told %v", told)
	}
	if got := books[0]; got.Author.RootFolderPath != "/shelf/ebooks" || got.Author.QualityProfileID != 1 || got.Author.AuthorName != "Ada Quill" || !got.Monitored {
		t.Errorf("book = %+v", got)
	}
}

// One author whose books cannot be read fails the whole reading: a silent gap would look like removed books.
func TestChaptarrBooksFailWithOneAuthor(t *testing.T) {
	transport := &recordingTransport{responses: map[string]string{
		"/api/v1/system/status": `{"appName":"Chaptarr","version":"0.9"}`,
		"/api/v1/author":        `[{"id":3,"authorName":"Ada Quill"}]`,
		"/api/v1/book":          `not json`,
	}, puts: map[string]string{}}
	client := arrimport.NewLidarrClient(newTestClient(t, transport), "http://chaptarr.local", "key").Readarr()
	if books, err := client.Books(t.Context()); err == nil {
		t.Fatalf("books = %+v, want the author's error", books)
	}
}
