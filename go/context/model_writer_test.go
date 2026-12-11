package runcontext

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/wire"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDurableModelHandleIsClaimBoundAndOneUse(t *testing.T) {
	for _, mode := range []string{"wrong-writer", "wrong-scope", "forged-copy", "duplicate", "stale-resume"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			store := NewMemoryRunStore(MemoryRunStoreOptions{})
			writer, binding := writerFixture(t, store, "model-handle", false)
			handle, err := beginDurableModel(ctx, binding, "source", "fixture", []byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if writer.Checkpoint().Durable.Dispatches[0].State != "claimed" {
				t.Fatal("begin promoted claim")
			}
			target := binding
			given := handle
			switch mode {
			case "wrong-writer":
				_, target = writerFixture(t, NewMemoryRunStore(MemoryRunStoreOptions{}), "other-writer", false)
			case "wrong-scope":
				copy := *binding
				copy.Scope.Role = "critic"
				target = &copy
			case "forged-copy":
				copy := *handle
				given = &copy
			case "duplicate":
				if err = finishDurableModel(ctx, binding, handle, nil, false); err != nil {
					t.Fatal(err)
				}
			case "stale-resume":
				_, target = writerFixture(t, store, "model-handle", true)
			}
			if err = finishDurableModel(ctx, target, given, nil, false); err == nil {
				t.Fatal("invalid completion authority accepted")
			}
			if !target.Writer.Failed() {
				t.Fatal("invalid completion did not stop writer")
			}
		})
	}
}
func TestDurableModelFinishAcknowledgementKeepsUnknownHostBarrier(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	writer, binding := writerFixture(t, store, "pending-model-host", false)
	calls := 0
	_, err := InvokeDurable(ctx, binding, "host", "source", "write", []byte(`{}`), false, func([]byte) (ToolResult, error) { calls++; return ToolResult{}, errors.New("unknown host outcome") }, nil, nil)
	if err == nil {
		t.Fatal("host fixture did not fail")
	}
	handle, err := beginDurableModel(ctx, binding, "source", "fixture", []byte(`{"body":"exact"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = finishDurableModel(ctx, binding, handle, errors.New("incomplete model"), false); err != nil {
		t.Fatal(err)
	}
	_, resumed := writerFixture(t, store, writer.ID, true)
	_, err = InvokeDurable(ctx, resumed, "host", "source", "write", []byte(`{}`), false, func([]byte) (ToolResult, error) { calls++; return ToolResult{}, nil }, nil, nil)
	var unknown *HostOutcomeUnknown
	if !errors.As(err, &unknown) || calls != 1 {
		t.Fatal("model recovery cleared unresolved non-read host barrier")
	}
}

func TestDurableModelRestoreDistinguishesVerifiedRefusalFromUnknown(t *testing.T) {
	for _, mode := range []string{"verified-refusal", "pending", "unverified-refusal", "malformed-refusal"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			store := NewMemoryRunStore(MemoryRunStoreOptions{})
			writer, binding := writerFixture(t, store, "model-restore", false)
			original := []byte(`{"request":"old"}`)
			later := []byte(`{"request":"later"}`)
			if mode == "verified-refusal" || mode == "malformed-refusal" {
				body := `{"error":{"code":"rate_limit_exceeded"}}`
				if mode == "malformed-refusal" {
					body = `{"error":`
				}
				response, err := InvokeDurableModel(ctx, binding, "source", "fixture", original, func([]byte) (*http.Response, error) {
					return &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
				}, func(response *http.Response) error {
					return wire.QuarantineDurableResponse(ctx, wire.OpenAICompatible, response)
				})
				if mode == "verified-refusal" {
					if err != nil || response == nil {
						t.Fatal("verified refusal not delivered after acknowledgement")
					}
				} else if err == nil {
					t.Fatal("malformed refusal accepted")
				}
			} else {
				handle, err := beginDurableModel(ctx, binding, "source", "fixture", original)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "unverified-refusal" {
					f := failure.New("rate-limited", "model", "refused")
					status := int64(429)
					f.Status = &status
					if err = finishDurableModel(ctx, binding, handle, failure.NewError(f), false); err != nil {
						t.Fatal(err)
					}
				}
			}
			_, resumed := writerFixture(t, store, writer.ID, true)
			prepared, err := PrepareDurableRequest(resumed, "model", "source", "fixture", later)
			if err != nil {
				t.Fatal(err)
			}
			cp := resumed.Writer.Checkpoint()
			row := cp.Durable.Dispatches[0]
			if mode == "verified-refusal" {
				if string(prepared) != string(later) || RecoveringDurableRequest(resumed, "model") || row.State != "result" || row.Failure == nil || row.Failure.Outcome != "refused" {
					t.Fatal("known refusal substituted old request or lost failure evidence")
				}
			} else if string(prepared) != string(original) || !RecoveringDurableRequest(resumed, "model") {
				t.Fatal("unknown model stopped retaining original identity")
			}
		})
	}
}

func TestDurableModelUnresolvedNonReadModelNeverReplays(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	writer, binding := writerFixture(t, store, "nonread-model", false)
	_, err := InvokeDurable(ctx, binding, "model", "source", "fixture", []byte(`{}`), false, func([]byte) (int, error) { return 0, errors.New("unresolved non-read model") }, nil, nil)
	if err == nil {
		t.Fatal("fixture did not fail")
	}
	_, next := writerFixture(t, store, writer.ID, true)
	calls := 0
	_, err = InvokeDurableModel(ctx, next, "source", "fixture", []byte(`{}`), func([]byte) (*http.Response, error) { calls++; return nil, nil }, func(*http.Response) error { return nil })
	var unknown *HostOutcomeUnknown
	if !errors.As(err, &unknown) || calls != 0 {
		t.Fatal("unresolved non-read model dispatched again")
	}
}

func TestDurableModelRefusalRequiresExactOutcomeAcknowledgement(t *testing.T) {
	for _, mode := range []string{"missing", "stale", "wrong", "lost"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			memory := NewMemoryRunStore(MemoryRunStoreOptions{})
			armed := true
			store := writerReceiptStore{RunStore: memory, write: func(ctx context.Context, in RunCommit) (RunReceipt, error) {
				receipt, err := memory.Commit(ctx, in)
				if err != nil {
					return receipt, err
				}
				var cp struct{ Durable DurableBook }
				if err = json.Unmarshal(in.Checkpoint, &cp); err != nil {
					return receipt, err
				}
				if armed && len(cp.Durable.Dispatches) > 0 && cp.Durable.Dispatches[0].State == "result" {
					armed = false
					switch mode {
					case "missing":
						return RunReceipt{}, nil
					case "stale":
						receipt.Revision = in.ExpectedRevision
					case "wrong":
						receipt.CommitID = "other-commit"
					case "lost":
						return RunReceipt{}, errors.New("private acknowledgement detail")
					}
				}
				return receipt, nil
			}}
			writer, binding := writerFixture(t, store, "refusal-ack", false)
			calls := 0
			execute := func([]byte) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit_exceeded"}}`))}, nil
			}
			verify := func(response *http.Response) error {
				return wire.QuarantineDurableResponse(ctx, wire.OpenAICompatible, response)
			}
			response, err := InvokeDurableModel(ctx, binding, "source", "fixture", []byte(`{}`), execute, verify)
			var unknown *StorageOutcomeUnknown
			if response != nil || !errors.As(err, &unknown) || !writer.Failed() {
				t.Fatal("unacknowledged refusal escaped quarantine")
			}
			if writer.Checkpoint().Durable.Dispatches[0].State != "claimed" {
				t.Fatal("unacknowledged result became local completion authority")
			}
			_, again := InvokeDurableModel(ctx, binding, "source", "fixture", []byte(`{}`), execute, verify)
			if !errors.As(again, &unknown) || calls != 1 {
				t.Fatal("unacknowledged refusal permitted retry")
			}
		})
	}
}

func TestDurableModelGenericReturnIsNotTerminalEvidence(t *testing.T) {
	for _, mode := range []string{"headers", "iterator-return"} {
		t.Run(mode, func(t *testing.T) {
			writer, binding := writerFixture(t, NewMemoryRunStore(MemoryRunStoreOptions{}), "generic-return", false)
			_, err := InvokeDurable(context.Background(), binding, "model", "source", "fixture", []byte(`{}`), true, func([]byte) (any, error) {
				if mode == "headers" {
					return &http.Response{StatusCode: 200}, nil
				}
				return struct{ Done bool }{true}, nil
			}, nil, nil)
			if err == nil || writer.Checkpoint().Durable.Dispatches[0].State != "unknown" {
				t.Fatal("ordinary host/iterator return promoted a model claim")
			}
		})
	}
}

// #455: the retry wrapper offers the switch for the failure's class alone, so an empty-bodied 429, 408 or 504 in a
// durable run (rate-limited or timeout, its outcome unknown) is offered it as a JSON-bodied 503 is. The failed call
// has closed dispatch, so the second send is refused before the second connection is asked: a call the first provider
// may have processed is never sent again silently. The two paths behave alike, each through the real durable call.
func TestDurableModelFailoverAfterAnUnknownOutcomeIsGuarded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"JSON body, 503", 503, `{"error":{"message":"not available"}}`, "unavailable"},
		{"empty body, 429", 429, "", "rate-limited"},
		{"empty body, 408", 408, "", "timeout"},
		{"empty body, 504", 504, "", "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			writer, binding := writerFixture(t, NewMemoryRunStore(MemoryRunStoreOptions{}), "failover-"+tc.name, false)
			asked, offered, switched := 0, 0, 0
			call := wire.ModelCall(func(ctx context.Context, suffix string, request wire.ModelRequest) (*http.Response, error) {
				return InvokeDurableModel(ctx, binding, "source", "fixture", []byte(`{}`), func([]byte) (*http.Response, error) {
					asked++
					return &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				}, func(response *http.Response) error {
					return wire.QuarantineDurableResponse(ctx, wire.OpenAICompatible, response)
				})
			})
			retrying := wire.RetryingCall(call, wire.RetryOptions{
				Fallback: func(reason string) (string, string, bool) {
					offered++
					if reason != tc.code {
						t.Fatalf("the switch was offered for %s, want %s", reason, tc.code)
					}
					return "first", "second", true
				},
				OnSwitch: func(string, string, string) error { switched++; return nil },
			})
			response, err := retrying(ctx, "", wire.ModelRequest{})
			if response != nil || err == nil {
				t.Fatal("a failed durable call was answered")
			}
			if offered != 1 || switched != 1 || asked != 1 {
				t.Fatalf("the switch was offered %d times, taken %d times and the model asked %d times, want 1, 1 and 1", offered, switched, asked)
			}
			if !writer.Failed() {
				t.Fatal("dispatch stayed open after a call whose outcome is unknown")
			}
			if state := writer.Checkpoint().Durable.Dispatches[0].State; state != "unknown" {
				t.Fatalf("the dispatch row is %q, want unknown", state)
			}
		})
	}
}

// #455: an error answer that is no verified refusal never closes dispatch as one: a 4xx with no readable body leaves its
// dispatch unknown, as a 5xx does, and nothing after it is sent; a JSON error object of the same status is a verified
// refusal, a result, and dispatch stays open.
func TestDurableModelUnverifiedClientErrorDoesNotCloseDispatchAsRefused(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 413, 422} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			ctx := context.Background()
			writer, binding := writerFixture(t, NewMemoryRunStore(MemoryRunStoreOptions{}), "unverified", false)
			calls := 0
			execute := func([]byte) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			verify := func(response *http.Response) error {
				return wire.QuarantineDurableResponse(ctx, wire.OpenAICompatible, response)
			}
			response, err := InvokeDurableModel(ctx, binding, "source", "fixture", []byte(`{}`), execute, verify)
			f := failure.Normalize(err, "model", time.Now())
			if response != nil || err == nil || f.Outcome != "unknown" || f.Status == nil || *f.Status != int64(status) {
				t.Fatalf("an unverified %d was answered or not unknown: %v %+v", status, response, f)
			}
			if state := writer.Checkpoint().Durable.Dispatches[0].State; state != "unknown" || !writer.Failed() {
				t.Fatalf("the dispatch row is %q and dispatch closed is %v, want unknown and closed", state, writer.Failed())
			}
			if _, again := InvokeDurableModel(ctx, binding, "source", "fixture", []byte(`{}`), execute, verify); again == nil || calls != 1 {
				t.Fatalf("dispatch stayed open after an unverified %d: %d calls", status, calls)
			}
		})
	}
	t.Run("a verified refusal of the same status", func(t *testing.T) {
		ctx := context.Background()
		writer, binding := writerFixture(t, NewMemoryRunStore(MemoryRunStoreOptions{}), "verified", false)
		execute := func([]byte) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit_exceeded"}}`))}, nil
		}
		response, err := InvokeDurableModel(ctx, binding, "source", "fixture", []byte(`{}`), execute, func(response *http.Response) error {
			return wire.QuarantineDurableResponse(ctx, wire.OpenAICompatible, response)
		})
		if err != nil || response == nil || response.StatusCode != 429 || writer.Failed() || writer.Checkpoint().Durable.Dispatches[0].State != "result" {
			t.Fatalf("a verified refusal closed dispatch or was lost: %v %v", response, err)
		}
	})
}
