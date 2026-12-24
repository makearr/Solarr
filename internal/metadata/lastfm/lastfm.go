// Package lastfm reads Last.fm's public API with the owner's key: how many people listen to an album, and which artists sound alike.
package lastfm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

const (
	baseURL          = "https://ws.audioscrobbler.com/2.0/"
	maxResponseBytes = 1 << 20
	// codeNotFound is Last.fm's error code for an album or artist it does not know.
	codeNotFound = 6
)

// ErrNotFound means Last.fm holds nothing under that name.
var ErrNotFound = errors.New("lastfm: not found")

// ErrNoKey means no key is stored, so nothing is asked.
var ErrNoKey = errors.New("lastfm: no api key")

// ErrUnavailable means Last.fm answered nothing usable; ErrKeyRefused is the case where it turned the key away.
var (
	ErrUnavailable = errors.New("lastfm: not answering")
	ErrKeyRefused  = fmt.Errorf("lastfm: key refused: %w", ErrUnavailable)
)

// The codes that turn a key away: invalid, suspended, and "Pro Required" (keys without Last.fm Pro, from 2026-12-01).
var refusalCodes = []int{10, 26, 33}

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks Last.fm with the owner's key.
type Client struct {
	http Getter
	key  func() string
}

// New builds a client; key is read at each call so a key saved later is used.
func New(client Getter, key func() string) Client { return Client{http: client, key: key} }

// Configured says a key is stored.
func (c Client) Configured() bool { return c.key != nil && c.key() != "" }

// Album is what Last.fm says of one album.
type Album struct {
	Name      string
	Artist    string
	MBID      string
	Listeners int64
	Plays     int64
}

// SimilarArtist is an artist Last.fm finds alike another, with its match from 0 to 1.
type SimilarArtist struct {
	Name  string
	MBID  string
	Match float64
}

type wireError struct {
	Code    int    `json:"error"`
	Message string `json:"message"`
}

// failure is the error Last.fm put inside a 200.
func (e wireError) failure() error {
	switch e.Code {
	case 0:
		return nil
	case codeNotFound:
		return ErrNotFound
	}
	if slices.Contains(refusalCodes, e.Code) {
		return fmt.Errorf("%w: error %d: %s", ErrKeyRefused, e.Code, e.Message)
	}
	return fmt.Errorf("lastfm: error %d: %s", e.Code, e.Message)
}

// oneOrMany reads a list Last.fm writes as a bare object when it has one entry, and as an empty text when it has none.
type oneOrMany[T any] []T

func (l *oneOrMany[T]) UnmarshalJSON(raw []byte) error {
	switch raw[0] {
	case '[':
		return json.Unmarshal(raw, (*[]T)(l))
	case '{':
		var one T
		if err := json.Unmarshal(raw, &one); err != nil {
			return err
		}
		*l = []T{one}
	}
	return nil
}

func (c Client) ask(ctx context.Context, method string, values url.Values, into interface{ failure() error }) error {
	key := ""
	if c.key != nil {
		key = c.key()
	}
	if key == "" {
		return ErrNoKey
	}
	values.Set("method", method)
	values.Set("api_key", key)
	values.Set("format", "json")
	if err := c.http.GetJSON(ctx, baseURL+"?"+values.Encode(), maxResponseBytes, into); err != nil {
		return failedRequest(method, err)
	}
	return into.failure()
}

// failedRequest words a request Last.fm did not answer with a 200; a client keeping error bodies lets its code be read.
func failedRequest(method string, err error) error {
	var status *httpx.StatusError
	if errors.As(err, &status) {
		var said wireError
		if json.Unmarshal(status.Body, &said) == nil && slices.Contains(refusalCodes, said.Code) {
			return fmt.Errorf("%w: %s: %w", ErrKeyRefused, method, err)
		}
		if status.Status == http.StatusUnauthorized || status.Status == http.StatusForbidden {
			return fmt.Errorf("%w: %s: %w", ErrKeyRefused, method, err)
		}
	}
	if errors.Is(err, httpx.ErrCircuitOpen) {
		return fmt.Errorf("%w: %s: %w", ErrUnavailable, method, err)
	}
	return httpx.ProviderError("lastfm: "+method, err, ErrNotFound)
}

// AlbumInfo reads the listeners and plays of an album by its artist and title.
func (c Client) AlbumInfo(ctx context.Context, artist, title string) (Album, error) {
	var found struct {
		wireError
		Album struct {
			Name      string `json:"name"`
			Artist    string `json:"artist"`
			MBID      string `json:"mbid"`
			Listeners string `json:"listeners"`
			Plays     string `json:"playcount"`
		} `json:"album"`
	}
	values := url.Values{"artist": {artist}, "album": {title}, "autocorrect": {"0"}}
	if err := c.ask(ctx, "album.getinfo", values, &found); err != nil {
		return Album{}, err
	}
	album := Album{Name: found.Album.Name, Artist: found.Album.Artist, MBID: found.Album.MBID}
	album.Listeners, _ = strconv.ParseInt(found.Album.Listeners, 10, 64)
	album.Plays, _ = strconv.ParseInt(found.Album.Plays, 10, 64)
	return album, nil
}

// Similar lists the artists Last.fm finds alike one, best match first, at most limit.
func (c Client) Similar(ctx context.Context, artist string, limit int) ([]SimilarArtist, error) {
	var found struct {
		wireError
		Similar struct {
			Artist oneOrMany[struct {
				Name  string `json:"name"`
				MBID  string `json:"mbid"`
				Match string `json:"match"`
			}] `json:"artist"`
		} `json:"similarartists"`
	}
	values := url.Values{"artist": {artist}, "limit": {strconv.Itoa(limit)}, "autocorrect": {"0"}}
	if err := c.ask(ctx, "artist.getsimilar", values, &found); err != nil {
		return nil, err
	}
	similar := make([]SimilarArtist, 0, len(found.Similar.Artist))
	for _, entry := range found.Similar.Artist {
		match, _ := strconv.ParseFloat(entry.Match, 64)
		similar = append(similar, SimilarArtist{Name: entry.Name, MBID: entry.MBID, Match: match})
	}
	return similar, nil
}

// ChartArtist is an artist a chart names, with how many people listen to it.
type ChartArtist struct {
	Name      string
	MBID      string
	Listeners int64
	Plays     int64
}

// ChartAlbum is an album a chart names, with its artist and how many people listen to it.
type ChartAlbum struct {
	Name      string
	Artist    string
	MBID      string
	Listeners int64
	Plays     int64
}

// chartPage is the paging block every chart carries.
type chartPage struct {
	Page       string `json:"page"`
	TotalPages string `json:"totalPages"`
}

func (p chartPage) more() bool {
	page, _ := strconv.Atoi(p.Page)
	total, _ := strconv.Atoi(p.TotalPages)
	return page < total
}

// TopArtists reads one page of the global artist chart; more says whether a next page exists.
func (c Client) TopArtists(ctx context.Context, page, limit int) (artists []ChartArtist, more bool, err error) {
	var found struct {
		wireError
		Artists struct {
			Artist oneOrMany[struct {
				Name      string `json:"name"`
				MBID      string `json:"mbid"`
				Listeners string `json:"listeners"`
				Plays     string `json:"playcount"`
			}] `json:"artist"`
			Attr chartPage `json:"@attr"`
		} `json:"artists"`
	}
	values := url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(limit)}}
	if err := c.ask(ctx, "chart.gettopartists", values, &found); err != nil {
		return nil, false, err
	}
	for _, entry := range found.Artists.Artist {
		one := ChartArtist{Name: entry.Name, MBID: entry.MBID}
		one.Listeners, _ = strconv.ParseInt(entry.Listeners, 10, 64)
		one.Plays, _ = strconv.ParseInt(entry.Plays, 10, 64)
		artists = append(artists, one)
	}
	return artists, found.Artists.Attr.more(), nil
}

// TagTopAlbums reads one page of the albums listened to most under a tag (a genre).
func (c Client) TagTopAlbums(ctx context.Context, tag string, page, limit int) (albums []ChartAlbum, more bool, err error) {
	var found struct {
		wireError
		Albums struct {
			Album oneOrMany[struct {
				Name   string `json:"name"`
				MBID   string `json:"mbid"`
				Artist struct {
					Name string `json:"name"`
				} `json:"artist"`
			}] `json:"album"`
			Attr chartPage `json:"@attr"`
		} `json:"albums"`
	}
	values := url.Values{"tag": {tag}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(limit)}}
	if err := c.ask(ctx, "tag.gettopalbums", values, &found); err != nil {
		return nil, false, err
	}
	for _, entry := range found.Albums.Album {
		albums = append(albums, ChartAlbum{Name: entry.Name, Artist: entry.Artist.Name, MBID: entry.MBID})
	}
	return albums, found.Albums.Attr.more(), nil
}

// ArtistTopAlbums reads the albums of one artist listened to most, at most limit.
func (c Client) ArtistTopAlbums(ctx context.Context, artist string, limit int) ([]ChartAlbum, error) {
	var found struct {
		wireError
		Albums struct {
			Album oneOrMany[struct {
				Name      string `json:"name"`
				MBID      string `json:"mbid"`
				Playcount int64  `json:"playcount"`
				Artist    struct {
					Name string `json:"name"`
				} `json:"artist"`
			}] `json:"album"`
		} `json:"topalbums"`
	}
	values := url.Values{"artist": {artist}, "limit": {strconv.Itoa(limit)}, "autocorrect": {"0"}}
	if err := c.ask(ctx, "artist.gettopalbums", values, &found); err != nil {
		return nil, err
	}
	albums := make([]ChartAlbum, 0, len(found.Albums.Album))
	for _, entry := range found.Albums.Album {
		albums = append(albums, ChartAlbum{Name: entry.Name, Artist: entry.Artist.Name, MBID: entry.MBID, Plays: entry.Playcount})
	}
	return albums, nil
}
