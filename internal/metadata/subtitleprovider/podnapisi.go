package subtitleprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const podnapisiBase = "https://www.podnapisi.net"

// Podnapisi asks podnapisi.net's search, which needs no account.
type Podnapisi struct {
	doer      Doer
	base      string
	userAgent string
}

// NewPodnapisi builds the provider.
func NewPodnapisi(doer Doer, userAgent string) *Podnapisi {
	return &Podnapisi{doer: doer, base: podnapisiBase, userAgent: userAgent}
}

// Key names the provider.
func (*Podnapisi) Key() string { return "podnapisi" }

// Search lists the subtitles for the title, one request for all the languages.
func (p *Podnapisi) Search(ctx context.Context, query Query) ([]Candidate, error) {
	if query.Title == "" {
		return nil, nil
	}
	values := url.Values{"keywords": {query.Title}, "language": query.Languages, "movie_type": {"movie"}}
	if query.Year > 0 {
		values.Set("year", strconv.Itoa(query.Year))
	}
	if query.IsEpisode() {
		values.Set("movie_type", "tv-series")
		values.Set("seasons", strconv.Itoa(query.Season))
		values.Set("episodes", strconv.Itoa(query.Episode))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/subtitles/search/advanced?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	if p.userAgent != "" {
		request.Header.Set("User-Agent", p.userAgent)
	}
	raw, err := fetch(ctx, p.doer, request, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data []struct {
			ID        string   `json:"id"`
			Language  string   `json:"language"`
			Flags     []string `json:"flags"`
			Releases  []string `json:"releases"`
			Title     string   `json:"title"`
			Year      int      `json:"year"`
			Downloads int      `json:"downloads"`
			Season    int      `json:"season"`
			Episode   int      `json:"episode"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("subtitleprovider: decode Podnapisi search: %w", err)
	}
	var out []Candidate
	for _, row := range answer.Data {
		if row.ID == "" {
			continue
		}
		out = append(out, Candidate{
			Provider: p.Key(), ID: row.ID, Language: strings.ToLower(row.Language),
			Forced: slices.Contains(row.Flags, "foreign"), HearingImpaired: slices.Contains(row.Flags, "hearing_impaired"),
			Release: strings.Join(row.Releases, " "), Downloads: row.Downloads, FeatureTitle: row.Title, FeatureYear: row.Year, Season: row.Season, Episode: row.Episode,
		})
	}
	return out, nil
}

// Download fetches the zip of one subtitle and unpacks it.
func (p *Podnapisi) Download(ctx context.Context, candidate Candidate) (Subtitle, error) {
	if candidate.ID == "" || strings.ContainsAny(candidate.ID, "/?#") {
		return Subtitle{}, fmt.Errorf("subtitleprovider: Podnapisi id %q", candidate.ID)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/subtitles/"+url.PathEscape(candidate.ID)+"/download", nil)
	if err != nil {
		return Subtitle{}, err
	}
	if p.userAgent != "" {
		request.Header.Set("User-Agent", p.userAgent)
	}
	data, err := fetch(ctx, p.doer, request, maxSubtitleBytes)
	if err != nil {
		return Subtitle{}, err
	}
	return subtitleFromArchive(candidate.ID+".zip", data)
}
