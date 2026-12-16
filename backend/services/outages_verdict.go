package services

import (
	"math"
	"time"
)

// Measured state of a tracked service.
const (
	MeasuredUp      = "up"
	MeasuredOutage  = "outage"
	MeasuredUnknown = "unknown"
)

const (
	// Consecutive samples that start or end an outage: one failed sample is a blip.
	outageRunLength = 3
	// Two failing controls out of three mean our own network is at fault.
	outageControlsDownMin = 2
	// That many targets failing in the same minute may be us or a shared
	// provider: nothing is published, the burst is kept for a second site.
	outageCorrelatedRatio = 0.30
	outageCorrelatedMin   = 5
)

// OutageSample is one check result, newest first in a target's history.
type OutageSample struct {
	At     time.Time
	Failed bool
	// Ours marks a failure our side caused (a resolver answering with a blocked
	// address, for one): it says nothing about the target.
	// A 429 is ours too: the target throttles our probe, it is not down.
	Ours bool
}

// OutageTargetSamples is a target's latest samples, newest first.
type OutageTargetSamples struct {
	Control         bool
	IntervalSeconds int
	Previous        string
	Samples         []OutageSample
}

// OutageVerdict is the state of every target, plus the targets caught in a burst.
type OutageVerdict struct {
	States []string
	// Burst lists the targets failing together when that many failures at once
	// made every state unknown: kept aside until a second site can confirm them.
	Burst []int
	// ControlsDown: we could not see anything this minute.
	ControlsDown bool
}

// MeasuredStates decides the state of every target from its latest samples.
func MeasuredStates(targets []OutageTargetSamples, now time.Time) OutageVerdict {
	verdict := OutageVerdict{States: make([]string, len(targets))}
	// Failing controls mean our network is down: nothing measured is worth keeping.
	if controlsDown(targets, now) {
		allUnknown(verdict.States)
		verdict.ControlsDown = true
		return verdict
	}
	if failing := simultaneousFailures(targets, now); failing != nil {
		allUnknown(verdict.States)
		verdict.Burst = failing
		return verdict
	}
	for i, t := range targets {
		verdict.States[i] = targetState(t, now)
	}
	return verdict
}

func allUnknown(states []string) {
	for i := range states {
		states[i] = MeasuredUnknown
	}
}

func targetState(t OutageTargetSamples, now time.Time) string {
	if !fresh(t, now) || t.Samples[0].Ours {
		return MeasuredUnknown
	}
	if len(t.Samples) < outageRunLength {
		return t.Previous
	}
	failed := 0
	for _, s := range t.Samples[:outageRunLength] {
		if s.Ours {
			return MeasuredUnknown
		}
		if s.Failed {
			failed++
		}
	}
	switch failed {
	case outageRunLength:
		return MeasuredOutage
	case 0:
		return MeasuredUp
	}
	return t.Previous
}

// fresh mirrors the status page rule: a result older than three intervals no
// longer describes the target.
func fresh(t OutageTargetSamples, now time.Time) bool {
	if len(t.Samples) == 0 {
		return false
	}
	interval := t.IntervalSeconds
	if interval <= 0 {
		interval = 60
	}
	return now.Sub(t.Samples[0].At) <= staleIntervals*time.Duration(interval)*time.Second
}

func latestFailed(t OutageTargetSamples, now time.Time) bool {
	return fresh(t, now) && t.Samples[0].Failed && !t.Samples[0].Ours
}

func controlsDown(targets []OutageTargetSamples, now time.Time) bool {
	down := 0
	for _, t := range targets {
		if t.Control && (!fresh(t, now) || t.Samples[0].Failed) {
			down++
		}
	}
	return down >= outageControlsDownMin
}

// simultaneousFailures returns the failing targets when at least max(5, 30%)
// of them fail in the same minute, or nil.
func simultaneousFailures(targets []OutageTargetSamples, now time.Time) []int {
	var failing []int
	measured := 0
	for i, t := range targets {
		if t.Control {
			continue
		}
		measured++
		if latestFailed(t, now) {
			failing = append(failing, i)
		}
	}
	threshold := int(math.Ceil(outageCorrelatedRatio * float64(measured)))
	if threshold < outageCorrelatedMin {
		threshold = outageCorrelatedMin
	}
	if len(failing) < threshold {
		return nil
	}
	return failing
}

// OutageRunStart is the first sample of the run that set the state, or zero without a full run.
func OutageRunStart(samples []OutageSample) time.Time {
	if len(samples) < outageRunLength {
		return time.Time{}
	}
	return samples[outageRunLength-1].At
}
