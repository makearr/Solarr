package whisparr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrBuilding means the server is still assembling the list asked for (it answers 202) and the caller asks again later.
var ErrBuilding = errors.New("whisparr: the server is still building that list")

// ForeignIDs are the ids one item has at every source: the key two sources' copies of a scene are matched by.
type ForeignIDs struct {
	TmdbID        int    `json:"TmdbId"`
	StashID       string `json:"StashId"`
	TpdbID        string `json:"TpdbId"`
	TpdbNumericID int    `json:"TpdbNumericId"`
}

// Performer is a performer of an item.
type Performer struct {
	Name       string     `json:"Name"`
	Gender     string     `json:"Gender"`
	Images     []Image    `json:"Images"`
	ForeignIDs ForeignIDs `json:"ForeignIds"`
}

// ItemCredit is one performer's part in an item.
type ItemCredit struct {
	PersonName string    `json:"PersonName"`
	Performer  Performer `json:"Performer"`
}

// ItemStudio is the studio or site of an item.
type ItemStudio struct {
	Title      string     `json:"Title"`
	Network    string     `json:"Network"`
	ForeignIDs ForeignIDs `json:"ForeignIds"`
}

// Item is one scene, film or JAV title of a catalog page.
type Item struct {
	ItemType    string       `json:"ItemType"`
	Title       string       `json:"Title"`
	Code        string       `json:"Code"`
	Overview    string       `json:"Overview"`
	ReleaseDate string       `json:"ReleaseDate"`
	Duration    int          `json:"Duration"`
	Credits     []ItemCredit `json:"Credits"`
	Images      []Image      `json:"Images"`
	Genres      []string     `json:"Genres"`
	Studio      *ItemStudio  `json:"Studio"`
	ForeignIDs  ForeignIDs   `json:"ForeignIds"`
}

// Item kinds the server tells apart.
const (
	ItemScene = "Scene"
	ItemMovie = "Movie"
	ItemJav   = "Jav"
)

// ItemPage is one page of a performer's or site's catalog; NextCursor is empty on the last.
type ItemPage struct {
	Total      int    `json:"Total"`
	NextCursor string `json:"NextCursor"`
	Items      []Item `json:"Items"`
}

// Works lists a performer's films by id: TMDB ids and ThePornDB uuids.
type Works struct {
	Movies     []int    `json:"Movies"`
	TpdbMovies []string `json:"TpdbMovies"`
	Scenes     []string `json:"Scenes"`
}

// Subject is a performer or a site, by the route that asks for it.
type Subject string

// The subjects a catalog is read of.
const (
	SubjectPerformer Subject = "performer"
	SubjectSite      Subject = "site"
)

// Source is whose ids the route is keyed by: ThePornDB's, or StashDB's (the server's default).
type Source string

// The sources the v5 routes are keyed by.
const (
	SourceStashDB Source = ""
	SourceTpdb    Source = "tpdb/"
)

func (c Client) v5Do(ctx context.Context, method, route string, query url.Values, body any, into any) (int, error) {
	target := c.v5 + "/" + route
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var payload *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		payload = bytes.NewReader(raw)
	}
	var request *http.Request
	var err error
	if payload != nil {
		request, err = http.NewRequestWithContext(ctx, method, target, payload)
		request.Header.Set("Content-Type", "application/json")
	} else {
		request, err = http.NewRequestWithContext(ctx, method, target, nil)
	}
	if err != nil {
		return 0, err
	}
	response, err := c.http.Do(ctx, request)
	if err != nil {
		if httpx.IsNotFound(err) {
			return http.StatusNotFound, ErrNotFound
		}
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusAccepted {
		return response.StatusCode, ErrBuilding
	}
	raw, err := httpx.ReadLimited(response.Body, maxResponseBytes)
	if err != nil {
		return response.StatusCode, err
	}
	return response.StatusCode, json.Unmarshal(raw, into)
}

// PerformerWorks reads the ids of a performer's films.
func (c Client) PerformerWorks(ctx context.Context, source Source, id string) (Works, error) {
	var works Works
	_, err := c.v5Do(ctx, http.MethodGet, string(source)+"performer/"+url.PathEscape(id)+"/works", nil, nil, &works)
	return works, err
}

// CatalogPage reads one page (250 items) of a performer's or site's scenes, from the cursor the previous page gave.
func (c Client) CatalogPage(ctx context.Context, source Source, subject Subject, id, cursor string) (ItemPage, error) {
	return c.page(ctx, source, subject, id, "scenes/full", cursor)
}

// JavPage reads one page of a performer's or site's JAV titles; only ThePornDB's ids carry any.
func (c Client) JavPage(ctx context.Context, subject Subject, id, cursor string) (ItemPage, error) {
	return c.page(ctx, SourceTpdb, subject, id, "jav/full", cursor)
}

func (c Client) page(ctx context.Context, source Source, subject Subject, id, tail, cursor string) (ItemPage, error) {
	query := url.Values{}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	var page ItemPage
	_, err := c.v5Do(ctx, http.MethodGet, string(source)+string(subject)+"/"+url.PathEscape(id)+"/"+tail, query, nil, &page)
	return page, err
}

// FileFingerprint is what one file is looked up by.
type FileFingerprint struct {
	Key      string   `json:"Key"`
	Oshash   string   `json:"Oshash,omitempty"`
	Phash    string   `json:"Phash,omitempty"`
	Duration *float64 `json:"Duration,omitempty"`
}

// FingerprintCandidate is a scene a file may be.
type FingerprintCandidate struct {
	SceneID     string `json:"SceneId"`
	Algorithm   string `json:"Algorithm"`
	Distance    int    `json:"Distance"`
	Submissions int    `json:"Submissions"`
	Duration    *int   `json:"Duration"`
}

// FingerprintResult is the server's answer for one file: Matched, NotFound or TryLater.
type FingerprintResult struct {
	Key        string                 `json:"Key"`
	Status     string                 `json:"Status"`
	Candidates []FingerprintCandidate `json:"Candidates"`
}

// Fingerprint lookup answers.
const (
	FingerprintMatched  = "Matched"
	FingerprintNotFound = "NotFound"
	FingerprintTryLater = "TryLater"
)

// LookupFingerprints asks which scenes the files are; source is the server asked ("stashDb" or "tpdb"), at most 100 files.
func (c Client) LookupFingerprints(ctx context.Context, source string, files []FileFingerprint) ([]FingerprintResult, error) {
	var answer struct {
		Files []FingerprintResult `json:"Files"`
	}
	body := map[string]any{"Source": source, "LocalOnly": false, "Files": files}
	_, err := c.v5Do(ctx, http.MethodPost, "fingerprint/lookup", nil, body, &answer)
	return answer.Files, err
}

// The source names the fingerprint lookup takes.
const (
	FingerprintSourceStashDB = "stashDb"
	FingerprintSourceTpdb    = "tpdb"
)
