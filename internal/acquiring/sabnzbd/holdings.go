package sabnzbd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

// allHistory asks for more history than any install keeps; a shorter answer than SABnzbd counts is refused.
const allHistory = 100_000

var errCutShort = errors.New("sabnzbd: the listing was cut short")

var _ download.Holder = Downloader{}

// Holdings implements download.Holder.
func (d Downloader) Holdings(ctx context.Context) (download.Holdings, error) {
	queue, err := d.Client.Queue(ctx)
	if err != nil {
		return download.Holdings{}, err
	}
	if queue.SlotsTotal > len(queue.Slots) {
		return download.Holdings{}, fmt.Errorf("%w: %d of %d queued", errCutShort, len(queue.Slots), queue.SlotsTotal)
	}
	var history historyResponse
	if err := d.Client.getJSON(ctx, d.Client.apiURL("history", url.Values{"limit": {strconv.Itoa(allHistory)}}), &history); err != nil {
		return download.Holdings{}, fmt.Errorf("sabnzbd: history: %w", err)
	}
	if history.History.Total > len(history.History.Slots) {
		return download.Holdings{}, fmt.Errorf("%w: %d of %d in history", errCutShort, len(history.History.Slots), history.History.Total)
	}
	slots := make([]HistorySlot, len(history.History.Slots))
	for i, slot := range history.History.Slots {
		slots[i] = HistorySlot{
			ClientRef: slot.NzoID, Name: slot.Name, Category: slot.Category, Status: slot.Status, StoragePath: slot.Storage, SizeBytes: slot.Bytes,
		}
	}
	complete, err := d.Client.CompleteFolder(ctx)
	if err != nil {
		return download.Holdings{}, err
	}
	folders, err := d.Client.categoryFolders(ctx, complete)
	if err != nil {
		return download.Holdings{}, err
	}
	downloads := downloadsOf(queue, slots, "")
	// Every listed folder claims its files, whatever became of the job.
	for i, slot := range slots {
		downloads[len(queue.Slots)+i].Path = slot.StoragePath
	}
	return download.Holdings{Downloads: downloads, CategoryFolders: folders, DefaultFolder: complete}, nil
}

// categoryFolders reads each category's own folder. One without, or one ending in "*" (no job folders), is left out.
func (c Client) categoryFolders(ctx context.Context, complete string) (map[string]string, error) {
	var parsed struct {
		Config struct {
			Categories []struct {
				Name string `json:"name"`
				Dir  string `json:"dir"`
			} `json:"categories"`
		} `json:"config"`
	}
	if err := c.getJSON(ctx, c.apiURL("get_config", url.Values{"section": {"categories"}}), &parsed); err != nil {
		return nil, fmt.Errorf("sabnzbd: category folders: %w", err)
	}
	folders := map[string]string{}
	for _, category := range parsed.Config.Categories {
		if category.Name == "*" || category.Dir == "" || strings.HasSuffix(category.Dir, "*") {
			continue
		}
		if folder := download.AbsoluteUnder(complete, category.Dir); folder != "" {
			folders[strings.ToLower(category.Name)] = folder
		}
	}
	return folders, nil
}
