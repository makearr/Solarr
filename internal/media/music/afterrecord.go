package music

import (
	"cmp"
	"context"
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
