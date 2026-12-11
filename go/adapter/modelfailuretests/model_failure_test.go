package modelfailuretests

// #407: a run whose model call fails with its outcome unknown ends with that model failure, as its dispatch row
// records it, and then end. Dispatch closes on the failure, so nothing more is dispatched or committed; the run
// used to report the refused commit instead, as a storage failure, and the model's own failure was dropped.
// The API adapter (eino) is the one with a durable model call. The native agent adapter does not close dispatch on
// an invocation's failure, and the delegation coordinator reports through the adapter it wraps; both are held
// here to the same report. The tests live in a package of their own because the API adapter's test binary starts a
// scripted server that these need not.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	native "github.com/Judgment-Pack/judgment-pack-agent/go/adapter/agent"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/delegate"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

type model = func(context.Context, string, relay.Request) (*http.Response, error)

// answered is a model that answers every request with a status and a body, and counts its requests. A body that is
// not a complete JSON object is no verified refusal, so the outcome of a 4xx stays unknown too.
func answered(status int, contentType, body string, calls *int) model {
	return func(context.Context, string, relay.Request) (*http.Response, error) {
		*calls++
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

// answeredWith is answered with the headers an endpoint sent.
func answeredWith(status int, header http.Header, body string, calls *int) model {
	return func(context.Context, string, relay.Request) (*http.Response, error) {
		*calls++
		return &http.Response{StatusCode: status, Header: header.Clone(), Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

const unsaid = `{"error":{"message":"not available"}}`

// unreachable is a model whose request fails before an answer, with the failure the relay's client gives.
func unreachable(cause error, calls *int) model {
	return func(context.Context, string, relay.Request) (*http.Response, error) {
		*calls++
		return nil, cause
	}
}

// ran is one run's events and the dispatch rows its store holds at the end.
type ran struct {
	events []contract.RunEvent
	rows   []*runcontext.Value
}

func (r ran) errors() []*contract.Failure {
	var out []*contract.Failure
	for _, event := range r.events {
		if event.Error != nil {
			out = append(out, event.Error.Failure)
		}
	}
	return out
}

func start(id string, with func(*adapter.Run)) (*adapter.Run, *ran, runcontext.RunStore) {
	store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
	held := &ran{}
	var mu sync.Mutex
	run := &adapter.Run{Prompt: "Hello.", Wire: "openai-compatible", ModelName: "fixture", Thinking: "off", Critic: "off", AllowConversation: true,
		Context: &runcontext.Input{CurrentRequest: &runcontext.CurrentRequest{Message: "Hello.", Input: "e0"}, Chat: runcontext.NewChatContext("scope"), Connection: "provider", ConnectionRevisions: map[string]string{"provider": "one"}, RunStore: &runcontext.DurableRunInput{Store: store, ID: id}},
		Emit: func(event contract.RunEvent) {
			mu.Lock()
			defer mu.Unlock()
			held.events = append(held.events, event)
		}}
	with(run)
	return run, held, store
}

func finish(t *testing.T, implementation adapter.Adapter, run *adapter.Run, held *ran, store runcontext.RunStore, id string) {
	t.Helper()
	if err := implementation.Run(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	head, err := store.Load(context.Background(), id)
	if err != nil || head == nil {
		t.Fatalf("no stored run: %v", err)
	}
	held.rows = runcontext.MustParseJSON(string(head.Checkpoint)).Get("durable").Get("dispatches").Items()
}

// reportsOnly is what every case holds: the run's failure is the one failure event, not a storage failure, and the
// end follows it, once and last.
func (r ran) reportsOnly(t *testing.T) *contract.Failure {
	t.Helper()
	failed := r.errors()
	if len(failed) != 1 || failed[0] == nil {
		t.Fatalf("%d failure events, want one: %s", len(failed), r.summary())
	}
	if failed[0].Source == "storage" || failed[0].Code == "cancelled" {
		t.Fatalf("the failure was reported as %+v", failed[0])
	}
	ends := 0
	for _, event := range r.events {
		if event.End != nil {
			ends++
		}
	}
	if last := r.events[len(r.events)-1]; ends != 1 || last.End == nil {
		t.Fatalf("the end was not delivered once and last: %s", r.summary())
	}
	return failed[0]
}

func (r ran) summary() string {
	out := []string{}
	for _, event := range r.events {
		raw, _ := json.Marshal(event)
		out = append(out, string(raw[:min(len(raw), 160)]))
	}
	return strings.Join(out, "\n")
}

// matchesRow is the failure event held to the failure the dispatch row records: the same failure, as the record
// guard left it.
func (r ran) matchesRow(t *testing.T, reported *contract.Failure) {
	t.Helper()
	if len(r.rows) != 1 || r.rows[0].Get("state").Str() != "unknown" || !r.rows[0].Has("failure") {
		t.Fatalf("the store holds %d rows, the first %v", len(r.rows), r.rows)
	}
	raw, _ := json.Marshal(reported)
	if got, want := runcontext.CanonicalJSON(runcontext.MustParseJSON(string(raw))), runcontext.CanonicalJSON(r.rows[0].Get("failure")); got != want {
		t.Fatalf("the run reported %s, its row holds %s", got, want)
	}
}

func TestAFailedModelCallIsTheRunsFailureAndNotAStorageFailure(t *testing.T) {
	status := int64(0)
	for _, tc := range []struct {
		name          string
		model         func(calls *int) model
		source, code  string
		reportsStatus int64
	}{
		// A refusal whose answer is not a verified one: its body is no complete JSON object. It keeps the class
		// and the status its status says (#455), and its outcome stays unknown, as dispatch closing shows.
		{"refused", func(calls *int) model { return answered(403, "text/plain", "forbidden", calls) }, "model", "permission", 403},
		{"refused, not found", func(calls *int) model { return answered(404, "text/plain", "no such model", calls) }, "model", "invalid-request", 404},
		{"a 2xx answer that is not JSON", func(calls *int) model { return answered(200, "text/plain", "forbidden", calls) }, "model", "invalid-response", status},
		{"unreachable, bad gateway", func(calls *int) model { return answered(502, "application/json", unsaid, calls) }, "model", "unavailable", 502},
		{"unreachable, no answer", func(calls *int) model {
			return unreachable(failure.Err("connection-lost", "model", "unknown"), calls)
		}, "model", "connection-lost", status},
		{"token failed, unavailable", func(calls *int) model { return answered(503, "application/json", unsaid, calls) }, "model", "unavailable", 503},
		{"token failed, rejected by the relay", func(calls *int) model {
			return unreachable(failure.Err("authentication", "desk", "not-started"), calls)
		}, "desk", "authentication", status},
	} {
		t.Run("eino/"+tc.name, func(t *testing.T) {
			calls := 0
			run, held, store := start("eino-"+tc.name, func(r *adapter.Run) { r.Model = tc.model(&calls) })
			finish(t, eino.New(), run, held, store, "eino-"+tc.name)
			reported := held.reportsOnly(t)
			if reported.Source != tc.source || reported.Code != tc.code || tc.reportsStatus != 0 && (reported.Status == nil || *reported.Status != tc.reportsStatus) {
				t.Fatalf("reported %+v, want %s %s %d", reported, tc.source, tc.code, tc.reportsStatus)
			}
			held.matchesRow(t, reported)
			if calls != 1 {
				t.Fatalf("the model was asked %d times: dispatch did not close", calls)
			}
		})
	}
}

// #455: an answer with an error status and an empty or non-JSON body keeps its status, its class and the
// provider's Retry-After, on every family and whether the content type says a stream or not, and the outcome
// stays unknown, so dispatch closes as it does for any answer that proves no refusal.
func TestAnErrorStatusWithAnUnreadableBodyKeepsItsStatusAndRetryAfter(t *testing.T) {
	for _, family := range []string{"openai-compatible", "anthropic", "gemini"} {
		for _, tc := range []struct {
			name   string
			status int
			header http.Header
			body   string
			code   string
			retry  string
		}{
			{"empty body, 429, Retry-After in seconds", 429, http.Header{"Retry-After": {"120"}}, "", "rate-limited", "seconds"},
			{"HTML body, 503, Retry-After as a date", 503, http.Header{"Content-Type": {"text/html"}, "Retry-After": {time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)}}, "<html>down</html>", "unavailable", "date"},
			{"streamed content type, empty body, 429", 429, http.Header{"Content-Type": {"text/event-stream"}, "Retry-After": {"30"}}, "", "rate-limited", "seconds"},
			{"empty body, 500, no Retry-After", 500, http.Header{}, "", "unavailable", ""},
		} {
			t.Run(family+"/"+tc.name, func(t *testing.T) {
				calls := 0
				id := family + tc.name
				run, held, store := start(id, func(r *adapter.Run) {
					r.Wire = family
					r.Model = answeredWith(tc.status, tc.header, tc.body, &calls)
				})
				finish(t, eino.New(), run, held, store, id)
				reported := held.reportsOnly(t)
				if reported.Source != "model" || reported.Code != tc.code || reported.Outcome != "unknown" || reported.Status == nil || *reported.Status != int64(tc.status) {
					t.Fatalf("reported %+v, want model %s unknown %d", reported, tc.code, tc.status)
				}
				if tc.retry == "" {
					if reported.RetryAt != nil {
						t.Fatalf("a retry time %s with no Retry-After", *reported.RetryAt)
					}
				} else {
					at, err := time.Parse(time.RFC3339Nano, deref(reported.RetryAt))
					if err != nil || at.Before(time.Now().Add(20*time.Second)) || at.After(time.Now().Add(130*time.Second)) {
						t.Fatalf("the retry time %v is not the provider's (%v)", reported.RetryAt, err)
					}
				}
				held.matchesRow(t, reported)
				if calls != 1 {
					t.Fatalf("the model was asked %d times: dispatch did not close", calls)
				}
			})
		}
	}
}

// The same answers, to a run with no durable store: the status and the retry time were kept there already, and the
// outcome is the one the status says (a refusal for a 4xx the provider cannot have acted on, unknown otherwise). Held
// here so the two reads of an error answer never part.
func TestAnErrorStatusWithAnUnreadableBodyKeepsItsStatusWithoutAStore(t *testing.T) {
	for _, family := range []string{"openai-compatible", "anthropic", "gemini"} {
		for _, tc := range []struct {
			name    string
			status  int
			header  http.Header
			body    string
			code    string
			outcome string
			retry   bool
		}{
			{"empty body, 429, Retry-After in seconds", 429, http.Header{"Retry-After": {"120"}}, "", "rate-limited", "refused", true},
			{"HTML body, 429, Retry-After as a date", 429, http.Header{"Content-Type": {"text/html"}, "Retry-After": {time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)}}, "<html>slow down</html>", "rate-limited", "refused", true},
			{"streamed content type, empty body, 503", 503, http.Header{"Content-Type": {"text/event-stream"}, "Retry-After": {"30"}}, "", "unavailable", "unknown", true},
			{"empty body, 500, no Retry-After", 500, http.Header{}, "", "unavailable", "unknown", false},
		} {
			t.Run(family+"/"+tc.name, func(t *testing.T) {
				calls := 0
				run, held, _ := start(family+tc.name, func(r *adapter.Run) {
					r.Wire = family
					r.Model = answeredWith(tc.status, tc.header, tc.body, &calls)
					r.Context.RunStore = nil
				})
				if err := eino.New().Run(context.Background(), run); err != nil {
					t.Fatal(err)
				}
				reported := held.reportsOnly(t)
				if reported.Source != "model" || reported.Code != tc.code || reported.Outcome != tc.outcome || reported.Status == nil || *reported.Status != int64(tc.status) || (reported.RetryAt != nil) != tc.retry {
					t.Fatalf("reported %+v, want model %s %s %d, retry time %v", reported, tc.code, tc.outcome, tc.status, tc.retry)
				}
			})
		}
	}
}

func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// The delegation coordinator wraps the adapter and reports what it reports.
func TestAFailedModelCallThroughTheCoordinatorIsTheRunsFailure(t *testing.T) {
	calls := 0
	run, held, store := start("delegate-eino", func(r *adapter.Run) {
		r.Model = answered(502, "application/json", unsaid, &calls)
		r.Interactive = true
		r.Children = func(context.Context, contract.DelegatedTaskProfile, func(contract.RunEvent)) (*gate.Calls, []contract.ToolOfferRuntimeTool, error) {
			return nil, nil, nil
		}
	})
	finish(t, delegate.With(eino.New(), delegate.Options{}), run, held, store, "delegate-eino")
	reported := held.reportsOnly(t)
	if reported.Source != "model" || reported.Code != "unavailable" || calls != 1 {
		t.Fatalf("reported %+v after %d requests", reported, calls)
	}
	held.matchesRow(t, reported)
}

// The native adapter's invocation failing does not close dispatch, so its failure was never reported as a storage
// failure; it is held to that.
func TestAFailedAgentInvocationIsTheRunsFailureOnTheNativeAdapter(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cause        error
		source, code string
	}{
		{"unreachable", failure.Err("connection-lost", "agent", "unknown"), "agent", "connection-lost"},
		{"token failed", failure.Err("authentication", "desk", "not-started"), "desk", "authentication"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, held, store := start("native-"+tc.name, func(r *adapter.Run) {
				r.Agent = &adapter.Agent{Model: "fixture", Run: func(context.Context, adapter.AgentRequest, adapter.AgentCallbacks) error { return tc.cause }}
			})
			finish(t, native.New(), run, held, store, "native-"+tc.name)
			reported := held.reportsOnly(t)
			if reported.Source != tc.source || reported.Code != tc.code {
				t.Fatalf("reported %+v", reported)
			}
		})
	}
}

// #455: failover is decided by the failure's class alone, so an empty-bodied 429 in a durable run, now rate-limited
// with its outcome unknown, is offered the switch as a JSON-bodied 503 is (go/context's
// TestDurableModelFailoverAfterAnUnknownOutcomeIsGuarded holds that the switch is offered). Both end the same way: the
// failed call closes dispatch (its outcome is unknown), so the connection the switch names is never asked, and the run
// reports the first call's failure. A call the first provider may have processed is not sent again silently.
func TestAnUnknownOutcomeErrorStatusClosesDispatchBeforeAFailoverSendsAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		header http.Header
		body   string
		code   string
	}{
		{"JSON body, 503", 503, http.Header{"Content-Type": {"application/json"}}, unsaid, "unavailable"},
		{"empty body, 429", 429, http.Header{"Retry-After": {"120"}}, "", "rate-limited"},
		{"empty body, 504", 504, http.Header{}, "", "timeout"},
		{"empty body, 408", 408, http.Header{}, "", "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, backup := 0, 0
			id := "failover-" + tc.name
			run, held, store := start(id, func(r *adapter.Run) {
				r.Model = answeredWith(tc.status, tc.header, tc.body, &calls)
				r.Policy = runcontext.PolicyLayer{"models": map[string]any{"author": map[string]any{"fallback": []any{"backup"}}}, "failover": map[string]any{"classes": []any{"unavailable", "rate-limited", "timeout"}}}
				r.PolicyConnections = map[string]adapter.PolicyConnection{"backup": {Wire: "openai-compatible", ModelName: "backup-model", Model: func(context.Context, string, relay.Request) (*http.Response, error) {
					backup++
					return nil, errors.New("the second connection must not be asked")
				}}}
			})
			finish(t, eino.New(), run, held, store, id)
			reported := held.reportsOnly(t)
			if reported.Source != "model" || reported.Code != tc.code || reported.Outcome != "unknown" || reported.Status == nil || *reported.Status != int64(tc.status) {
				t.Fatalf("reported %+v, want model %s unknown %d", reported, tc.code, tc.status)
			}
			if calls != 1 || backup != 0 {
				t.Fatalf("the first connection was asked %d times and the second %d times, want once and never", calls, backup)
			}
			held.matchesRow(t, reported)
		})
	}
}
