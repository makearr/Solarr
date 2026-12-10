package whisparr_test

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/whisparr"
)

type statusAnswer struct {
	status int
	body   string
	asked  []string
	posted string
}

func (a *statusAnswer) RoundTrip(request *http.Request) (*http.Response, error) {
	a.asked = append(a.asked, request.Method+" "+request.URL.String())
	if request.Body != nil {
		raw, _ := io.ReadAll(request.Body)
		a.posted = string(raw)
	}
	return &http.Response{StatusCode: a.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(a.body)), Request: request}, nil
}

func TestCatalogPageReadsItemsAndCursor(t *testing.T) {
	transport := &statusAnswer{status: 200, body: `{"Total":3,"NextCursor":"abc","Items":[{"ItemType":"Scene","Title":"Night Class","ReleaseDate":"2007-03-30","Duration":12,
		"Studio":{"Title":"Site One","ForeignIds":{"TpdbId":"site-1","TpdbNumericId":9}},
		"Credits":[{"PersonName":"Ada Vale","Performer":{"Name":"Ada Vale","Gender":"Female","ForeignIds":{"TpdbId":"p-1","TpdbNumericId":4}}}],
		"ForeignIds":{"TmdbId":0,"StashId":"st-1","TpdbId":"tp-1","TpdbNumericId":7}}]}`}
	page, err := client(t, transport).CatalogPage(t.Context(), whisparr.SourceTpdb, whisparr.SubjectPerformer, "p-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || page.NextCursor != "abc" || len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	item := page.Items[0]
	if item.ForeignIDs != (whisparr.ForeignIDs{StashID: "st-1", TpdbID: "tp-1", TpdbNumericID: 7}) || item.Studio.ForeignIDs.TpdbID != "site-1" || item.Credits[0].Performer.ForeignIDs.TpdbID != "p-1" {
		t.Errorf("item = %+v", item)
	}
	if want := "GET https://api.whisparr.com/v5/tpdb/performer/p-1/scenes/full"; transport.asked[0] != want {
		t.Errorf("asked %s, want %s", transport.asked[0], want)
	}
}

func TestCatalogPageAnswers202AsBuilding(t *testing.T) {
	_, err := client(t, &statusAnswer{status: 202, body: `{}`}).CatalogPage(t.Context(), whisparr.SourceStashDB, whisparr.SubjectSite, "s-1", "cur")
	if !errors.Is(err, whisparr.ErrBuilding) {
		t.Errorf("err = %v, want ErrBuilding", err)
	}
}

func TestPerformerWorks(t *testing.T) {
	works, err := client(t, &statusAnswer{status: 200, body: `{"Movies":[5],"TpdbMovies":["m-1","m-2"],"Scenes":[]}`}).PerformerWorks(t.Context(), whisparr.SourceTpdb, "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (whisparr.Works{Movies: []int{5}, TpdbMovies: []string{"m-1", "m-2"}, Scenes: []string{}}); !reflect.DeepEqual(works, want) {
		t.Errorf("works = %+v", works)
	}
}

func TestLookupFingerprintsPostsTheFiles(t *testing.T) {
	transport := &statusAnswer{status: 200, body: `{"Files":[{"Key":"k1","Status":"Matched","Candidates":[{"SceneId":"s-1","Algorithm":"OSHASH","Distance":0,"Submissions":3}]}]}`}
	results, err := client(t, transport).LookupFingerprints(t.Context(), whisparr.FingerprintSourceTpdb, []whisparr.FileFingerprint{{Key: "k1", Oshash: "ab12"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Status != whisparr.FingerprintMatched || results[0].Candidates[0].SceneID != "s-1" {
		t.Errorf("results = %+v", results)
	}
	if want := `{"Files":[{"Key":"k1","Oshash":"ab12"}],"LocalOnly":false,"Source":"tpdb"}`; transport.posted != want {
		t.Errorf("posted %s, want %s", transport.posted, want)
	}
}
