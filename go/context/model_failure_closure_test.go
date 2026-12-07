package runcontext

// #407: a model call that fails with its outcome unknown closes dispatch, and the closed writer refuses every
// commit and every further dispatch. What the run then reports is that failure, as its row records it, and not a
// storage failure for a commit that was refused on purpose. A stop or a cancellation that closed dispatch is still
// reported as cancellation.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

// reportedFailure is the failure a refused commit is reported as by the boundary (Boundary.persist): its event
// for the error, as canonical JSON.
func reportedFailure(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("a closed writer committed")
	}
	event := failure.Event(err, "storage")
	raw, e := json.Marshal(event.Error.Failure)
	if e != nil {
		t.Fatal(e)
	}
	return CanonicalJSON(MustParseJSON(string(raw)))
}

// reportedAsCancelled holds a refused commit to what it is reported as today where cancellation closed dispatch: the
// cancellation, from storage's side of the boundary. Nothing of a failure takes its place.
func reportedAsCancelled(t *testing.T, err error) {
	t.Helper()
	if f := failure.Normalize(err, "storage", time.Now()); !failure.IsCancelled(err) || f.Code != "cancelled" || f.Source != "storage" {
		t.Fatalf("a refused commit was reported as %v, %+v", err, f)
	}
}

func TestAFailedModelCallClosesDispatchAndTheRunReportsItsFailure(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, code string }{
		{"refused", "permission"},
		{"unreachable", "connection-lost"},
		{"token failed", "authentication"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commits := 0
			store := NewMemoryRunStore(MemoryRunStoreOptions{BeforeCommit: func() error { commits++; return nil }})
			binding, _ := recordedWriter(t, store, "closed-model", false, RecordDefaults, nil)
			handle, err := beginDurableModel(ctx, binding, "source", "fixture", []byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			// The cause carries a detail the record guard redacts: what is reported is the row's form of it.
			cause := failure.Authored(tc.code, recordedFailureRaw, "model")
			if err = finishDurableModel(ctx, binding, handle, cause, false); err != nil {
				t.Fatal(err)
			}
			row, stored := recordedRow(t, store, "closed-model")
			if row.Get("state").Str() != "unknown" || !row.Has("failure") || strings.Contains(stored, recordedRawPath) {
				t.Fatalf("recorded %s", row.Text())
			}
			recorded := CanonicalJSON(row.Get("failure"))
			if !binding.Writer.Failed() {
				t.Fatal("the failed call did not close dispatch")
			}
			committed := commits

			// Nothing more is committed: an event, a checkpoint, a plan and a route are refused, each reported as the
			// model's own failure, source model, its code and the detail the row holds.
			state := writerCheckpoint("closed-model")
			_, eventErr := binding.Writer.Event(ctx, *binding, failure.Event(cause, "model"))
			saveErr := binding.Writer.Save(ctx, *binding, state)
			for what, got := range map[string]error{"an event": eventErr, "a checkpoint": saveErr} {
				if failure.IsCancelled(got) {
					t.Fatalf("%s was refused as a cancellation: %v", what, got)
				}
				if reported := reportedFailure(t, got); reported != recorded {
					t.Fatalf("%s was reported as %s, the row holds %s", what, reported, recorded)
				}
				if f := failure.Normalize(got, "storage", time.Now()); f.Source != "model" || f.Code != tc.code || f.Detail == nil || strings.Contains(*f.Detail, recordedRawPath) {
					t.Fatalf("%s was reported as %+v", what, f)
				}
			}
			if _, err = binding.Writer.CommitPlan(ctx, *binding, state, failure.Event(cause, "model")); err == nil {
				t.Fatal("a closed writer committed a plan")
			}
			if _, err = binding.Writer.CommitRoute(ctx, *binding, state, failure.Event(cause, "model")); err == nil {
				t.Fatal("a closed writer committed a route")
			}

			// Nothing more is dispatched: a host call, a model call and a recovered repeat are refused before a claim.
			calls := 0
			if _, err = InvokeDurable(ctx, binding, "host", "source", "write", []byte(`{}`), false, failingCall(nil, &calls), nil, nil); err == nil || calls != 0 {
				t.Fatalf("a closed writer dispatched a host call: %v after %d calls", err, calls)
			}
			if _, err = beginDurableModel(ctx, binding, "source", "fixture", []byte(`{"again":true}`)); err == nil {
				t.Fatal("a closed writer dispatched a model call")
			}
			if commits != committed {
				t.Fatalf("a closed writer made %d commits", commits-committed)
			}
			if again, _ := recordedRow(t, store, "closed-model"); CanonicalJSON(again.Get("failure")) != recorded {
				t.Fatalf("the row changed: %s", again.Text())
			}
		})
	}
}

// A stop closed dispatch first, then a call failed on its way out: the stop is what the run ended as, so nothing
// of the failure is reported in its place.
func TestAStopThatClosedDispatchStaysACancellationWhenACallFailsAfterIt(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	binding, _ := recordedWriter(t, store, "stopped-model", false, RecordDefaults, nil)
	handle, err := beginDurableModel(ctx, binding, "source", "fixture", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = binding.Writer.CloseDispatch(*binding); err != nil {
		t.Fatal(err)
	}
	if err = finishDurableModel(ctx, binding, handle, failure.Authored("unavailable", "gone", "model"), false); err != nil {
		t.Fatal(err)
	}
	_, err = binding.Writer.Event(ctx, *binding, failure.Event(failure.Err("unavailable", "model", "unknown"), "model"))
	reportedAsCancelled(t, err)
}

// A call that was cancelled is no failure to report: it closed dispatch as a cancellation does.
func TestACancelledModelCallStaysACancellation(t *testing.T) {
	for _, mode := range []string{"its context", "its outcome"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := NewMemoryRunStore(MemoryRunStoreOptions{})
			binding, _ := recordedWriter(t, store, "cancelled-model", false, RecordDefaults, nil)
			handle, err := beginDurableModel(ctx, binding, "source", "fixture", []byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			outcome := error(failure.Cancelled)
			if mode == "its context" {
				cancel()
				outcome = failure.Authored("unavailable", "gone", "model")
			}
			if err = finishDurableModel(ctx, binding, handle, outcome, false); err != nil {
				t.Fatal(err)
			}
			if !binding.Writer.Failed() {
				t.Fatal("the cancelled call did not close dispatch")
			}
			_, err = binding.Writer.Event(context.Background(), *binding, failure.Event(outcome, "model"))
			reportedAsCancelled(t, err)
		})
	}
}

// A host call that ends cancelled closes dispatch as it did, and a commit after it is refused as a cancellation:
// the same fix does not report it as anything else.
func TestAHostCallThatEndsCancelledStillClosesDispatchAsCancellation(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	binding, _ := recordedWriter(t, store, "cancelled-host", false, RecordDefaults, nil)
	calls := 0
	if _, err := InvokeDurable(ctx, binding, "host", "source", "write", []byte(`{}`), false, failingCall(failure.Cancelled, &calls), nil, nil); !failure.IsCancelled(err) || calls != 1 {
		t.Fatalf("the host call ended %v after %d calls", err, calls)
	}
	if !binding.Writer.Failed() {
		t.Fatal("the cancelled call did not close dispatch")
	}
	_, err := binding.Writer.Event(ctx, *binding, failure.Event(failure.Cancelled, "model"))
	reportedAsCancelled(t, err)
}
