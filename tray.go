package main

import "time"

// All state belongs to the main window's UI thread. A zero retry time
// means the tray is ready, hasn't been initialized, or is shutting down.
type trayState struct {
	trayActive, trayMinimized, trayVersion4 bool
	trayMissingSince, trayRetryAt           time.Time
	trayFailures, trayAttempts              int
	taskbarCreated                          uint32
	taskbarEvents                           int
	traySource, trayLastFailure             string
	trayLastError                           int
}

func (t *trayState) trayUnavailable(now time.Time, step string, code int) {
	t.trayActive, t.trayVersion4 = false, false
	t.trayLastFailure, t.trayLastError = step, code
	if t.trayFailures == 0 {
		t.trayMissingSince = now
	}
	delay := min(30*time.Second, time.Second<<min(t.trayFailures, 5))
	t.trayRetryAt = now.Add(delay)
	t.trayFailures++
}

func (t *trayState) trayReady() {
	t.trayActive = true
	t.trayFailures = 0
	t.trayMissingSince, t.trayRetryAt = time.Time{}, time.Time{}
}

func (t *trayState) needsTaskbar(now time.Time) bool {
	return !t.trayRetryAt.IsZero() && !t.trayMinimized && now.Sub(t.trayMissingSince) >= 10*time.Second
}
