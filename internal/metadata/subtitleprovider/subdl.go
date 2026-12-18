package subtitleprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	subdlSearch   = "https://api.subdl.com/api/v1/subtitles"
	subdlDownload = "https://dl.subdl.com"
)

// Subdl asks subdl.com's API with the user's own key.
type Subdl struct {
	doer      Doer
	search    string
	download  string
	apiKey    string
	userAgent string
}

// NewSubdl builds the provider from the stored api key.
func NewSubdl(doer Doer, apiKey, userAgent string) (*Subdl, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: Subdl needs an api key", ErrUnauthorized)
	}
	return &Subdl{doer: doer, search: subdlSearch, download: subdlDownload, apiKey: strings.TrimSpace(apiKey), userAgent: userAgent}, nil
}

// Key names the provider.
func (*Subdl) Key() string { return "subdl" }

// Search lists the subtitles for the video by its ids, or by title when it has none.
func (s *Subdl) Search(ctx context.Context, query Query) ([]Candidate, error) {
	upper := make([]string, len(query.Languages))
	for index, language := range query.Languages {
		upper[index] = strings.ToUpper(language)
	}
	values := url.Values{"api_key": {s.apiKey}, "languages": {strings.Join(upper, ",")}, "type": {"movie"}, "subs_per_page": {"30"}, "hi": {"1"}}
	if query.IMDb > 0 {
		values.Set("imdb_id", fmt.Sprintf("tt%07d", query.IMDb))
	}
	if query.TMDb > 0 {
		values.Set("tmdb_id", strconv.FormatInt(query.TMDb, 10))
	}
	if query.IMDb == 0 && query.TMDb == 0 {
		if query.Title == "" {
			return nil, nil
		}
		values.Set("film_name", query.Title)
	}
	if query.Year > 0 {
		values.Set("year", strconv.Itoa(query.Year))
	}
	if query.IsEpisode() {
		values.Set("type", "tv")
		values.Set("season_number", strconv.Itoa(query.Season))
		values.Set("episode_number", strconv.Itoa(query.Episode))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.search+"?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if s.userAgent != "" {
		request.Header.Set("User-Agent", s.userAgent)
	}
	raw, err := fetch(ctx, s.doer, request, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Status    bool `json:"status"`
		Subtitles []struct {
			Release  string `json:"release_name"`
			Language string `json:"language"`
			URL      string `json:"url"`
			HI       bool   `json:"hi"`
			Season   int    `json:"season"`
			Episode  int    `json:"episode"`
		} `json:"subtitles"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("subtitleprovider: decode Subdl search: %w", err)
	}
	var out []Candidate
	for _, row := range answer.Subtitles {
		if !strings.HasPrefix(row.URL, "/subtitle/") {
			continue
		}
		out = append(out, Candidate{
			Provider: s.Key(), ID: row.URL, Language: strings.ToLower(row.Language), HearingImpaired: row.HI,
			Release: row.Release, Season: row.Season, Episode: row.Episode,
		})
	}
	return out, nil
}

// Download fetches the zip of one subtitle and unpacks it.
func (s *Subdl) Download(ctx context.Context, candidate Candidate) (Subtitle, error) {
	if !strings.HasPrefix(candidate.ID, "/subtitle/") || strings.Contains(candidate.ID, "..") {
		return Subtitle{}, fmt.Errorf("subtitleprovider: Subdl path %q", candidate.ID)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.download+candidate.ID, nil)
	if err != nil {
		return Subtitle{}, err
	}
	if s.userAgent != "" {
		request.Header.Set("User-Agent", s.userAgent)
	}
	data, err := fetch(ctx, s.doer, request, maxSubtitleBytes)
	if err != nil {
		return Subtitle{}, err
	}
	return subtitleFromArchive(candidate.ID, data)
}
