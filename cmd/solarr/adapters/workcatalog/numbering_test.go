package workcatalog

import (
	"context"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
)

type renumbered struct {
	tv.Module
	applied *int
}

func (r renumbered) PlanNumbering(context.Context, int64, string) (media.NumberingPlan, error) {
	return media.NumberingPlan{Unchanged: 1}, nil
}

func (r renumbered) ApplyNumbering(context.Context, int64, string) (media.NumberingPlan, error) {
	*r.applied++
	return media.NumberingPlan{Unchanged: 1}, nil
}

func (r renumbered) NamingAfter(context.Context, int64, string) (media.Renaming, error) {
	return nil, nil
}

type twoLibraries struct{}

func (twoLibraries) MediaTypeOf(context.Context, int64) (string, error) { return tv.MediaType, nil }
func (twoLibraries) CategoriesOfWork(context.Context, int64) ([]int64, error) {
	return []int64{1, 2}, nil
}

// renames records what was asked; library 2 never renames.
type renames struct{ asked []string }

func (r *renames) answer(kind string, categoryID int64) ([]apiserver.RootRename, error) {
	r.asked = append(r.asked, kind)
	if categoryID == 2 {
		return nil, apiserver.ErrRenameOff
	}
	return []apiserver.RootRename{{RootFolderID: categoryID}}, nil
}

func (r *renames) PreviewAs(_ context.Context, categoryID, _ int64, _ media.Renaming) ([]apiserver.RootRename, error) {
	return r.answer("preview", categoryID)
}

func (r *renames) StartLibraryRename(_ context.Context, categoryID, _ int64, preview bool) ([]apiserver.RootRename, error) {
	if preview {
		return r.answer("preview of the stored names", categoryID)
	}
	return r.answer("start", categoryID)
}

func TestRenumber_RenamesInTheSameStepUnlessTheFilesAreKept(t *testing.T) {
	for name, want := range map[string]struct {
		request apiserver.RenumberRequest
		asked   []string
		applied int
		off     bool
		roots   int
	}{
		"preview":    {apiserver.RenumberRequest{Basis: "b", Preview: true}, []string{"preview", "preview"}, 0, true, 1},
		"apply":      {apiserver.RenumberRequest{Basis: "b"}, []string{"start", "start"}, 1, true, 1},
		"keep files": {apiserver.RenumberRequest{Basis: "b", KeepFiles: true}, nil, 1, false, 0},
	} {
		applied, asked := 0, &renames{}
		registry, err := media.NewRegistry(renumbered{applied: &applied})
		if err != nil {
			t.Fatal(err)
		}
		done, err := WorkNumbering{Works: twoLibraries{}, Registry: registry, Renames: asked}.Renumber(t.Context(), 5, want.request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(asked.asked, want.asked) || applied != want.applied || done.RenameOff != want.off || len(done.Renames) != want.roots || done.Plan.Unchanged != 1 {
			t.Errorf("%s: asked %v applied %d off %v roots %d", name, asked.asked, applied, done.RenameOff, len(done.Renames))
		}
	}
}
