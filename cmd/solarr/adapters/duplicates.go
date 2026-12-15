package adapters

import (
	"context"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// Duplicates satisfies apiserver.DuplicateReader: the tracks held twice, and which copy the library's target and
// profiles say to keep.
type Duplicates struct {
	Store    library.Duplicates
	Settings *settings.Cache
	// ByName says whether a media type matches duplicates by name.
	ByName func(mediaType string) bool
	// Registry says which copy a media type keeps; a type that does not say keeps none.
	Registry *media.Registry
}

// FingerprintProgress satisfies apiserver.FingerprintProgress.
func (d Duplicates) FingerprintProgress(ctx context.Context, rootFolderIDs []int64) (total, pending int64, err error) {
	return d.Store.FingerprintProgress(ctx, rootFolderIDs)
}

func (d Duplicates) Duplicates(ctx context.Context, categoryID int64, rootFolderIDs []int64, limit int) ([]apiserver.DuplicateGroupRow, error) {
	category, _ := d.Settings.Snapshot().Category(categoryID)
	groups, err := d.Store.Groups(ctx, categoryID, rootFolderIDs, limit, d.ByName(category.MediaType))
	if err != nil {
		return nil, err
	}
	snapshot := d.Settings.Snapshot()
	rows := make([]apiserver.DuplicateGroupRow, len(groups))
	for i, group := range groups {
		row := apiserver.DuplicateGroupRow{Artist: group.Artist, Title: group.Title}
		files := make([]media.KeeperFile, len(group.Copies))
		for j, copy := range group.Copies {
			item := apiserver.DuplicateCopyRow{
				MediaObjectID: copy.MediaObjectID, WorkID: copy.WorkID, Album: copy.Album, SizeBytes: copy.SizeBytes,
				DurationMs: copy.DurationMs, BitrateKbps: copy.BitrateKbps, AudioCodec: copy.AudioCodec, Lossless: copy.Lossless,
			}
			for _, path := range copy.Paths {
				item.Paths = append(item.Paths, apiserver.DuplicatePathRow{RootFolderID: path.RootFolderID, RelPath: path.RelPath})
			}
			row.Copies = append(row.Copies, item)
			files[j] = media.KeeperFile{
				AudioCodec: copy.AudioCodec, Container: copy.Container, Lossless: copy.Lossless, BitrateKbps: copy.BitrateKbps,
				BitDepth: copy.BitDepth, SampleRate: copy.Rate, Path: copy.Paths[0].RelPath,
			}
		}
		row.Keep = -1
		if keeper, ok := media.Capability[media.DuplicateKeeping](d.Registry, media.Key(category.MediaType)); ok {
			row.Keep, row.KeepReason = keeper.ChooseKeeper(snapshot, categoryID, files)
		}
		rows[i] = row
	}
	return rows, nil
}
