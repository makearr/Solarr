package works

import (
	"context"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/acquiring/cutoff"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/identify/score"
)

// Item states the cutoff check and the search move an item between.
const (
	StateUpgradable = "UPGRADABLE"
	StateComplete   = "COMPLETE"
	StatePartial    = "PARTIAL"
)

// File is one file of a wanted item as the cutoff check judges it. A file holding several parts (a double episode) is
// listed once for each.
type File struct {
	MediaObjectID int64
	// Ref is the part the file holds; empty for a work without parts.
	Ref       string
	AddedAt   int64
	Measured  bool
	Monitored bool
	Facts     score.Facts
}

// Cutoff settles the parts a download brought a second file for (the strictly better measured file stays, a tie keeps
// the owned one), then marks the item UPGRADABLE or COMPLETE by what its files are. Page and Files are the media type's.
type Cutoff struct {
	Desired library.Desired
	// Page is the next monitored items of the type after afterID, at most limit.
	Page func(ctx context.Context, afterID, limit int64) ([]library.CutoffItem, error)
	// Files are the item's files with what is known of them.
	Files func(ctx context.Context, itemID int64) ([]File, error)
	// Recycle moves a file to the recycle bin; replaced is true for an owned file an upgrade superseded, false for a
	// download that measured no better. Nil leaves every file in place.
	Recycle func(ctx context.Context, mediaObjectID, categoryID, keeperID int64, replaced bool) error
	// HandOver runs before an owned file is recycled as replaced, so what sits beside it (subtitles) can follow the file that replaces it.
	HandOver func(ctx context.Context, fromMediaObjectID, toMediaObjectID int64) error
	// Versions says a part's files are versions of it (a film's cuts, a book's formats): two held on purpose are no
	// contest, and one at the cutoff completes the item. Otherwise every file must reach it, as every episode must.
	Versions bool
	// Uncontested says a part's files are never weighed against each other: an audiobook's chapters are one set.
	Uncontested bool
	// NeverUpgrades marks an item complete once it has its files: a set of chapters is replaced by hand.
	NeverUpgrades bool
	// Lacks says a complete item of a type that never upgrades by quality still wants another file: an audiobook read
	// by other than the wanted narrator. Nil never does.
	Lacks func(ctx context.Context, item library.CutoffItem) (bool, error)
	// Quality is the library with the target and cutoff these items are judged by; nil is the library's own.
	Quality func(snapshot *settings.Snapshot, category settings.Category) settings.Category
}

// CutoffPage implements cutoff.Check: a page of the type's items, or every item of the one work workID names.
func (c Cutoff) CutoffPage(ctx context.Context, workID, afterID, limit int64) ([]library.CutoffItem, error) {
	if workID == 0 {
		return c.Page(ctx, afterID, limit)
	}
	return c.Desired.CutoffItemsOfWork(ctx, workID, afterID)
}

// CheckCutoff implements cutoff.Check: a second file is settled whatever the item's state; an item with gaps is not
// marked.
func (c Cutoff) CheckCutoff(ctx context.Context, snapshot *settings.Snapshot, item library.CutoffItem) (cutoff.Outcome, error) {
	var files []File
	haveFiles := false
	if c.settles() {
		var err error
		if files, err = c.Files(ctx, item.ID); err != nil {
			return cutoff.Outcome{}, err
		}
		haveFiles = true
	}
	settled, err := c.settle(ctx, snapshot, item, files)
	if err != nil {
		return cutoff.Outcome{}, err
	}
	if settled > 0 {
		haveFiles = false // the recycled files must not be judged
	}
	if item.State == StatePartial {
		return cutoff.Outcome{Replaced: settled}, nil
	}
	category, found := snapshot.Category(item.CategoryID)
	if !found {
		return cutoff.Outcome{Replaced: settled}, nil
	}
	category = c.judgedBy(snapshot, category)
	state, decided, tally, err := c.stateFor(ctx, snapshot, category, item, files, haveFiles)
	if err != nil {
		return cutoff.Outcome{}, err
	}
	return cutoff.Outcome{Replaced: settled, State: state, Decided: decided, Judged: tally.Judged, BelowCutoff: tally.BelowCutoff,
		BelowTarget: tally.BelowTarget, Worst: tally.Worst}, nil
}

// StateUnder is the state the item would have if its library were the given category, writing nothing; decided is
// false for an item with gaps or unmeasured files.
func (c Cutoff) StateUnder(ctx context.Context, snapshot *settings.Snapshot, category settings.Category, item library.CutoffItem) (string, bool, error) {
	if item.State == StatePartial {
		return "", false, nil
	}
	state, decided, _, err := c.stateFor(ctx, snapshot, c.judgedBy(snapshot, category), item, nil, false)
	return state, decided, err
}

// judgedBy is the library with the quality its items are judged by.
func (c Cutoff) judgedBy(snapshot *settings.Snapshot, category settings.Category) settings.Category {
	if c.Quality == nil {
		return category
	}
	return c.Quality(snapshot, category)
}

// settles says a second file of a part is weighed against the first and the loser recycled.
func (c Cutoff) settles() bool { return c.Recycle != nil && !c.Uncontested }

// settle keeps, per part a download brought a second file for, the strictly better measured file and recycles the
// rest; answers how many were recycled.
func (c Cutoff) settle(ctx context.Context, snapshot *settings.Snapshot, item library.CutoffItem, files []File) (int, error) {
	if !c.settles() {
		return 0, nil
	}
	byPart := map[string][]File{}
	var order []string
	covers := map[int64]int{}
	for _, file := range files {
		if byPart[file.Ref] == nil {
			order = append(order, file.Ref)
		}
		byPart[file.Ref] = append(byPart[file.Ref], file)
		covers[file.MediaObjectID]++
	}
	contested := false
	for _, part := range byPart {
		contested = contested || len(part) > 1
	}
	if !contested {
		return 0, nil
	}
	downloaded, err := c.Desired.DownloadedFiles(ctx, item.WorkID)
	if err != nil {
		return 0, err
	}
	contest, err := judge.ContestFor(ctx, c.Desired, snapshot, item.ID, item.CategoryID)
	if errors.Is(err, judge.ErrNoQualityProfile) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// A file holding several parts goes only once it lost every part it holds: beaten on one, it is still another's only file.
	lost := map[int64]int{}
	type beaten struct{ file, keeper File }
	var losers []beaten
	for _, ref := range order {
		part := byPart[ref]
		if len(part) < 2 || !anyBrought(part, downloaded) || !allMeasured(part) {
			continue
		}
		held := 0
		keeper := part[0]
		for _, file := range part {
			if file.MediaObjectID < keeper.MediaObjectID {
				keeper = file // every file arrived by an import: a tie keeps the one placed first
			}
		}
		for _, file := range part {
			if !downloaded[file.MediaObjectID] {
				if held == 0 {
					keeper = file
				}
				held++
			}
		}
		for _, file := range part {
			if contest.Beats(file.Facts, keeper.Facts) {
				keeper = file
			}
		}
		for _, file := range part {
			// Two or more held versions are kept on purpose: a download contests only other downloads then.
			if file.MediaObjectID == keeper.MediaObjectID || (c.Versions && held > 1 && !downloaded[file.MediaObjectID]) {
				continue
			}
			lost[file.MediaObjectID]++
			if lost[file.MediaObjectID] == covers[file.MediaObjectID] {
				losers = append(losers, beaten{file: file, keeper: keeper})
			}
		}
	}
	recycled := 0
	for _, loser := range losers {
		replaced := !downloaded[loser.file.MediaObjectID]
		arrived, incumbent := loser.file, loser.keeper
		if replaced {
			arrived, incumbent = loser.keeper, loser.file
		}
		settled := contest.Settled(item.ID, arrived.MediaObjectID, incumbent.MediaObjectID, arrived.Facts, incumbent.Facts, replaced)
		if err := c.Desired.RecordImportDecision(ctx, settled); err != nil {
			return recycled, err
		}
		if replaced && c.HandOver != nil {
			if err := c.HandOver(ctx, loser.file.MediaObjectID, loser.keeper.MediaObjectID); err != nil {
				return recycled, err
			}
		}
		if err := c.Recycle(ctx, loser.file.MediaObjectID, item.CategoryID, loser.keeper.MediaObjectID, replaced); err != nil {
			return recycled, err
		}
		recycled++
	}
	return recycled, nil
}

func anyBrought(files []File, downloaded map[int64]bool) bool {
	for _, file := range files {
		if downloaded[file.MediaObjectID] {
			return true
		}
	}
	return false
}

func allMeasured(files []File) bool {
	for _, file := range files {
		if !file.Measured {
			return false
		}
	}
	return true
}

// stateFor judges the item's monitored files; decided is false while any file is unmeasured or there is none. The
// tally is empty unless every monitored file was judged.
func (c Cutoff) stateFor(
	ctx context.Context, snapshot *settings.Snapshot, category settings.Category, item library.CutoffItem,
	files []File, haveFiles bool,
) (string, bool, cutoff.Tally, error) {
	if c.NeverUpgrades {
		if c.Lacks != nil {
			lacks, err := c.Lacks(ctx, item)
			if err != nil {
				return "", false, cutoff.Tally{}, fmt.Errorf("cutoff check item %d: %w", item.ID, err)
			}
			if lacks {
				return StateUpgradable, true, cutoff.Tally{}, nil
			}
		}
		return StateComplete, true, cutoff.Tally{}, nil
	}
	if !haveFiles {
		var err error
		if files, err = c.Files(ctx, item.ID); err != nil {
			return "", false, cutoff.Tally{}, fmt.Errorf("cutoff check item %d: %w", item.ID, err)
		}
	}
	if !category.QualityUpgrades {
		// Counted for the statistics page; the item stays complete because the library never upgrades.
		return StateComplete, true, c.tally(snapshot, category, item, files), nil
	}
	if len(files) == 0 || !allMeasured(files) {
		return "", false, cutoff.Tally{}, nil
	}
	judgedAny, unmet := false, false
	var tally cutoff.Tally
	for _, file := range files {
		if !file.Monitored {
			continue
		}
		judgement, judged := quality.Judge(snapshot, category, file.Facts)
		switch {
		case !judged:
			return StateComplete, true, cutoff.Tally{}, nil
		case c.Versions && judgement.MeetsCutoff:
			return StateComplete, true, cutoff.Tally{}, nil
		case !c.Versions && !judgement.MeetsCutoff:
			unmet = true
			tally.BelowCutoff++
		}
		judgedAny = true
		tally.Judged++
		countTarget(&tally, item, file, judgement, category)
	}
	switch {
	case c.Versions:
		tally = cutoff.Tally{}
		if judgedAny {
			return StateUpgradable, true, tally, nil
		}
	case unmet:
		return StateUpgradable, true, tally, nil
	}
	return StateComplete, true, tally, nil
}

// tally counts the monitored files the profile can judge and those that miss the cutoff.
func (c Cutoff) tally(snapshot *settings.Snapshot, category settings.Category, item library.CutoffItem, files []File) cutoff.Tally {
	var tally cutoff.Tally
	if c.Versions {
		return tally
	}
	for _, file := range files {
		if !file.Monitored || !file.Measured {
			continue
		}
		if judgement, judged := quality.Judge(snapshot, category, file.Facts); judged {
			tally.Judged++
			if !judgement.MeetsCutoff {
				tally.BelowCutoff++
			}
			countTarget(&tally, item, file, judgement, category)
		}
	}
	return tally
}

// BelowCutoff are the item's files that miss the library's cutoff, by part, the first of each: what an upgrade
// replaces. A file added after newest (Unix seconds), or unmeasured, has not settled and is left alone.
func BelowCutoff(snapshot *settings.Snapshot, categoryID int64, files []File) map[string]File {
	category, found := snapshot.Category(categoryID)
	if !found {
		return nil
	}
	return belowCutoffOf(snapshot, category, files)
}

func belowCutoffOf(snapshot *settings.Snapshot, category settings.Category, files []File) map[string]File {
	if !category.QualityUpgrades {
		return nil
	}
	below := map[string]File{}
	for _, file := range files {
		if !file.Measured {
			continue
		}
		if _, has := below[file.Ref]; has {
			continue
		}
		if judged, ok := quality.Judge(snapshot, category, file.Facts); ok && !judged.MeetsCutoff {
			file.Facts.File.AddedAt = file.AddedAt
			below[file.Ref] = file
		}
	}
	return below
}

// ItemFiles are an item's files as the cutoff check and the upgrade search judge them, by what the probe measured.
func ItemFiles(ctx context.Context, reader library.SeriesReader, itemID int64) ([]File, error) {
	files, err := reader.ItemFiles(ctx, itemID)
	if err != nil {
		return nil, err
	}
	out := make([]File, len(files))
	for index, file := range files {
		out[index] = File{
			MediaObjectID: file.File.MediaObjectID, AddedAt: file.AddedAt, Measured: file.Measured, Monitored: file.Monitored,
			Facts: releasefacts.FromFile(file.File),
		}
	}
	return out, nil
}

// VersionedCutoff is the cutoff check of a type whose files are versions of one item (a film, a scene): two held on
// purpose are no contest and one at the cutoff completes the item.
func VersionedCutoff(mediaType string, desired library.Desired, reader library.SeriesReader,
	recycle func(ctx context.Context, mediaObjectID, categoryID, keeperID int64, replaced bool) error,
) Cutoff {
	return Cutoff{
		Desired: desired, Recycle: recycle, Versions: true,
		Page: func(ctx context.Context, afterID, limit int64) ([]library.CutoffItem, error) {
			return desired.CutoffPageOf(ctx, mediaType, afterID, limit)
		},
		Files: func(ctx context.Context, itemID int64) ([]File, error) { return ItemFiles(ctx, reader, itemID) },
	}
}

// countTarget adds a file that misses the library's target to the tally, with how close it is.
func countTarget(tally *cutoff.Tally, item library.CutoffItem, file File, judgement quality.File, category settings.Category) {
	if category.QualityTarget == nil || judgement.MeetsTarget {
		return
	}
	tally.BelowTarget++
	percent := 0
	if judgement.Target != nil {
		percent = judgement.Target.Percent
	}
	tally.Worst = append(tally.Worst, cutoff.WorstFile{WorkID: item.WorkID, Ref: file.Ref, Percent: percent})
}

// OwnedBelowCutoff is the facts of the whole-item file an upgrade must strictly beat, nil when the item has none below its cutoff.
func OwnedBelowCutoff(snapshot *settings.Snapshot, categoryID int64, files []File) *score.Facts {
	category, found := snapshot.Category(categoryID)
	if !found {
		return nil
	}
	return OwnedBelowCutoffOf(snapshot, category, files)
}

// OwnedBelowCutoffOf is OwnedBelowCutoff for a library whose items of this kind are judged by another quality than its own.
func OwnedBelowCutoffOf(snapshot *settings.Snapshot, category settings.Category, files []File) *score.Facts {
	owned, below := belowCutoffOf(snapshot, category, files)[""]
	if !below {
		return nil
	}
	return &owned.Facts
}

// OwnedOf is Spec.Owned for an item that is one whole file: the facts under part zero.
func OwnedOf(owned *score.Facts) map[int]score.Facts {
	if owned == nil {
		return nil
	}
	return map[int]score.Facts{0: *owned}
}
