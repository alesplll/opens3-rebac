package sigv4

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// Sessions keeps one short-lived signing key per verified account in this
// Gateway process. Rotation and revocation do not affect in-flight requests.
type Sessions struct {
	mu     sync.Mutex
	byID   map[string]Session
	byUser map[string]string
}

type Session struct {
	Key
	ExpiresAt int64 `json:"expires_at"`
}

func NewSessions() *Sessions {
	return &Sessions{byID: make(map[string]Session), byUser: make(map[string]string)}
}

func randomHex() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Sessions) Issue(user string, expiresAt int64, now time.Time) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if expiresAt <= now.Unix() {
		return Session{}, false
	}
	const maxAccounts = 4096
	if len(s.byID) >= maxAccounts {
		for id, session := range s.byID {
			if session.ExpiresAt <= now.Unix() {
				delete(s.byUser, session.User)
				delete(s.byID, id)
			}
		}
		if len(s.byID) >= maxAccounts && s.byUser[user] == "" {
			return Session{}, false
		}
	}
	session := Session{Key: Key{ID: "tmp-" + randomHex()[:32], Secret: randomHex(), User: user}, ExpiresAt: expiresAt}
	delete(s.byID, s.byUser[user])
	s.byID[session.ID] = session
	s.byUser[user] = session.ID
	return session, true
}

func (s *Sessions) Revoke(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, s.byUser[user])
	delete(s.byUser, user)
}

func (s *Sessions) Authenticate(r *http.Request, fixed Keys, now time.Time) (Key, string) {
	return authenticate(r, now, func(id string) (Key, bool) {
		if key, ok := fixed[id]; ok {
			return key, true
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		session, ok := s.byID[id]
		if ok && session.ExpiresAt <= now.Unix() {
			delete(s.byID, id)
			delete(s.byUser, session.User)
			return Key{}, false
		}
		return session.Key, ok
	})
}
