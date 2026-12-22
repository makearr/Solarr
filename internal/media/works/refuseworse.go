package works

import (
	"context"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// RefuseWorse judges a file about to be placed as another of a work that already has files, before anything is placed:
// nil when the work has no measured file, the arrival beats one of them or no profile judges; else the rejection that
// says it does not strictly win. It reads every type's owned files the same way the cutoff check does.
func RefuseWorse(
	ctx context.Context, deps ImportDeps, categoryID, workID int64, measured mediatool.Measured, arrivedName, releaseTitle string,
) (*model.Rejection, error) {
	if deps.Snapshot == nil {
		return nil, nil
	}
	items, err := deps.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil {
		return nil, err
	}
	var itemID int64
	for _, item := range items {
		if item.CategoryID == categoryID {
			itemID = item.ID
		}
	}
	if itemID == 0 {
		return nil, nil
	}
	owned, err := ItemFiles(ctx, deps.Reader, itemID)
	if err != nil {
		return nil, err
	}
	arrived := releasefacts.Arrived(measured, arrivedName, releaseTitle)
	var refusal *model.Rejection
	for _, file := range owned {
		if !file.Measured {
			continue
		}
		rejection, err := judge.RefuseWorse(ctx, deps.Desired, deps.Snapshot(), itemID, categoryID, file.MediaObjectID, arrived, file.Facts)
		if err != nil {
			return nil, err
		}
		if rejection == nil {
			return nil, nil
		}
		refusal = rejection
	}
	return refusal, nil
}
