package hardcover

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// recording keeps the request's body and answers the one canned body.
type recording struct{ asked, answer string }

func (r *recording) Do(_ context.Context, request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	r.asked = string(body)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(r.answer))}, nil
}

const oneBook = `{"data":{"books":[{"id":42,"title":"The Lantern Keeper","release_year":1987,"description":"A keeper.","rating":4.5,"ratings_count":9,
"image":{"url":"https://covers.example/42.jpg"},"contributions":[{"author":{"name":"Mara Quell"}}],"default_ebook_edition":{"isbn_13":"9780000000002","isbn_10":""}}]}}`

func TestByISBNAndByID_ReadOneBook(t *testing.T) {
	want := Book{ID: "42", Title: "The Lantern Keeper", Description: "A keeper.", ReleaseYear: 1987, Rating: 4.5, RatingsCount: 9,
		Authors: []string{"Mara Quell"}, ISBNs: []string{"9780000000002"}}
	want.Image.URL = "https://covers.example/42.jpg"
	server := &recording{answer: oneBook}
	client := New(server, func() string { return "token" })

	got, err := client.ByID(t.Context(), "42")
	if err != nil || !reflect.DeepEqual(got, want) || !strings.Contains(server.asked, `"where":{"id":{"_eq":42}}`) {
		t.Errorf("by id = %+v, %v (asked %s)", got, err, server.asked)
	}

	// The edition asked for leads, whatever the default editions are.
	want.ISBNs = []string{"9780000000019", "9780000000002"}
	got, err = client.ByISBN(t.Context(), "9780000000019")
	if err != nil || !reflect.DeepEqual(got, want) || !strings.Contains(server.asked, `"where":{"editions":{"isbn_13":{"_eq":"9780000000019"}}}`) {
		t.Errorf("by isbn = %+v, %v (asked %s)", got, err, server.asked)
	}
}

func TestByID_AnUnknownBookIsNotFound(t *testing.T) {
	client := New(&recording{answer: `{"data":{"books":[]}}`}, func() string { return "token" })
	for _, id := range []string{"42", "not-a-number"} {
		if _, err := client.ByID(t.Context(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: err = %v, want ErrNotFound", id, err)
		}
	}
}
