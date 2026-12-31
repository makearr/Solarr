package rdownloader

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

const (
	kindUsenet  = "usenet"
	kindTorrent = "torrent"
	// historyWindow is how many finished packages are read back once rDownloader has cleared them from its list.
	historyWindow = 100
	// bulkIDs is the most files one bulk call names.
	bulkIDs = 500
)

func definition(impl, label string, protocol download.Protocol) download.Definition {
	return download.Definition{
		Impl: impl, Label: label, Protocol: protocol,
		AddressPlaceholder: "http://rdownloader:8710", SecretLabel: "API token", Categories: true,
	}
}

// UsenetDefinition is rDownloader's Usenet side as the settings screen offers it.
func UsenetDefinition() download.Definition {
	return definition("rdownloader", "rDownloader (Usenet)", download.ProtocolUsenet)
}

// TorrentDefinition is rDownloader's torrent side.
func TorrentDefinition() download.Definition {
	d := definition("rdownloader_torrent", "rDownloader (torrents)", download.ProtocolTorrent)
	d.KeepsCompleted = true
	return d
}

// shared is what both sides do alike; kind keeps each to the packages of its own protocol.
type shared struct {
	client Client
	kind   string
}

// Usenet is rDownloader's part of download.UsenetClient.
type Usenet struct{ shared }

// Torrent is rDownloader's part of download.TorrentClient.
type Torrent struct{ shared }

var (
	_ download.UsenetClient  = Usenet{}
	_ download.TorrentClient = Torrent{}
)

// NewUsenet builds the Usenet side over a client.
func NewUsenet(client Client) Usenet { return Usenet{shared{client: client, kind: kindUsenet}} }

// NewTorrent builds the torrent side over a client.
func NewTorrent(client Client) Torrent { return Torrent{shared{client: client, kind: kindTorrent}} }

// ErrNoCategory is a category the download asks for that rDownloader does not have.
var ErrNoCategory = errors.New("rdownloader: there is no such category; create it in rDownloader")

func (s shared) categories(ctx context.Context) ([]category, error) {
	var found []category
	err := s.client.call(ctx, http.MethodGet, "/categories", nil, &found)
	return found, err
}

// categoryID is the id of a category by name, empty for no category.
func (s shared) categoryID(ctx context.Context, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	found, err := s.categories(ctx)
	if err != nil {
		return "", err
	}
	for _, one := range found {
		if strings.EqualFold(one.Name, name) {
			return one.ID, nil
		}
	}
	return "", fmt.Errorf("%w: %q", ErrNoCategory, name)
}

func upload(categoryID, fileName string, content []byte) map[string]string {
	body := map[string]string{"content": base64.StdEncoding.EncodeToString(content), "file_name": fileName}
	if categoryID != "" {
		body["category_id"] = categoryID
	}
	return body
}

// AddNZB imports the NZB and moves it into the queue; one rDownloader already queued is refused.
func (u Usenet) AddNZB(ctx context.Context, request download.AddRequest) (string, error) {
	categoryID, err := u.categoryID(ctx, request.Category)
	if err != nil {
		return "", err
	}
	var imported struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if err := u.client.call(ctx, http.MethodPost, "/nzb/imports", upload(categoryID, request.Name+".nzb", request.File), &imported); err != nil {
		return "", err
	}
	if imported.State == "enqueued" {
		return "", download.ErrRefused
	}
	var queued pack
	if err := u.client.call(ctx, http.MethodPost, "/nzb/imports/"+url.PathEscape(imported.ID)+"/enqueue", nil, &queued); err != nil {
		return "", err
	}
	return queued.ID, nil
}

// AddTorrentFile takes the file into the LinkGrabber and queues the package it made.
func (t Torrent) AddTorrentFile(ctx context.Context, _ string, request download.AddRequest) (string, error) {
	categoryID, err := t.categoryID(ctx, request.Category)
	if err != nil {
		return "", err
	}
	var taken struct {
		Packages []struct {
			ID string `json:"id"`
		} `json:"packages"`
	}
	if err := t.client.call(ctx, http.MethodPost, "/torrents/import", upload(categoryID, request.Name+".torrent", request.File), &taken); err != nil {
		return "", err
	}
	if len(taken.Packages) == 0 {
		return "", download.ErrRefused
	}
	var queued pack
	if err := t.client.call(ctx, http.MethodPost, "/collector/packages/"+url.PathEscape(taken.Packages[0].ID)+"/enqueue", nil, &queued); err != nil {
		return "", err
	}
	return queued.ID, nil
}

// AddMagnet queues a magnet link.
func (t Torrent) AddMagnet(ctx context.Context, _, magnet string, request download.AddRequest) (string, error) {
	categoryID, err := t.categoryID(ctx, request.Category)
	if err != nil {
		return "", err
	}
	body := map[string]string{"url": magnet, "package_name": request.Name}
	if categoryID != "" {
		body["category_id"] = categoryID
	}
	var queued struct {
		PackageID string `json:"package_id"`
	}
	if err := t.client.call(ctx, http.MethodPost, "/downloads", body, &queued); err != nil {
		return "", err
	}
	return queued.PackageID, nil
}

// Downloads answers the packages of this protocol, and those finished ones rDownloader has since cleared away.
func (s shared) Downloads(ctx context.Context, wanted string) ([]download.Download, error) {
	categories, err := s.categories(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(categories))
	for _, one := range categories {
		names[one.ID] = one.Name
	}
	var packs []pack
	if err := s.client.call(ctx, http.MethodGet, "/packages", nil, &packs); err != nil {
		return nil, err
	}
	var files []file
	if err := s.client.call(ctx, http.MethodGet, "/downloads", nil, &files); err != nil {
		return nil, err
	}
	var history []past
	if err := s.client.call(ctx, http.MethodGet, "/history?limit="+strconv.Itoa(historyWindow), nil, &history); err != nil {
		return nil, err
	}
	of := map[string][]file{}
	for _, one := range files {
		of[one.PackageID] = append(of[one.PackageID], one)
	}

	var downloads []download.Download
	listed := map[string]bool{}
	keep := func(entry download.Download, kind string) {
		if (kind == "" || kind == s.kind) && (wanted == "" || strings.EqualFold(entry.Category, wanted)) {
			downloads = append(downloads, entry)
		}
	}
	for _, one := range packs {
		listed[one.ID] = true
		keep(fromPackage(one, names[one.CategoryID], of[one.ID]), one.Kind)
	}
	for _, one := range history {
		// Newest first: the first entry of a package is how it ended.
		if listed[one.PackageID] {
			continue
		}
		listed[one.PackageID] = true
		entry := download.Download{ClientRef: one.PackageID, Name: one.Name, Category: one.Category, SizeBytes: int64(one.TotalBytes)}
		if one.Outcome == "completed" {
			entry.State, entry.Path = download.StateCompleted, one.Destination
		} else {
			entry.State, entry.Error = download.StateFailed, "rDownloader reports "+one.ErrorCode
		}
		keep(entry, one.Kind)
	}
	return downloads, nil
}

func fromPackage(one pack, categoryName string, files []file) download.Download {
	entry := download.Download{ClientRef: one.ID, Name: one.Name, Category: categoryName, NoSeedingTime: true}
	paused, open, seeding := 0, 0, 0
	message, retrying := "", ""
	for _, f := range files {
		entry.SizeBytes += int64(f.Total)
		entry.SizeLeftBytes += max(int64(f.Total-f.Done), 0)
		switch f.State {
		case "completed", "skipped", "cancelled":
		case "seeding":
			seeding++
		case "paused":
			paused++
			open++
		default:
			open++
		}
		if f.LastError != nil && message == "" {
			message = f.LastError.Message
		}
		if f.State == "retry_wait" && f.LastError != nil && retrying == "" {
			retrying = f.LastError.Message
		}
	}
	switch one.State {
	case "completed":
		entry.State = download.StateCompleted
	case "failed":
		entry.State = download.StateFailed
	case "postprocessing":
		entry.State = download.StateProcessing
	case "downloading":
		entry.State = download.StateDownloading
	default:
		entry.State = download.StateQueued
	}
	// A torrent that only seeds has everything, whatever its package still says.
	if seeding > 0 && open == 0 && entry.State != download.StateFailed {
		entry.State = download.StateCompleted
	}
	if open > 0 && paused == open && entry.State != download.StateFailed {
		entry.State = download.StatePaused
	}
	switch entry.State {
	case download.StateCompleted:
		entry.Path, entry.SizeLeftBytes = one.Destination, 0
	case download.StateFailed:
		entry.Error = "rDownloader reports the download failed"
		if message != "" {
			entry.Error = "rDownloader reports " + message
		}
		entry.LocalError = download.LocalFaultText(message)
	default:
		// Why it is waiting to try again, such as no news server being set up there.
		if retrying != "" {
			entry.Error = "rDownloader reports " + retrying
		}
	}
	return entry
}

// QueueStatus sums what this protocol still has to fetch.
func (u Usenet) QueueStatus(ctx context.Context) (download.QueueStatus, error) {
	downloads, err := u.Downloads(ctx, "")
	if err != nil {
		return download.QueueStatus{}, err
	}
	var status download.QueueStatus
	for _, one := range downloads {
		if one.SizeLeftBytes > 0 && one.State != download.StateFailed && one.State != download.StateCompleted {
			status.Items++
			status.SizeLeftBytes += one.SizeLeftBytes
		}
	}
	return status, nil
}

// Remove takes a package off the list; one already gone is not an error.
func (s shared) Remove(ctx context.Context, clientRef string, deleteFiles bool) error {
	path := "/packages/" + url.PathEscape(clientRef) + "?force=true&delete_files=" + strconv.FormatBool(deleteFiles)
	if err := s.client.call(ctx, http.MethodDelete, path, nil, nil); err != nil && !notFound(err) {
		return err
	}
	return nil
}

// Pause and Resume act on the files of the named packages only.
func (s shared) Pause(ctx context.Context, clientRefs []string) error {
	return s.bulk(ctx, "pause", clientRefs)
}

// Resume starts the files of the named packages again.
func (s shared) Resume(ctx context.Context, clientRefs []string) error {
	return s.bulk(ctx, "resume", clientRefs)
}

func (s shared) bulk(ctx context.Context, action string, clientRefs []string) error {
	var files []file
	if err := s.client.call(ctx, http.MethodGet, "/downloads", nil, &files); err != nil {
		return err
	}
	var ids []string
	for _, one := range files {
		if slices.Contains(clientRefs, one.PackageID) {
			ids = append(ids, one.ID)
		}
	}
	for chunk := range slices.Chunk(ids, bulkIDs) {
		if err := s.client.call(ctx, http.MethodPost, "/downloads/bulk", map[string]any{"action": action, "ids": chunk}, nil); err != nil {
			return err
		}
	}
	return nil
}

// Probe proves the address and the token by reading what every later call reads.
func (s shared) Probe(ctx context.Context) (download.Probe, error) {
	var about struct {
		Version string `json:"version"`
	}
	if err := s.client.call(ctx, http.MethodGet, "/system/about", nil, &about); err != nil {
		return download.Probe{}, err
	}
	categories, err := s.categories(ctx)
	if err != nil {
		return download.Probe{}, err
	}
	probe := download.Probe{Version: "rDownloader " + about.Version, Categories: []string{}}
	for _, one := range categories {
		probe.Categories = append(probe.Categories, one.Name)
	}
	return probe, nil
}
