package desktop

import (
	"testing"
	"time"
)

func TestTrayRecovery(t *testing.T) {
	var tr trayState
	start := time.Unix(1, 0)
	now := start
	for _, delay := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		tr.trayUnavailable(now, "add", 1460)
		if tr.trayActive || tr.trayRetryAt.Sub(now) != delay*time.Second {
			t.Fatalf("unexpected backoff: %+v", tr)
		}
		now = tr.trayRetryAt
	}
	tr.trayReady()
	if !tr.trayActive || !tr.trayRetryAt.IsZero() || tr.trayLastError != 1460 {
		t.Fatal("recovery should cancel retry and retain diagnostics")
	}
	tr.trayUnavailable(now, "add", 0)
	if tr.trayRetryAt != now.Add(time.Second) {
		t.Fatal("a new Explorer restart should reset timing")
	}
}
