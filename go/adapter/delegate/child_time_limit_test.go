package delegate_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/delegate"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// childLimit is the declared child's time limit in these tests, on the fake clock: no test waits on a wall clock, and none
// depends on how fast the runner is (#304; the flaky TestTaskSteps183ActualModelRetryCharges was the first sign).
const childLimit = 30 * time.Second

// fakeClock is a clock a test moves by hand. A timer due when it is advanced runs inside Advance.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}
type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
	fired   bool
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *fakeClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &fakeTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, timer)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !timer.stopped && !timer.fired
		timer.stopped = true
		return was
	}
}
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeTimer
	for _, timer := range c.timers {
		if !timer.stopped && !timer.fired && !timer.at.After(c.now) {
			timer.fired = true
			due = append(due, timer)
		}
	}
	c.mu.Unlock()
	for _, timer := range due {
		timer.f()
	}
}

// slowStore is a store whose every commit takes a long time on the fake clock: the store the child's provider time must
// not be spent on.
type slowStore struct {
	runcontext.RunStore
	clock *fakeClock
	each  time.Duration
}

func (s *slowStore) Commit(ctx context.Context, input runcontext.RunCommit) (runcontext.RunReceipt, error) {
	s.clock.Advance(s.each)
	return s.RunStore.Commit(ctx, input)
}

// limitRun is one task-steps run of #304: a parent that plans one step and delegates it, and a child whose provider
// either answers at once or spends its whole time limit.
type limitRun struct {
	t      *testing.T
	clock  *fakeClock
	store  runcontext.RunStore
	memory runcontext.RunStore
	policy runcontext.PolicyLayer

	mu        sync.Mutex
	parent    int
	child     int
	spends    func(call int) bool
	interrupt func() // called by the parent's first request: the host interrupts the run there
	// unhurried is a provider that does not notice its request was cancelled: the limit is spent while the request is in
	// flight, but no request is cut short, so it is spent between requests as far as the run can tell.
	unhurried bool
	events    []contract.RunEvent
	bodies    []string
	subject   *adapter.Run
}

func newLimitRun(t *testing.T, member string, spends func(call int) bool) *limitRun {
	t.Helper()
	memory := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
	policy := runcontext.PolicyLayer{"version": 2, "concurrency": map[string]any{"children": 1, "requests": 1}}
	if member != "" {
		policy["delegation"] = map[string]any{"childTimeLimit": member}
	}
	return &limitRun{t: t, clock: &fakeClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}, store: memory, memory: memory, policy: policy, spends: spends}
}

func (l *limitRun) definition() runcontext.Subagent {
	definition := task183UnhurriedDefinition(l.t)
	definition.Bounds.Milliseconds = int64(childLimit / time.Millisecond)
	definition.PinnedDigest = runcontext.SubagentDigest(definition)
	return definition
}

// start builds the run, fresh or resuming the one the store holds.
func (l *limitRun) start(resume bool) *adapter.Run {
	run := task183Root(l.t, l.store)
	definition := l.definition()
	run.Subagents = []runcontext.Subagent{definition}
	run.Policy = l.policy
	run.Context.RunStore.Resume = resume
	pin := &contract.SubagentRecord{ID: definition.ID, Digest: definition.PinnedDigest, Source: contract.SubagentRecordSource(definition.Source)}
	run.Emit = func(event contract.RunEvent) {
		if event.ExecutionCheckpoint != nil {
			return
		}
		l.mu.Lock()
		l.events = append(l.events, event)
		l.mu.Unlock()
	}
	run.Model = func(ctx context.Context, _ string, request relay.Request) (*http.Response, error) {
		if !strings.Contains(string(request.Body), `"name":"delegate_plan_steps"`) {
			l.mu.Lock()
			l.child++
			call := l.child
			l.mu.Unlock()
			if l.spends != nil && l.spends(call) {
				l.clock.Advance(childLimit)
				select {
				case <-ctx.Done():
					if !l.unhurried {
						return nil, ctx.Err()
					}
				default:
				}
			}
			return task183ModelReply("", nil), nil
		}
		l.mu.Lock()
		l.parent++
		stage := l.parent
		l.bodies = append(l.bodies, string(request.Body))
		l.mu.Unlock()
		if l.interrupt != nil {
			l.interrupt()
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if resume {
			return task183ModelReply("", nil), nil
		}
		switch stage {
		case 1:
			return task183ModelReply("update_plan", map[string]any{"explanation": "Inspect source.", "plan": []any{map[string]any{"step": "Inspect source", "status": "pending", "budget": map[string]int{"requests": 2}, "delegation": pin}}}), nil
		case 2:
			return task183ModelReply("delegate_plan_steps", map[string]any{"planRevision": task183Head(l.t, l.memory).Get("planState").Get("revision").Str(), "steps": []string{"step-1"}}), nil
		}
		return task183ModelReply("", nil), nil
	}
	l.subject = run
	return run
}

func (l *limitRun) run(resume bool) {
	l.t.Helper()
	if err := l.runUnder(context.Background(), resume); err != nil {
		l.t.Fatal(err)
	}
}

func (l *limitRun) runUnder(ctx context.Context, resume bool) error {
	l.mu.Lock()
	l.events = nil
	l.mu.Unlock()
	return delegate.With(eino.New(), delegate.Options{Clock: l.clock}).Run(ctx, l.start(resume))
}

func (l *limitRun) counts() (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.parent, l.child
}

func (l *limitRun) errors() []contract.RunEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []contract.RunEvent
	for _, event := range l.events {
		if event.Error != nil {
			out = append(out, event)
		}
	}
	return out
}

// task is the last delegated_task event of the child.
func (l *limitRun) task() contract.DelegatedTask {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out contract.DelegatedTask
	for _, event := range l.events {
		if event.DelegatedTask != nil {
			out = event.DelegatedTask.Task
		}
	}
	return out
}

func (l *limitRun) status() string { return task183Head(l.t, l.memory).Get("status").Str() }

const timeLimitText = "The task reached its time limit. No automatic retry was made."

// noPersonsStop fails where a time limit is reported as a person's stop.
func noPersonsStop(t *testing.T, events []contract.RunEvent) {
	t.Helper()
	for _, event := range events {
		raw, _ := json.Marshal(event)
		if strings.Contains(string(raw), `"cancelled"`) || strings.Contains(string(raw), "The response was stopped") {
			t.Fatalf("a time limit was reported as a person's stop: %s", raw)
		}
	}
}

func TestChildTimeLimitDefaultFailsTheTaskAndTheParentCarriesOn(t *testing.T) {
	for _, member := range []string{"", "task-fails"} {
		t.Run("member="+member, func(t *testing.T) {
			l := newLimitRun(t, member, func(call int) bool { return call == 1 })
			l.run(false)
			if errs := l.errors(); len(errs) != 0 {
				for _, event := range l.events {
					t.Logf("EVENT %s", task183JSON(event))
				}
				t.Fatalf("the parent did not carry on: %s", task183JSON(errs[0]))
			}
			noPersonsStop(t, l.events)
			task := l.task()
			if task.State != "failed" || task.Problem == nil || *task.Problem != timeLimitText || task.Failure == nil || task.Failure.Code != "timeout" {
				t.Fatalf("the task did not fail with the time-limit reason: %s", task183JSON(task))
			}
			parent, child := l.counts()
			if parent != 3 || child != 1 || l.status() != "complete" {
				t.Fatalf("parent=%d child=%d status=%s", parent, child, l.status())
			}
			// What the parent is told of the task is the same time-limit failure.
			if last := l.bodies[len(l.bodies)-1]; !strings.Contains(last, "reached its time limit") {
				t.Fatalf("the parent was not told the task reached its time limit: %.600s", last)
			}
			// A finished run is not asked again (#304 item 5; #328): a resume sends nothing.
			l.run(true)
			if after, _ := l.counts(); after != parent {
				t.Fatalf("a resume of a complete head asked the model again: %d -> %d", parent, after)
			}
			if errs := l.errors(); len(errs) != 1 || !strings.Contains(errs[0].Error.Message, "RunComplete") {
				t.Fatalf("a resume of a complete head was not refused RunComplete: %+v", errs)
			}
		})
	}
}

func TestChildTimeLimitRunStopsWithOneTimeLimitError(t *testing.T) {
	l := newLimitRun(t, "run-stops", func(call int) bool { return call == 1 })
	l.run(false)
	errs := l.errors()
	if len(errs) != 1 || errs[0].Error.Failure == nil || errs[0].Error.Failure.Code != "timeout" || !strings.Contains(errs[0].Error.Message, "time limit") {
		t.Fatalf("a stop is exactly one error with a time-limit reason: %s", task183JSON(errs))
	}
	noPersonsStop(t, l.events)
	if last := l.events[len(l.events)-1]; last.End == nil {
		t.Fatalf("the run did not end: %+v", last)
	}
	if parent, child := l.counts(); parent != 2 || child != 1 {
		t.Fatalf("parent=%d child=%d: the run went on after the stop", parent, child)
	}
	if status := l.status(); status != "running" {
		t.Fatalf("a time-limit stop is not a person's stop; the head is %s", status)
	}
}

// Under run-stops the run stops however the limit was reached (ADR-0032): a limit spent with no request cut short, here a
// request that ran to its end past the limit, stops the run with the one time-limit error as a request cancelled does.
func TestChildTimeLimitRunStopsWhenTheLimitIsSpentBetweenRequests(t *testing.T) {
	l := newLimitRun(t, "run-stops", func(call int) bool { return call == 1 })
	l.unhurried = true
	l.run(false)
	errs := l.errors()
	if len(errs) != 1 || errs[0].Error.Failure == nil || errs[0].Error.Failure.Code != "timeout" || !strings.Contains(errs[0].Error.Message, "time limit") {
		t.Fatalf("a stop is exactly one error with a time-limit reason: %s", task183JSON(errs))
	}
	noPersonsStop(t, l.events)
	if last := l.events[len(l.events)-1]; last.End == nil {
		t.Fatalf("the run did not end: %+v", last)
	}
	if task := l.task(); task.State != "failed" || task.Failure == nil || task.Failure.Code != "timeout" {
		t.Fatalf("the task did not fail with the time limit: %s", task183JSON(task))
	}
	if parent, child := l.counts(); parent != 2 || child != 1 {
		t.Fatalf("parent=%d child=%d: the run went on after the limit was spent", parent, child)
	}
	if status := l.status(); status != "running" {
		t.Fatalf("a time-limit stop is not a person's stop; the head is %s", status)
	}
}

func TestChildTimeLimitResumeAfterEachOutcome(t *testing.T) {
	for _, member := range []string{"task-fails", "run-stops"} {
		t.Run(member, func(t *testing.T) {
			// The first run's child spends its time; the resumed run's, were one made, would not.
			l := newLimitRun(t, member, func(call int) bool { return call == 1 })
			l.run(false)
			if l.status() == "complete" {
				// task-fails: the run finished, and a resume is refused (the other test); here, only the stop resumes.
				return
			}
			beforeParent, beforeChild := l.counts()
			l.run(true)
			parent, child := l.counts()
			if errs := l.errors(); len(errs) != 0 {
				t.Fatalf("the resume failed: %+v", errs[0].Error)
			}
			noPersonsStop(t, l.events)
			if child != beforeChild || parent != beforeParent+1 || l.status() != "complete" {
				t.Fatalf("the resume re-ran the child or did not finish: parent %d -> %d, child %d -> %d, status %s", beforeParent, parent, beforeChild, child, l.status())
			}
			// The parent is told the unfinished task failed with the time limit, as it is where the run went on.
			if last := l.bodies[len(l.bodies)-1]; !strings.Contains(last, "reached its time limit") {
				t.Fatalf("the resumed parent was not told the task reached its time limit: %.600s", last)
			}
			l.run(true)
			if after, _ := l.counts(); after != parent {
				t.Fatalf("a second resume of the finished head asked the model again: %d -> %d", parent, after)
			}
		})
	}
}

func TestChildTimeLimitSlowStoreDoesNotSpendProviderTime(t *testing.T) {
	for _, member := range []string{"task-fails", "run-stops"} {
		t.Run(member, func(t *testing.T) {
			l := newLimitRun(t, member, nil)
			// Every commit takes ten times the child's limit.
			l.store = &slowStore{RunStore: l.memory, clock: l.clock, each: 10 * childLimit}
			l.run(false)
			if errs := l.errors(); len(errs) != 0 {
				t.Fatalf("a slow store stopped the run: %s", task183JSON(errs[0]))
			}
			if task := l.task(); task.State != "complete" || task.Failure != nil {
				t.Fatalf("a slow store failed the child task: %s", task183JSON(task))
			}
			if parent, child := l.counts(); parent != 3 || child != 1 || l.status() != "complete" {
				t.Fatalf("parent=%d child=%d status=%s", parent, child, l.status())
			}
		})
	}
}

// A resume under another delegation.childTimeLimit than the run began with is refused as any other change of the policy is
// (ADR-0032): the policy is compared member by member against the saved run, and nothing is asked.
func TestChildTimeLimitResumeUnderAnotherMemberIsRefused(t *testing.T) {
	for _, change := range []struct{ was, now string }{{"", "run-stops"}, {"task-fails", "run-stops"}, {"run-stops", "task-fails"}, {"run-stops", ""}, {"task-fails", ""}} {
		t.Run(change.was+"->"+change.now, func(t *testing.T) {
			l := newLimitRun(t, change.was, nil)
			// The host interrupts the run at the parent's first request, so its head can be resumed.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l.interrupt = cancel
			_ = l.runUnder(ctx, false)
			l.interrupt = nil
			if status := l.status(); status == "complete" {
				t.Fatalf("the interrupted run finished: nothing to resume")
			}
			delete(l.policy, "delegation")
			if change.now != "" {
				l.policy["delegation"] = map[string]any{"childTimeLimit": change.now}
			}
			parent, child := l.counts()
			_ = l.runUnder(context.Background(), true)
			errs := l.errors()
			if len(errs) != 1 || errs[0].Error.Message != "The policy differs from the saved run." || errs[0].Error.Failure == nil || errs[0].Error.Failure.Code != "stale-state" {
				t.Fatalf("the resume was not refused as a policy change: %+v", errs)
			}
			if after, afterChild := l.counts(); after != parent || afterChild != child {
				t.Fatalf("a request was sent by the refused resume: parent %d -> %d, child %d -> %d", parent, after, child, afterChild)
			}
			// Under the member it began with, the policy is not what refuses the resume (the interrupted request's outcome is
			// unknown, which is another refusal).
			delete(l.policy, "delegation")
			if change.was != "" {
				l.policy["delegation"] = map[string]any{"childTimeLimit": change.was}
			}
			_ = l.runUnder(context.Background(), true)
			for _, event := range l.errors() {
				if strings.Contains(event.Error.Message, "The policy differs from the saved run.") {
					t.Fatalf("a resume under the same member was refused as a policy change: %+v", event.Error)
				}
			}
		})
	}
}
