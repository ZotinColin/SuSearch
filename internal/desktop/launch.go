// Package desktop manages the native application window and user interactions.
package desktop

import "time"

type action struct{ kind, path string }

// This state belongs to the UI thread. Multiple entry points (keyboard,
// result rows and preview buttons) all submit to the same launcher.
type launchState struct {
	opening             bool
	request             action
	started, retryAfter time.Time
	lastOpenMS          float64
}

func (s *launchState) beginLaunch(next action, now time.Time) bool {
	if s.opening || (s.request == next && now.Before(s.retryAfter)) {
		return false
	}
	s.opening, s.request, s.started = true, next, now
	return true
}

func (s *launchState) endLaunch(now time.Time, ok bool) {
	s.opening = false
	s.lastOpenMS = float64(now.Sub(s.started).Microseconds()) / 1000
	s.retryAfter = now
	if ok {
		// Office may acknowledge the request before its window appears.
		s.retryAfter = now.Add(2 * time.Second)
	}
}
