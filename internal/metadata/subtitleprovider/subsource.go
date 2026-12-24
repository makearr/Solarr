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

const subsourceBase = "https://api.subsource.net/api/v1"

// Subsource asks subsource.net's API with the user's own key: a title is looked up first, then its subtitles.
type Subsource struct {
	doer      Doer
	base      string
	apiKey    string
	userAgent string
}

// NewSubsource builds the provider from the stored api key.
func NewSubsource(doer Doer, apiKey, userAgent string) (*Subsource, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: Subsource needs an api key", ErrUnauthorized)
	}
	return &Subsource{doer: doer, base: subsourceBase, apiKey: strings.TrimSpace(apiKey), userAgent: userAgent}, nil
}

// Key names the provider.
func (*Subsource) Key() string { return "subsource" }

// flexID reads an id the API writes as a number or a string.
type flexID string

func (f *flexID) UnmarshalJSON(data []byte) error {
	text := strings.Trim(string(data), `"`)
	if text == "null" {
		text = ""
	}
	*f = flexID(text)
	return nil
}

func (s *Subsource) get(ctx context.Context, path string, values url.Values, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+path+"?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("X-API-Key", s.apiKey)
	if s.userAgent != "" {
		request.Header.Set("User-Agent", s.userAgent)
	}
	return fetch(ctx, s.doer, request, limit)
}

// Search finds the title by its IMDb id, or by name, then lists its subtitles in the wanted languages.
func (s *Subsource) Search(ctx context.Context, query Query) ([]Candidate, error) {
	languages := subsourceLanguages(query.Languages)
	if len(languages) == 0 {
		return nil, nil
	}
	titleValues := url.Values{}
	switch {
	case query.IMDb > 0:
		titleValues.Set("searchType", "imdb")
		titleValues.Set("imdb", fmt.Sprintf("tt%07d", query.IMDb))
	case query.Title != "":
		titleValues.Set("searchType", "text")
		titleValues.Set("q", strings.ToLower(query.Title))
	default:
		return nil, nil
	}
	if query.IsEpisode() {
		titleValues.Set("season", strconv.Itoa(query.Season))
	}
	raw, err := s.get(ctx, "/movies/search", titleValues, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	var titles struct {
		Data []struct {
			Title       string `json:"title"`
			ReleaseYear int    `json:"releaseYear"`
			MovieID     flexID `json:"movieId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &titles); err != nil {
		return nil, fmt.Errorf("subtitleprovider: decode Subsource title search: %w", err)
	}
	var movieID flexID
	for _, title := range titles.Data {
		if title.MovieID == "" {
			continue
		}
		if movieID == "" || (query.Year > 0 && title.ReleaseYear == query.Year) {
			movieID = title.MovieID
		}
		if query.Year == 0 || title.ReleaseYear == query.Year {
			break
		}
	}
	if movieID == "" {
		return nil, nil
	}
	values := url.Values{"movieId": {string(movieID)}, "language": {strings.Join(languages, ",")}, "limit": {"100"}}
	if query.IsEpisode() {
		values.Set("seasonNumber", strconv.Itoa(query.Season))
		values.Set("episodeNumber", strconv.Itoa(query.Episode))
	}
	raw, err = s.get(ctx, "/subtitles", values, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data []struct {
			SubtitleID      flexID `json:"subtitleId"`
			Language        string `json:"language"`
			ReleaseInfo     string `json:"releaseInfo"`
			HearingImpaired bool   `json:"hearingImpaired"`
			ForeignParts    bool   `json:"foreignParts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("subtitleprovider: decode Subsource subtitles: %w", err)
	}
	var out []Candidate
	for _, row := range answer.Data {
		if row.SubtitleID == "" {
			continue
		}
		out = append(out, Candidate{
			Provider: s.Key(), ID: string(row.SubtitleID), Language: subsourceCode(row.Language),
			HearingImpaired: row.HearingImpaired, Forced: row.ForeignParts, Release: row.ReleaseInfo,
		})
	}
	return out, nil
}

// Download fetches the zip of one subtitle and unpacks it.
func (s *Subsource) Download(ctx context.Context, candidate Candidate) (Subtitle, error) {
	if candidate.ID == "" || strings.ContainsAny(candidate.ID, "/?#.") {
		return Subtitle{}, fmt.Errorf("subtitleprovider: Subsource id %q", candidate.ID)
	}
	data, err := s.get(ctx, "/subtitles/"+url.PathEscape(candidate.ID)+"/download", url.Values{}, maxSubtitleBytes)
	if err != nil {
		return Subtitle{}, err
	}
	return subtitleFromArchive(candidate.ID+".zip", data)
}

// subsourceNames are the language names Subsource files subtitles under, by two-letter code.
var subsourceNames = map[string]string{
	"ar": "arabic", "bg": "bulgarian", "ca": "catalan", "cs": "czech", "da": "danish", "de": "german", "el": "greek",
	"en": "english", "es": "spanish", "et": "estonian", "fa": "farsi_persian", "fi": "finnish", "fr": "french",
	"he": "hebrew", "hi": "hindi", "hr": "croatian", "hu": "hungarian", "id": "indonesian", "is": "icelandic",
	"it": "italian", "ja": "japanese", "ko": "korean", "lt": "lithuanian", "lv": "latvian", "nl": "dutch",
	"no": "norwegian", "pl": "polish", "pt": "portuguese", "ro": "romanian", "ru": "russian", "sk": "slovak",
	"sl": "slovenian", "sr": "serbian", "sv": "swedish", "th": "thai", "tr": "turkish", "uk": "ukrainian",
	"vi": "vietnamese", "zh": "chinese",
}

func subsourceLanguages(codes []string) []string {
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		if name, known := subsourceNames[strings.ToLower(code)]; known {
			out = append(out, name)
		}
	}
	return out
}

// subsourceCode turns a language name back into its two-letter code; a code, or a name this build does not know, passes through lowercased.
func subsourceCode(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	for code, name := range subsourceNames {
		if name == language {
			return code
		}
	}
	return language
}
