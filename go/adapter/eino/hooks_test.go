package eino_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/wire"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// #375 review HIGH 1: the host's before-model hook runs before the adapter's own request shaping, so a hook that raises
// the output limit is clamped to the ceiling, and one that adds a reasoning block a fallback connection strips has it
// stripped again.
func TestHookChangedRequestIsConvertedAndClampedAfterTheHook(t *testing.T) {
	for _, family := range []string{"openai-compatible", "anthropic"} {
		t.Run(family, func(t *testing.T) {
			hooked, primary, backup := 0, 0, 0
			run := &adapter.Run{Wire: family, ModelName: "primary-model", Thinking: "off", Prompt: "Answer briefly.", AllowConversation: true, Critic: "off", RequestOutputCeiling: 1, Context: &runcontext.Input{Connection: "primary", CurrentRequest: &runcontext.CurrentRequest{Message: "fixed", Input: "fixed"}}, Policy: runcontext.PolicyLayer{"models": map[string]any{"author": map[string]any{"fallback": []any{"backup"}}}}, Emit: func(contract.RunEvent) {}}
			run.Hooks = &runcontext.HostHooks{BeforeModel: func(_ context.Context, given runcontext.HookModelRequest) (runcontext.HookAnswer, error) {
				hooked++
				var body map[string]any
				if err := json.Unmarshal(given.Body, &body); err != nil {
					return runcontext.HookAnswer{}, err
				}
				body["max_tokens"] = 4096
				if family == "anthropic" {
					body["thinking"] = map[string]any{"type": "enabled", "budget_tokens": 2048}
				} else {
					body["reasoning_effort"] = "high"
				}
				changed, _ := json.Marshal(body)
				return runcontext.HookAnswer{Body: changed}, nil
			}}
			read := func(raw []byte) map[string]json.RawMessage {
				var v map[string]json.RawMessage
				if err := json.Unmarshal(raw, &v); err != nil {
					t.Fatal(err)
				}
				if string(v["max_tokens"]) != "1" {
					t.Fatalf("the hook's output limit was sent unclamped: %s", raw)
				}
				return v
			}
			run.Model = func(_ context.Context, _ string, r relay.Request) (*http.Response, error) {
				primary++
				read(r.Body)
				return &http.Response{StatusCode: 503, Header: http.Header{"Retry-After": []string{"0"}}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
			}
			run.PolicyConnections = map[string]adapter.PolicyConnection{"backup": {Wire: family, ModelName: "backup-model", Model: func(_ context.Context, _ string, r relay.Request) (*http.Response, error) {
				backup++
				body := read(r.Body)
				for _, member := range wire.TierMembers {
					if _, held := body[member]; held {
						t.Fatalf("the fallback connection was sent the hook's %s: %s", member, r.Body)
					}
				}
				if family == "anthropic" {
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"fixed","type":"message","role":"assistant","content":[{"type":"text","text":"P"}],"model":"backup-model","stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))}, nil
				}
				return observationReply("P", nil), nil
			}}}
			if err := eino.New().Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if primary == 0 || backup != 1 || hooked < 2 {
				t.Fatalf("primary=%d backup=%d hooked=%d", primary, backup, hooked)
			}
		})
	}
}

// #375 review MEDIUM 4: a request the durable writer stored is sent again as stored on a resume; the hook is not run
// for it and nothing new is recorded for it.
func TestHookIsNotRunOnAResentStoredRequest(t *testing.T) {
	store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
	hooked := 0
	hooks := &runcontext.HostHooks{BeforeModel: func(_ context.Context, given runcontext.HookModelRequest) (runcontext.HookAnswer, error) {
		hooked++
		var body map[string]any
		if err := json.Unmarshal(given.Body, &body); err != nil {
			return runcontext.HookAnswer{}, err
		}
		body["user"] = "hooked-" + string(rune('0'+hooked))
		changed, _ := json.Marshal(body)
		return runcontext.HookAnswer{Body: changed}, nil
	}}
	var sent [][]byte
	first := observationRun(store)
	first.Hooks = hooks
	first.Model = func(_ context.Context, _ string, r relay.Request) (*http.Response, error) {
		sent = append(sent, append([]byte(nil), r.Body...))
		return nil, errors.New("connection lost after dispatch")
	}
	_ = eino.New().Run(context.Background(), first)
	if len(sent) != 1 || hooked != 1 || !strings.Contains(string(sent[0]), `"hooked-1"`) {
		t.Fatalf("the first run sent %d, hooked %d", len(sent), hooked)
	}
	var applied int
	hookedAtResend := -1
	second := observationRun(store)
	second.Hooks = hooks
	second.Context.RunStore.Resume = true
	second.Emit = func(event contract.RunEvent) {
		if event.HookApplied != nil {
			applied++
		}
	}
	second.Model = func(_ context.Context, _ string, r relay.Request) (*http.Response, error) {
		if hookedAtResend < 0 {
			hookedAtResend = hooked
		}
		sent = append(sent, append([]byte(nil), r.Body...))
		return observationReply("P", nil), nil
	}
	if err := eino.New().Run(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	if len(sent) < 2 || string(sent[1]) != string(sent[0]) || hookedAtResend != 1 || applied != hooked-1 {
		t.Fatalf("resent %s for %s; hooked %d before the resend, %d in all; %d hook_applied on the resume", sent[1:], sent[0], hookedAtResend, hooked, applied)
	}
}
