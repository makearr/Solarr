// Package acoustid looks a Chromaprint fingerprint up at acoustid.org (ADR-29, D12); it only identifies, returning MusicBrainz ids the caller resolves through the ordered sources.
package acoustid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// Name is this source's own rate-limit bucket and breaker key (ADR-13).
const Name = "acoustid"

// DefaultBaseURL is acoustid.org's own v2 endpoint.
const DefaultBaseURL = "https://api.acoustid.org/v2"

// ErrNoKey means no API key is configured, so the rung reports itself disabled rather than failing (D12); skipped files re-run once a key appears.
var ErrNoKey = errors.New("acoustid: no API key configured")

// ErrUserKeyRequired means AcoustID refused a lookup that carried no user key (error 21, required from 2027-01-01); it
// reads as ErrNoKey, so what is skipped runs again once one is stored.
var ErrUserKeyRequired = fmt.Errorf("acoustid: lookups need your own user key: %w", ErrNoKey)

// ErrKeyRejected is AcoustID refusing the application key itself (error 4).
var ErrKeyRejected = errors.New("acoustid: the API key was refused")

// codeInvalidKey and codeUserKeyRequired are AcoustID's error codes for a wrong application key and a missing user key.
const (
	codeInvalidKey      = 4
	codeUserKeyRequired = 21
)

// KeyRefused says a refusal's body is about the application key, which AcoustID answers with 400 rather than 401.
func KeyRefused(body []byte) bool {
	var decoded response
	return json.Unmarshal(body, &decoded) == nil && decoded.Error.Code == codeInvalidKey
}

// MinScore is the floor a match must clear. AcoustID scores 0..1 and returns
// weak matches freely; below this they are guesses, and a wrong identity is
// worse than none (ADR-24 -- a network match is a guess with a confidence).
const MinScore = 0.70

// Match is one result: how well the fingerprint matched, and what MusicBrainz
// knows the audio to be.
type Match struct {
	// Score is AcoustID's own 0..1 confidence for the fingerprint itself.
	Score float64
	// Recordings are the recordings this audio matched; a recording is a track, so the caller resolves upward, and the names give an untagged file an artist and title.
	Recordings []Recording
	// ReleaseGroupMBIDs are the albums those recordings appear on, when
	// AcoustID reported them.
	ReleaseGroupMBIDs []string
}

// Recording is one matched recording: its MusicBrainz id and the names that go
// with it. AcoustID identifies and nothing more (D12), so these are what a
// caller searches the ordered metadata sources with.
type Recording struct {
	MBID   string
	Title  string
	Artist string
	// Duration is what MusicBrainz holds for the recording, not the file's own.
	Duration time.Duration
	// ReleaseGroupMBIDs are the albums this recording appears on. Held per
	// recording, not merged: one fingerprint can name recordings by different
	// artists entirely, and their albums must not be pooled.
	ReleaseGroupMBIDs []string
	// ReleaseMBIDs are the editions this recording is on; only LookupReleases asks for them.
	ReleaseMBIDs []string
}

// Client queries acoustid.org.
type Client struct {
	http    *httpx.Client
	baseURL string
	// key is read per call rather than captured, so entering one in the
	// interface takes effect without a restart (D12).
	key func() string
	// userKey is the account's own key, sent beside the application key; nil or empty sends none.
	userKey func() string
	// refused is set once a lookup without a user key was turned away, and shared by every copy.
	refused  *atomic.Bool
	answered *memo
}

// New builds a client. baseURL empty means DefaultBaseURL. client must keep error bodies, which carry AcoustID's code.
func New(clk clock.Clock, client *httpx.Client, baseURL string, key, userKey func() string) Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return Client{http: client, baseURL: strings.TrimSuffix(baseURL, "/"), key: key, userKey: userKey, refused: &atomic.Bool{}, answered: &memo{clock: clk}}
}

// Enabled reports whether a key is configured. Callers use it to say "disabled:
// no key" rather than reporting a lookup failure for something never set up. It is also false once AcoustID asked for
// a user key that is not stored.
func (c Client) Enabled() bool {
	return c.key != nil && c.key() != "" && (c.refused == nil || !c.refused.Load() || c.user() != "")
}

func (c Client) user() string {
	if c.userKey == nil {
		return ""
	}
	return c.userKey()
}

// Lookup answers matches for one fingerprint, best first, dropping anything
// below MinScore. A fingerprint with no match at all is not an error: most
// files simply are not in AcoustID.
func (c Client) Lookup(ctx context.Context, fingerprint string, duration time.Duration) ([]Match, error) {
	return c.lookup(ctx, fingerprint, duration, metaRecordings)
}

// LookupReleases is Lookup naming each recording's editions too: a far larger answer, for telling two apart.
func (c Client) LookupReleases(ctx context.Context, fingerprint string, duration time.Duration) ([]Match, error) {
	return c.lookup(ctx, fingerprint, duration, metaReleases)
}

// meta of the two lookups: recordings gives ids and releasegroups the albums they sit on; space-separated, never "+",
// else AcoustID answers bare ids with no metadata.
const (
	metaRecordings = "recordings releasegroups"
	metaReleases   = "recordings releasegroups releases"
)

// BatchSize is how many fingerprints one request carries: half what the server takes today, which its source calls temporary.
const BatchSize = 10

// Query is one fingerprint to look up.
type Query struct {
	Fingerprint string
	Duration    time.Duration
}

// Answer is one query's matches, or why it has none.
type Answer struct {
	Matches []Match
	Err     error
}

// LookupMany looks the queries up, several to a request, and answers them in their order; with releases each recording's
// editions are named too. A query the batch did not answer is asked alone, so one bad fingerprint loses no other.
func (c Client) LookupMany(ctx context.Context, queries []Query, releases bool) []Answer {
	meta := metaRecordings
	if releases {
		meta = metaReleases
	}
	answers := make([]Answer, len(queries))
	var askable []int
	for index, query := range queries {
		if query.Fingerprint == "" || query.Duration <= 0 {
			answers[index].Err = errIncomplete
			continue
		}
		if matches, known := c.answered.recall(query, meta); known {
			answers[index].Matches = matches
			continue
		}
		askable = append(askable, index)
	}
	for chunk := range slices.Chunk(askable, BatchSize) {
		c.lookupChunk(ctx, queries, chunk, meta, answers)
	}
	return answers
}

// lookupChunk fills the answers of one request's queries.
func (c Client) lookupChunk(ctx context.Context, queries []Query, chunk []int, meta string, answers []Answer) {
	alone := func(index int) {
		answers[index].Matches, answers[index].Err = c.lookup(ctx, queries[index].Fingerprint, queries[index].Duration, meta)
	}
	if len(chunk) == 1 {
		alone(chunk[0])
		return
	}
	form := url.Values{"batch": {"1"}}
	for position, index := range chunk {
		suffix := "." + strconv.Itoa(position)
		form.Set("fingerprint"+suffix, queries[index].Fingerprint)
		form.Set("duration"+suffix, strconv.Itoa(int(queries[index].Duration.Seconds())))
	}
	decoded, err := c.ask(ctx, form, meta, int64(len(chunk))*maxResponseBytes)
	var status *httpx.StatusError
	switch {
	case errors.As(err, &status) && status.Status == http.StatusBadRequest && !errors.Is(err, ErrKeyRejected):
		// A request refused for what it held: each query is asked alone.
	case err != nil:
		for _, index := range chunk {
			answers[index].Err = err
		}
		return
	}
	found := map[int][]result{}
	for _, one := range decoded.Fingerprints {
		if position, err := strconv.Atoi(strings.TrimPrefix(one.Index.String(), ".")); err == nil {
			found[position] = one.Results
		}
	}
	for position, index := range chunk {
		results, answered := found[position]
		if !answered {
			alone(index)
			continue
		}
		answers[index].Matches = matchesOf(results)
		c.answered.keep(queries[index], meta, answers[index].Matches)
	}
}

var errIncomplete = errors.New("acoustid: lookup needs a fingerprint and a duration")

func (c Client) lookup(ctx context.Context, fingerprint string, duration time.Duration, meta string) ([]Match, error) {
	if !c.Enabled() {
		return nil, ErrNoKey
	}
	if fingerprint == "" || duration <= 0 {
		return nil, errIncomplete
	}
	query := Query{Fingerprint: fingerprint, Duration: duration}
	if matches, known := c.answered.recall(query, meta); known {
		return matches, nil
	}
	form := url.Values{"fingerprint": {fingerprint}, "duration": {strconv.Itoa(int(duration.Seconds()))}}
	decoded, err := c.ask(ctx, form, meta, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	matches := matchesOf(decoded.Results)
	c.answered.keep(query, meta, matches)
	return matches, nil
}

// ask sends one lookup with the keys and reads AcoustID's own error out of its answer.
func (c Client) ask(ctx context.Context, form url.Values, meta string, limit int64) (response, error) {
	var decoded response
	if !c.Enabled() {
		return decoded, ErrNoKey
	}
	form.Set("client", c.key())
	user := c.user()
	if user != "" {
		form.Set("user", user)
	}
	form.Set("meta", meta)
	form.Set("format", "json")

	if err := c.postForm(ctx, c.baseURL+"/lookup", form, limit, &decoded); err != nil {
		var status *httpx.StatusError
		if errors.As(err, &status) && KeyRefused(status.Body) {
			return decoded, fmt.Errorf("%w: %w", ErrKeyRejected, err)
		}
		if !errors.As(err, &status) || json.Unmarshal(status.Body, &decoded) != nil || decoded.Error.Code != codeUserKeyRequired {
			return decoded, fmt.Errorf("acoustid: lookup: %w", err)
		}
	}
	if decoded.Error.Code == codeUserKeyRequired {
		if user == "" && c.refused != nil {
			c.refused.Store(true)
		}
		return decoded, ErrUserKeyRequired
	}
	if decoded.Status != "ok" {
		return decoded, fmt.Errorf("acoustid: lookup refused: %s", decoded.Error.Message)
	}
	return decoded, nil
}

// matchesOf is one fingerprint's results as matches, best first, dropping anything below MinScore.
func matchesOf(results []result) []Match {
	matches := make([]Match, 0, len(results))
	for _, result := range results {
		if result.Score < MinScore {
			continue
		}
		match := Match{Score: result.Score}
		seenGroup := map[string]bool{}
		for _, recording := range result.Recordings {
			var groups, releases []string
			for _, release := range recording.Releases {
				releases = append(releases, release.ID)
			}
			for _, group := range recording.ReleaseGroups {
				// With both asked for, AcoustID nests the releases in their group.
				for _, release := range group.Releases {
					releases = append(releases, release.ID)
				}
				if group.ID == "" {
					continue
				}
				groups = append(groups, group.ID)
				if !seenGroup[group.ID] {
					seenGroup[group.ID] = true
					match.ReleaseGroupMBIDs = append(match.ReleaseGroupMBIDs, group.ID)
				}
			}
			if recording.ID != "" {
				duration := recording.Duration * float64(time.Second)
				if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 || duration >= float64(1<<63-1) {
					duration = 0
				}
				match.Recordings = append(match.Recordings, Recording{
					MBID: recording.ID, Title: recording.Title, Artist: creditOf(recording.Artists),
					Duration:          time.Duration(duration),
					ReleaseGroupMBIDs: groups, ReleaseMBIDs: releases,
				})
			}
		}
		if len(match.Recordings) == 0 && len(match.ReleaseGroupMBIDs) == 0 {
			// A scored match naming nothing identifies nothing.
			continue
		}
		matches = append(matches, match)
	}
	return matches
}

// response is only the fields used; AcoustID returns considerably more.
type response struct {
	Status string `json:"status"`
	Error  struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Results []result `json:"results"`
	// Fingerprints answers a batch request, each under the number its query was sent with.
	Fingerprints []struct {
		Index   json.Number `json:"index"`
		Results []result    `json:"results"`
	} `json:"fingerprints"`
}

type result struct {
	Score      float64 `json:"score"`
	Recordings []struct {
		ID            string            `json:"id"`
		Title         string            `json:"title"`
		Duration      float64           `json:"duration"`
		Artists       []responseArtist  `json:"artists"`
		Releases      []responseRelease `json:"releases"`
		ReleaseGroups []struct {
			ID       string            `json:"id"`
			Releases []responseRelease `json:"releases"`
		} `json:"releasegroups"`
	} `json:"recordings"`
}

type responseRelease struct {
	ID string `json:"id"`
}

// responseArtist is one name in a recording's artist credit.
type responseArtist struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
}

// creditOf joins an artist credit the way MusicBrainz itself renders one, so a
// collaboration reads "A & B" rather than losing everyone but the first.
func creditOf(artists []responseArtist) string {
	var credit strings.Builder
	for _, artist := range artists {
		credit.WriteString(artist.Name)
		credit.WriteString(artist.JoinPhrase)
	}
	return strings.TrimSpace(credit.String())
}

// maxResponseBytes bounds a reply nobody legitimately sends more than.
const maxResponseBytes = 4 << 20

// postForm sends the lookup as a form body: a 2-4 kB fingerprint and the key stay out of URLs that proxies log or truncate.
func (c Client) postForm(ctx context.Context, address string, form url.Values, limit int64, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := c.http.Do(ctx, request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	body, err := httpx.ReadLimited(response.Body, limit)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	return json.Unmarshal(body, into)
}
