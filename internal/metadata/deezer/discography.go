package deezer

import (
	"context"
	"net/url"
	"strconv"
)

// discographyPages bounds the pages read of one list; a page is 100 entries.
const discographyPages, discographyPageSize = 5, 100

// ArtistHit is one artist of a name search.
type ArtistHit struct {
	ID   int64
	Name string
}

// Entry is one album of an artist's list, which carries no barcode and no tracks.
type Entry struct {
	ID    int64
	Title string
	// ReleaseDate is "2006-01-02", and RecordType Deezer's "album", "ep", "single" or "compile".
	ReleaseDate, RecordType string
}

// Pressing is one album with what only its own page and track list answer.
type Pressing struct {
	Entry
	UPC, Artist string
	Tracks      []Track
}

// Track is one track of a pressing.
type Track struct {
	Disc, Position int
	Title, ISRC    string
	Seconds        int64
}

type wireEntry struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	ReleaseDate string `json:"release_date"`
	RecordType  string `json:"record_type"`
}

func (w wireEntry) entry() Entry {
	return Entry(w)
}

// SearchArtists answers the artists a name finds, best first.
func (c Client) SearchArtists(ctx context.Context, name string) ([]ArtistHit, error) {
	var found struct {
		wireError
		Data []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := c.get(ctx, baseURL+"/search/artist?limit=10&q="+url.QueryEscape(name), &found); err != nil {
		return nil, err
	}
	hits := make([]ArtistHit, len(found.Data))
	for i, hit := range found.Data {
		hits[i] = ArtistHit{ID: hit.ID, Name: hit.Name}
	}
	return hits, nil
}

// ArtistAlbums answers an artist's releases; a failed page fails the whole list, so a part of it is never taken as all.
func (c Client) ArtistAlbums(ctx context.Context, artistID int64) ([]Entry, error) {
	var entries []Entry
	for page := range discographyPages {
		var found struct {
			wireError
			Data []wireEntry `json:"data"`
			Next string      `json:"next"`
		}
		address := baseURL + "/artist/" + strconv.FormatInt(artistID, 10) + "/albums?limit=" + strconv.Itoa(discographyPageSize) +
			"&index=" + strconv.Itoa(page*discographyPageSize)
		if err := c.get(ctx, address, &found); err != nil {
			return nil, err
		}
		for _, one := range found.Data {
			entries = append(entries, one.entry())
		}
		if found.Next == "" {
			break
		}
	}
	return entries, nil
}

// Pressing reads one album and its track list.
func (c Client) Pressing(ctx context.Context, id int64) (Pressing, error) {
	var page struct {
		wireError
		wireEntry
		UPC    string `json:"upc"`
		Artist struct {
			Name string `json:"name"`
		} `json:"artist"`
	}
	address := baseURL + "/album/" + strconv.FormatInt(id, 10)
	if err := c.get(ctx, address, &page); err != nil {
		return Pressing{}, err
	}
	pressing := Pressing{Entry: page.entry(), UPC: page.UPC, Artist: page.Artist.Name}
	for index := range discographyPages {
		var found struct {
			wireError
			Data []struct {
				Title    string `json:"title"`
				ISRC     string `json:"isrc"`
				Duration int64  `json:"duration"`
				Position int    `json:"track_position"`
				Disc     int    `json:"disk_number"`
			} `json:"data"`
			Next string `json:"next"`
		}
		if err := c.get(ctx, address+"/tracks?limit="+strconv.Itoa(discographyPageSize)+"&index="+strconv.Itoa(index*discographyPageSize), &found); err != nil {
			return Pressing{}, err
		}
		for _, one := range found.Data {
			pressing.Tracks = append(pressing.Tracks, Track{Disc: one.Disc, Position: one.Position, Title: one.Title, ISRC: one.ISRC, Seconds: one.Duration})
		}
		if found.Next == "" {
			break
		}
	}
	return pressing, nil
}
