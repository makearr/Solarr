package qbittorrent

import (
	"context"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

var _ download.Holder = Downloader{}

// Holdings implements download.Holder. A torrent claims its content whether or not it has finished.
func (d Downloader) Holdings(ctx context.Context) (download.Holdings, error) {
	torrents, err := d.Client.Torrents(ctx, "")
	if err != nil {
		return download.Holdings{}, err
	}
	save, err := d.Client.SavePath(ctx)
	if err != nil {
		return download.Holdings{}, err
	}
	var categories map[string]struct {
		SavePath string `json:"savePath"`
	}
	if err := d.Client.getJSON(ctx, "/api/v2/torrents/categories", nil, &categories); err != nil {
		return download.Holdings{}, fmt.Errorf("qbittorrent: category folders: %w", err)
	}
	// Only a category with a folder set says where it downloads to: the rest depend on each torrent's settings.
	folders := map[string]string{}
	for name, category := range categories {
		if folder := download.AbsoluteUnder(save, category.SavePath); folder != "" {
			folders[strings.ToLower(name)] = folder
		}
	}
	downloads := downloadsOf(torrents)
	for i, torrent := range torrents {
		downloads[i].Path = torrent.ContentPath
	}
	return download.Holdings{Downloads: downloads, CategoryFolders: folders, DefaultFolder: save}, nil
}
