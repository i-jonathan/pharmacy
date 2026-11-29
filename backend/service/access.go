package service

import (
	"context"
	"database/sql"
	"errors"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"sync"
	"time"
)

// accessCacheTTL is how long a session's access is used without reading it again. Changes made
// through this server clear it at once (Forget, ForgetAll, EndSession); the expiry only bounds
// changes made elsewhere, straight in the database or by another server process.
const accessCacheTTL = time.Minute

type cachedAccess struct {
	access   types.UserAccess
	loadedAt time.Time
}

// accessService keeps each open session's access in memory. The cache lives in this process, so
// it is only cleared at once while the app runs as one server (docs/deployment.md).
type accessService struct {
	repo repository.PharmacyRepository
	now  func() time.Time

	mu      sync.Mutex
	entries map[int64]cachedAccess // by session id
	// generation moves on every change that clears entries. A read that started before the move
	// may hold access from before the change, so it is returned but not cached.
	generation uint64
}

func NewAccessService(repo repository.PharmacyRepository) AccessService {
	return &accessService{repo: repo, now: time.Now, entries: map[int64]cachedAccess{}}
}

func (s *accessService) StartSession(
	ctx context.Context, userID int, expiresAt time.Time,
) (int64, error) {
	return s.repo.CreateSession(ctx, userID, expiresAt)
}

func (s *accessService) Access(
	ctx context.Context, userID int, sessionID int64,
) (types.UserAccess, bool, error) {
	s.mu.Lock()
	e, ok := s.entries[sessionID]
	if ok && s.now().Sub(e.loadedAt) < accessCacheTTL {
		s.mu.Unlock()
		return e.access, e.access.UserID == userID, nil
	}
	generation := s.generation
	s.mu.Unlock()

	access, err := s.repo.FetchSessionAccess(ctx, sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return types.UserAccess{}, false, nil
	}
	if err != nil {
		return types.UserAccess{}, false, err
	}

	s.mu.Lock()
	if s.generation == generation {
		s.sweep()
		s.entries[sessionID] = cachedAccess{access: access, loadedAt: s.now()}
	}
	s.mu.Unlock()
	return access, access.UserID == userID, nil
}

// sweep drops entries past their minute, so sessions that just ran out (03:00) or were left
// open don't stay in memory for as long as the server runs. Called with mu held, before a write.
func (s *accessService) sweep() {
	now := s.now()
	for id, e := range s.entries {
		if now.Sub(e.loadedAt) >= accessCacheTTL {
			delete(s.entries, id)
		}
	}
}

func (s *accessService) Forget(userID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.entries {
		if e.access.UserID == userID {
			delete(s.entries, id)
		}
	}
	s.generation++
}

func (s *accessService) ForgetAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.entries)
	s.generation++
}

// EndSession signs out one session (one device) on the server.
func (s *accessService) EndSession(ctx context.Context, sessionID int64) error {
	err := s.repo.EndSession(ctx, sessionID)
	s.mu.Lock()
	delete(s.entries, sessionID)
	s.generation++
	s.mu.Unlock()
	return err
}
