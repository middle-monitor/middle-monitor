package services

import (
	"log/slog"
	"sync"
	"time"
)

// An open dashboard sends requests all day: one write per hour is enough to see
// who comes back.
const lastSeenEvery = time.Hour

var lastSeenWritten = struct {
	sync.Mutex
	at map[int64]time.Time
}{at: map[int64]time.Time{}}

// TouchLastSeen records that a user used the dashboard, at most once per hour.
func (s *AuthService) TouchLastSeen(userID int64, now time.Time) {
	lastSeenWritten.Lock()
	if prev, ok := lastSeenWritten.at[userID]; ok && now.Sub(prev) < lastSeenEvery {
		lastSeenWritten.Unlock()
		return
	}
	lastSeenWritten.at[userID] = now
	lastSeenWritten.Unlock()

	if _, err := s.db.Exec(`UPDATE users SET last_seen_at = NOW() WHERE id = $1`, userID); err != nil {
		slog.Warn("update last_seen_at failed", "error", err)
	}
}
