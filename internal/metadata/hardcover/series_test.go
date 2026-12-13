package hardcover

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type answering string

func (a answering) Do(_ context.Context, _ *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(a)))}, nil
}

func TestSeriesBooks_ListsTheBiggestSeriesOfThatNameInOrderAndOnceEach(t *testing.T) {
	client := New(answering(`{"data":{"series":[
		{"book_series":[{"position":1,"book":{"id":9,"title":"Side Story","release_year":2001}}]},
		{"book_series":[
			{"position":1,"book":{"id":1,"title":"First","release_year":2010}},
			{"position":2,"book":{"id":2,"title":"Second","release_year":2011}},
			{"position":2,"book":{"id":2,"title":"Second","release_year":2011}},
			{"position":null,"book":{"id":3,"title":"Extra","release_year":0}}]}]}}`), func() string { return "token" })
	books, err := client.SeriesBooks(t.Context(), "A Series")
	if err != nil {
		t.Fatal(err)
	}
	want := []SeriesBook{{ID: 1, Title: "First", Year: 2010, Position: 1}, {ID: 2, Title: "Second", Year: 2011, Position: 2}, {ID: 3, Title: "Extra"}}
	if len(books) != len(want) {
		t.Fatalf("books = %+v, want %+v", books, want)
	}
	for index := range want {
		if books[index] != want[index] {
			t.Errorf("book %d = %+v, want %+v", index, books[index], want[index])
		}
	}
}

func TestSeriesBooks_AsksNothingWithoutAKey(t *testing.T) {
	books, err := New(answering(`{}`), func() string { return "" }).SeriesBooks(t.Context(), "A Series")
	if books != nil || err != nil {
		t.Errorf("SeriesBooks without a key = %v, %v; want nothing", books, err)
	}
}

func TestAuthorBooks_ListsTheBiggestAuthorsBooksOnceEachAndSkipsHiddenOnes(t *testing.T) {
	client := New(&scripted{answers: []string{
		`{"data":{"authors":[{"id":7}]}}`,
		`{"data":{"contributions":[{"book":{"id":1,"title":"First","release_year":2010}},{"book":null},{"book":{"id":1,"title":"First","release_year":2010}},{"book":{"id":2,"title":"Second","release_year":0}}]}}`,
	}}, func() string { return "token" })
	books, err := client.AuthorBooks(t.Context(), "A Writer", 50)
	if err != nil {
		t.Fatal(err)
	}
	want := []AuthorBook{{ID: 1, Title: "First", Year: 2010}, {ID: 2, Title: "Second"}}
	if len(books) != len(want) || books[0] != want[0] || books[1] != want[1] {
		t.Errorf("books = %+v, want %+v", books, want)
	}
}

func TestAuthorBooks_AsksNothingWithoutAKeyOrAnUnknownAuthor(t *testing.T) {
	if books, err := New(answering(`{}`), func() string { return "" }).AuthorBooks(t.Context(), "A Writer", 10); books != nil || err != nil {
		t.Errorf("without a key = %v, %v; want nothing", books, err)
	}
	if books, err := New(answering(`{"data":{"authors":[]}}`), func() string { return "token" }).AuthorBooks(t.Context(), "A Writer", 10); books != nil || err != nil {
		t.Errorf("unknown author = %v, %v; want nothing", books, err)
	}
}

// scripted answers each request with the next canned body.
type scripted struct {
	answers []string
	next    int
}

func (s *scripted) Do(_ context.Context, _ *http.Request) (*http.Response, error) {
	body := s.answers[min(s.next, len(s.answers)-1)]
	s.next++
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAuthorEditions_GivesEachEditionItsLanguage(t *testing.T) {
	client := New(&scripted{answers: []string{
		`{"data":{"authors":[{"id":7}]}}`,
		`{"data":{"contributions":[{"book":{"title":"The Lantern Keeper","editions":[{"title":"The Lantern Keeper","language":{"code2":"EN"}},{"title":"A Lampas Orzo","language":{"code2":"hu"}},{"title":"Untitled","language":null}]}},{"book":null}]}}`,
	}}, func() string { return "token" })
	got, err := client.AuthorEditions(t.Context(), "A Writer")
	want := []AuthorEdition{
		{BookTitle: "The Lantern Keeper", Title: "The Lantern Keeper", Language: "en"},
		{BookTitle: "The Lantern Keeper", Title: "A Lampas Orzo", Language: "hu"},
		{BookTitle: "The Lantern Keeper", Title: "Untitled"},
	}
	if err != nil || len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("editions = %+v, %v; want %+v", got, err, want)
	}
}
