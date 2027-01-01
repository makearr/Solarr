package importjob

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
)

// A source file that cannot move to the recycle bin stays and does not stop the rest (API-2 step 3).
func TestRecycleSourceFiles_KeepsWhatCannotMoveAndSendsTheRest(t *testing.T) {
	var recycled []string
	job := &Job{logger: slog.New(slog.DiscardHandler), recycleArchive: func(_ context.Context, _ *int64, _, file string) error {
		if file == "/dl/sub/Other.zip" {
			return errors.New("read-only")
		}
		recycled = append(recycled, file)
		return nil
	}}
	files := []string{"/dl/sub/Album.part01.rar", "/dl/sub/Other.zip", "/dl/sub/Album.part02.rar"}
	job.recycleSourceFiles(t.Context(), "/dl", nil, files, "archives")
	slices.Sort(recycled)
	if want := []string{"/dl/sub/Album.part01.rar", "/dl/sub/Album.part02.rar"}; !slices.Equal(recycled, want) {
		t.Errorf("recycled = %v, want %v", recycled, want)
	}
}
