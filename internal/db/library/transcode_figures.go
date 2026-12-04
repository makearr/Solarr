package library

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// TranscodeFigure is what the finished conversions of one library and engine came to in a time range.
type TranscodeFigure struct {
	CategoryID                                       int64
	Engine                                           string
	Files, OriginalBytes, ResultBytes, EncodeSeconds int64
}

// Figures answers the finished conversions between two instants (unix seconds, the end excluded), per library and engine.
func (t TranscodeItems) Figures(ctx context.Context, from, to int64) ([]TranscodeFigure, error) {
	rows, err := librarydb.New(t.store.Read()).ListTranscodeFigures(ctx, librarydb.ListTranscodeFiguresParams{
		FromAt: sql.NullInt64{Int64: from, Valid: true}, ToAt: sql.NullInt64{Int64: to, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("library: transcode figures: %w", err)
	}
	out := make([]TranscodeFigure, len(rows))
	for i, row := range rows {
		out[i] = TranscodeFigure{CategoryID: row.CategoryID, Engine: row.Engine, Files: row.Files, OriginalBytes: row.OriginalBytes, ResultBytes: row.ResultBytes, EncodeSeconds: row.EncodeSeconds}
	}
	return out, nil
}
