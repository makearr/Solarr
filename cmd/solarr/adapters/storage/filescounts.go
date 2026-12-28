package storage

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
)

// FilesCounts answers the Manage > Files tab figures from the counters, summed over libraries; none is a live count.
type FilesCounts struct {
	Counters library.Counters
	Records  library.CategoryCounters
}

// RecordDuplicates renews one category's duplicate figure after a scan, so it does not wait for the sweep.
func (f FilesCounts) RecordDuplicates(ctx context.Context, categoryID int64, groups int) error {
	_, err := f.Records.Record(ctx, categoryID, map[string]int64{library.MetricFilesDuplicates: int64(min(groups, library.DuplicateCountLimit))})
	return err
}

func (f FilesCounts) FilesCounts(ctx context.Context, categoryIDs []int64) (apiserver.FilesCountFigures, error) {
	var figures apiserver.FilesCountFigures
	targets := []struct {
		metric string
		into   **int64
	}{
		{library.MetricFilesUnidentified, &figures.Unidentified}, {library.MetricFilesDuplicates, &figures.Duplicates},
		{library.MetricFilesDefective, &figures.Defective}, {library.MetricFilesBelongsElsewhere, &figures.BelongsElsewhere},
	}
	for _, id := range categoryIDs {
		values, err := f.Counters.Counters(ctx, fmt.Sprintf("category:%d", id))
		if err != nil {
			return figures, err
		}
		for _, target := range targets {
			if value, counted := values[target.metric]; counted {
				if *target.into == nil {
					*target.into = new(int64)
				}
				**target.into += value
			}
		}
	}
	return figures, nil
}
