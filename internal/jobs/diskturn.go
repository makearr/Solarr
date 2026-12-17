package jobs

import (
	"github.com/makearr/Solarr/internal/platform/iogate"
)

// DiskGate lets a job that reads or writes a disk wait for its turn on it.
type DiskGate interface {
	// TurnsFor is what the job's code uses, through iogate.OnDisk, to take one batch's turn.
	TurnsFor(job Job) iogate.Turns
}
