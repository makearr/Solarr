package music

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parse"
	"github.com/makearr/Solarr/internal/media/works"
)

// Providers of an unverified album's identity (D6): its own tags or folder, never a metadata source.
// An album with only these ids is unverified.
const (
	ProviderLocalAlbum  = "local:album"
	ProviderLocalArtist = "local:artist"
)

// unverifiedConfidence is below every threshold: a local identity is a name, not a match.
const unverifiedConfidence = 0.1

// folderNames reads a unit's own folder as a release name: the folder itself, not its parent, and not
// "." when the imported folder is the album.
func folderNames(sourceRoot, directory string) (artist, album string) {
	folder := path.Base(path.Join(sourceRoot, directory))
	parsed := parse.Parse(folder).Identity
	album = parsed.Album
	if strings.TrimSpace(album) == "" {
		album = folder
	}
	return parsed.Artist, album
}

// localAlbumKey is one unverified album per source folder (D17): two folders with the same sloppy
// tags stay two albums until identified; the same folder imported again is the same album.
func localAlbumKey(sourceRoot, directory, album string) string {
	return strings.ToLower(path.Join(sourceRoot, directory)) + "|" + strings.ToLower(album)
}

// IdentifyUnverified moves an unverified album's placed files onto the album chosen for them (D6's merge);
// the files stay put and a rename preview brings their paths in line.
func (c Committer) IdentifyUnverified(
	ctx context.Context, fromWorkID int64, best model.Identification, categoryID int64,
) (Placed, error) {
	if best.ExternalID == nil {
		return Placed{}, fmt.Errorf("music: identify unverified work %d: %w", fromWorkID, errNoExternalID)
	}
	promoted, err := works.Ensure{Identity: c.identity, Clock: c.clock}.Promote(ctx, fromWorkID, *best.ExternalID)
	if err != nil {
		return Placed{}, fmt.Errorf("music: identify unverified work %d: %w", fromWorkID, err)
	}
	target := promoted.WorkResolution
	if err := DiscoverWanted(ctx, c.desired, c.categories, c.clock, c.defaultProfileID, categoryID, target.WorkID, nil); err != nil {
		return Placed{}, fmt.Errorf("music: identify unverified work %d: %w", fromWorkID, err)
	}
	return Placed{
		WorkID: target.WorkID, WorkCreated: target.WorkCreated, EditionID: target.EditionID,
		EditionCreated: target.EditionCreated, MediaObjectIDs: promoted.MediaObjectIDs, RootFolderID: promoted.RootFolderID,
	}, nil
}
