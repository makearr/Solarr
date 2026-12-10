package adult

import "sync"

// Seeds hands the scenes a catalog walk read to the adds that follow it, so adding a catalog of thousands asks no
// provider again. A nil Seeds keeps nothing.
type Seeds struct {
	mu     sync.Mutex
	scenes map[string]Scene
}

// NewSeeds is an empty set.
func NewSeeds() *Seeds { return &Seeds{scenes: map[string]Scene{}} }

func seedKey(provider, id string) string { return provider + ":" + id }

// reset drops what an earlier walk left: a walk's scenes serve only the adds that follow it.
func (s *Seeds) reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scenes = map[string]Scene{}
}

func (s *Seeds) put(provider, id string, scene Scene) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scenes[seedKey(provider, id)] = scene
}

func (s *Seeds) get(provider, id string) (*Scene, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	scene, ok := s.scenes[seedKey(provider, id)]
	return &scene, ok
}
