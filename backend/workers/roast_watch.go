package workers

import (
	"database/sql"
	"log/slog"
	"time"

	"middle-monitor/backend/services"
)

// roastReportMailer sends one weekly roast email; tests swap it for a recorder.
type roastReportMailer func(toEmail, token string, report *services.Roast) error

// StartRoastWatchWorker sends the weekly roast of each finished 7-day watch, hourly.
func StartRoastWatchWorker(db *sql.DB) {
	if !services.RoastEnabled() {
		return
	}
	go func() {
		for {
			runRoastReports(db, time.Now().UTC(), services.SendRoastReportEmail)
			time.Sleep(time.Hour)
		}
	}()
	slog.Info("roast watch worker started")
}

func runRoastReports(db *sql.DB, now time.Time, send roastReportMailer) {
	due, err := services.ClaimDueRoastWatches(db, now)
	if err != nil {
		slog.Error("roast watch claim failed", "error", err)
		return
	}
	for _, w := range due {
		if err := reportRoastWatch(db, w, send); err != nil {
			slog.Error("roast report failed", "watch_id", w.ID, "error", err)
		}
	}
}

// reportRoastWatch scores the week, stores the weekly roast without its text
// (the api writes it when the link is opened), removes the check and mails the figures.
func reportRoastWatch(db *sql.DB, w services.DueRoastWatch, send roastReportMailer) error {
	var samples []services.RoastSample
	if w.ServiceID.Valid {
		var err error
		if samples, err = services.RoastWatchSamples(db, w.ServiceID.Int64); err != nil {
			return err
		}
	}
	week := services.SummarizeRoastWeek(samples, services.RoastWatchInterval)
	score, parts := services.ScoreRoastWeek(week)
	report := &services.Roast{Kind: services.RoastKindWeek, URL: w.URL, Score: score, Parts: parts, Week: &week}
	if err := services.SaveRoast(db, report); err != nil {
		return err
	}
	if err := services.FinishRoastWatch(db, w, report); err != nil {
		return err
	}
	suppressed, err := services.IsEmailSuppressed(db, w.Email)
	if err != nil {
		return err
	}
	if suppressed {
		return nil
	}
	if err := send(w.Email, w.Token, report); err != nil {
		return err
	}
	slog.Info("roast report sent", "watch_id", w.ID, "score", score, "samples", week.Samples)
	return nil
}
