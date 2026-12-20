package works

import (
	"sync"

	"github.com/makearr/Solarr/internal/identify/model"
)

// PendingAdds is what a type's IDENTIFY read of a work it named by provider id and the library does not hold yet, kept for
// its ENSURE (a hint, the other ids, a listing that saves a fetch). A nil PendingAdds keeps nothing: ENSURE then has only the id.
type PendingAdds[T any] struct {
	mu    sync.Mutex
	kept  map[string]T
	limit int
}

// pendingLimit bounds what a scan that never ensures what it named keeps.
const pendingLimit = 4096

// NewPendingAdds builds an empty store.
func NewPendingAdds[T any]() *PendingAdds[T] { return &PendingAdds[T]{limit: pendingLimit} }

func pendingKey(external model.ExternalID) string {
	return external.Provider + "|" + external.ExternalID
}

// Keep remembers what was read of external.
func (p *PendingAdds[T]) Keep(external model.ExternalID, read T) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.kept == nil || len(p.kept) >= p.limit {
		p.kept = map[string]T{}
	}
	p.kept[pendingKey(external)] = read
}

// Take answers what was kept of external and forgets it.
func (p *PendingAdds[T]) Take(external model.ExternalID) (T, bool) {
	var none T
	if p == nil {
		return none, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	read, found := p.kept[pendingKey(external)]
	delete(p.kept, pendingKey(external))
	return read, found
}
