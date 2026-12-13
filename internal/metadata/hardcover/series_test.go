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

func TestFindEditions_GivesEachEditionItsBookAndLanguage(t *testing.T) {
	client := New(&scripted{answers: []string{
		`{"data":{"editions":[{"title":"A Lampas Orzo","language":{"code2":"HU"},"book":{"id":42,"title":"The Lantern Keeper"}},{"title":"Untitled","language":null,"book":{"id":42,"title":"The Lantern Keeper"}},{"title":"Orphan","book":null}]}}`,
	}}, func() string { return "token" })
	for _, isbn := range []string{"", "9786150000007"} {
		got, err := client.FindEditions(t.Context(), isbn, "A Lampas Orzo")
		want := []AuthorEdition{{BookID: 42, BookTitle: "The Lantern Keeper", Title: "A Lampas Orzo", Language: "hu"}, {BookID: 42, BookTitle: "The Lantern Keeper", Title: "Untitled"}}
		if err != nil || len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("isbn %q: editions = %+v, %v; want %+v", isbn, got, err, want)
		}
	}
	if got, err := New(&scripted{answers: []string{`{}`}}, func() string { return "" }).FindEditions(t.Context(), "", "x"); got != nil || err != nil {
		t.Errorf("without a key = %v, %v; want nothing", got, err)
	}
}
