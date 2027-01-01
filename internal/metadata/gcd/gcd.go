// Package gcd reads the Grand Comics Database (comics.org): deep bibliographic data for comic series and issues.
// Its REST API answers without an account (checked 2026-11-22); the data is CC BY-SA 4.0, so a library that uses it must credit comics.org.
package gcd

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNotFound means GCD knows nothing under the id.
var ErrNotFound = errors.New("gcd: not found")

const (
	baseURL          = "https://www.comics.org/api/"
	maxResponseBytes = 4 << 20
	// PageSize is how many series one search page lists, issuePageSize how many issues one page of a series holds.
	PageSize      = 50
	issuePageSize = 100
)

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks GCD; it needs no key.
type Client struct {
	http Getter
	base string
}

// New builds a client.
func New(client Getter) Client { return Client{http: client, base: baseURL} }

// Series is one GCD series.
type Series struct {
	ID        int
	Name      string
	Country   string
	Language  string
	YearBegan int
	YearEnded int
	Publisher string
	// IssueCount counts the series' issues, variants left out.
	IssueCount int
	// Format is GCD's "publishing format" ("was ongoing series", "was limited series"...).
	Format string
}

// Issue is one GCD issue.
type Issue struct {
	ID          int
	Number      string
	Title       string
	KeyDate     string
	OnSaleDate  string
	Pages       float64
	Rating      string
	VariantOfID int
}

type seriesJSON struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Country    string `json:"country"`
	Language   string `json:"language"`
	Format     string `json:"publishing_format"`
	YearBegan  int    `json:"year_began"`
	YearEnded  int    `json:"year_ended"`
	IssueCount int    `json:"issue_count"`
	Publisher  struct {
		Name string `json:"name"`
	} `json:"publisher"`
}

type seriesPageJSON struct {
	Next    *string      `json:"next"`
	Results []seriesJSON `json:"results"`
}

type issueJSON struct {
	ID         int    `json:"id"`
	Number     string `json:"number"`
	Title      string `json:"title"`
	KeyDate    string `json:"key_date"`
	OnSaleDate string `json:"on_sale_date"`
	PageCount  string `json:"page_count"`
	Rating     string `json:"rating"`
	VariantOf  *int   `json:"variant_of"`
}

type issuePageJSON struct {
	Next    *string     `json:"next"`
	Results []issueJSON `json:"results"`
}

func (s seriesJSON) series() Series {
	return Series{ID: s.ID, Name: s.Name, Country: s.Country, Language: s.Language, YearBegan: s.YearBegan, YearEnded: s.YearEnded,
		Publisher: s.Publisher.Name, IssueCount: s.IssueCount, Format: s.Format}
}

// get reads one address of the API's second version.
func (c Client) get(ctx context.Context, path string, query url.Values, into any) error {
	query.Set("format", "json")
	if err := c.http.GetJSON(ctx, c.base+path+"?"+query.Encode(), maxResponseBytes, into); err != nil {
		return httpx.ProviderError("gcd", err, ErrNotFound)
	}
	return nil
}

// SearchSeries looks series up by name, the very title first, one page at a time from page 1; more is true while
// another page follows.
func (c Client) SearchSeries(ctx context.Context, name string, page int) (series []Series, more bool, err error) {
	var found seriesPageJSON
	query := url.Values{"search": {name}, "page": {strconv.Itoa(max(page, 1))}, "page_size": {strconv.Itoa(PageSize)}}
	if err := c.get(ctx, "v2/series/", query, &found); err != nil {
		return nil, false, err
	}
	for _, s := range found.Results {
		series = append(series, s.series())
	}
	return series, found.Next != nil, nil
}

// Series reads one series.
func (c Client) Series(ctx context.Context, id int) (Series, error) {
	var found seriesJSON
	if err := c.get(ctx, "v2/series/"+strconv.Itoa(id)+"/", url.Values{}, &found); err != nil {
		return Series{}, err
	}
	if found.ID == 0 {
		return Series{}, ErrNotFound
	}
	return found.series(), nil
}

// Issues reads one page of a series' issues, variants included; more is true while another page follows.
func (c Client) Issues(ctx context.Context, seriesID, page int) (issues []Issue, more bool, err error) {
	var found issuePageJSON
	query := url.Values{"series": {strconv.Itoa(seriesID)}, "page": {strconv.Itoa(max(page, 1))}, "page_size": {strconv.Itoa(issuePageSize)}}
	if err := c.get(ctx, "v2/issues/", query, &found); err != nil {
		return nil, false, err
	}
	for _, i := range found.Results {
		issue := Issue{ID: i.ID, Number: strings.TrimSpace(i.Number), Title: i.Title, KeyDate: i.KeyDate, OnSaleDate: i.OnSaleDate, Rating: i.Rating}
		issue.Pages, _ = strconv.ParseFloat(i.PageCount, 64)
		if i.VariantOf != nil {
			issue.VariantOfID = *i.VariantOf
		}
		issues = append(issues, issue)
	}
	return issues, found.Next != nil, nil
}
