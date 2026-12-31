// Package deezer reads Deezer's public catalogue (no key): an album found by artist and title, the fans it has, and the charts.
package deezer

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/metadata/catalogue"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

const (
	baseURL          = "https://api.deezer.com"
	maxResponseBytes = 1 << 20
)

// ErrNotFound means Deezer holds no album of that artist and title.
var ErrNotFound = fmt.Errorf("deezer: %w", catalogue.ErrNotFound)

// codeNoData is Deezer's error code for an id or barcode it does not hold.
const codeNoData = 800

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks Deezer.
type Client struct{ http Getter }

// New builds a client.
func New(client Getter) Client { return Client{http: client} }

// Album is what Deezer says of one album: its fans, whether it is marked explicit, and its cover.
type Album struct {
	ID       int64
	Title    string
	Artist   string
	Fans     int64
	Explicit bool
	Cover    string
}

// wireError is how Deezer reports a failure: inside a 200.
type wireError struct {
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (e wireError) failure() error {
	switch {
	case e.Error == nil:
		return nil
	case e.Error.Code == codeNoData:
		return ErrNotFound
	}
	return fmt.Errorf("deezer: error %d: %s", e.Error.Code, e.Error.Message)
}

// get reads one address; an error Deezer put inside a 200 (a spent quota) is an error here too.
func (c Client) get(ctx context.Context, address string, into interface{ failure() error }) error {
	if err := c.http.GetJSON(ctx, address, maxResponseBytes, into); err != nil {
		return httpx.ProviderError("deezer", err, ErrNotFound)
	}
	return into.failure()
}

type wireAlbum struct {
	wireError

	ID             int64  `json:"id"`
	Title          string `json:"title"`
	Fans           int64  `json:"fans"`
	CoverXL        string `json:"cover_xl"`
	ExplicitLyrics bool   `json:"explicit_lyrics"`
	Artist         struct {
		Name string `json:"name"`
	} `json:"artist"`
}

// Find searches the album by exact artist and title (never title alone) and reads its page for the fans.
func (c Client) Find(ctx context.Context, artist, title string) (Album, error) {
	var found struct {
		wireError
		Data []wireAlbum `json:"data"`
	}
	// A quote inside the phrase would end it; Deezer knows no escape.
	unquoted := strings.NewReplacer(`"`, " ")
	query := `artist:"` + unquoted.Replace(artist) + `" album:"` + unquoted.Replace(title) + `"`
	if err := c.get(ctx, baseURL+"/search/album?limit=25&q="+url.QueryEscape(query), &found); err != nil {
		return Album{}, err
	}
	for _, hit := range found.Data {
		if !strings.EqualFold(hit.Artist.Name, artist) || !strings.EqualFold(hit.Title, title) {
			continue
		}
		var page wireAlbum
		if err := c.get(ctx, baseURL+"/album/"+strconv.FormatInt(hit.ID, 10), &page); err != nil {
			return Album{}, err
		}
		page.Artist = hit.Artist
		return page.album(), nil
	}
	return Album{}, ErrNotFound
}

// ByUPC reads the album the barcode names, the exact route when a release carries one.
func (c Client) ByUPC(ctx context.Context, upc string) (Album, error) {
	var page wireAlbum
	if err := c.get(ctx, baseURL+"/album/upc:"+url.PathEscape(upc), &page); err != nil {
		return Album{}, err
	}
	if page.ID == 0 {
		return Album{}, ErrNotFound
	}
	return page.album(), nil
}

func (a wireAlbum) album() Album {
	return Album{ID: a.ID, Title: a.Title, Artist: a.Artist.Name, Fans: a.Fans, Explicit: a.ExplicitLyrics, Cover: a.CoverXL}
}

// ChartEntry is one artist or album of a chart: an artist's entry has no Artist.
type ChartEntry struct {
	Title, Artist, Picture string
	Position               int
}

// ChartArtists reads one page of the artist chart of the caller's country; total is the chart's length.
func (c Client) ChartArtists(ctx context.Context, index, limit int) ([]ChartEntry, int, error) {
	var page struct {
		wireError
		Data []struct {
			Name      string `json:"name"`
			PictureXL string `json:"picture_xl"`
			Position  int    `json:"position"`
		} `json:"data"`
		Total int `json:"total"`
	}
	if err := c.get(ctx, chartURL("artists", index, limit), &page); err != nil {
		return nil, 0, err
	}
	entries := make([]ChartEntry, 0, len(page.Data))
	for _, one := range page.Data {
		entries = append(entries, ChartEntry{Title: one.Name, Picture: one.PictureXL, Position: one.Position})
	}
	return entries, page.Total, nil
}

// ChartAlbums reads one page of the album chart of the caller's country; total is the chart's length.
func (c Client) ChartAlbums(ctx context.Context, index, limit int) ([]ChartEntry, int, error) {
	var page struct {
		wireError
		Data []struct {
			wireAlbum
			Position int `json:"position"`
		} `json:"data"`
		Total int `json:"total"`
	}
	if err := c.get(ctx, chartURL("albums", index, limit), &page); err != nil {
		return nil, 0, err
	}
	entries := make([]ChartEntry, 0, len(page.Data))
	for _, one := range page.Data {
		entries = append(entries, ChartEntry{Title: one.Title, Artist: one.Artist.Name, Picture: one.CoverXL, Position: one.Position})
	}
	return entries, page.Total, nil
}

func chartURL(of string, index, limit int) string {
	return baseURL + "/chart/0/" + of + "?" + url.Values{"index": {strconv.Itoa(index)}, "limit": {strconv.Itoa(limit)}}.Encode()
}
