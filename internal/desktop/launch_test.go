package desktop

import (
	"testing"
	"time"
)

func TestLaunchDebounce(t *testing.T) {
	var s launchState
	file, folder := action{"file", "demo.txt"}, action{"reveal", "demo.txt"}
	now := time.Now()
	if !s.beginLaunch(file, now) || s.beginLaunch(file, now) || s.beginLaunch(folder, now) {
		t.Fatal("more than one launch in flight")
	}
	now = now.Add(4 * time.Second)
	s.endLaunch(now, true)
	if s.lastOpenMS != 4000 || s.beginLaunch(file, now.Add(time.Second)) || !s.beginLaunch(folder, now) {
		t.Fatal("cooldown must apply to the same action only")
	}
	s.endLaunch(now, false)
	if !s.beginLaunch(folder, now) {
		t.Fatal("failed launch blocked retry")
	}
	s.endLaunch(now, true)
	if !s.beginLaunch(folder, now.Add(3*time.Second)) {
		t.Fatal("cooldown did not expire")
	}
}
