package music

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// localVideoKey is one unverified video work per file: the same file seen again is the same work.
func localVideoKey(sourceRoot, relPath string) string {
	return strings.ToLower(path.Join(sourceRoot, strings.TrimSuffix(relPath, path.Ext(relPath))))
}

// videoLink is the work a video belongs to: what MusicBrainz named it when it did, else the one named by its file (D6 for video).
func videoLink(claim VideoClaim, identity *VideoIdentity, localKey string, rootFolderID, mediaObjectID int64) library.WorkLink {
	link := library.WorkLink{
		Provider: ProviderLocalVideo, ExternalID: localKey, Confidence: unverifiedConfidence,
		Work: library.WorkIdentity{
			MediaType: "music", CanonicalTitle: claim.Title, SortTitle: library.SortTitle(claim.Title), Subtype: claim.Subtype,
		},
		RootFolderID: rootFolderID, MediaObjectID: mediaObjectID,
	}
	if identity != nil {
		link.Provider, link.ExternalID, link.Confidence = identity.Provider, identity.ExternalID, identity.Confidence
		link.Work.CanonicalTitle, link.Work.SortTitle = identity.Title, library.SortTitle(identity.Title)
	}
	return link
}

// VideoAlbumID is the id a music video holds for its album: the release group then the recording, since a provider id belongs to one work and an album holds several videos.
func VideoAlbumID(releaseGroupMBID, recordingMBID string) string {
	return releaseGroupMBID + "/" + recordingMBID
}

// linkVideoAlbum ties a music video to the release group of its track; a concert is already keyed by its live album.
func linkVideoAlbum(ctx context.Context, identity library.Identity, at time.Time, workID int64, named *VideoIdentity) error {
	if named == nil || named.Provider != ProviderVideoRecording || named.ReleaseGroupMBID == "" {
		return nil
	}
	return identity.LinkExternalIDIfFree(ctx, at, workID, ProviderVideoAlbum, VideoAlbumID(named.ReleaseGroupMBID, named.ExternalID), named.Confidence)
}

// attachVideoFile fills the library's item of a video work with the file that arrived, which completes it. A library
// with no item for the work gets an unmonitored one, as an unverified album does (D17), so the artist belongs to the library.
func attachVideoFile(ctx context.Context, desired *library.Desired, categories Categories, defaultProfileID, videoProfileID, categoryID, workID, mediaObjectID, at int64) error {
	if desired == nil || categories == nil || categoryID == 0 {
		return nil
	}
	category, found := categories.Category(categoryID)
	if !found {
		return nil
	}
	ensured, err := desired.EnsureAlbumItem(ctx, library.AlbumRequest{WorkID: workID, CategoryID: categoryID, ProfileID: libraryProfile(category, defaultProfileID), RequiredWithoutParts: 1})
	if err != nil {
		return fmt.Errorf("item of video work %d: %w", workID, err)
	}
	if err := judgeAsVideo(ctx, desired, ensured.ID, videoProfileID); err != nil {
		return err
	}
	items, err := desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return fmt.Errorf("items of video work %d: %w", workID, err)
	}
	for _, item := range items {
		if item.CategoryID != categoryID {
			continue
		}
		if err := desired.RecordAlignment(ctx, item.ID, workID, []library.AlignedFile{{MediaObjectID: mediaObjectID}}, at); err != nil {
			return fmt.Errorf("attach video file to item %d: %w", item.ID, err)
		}
	}
	return nil
}

// judgeAsVideo gives a video's item the video profile unless a person chose one: the library's own judge sound.
func judgeAsVideo(ctx context.Context, desired *library.Desired, itemID, videoProfileID int64) error {
	if videoProfileID == 0 {
		return nil
	}
	chosen, _, err := desired.Overrides(ctx, itemID)
	if err != nil || chosen != 0 {
		return err
	}
	if err := desired.SetProfileOverride(ctx, itemID, &videoProfileID); err != nil {
		return fmt.Errorf("music: video profile: %w", err)
	}
	return nil
}

// unmonitorWork keeps a video nobody wanted unwanted.
func (c Consumer) unmonitorWork(ctx context.Context, workID int64) error {
	if c.desired == nil {
		return nil
	}
	items, err := c.desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := c.desired.SetItemMonitored(ctx, item.ID, false); err != nil {
			return err
		}
	}
	return nil
}
