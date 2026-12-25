package desktop

import "time"

// All state belongs to the main window's UI thread. A zero retry time
// means the tray is ready, hasn't been initialized, or is shutting down.
type trayState struct {
	trayActive, trayVersion4    bool
	trayRetryAt                 time.Time
	trayFailures, trayAttempts  int
	taskbarCreated              uint32
	taskbarEvents               int
	traySource, trayLastFailure string
	trayLastError               int
}

func (t *trayState) trayUnavailable(now time.Time, step string, code int) {
	t.trayActive, t.trayVersion4 = false, false
	t.trayLastFailure, t.trayLastError = step, code
	delay := min(30*time.Second, time.Second<<min(t.trayFailures, 5))
	t.trayRetryAt = now.Add(delay)
	t.trayFailures++
}

func (t *trayState) trayReady() {
	t.trayActive = true
	t.trayFailures = 0
	t.trayRetryAt = time.Time{}
}
