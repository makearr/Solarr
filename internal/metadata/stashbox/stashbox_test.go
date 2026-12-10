package stashbox_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type answer struct {
	body    string
	headers []http.Header
	sent    []map[string]any
}

func (a *answer) RoundTrip(request *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(request.Body)
	var sent map[string]any
	_ = json.Unmarshal(raw, &sent)
	a.sent = append(a.sent, sent)
	a.headers = append(a.headers, request.Header)
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(a.body)), Request: request}, nil
}

func client(t *testing.T, transport http.RoundTripper, key string) stashbox.Client {
	t.Helper()
	fake := clock.NewFakeAtEpoch()
	return stashbox.New(httpx.NewClient(fake, httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(fake, httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(fake, httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "stashdb", UserAgent: "test", Transport: transport}), "https://stash.example/graphql", func() string { return key })
}

func TestSearchScenesSendsTheKeyAndReadsTheScene(t *testing.T) {
	transport := &answer{body: `{"data":{"searchScene":[{"id":"s1","title":"Night Class","release_date":"2007-03-30","duration":635,
		"studio":{"id":"st1","name":"Studio","parent":{"id":"st0","name":"Network"}},"tags":[{"id":"t1","name":"Teacher"}],
		"performers":[{"as":"Kiky","performer":{"id":"p1","name":"Ada Vale","gender":"FEMALE","aliases":["Kiky"]}}],
		"fingerprints":[{"hash":"72629e7f89597c59","algorithm":"OSHASH","duration":635}]}]}}`}
	scenes, err := client(t, transport, " secret ").SearchScenes(t.Context(), "night class", 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []stashbox.Scene{{ID: "s1", Title: "Night Class", ReleaseDate: "2007-03-30", Duration: 635,
		Studio:       &stashbox.Studio{ID: "st1", Name: "Studio", Parent: &stashbox.Studio{ID: "st0", Name: "Network"}},
		Tags:         []stashbox.Tag{{ID: "t1", Name: "Teacher"}},
		Performers:   []stashbox.Appearance{{As: "Kiky", Performer: stashbox.Performer{ID: "p1", Name: "Ada Vale", Gender: "FEMALE", Aliases: []string{"Kiky"}}}},
		Fingerprints: []stashbox.Fingerprint{{Hash: "72629e7f89597c59", Algorithm: stashbox.AlgorithmOSHash, Duration: 635}}}}
	if !reflect.DeepEqual(scenes, want) {
		t.Errorf("scenes = %+v, want %+v", scenes, want)
	}
	if got := transport.headers[0].Get("ApiKey"); got != "secret" {
		t.Errorf("ApiKey header = %q, want the trimmed key", got)
	}
	variables := transport.sent[0]["variables"].(map[string]any)
	if variables["t"] != "night class" || variables["n"] != float64(3) {
		t.Errorf("variables = %v", variables)
	}
}

func TestWithoutAKeyNothingIsAsked(t *testing.T) {
	transport := &answer{body: `{}`}
	if _, err := client(t, transport, "").SearchPerformers(t.Context(), "x", 1); !errors.Is(err, stashbox.ErrNoKey) {
		t.Errorf("err = %v, want ErrNoKey", err)
	}
	if len(transport.sent) != 0 {
		t.Errorf("asked %d times without a key", len(transport.sent))
	}
}

func TestFindSceneNullIsNotFoundAndGraphQLErrorsSurface(t *testing.T) {
	if _, err := client(t, &answer{body: `{"data":{"findScene":null}}`}, "k").FindScene(t.Context(), "x"); !errors.Is(err, stashbox.ErrNotFound) {
		t.Errorf("null scene err = %v, want ErrNotFound", err)
	}
	_, err := client(t, &answer{body: `{"errors":[{"message":"bad field"}]}`}, "k").FindPerformer(t.Context(), "x")
	if err == nil || !strings.Contains(err.Error(), "bad field") {
		t.Errorf("err = %v, want the server's message", err)
	}
}

func TestScenesByFingerprintAsksOneListPerFile(t *testing.T) {
	transport := &answer{body: `{"data":{"findScenesBySceneFingerprints":[[{"id":"s1","title":"A"}],[]]}}`}
	found, err := client(t, transport, "k").ScenesByFingerprint(t.Context(), [][]stashbox.Fingerprint{
		{{Hash: "aa", Algorithm: stashbox.AlgorithmOSHash}}, {{Hash: "bb", Algorithm: stashbox.AlgorithmOSHash}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || len(found[0]) != 1 || found[0][0].ID != "s1" || len(found[1]) != 0 {
		t.Errorf("found = %+v", found)
	}
}

func TestAnswerFailedFindsAServersOwnErrors(t *testing.T) {
	for answer, want := range map[string]bool{
		`{"errors":[{"message":"window_agg placeholder should not be executed"}],"data":null}`: true,
		`{"data":{"searchScene":[{"title":"The word \"errors\":[{ in a title"}]}}`:             false,
		`{"data":{"searchScene":[]},"errors":[]}`:                                              false,
	} {
		if got := stashbox.AnswerFailed([]byte(answer)); got != want {
			t.Errorf("AnswerFailed(%s) = %v, want %v", answer, got, want)
		}
	}
}

func TestFingerprintsUseTheirOwnBucketAndSearchesDoNot(t *testing.T) {
	searches, fingerprints := &answer{body: `{"data":{"searchScene":[]}}`}, &answer{body: `{"data":{"findScenesBySceneFingerprints":[[]]}}`}
	asker := client(t, searches, "k").WithFingerprintBucket(httpx.NewClient(clock.NewFakeAtEpoch(), httpx.NewGuard(nil, nil, nil),
		httpx.NewLimiter(clock.NewFakeAtEpoch(), httpx.Config{Defaults: httpx.Limits{}}, httpx.NoJitter),
		httpx.NewBreaker(clock.NewFakeAtEpoch(), httpx.BreakerConfig{FailureThreshold: 100, Cooldown: time.Minute}),
		httpx.ClientConfig{Provider: "stashdb-fingerprint", UserAgent: "test", Transport: fingerprints}))
	if _, err := asker.SearchScenes(t.Context(), "x", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := asker.ScenesByFingerprint(t.Context(), [][]stashbox.Fingerprint{{{Hash: "h", Algorithm: "OSHASH"}}}); err != nil {
		t.Fatal(err)
	}
	if len(searches.sent) != 1 || len(fingerprints.sent) != 1 {
		t.Fatalf("searches %d, fingerprints %d, want 1 and 1", len(searches.sent), len(fingerprints.sent))
	}
}

func TestTrendingAndReleasedAfterAskTheirSortAndFilter(t *testing.T) {
	transport := &answer{body: `{"data":{"queryScenes":{"scenes":[{"id":"s1","title":"Night Class"}]}}}`}
	c := client(t, transport, "k")
	if scenes, err := c.Trending(t.Context(), 2); err != nil || len(scenes) != 1 || scenes[0].ID != "s1" {
		t.Fatalf("trending %+v, %v", scenes, err)
	}
	if _, err := c.ReleasedAfter(t.Context(), "2026-06-01", 0); err != nil {
		t.Fatal(err)
	}
	input := func(i int) map[string]any {
		return transport.sent[i]["variables"].(map[string]any)["i"].(map[string]any)
	}
	if got := input(0); got["sort"] != "TRENDING" || got["direction"] != "DESC" || got["page"] != float64(2) || got["per_page"] != float64(stashbox.ChartPageSize) {
		t.Errorf("trending input %v", got)
	}
	want := map[string]any{"value": "2026-06-01", "modifier": "GREATER_THAN"}
	if got := input(1); got["sort"] != "DATE" || got["direction"] != "ASC" || got["page"] != float64(1) || !reflect.DeepEqual(got["date"], want) {
		t.Errorf("upcoming input %v", got)
	}
}

func TestAllScenesOfWalksToAShortPage(t *testing.T) {
	full := `{"id":"s"}`
	page := `{"data":{"queryScenes":{"scenes":[` + strings.Repeat(full+",", stashbox.CatalogPageSize-1) + full + `]}}}`
	transport := &pagedAnswer{pages: []string{page, page, `{"data":{"queryScenes":{"scenes":[{"id":"last"}]}}}`}}
	scenes, complete, err := client(t, transport, "k").AllScenesOf(t.Context(), stashbox.SceneFilter{PerformerID: "p1"}, 10)
	if err != nil || !complete || len(scenes) != 2*stashbox.CatalogPageSize+1 {
		t.Fatalf("scenes = %d complete %v err %v", len(scenes), complete, err)
	}
	transport = &pagedAnswer{pages: []string{page, page, page}}
	scenes, complete, err = client(t, transport, "k").AllScenesOf(t.Context(), stashbox.SceneFilter{PerformerID: "p1"}, 2)
	if err != nil || complete || len(scenes) != 2*stashbox.CatalogPageSize {
		t.Errorf("a walk past its bound = %d complete %v err %v", len(scenes), complete, err)
	}
}

type pagedAnswer struct {
	pages []string
	asked int
}

func (a *pagedAnswer) RoundTrip(request *http.Request) (*http.Response, error) {
	body := a.pages[min(a.asked, len(a.pages)-1)]
	a.asked++
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}
