package library

import (
	"context"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

var BuildMatchQueryForTest = buildMatchQuery

type WorkPartsForTest struct{ listed workParts }

func (w *WorkPartsForTest) Of(ctx context.Context, queries *librarydb.Queries, workID int64) ([]librarydb.WorkPart, error) {
	return w.listed.of(ctx, queries, workID)
}
