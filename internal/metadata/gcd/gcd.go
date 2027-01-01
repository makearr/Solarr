// Package gcd reads the Grand Comics Database (comics.org), CC BY-SA 4.0: a library that uses it credits comics.org.
// Version 1 of its API carries the bulk; version 2 ranks the very title first and lists in bulk, but allows few requests.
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
	// PageSize is how many series one version 2 search page lists, issuePageSize how many issues one page of a series holds.
	PageSize      = 50
	issuePageSize = 100
)

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks GCD; it needs no key.
type Client struct {
	http, ranked Getter
	budget       *Budget
	base         string
}

// New builds a client. ranked asks version 2 and has its own limiter bucket, so a refusal there pauses nothing else.
func New(client, ranked Getter, budget *Budget) Client {
	return Client{http: client, ranked: ranked, budget: budget, base: baseURL}
}

// Series is one GCD series.
type Series struct {
	ID        int
	Name      string
	Country   string
	Language  string
	YearBegan int
	YearEnded int
	// Publisher is empty in a version 1 search result, which names only its address.
	Publisher string
	// IssueCount counts the series' issues, variants left out.
	IssueCount int
	// Format is GCD's "publishing format" ("was ongoing series", "was limited series"...).
	Format string
	// Issues are the issues as version 1 lists them with a series, variants included.
	Issues []IssueRef
}

// IssueRef is an issue as its series lists it; Number is empty where GCD lists only a variant's name or nothing.
type IssueRef struct {
	ID     int
	Number string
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

type rankedSeriesJSON struct {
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

type rankedSeriesPageJSON struct {
	Next    *string            `json:"next"`
	Results []rankedSeriesJSON `json:"results"`
}

type rankedIssueJSON struct {
	ID         int    `json:"id"`
	Number     string `json:"number"`
	Title      string `json:"title"`
	KeyDate    string `json:"key_date"`
	OnSaleDate string `json:"on_sale_date"`
	PageCount  string `json:"page_count"`
	Rating     string `json:"rating"`
	VariantOf  *int   `json:"variant_of"`
}

type rankedIssuePageJSON struct {
	Next    *string           `json:"next"`
	Results []rankedIssueJSON `json:"results"`
}

// seriesJSON is version 1's series, which names everything else by address.
type seriesJSON struct {
	APIURL      string   `json:"api_url"`
	Name        string   `json:"name"`
	Country     string   `json:"country"`
	Language    string   `json:"language"`
	Format      string   `json:"publishing_format"`
	YearBegan   int      `json:"year_began"`
	YearEnded   int      `json:"year_ended"`
	Active      []string `json:"active_issues"`
	Descriptors []string `json:"issue_descriptors"`
	PublisherAt string   `json:"publisher"`
}

type seriesPageJSON struct {
	Next    *string      `json:"next"`
	Results []seriesJSON `json:"results"`
}

type issueJSON struct {
	APIURL     string  `json:"api_url"`
	Number     string  `json:"number"`
	Title      string  `json:"title"`
	KeyDate    string  `json:"key_date"`
	OnSaleDate string  `json:"on_sale_date"`
	PageCount  string  `json:"page_count"`
	Rating     string  `json:"rating"`
	VariantOf  *string `json:"variant_of"`
}

type publisherJSON struct {
	Name string `json:"name"`
}

// idOf takes the numeric id out of an address like ".../api/series/10814/?format=json".
func idOf(address string) int {
	path := address
	if u, err := url.Parse(address); err == nil {
		path = u.Path
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	id, _ := strconv.Atoi(parts[len(parts)-1])
	return id
}

func (s rankedSeriesJSON) series() Series {
	return Series{ID: s.ID, Name: s.Name, Country: s.Country, Language: s.Language, YearBegan: s.YearBegan, YearEnded: s.YearEnded,
		Publisher: s.Publisher.Name, IssueCount: s.IssueCount, Format: s.Format}
}

// series counts each number once: version 1 lists variants among the issues, told apart by a bracket after the number.
func (s seriesJSON) series() Series {
	out := Series{ID: idOf(s.APIURL), Name: s.Name, Country: s.Country, Language: s.Language, YearBegan: s.YearBegan, YearEnded: s.YearEnded, Format: s.Format}
	numbers := map[string]bool{}
	for i, address := range s.Active {
		ref := IssueRef{ID: idOf(address)}
		if i < len(s.Descriptors) {
			number, _, _ := strings.Cut(s.Descriptors[i], "[")
			ref.Number = strings.TrimSpace(number)
		}
		if ref.Number == "" || !numbers[ref.Number] {
			out.IssueCount++
		}
		numbers[ref.Number] = true
		out.Issues = append(out.Issues, ref)
	}
	return out
}

// get reads one address of version 1.
func (c Client) get(ctx context.Context, path string, query url.Values, into any) error {
	query.Set("format", "json")
	if err := c.http.GetJSON(ctx, c.base+path+"?"+query.Encode(), maxResponseBytes, into); err != nil {
		return httpx.ProviderError("gcd", err, ErrNotFound)
	}
	return nil
}

// getRanked reads one address of version 2 within the budget. Its failures are not the source's: version 1 answers
// then, so they are kept from what collects the sources that stayed silent.
func (c Client) getRanked(ctx context.Context, path string, query url.Values, into any) error {
	if !c.budget.take(ctx) {
		return ErrSpent
	}
	query.Set("format", "json")
	quiet, _ := httpx.Listen(ctx)
	if err := c.ranked.GetJSON(quiet, c.base+path+"?"+query.Encode(), maxResponseBytes, into); err != nil {
		c.budget.heed(err)
		return httpx.ProviderError("gcd", err, ErrNotFound)
	}
	return nil
}

// SearchSeries looks series up by name in GCD's alphabetical order, one page at a time from page 1; more is true
// while another page follows.
func (c Client) SearchSeries(ctx context.Context, name string, page int) (series []Series, more bool, err error) {
	var found seriesPageJSON
	if err := c.get(ctx, "series/name/"+url.PathEscape(name)+"/", url.Values{"page": {strconv.Itoa(max(page, 1))}}, &found); err != nil {
		return nil, false, err
	}
	for _, s := range found.Results {
		series = append(series, s.series())
	}
	return series, found.Next != nil, nil
}

// RankedSeries is SearchSeries with the series of the very name first; ErrSpent when the hour's requests are used.
func (c Client) RankedSeries(ctx context.Context, name string, page int) (series []Series, more bool, err error) {
	var found rankedSeriesPageJSON
	query := url.Values{"search": {name}, "page": {strconv.Itoa(max(page, 1))}, "page_size": {strconv.Itoa(PageSize)}}
	if err := c.getRanked(ctx, "v2/series/", query, &found); err != nil {
		return nil, false, err
	}
	for _, s := range found.Results {
		series = append(series, s.series())
	}
	return series, found.Next != nil, nil
}

// Series reads one series with its issues and its publisher's name.
func (c Client) Series(ctx context.Context, id int) (Series, error) {
	var found seriesJSON
	if err := c.get(ctx, "series/"+strconv.Itoa(id)+"/", url.Values{}, &found); err != nil {
		return Series{}, err
	}
	if found.APIURL == "" {
		return Series{}, ErrNotFound
	}
	series := found.series()
	var publisher publisherJSON
	// A series without its publisher's name is still the series.
	if publisherID := idOf(found.PublisherAt); publisherID > 0 && c.get(ctx, "publisher/"+strconv.Itoa(publisherID)+"/", url.Values{}, &publisher) == nil {
		series.Publisher = publisher.Name
	}
	return series, nil
}

// Issue reads one issue.
func (c Client) Issue(ctx context.Context, id int) (Issue, error) {
	var found issueJSON
	if err := c.get(ctx, "issue/"+strconv.Itoa(id)+"/", url.Values{}, &found); err != nil {
		return Issue{}, err
	}
	if found.APIURL == "" {
		return Issue{}, ErrNotFound
	}
	issue := Issue{ID: idOf(found.APIURL), Number: strings.TrimSpace(found.Number), Title: found.Title, KeyDate: found.KeyDate, OnSaleDate: found.OnSaleDate, Rating: found.Rating}
	issue.Pages, _ = strconv.ParseFloat(found.PageCount, 64)
	if found.VariantOf != nil {
		issue.VariantOfID = idOf(*found.VariantOf)
	}
	return issue, nil
}

// Issues reads one page of a series' issues, variants included; more is true while another page follows. ErrSpent
// when the hour's requests are used.
func (c Client) Issues(ctx context.Context, seriesID, page int) (issues []Issue, more bool, err error) {
	var found rankedIssuePageJSON
	query := url.Values{"series": {strconv.Itoa(seriesID)}, "page": {strconv.Itoa(max(page, 1))}, "page_size": {strconv.Itoa(issuePageSize)}}
	if err := c.getRanked(ctx, "v2/issues/", query, &found); err != nil {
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
