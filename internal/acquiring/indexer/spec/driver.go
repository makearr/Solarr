package spec

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/extract"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// maxAnswerBytes bounds one page read from a site.
const maxAnswerBytes = 8 << 20

// maxRows bounds the releases read from one answer.
const maxRows = 500

// ErrLoginFailed means the site refused the sign-in; the message is the site's own when it gave one.
var ErrLoginFailed = errors.New("spec: sign-in refused")

// Driver searches one site by its spec. Settings holds what the owner filled in (user name, password, cookie, choices).
type Driver struct {
	spec     Spec
	http     *httpx.Client
	clock    clock.Clock
	baseURL  string
	settings map[string]string
}

var (
	_ indexer.Driver   = (*Driver)(nil)
	_ indexer.OnePager = (*Driver)(nil)
)

// New builds the driver. baseURL is one of the spec's links, or the owner's own address.
func New(spec Spec, client *httpx.Client, cl clock.Clock, baseURL string, settings map[string]string) *Driver {
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	return &Driver{spec: spec, http: client, clock: cl, baseURL: baseURL, settings: settings}
}

// OnePage marks that a site is read by its first page only (indexer.OnePager).
func (d *Driver) OnePage() {}

// Capabilities answers the categories and search modes of the spec, and proves the sign-in when the site needs one.
func (d *Driver) Capabilities(ctx context.Context) (indexer.Capabilities, error) {
	if d.signsIn() {
		if err := d.login(ctx); err != nil {
			return indexer.Capabilities{}, err
		}
	}
	if d.spec.Login == nil || d.spec.Login.Method == "" || d.spec.Login.Method == "none" {
		// Nothing to sign in to: reaching the site is the whole proof.
		if _, err := d.fetch(ctx, http.MethodGet, d.baseURL, nil, nil); err != nil {
			return indexer.Capabilities{}, err
		}
	}
	return indexer.Capabilities{Categories: d.spec.Categories(), Search: d.spec.SearchModes()}, nil
}

func (d *Driver) variables() *Variables {
	variables := extract.NewVariables(d.clock.Now())
	for _, setting := range d.spec.Settings {
		switch setting.Type {
		case "checkbox":
			value, set := d.settings[setting.Name]
			if !set {
				value = setting.Default
			}
			variables.Config[setting.Name] = value == "true" || value == "True"
		case "text", "password", "select":
			value, set := d.settings[setting.Name]
			if !set {
				value = setting.Default
			}
			variables.Config[setting.Name] = value
		}
	}
	for name, value := range d.settings {
		if _, known := variables.Config[name]; !known {
			variables.Config[name] = value
		}
	}
	variables.Config["sitelink"] = d.baseURL
	return variables
}

// resolve makes a path from a spec absolute against the site.
func (d *Driver) resolve(path string) (string, error) {
	base, err := url.Parse(d.baseURL)
	if err != nil {
		return "", err
	}
	target, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(target).String(), nil
}

type page struct {
	// raw is the answer as it was sent, which a file must stay; body is its text as UTF-8.
	raw  []byte
	body []byte
	url  string
}

// fetch sends one request and reads the answer as UTF-8. A form is sent as the body of a POST.
func (d *Driver) fetch(ctx context.Context, method, target string, form url.Values, headers map[string][]string) (page, error) {
	var sent io.Reader
	if method == http.MethodPost {
		sent = strings.NewReader(d.encodeValues(form))
	}
	request, err := http.NewRequestWithContext(ctx, method, target, sent)
	if err != nil {
		return page{}, err
	}
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	// The owner's cookie and the spec's headers (which may carry a key) go to the tracker only, never to a host a page linked to.
	if d.sameSite(target) {
		for name, values := range headers {
			for _, value := range values {
				rendered, err := extract.Render(value, d.variables())
				if err != nil {
					return page{}, err
				}
				request.Header.Add(name, rendered)
			}
		}
		if cookie := d.settings["cookie"]; cookie != "" && d.spec.Login != nil && d.spec.Login.Method == "cookie" {
			request.Header.Set("Cookie", cookie)
		}
	}
	response, err := d.http.Do(ctx, request)
	if err != nil {
		return page{}, err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxAnswerBytes+1))
	if err != nil {
		return page{}, fmt.Errorf("spec: read %s: %w", d.spec.ID, err)
	}
	if len(raw) > maxAnswerBytes {
		return page{}, fmt.Errorf("spec: %s answered more than %d bytes", d.spec.ID, maxAnswerBytes)
	}
	contentType := response.Header.Get("Content-Type")
	if !strings.Contains(strings.ToLower(contentType), "charset") && d.encoder() != nil {
		contentType += "; charset=" + d.spec.Encoding
	}
	body := raw
	if reader, err := charset.NewReader(bytes.NewReader(raw), contentType); err == nil {
		if decoded, err := io.ReadAll(reader); err == nil {
			body = decoded
		}
	}
	finalURL := target
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	return page{raw: raw, body: body, url: finalURL}, nil
}

func (p page) document() (*goquery.Document, error) {
	return goquery.NewDocumentFromReader(bytes.NewReader(p.body))
}

// errorMessage looks for the error selectors in a page; a match returns the site's message.
func (d *Driver) errorMessage(selectors []ErrorSelector, found *goquery.Document) (string, bool) {
	for _, one := range selectors {
		selector, err := extract.Render(one.Selector, d.variables())
		if err != nil || selector == "" {
			continue
		}
		matched := found.Find(selector)
		if matched.Length() == 0 {
			continue
		}
		message := strings.TrimSpace(matched.First().Text())
		if one.Message != nil {
			if value, ok, err := extract.ReadField(extract.HTMLNode{Selection: found.Selection}, *one.Message, extract.FilterContext{Variables: d.variables(), Now: d.clock.Now()}); err == nil && ok {
				message = value
			}
		}
		return message, true
	}
	return "", false
}

// signIn signs in as the spec says. A cookie login only sets the owner's cookie, which every request carries.
func (d *Driver) signIn(ctx context.Context) error {
	login := d.spec.Login
	if login.Captcha != nil && login.Captcha.Type != "" {
		return fmt.Errorf("%w: the site asks a captcha, which Solarr cannot answer", ErrLoginFailed)
	}
	variables := d.variables()
	if jar := d.http.CookieJar(); jar != nil {
		if base, err := url.Parse(d.baseURL); err == nil {
			for _, cookie := range login.Cookies {
				if name, value, ok := strings.Cut(cookie, "="); ok {
					jar.SetCookies(base, []*http.Cookie{{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value), Path: "/"}})
				}
			}
		}
	}
	inputs := url.Values{}
	target, err := extract.Render(login.Path, variables)
	if err != nil {
		return err
	}
	if target, err = d.resolve(target); err != nil {
		return err
	}
	method := http.MethodPost
	switch login.Method {
	case "form":
		submit, loadedForm, err := d.formInputs(ctx, target, login)
		if err != nil {
			return err
		}
		inputs, target = loadedForm, submit
	case "get":
		// One request proves the key; the answer is often JSON, so there is no form to look for.
		method = http.MethodGet
	}
	for name, template := range login.Inputs {
		value, err := extract.Render(template, variables)
		if err != nil {
			return err
		}
		inputs.Set(name, value)
	}
	if login.SubmitPath != "" {
		if target, err = d.resolve(login.SubmitPath); err != nil {
			return err
		}
	}
	if method == http.MethodGet {
		target = withQuery(target, d.encodeValues(inputs))
	}
	answer, err := d.fetch(ctx, method, target, inputs, d.loginHeaders())
	if err != nil {
		return loginError(err)
	}
	found, err := answer.document()
	if err != nil {
		return err
	}
	if message, failed := d.errorMessage(login.Error, found); failed {
		return fmt.Errorf("%w: %s", ErrLoginFailed, message)
	}
	return d.loginTest(ctx, login)
}

// formInputs loads the sign-in page and answers where its form submits and the fields it already holds (hidden tokens).
func (d *Driver) formInputs(ctx context.Context, target string, login *Login) (string, url.Values, error) {
	answer, err := d.fetch(ctx, http.MethodGet, target, nil, d.loginHeaders())
	if err != nil {
		return "", nil, loginError(err)
	}
	found, err := answer.document()
	if err != nil {
		return "", nil, err
	}
	formSelector := login.Form
	if formSelector == "" {
		formSelector = "form"
	}
	form := found.Find(formSelector).First()
	if form.Length() == 0 {
		return "", nil, fmt.Errorf("%w: the sign-in form was not on the page", ErrLoginFailed)
	}
	values := url.Values{}
	form.Find("input[name]").Each(func(_ int, input *goquery.Selection) {
		name, _ := input.Attr("name")
		value, _ := input.Attr("value")
		if kind, _ := input.Attr("type"); kind != "submit" && kind != "button" && kind != "checkbox" && kind != "radio" {
			values.Set(name, value)
		}
	})
	submit := answer.url
	if action, ok := form.Attr("action"); ok && action != "" {
		if base, err := url.Parse(answer.url); err == nil {
			if relative, err := url.Parse(action); err == nil {
				submit = base.ResolveReference(relative).String()
			}
		}
	}
	for name, extractor := range login.SelectorInputs {
		if value, ok, err := extract.ReadField(extract.HTMLNode{Selection: found.Selection}, extractor, extract.FilterContext{Variables: d.variables(), Now: d.clock.Now()}); err == nil && ok {
			values.Set(name, value)
		}
	}
	return submit, values, nil
}

// loginTest opens a page only a signed-in visitor sees.
func (d *Driver) loginTest(ctx context.Context, login *Login) error {
	if login.Test == nil || login.Test.Selector == "" {
		return nil
	}
	target, err := d.resolve(login.Test.Path)
	if err != nil {
		return err
	}
	answer, err := d.fetch(ctx, http.MethodGet, target, nil, d.loginHeaders())
	if err != nil {
		return loginError(err)
	}
	found, err := answer.document()
	if err != nil {
		return err
	}
	if found.Find(login.Test.Selector).Length() == 0 {
		return fmt.Errorf("%w: the site did not show a signed-in page", ErrLoginFailed)
	}
	return nil
}

// loginHeaders are the headers a sign-in sends: its own, else the search's, where an API site's spec puts the key.
func (d *Driver) loginHeaders() map[string][]string {
	if len(d.spec.Login.Headers) > 0 {
		return d.spec.Login.Headers
	}
	return d.spec.Search.Headers
}

// loginError tells a site that refused the sign-in from one that did not answer it: only the first is ErrLoginFailed.
func loginError(err error) error {
	var status *httpx.StatusError
	if errors.As(err, &status) && status.Status < http.StatusInternalServerError && status.Status != http.StatusTooManyRequests {
		return fmt.Errorf("%w: %w", ErrLoginFailed, err)
	}
	return fmt.Errorf("spec: sign in: %w", err)
}

// withQuery adds an encoded query to an address that may already have one.
func withQuery(target, query string) string {
	switch {
	case query == "":
		return target
	case strings.Contains(target, "?"):
		return target + "&" + query
	}
	return target + "?" + query
}

var sizePattern = regexp.MustCompile(`(?i)^\s*([\d.,]+)\s*([kmgtp]?)i?b?\s*$`)

// parseSize reads "1.5 GB", "700MiB" or a plain number of bytes.
func parseSize(text string) int64 {
	match := sizePattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return 0
	}
	number := match[1]
	switch {
	case strings.Contains(number, ",") && strings.Contains(number, "."):
		number = strings.ReplaceAll(number, ",", "")
	case strings.Count(number, ",") == 1 && len(number)-strings.Index(number, ",") <= 3:
		number = strings.Replace(number, ",", ".", 1)
	default:
		number = strings.ReplaceAll(number, ",", "")
	}
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0
	}
	unit := strings.ToLower(match[2])
	for _, step := range "kmgtp" {
		if unit == "" {
			break
		}
		value *= 1024
		if string(step) == unit {
			break
		}
	}
	return int64(value)
}

func parseCount(text string) int {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, text)
	count, _ := strconv.Atoi(digits)
	return count
}

// futureSlack is how far past now a release date may read before it is taken for a misread (clock skew, zone offsets).
const futureSlack = 48 * time.Hour

// parseDate reads a release date; the zero time means the page gave none, or none that can be right.
func parseDate(text string, now time.Time) time.Time {
	text = strings.TrimSpace(text)
	parsed, ok := readDate(text, now)
	if !ok || parsed.After(now.Add(futureSlack)) {
		return time.Time{}
	}
	return parsed
}

func readDate(text string, now time.Time) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed, true
	}
	if parsed, ok := extract.ParseFuzzyTime(text, now); ok {
		return parsed, true
	}
	number, err := strconv.ParseInt(text, 10, 64)
	switch {
	case err != nil:
		return time.Time{}, false
	case number >= 1e8 && number < 1e11:
		return time.Unix(number, 0), true
	case number >= 1e11 && number < 1e14:
		return time.UnixMilli(number), true
	}
	return time.Time{}, false
}

// Search runs the spec's search paths for the request.
func (d *Driver) Search(ctx context.Context, request indexer.SearchRequest) ([]indexer.RawItem, error) {
	variables := d.variables()
	variables.Keywords = request.Query
	for key, value := range request.Extra {
		variables.Query[queryKey(key)] = value
	}
	variables.Query["Q"] = request.Query
	if variables.Keywords == "" && (variables.Query["Artist"] != "" || variables.Query["Album"] != "") {
		variables.Keywords = strings.TrimSpace(variables.Query["Artist"] + " " + variables.Query["Album"])
	}
	filtered, err := extract.ApplyFilters(variables.Keywords, d.spec.Search.KeywordsFilters, extract.FilterContext{Variables: variables, Now: d.clock.Now()})
	if err != nil {
		return nil, err
	}
	variables.Keywords = filtered

	wanted := request.Categories
	variables.Categories = d.spec.siteCategories(wanted)
	if len(wanted) > 0 && len(variables.Categories) == 0 {
		return nil, nil
	}

	// The paths are asked one by one, and one that fails does not take the others' releases with it.
	var items []indexer.RawItem
	var failures []error
	for _, path := range d.spec.Search.Paths {
		if !d.pathServes(path, wanted) {
			continue
		}
		found, err := d.searchPath(ctx, path, variables)
		items = append(items, found...)
		if err != nil {
			failures = append(failures, err)
			if ctx.Err() != nil || errors.Is(err, ErrLoginFailed) {
				break
			}
		}
	}
	return items, errors.Join(failures...)
}

// queryKey names a search parameter the way templates do: ids in capitals, the rest capitalised.
func queryKey(key string) string {
	switch lower := strings.ToLower(key); lower {
	case "imdbid", "tvdbid", "tmdbid", "tvmazeid", "traktid", "doubanid", "rid":
		return strings.ToUpper(lower)
	default:
		if lower == "" {
			return key
		}
		return strings.ToUpper(lower[:1]) + lower[1:]
	}
}

// pathServes reports whether a search path is for any of the categories asked for.
func (d *Driver) pathServes(path SearchPath, wanted []int) bool {
	if len(path.Categories) == 0 || len(wanted) == 0 {
		return true
	}
	for _, mapping := range d.spec.Caps.Categories {
		if mapping.wantedBy(wanted) && slices.ContainsFunc(path.Categories, func(category string) bool {
			return mapping.Cat == category || strings.HasPrefix(mapping.Cat, category+"/") || mapping.ID == category
		}) {
			return true
		}
	}
	return false
}

func (d *Driver) searchPath(ctx context.Context, path SearchPath, variables *Variables) ([]indexer.RawItem, error) {
	inputs := url.Values{}
	merged := map[string]string{}
	for name, value := range d.spec.Search.Inputs {
		merged[name] = value
	}
	for name, value := range path.Inputs {
		merged[name] = value
	}
	raw := ""
	for name, template := range merged {
		value, err := extract.Render(template, variables)
		if err != nil {
			return nil, err
		}
		if name == "$raw" {
			raw = value
			continue
		}
		if value == "" && !d.spec.Search.AllowEmptyInputs {
			continue
		}
		inputs.Add(name, value)
	}
	target, err := extract.Render(path.Path, variables)
	if err != nil {
		return nil, err
	}
	if target, err = d.resolve(target); err != nil {
		return nil, err
	}
	method := http.MethodGet
	if strings.EqualFold(path.Method, "post") {
		method = http.MethodPost
	}
	if method == http.MethodGet {
		query := d.encodeValues(inputs)
		if raw != "" {
			query = strings.TrimPrefix(query+"&"+raw, "&")
		}
		target = withQuery(target, query)
	}

	answer, err := d.searchRequest(ctx, method, target, inputs)
	if err != nil {
		return nil, err
	}
	kind := path.Response["type"]
	if kind == "" {
		kind = "html"
	}
	if message := path.Response["noResultsMessage"]; message != "" && bytes.Contains(answer.body, []byte(message)) {
		return nil, nil
	}
	rows, err := d.rows(kind, answer, variables)
	if err != nil {
		return nil, err
	}
	var items []indexer.RawItem
	var firstFailure error
	for _, row := range rows {
		item, ok, err := d.item(row, variables)
		if err != nil {
			if !errors.Is(err, extract.ErrFieldMissing) && firstFailure == nil {
				firstFailure = err
			}
			continue
		}
		if ok {
			items = append(items, item)
		}
		if len(items) >= maxRows {
			break
		}
	}
	// One row a filter cannot read is skipped; a page none could be read from is an error.
	if len(items) == 0 && firstFailure != nil {
		return nil, firstFailure
	}
	return items, nil
}

// searchRequest sends the search, signing in first when the site needs it and again once if it says it was signed out.
func (d *Driver) searchRequest(ctx context.Context, method, target string, form url.Values) (page, error) {
	needsLogin := d.signsIn()
	// Signed in before the first search: an anonymous visit may set a cookie of its own and answer an empty page.
	if needsLogin && d.http.CookieJar() != nil && !d.hasCookies() && !d.signedInLately() {
		if err := d.login(ctx); err != nil {
			return page{}, err
		}
	}
	for attempt := 0; ; attempt++ {
		answer, err := d.fetch(ctx, method, target, form, d.spec.Search.Headers)
		if err != nil {
			var status *httpx.StatusError
			if needsLogin && attempt == 0 && errors.As(err, &status) && (status.Status == http.StatusUnauthorized || status.Status == http.StatusForbidden) {
				if err := d.login(ctx); err != nil {
					return page{}, err
				}
				continue
			}
			return page{}, err
		}
		if len(d.spec.Search.Error) > 0 && answerIsHTML(answer.body) {
			if found, err := answer.document(); err == nil {
				if message, failed := d.errorMessage(d.spec.Search.Error, found); failed {
					if needsLogin && attempt == 0 {
						if err := d.login(ctx); err != nil {
							return page{}, err
						}
						continue
					}
					return page{}, fmt.Errorf("spec: %s: %s", d.spec.ID, message)
				}
			}
		}
		if needsLogin && attempt == 0 && d.signedOut(answer) && !d.signedInLately() {
			if err := d.login(ctx); err != nil {
				return page{}, err
			}
			continue
		}
		return answer, nil
	}
}

// signsIn reports whether the site has a sign-in to perform; the owner's cookie is sent with every request instead.
func (d *Driver) signsIn() bool {
	if d.spec.Login == nil {
		return false
	}
	switch d.spec.Login.Method {
	case "", "none", "cookie":
		return false
	}
	return true
}

// signedOut reports a page that lacks what the spec says every signed-in visitor sees.
func (d *Driver) signedOut(answer page) bool {
	test := d.spec.Login.Test
	if test == nil || test.Selector == "" || !answerIsHTML(answer.body) {
		return false
	}
	found, err := answer.document()
	return err == nil && found.Find(test.Selector).Length() == 0
}

// hasCookies reports whether the jar holds any cookie for the site: none means nobody has signed in yet.
func (d *Driver) hasCookies() bool {
	base, err := url.Parse(d.baseURL)
	if err != nil {
		return false
	}
	return len(d.http.CookieJar().Cookies(base)) > 0
}

func answerIsHTML(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '<'
}

// row is one release in an answer.
type row struct {
	source extract.Node
	// heading is the text of the date heading above the row, empty when the spec has none.
	heading string
}

func (d *Driver) rows(kind string, answer page, variables *Variables) ([]row, error) {
	spec := d.spec.Search.Rows
	selector, err := extract.Render(spec.Selector, variables)
	if err != nil {
		return nil, err
	}
	body := answer.body
	for _, filter := range d.spec.Search.PreprocessingFilters {
		filtered, err := extract.ApplyFilter(string(body), filter.Name, filter.Args, extract.FilterContext{Variables: variables, Now: d.clock.Now()})
		if err != nil {
			return nil, err
		}
		body = []byte(filtered)
	}
	if kind == "json" {
		var decoded any
		if err := json.Unmarshal(body, &decoded); err != nil {
			return nil, fmt.Errorf("spec: %s did not answer JSON: %w", d.spec.ID, err)
		}
		return d.jsonRows(decoded, selector, spec), nil
	}
	found, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if spec.Remove != "" {
		found.Find(spec.Remove).Remove()
	}
	selection := found.Find(selector)
	after := 0
	if spec.After != "" {
		after, _ = strconv.Atoi(spec.After)
	}
	var rows []row
	selection.Each(func(index int, one *goquery.Selection) {
		if index >= after {
			rows = append(rows, row{source: extract.HTMLNode{Selection: one}, heading: d.dateHeading(one, spec.DateHeaders, variables)})
		}
	})
	return rows, nil
}

// dateHeading finds the nearest heading before the row, climbing out of the row's parents, and runs the spec's filters over its text.
func (d *Driver) dateHeading(one *goquery.Selection, headers *DateHeaders, variables *Variables) string {
	if headers == nil || headers.Selector == "" {
		return ""
	}
	selector, err := extract.Render(headers.Selector, variables)
	if err != nil {
		return ""
	}
	for level := one; level.Length() > 0; level = level.Parent() {
		for earlier := level.Prev(); earlier.Length() > 0; earlier = earlier.Prev() {
			heading := earlier
			if !earlier.Is(selector) {
				heading = earlier.Find(selector).First()
			}
			if heading.Length() == 0 {
				continue
			}
			text, err := extract.ApplyFilters(strings.TrimSpace(heading.Text()), headers.Filters, extract.FilterContext{Variables: variables, Now: d.clock.Now()})
			if err != nil {
				return ""
			}
			return strings.TrimSpace(text)
		}
	}
	return ""
}

func (d *Driver) jsonRows(decoded any, selector string, spec Rows) []row {
	root := extract.JSONNode{Value: decoded}
	base, conditions := extract.SplitConditions(selector)
	selected, ok := root.Path(base)
	if !ok {
		return nil
	}
	var rows []row
	add := func(element any, parents []any) {
		candidate := extract.JSONNode{Value: element, Parents: parents}
		if !extract.Holds(candidate, conditions) {
			return
		}
		if spec.Attribute != "" {
			inner, ok := candidate.Path(spec.Attribute)
			if !ok {
				return
			}
			if list, isList := inner.([]any); isList {
				for _, one := range list {
					rows = append(rows, row{source: extract.JSONNode{Value: one, Parents: append(slices.Clone(parents), element)}})
				}
				return
			}
			element = inner
		}
		if list, isList := element.([]any); isList && spec.Multiple {
			for _, one := range list {
				rows = append(rows, row{source: extract.JSONNode{Value: one, Parents: parents}})
			}
			return
		}
		rows = append(rows, row{source: extract.JSONNode{Value: element, Parents: parents}})
	}
	parents := []any{decoded}
	switch typed := selected.(type) {
	case []any:
		for _, element := range typed {
			add(element, parents)
		}
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			add(typed[key], append(slices.Clone(parents), typed))
		}
	}
	return rows
}

// item reads one row's fields in order, each able to name the ones before it, and builds the release.
func (d *Driver) item(source row, variables *Variables) (indexer.RawItem, bool, error) {
	rowVars := *variables
	rowVars.Result = map[string]string{}
	context := extract.FilterContext{Variables: &rowVars, Now: d.clock.Now()}
	for _, field := range d.spec.Search.Fields {
		name, modifier, _ := strings.Cut(field.Name, "|")
		value, found, err := extract.ReadField(source.source, field, context)
		if err != nil {
			return indexer.RawItem{}, false, err
		}
		if !found {
			continue
		}
		if modifier == "append" {
			value = rowVars.Result[name] + value
		}
		rowVars.Result[name] = value
	}
	result := rowVars.Result
	if result["date"] == "" {
		result["date"] = source.heading
	}
	title := strings.TrimSpace(result["title"])
	if title == "" {
		return indexer.RawItem{}, false, nil
	}
	item := indexer.RawItem{Title: title}
	details := d.absolute(result["details"])
	link := d.absolute(result["download"])
	magnet := result["magnet"]
	if strings.HasPrefix(link, "magnet:") {
		magnet, link = link, ""
	}
	if magnet == "" && result["infohash"] != "" && link == "" {
		magnet = indexer.Magnet(result["infohash"], title, nil)
	}
	switch {
	case link != "":
		item.Link = link
	case magnet != "":
		item.Link = magnet
	case details != "":
		item.Link = details
	default:
		return indexer.RawItem{}, false, nil
	}
	item.GUID = cmp.Or(details, item.Link)
	item.InfoHash = strings.ToLower(result["infohash"])
	item.SizeBytes = parseSize(result["size"])
	item.Seeders = parseCount(result["seeders"])
	item.Peers = item.Seeders + parseCount(result["leechers"])
	item.PublishedAt = parseDate(result["date"], d.clock.Now())
	item.IDs = indexer.IDs(map[string]string{
		"tvdb": result["tvdbid"], "tvmaze": result["tvmazeid"], "tmdb": result["tmdbid"], "imdb": result["imdbid"],
	})
	item.Grabs = parseCount(result["grabs"])
	item.MinimumRatio, _ = strconv.ParseFloat(strings.TrimSpace(result["minimumratio"]), 64)
	seedSeconds, _ := strconv.ParseFloat(strings.TrimSpace(result["minimumseedtime"]), 64)
	item.MinimumSeedTime = time.Duration(seedSeconds * float64(time.Second))
	if factor, err := strconv.ParseFloat(strings.TrimSpace(result["downloadvolumefactor"]), 64); err == nil {
		item.DownloadVolumeFactor = &factor
	}
	if id, ok := d.spec.categoryOf(result["category"]); ok {
		item.Categories = []int{id}
	} else if id, ok := d.spec.categoryOf(result["categorydesc"]); ok {
		item.Categories = []int{id}
	} else {
		item.Categories = []int{8000}
	}
	return item, true, nil
}

// absolute makes a link from a page absolute; a magnet link and an empty value stay as they are.
func (d *Driver) absolute(link string) string {
	link = strings.TrimSpace(link)
	if link == "" || strings.HasPrefix(link, "magnet:") {
		return link
	}
	resolved, err := d.resolve(link)
	if err != nil {
		return link
	}
	return resolved
}

// encoder is the encoder of the character set the site expects requests in; nil for UTF-8.
func (d *Driver) encoder() *encoding.Encoder {
	name := strings.ToLower(d.spec.Encoding)
	if name == "" || name == "utf-8" || name == "utf8" {
		return nil
	}
	found, err := htmlindex.Get(name)
	if err != nil {
		return nil
	}
	return found.NewEncoder()
}

// encodeValues writes a form or query as the site expects it: each key and value in its character set, then escaped.
func (d *Driver) encodeValues(values url.Values) string {
	encoder := d.encoder()
	if encoder == nil {
		return values.Encode()
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	escape := func(text string) string {
		if converted, err := encoder.String(text); err == nil {
			text = converted
		}
		return url.QueryEscape(text)
	}
	var out strings.Builder
	for _, key := range keys {
		for _, value := range values[key] {
			if out.Len() > 0 {
				out.WriteByte('&')
			}
			out.WriteString(escape(key) + "=" + escape(value))
		}
	}
	return out.String()
}
