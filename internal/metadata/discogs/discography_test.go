package discogs_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/catalogue"
	"github.com/makearr/Solarr/internal/metadata/discogs"
)

// The bodies have the shape the Discogs API documents; the names are invented.
var library = oneAnswer{
	"/database/search": `{"results":[{"id":4,"title":"Ada Quill (2)"},{"id":5,"title":"Ada Quill Band"}]}`,
	"/artists/4/releases": `{"pagination":{"pages":1},"releases":[
		{"id":100,"type":"master","role":"Main","title":"Tidal Maps","year":2001},
		{"id":101,"type":"release","role":"Main","title":"Lantern","year":2003,"format":"7\", Single"},
		{"id":102,"type":"release","role":"Main","title":"Harbour","format":"CD, Album"},
		{"id":103,"type":"release","role":"Main","title":"Basement Tape","format":"CD, Unofficial Release"},
		{"id":104,"type":"master","role":"Appearance","title":"Someone Else's Record","year":2002}]}`,
	"/masters/100": `{"main_release":200,"year":1999}`,
	"/releases/200": `{"title":"Tidal Maps","released":"2001-00-00","artists":[{"name":"Ada Quill (2)"}],
		"formats":[{"name":"Vinyl","descriptions":["LP","Album"]}],
		"identifiers":[{"type":"Matrix / Runout","value":"x"},{"type":"Barcode","value":"5 012345 678900"}],
		"tracklist":[{"position":"","type_":"heading","title":"Side one"},{"position":"A1","type_":"track","title":"One","duration":"3:05"},
			{"position":"B1","type_":"track","title":"Two","duration":"1:00:01"}]}`,
	"/releases/101": `{"title":"Lantern","released":"2003-04-00","artists":[{"name":"Ada Quill*"}],"formats":[{"name":"CD","descriptions":["Single"]}],
		"tracklist":[{"position":"1-1","title":"Lantern"},{"position":"2-1","title":"Lantern (Dub)","duration":"x"}]}`,
}

func TestDiscography(t *testing.T) {
	client := discogs.New(library, func() string { return "tok" })
	hits, err := client.SearchArtists(t.Context(), "Ada Quill")
	if want := []catalogue.ArtistHit{{ID: 4, Name: "Ada Quill"}, {ID: 5, Name: "Ada Quill Band"}}; err != nil || !reflect.DeepEqual(hits, want) {
		t.Errorf("artists = %+v, %v", hits, err)
	}
	entries, err := client.ArtistAlbums(t.Context(), 4)
	want := []catalogue.Entry{
		{ID: 100, Title: "Tidal Maps", ReleaseDate: "2001"},
		{ID: -101, Title: "Lantern", ReleaseDate: "2003", RecordType: "single"},
		{ID: -102, Title: "Harbour", RecordType: "album"},
	}
	if err != nil || !reflect.DeepEqual(entries, want) {
		t.Errorf("releases = %+v, %v", entries, err)
	}
	master, err := client.Pressing(t.Context(), 100)
	wantMaster := catalogue.Pressing{
		Entry: catalogue.Entry{ID: 100, Title: "Tidal Maps", ReleaseDate: "1999", RecordType: "album"},
		UPC:   "5012345678900", Artist: "Ada Quill",
		Tracks: []catalogue.Track{{Disc: 1, Position: 1, Title: "One", Seconds: 185}, {Disc: 1, Position: 2, Title: "Two", Seconds: 3601}},
	}
	if err != nil || !reflect.DeepEqual(master, wantMaster) {
		t.Errorf("master = %+v, %v", master, err)
	}
	release, err := client.Pressing(t.Context(), -101)
	wantRelease := catalogue.Pressing{
		Entry:  catalogue.Entry{ID: -101, Title: "Lantern", ReleaseDate: "2003-04", RecordType: "single"},
		Artist: "Ada Quill",
		Tracks: []catalogue.Track{{Disc: 1, Position: 1, Title: "Lantern"}, {Disc: 2, Position: 1, Title: "Lantern (Dub)"}},
	}
	if err != nil || !reflect.DeepEqual(release, wantRelease) {
		t.Errorf("release = %+v, %v", release, err)
	}
	if _, err := discogs.New(library, func() string { return "" }).ArtistAlbums(t.Context(), 4); !errors.Is(err, discogs.ErrNoKey) {
		t.Errorf("without a token: %v", err)
	}
}
