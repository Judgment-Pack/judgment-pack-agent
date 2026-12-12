package delegate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// Clock is where a child's time limit reads the time and sets its timer (#304). A host gives none and the system's is
// used; a test gives one it moves by hand, so no test waits on a wall clock.
type Clock interface {
	Now() time.Time
	// AfterFunc calls f once after d, on a goroutine of its own, unless the returned stop is called first.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }
func (systemClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// timeLimitError is what a provider call returns when the limit is spent under it (run-stops): the failure the run reports.
func timeLimitError() error { return failure.Authored("timeout", timeLimit, "desk") }

// timeLimitRefusal is a request refused before it is sent because the child's provider time is spent: nothing was
// dispatched, so the outcome is not-started and the run is not closed by it.
func timeLimitRefusal() error {
	held := failure.New("timeout", "desk", "not-started")
	detail := timeLimit
	held.Detail = &detail
	return failure.NewError(held)
}

// limitClock is a child's time limit in a task-steps run (#304). It counts the child's provider time only: the time a
// model request is in flight (sent, and its answer read), or an agent invocation's, less the host work the invocation
// waits on (a durable commit, a tool call). The child's own context has no deadline, so no durable write of the child
// is ever cut by the limit. Once the limit is spent no further request is sent (the child's task fails, refused before
// dispatch, and the parent carries on). Where the policy says run-stops the limit also cancels the request in flight,
// whose outcome is then unknown, and the run closes with that one time-limit failure; under the default a request
// already sent is never abandoned, because an abandoned request is an unknown outcome and an unknown outcome stops a run.
type limitClock struct {
	clock   Clock
	limit   time.Duration
	preempt bool
	refused bool

	mu      sync.Mutex
	used    time.Duration
	busy    int
	since   time.Time
	stop    func() bool
	cancels map[int]context.CancelFunc
	next    int
	spent   bool
	// holds is how many suspensions are open and held whether the clock was stopped by them: the clock resumes when the
	// last of them ends, not the first, so overlapping host work (two callbacks, a commit under a body read) is never counted.
	holds int
	held  bool
}

func newLimitClock(clock Clock, limit time.Duration, preempt bool) *limitClock {
	if clock == nil {
		clock = systemClock{}
	}
	return &limitClock{clock: clock, limit: limit, preempt: preempt, cancels: map[int]context.CancelFunc{}}
}

// expired is whether a request in flight was cancelled because the child's provider time reached its limit.
func (l *limitClock) expired() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.spent
}

// exhausted is whether the child's provider time, a request in flight included, has reached its limit.
func (l *limitClock) exhausted() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	used := l.used
	if l.busy > 0 {
		used += l.clock.Now().Sub(l.since)
	}
	return l.spent || used >= l.limit
}

// refuse records that a request was refused for the limit; refusedRequest is whether one was.
func (l *limitClock) refuse() {
	l.mu.Lock()
	l.refused = true
	l.mu.Unlock()
}
func (l *limitClock) refusedRequest() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.refused
}

func (l *limitClock) startLocked() {
	if l.busy == 0 {
		l.since = l.clock.Now()
		if l.preempt {
			remaining := l.limit - l.used
			if remaining < 0 {
				remaining = 0
			}
			l.stop = l.clock.AfterFunc(remaining, l.fire)
		}
	}
	l.busy++
}

func (l *limitClock) stopLocked() {
	if l.busy == 0 {
		return
	}
	l.busy--
	if l.busy == 0 {
		l.used += l.clock.Now().Sub(l.since)
		if l.stop != nil {
			l.stop()
			l.stop = nil
		}
	}
}

// fire is the timer's: it spends the limit only if the provider time has reached it, so a timer that was stopped too
// late to be stopped does nothing.
func (l *limitClock) fire() {
	l.mu.Lock()
	if l.spent || l.busy == 0 || l.used+l.clock.Now().Sub(l.since) < l.limit {
		l.mu.Unlock()
		return
	}
	l.spent = true
	cancels := make([]context.CancelFunc, 0, len(l.cancels))
	for _, cancel := range l.cancels {
		cancels = append(cancels, cancel)
	}
	l.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// begin opens one provider call: the clock runs until the returned end. Where the limit preempts, cancel is called if
// the limit is spent while the call is open, and at once for a call begun after it is spent.
func (l *limitClock) begin(cancel context.CancelFunc) (end func()) {
	l.mu.Lock()
	id := l.next
	l.next++
	if l.preempt {
		if l.spent {
			l.mu.Unlock()
			cancel()
			return func() {}
		}
		l.cancels[id] = cancel
	}
	l.startLocked()
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			delete(l.cancels, id)
			l.stopLocked()
			l.mu.Unlock()
		})
	}
}

// suspend stops the clock while the caller does host work inside an open call; the returned resume ends that suspension.
// Suspensions nest and overlap: the clock starts again only when the last open one ends.
func (l *limitClock) suspend() (resume func()) {
	l.mu.Lock()
	if l.busy > 0 && !l.held {
		l.stopLocked()
		l.held = true
	}
	l.holds++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.holds--
			if l.holds == 0 && l.held {
				l.held = false
				if !l.spent {
					l.startLocked()
				}
			}
			l.mu.Unlock()
		})
	}
}

// call is inner with its time counted: the clock runs while a request is sent and while its answer's body is read, never
// between the two, where the caller does its own work (a durable commit among it). Its context is cancelled when the
// limit is spent.
func (l *limitClock) call(inner relay.Call) relay.Call {
	return func(ctx context.Context, suffix string, request relay.Request) (*http.Response, error) {
		callCtx, cancel := context.WithCancel(ctx)
		end := l.begin(cancel)
		answered, err := inner(callCtx, suffix, request)
		end()
		if err != nil {
			cancel()
			if l.preempt && l.expired() {
				return nil, timeLimitError()
			}
			return nil, err
		}
		answered.Body = &limitedBody{ReadCloser: answered.Body, l: l, cancel: cancel}
		return answered, nil
	}
}

// limitedBody is an answer's body under a limit: each read is provider time, and the end of the answer, a failed read or
// a close releases the request's context.
type limitedBody struct {
	io.ReadCloser
	l      *limitClock
	cancel context.CancelFunc
	once   sync.Once
}

func (b *limitedBody) release() { b.once.Do(b.cancel) }

func (b *limitedBody) Read(p []byte) (int, error) {
	end := b.l.begin(b.cancel)
	n, err := b.ReadCloser.Read(p)
	end()
	if err != nil {
		if !errors.Is(err, io.EOF) && b.l.preempt && b.l.expired() {
			err = timeLimitError()
		}
		b.release()
	}
	return n, err
}

func (b *limitedBody) Close() error {
	err := b.ReadCloser.Close()
	b.release()
	return err
}
