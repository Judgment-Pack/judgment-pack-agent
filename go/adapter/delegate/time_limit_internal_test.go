package delegate

import (
	"context"
	"testing"
	"time"
)

// stepClock is a clock a test moves by hand; it sets no timer (the limit here does not preempt).
type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time { return c.now }
func (c *stepClock) AfterFunc(time.Duration, func()) func() bool {
	return func() bool { return false }
}

// Overlapping host callbacks inside one open call (#304): the clock resumes when the last suspension ends, so time that
// passes during the second callback is host work, not provider time.
func TestLimitClockOverlappingSuspensionsCountNoProviderTime(t *testing.T) {
	clock := &stepClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	limit := newLimitClock(clock, time.Second, false)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	end := limit.begin(cancel)
	first := limit.suspend()
	clock.now = clock.now.Add(100 * time.Millisecond)
	second := limit.suspend()
	first() // the first callback ends while the second is still doing host work
	clock.now = clock.now.Add(5 * time.Second)
	if limit.exhausted() {
		t.Fatal("time that passed during the second callback was counted as provider time")
	}
	second()
	clock.now = clock.now.Add(200 * time.Millisecond)
	end()
	if limit.used != 200*time.Millisecond {
		t.Fatalf("provider time = %s, want only the time after the last suspension ended (200ms)", limit.used)
	}
	if limit.busy != 0 || limit.holds != 0 || limit.held {
		t.Fatalf("begin and suspend are not balanced: busy=%d holds=%d held=%v", limit.busy, limit.holds, limit.held)
	}
}
