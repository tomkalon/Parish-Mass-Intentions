package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sync"
	"time"
)

const submissionMemory = time.Hour

type submissions struct {
	mu   sync.Mutex
	done map[string]submission
}

type submission struct {
	id   int
	form [sha256.Size]byte
	at   time.Time
}

// lookup finds what the same form saved a moment ago. The same token with other
// data is a new entry: the browser reopened a form that was already sent.
func (s *submissions) lookup(token string, form url.Values) (int, bool) {
	if token == "" {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	done, ok := s.done[token]
	if !ok || time.Since(done.at) > submissionMemory || done.form != formSum(form) {
		return 0, false
	}

	return done.id, true
}

func (s *submissions) remember(token string, form url.Values, id int) {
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
	s.done[token] = submission{id: id, form: formSum(form), at: time.Now()}
}

func formSum(form url.Values) [sha256.Size]byte {
	return sha256.Sum256([]byte(form.Encode()))
}

func newFormToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)

	return hex.EncodeToString(b)
}
