// Package jobs is the durable work queue (Invariant 22, ADR-9).
package jobs

import "time"

// State is where a job sits in the lifecycle of architecture section 7.2.
type State string

// The job states. PENDING_RETRY is distinct from PENDING so a first attempt and
// a retry are distinguishable in the queue without reading the attempt count.
const (
	StatePending      State = "PENDING"
	StatePendingRetry State = "PENDING_RETRY"
	StateLeased       State = "LEASED"
	StateRunning      State = "RUNNING"
	StateSucceeded    State = "SUCCEEDED"
	StateFailed       State = "FAILED"
	StateCancelled    State = "CANCELLED"
)

// Type names a kind of work, as in architecture section 7.1: "db.backup",
// "import.run", "search.group".
type Type string

// Pool is the worker pool a type runs in. Concurrency is per pool, which is how
// a library scan cannot starve an interactive search.
type Pool string

// The pools of architecture section 3.
const (
	PoolSearch   Pool = "search"
	PoolAcquire  Pool = "acquire"
	PoolImport   Pool = "import"
	PoolMetadata Pool = "metadata"
	// PoolScan sweeps library roots; one job per root, so two disks are read at the same time.
	PoolScan Pool = "scan"
	// PoolRescan reads named folders of a library again; apart from PoolScan so a few folders never wait behind a library walk.
	PoolRescan Pool = "rescan"
	// PoolFiles reads and judges files already in the library: the attribute probe, the cutoff checks, tag write-back.
	PoolFiles Pool = "files"
	// PoolTranscode converts files; the lane limits of the transcode settings do the limiting, this is their ceiling.
	PoolTranscode Pool = "transcode"
	// PoolMove moves and links library files; one at a time, so two moves never fight over a path.
	PoolMove Pool = "move"
	// PoolHousekeeping is short bookkeeping: counters, statistics, capacity, cache and retention sweeps.
	PoolHousekeeping Pool = "housekeeping"
	// PoolMaintenance is database maintenance and backups, which hold a database's writer; one at a time.
	PoolMaintenance Pool = "maintenance"
)

// Priority orders work within a pool. Higher runs first.
type Priority int

// Priorities. These order the job queue, and are separate from the write
// queue's priorities in internal/db/store, which order database transactions.
const (
	PriorityLow         Priority = 10
	PriorityNormal      Priority = 50
	PriorityInteractive Priority = 100
)

// Job is one unit of durable work.
type Job struct {
	ID   int64
	Type Type
	Pool Pool
	// ActionKey deduplicates: at most one active job may carry a given key
	// (Invariant 16). Empty means this work is not deduplicated.
	ActionKey string
	Priority  Priority
	Payload   []byte
	State     State
	// Mutating decides whether this runs in observe mode. The dry-run gate is
	// enforced at the executor and nowhere else (ADR-20, Invariant 31).
	Mutating    bool
	Attempts    int
	MaxAttempts int
	// Reclaims counts reaped leases, which give their attempt back (MaxReclaims bounds them).
	Reclaims int
	// RunAfter is the earliest time this may be claimed: backoff, or a delay.
	RunAfter       time.Time
	LeaseOwner     string
	LeaseExpiresAt time.Time
	CorrelationID  string
	UserID         int64
	// CategoryID scopes the job for per-category visibility (ADR-27). Zero
	// means system work that belongs to no one category.
	CategoryID int64
	LastError  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// Progress is where a running handler reports work done; never stored, nil outside a run.
	Progress *Progress
}

// Definition declares how a job type behaves.
type Definition struct {
	Type Type
	// Name is what the status bar calls a running job ("Enriching metadata"); empty shows the type.
	Name string
	Pool Pool
	// Mutating must be true for anything that changes the library, the filesystem or a download
	// client.
	Mutating bool
	// MaxAttempts caps retries. Zero takes the default.
	MaxAttempts int
	// Task is the schedule entry (Task.Key) this job's run time is shown under in Settings > Scheduler; empty shows the job under its own name.
	Task string
	// Continues says the job yields and queues its own remainder, which makes it periodic work that must sit under a schedule entry (Task).
	Continues bool
}

// Request is what a caller submits.
type Request struct {
	Type      Type
	ActionKey string
	Priority  Priority
	Payload   []byte
	// RunAfter delays the first attempt. Zero means immediately.
	RunAfter time.Time
	// MinGap, set by an event-driven caller, keeps the job from starting earlier than this after the last job of its
	// type finished in this process, so a burst of events costs one heavy sweep, not one per event.
	MinGap time.Duration
	// Repeat runs the job once more when it is asked for while the same one runs: that run may already have passed what
	// this request is about. Without it such a request is dropped as a duplicate.
	Repeat        bool
	CorrelationID string
	UserID        int64
	CategoryID    int64
}

// Attempt is one recorded run, so a job that failed four times can be explained
// rather than just counted.
type Attempt struct {
	ID         int64
	JobID      int64
	Attempt    int
	LeaseOwner string
	StartedAt  time.Time
	FinishedAt time.Time
	Outcome    string
	Error      string
}
