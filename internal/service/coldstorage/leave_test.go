package coldstorage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// Every guard keeps the file on its own, and only a file that passed all of them is recorded and recycled.
func TestLeave(t *testing.T) {
	now := func() time.Time { return time.Unix(1_000_000, 0) }
	file := library.ColdFile{MediaObjectID: 1, Size: 10, QuickHash: "q"}
	type world struct {
		uses         []ColdUse
		copy         PeerCopy
		found        bool
		apart        ColdBusy
		ours, theirs Digest
		recycle      error
	}
	good := func() world {
		return world{uses: []ColdUse{{Names: 1}, {Names: 1}}, copy: PeerCopy{Root: 2, MediaObject: 3, Size: 10, QuickHash: "q"}, found: true,
			ours: Digest{10, "sum"}, theirs: Digest{10, "sum"}}
	}
	for name, one := range map[string]struct {
		change func(*world)
		kept   ColdBusy
		did    string
	}{
		"all well":            {func(*world) {}, "", "record recycle "},
		"in use":              {func(w *world) { w.uses[0].Converting = true }, ColdConverting, ""},
		"used while read":     {func(w *world) { w.uses[1].Playing = true }, ColdPlaying, ""},
		"no copy":             {func(w *world) { w.found = false }, KeptNoCopy, ""},
		"another size":        {func(w *world) { w.copy.Size = 9 }, KeptNoCopy, ""},
		"another file":        {func(w *world) { w.copy.QuickHash = "x" }, KeptNoCopy, ""},
		"shared folder":       {func(w *world) { w.apart = KeptShared }, KeptShared, ""},
		"not proven apart":    {func(w *world) { w.apart = KeptOffline }, KeptOffline, ""},
		"their copy is wrong": {func(w *world) { w.theirs.Sum = "other" }, KeptDiffers, ""},
		"ours changed":        {func(w *world) { w.ours, w.theirs = Digest{11, "sum"}, Digest{11, "sum"} }, KeptDiffers, ""},
		"nothing was read":    {func(w *world) { w.ours, w.theirs = Digest{Size: 10}, Digest{Size: 10} }, KeptDiffers, ""},
		"recycling fails":     {func(w *world) { w.recycle = errors.New("no") }, "", "record recycle undo "},
	} {
		w := good()
		one.change(&w)
		did, asked := "", 0
		step := func(name string, err error) func(context.Context) error {
			return func(context.Context) error { did += name + " "; return err }
		}
		kept, err := Leave(t.Context(), file, Steps{
			Online: func() bool { return true },
			Use:    func(context.Context) (ColdUse, error) { asked++; return w.uses[asked-1], nil },
			Copy:   func(context.Context) (PeerCopy, bool, error) { return w.copy, w.found, nil },
			Apart:  func(context.Context, PeerCopy) (ColdBusy, error) { return w.apart, nil },
			Ours:   func(context.Context) (Digest, error) { return w.ours, nil },
			Theirs: func(context.Context, int64) (Digest, error) { return w.theirs, nil },
			Record: step("record", nil), Recycle: step("recycle", w.recycle), Undo: step("undo", nil),
		}, now)
		if kept != one.kept || did != one.did || (err != nil) != (w.recycle != nil) {
			t.Errorf("%s: kept %q, did %q, %v", name, kept, strings.TrimSpace(did), err)
		}
	}
}
