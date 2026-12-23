package aria2

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

// Definition is aria2 as the settings screen offers it.
func Definition() download.Definition {
	return download.Definition{
		Impl: "aria2", Label: "aria2", Protocol: download.ProtocolTorrent,
		AddressPlaceholder: "http://aria2:6800", SecretLabel: "RPC secret",
		Fields: []download.Field{{
			Key: download.FieldURLBase, Kind: download.FieldText, Label: "RPC path", Placeholder: DefaultURLBase,
			Help: "The JSON-RPC path below the address; empty is " + DefaultURLBase,
		}},
	}
}

// Downloader is aria2's part of download.TorrentClient; download.NewTorrent supplies the rest. aria2 has no
// categories, and never deletes a download's files itself.
type Downloader struct{ Client Client }

var (
	_ download.TorrentClient = Downloader{}
	_ download.TransferSpeed = Downloader{}
)

// AddTorrentFile sends the torrent file.
func (d Downloader) AddTorrentFile(ctx context.Context, hash string, request download.AddRequest) (string, error) {
	_, err := d.Client.AddTorrent(ctx, request.File)
	return sent(hash, err)
}

// AddMagnet sends a magnet link.
func (d Downloader) AddMagnet(ctx context.Context, hash, magnet string, _ download.AddRequest) (string, error) {
	_, err := d.Client.AddURI(ctx, magnet)
	return sent(hash, err)
}

// sent tells aria2 declining a torrent, which another release may get past, from aria2 not answering.
func sent(hash string, err error) (string, error) {
	var refused *MethodError
	if errors.As(err, &refused) {
		return "", fmt.Errorf("%w: %w", download.ErrRefused, err)
	}
	if err != nil {
		return "", err
	}
	return hash, nil
}

// Downloads answers every torrent aria2 holds, by info hash; a magnet's metadata download shares its hash and is
// left out once the torrent it led to is there.
func (d Downloader) Downloads(ctx context.Context, _ string) ([]download.Download, error) {
	statuses, err := d.Client.Downloads(ctx)
	if err != nil {
		return nil, err
	}
	var downloads []download.Download
	seen := map[string]int{}
	for _, status := range statuses {
		if status.InfoHash == "" {
			continue
		}
		total, done := Number(status.TotalLength), Number(status.CompletedLength)
		entry := download.Download{
			ClientRef: strings.ToLower(status.InfoHash), Name: status.BitTorrent.Info.Name, State: stateOf(status.Status, total, done),
			SizeBytes: total, SizeLeftBytes: max(total-done, 0), SpeedBytesPerSec: Number(status.DownloadSpeed),
			NoSeedingTime: true,
		}
		if done > 0 {
			entry.Ratio = float64(Number(status.UploadLength)) / float64(done)
		}
		// A magnet's metadata fetch ends "complete" long before its content exists; until the real download is
		// listed the torrent is still resolving, not finished and not gone.
		pending := entry.Name == "" || len(status.FollowedBy) > 0
		if pending && entry.State == download.StateCompleted {
			entry.State = download.StateDownloading
		}
		switch entry.State {
		case download.StateCompleted:
			entry.Path = download.ContentPath(status.Dir, entry.Name)
		case download.StateFailed:
			entry.Error, entry.LocalError = "aria2 reports "+status.ErrorMessage, localErrorCodes[status.ErrorCode]
		case download.StateRemoved:
			entry.Error = "removed in aria2"
		}
		if at, found := seen[entry.ClientRef]; found {
			if !pending {
				downloads[at] = entry
			}
			continue
		}
		seen[entry.ClientRef] = len(downloads)
		downloads = append(downloads, entry)
	}
	return downloads, nil
}

func stateOf(status string, total, done int64) download.State {
	switch status {
	case "active":
		if total > 0 && done == total {
			return download.StateCompleted
		}
		return download.StateDownloading
	case "waiting":
		return download.StateQueued
	case "paused":
		return download.StatePaused
	case "complete":
		return download.StateCompleted
	case "error":
		return download.StateFailed
	case "removed":
		// Taken out of aria2 by a person: recorded as removed, not a release at fault.
		return download.StateRemoved
	}
	return download.StateProcessing
}

// named finds everything aria2 holds for some torrents, their metadata downloads included.
func (d Downloader) named(ctx context.Context, clientRefs ...string) ([]Status, error) {
	statuses, err := d.Client.Downloads(ctx)
	if err != nil {
		return nil, err
	}
	var found []Status
	for _, status := range statuses {
		if slices.ContainsFunc(clientRefs, func(ref string) bool { return strings.EqualFold(status.InfoHash, ref) }) {
			found = append(found, status)
		}
	}
	return found, nil
}

// Remove stops one torrent and forgets it. aria2 never deletes files, so deleteFiles leaves them where they are.
func (d Downloader) Remove(ctx context.Context, clientRef string, _ bool) error {
	statuses, err := d.named(ctx, clientRef)
	if err != nil {
		return err
	}
	for _, status := range statuses {
		running := status.Status == "active" || status.Status == "waiting" || status.Status == "paused"
		if running {
			if err := d.Client.Act(ctx, "forceRemove", status.GID); err != nil {
				return err
			}
		}
		// A download just force-removed may not have stopped yet; its result is then forgotten by aria2 itself later.
		if err := d.Client.Act(ctx, "removeDownloadResult", status.GID); err != nil && !running {
			return err
		}
	}
	return nil
}

// Pause pauses the named torrents only.
func (d Downloader) Pause(ctx context.Context, clientRefs []string) error {
	return d.each(ctx, clientRefs, "forcePause", "active", "waiting")
}

// Resume resumes the named torrents only.
func (d Downloader) Resume(ctx context.Context, clientRefs []string) error {
	return d.each(ctx, clientRefs, "unpause", "paused")
}

func (d Downloader) each(ctx context.Context, clientRefs []string, method string, from ...string) error {
	statuses, err := d.named(ctx, clientRefs...)
	if err != nil {
		return err
	}
	for _, status := range statuses {
		if !slices.Contains(from, status.Status) {
			continue
		}
		if err := d.Client.Act(ctx, method, status.GID); err != nil {
			return err
		}
	}
	return nil
}

// TransferSpeed answers the overall download speed.
func (d Downloader) TransferSpeed(ctx context.Context) (int64, error) {
	return d.Client.DownloadSpeed(ctx)
}

// Probe proves the address and the secret, and reads where downloads go.
func (d Downloader) Probe(ctx context.Context) (download.Probe, error) {
	version, err := d.Client.Version(ctx)
	if err != nil {
		return download.Probe{}, err
	}
	probe := download.Probe{Version: "aria2 " + version}
	probe.DownloadFolder, _ = d.Client.Directory(ctx)
	probe.Notes = append(probe.Notes, "aria2 has no categories, and leaves a removed download's files in place.")
	return probe, nil
}

// localErrorCodes are aria2's exit codes for a disk that is full, a file it could not rename, open or create, an I/O error and a directory it could not make.
var localErrorCodes = map[string]bool{"9": true, "14": true, "15": true, "16": true, "17": true, "18": true}
