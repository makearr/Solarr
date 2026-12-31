package coldstorage

import (
	"context"
	"errors"
	"path"

	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// Why the other side's copy is not proven to be a second file.
const (
	KeptUnwritable ColdBusy = "not_writable"
	KeptOffline    ColdBusy = "peer_offline"
	KeptNoAnswer   ColdBusy = "no_answer"
	KeptUnchecked  ColdBusy = "unchecked"
)

// Apart is what telling two folders from one takes: a proof written beside our file and the peer asked to look beside its own.
type Apart struct {
	Prover   pathmatch.Prover
	MayWrite bool
	Look     func(context.Context, pathmatch.Proof) (bool, error)
}

// Check answers nothing only where the peer, asked now, does not see what was just written beside file: its copy then
// lies in another folder, whatever the paths say. Anything short of that keeps the file, with why and the cause.
func (a Apart) Check(ctx context.Context, file string) (ColdBusy, error) {
	if !a.MayWrite {
		return KeptUnwritable, nil
	}
	folder := path.Dir(file)
	proof, err := a.Prover.Write(folder)
	if err != nil {
		return KeptUnwritable, err
	}
	defer a.Prover.Remove(folder, proof)
	seen, err := a.Look(ctx, proof)
	switch {
	case errors.Is(err, instancelink.ErrOffline):
		return KeptOffline, err
	case errors.Is(err, instancelink.ErrNoFile):
		return KeptNoAnswer, err
	case err != nil:
		return KeptUnchecked, err
	case seen:
		return KeptShared, nil
	}
	return "", nil
}
