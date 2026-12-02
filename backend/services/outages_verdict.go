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
	// That many targets failing in the same minute is more likely us than them.
	// It also hides a real outage of a shared provider; the second site will
	// let two independent vantage points overrule it.
	outageCorrelatedRatio = 0.30
	outageCorrelatedMin   = 5
)

// OutageSample is one check result, newest first in a target's history.
type OutageSample struct {
	At     time.Time
	Failed bool
	// Ours marks a failure our side caused (a resolver answering with a blocked
	// address, for one): it says nothing about the target.
	Ours bool
}

// OutageTargetSamples is a target's latest samples, newest first.
type OutageTargetSamples struct {
	Control         bool
	IntervalSeconds int
	Previous        string
	Samples         []OutageSample
}

// MeasuredStates decides the state of every target from its latest samples.
func MeasuredStates(targets []OutageTargetSamples, now time.Time) []string {
	// When the controls or a burst of simultaneous failures point at our side,
	// every target reads unknown.
	states := make([]string, len(targets))
	if weAreTheProblem(targets, now) {
		for i := range states {
			states[i] = MeasuredUnknown
		}
		return states
	}
	for i, t := range targets {
		states[i] = targetState(t, now)
	}
	return states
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

func weAreTheProblem(targets []OutageTargetSamples, now time.Time) bool {
	controlsDown, failing, measured := 0, 0, 0
	for _, t := range targets {
		latestFailed := fresh(t, now) && t.Samples[0].Failed
		if t.Control {
			if !fresh(t, now) || latestFailed {
				controlsDown++
			}
			continue
		}
		measured++
		if latestFailed {
			failing++
		}
	}
	if controlsDown >= outageControlsDownMin {
		return true
	}
	threshold := int(math.Ceil(outageCorrelatedRatio * float64(measured)))
	if threshold < outageCorrelatedMin {
		threshold = outageCorrelatedMin
	}
	return failing >= threshold
}

// OutageRunStart is the first sample of the run that set the state, or zero without a full run.
func OutageRunStart(samples []OutageSample) time.Time {
	if len(samples) < outageRunLength {
		return time.Time{}
	}
	return samples[outageRunLength-1].At
}
