// Package theporndb reads ThePornDB's REST API (api.theporndb.net), which holds the films its GraphQL endpoint and the
// stash-box servers do not. It takes the same API key as ThePornDB's GraphQL.
package theporndb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNoKey means no key is stored; ErrNotFound that the server knows no film under that id.
var (
	ErrNoKey    = errors.New("theporndb: no API key")
	ErrNotFound = errors.New("theporndb: not found")
)

const (
	baseURL          = "https://api.theporndb.net"
	maxResponseBytes = 8 << 20
	// SearchPageSize is the most one search keeps.
	SearchPageSize = 10
)

// Doer is the one method of httpx.Client this package needs.
type Doer interface {
	Do(ctx context.Context, request *http.Request) (*http.Response, error)
}

// Client asks the REST API with the owner's key.
type Client struct {
	http Doer
	key  func() string
	base string
}

// New builds a client; key answers the owner's key, empty while there is none.
func New(client Doer, key func() string) Client { return Client{http: client, key: key, base: baseURL} }

// Configured says a key is stored.
func (c Client) Configured() bool { return c.key != nil && strings.TrimSpace(c.key()) != "" }

// Performer is a performer credited on a film: the canonical one the site's own entry points to.
type Performer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Image  string `json:"image"`
	Extra  Extra  `json:"extra"`
	Parent *struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Image string `json:"image"`
		Extra Extra  `json:"extra"`
	} `json:"parent"`
}

// Extra is the part of a performer's facts the credit needs.
type Extra struct {
	Gender string `json:"gender"`
}

// Canonical is the performer's own id, name and picture: the parent entry when the site's is one of its aliases.
func (p Performer) Canonical() (id, name, image, gender string) {
	id, name, image, gender = p.ID, p.Name, p.Image, p.Extra.Gender
	if p.Parent != nil && p.Parent.ID != "" {
		id, name = p.Parent.ID, p.Parent.Name
		if p.Parent.Image != "" {
			image = p.Parent.Image
		}
		if p.Parent.Extra.Gender != "" {
			gender = p.Parent.Extra.Gender
		}
	}
	return id, name, image, gender
}

// Site is the studio a film is from.
type Site struct {
	UUID    string `json:"uuid"`
	Name    string `json:"name"`
	Logo    string `json:"logo"`
	Network *struct {
		UUID string `json:"uuid"`
		Name string `json:"name"`
	} `json:"network"`
}

// Tag is one of the server's descriptive tags.
type Tag struct {
	Name string `json:"name"`
}

// Director is a film's director.
type Director struct {
	Name string `json:"name"`
}

// Movie is one film; Duration is in seconds.
type Movie struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Date        string      `json:"date"`
	Duration    int         `json:"duration"`
	URL         string      `json:"url"`
	Image       string      `json:"image"`
	BackImage   string      `json:"back_image"`
	Poster      string      `json:"poster"`
	Performers  []Performer `json:"performers"`
	Site        *Site       `json:"site"`
	Tags        []Tag       `json:"tags"`
	Directors   []Director  `json:"directors"`
	// Type is "Scene", "Movie" or "JAV".
	Type string `json:"type"`
}

func (c Client) get(ctx context.Context, path string, query url.Values, into any) error {
	if !c.Configured() {
		return ErrNoKey
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.key()))
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(ctx, request)
	if httpx.IsNotFound(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := httpx.ReadLimited(response.Body, maxResponseBytes)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// SearchMovies finds films by words of their title.
func (c Client) SearchMovies(ctx context.Context, term string, limit int) ([]Movie, error) {
	var found struct {
		Data []Movie `json:"data"`
	}
	err := c.get(ctx, "/movies", url.Values{"q": {strings.TrimSpace(term)}, "per_page": {fmt.Sprint(min(max(limit, 1), SearchPageSize))}}, &found)
	return found.Data, err
}

// Movie reads one film by id.
func (c Client) Movie(ctx context.Context, id string) (Movie, error) {
	return c.one(ctx, "/movies/", id)
}

// Jav reads one JAV title by id; the films' route does not know them.
func (c Client) Jav(ctx context.Context, id string) (Movie, error) { return c.one(ctx, "/jav/", id) }

func (c Client) one(ctx context.Context, route, id string) (Movie, error) {
	var found struct {
		Data Movie `json:"data"`
	}
	if err := c.get(ctx, route+url.PathEscape(id), nil, &found); err != nil {
		return Movie{}, err
	}
	if found.Data.ID == "" {
		return Movie{}, ErrNotFound
	}
	return found.Data, nil
}

// Kind is a list of the REST API: scenes, films or JAV titles.
type Kind string

// The three lists a performer's or site's titles are read from.
const (
	KindScenes Kind = "scenes"
	KindMovies Kind = "movies"
	KindJav    Kind = "jav"
)

// CatalogPageSize is the most the API gives one page of a list.
const CatalogPageSize = 25

// CatalogFilter narrows a list to a performer or a site by the number the API filters by (not the uuid).
type CatalogFilter struct{ PerformerID, SiteID int }

// CatalogPage is one page of a list; LastPage is the page count, so the walk knows where it ends.
type CatalogPage struct {
	Items    []Movie
	LastPage int
	Total    int
}

// Catalog reads one page (from 1) of the scenes, films or JAV titles of a performer or site.
func (c Client) Catalog(ctx context.Context, kind Kind, filter CatalogFilter, page int) (CatalogPage, error) {
	query := url.Values{"per_page": {fmt.Sprint(CatalogPageSize)}, "page": {fmt.Sprint(max(page, 1))}}
	switch {
	case filter.PerformerID != 0:
		query.Set("performer_id", fmt.Sprint(filter.PerformerID))
	case filter.SiteID != 0:
		query.Set("site_id", fmt.Sprint(filter.SiteID))
	default:
		return CatalogPage{}, nil
	}
	var found struct {
		Data []Movie `json:"data"`
		Meta struct {
			LastPage int `json:"last_page"`
			Total    int `json:"total"`
		} `json:"meta"`
	}
	if err := c.get(ctx, "/"+string(kind), query, &found); err != nil {
		return CatalogPage{}, err
	}
	return CatalogPage{Items: found.Data, LastPage: found.Meta.LastPage, Total: found.Meta.Total}, nil
}

// PerformerNumber is the number the API filters a performer by, read from the performer's uuid.
func (c Client) PerformerNumber(ctx context.Context, uuid string) (int, error) {
	var found struct {
		Data struct {
			ID int `json:"_id"`
		} `json:"data"`
	}
	if err := c.get(ctx, "/performers/"+url.PathEscape(uuid), nil, &found); err != nil {
		return 0, err
	}
	if found.Data.ID == 0 {
		return 0, ErrNotFound
	}
	return found.Data.ID, nil
}

// SiteNumber is the number the API filters a site by, read from the site's uuid.
func (c Client) SiteNumber(ctx context.Context, uuid string) (int, error) {
	var found struct {
		Data struct {
			ID int `json:"id"`
		} `json:"data"`
	}
	if err := c.get(ctx, "/sites/"+url.PathEscape(uuid), nil, &found); err != nil {
		return 0, err
	}
	if found.Data.ID == 0 {
		return 0, ErrNotFound
	}
	return found.Data.ID, nil
}

// PerformerHit is a performer a search found: the parent entry, not a site's alias of them.
type PerformerHit struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsParent bool   `json:"is_parent"`
	Extras   struct {
		Birthday string `json:"birthday"`
	} `json:"extras"`
}

// SearchPerformers finds performers by name.
func (c Client) SearchPerformers(ctx context.Context, term string, limit int) ([]PerformerHit, error) {
	var found struct {
		Data []PerformerHit `json:"data"`
	}
	err := c.get(ctx, "/performers", url.Values{"q": {strings.TrimSpace(term)}, "per_page": {fmt.Sprint(min(max(limit, 1), SearchPageSize))}}, &found)
	return found.Data, err
}
