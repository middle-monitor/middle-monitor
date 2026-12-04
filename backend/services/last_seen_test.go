package services

import (
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// The dashboard calls the api on every page: writing on each request would cost
// a users UPDATE per call, while a return visit an hour later must still show.
func TestTouchLastSeenWritesAtMostOncePerHour(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-32-chars-minimum!!")
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()
	svc := NewAuthService(db)
	const userID = 987654
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

	mock.ExpectExec(`UPDATE users SET last_seen_at = NOW\(\) WHERE id = \$1`).WithArgs(userID).WillReturnResult(sqlmock.NewResult(0, 1))
	svc.TouchLastSeen(userID, start)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("first visit not recorded: %v", err)
	}

	// Armed before the 59-minute call: it must stay unconsumed until the hour is up.
	mock.ExpectExec(`UPDATE users SET last_seen_at`).WithArgs(userID).WillReturnResult(sqlmock.NewResult(0, 1))
	svc.TouchLastSeen(userID, start.Add(59*time.Minute))
	if mock.ExpectationsWereMet() == nil {
		t.Fatal("a request within the hour wrote last_seen_at again")
	}
	svc.TouchLastSeen(userID, start.Add(61*time.Minute))
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("return visit after an hour not recorded: %v", err)
	}
}
