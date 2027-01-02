package moverjob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/moving/mover"
)

// place is one name on one root.
type place struct {
	root int64
	rel  string
}

// order is which of a job's files stand where others are to go: renumbered files take each other's names.
type order struct {
	items map[int64]library.Item
	// holders are the unfinished items still at the name they leave.
	holders map[place]int64
	// claimed are the names some item of the job moves a file to.
	claimed map[place]bool
	// stuck are the names an item that failed to move still holds.
	stuck map[place]bool
}

func (j *Job) orderOf(ctx context.Context, jobID int64) (*order, error) {
	items, err := j.moveJobs.ListItems(ctx, jobID)
	if err != nil {
		return nil, fmt.Errorf("moverjob: list items of job %d: %w", jobID, err)
	}
	o := &order{items: make(map[int64]library.Item, len(items)), holders: map[place]int64{}, claimed: map[place]bool{}, stuck: map[place]bool{}}
	for _, item := range items {
		o.items[item.MediaObjectID] = item
		o.claimed[place{item.DestRootID, item.DestRelPath}] = true
		if item.State == library.MoveItemFailed && !item.KeepSource {
			o.stuck[source(item)] = true
		}
		if item.KeepSource || item.SourceRelPath == "" || item.State == library.MoveItemDone || item.State == library.MoveItemFailed {
			continue
		}
		o.holders[source(item)] = item.MediaObjectID
	}
	return o, nil
}

func source(item library.Item) place { return place{item.SourceRootID, item.SourceRelPath} }

func (o *order) release(item library.Item) {
	if o.holders[source(item)] == item.MediaObjectID {
		delete(o.holders, source(item))
	}
}

// ahead is item and every item that has to move before it: each stands at the new name of the one before. cycle
// is the tail of them that wait for each other, nil when the last one's name is free.
func (o *order) ahead(item library.Item) (chain, cycle []library.Item) {
	chain = []library.Item{item}
	at := map[int64]int{item.MediaObjectID: 0}
	for {
		last := chain[len(chain)-1]
		holder, held := o.holders[place{last.DestRootID, last.DestRelPath}]
		if !held || holder == last.MediaObjectID {
			return chain, nil
		}
		if start, again := at[holder]; again {
			return chain[:start], chain[start:]
		}
		at[holder] = len(chain)
		chain = append(chain, o.items[holder])
	}
}

// opened is a cycle in the order it can move once its first file is out of the way, that file last. The choice is
// the same on every run, so a resumed job finishes the file it had set aside.
func opened(cycle []library.Item) []library.Item {
	first := 0
	for index, item := range cycle {
		if item.MediaObjectID < cycle[first].MediaObjectID {
			first = index
		}
	}
	turned := slices.Concat(cycle[first:], cycle[:first])
	slices.Reverse(turned)
	return turned
}

// parkedName is the name a file waits under, in its own folder, while the file at its new name moves out.
func parkedName(rel string, jobID int64) string {
	extension := path.Ext(rel)
	return fmt.Sprintf("%s.solarr-swap-%d%s", strings.TrimSuffix(rel, extension), jobID, extension)
}

// parked says whether the library records the item's file under its waiting name.
func (j *Job) parked(ctx context.Context, item library.Item) (bool, error) {
	paths, err := j.physical.PathsForObject(ctx, item.MediaObjectID)
	if err != nil {
		return false, fmt.Errorf("paths for media object %d: %w", item.MediaObjectID, err)
	}
	for _, candidate := range paths {
		if candidate.RootFolderID == item.SourceRootID && candidate.RelPath == parkedName(item.SourceRelPath, item.MoveJobID) {
			return true, nil
		}
	}
	return false, nil
}

// shift renames one file of a root, doing nothing when an earlier run already did.
func (j *Job) shift(rootBase, from, to string) error {
	fromAbs, err := mover.RootRelativePath(j.fsys, rootBase, from)
	if err != nil {
		return err
	}
	toAbs, err := mover.RootRelativePath(j.fsys, rootBase, to)
	if err != nil {
		return err
	}
	if _, err := j.fsys.Lstat(toAbs); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := j.fsys.Rename(fromAbs, toAbs); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("rename %q to %q: %w", fromAbs, toAbs, err)
	}
	return nil
}

// park sets the item's file and its companions aside; the library follows last, so a recorded waiting name means all moved.
func (j *Job) park(ctx context.Context, item library.Item) error {
	if parked, err := j.parked(ctx, item); err != nil || parked {
		return err
	}
	root, ok := j.roots.RootFolder(item.SourceRootID)
	if !ok {
		return fmt.Errorf("source root %d has no known path", item.SourceRootID)
	}
	companions, err := j.moveJobs.Companions(ctx, item.MoveJobID, item.MediaObjectID)
	if err != nil {
		return err
	}
	for _, companion := range companions {
		if err := j.shift(root.Path, companion.SourceRelPath, parkedName(companion.SourceRelPath, item.MoveJobID)); err != nil {
			return err
		}
	}
	name := parkedName(item.SourceRelPath, item.MoveJobID)
	if err := j.shift(root.Path, item.SourceRelPath, name); err != nil {
		return err
	}
	return j.physical.Relocate(ctx, item.SourceRootID, item.SourceRelPath, item.SourceRootID, name)
}

// unpark gives a file that could not move its own name back, and says where it stays when that name is taken.
func (j *Job) unpark(ctx context.Context, item library.Item) error {
	parked, err := j.parked(ctx, item)
	if err != nil || !parked {
		return err
	}
	root, ok := j.roots.RootFolder(item.SourceRootID)
	if !ok {
		return fmt.Errorf("source root %d has no known path", item.SourceRootID)
	}
	name := parkedName(item.SourceRelPath, item.MoveJobID)
	original, err := mover.RootRelativePath(j.fsys, root.Path, item.SourceRelPath)
	if err != nil {
		return err
	}
	if _, err := j.fsys.Lstat(original); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("its old name is taken, the file is at %q", name)
	}
	if err := j.shift(root.Path, name, item.SourceRelPath); err != nil {
		return err
	}
	companions, err := j.moveJobs.Companions(ctx, item.MoveJobID, item.MediaObjectID)
	if err != nil {
		return err
	}
	for _, companion := range companions {
		if err := j.shift(root.Path, parkedName(companion.SourceRelPath, item.MoveJobID), companion.SourceRelPath); err != nil {
			return err
		}
	}
	return j.physical.Relocate(ctx, item.SourceRootID, name, item.SourceRootID, item.SourceRelPath)
}
