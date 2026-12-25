package jobs

import (
	"slices"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// rateWindow is how far back a running job's rate is measured: the status bar's ETA is the rate
// over the last one to five minutes (2026-09-29).
const rateWindow = 5 * time.Minute

// rateMinimum is how much history a rate needs before an ETA is worth showing.
const rateMinimum = 20 * time.Second

// sampleEvery bounds the samples one job keeps: at most one per interval within rateWindow.
const sampleEvery = 5 * time.Second

type progressSample struct {
	at   time.Time
	done int64
}

// Progress is one running job's count of work done, for the status bar. A nil Progress ignores
// every call, so a handler reports without checking whether anyone listens.
type Progress struct {
	mu      sync.Mutex
	clock   clock.Clock
	done    int64
	total   int64
	samples []progressSample
	started time.Time
	// lastBeat is the last sign of life, and waiting is how many callers wait for a disk turn (not hanging).
	lastBeat time.Time
	waiting  int
	// moved says the job advanced without counting units (a scan passing unchanged folders).
	moved bool
	// subject names the one thing the job works on now (a file name); empty when the job has no single subject.
	subject string
}

// SetSubject names what the job is working on now, for the running list.
func (p *Progress) SetSubject(subject string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subject = subject
}

// MarkAdvance says the job moved forward in a way its count does not show.
func (p *Progress) MarkAdvance() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.moved = true
	p.lastBeat = p.clock.Now()
}

// advanced says the run did something: counted work or a marked advance. A job without progress tracking is assumed to have.
func (p *Progress) advanced() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done > 0 || p.moved
}

// Beat records a sign of life without counting any work.
func (p *Progress) Beat() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastBeat = p.clock.Now()
}

// Waiting says the job is queued for something, which is not hanging.
func (p *Progress) Waiting(waiting bool) { p.setWaiting(waiting) }

// Counts are done and total as they stand.
func (p *Progress) Counts() (done, total int64) {
	if p == nil {
		return 0, 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.done, p.total
}

// NewProgress is a count of work nobody lists, for work done for another machine.
func NewProgress(cl clock.Clock) *Progress { return &Progress{clock: cl, started: cl.Now()} }

func (p *Progress) setWaiting(waiting bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if waiting {
		p.waiting++
		return
	}
	p.waiting--
	p.lastBeat = p.clock.Now()
}

// quiet is how long the job has shown no sign of life, whether it is waiting for a disk turn, and the mean time it
// spent per unit of work done (0 when none is done).
func (p *Progress) quiet(now time.Time) (idle time.Duration, waiting bool, perUnit time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	last := p.lastBeat
	if last.IsZero() {
		last = p.started
	}
	if p.done > 0 {
		perUnit = now.Sub(p.started) / time.Duration(p.done)
	}
	return now.Sub(last), p.waiting > 0, perUnit
}

// Set records done of total; a total of 0 means unknown.
func (p *Progress) Set(done, total int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done, p.total = done, total
	p.lastBeat = p.clock.Now()
	p.sample()
}

// Add counts n more done.
func (p *Progress) Add(n int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done += n
	p.lastBeat = p.clock.Now()
	p.sample()
}

// SetTotal records how much there is, once it is known.
func (p *Progress) SetTotal(total int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.total = total
	p.lastBeat = p.clock.Now()
}

// sample keeps one point per sampleEvery, dropping those older than rateWindow; the lock is held.
func (p *Progress) sample() {
	now := p.clock.Now()
	if n := len(p.samples); n > 0 && now.Sub(p.samples[n-1].at) < sampleEvery {
		p.samples[n-1].done = p.done
		return
	}
	p.samples = append(p.samples, progressSample{at: now, done: p.done})
	cut := 0
	for cut < len(p.samples)-1 && now.Sub(p.samples[cut].at) > rateWindow {
		cut++
	}
	p.samples = p.samples[cut:]
}

// RunningJob is one job being worked on now, as the status bar shows it.
type RunningJob struct {
	JobID      int64
	Type       Type
	CategoryID int64
	StartedAt  time.Time
	Done       int64
	// Total is 0 when the job does not know how much there is.
	Total int64
	// Subject is the one thing the job works on now; empty when none.
	Subject string
	// PerMinute is the rate over the last rateWindow, 0 until there is rateMinimum of history.
	PerMinute float64
	// Remaining is the time left at that rate, 0 when unknown.
	Remaining time.Duration
	// Name is set for an operation, and UserID is who started it; only an operation can be stopped.
	Name      string
	UserID    int64
	Stoppable bool
}

type runningEntry struct {
	job      Job
	started  time.Time
	progress *Progress
	// name and operation are set for an Operation, which has no job definition to be named by.
	name      string
	operation *Operation
}

// Running is every job the executor is working on now, with its progress (2026-09-29).
type Running struct {
	mu    sync.Mutex
	clock clock.Clock
	jobs  map[int64]runningEntry
	// operations is the last id handed to an Operation, counting down.
	operations int64
}

// NewRunning builds an empty registry.
func NewRunning(cl clock.Clock) *Running {
	return &Running{clock: cl, jobs: map[int64]runningEntry{}}
}

// Start lists job as running and answers where it reports progress; nil-safe.
func (r *Running) Start(job Job) *Progress {
	if r == nil {
		return nil
	}
	progress := &Progress{clock: r.clock, started: r.clock.Now()}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs[job.ID] = runningEntry{job: job, started: r.clock.Now(), progress: progress}
	return progress
}

// progressOf is where a running job reports; nil when it is not listed.
func (r *Running) progressOf(jobID int64) *Progress {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.jobs[jobID].progress
}

// Finish takes a job off the list.
func (r *Running) Finish(jobID int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.jobs, jobID)
}

// Snapshot answers the running jobs, longest running first.
func (r *Running) Snapshot() []RunningJob {
	r.mu.Lock()
	entries := make([]runningEntry, 0, len(r.jobs))
	for _, entry := range r.jobs {
		entries = append(entries, entry)
	}
	r.mu.Unlock()

	now := r.clock.Now()
	running := make([]RunningJob, len(entries))
	for i, entry := range entries {
		running[i] = entry.progress.view(now)
		running[i].JobID, running[i].Type, running[i].StartedAt = entry.job.ID, entry.job.Type, entry.started
		running[i].CategoryID = entry.job.CategoryID
		running[i].Name, running[i].UserID, running[i].Stoppable = entry.name, entry.job.UserID, entry.operation != nil
	}
	slices.SortFunc(running, func(a, b RunningJob) int {
		if c := a.StartedAt.Compare(b.StartedAt); c != 0 {
			return c
		}
		return int(a.JobID - b.JobID)
	})
	return running
}

// view is the progress at now: the rate from the oldest sample still in the window.
func (p *Progress) view(now time.Time) RunningJob {
	p.mu.Lock()
	defer p.mu.Unlock()
	view := RunningJob{Done: p.done, Total: p.total, Subject: p.subject}
	if len(p.samples) == 0 {
		return view
	}
	oldest := p.samples[len(p.samples)-1]
	for _, sample := range p.samples {
		if now.Sub(sample.at) <= rateWindow {
			oldest = sample
			break
		}
	}
	elapsed := now.Sub(oldest.at)
	if elapsed < rateMinimum || p.done <= oldest.done {
		return view
	}
	view.PerMinute = float64(p.done-oldest.done) / elapsed.Minutes()
	if p.total > p.done {
		view.Remaining = time.Duration(float64(p.total-p.done) / view.PerMinute * float64(time.Minute))
	}
	return view
}
