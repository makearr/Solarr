package scan

// Always is the Sweeps of a process with a single sweep, whatever the category.
type Always Sweep

// SweepFor implements Sweeps.
func (a Always) SweepFor(int64) (Sweep, bool) { return Sweep(a), true }
