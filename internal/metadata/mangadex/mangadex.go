// Package mangadex reads MangaDex (mangadex.org) as metadata only: titles, content rating, which chapters belong to which volume, and covers per volume.
// Solarr never downloads chapters from it. MangaDex's terms ask for a credit and a real User-Agent, forbid a Via header and require covers to be proxied (the remote-image cache does).
package mangadex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNotFound means MangaDex knows no manga under the id.
var ErrNotFound = errors.New("mangadex: not found")

const (
	baseURL          = "https://api.mangadex.org"
	coverBase        = "https://uploads.mangadex.org/covers/"
	maxResponseBytes = 4 << 20
	// PageSize is how many manga one search page lists.
	PageSize = 20
	// UnnumberedVolume is the key MangaDex gives chapters that belong to no volume.
	UnnumberedVolume = "none"
)

// Content ratings MangaDex gives a manga.
const (
	RatingSafe         = "safe"
	RatingSuggestive   = "suggestive"
	RatingErotica      = "erotica"
	RatingPornographic = "pornographic"
)

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks MangaDex.
type Client struct {
	http Getter
	base string
}

// New builds a client over an httpx client carrying MangaDex's own rate bucket.
func New(client Getter) Client { return Client{http: client, base: baseURL} }

// Manga is one MangaDex entry.
type Manga struct {
	ID    string
	Title string
	// AltTitles are every other title in every language, without repeats.
	AltTitles        []string
	Description      string
	OriginalLanguage string
	Status           string
	Year             int
	// LastVolume is the number MangaDex gives the final volume of a finished series; 0 when unknown.
	LastVolume    int
	ContentRating string
	Demographic   string
	Tags          []string
	// Links are the cross-references by MangaDex's keys: "al" (AniList id), "mu" (MangaUpdates code), "mal" (MyAnimeList id).
	Links map[string]string
}

// Volume is one volume of the aggregate and the chapter numbers it holds.
type Volume struct {
	// Number is the volume as MangaDex prints it ("1", "2.5"), or UnnumberedVolume.
	Number   string
	Chapters []string
}

// Cover is one volume's cover image.
type Cover struct {
	Volume string
	URL    string
	Locale string
}

// looseMap is a map MangaDex writes as an empty list when it holds nothing.
type looseMap[T any] map[string]T

func (m *looseMap[T]) UnmarshalJSON(raw []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return nil
	}
	var entries map[string]T
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	*m = entries
	return nil
}

type chapterJSON struct {
	Chapter string `json:"chapter"`
}

type mangaJSON struct {
	ID         string `json:"id"`
	Attributes struct {
		Title            looseMap[string]   `json:"title"`
		AltTitles        []looseMap[string] `json:"altTitles"`
		Description      looseMap[string]   `json:"description"`
		OriginalLanguage string             `json:"originalLanguage"`
		Status           string             `json:"status"`
		Year             int                `json:"year"`
		LastVolume       string             `json:"lastVolume"`
		ContentRating    string             `json:"contentRating"`
		Demographic      string             `json:"publicationDemographic"`
		Links            looseMap[string]   `json:"links"`
		Tags             []struct {
			Attributes struct {
				Name looseMap[string] `json:"name"`
			} `json:"attributes"`
		} `json:"tags"`
	} `json:"attributes"`
}

func firstOf(texts map[string]string, preferred ...string) string {
	for _, lang := range preferred {
		if t := texts[lang]; t != "" {
			return t
		}
	}
	keys := make([]string, 0, len(texts))
	for k := range texts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if texts[k] != "" {
			return texts[k]
		}
	}
	return ""
}

func (m mangaJSON) manga() Manga {
	a := m.Attributes
	title := firstOf(a.Title, "en")
	out := Manga{ID: m.ID, Title: title, Description: firstOf(a.Description, "en"), OriginalLanguage: a.OriginalLanguage, Status: a.Status, Year: a.Year,
		ContentRating: a.ContentRating, Demographic: a.Demographic, Links: a.Links}
	out.LastVolume, _ = strconv.Atoi(a.LastVolume)
	seen := map[string]bool{title: true}
	add := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			out.AltTitles = append(out.AltTitles, t)
		}
	}
	langs := make([]string, 0, len(a.Title))
	for lang := range a.Title {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	for _, lang := range langs {
		add(a.Title[lang])
	}
	for _, alt := range a.AltTitles {
		keys := make([]string, 0, len(alt))
		for k := range alt {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(alt[k])
		}
	}
	for _, t := range a.Tags {
		if name := firstOf(t.Attributes.Name, "en"); name != "" {
			out.Tags = append(out.Tags, name)
		}
	}
	return out
}

// SearchManga looks manga up by title, PageSize at a time from page 1, limited to the given content ratings (all when none); more is true while another page follows.
func (c Client) SearchManga(ctx context.Context, title string, page int, ratings []string) (found []Manga, more bool, err error) {
	query := url.Values{"title": {title}, "limit": {strconv.Itoa(PageSize)}, "offset": {strconv.Itoa((max(page, 1) - 1) * PageSize)}}
	for _, r := range ratings {
		query.Add("contentRating[]", r)
	}
	var answer struct {
		Data  []mangaJSON `json:"data"`
		Total int         `json:"total"`
	}
	if err := c.http.GetJSON(ctx, c.base+"/manga?"+query.Encode(), maxResponseBytes, &answer); err != nil {
		return nil, false, httpx.ProviderError("mangadex", err, ErrNotFound)
	}
	for _, m := range answer.Data {
		found = append(found, m.manga())
	}
	return found, max(page, 1)*PageSize < answer.Total, nil
}

// Manga reads one manga by its UUID.
func (c Client) Manga(ctx context.Context, id string) (Manga, error) {
	var answer struct {
		Data mangaJSON `json:"data"`
	}
	if err := c.http.GetJSON(ctx, c.base+"/manga/"+url.PathEscape(id), maxResponseBytes, &answer); err != nil {
		return Manga{}, httpx.ProviderError("mangadex", err, ErrNotFound)
	}
	if answer.Data.ID == "" {
		return Manga{}, ErrNotFound
	}
	return answer.Data.manga(), nil
}

// Aggregate lists the volumes of a manga with their chapters, in numeric volume order and the unnumbered chapters last, for the translations in language ("en").
func (c Client) Aggregate(ctx context.Context, id, language string) ([]Volume, error) {
	query := url.Values{"translatedLanguage[]": {language}}
	var answer struct {
		Volumes looseMap[struct {
			Chapters looseMap[chapterJSON] `json:"chapters"`
		}] `json:"volumes"`
	}
	if err := c.http.GetJSON(ctx, c.base+"/manga/"+url.PathEscape(id)+"/aggregate?"+query.Encode(), maxResponseBytes, &answer); err != nil {
		return nil, httpx.ProviderError("mangadex", err, ErrNotFound)
	}
	var out []Volume
	for key, v := range answer.Volumes {
		volume := Volume{Number: key}
		for _, ch := range v.Chapters {
			volume.Chapters = append(volume.Chapters, ch.Chapter)
		}
		sort.Slice(volume.Chapters, func(i, j int) bool { return numberLess(volume.Chapters[i], volume.Chapters[j]) })
		out = append(out, volume)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Number == UnnumberedVolume) != (out[j].Number == UnnumberedVolume) {
			return out[j].Number == UnnumberedVolume
		}
		return numberLess(out[i].Number, out[j].Number)
	})
	return out, nil
}

// numberLess orders "2" before "10" and "2" before "2.5"; text that is no number sorts after numbers.
func numberLess(a, b string) bool {
	fa, errA := strconv.ParseFloat(strings.TrimSpace(a), 64)
	fb, errB := strconv.ParseFloat(strings.TrimSpace(b), 64)
	switch {
	case errA != nil && errB != nil:
		return a < b
	case errA != nil:
		return false
	case errB != nil:
		return true
	default:
		return fa < fb
	}
}

const (
	coverPageSize = 100
	// maxCoverPages bounds one manga's covers: a long series has one per volume and language.
	maxCoverPages = 20
)

// Covers lists a manga's covers, by volume where MangaDex has them, following the pages.
func (c Client) Covers(ctx context.Context, id string) ([]Cover, error) {
	var out []Cover
	for page := range maxCoverPages {
		query := url.Values{
			"manga[]": {id}, "limit": {strconv.Itoa(coverPageSize)}, "offset": {strconv.Itoa(page * coverPageSize)}, "order[volume]": {"asc"},
		}
		var answer struct {
			Data []struct {
				Attributes struct {
					Volume   string `json:"volume"`
					FileName string `json:"fileName"`
					Locale   string `json:"locale"`
				} `json:"attributes"`
			} `json:"data"`
			Total int `json:"total"`
		}
		if err := c.http.GetJSON(ctx, c.base+"/cover?"+query.Encode(), maxResponseBytes, &answer); err != nil {
			return nil, httpx.ProviderError("mangadex", err, ErrNotFound)
		}
		for _, d := range answer.Data {
			if d.Attributes.FileName == "" {
				continue
			}
			out = append(out, Cover{Volume: d.Attributes.Volume, Locale: d.Attributes.Locale, URL: coverBase + url.PathEscape(id) + "/" + url.PathEscape(d.Attributes.FileName)})
		}
		if len(answer.Data) < coverPageSize || (page+1)*coverPageSize >= answer.Total {
			break
		}
	}
	return out, nil
}
