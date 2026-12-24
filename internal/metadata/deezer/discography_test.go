package deezer_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/deezer"
)

// exact answers whole addresses, so a track list is never taken for its album.
type exact map[string]string

func (e exact) GetJSON(_ context.Context, address string, _ int64, into any) error {
	body, ok := e[address]
	if !ok {
		return errors.New("unexpected " + address)
	}
	return json.Unmarshal([]byte(body), into)
}

// The bodies have the shape of live answers seen 2026-12-24; the names are invented.
const (
	firstPage  = "https://api.deezer.com/artist/9/albums?limit=100&index=0"
	secondPage = "https://api.deezer.com/artist/9/albums?limit=100&index=100"
	pageOne    = `{"data":[{"id":5,"title":"Nebo","genre_id":106,"fans":3,"release_date":"2001-03-07","record_type":"album","explicit_lyrics":false,"type":"album"}],"total":101,"next":"x"}`
)

func TestArtistAlbums_ReadsEveryPageOrNothing(t *testing.T) {
	want := []deezer.Entry{{ID: 5, Title: "Nebo", ReleaseDate: "2001-03-07", RecordType: "album"}, {ID: 6, Title: "Tora", ReleaseDate: "2002-01-01", RecordType: "single"}}
	got, err := deezer.New(exact{firstPage: pageOne, secondPage: `{"data":[{"id":6,"title":"Tora","release_date":"2002-01-01","record_type":"single"}],"total":101}`}).ArtistAlbums(t.Context(), 9)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ArtistAlbums = %+v, %v; want %+v", got, err, want)
	}
	got, err = deezer.New(exact{firstPage: pageOne, secondPage: `{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`}).ArtistAlbums(t.Context(), 9)
	if err == nil || got != nil {
		t.Errorf("a spent quota on page two = %+v, %v; want an error and no part of the list", got, err)
	}
}

func TestPressing_ReadsTheBarcodeAndTheTrackList(t *testing.T) {
	client := deezer.New(exact{
		"https://api.deezer.com/album/5":                          `{"id":5,"title":"Nebo","upc":"500000000012","nb_tracks":2,"release_date":"2001-03-07","record_type":"album","artist":{"id":9,"name":"Tora","type":"artist"}}`,
		"https://api.deezer.com/album/5/tracks?limit=100&index=0": `{"data":[{"id":1,"title":"Vakor","isrc":"AABBB2400001","duration":320,"track_position":1,"disk_number":1},{"id":2,"title":"Mel","isrc":"AABBB2400002","duration":212,"track_position":2,"disk_number":1}],"total":2}`,
	})
	got, err := client.Pressing(t.Context(), 5)
	want := deezer.Pressing{
		Entry: deezer.Entry{ID: 5, Title: "Nebo", ReleaseDate: "2001-03-07", RecordType: "album"}, UPC: "500000000012", Artist: "Tora",
		Tracks: []deezer.Track{
			{Disc: 1, Position: 1, Title: "Vakor", ISRC: "AABBB2400001", Seconds: 320},
			{Disc: 1, Position: 2, Title: "Mel", ISRC: "AABBB2400002", Seconds: 212},
		},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Pressing = %+v, %v; want %+v", got, err, want)
	}
	if _, err := deezer.New(exact{"https://api.deezer.com/album/0": `{"error":{"type":"DataException","message":"no data","code":800}}`}).Pressing(t.Context(), 0); !errors.Is(err, deezer.ErrNotFound) {
		t.Errorf("an unknown album = %v, want ErrNotFound", err)
	}
}
