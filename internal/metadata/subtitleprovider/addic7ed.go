package subtitleprovider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// trailingYear is the "(2014)" the site appends to tell shows of one name apart.
var trailingYear = regexp.MustCompile(`\s*\(\d{4}\)$`)

const addic7edBase = "https://www.addic7ed.com"

// ErrLayoutChanged means a page no longer has the shape this provider reads; Addic7ed has no API, so it is the first sign of a site change.
var ErrLayoutChanged = errors.New("subtitleprovider: the page layout changed")

// Addic7ed reads addic7ed.com's pages, best effort: episodes only, and downloads need the cookie of a signed-in browser.
type Addic7ed struct {
	doer      Doer
	base      string
	cookie    string
	userAgent string
	clock     clock.Clock

	mu       sync.Mutex
	shows    map[string]string
	showsAt  time.Time
	showsTTL time.Duration
}

// NewAddic7ed builds the provider from the stored cookie header ("name=value; name=value").
func NewAddic7ed(doer Doer, cookie, userAgent string) (*Addic7ed, error) {
	if !strings.Contains(cookie, "=") {
		return nil, fmt.Errorf("%w: Addic7ed needs the cookie of a signed-in browser (name=value; name=value)", ErrUnauthorized)
	}
	return &Addic7ed{doer: doer, base: addic7edBase, cookie: strings.TrimSpace(cookie), userAgent: userAgent, clock: clock.NewSystem(), showsTTL: 7 * 24 * time.Hour}, nil
}

// Key names the provider.
func (*Addic7ed) Key() string { return "addic7ed" }

func (a *Addic7ed) get(ctx context.Context, path string, headers map[string]string, limit int64) (string, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return "", nil, err
	}
	request.Header.Set("Cookie", a.cookie)
	request.Header.Set("Referer", a.base+"/")
	if a.userAgent != "" {
		request.Header.Set("User-Agent", a.userAgent)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := a.doer.Do(ctx, request)
	if err != nil {
		var refused *httpx.StatusError
		if errors.As(err, &refused) && (refused.Status == http.StatusUnauthorized || refused.Status == http.StatusForbidden) {
			return "", nil, fmt.Errorf("%w: status %d", ErrUnauthorized, refused.Status)
		}
		return "", nil, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := httpx.ReadLimited(response.Body, limit)
	return response.Header.Get("Content-Type"), body, err
}

// showIDs lists the site's shows by normalised name, kept for a week.
func (a *Addic7ed) showIDs(ctx context.Context) (map[string]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shows != nil && a.clock.Now().Sub(a.showsAt) < a.showsTTL {
		return a.shows, nil
	}
	_, body, err := a.get(ctx, "/shows.php", nil, 8<<20)
	if err != nil {
		return nil, err
	}
	document, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("subtitleprovider: read Addic7ed shows: %w", err)
	}
	shows := map[string]string{}
	document.Find(`td > h3 > a[href^="/show/"]`).Each(func(_ int, link *goquery.Selection) {
		href, _ := link.Attr("href")
		id := strings.TrimPrefix(href, "/show/")
		if _, err := strconv.Atoi(id); err != nil {
			return
		}
		name := link.Text()
		shows[addic7edKey(name)] = id
		if bare := trailingYear.ReplaceAllString(strings.TrimSpace(name), ""); bare != name {
			if _, taken := shows[addic7edKey(bare)]; !taken {
				shows[addic7edKey(bare)] = id
			}
		}
	})
	if len(shows) == 0 {
		return nil, fmt.Errorf("%w: Addic7ed shows.php lists no show", ErrLayoutChanged)
	}
	a.shows, a.showsAt = shows, a.clock.Now()
	return shows, nil
}

func addic7edKey(name string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(strings.ReplaceAll(name, "&", "and")) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// Search lists the subtitles of one episode; a film, or a series the site does not list, answers nothing.
func (a *Addic7ed) Search(ctx context.Context, query Query) ([]Candidate, error) {
	if !query.IsEpisode() || query.Title == "" {
		return nil, nil
	}
	shows, err := a.showIDs(ctx)
	if err != nil {
		return nil, err
	}
	id, known := shows[addic7edKey(query.Title)]
	if !known && query.Year > 0 {
		id, known = shows[addic7edKey(fmt.Sprintf("%s (%d)", query.Title, query.Year))]
	}
	if !known {
		return nil, nil
	}
	_, body, err := a.get(ctx, "/ajax_loadShow.php?"+url.Values{"show": {id}, "season": {strconv.Itoa(query.Season)}, "langs": {"|"}, "hd": {"0"}, "hi": {"0"}}.Encode(),
		map[string]string{"Referer": a.base + "/show/" + id, "X-Requested-With": "XMLHttpRequest"}, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	document, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("subtitleprovider: read Addic7ed episodes: %w", err)
	}
	wanted := map[string]bool{}
	for _, code := range query.Languages {
		if name, ok := subsourceNames[strings.ToLower(code)]; ok {
			wanted[name] = true
		}
	}
	var out []Candidate
	document.Find("tr.epeven").Each(func(_ int, row *goquery.Selection) {
		cells := row.Find("td")
		if cells.Length() < 10 {
			return
		}
		cell := func(index int) string { return strings.TrimSpace(cells.Eq(index).Text()) }
		season, _ := strconv.Atoi(cell(0))
		episode, _ := strconv.Atoi(cell(1))
		language := subsourceCode(strings.NewReplacer(" ", "_").Replace(cell(3)))
		link, _ := cells.Eq(9).Find("a").First().Attr("href")
		if season != query.Season || episode != query.Episode || link == "" || strings.Contains(cell(5), "%") {
			return
		}
		if len(wanted) > 0 && !slicesContainsCode(query.Languages, language) {
			return
		}
		out = append(out, Candidate{
			Provider: a.Key(), ID: link, Language: language, HearingImpaired: cell(6) != "",
			Release: cell(4), FeatureTitle: query.Title, Season: season, Episode: episode,
		})
	})
	return out, nil
}

func slicesContainsCode(codes []string, code string) bool {
	for _, wanted := range codes {
		if strings.EqualFold(wanted, code) {
			return true
		}
	}
	return false
}

// Download fetches the subtitle; a page of HTML in its place is the site's daily limit.
func (a *Addic7ed) Download(ctx context.Context, candidate Candidate) (Subtitle, error) {
	if !strings.HasPrefix(candidate.ID, "/") || strings.HasPrefix(candidate.ID, "//") || strings.Contains(candidate.ID, "..") {
		return Subtitle{}, fmt.Errorf("subtitleprovider: Addic7ed path %q", candidate.ID)
	}
	contentType, data, err := a.get(ctx, candidate.ID, map[string]string{"Referer": a.base + "/"}, maxSubtitleBytes)
	if err != nil {
		return Subtitle{}, err
	}
	if strings.Contains(strings.ToLower(contentType), "text/html") {
		return Subtitle{}, fmt.Errorf("%w: Addic7ed sent a page instead of a subtitle (daily limit or expired cookie)", ErrUnauthorized)
	}
	return subtitleFromArchive(candidate.ID+".srt", data)
}
