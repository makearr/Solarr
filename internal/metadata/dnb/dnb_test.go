package dnb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

type fixed struct {
	body  []byte
	asked []string
}

func (f *fixed) Get(_ context.Context, address string) (*http.Response, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	f.asked = append(f.asked, parsed.Query().Get("query"))
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(f.body)))}, nil
}

func TestSearchReadsBooksAndRecordingsApart(t *testing.T) {
	body, err := os.ReadFile("testdata/search.xml")
	if err != nil {
		t.Fatal(err)
	}
	source := &fixed{body: body}
	books, err := New(source).Search(context.Background(), `Der "Laternenhüter"`, "Mara Quell", false, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []Record{{ID: "1000000001", Title: "Der Laternenhüter", Subtitle: "Roman", OriginalTitle: "The Lantern Keeper", Authors: []string{"Mara Quell"},
		Translators: []string{"Ana Feld"}, Language: "ger", Publisher: "Nordlicht Verlag",
		ISBNs: []string{"9780000000002"}, Year: 2019, Pages: 312}}
	if !reflect.DeepEqual(books, want) {
		t.Errorf("books %+v", books)
	}
	spoken, err := New(source).Search(context.Background(), "Der Laternenhüter", "", true, 10)
	if err != nil || len(spoken) != 1 || spoken[0].Minutes != 365 || !reflect.DeepEqual(spoken[0].Narrators, []string{"Tobin Reyes"}) {
		t.Errorf("recordings %+v %v", spoken, err)
	}
	asked := []string{`tit="Der Laternenhüter" and per="Mara Quell" and mat=books`, `tit="Der Laternenhüter"`}
	if !reflect.DeepEqual(source.asked, asked) {
		t.Errorf("asked %q", source.asked)
	}
}

func TestByISBNOfNothingIsNotFound(t *testing.T) {
	empty := &fixed{body: []byte(`<searchRetrieveResponse xmlns="http://www.loc.gov/zing/srw/"><numberOfRecords>0</numberOfRecords></searchRetrieveResponse>`)}
	if _, err := New(empty).ByISBN(context.Background(), "9780000000002"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err %v", err)
	}
}
