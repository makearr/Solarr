package subtitleprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const openSubtitlesBase = "https://api.opensubtitles.com/api/v1"

// OpenSubtitles asks OpenSubtitles.com's REST API with a user's own key and account.
type OpenSubtitles struct {
	doer      Doer
	base      string
	apiKey    string
	username  string
	password  string
	userAgent string

	now func() time.Time

	mu       sync.Mutex
	token    string
	host     string
	loggedIn time.Time
}

// tokenLife is shorter than the day a token is valid for: a refused one opens the provider's breaker.
const tokenLife = 12 * time.Hour

// NewOpenSubtitles builds the provider from the stored credentials "api key:username:password".
func NewOpenSubtitles(doer Doer, credentials, userAgent string, now func() time.Time) (*OpenSubtitles, error) {
	parts := strings.SplitN(credentials, ":", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, fmt.Errorf("%w: OpenSubtitles needs api key:username:password", ErrUnauthorized)
	}
	return &OpenSubtitles{doer: doer, base: openSubtitlesBase, apiKey: parts[0], username: parts[1], password: parts[2], userAgent: userAgent, now: now}, nil
}

// Key names the provider.
func (*OpenSubtitles) Key() string { return "opensubtitles" }

func (o *OpenSubtitles) request(ctx context.Context, method, address string, body any, token string) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Api-Key", o.apiKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	if o.userAgent != "" {
		request.Header.Set("User-Agent", o.userAgent)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	return request, nil
}

// login answers the bearer token and the host that account is served from, logging in once and keeping both.
func (o *OpenSubtitles) login(ctx context.Context) (token, base string, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.token != "" && o.now().Sub(o.loggedIn) < tokenLife {
		return o.token, o.host, nil
	}
	request, err := o.request(ctx, http.MethodPost, o.base+"/login", map[string]string{"username": o.username, "password": o.password}, "")
	if err != nil {
		return "", "", err
	}
	raw, err := fetch(ctx, o.doer, request, maxResponseBytes)
	if err != nil {
		return "", "", err
	}
	var answer struct {
		Token   string `json:"token"`
		BaseURL string `json:"base_url"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Token == "" {
		return "", "", fmt.Errorf("%w: OpenSubtitles gave no token", ErrUnauthorized)
	}
	o.token, o.host, o.loggedIn = answer.Token, o.base, o.now()
	if answer.BaseURL != "" && !strings.Contains(answer.BaseURL, "/") {
		o.host = "https://" + answer.BaseURL + "/api/v1"
	}
	return o.token, o.host, nil
}

// call sends an authorised request; a refusal drops the token, so the next call logs in again.
func (o *OpenSubtitles) call(ctx context.Context, request *http.Request) ([]byte, error) {
	raw, err := fetch(ctx, o.doer, request, maxResponseBytes)
	if errors.Is(err, ErrUnauthorized) {
		o.mu.Lock()
		o.token = ""
		o.mu.Unlock()
	}
	return raw, err
}

type openSubtitlesFile struct {
	FileID   int64  `json:"file_id"`
	FileName string `json:"file_name"`
}

type openSubtitlesResult struct {
	Attributes struct {
		Language        string              `json:"language"`
		Downloads       int                 `json:"download_count"`
		HearingImpaired bool                `json:"hearing_impaired"`
		ForeignParts    bool                `json:"foreign_parts_only"`
		HashMatch       bool                `json:"moviehash_match"`
		Release         string              `json:"release"`
		Files           []openSubtitlesFile `json:"files"`
		Feature         struct {
			Title   string `json:"title"`
			Year    int    `json:"year"`
			Season  int    `json:"season_number"`
			Episode int    `json:"episode_number"`
		} `json:"feature_details"`
	} `json:"attributes"`
}

// Search lists the subtitles for the video: by file hash when known, always by the title or ids.
func (o *OpenSubtitles) Search(ctx context.Context, query Query) ([]Candidate, error) {
	token, base, err := o.login(ctx)
	if err != nil {
		return nil, err
	}
	values := url.Values{"languages": {strings.Join(query.Languages, ",")}, "moviehash_match": {"include"}, "hearing_impaired": {"include"}, "foreign_parts_only": {"include"}}
	if query.Hash != "" {
		values.Set("moviehash", query.Hash)
	}
	// For an episode the work's ids name the series, which the API takes as its parent.
	imdbKey, tmdbKey := "imdb_id", "tmdb_id"
	if query.IsEpisode() {
		imdbKey, tmdbKey = "parent_imdb_id", "parent_tmdb_id"
	}
	if query.IMDb > 0 {
		values.Set(imdbKey, strconv.FormatInt(query.IMDb, 10))
	}
	if query.TMDb > 0 {
		values.Set(tmdbKey, strconv.FormatInt(query.TMDb, 10))
	}
	if query.IMDb == 0 && query.TMDb == 0 && query.Title != "" {
		values.Set("query", query.Title)
	}
	if query.IsEpisode() {
		values.Set("type", "episode")
		values.Set("season_number", strconv.Itoa(query.Season))
		values.Set("episode_number", strconv.Itoa(query.Episode))
	} else {
		values.Set("type", "movie")
		// Only for a film: the API compares an episode's own year, and the query knows the series' first.
		if query.Year > 0 {
			values.Set("year", strconv.Itoa(query.Year))
		}
	}
	request, err := o.request(ctx, http.MethodGet, base+"/subtitles?"+values.Encode(), nil, token)
	if err != nil {
		return nil, err
	}
	raw, err := o.call(ctx, request)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data []openSubtitlesResult `json:"data"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("subtitleprovider: decode OpenSubtitles search: %w", err)
	}
	var out []Candidate
	for _, result := range answer.Data {
		attributes := result.Attributes
		if len(attributes.Files) == 0 {
			continue
		}
		out = append(out, Candidate{
			Provider: o.Key(), ID: strconv.FormatInt(attributes.Files[0].FileID, 10), Language: strings.ToLower(attributes.Language),
			Forced: attributes.ForeignParts, HearingImpaired: attributes.HearingImpaired, HashMatch: attributes.HashMatch,
			Release: attributes.Release, Downloads: attributes.Downloads, FeatureTitle: attributes.Feature.Title, FeatureYear: attributes.Feature.Year,
			Season: attributes.Feature.Season, Episode: attributes.Feature.Episode,
		})
	}
	return out, nil
}

// Download fetches one subtitle; the account's daily quota spent answers ErrUnauthorized.
func (o *OpenSubtitles) Download(ctx context.Context, candidate Candidate) (Subtitle, error) {
	fileID, err := strconv.ParseInt(candidate.ID, 10, 64)
	if err != nil {
		return Subtitle{}, fmt.Errorf("subtitleprovider: OpenSubtitles file id %q: %w", candidate.ID, err)
	}
	token, base, err := o.login(ctx)
	if err != nil {
		return Subtitle{}, err
	}
	request, err := o.request(ctx, http.MethodPost, base+"/download", map[string]any{"file_id": fileID, "sub_format": "srt"}, token)
	if err != nil {
		return Subtitle{}, err
	}
	raw, err := o.call(ctx, request)
	if err != nil {
		return Subtitle{}, err
	}
	var answer struct {
		Link     string `json:"link"`
		FileName string `json:"file_name"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Link == "" {
		return Subtitle{}, fmt.Errorf("%w: OpenSubtitles gave no download link", ErrUnauthorized)
	}
	link, err := http.NewRequestWithContext(ctx, http.MethodGet, answer.Link, nil)
	if err != nil {
		return Subtitle{}, err
	}
	if o.userAgent != "" {
		link.Header.Set("User-Agent", o.userAgent)
	}
	data, err := fetch(ctx, o.doer, link, maxSubtitleBytes)
	if err != nil {
		return Subtitle{}, err
	}
	name := answer.FileName
	if name == "" {
		name = candidate.ID + ".srt"
	}
	return Subtitle{Name: name, Data: data}, nil
}
