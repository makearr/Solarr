package qbittorrent_test

import (
	"errors"
	"maps"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/qbittorrent"
)

func TestDownloader_HoldingsListsEveryTorrentAndTheFoldersSetOnCategories(t *testing.T) {
	routes := map[string]route{
		"/api/v2/torrents/info":       {body: `[{"hash":"AB","name":"Lantern","category":"solarr-music","state":"downloading","content_path":"/data/own/Lantern"}]`},
		"/api/v2/app/preferences":     {body: `{"save_path":"/data"}`},
		"/api/v2/torrents/categories": {body: `{"Solarr-Music":{"savePath":"own"},"films":{"savePath":"/films"},"plain":{"savePath":""}}`},
	}
	holdings, err := qbittorrent.Downloader{Client: newClient(t, &fakeServer{routes: routes}, "")}.Holdings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"solarr-music": "/data/own", "films": "/films"}
	if !maps.Equal(holdings.CategoryFolders, want) || holdings.DefaultFolder != "/data" {
		t.Errorf("folders %v, default %q", holdings.CategoryFolders, holdings.DefaultFolder)
	}
	// An unfinished torrent claims its files too.
	if len(holdings.Downloads) != 1 || holdings.Downloads[0].Path != "/data/own/Lantern" {
		t.Errorf("downloads %+v", holdings.Downloads)
	}
	for path := range routes {
		broken := maps.Clone(routes)
		broken[path] = route{status: 500}
		_, err := qbittorrent.Downloader{Client: newClient(t, &fakeServer{routes: broken}, "")}.Holdings(t.Context())
		if err == nil || errors.Is(err, download.ErrHoldingsUnsupported) {
			t.Errorf("%s failing: %v", path, err)
		}
	}
}
