package services

import (
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Public reasons for a measured failure. Raw check messages stay private: a
// DNS error can carry our resolver's address.
const (
	OutageReasonHTTPStatus = "http_status"
	OutageReasonTimeout    = "timeout"
	OutageReasonTLS        = "tls"
	OutageReasonDNS        = "dns"
	OutageReasonRefused    = "refused"
	OutageReasonReset      = "reset"
	OutageReasonOther      = "other"
)

var outageHTTPStatus = regexp.MustCompile(`^HTTP status: (\d{3})\b`)

// PublicOutageError counts the failed checks of one measured outage sharing a reason.
type PublicOutageError struct {
	Reason string `json:"reason"`
	Status int    `json:"status,omitempty"`
	Count  int    `json:"count"`
}

// OutageErrorReason maps a check message to its public reason and HTTP status, if any.
func OutageErrorReason(message string) (string, int) {
	if m := outageHTTPStatus.FindStringSubmatch(message); m != nil {
		status, _ := strconv.Atoi(m[1])
		return OutageReasonHTTPStatus, status
	}
	lower := strings.ToLower(message)
	switch {
	// Before timeout: a lookup that times out is still a DNS failure.
	case strings.Contains(lower, "no such host"), strings.Contains(lower, "lookup "):
		return OutageReasonDNS, 0
	case strings.Contains(lower, "x509:"), strings.Contains(lower, "tls:"), strings.Contains(lower, "certificate"):
		return OutageReasonTLS, 0
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "deadline exceeded"):
		return OutageReasonTimeout, 0
	case strings.Contains(lower, "connection refused"):
		return OutageReasonRefused, 0
	case strings.Contains(lower, "connection reset"), strings.Contains(lower, "broken pipe"), strings.Contains(lower, "eof"):
		return OutageReasonReset, 0
	}
	return OutageReasonOther, 0
}

// OutageRateLimited tells a target throttling our probe: it says nothing about the target being down.
func OutageRateLimited(message string) bool {
	reason, status := OutageErrorReason(message)
	return reason == OutageReasonHTTPStatus && status == http.StatusTooManyRequests
}

func (c *PublicOutageChange) addError(message string) {
	reason, status := OutageErrorReason(message)
	for i := range c.Errors {
		if c.Errors[i].Reason == reason && c.Errors[i].Status == status {
			c.Errors[i].Count++
			return
		}
	}
	c.Errors = append(c.Errors, PublicOutageError{Reason: reason, Status: status, Count: 1})
}

// outageChangeAt returns the measured outage the failure at belongs to, or nil.
func outageChangeAt(changes []PublicOutageChange, at time.Time) *PublicOutageChange {
	for k := range changes {
		if changes[k].State != MeasuredOutage || at.Before(changes[k].At) {
			continue
		}
		if k+1 == len(changes) || at.Before(changes[k+1].At) {
			return &changes[k]
		}
	}
	return nil
}

func sortOutageErrors(services []PublicOutageService) {
	for i := range services {
		for k := range services[i].Measured {
			errs := services[i].Measured[k].Errors
			sort.SliceStable(errs, func(a, b int) bool { return errs[a].Count > errs[b].Count })
		}
	}
}
