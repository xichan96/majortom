package scheduler

import (
	"sync"

	"github.com/robfig/cron/v3"
)

// cronScheduler is a thin wrapper over robfig/cron that tracks its own entries by task id,
// so Reload can remove exactly what it added.
//
// We deliberately do not use cron.WithChain(cron.SkipIfStillRunning(...)): its logger is
// reset on Reload, which makes the skip semantics unreliable (ADR 0004 §6). Overlap is
// prevented by Engine.running instead.
type cronScheduler struct {
	mu      sync.Mutex
	c       *cron.Cron
	entries map[string]cron.EntryID
	started bool
}

func newCronScheduler() *cronScheduler {
	return &cronScheduler{
		c:       cron.New(),
		entries: map[string]cron.EntryID{},
	}
}

// add registers fn under key (the task id), replacing any previous registration.
func (s *cronScheduler) add(key, spec string, fn func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.entries[key]; ok {
		s.c.Remove(old)
		delete(s.entries, key)
	}
	id, err := s.c.AddFunc(spec, fn)
	if err != nil {
		return err
	}
	s.entries[key] = id
	return nil
}

func (s *cronScheduler) start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	s.c.Start()
	s.started = true
}

func (s *cronScheduler) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return
	}
	s.c.Stop()
	s.started = false
}

// clear removes every registered entry, keeping the scheduler running.
func (s *cronScheduler) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.entries {
		s.c.Remove(id)
	}
	s.entries = map[string]cron.EntryID{}
}
