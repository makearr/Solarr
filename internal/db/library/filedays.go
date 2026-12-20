package library

import (
	"context"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// FileDay is what dates a file: the work it belongs to and the day its earliest part came out ("" for none).
type FileDay struct {
	WorkID  int64
	PartDay string
}

// FileDays answers, for each file that belongs to a work, that work and the day its earliest part came out (an episode's
// air date); a file with no work is left out.
func (p Physical) FileDays(ctx context.Context, mediaObjectIDs []int64) (map[int64]FileDay, error) {
	rows, err := librarydb.New(p.store.Read()).ListFileReleaseDays(ctx, categoryIDsJSON(mediaObjectIDs))
	if err != nil {
		return nil, fmt.Errorf("library: file days: %w", err)
	}
	days := make(map[int64]FileDay, len(rows))
	for _, row := range rows {
		days[row.MediaObjectID] = FileDay{WorkID: row.WorkID, PartDay: row.PartDay}
	}
	return days, nil
}
