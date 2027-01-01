// Package gcd reads the Grand Comics Database (comics.org), CC BY-SA 4.0: a library that uses it credits comics.org.
// Version 1 of its API carries the bulk; version 2 ranks the very title first and lists in bulk, but allows few requests.
package gcd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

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

// Doer is the one method of httpx.Client this package needs.
type Doer interface {
	Do(ctx context.Context, request *http.Request) (*http.Response, error)
}

// Client asks GCD; it needs no key, and an account of comics.org raises what may be asked.
type Client struct {
	http, ranked Doer
	budget       *Budget
	// account answers "user:password", empty without one; nil has none.
	account func() string
	base    string
}

// New builds a client. ranked asks version 2 and has its own limiter bucket, so a refusal there pauses nothing else.
func New(client, ranked Doer, budget *Budget, account func() string) Client {
	return Client{http: client, ranked: ranked, budget: budget, account: account, base: baseURL}
}

// signedIn answers the account to ask with, empty without one or while comics.org refuses it.
func (c Client) signedIn() string {
	if c.account == nil {
		return ""
	}
	return c.budget.usable(c.account())
}

// fetch reads one address, as the account where one is named.
func (c Client) fetch(ctx context.Context, doer Doer, address, account string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	if account != "" {
		user, password, _ := strings.Cut(account, ":")
		request.SetBasicAuth(user, password)
	}
	response, err := doer.Do(ctx, request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	return httpx.ReadLimited(response.Body, maxResponseBytes)
}

// ask reads one address of a version within its budget, a kept answer costing nothing; until is set when the budget
// or comics.org holds the version back.
func (c Client) ask(ctx context.Context, doer Doer, version int, address string, into any) (until time.Time, err error) {
	if body, kept := c.budget.recall(address); kept {
		return time.Time{}, json.Unmarshal(body, into)
	}
	account := c.signedIn()
	if until, ok := c.budget.take(ctx, version, account != ""); !ok {
		return until, ErrSpent
	}
	body, err := c.fetch(ctx, doer, address, account)
	if account != "" && refused(err) {
		c.budget.turnAway(account)
		if until, ok := c.budget.take(ctx, version, false); !ok {
			return until, ErrSpent
		}
		body, err = c.fetch(ctx, doer, address, "")
	}
	if err != nil {
		until, _ := c.budget.heed(version, err)
		var paused *httpx.PausedError
		if errors.As(err, &paused) {
			until = paused.Until
		}
		return until, err
	}
	if err := json.Unmarshal(body, into); err != nil {
		return time.Time{}, err
	}
	c.budget.keep(address, body)
	return time.Time{}, nil
}

// Paused answers until when a scan may ask comics.org nothing, false while it may.
func (c Client) Paused() (time.Time, bool) {
	account := ""
	if c.account != nil {
		account = c.account()
	}
	return c.budget.Paused(account)
}

// refused says comics.org turned the account away.
func refused(err error) bool {
	var status *httpx.StatusError
	return errors.As(err, &status) && (status.Status == http.StatusUnauthorized || status.Status == http.StatusForbidden)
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
	// Binding is how its issues are bound ("saddle-stitched", "trade paperback"...).
	Binding string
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
	Binding    string `json:"binding"`
	YearBegan  int    `json:"year_began"`
	YearEnded  int    `json:"year_ended"`
	IssueCount int    `json:"issue_count"`
	Publisher  struct {
		ID   int    `json:"id"`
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
	Binding     string   `json:"binding"`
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
		Publisher: s.Publisher.Name, IssueCount: s.IssueCount, Format: s.Format, Binding: s.Binding}
}

// series counts each number once: version 1 lists variants among the issues, told apart by a bracket after the number.
func (s seriesJSON) series() Series {
	out := Series{ID: idOf(s.APIURL), Name: s.Name, Country: s.Country, Language: s.Language, YearBegan: s.YearBegan, YearEnded: s.YearEnded, Format: s.Format, Binding: s.Binding}
	numbers := map[string]bool{}
	for i, address := range s.Active {
		ref := IssueRef{ID: idOf(address)}
		if i < len(s.Descriptors) {
			number, _, _ := strings.Cut(s.Descriptors[i], "[")
			// A collected book is listed with its title after the number.
			number, _, _ = strings.Cut(number, " - ")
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

// get reads one address of version 1. Held back, it is silent until a time, which what listens to ctx is told.
func (c Client) get(ctx context.Context, path string, query url.Values, into any) error {
	query.Set("format", "json")
	until, err := c.ask(ctx, c.http, versionPlain, c.base+path+"?"+query.Encode(), into)
	if err == nil {
		return nil
	}
	if !until.IsZero() {
		err = &httpx.PausedError{Provider: SourceName, Until: until}
		httpx.Heed(ctx, err)
		return fmt.Errorf("gcd: %w", err)
	}
	return httpx.ProviderError(SourceName, err, ErrNotFound)
}

// getRanked reads one address of version 2. Its failures are not the source's: version 1 answers then, so they are
// kept from what collects the sources that stayed silent.
func (c Client) getRanked(ctx context.Context, path string, query url.Values, into any) error {
	query.Set("format", "json")
	quiet, _ := httpx.Listen(ctx)
	until, err := c.ask(quiet, c.ranked, versionRanked, c.base+path+"?"+query.Encode(), into)
	if err == nil {
		return nil
	}
	if !until.IsZero() {
		return &SpentError{Until: until}
	}
	return httpx.ProviderError(SourceName, err, ErrNotFound)
}

// ErrRefused means comics.org did not take the account.
var ErrRefused = errors.New("gcd: comics.org refused the account (user name and password)")

// Ping asks one cheap question as the account, without falling back, so a wrong password shows.
func (c Client) Ping(ctx context.Context) error {
	account := ""
	if c.account != nil {
		account = c.account()
	}
	if _, ok := c.budget.take(ctx, versionRanked, account != ""); !ok {
		return ErrSpent
	}
	_, err := c.fetch(ctx, c.ranked, c.base+"v2/publishers/?"+url.Values{"format": {"json"}, "page_size": {"1"}}.Encode(), account)
	if account != "" && refused(err) {
		c.budget.turnAway(account)
		return ErrRefused
	}
	if err != nil {
		return httpx.ProviderError("gcd", err, ErrNotFound)
	}
	c.budget.accept(account)
	return nil
}

// Release is one issue as the list of a week's issues names it.
type Release struct {
	IssueID, SeriesID int
	SeriesName        string
	Number, Title     string
	// OnSale is YYYY-MM-DD.
	OnSale string
	// Publisher is the publisher as the issue's indicia print it, Brands the marks on its cover; both may be empty.
	Publisher string
	Brands    []string
	Cover     string
}

type namedJSON struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type releasePageJSON struct {
	Next    *string `json:"next"`
	Results []struct {
		ID         int         `json:"id"`
		Series     namedJSON   `json:"series"`
		Number     string      `json:"number"`
		Title      string      `json:"title"`
		OnSaleDate string      `json:"on_sale_date"`
		Indicia    *namedJSON  `json:"indicia_publisher"`
		Brands     []namedJSON `json:"brand_emblems"`
		CoverURL   string      `json:"cover_url"`
	} `json:"results"`
}

const (
	// releasePageSize is the most version 2 lists at once, maxReleasePages what one week is read to.
	releasePageSize = 200
	maxReleasePages = 5
)

// Releases lists the issues on sale in an ISO week, variants left out; one request for every 200.
func (c Client) Releases(ctx context.Context, year, week int) ([]Release, error) {
	var out []Release
	for page := 1; page <= maxReleasePages; page++ {
		var found releasePageJSON
		query := url.Values{"on_sale_iso_week": {fmt.Sprintf("%04d-W%02d", year, week)}, "variant_of": {"false"},
			"page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(releasePageSize)}}
		if err := c.getRanked(ctx, "v2/issues/", query, &found); err != nil {
			return nil, err
		}
		for _, i := range found.Results {
			release := Release{IssueID: i.ID, SeriesID: i.Series.ID, SeriesName: i.Series.Name, Number: strings.TrimSpace(i.Number), Title: i.Title,
				OnSale: i.OnSaleDate, Cover: i.CoverURL}
			if i.Indicia != nil {
				release.Publisher = i.Indicia.Name
			}
			for _, brand := range i.Brands {
				release.Brands = append(release.Brands, brand.Name)
			}
			out = append(out, release)
		}
		if found.Next == nil {
			break
		}
	}
	return out, nil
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
		c.budget.learn(s.Publisher.ID, s.Publisher.Name)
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
	publisherID := idOf(found.PublisherAt)
	if series.Publisher = c.budget.publisher(publisherID); series.Publisher == "" && publisherID > 0 {
		var publisher publisherJSON
		// A series without its publisher's name is still the series.
		if c.get(ctx, publisherPath(publisherID), url.Values{}, &publisher) == nil {
			series.Publisher = publisher.Name
			c.budget.learn(publisherID, publisher.Name)
		}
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
