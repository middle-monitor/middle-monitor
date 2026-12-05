package services

import (
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Roast kinds: the instant one from the page, the weekly one from the watch.
const (
	RoastKindInstant = "instant"
	RoastKindWeek    = "week"
)

// Roast is a stored roast, readable by anyone holding its public id.
type Roast struct {
	PublicID  string           `json:"id"`
	Kind      string           `json:"kind"`
	URL       string           `json:"url"`
	Score     int              `json:"score"`
	Parts     []RoastScorePart `json:"parts"`
	Facts     *RoastFacts      `json:"facts,omitempty"`
	Week      *RoastWeek       `json:"week,omitempty"`
	Polite    bool             `json:"polite"`
	Text      string           `json:"roast"`
	CreatedAt time.Time        `json:"created_at"`
	id        int64
}

type roastDetails struct {
	Parts []RoastScorePart `json:"parts"`
	Facts *RoastFacts      `json:"facts,omitempty"`
	Week  *RoastWeek       `json:"week,omitempty"`
}

var roastIDEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// newRoastPublicID is short enough for a shared link, long enough not to be guessed.
func newRoastPublicID() (string, error) {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("%w: %w", ErrTokenGenerate, err)
	}
	return roastIDEncoding.EncodeToString(b), nil
}

// SaveRoast stores a roast and gives it its public id.
func SaveRoast(db *sql.DB, r *Roast) error {
	publicID, err := newRoastPublicID()
	if err != nil {
		return err
	}
	details, err := json.Marshal(roastDetails{Parts: r.Parts, Facts: r.Facts, Week: r.Week})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	err = db.QueryRow(`
		INSERT INTO roasts (public_id, kind, url, score, details, polite, roast_text)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id, created_at`,
		publicID, r.Kind, r.URL, r.Score, details, r.Polite, r.Text).Scan(&r.id, &r.CreatedAt)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	r.PublicID = publicID
	return nil
}

const roastColumns = `id, public_id, kind, url, score, details, polite, roast_text, created_at`

func scanRoast(row interface{ Scan(...any) error }) (*Roast, error) {
	var r Roast
	var details []byte
	err := row.Scan(&r.id, &r.PublicID, &r.Kind, &r.URL, &r.Score, &details, &r.Polite, &r.Text, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrRoastNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	var d roastDetails
	if err := json.Unmarshal(details, &d); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	r.Parts, r.Facts, r.Week = d.Parts, d.Facts, d.Week
	return &r, nil
}

// GetRoast reads a roast by its public id.
func GetRoast(db *sql.DB, publicID string) (*Roast, error) {
	if strings.TrimSpace(publicID) == "" {
		return nil, ErrRoastNotFound
	}
	return scanRoast(db.QueryRow(`SELECT `+roastColumns+` FROM roasts WHERE public_id = $1`, publicID))
}

// RecentRoast returns the latest instant roast of url in that tone made after since, if any.
func RecentRoast(db *sql.DB, url string, polite bool, since time.Time) (*Roast, error) {
	return scanRoast(db.QueryRow(`
		SELECT `+roastColumns+` FROM roasts
		 WHERE url = $1 AND polite = $2 AND kind = $3 AND created_at > $4
		 ORDER BY created_at DESC LIMIT 1`, url, polite, RoastKindInstant, since))
}

// SetRoastText fills a roast written later (the weekly one); the first writer wins.
func SetRoastText(db *sql.DB, publicID, text string) (string, error) {
	if _, err := db.Exec(`UPDATE roasts SET roast_text = $2 WHERE public_id = $1 AND roast_text = ''`, publicID, text); err != nil {
		return "", fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	var stored string
	if err := db.QueryRow(`SELECT roast_text FROM roasts WHERE public_id = $1`, publicID).Scan(&stored); err != nil {
		return "", fmt.Errorf("%w: %w", ErrRoastStore, err)
	}
	return stored, nil
}
