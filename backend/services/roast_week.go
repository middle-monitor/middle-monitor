package services

import (
	"sort"
	"time"
)

// RoastSample is one result of the check that watched a site for a week.
type RoastSample struct {
	At        time.Time
	Failed    bool
	LatencyMs float64
}

// RoastWeek is what a week of checks saw, as the re-roast tells it.
type RoastWeek struct {
	Samples            int     `json:"samples"`
	Failures           int     `json:"failures"`
	UptimePct          float64 `json:"uptime_pct"`
	Incidents          int     `json:"incidents"`
	LongestIncidentMin int     `json:"longest_incident_min"`
	AvgMs              int64   `json:"avg_ms"`
	P95Ms              int64   `json:"p95_ms"`
	MaxMs              int64   `json:"max_ms"`
}

// SummarizeRoastWeek turns samples (any order) into the week's figures.
// An incident is a run of consecutive failed samples.
func SummarizeRoastWeek(samples []RoastSample, interval time.Duration) RoastWeek {
	sort.Slice(samples, func(i, j int) bool { return samples[i].At.Before(samples[j].At) })
	w := RoastWeek{Samples: len(samples)}
	if len(samples) == 0 {
		return w
	}
	var latencies []float64
	var sum float64
	run := 0
	for _, s := range samples {
		if s.Failed {
			w.Failures++
			if run == 0 {
				w.Incidents++
			}
			run++
			if minutes := int(time.Duration(run) * interval / time.Minute); minutes > w.LongestIncidentMin {
				w.LongestIncidentMin = minutes
			}
			continue
		}
		run = 0
		latencies = append(latencies, s.LatencyMs)
		sum += s.LatencyMs
	}
	w.UptimePct = float64(len(samples)-w.Failures) * 100 / float64(len(samples))
	if len(latencies) > 0 {
		sort.Float64s(latencies)
		w.AvgMs = int64(sum / float64(len(latencies)))
		w.P95Ms = int64(latencies[(len(latencies)*95-1)/100])
		w.MaxMs = int64(latencies[len(latencies)-1])
	}
	return w
}

// ScoreRoastWeek grades a week: uptime 60, p95 latency 25, incidents 15.
func ScoreRoastWeek(w RoastWeek) (int, []RoastScorePart) {
	parts := []RoastScorePart{
		{Key: "uptime", Max: 60, Points: uptimePoints(w)},
		{Key: "p95_latency", Max: 25, Points: p95Points(w)},
		{Key: "incidents", Max: 15, Points: incidentPoints(w)},
	}
	return sumParts(parts), parts
}

func uptimePoints(w RoastWeek) int {
	switch {
	case w.Samples == 0:
		return 0
	case w.UptimePct >= 100:
		return 60
	case w.UptimePct >= 99.9:
		return 55
	case w.UptimePct >= 99.5:
		return 45
	case w.UptimePct >= 99:
		return 35
	case w.UptimePct >= 98:
		return 20
	}
	return 0
}

func p95Points(w RoastWeek) int {
	switch {
	case w.Samples == w.Failures:
		return 0
	case w.P95Ms < 300:
		return 25
	case w.P95Ms < 800:
		return 18
	case w.P95Ms < 1500:
		return 10
	}
	return 0
}

func incidentPoints(w RoastWeek) int {
	switch {
	case w.Samples == 0:
		return 0
	case w.Incidents == 0:
		return 15
	case w.Incidents == 1:
		return 10
	case w.Incidents <= 3:
		return 5
	}
	return 0
}
