package web

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

const submissionMemory = time.Hour

// submissions remembers the forms already saved, so a second click on
// „Zapisz” (or a resent form) shows the saved record instead of a copy.
type submissions struct {
	mu   sync.Mutex
	done map[string]submission
}

type submission struct {
	id int
	at time.Time
}

func (s *submissions) lookup(token string) (int, bool) {
	if token == "" {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	done, ok := s.done[token]
	if !ok || time.Since(done.at) > submissionMemory {
		return 0, false
	}

	return done.id, true
}

func (s *submissions) remember(token string, id int) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.done == nil {
		s.done = make(map[string]submission)
	}
	for key, done := range s.done {
		if time.Since(done.at) > submissionMemory {
			delete(s.done, key)
		}
	}
	s.done[token] = submission{id: id, at: time.Now()}
}

func newFormToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)

	return hex.EncodeToString(b)
}
