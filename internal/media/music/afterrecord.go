package music

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/media/works"
)

// afterRecord is music's own work once the scan recorded a round: each album's wanted item with its files aligned to its
// tracklist (section 19.6), and an unverified album credited to its artist (D6).
func (c Consumer) afterRecord(ctx context.Context, recorded works.Recorded) error {
	byWork := map[int64][]works.RecordedFile{}
	var order []int64
	for _, file := range recorded.Files {
		if file.WorkID != 0 && file.Match.Work != nil && IsVideoFile(file.Observed.File.RelPath) {
			if err := c.afterVideo(ctx, recorded.CategoryID, file); err != nil {
				return fmt.Errorf("music: %w", err)
			}
			continue
		}
		if file.WorkID == 0 || file.Match.Claim == nil {
			continue
		}
		if byWork[file.WorkID] == nil {
			order = append(order, file.WorkID)
		}
		byWork[file.WorkID] = append(byWork[file.WorkID], file)
	}
	for _, workID := range order {
		files := bestCopiesFirst(byWork[workID])
		candidates := make([]TrackFile, len(files))
		for i, file := range files {
			candidates[i] = trackFileOf(file.MediaObjectID, file.Observed.File.RelPath, *file.Match.Claim)
		}
		if err := DiscoverWanted(ctx, c.desired, c.categories, c.clock, c.defaultProfileID, recorded.CategoryID, workID, candidates); err != nil {
			return err
		}
		if err := c.creditUnverified(ctx, workID, files[0]); err != nil {
			return err
		}
	}
	return nil
}

// creditUnverified credits an unverified album to the artist its tags or folder name (D6).
func (c Consumer) creditUnverified(ctx context.Context, workID int64, file works.RecordedFile) error {
	if c.people == nil || !file.Unverified || file.Match.Work.Lead == "" {
		return nil
	}
	personID, err := c.people.ResolveFolderArtist(ctx, c.clock.Now(), ProviderLocalArtist, file.Match.Work.Lead)
	if err != nil {
		return err
	}
	return c.people.AddLeadCredit(ctx, workID, personID, CreditRoleArtist)
}

// bestCopiesFirst puts the better copy of a track before its other copies, as their identification did: alignment gives
// a track the first file that fits it.
func bestCopiesFirst(files []works.RecordedFile) []works.RecordedFile {
	stem := func(file works.RecordedFile) string {
		relPath := file.Observed.File.RelPath
		return strings.ToLower(strings.TrimSuffix(relPath, path.Ext(relPath)))
	}
	first := map[string]int{}
	for i, file := range files {
		if _, seen := first[stem(file)]; !seen {
			first[stem(file)] = i
		}
	}
	sorted := slices.Clone(files)
	slices.SortStableFunc(sorted, func(a, b works.RecordedFile) int {
		return cmp.Or(cmp.Compare(first[stem(a)], first[stem(b)]), betterCopy(a.Observed, b.Observed))
	})
	return sorted
}

// afterVideo completes a recorded video: a library that does not want videos keeps it unwanted, its item takes the file,
// a music video joins the album of its track, and its artist is credited.
func (c Consumer) afterVideo(ctx context.Context, categoryID int64, file works.RecordedFile) error {
	read, _ := c.matcher.videoReads.Take(file.Match.Work.External)
	wantsVideos := false
	if c.categories != nil {
		category, found := c.categories.Category(categoryID)
		wantsVideos = found && category.MusicVideos
	}
	if !wantsVideos {
		if err := c.unmonitorWork(ctx, file.WorkID); err != nil {
			return err
		}
	}
	now := c.clock.Now()
	if err := attachVideoFile(ctx, c.desired, c.categories, c.defaultProfileID, c.videoProfile(), categoryID, file.WorkID, file.MediaObjectID, now.Unix()); err != nil {
		return err
	}
	if err := linkVideoAlbum(ctx, c.identity, now, file.WorkID, read.Identity); err != nil {
		return err
	}
	if read.Artist == "" || c.people == nil {
		return nil
	}
	personID, err := c.people.ResolveFolderArtist(ctx, now, ProviderLocalArtist, read.Artist)
	if err != nil {
		return err
	}
	return c.people.AddLeadCredit(ctx, file.WorkID, personID, CreditRoleArtist)
}
