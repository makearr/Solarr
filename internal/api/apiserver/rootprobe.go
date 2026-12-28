package apiserver

import (
	"sync"
	"time"
)

// rootProbeWait is how long a page waits for the write tests: a folder that answers later shows its last known state.
const rootProbeWait = 300 * time.Millisecond

// rootProbes runs the write tests of the root folders, at most one at a time per folder, and remembers the outcomes. A
// test is a create and a remove, which on a share busy with reads takes many seconds.
type rootProbes struct {
	mu      sync.Mutex
	running map[string]chan struct{}
	known   map[string]error
}

// ask starts the test of every path not under test yet and answers what is known of each once all are done or the wait
// is over; a path never tested is absent.
func (p *rootProbes) ask(paths []string, test func(path string) error, wait <-chan time.Time) map[string]error {
	started := make([]chan struct{}, len(paths))
	p.mu.Lock()
	if p.running == nil {
		p.running, p.known = map[string]chan struct{}{}, map[string]error{}
	}
	for index, path := range paths {
		if running, found := p.running[path]; found {
			started[index] = running
			continue
		}
		done := make(chan struct{})
		started[index], p.running[path] = done, done
		go func() {
			outcome := test(path)
			p.mu.Lock()
			p.known[path] = outcome
			delete(p.running, path)
			p.mu.Unlock()
			close(done)
		}()
	}
	p.mu.Unlock()

	for _, done := range started {
		select {
		case <-done:
			continue
		case <-wait:
		}
		break
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	answers := make(map[string]error, len(paths))
	for _, path := range paths {
		if outcome, found := p.known[path]; found {
			answers[path] = outcome
		}
	}
	return answers
}
