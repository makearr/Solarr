package workcatalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/media"
)

// WorkNumbering implements apiserver.WorkNumbering through the work's media type.
type WorkNumbering struct {
	Works    WorkPlaces
	Registry *media.Registry
	Renames  WorkRenames
}

// WorkPlaces is what a renumbering asks of a work. Satisfied by library.Works.
type WorkPlaces interface {
	MediaTypeOf(ctx context.Context, workID int64) (string, error)
	CategoriesOfWork(ctx context.Context, workID int64) ([]int64, error)
}

// WorkRenames is the one rename engine, for one work of a library. Satisfied by storage.Rename.
type WorkRenames interface {
	PreviewAs(ctx context.Context, categoryID, workID int64, naming media.Renaming) ([]apiserver.RootRename, error)
	StartLibraryRename(ctx context.Context, categoryID, workID int64, preview bool) ([]apiserver.RootRename, error)
}

func (a WorkNumbering) renumbering(ctx context.Context, workID int64) (media.Renumbering, error) {
	mediaType, err := a.Works.MediaTypeOf(ctx, workID)
	if err != nil {
		return nil, err
	}
	renumbering, ok := media.Capability[media.Renumbering](a.Registry, media.Key(mediaType))
	if !ok {
		return nil, apiserver.ErrNoNumbering
	}
	return renumbering, nil
}

// Choices implements apiserver.WorkNumbering.
func (a WorkNumbering) Choices(ctx context.Context, workID int64) ([]apiserver.MediaChoice, string, error) {
	renumbering, err := a.renumbering(ctx, workID)
	if err != nil {
		return nil, "", err
	}
	choices, current, err := renumbering.NumberingChoices(ctx, workID)
	if err != nil {
		return nil, "", noNumbering(err)
	}
	if len(choices) < 2 {
		return nil, "", apiserver.ErrNoNumbering
	}
	views := make([]apiserver.MediaChoice, len(choices))
	for i, choice := range choices {
		views[i] = apiserver.MediaChoice{Key: choice.Key, Label: choice.Label}
	}
	return views, current, nil
}

// Renumber implements apiserver.WorkNumbering: the order and, unless the files are to stay, their names in one step.
func (a WorkNumbering) Renumber(ctx context.Context, workID int64, request apiserver.RenumberRequest) (apiserver.Renumbered, error) {
	renumbering, err := a.renumbering(ctx, workID)
	if err != nil {
		return apiserver.Renumbered{}, err
	}
	categories, err := a.Works.CategoriesOfWork(ctx, workID)
	if err != nil {
		return apiserver.Renumbered{}, err
	}
	var plan media.NumberingPlan
	var done apiserver.Renumbered
	if request.Preview {
		// Named before anything moves, from the same plan the change would follow.
		naming, failed := renumbering.NamingAfter(ctx, workID, request.Basis)
		if failed != nil {
			return apiserver.Renumbered{}, noNumbering(failed)
		}
		if plan, err = renumbering.PlanNumbering(ctx, workID, request.Basis); err != nil {
			return apiserver.Renumbered{}, noNumbering(err)
		}
		done, err = renameAll(categories, func(categoryID int64) ([]apiserver.RootRename, error) {
			return a.Renames.PreviewAs(ctx, categoryID, workID, naming)
		})
	} else {
		if plan, err = renumbering.ApplyNumbering(ctx, workID, request.Basis); err != nil {
			return apiserver.Renumbered{}, noNumbering(err)
		}
		if !request.KeepFiles {
			done, err = renameAll(categories, func(categoryID int64) ([]apiserver.RootRename, error) {
				return a.Renames.StartLibraryRename(ctx, categoryID, workID, false)
			})
		}
	}
	if err != nil {
		return apiserver.Renumbered{}, fmt.Errorf("renames of work %d: %w", workID, err)
	}
	done.Plan = gen.NumberingPlan{
		Moves: moveViews(plan.Moves), SetAside: moveViews(plan.SetAside), Unmatched: moveViews(plan.Unmatched), Doubtful: moveViews(plan.Doubtful),
		Blocked: moveViews(plan.Blocked), Unchanged: plan.Unchanged, New: plan.New,
	}
	return done, nil
}

// renameAll renames in every library of a work; one that never renames is noted and the others still are.
func renameAll(categories []int64, rename func(categoryID int64) ([]apiserver.RootRename, error)) (apiserver.Renumbered, error) {
	var done apiserver.Renumbered
	for _, categoryID := range categories {
		roots, err := rename(categoryID)
		switch {
		case errors.Is(err, apiserver.ErrRenameOff):
			done.RenameOff = true
		case err != nil:
			return apiserver.Renumbered{}, err
		}
		done.Renames = append(done.Renames, roots...)
	}
	return done, nil
}

// noNumbering turns the media type's answers into the API's.
func noNumbering(err error) error {
	switch {
	case errors.Is(err, media.ErrNotWired), errors.Is(err, media.ErrNoNumbering):
		return fmt.Errorf("%w: %w", apiserver.ErrNoNumbering, err)
	case errors.Is(err, media.ErrNumberingBlocked):
		return fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	case errors.Is(err, media.ErrUnknownNumbering):
		return fmt.Errorf("%w: %w", apiserver.ErrInvalidChoice, err)
	default:
		return err
	}
}

func moveViews(moves []media.NumberingMove) []gen.NumberingMove {
	views := make([]gen.NumberingMove, len(moves))
	for i, move := range moves {
		views[i] = gen.NumberingMove{Title: move.Title, From: move.From, HasFile: move.HasFile}
		if move.To != "" {
			to := move.To
			views[i].To = &to
		}
	}
	return views
}
