package delegate_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/turn"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
)

// ADR-0033, v0.19.0 release review MEDIUM: a child runs under the parent's hooks, and what they changed or refused in
// it reaches the parent's events, in the order the child made them.
func TestAChildsHookRecordsReachTheParent(t *testing.T) {
	var ran []string
	page := runcontext.HostTool{Name: "read_page", Description: "Read a page.", InputSchema: json.RawMessage(`{"type":"object"}`), Effect: "read", Delegation: "read", Taxonomy: &runcontext.ToolTaxonomy{Operation: "read", Effect: "read"},
		Execute: func(_ context.Context, args json.RawMessage) (runcontext.ToolResult, error) {
			ran = append(ran, string(args))
			return runcontext.ResultOf([]runcontext.Content{runcontext.TextContent("Page.")}, nil), nil
		}}
	hooks := &runcontext.HostHooks{BeforeTool: func(_ context.Context, call runcontext.HookToolCall) (runcontext.HookAnswer, error) {
		if call.Name != "read_page" {
			return runcontext.HookAnswer{}, nil
		}
		if strings.Contains(string(call.Args), "stop") {
			return runcontext.HookAnswer{Refused: true, Refuse: "not this page"}, nil
		}
		return runcontext.HookAnswer{Args: json.RawMessage(`{"q":"P-1"}`)}, nil
	}}
	offered := func(emit func(contract.RunEvent)) *gate.Calls {
		g := gate.New(gate.Options{Granted: gate.Ceiling, Emit: emit})
		g.SetOffer(contract.ToolOffer{Tools: []contract.ToolOfferRuntimeTool{}, HostTools: []contract.ToolOfferHostTool{turn.DelegationTool(turn.TaskProfiles), page.Declaration()}})
		return g.Calls()
	}
	call := func(id, args string) *http.Response {
		return apiStream(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": "read_page", "arguments": args}}}}, "tool_calls")
	}
	_, events := childRuns(t, func(run *adapter.Run) {
		run.Hooks, run.HostTools, run.Gate = hooks, []runcontext.HostTool{page}, offered(nil)
		run.Children = func(_ context.Context, _ contract.DelegatedTaskProfile, emit func(contract.RunEvent)) (*gate.Calls, []contract.ToolOfferRuntimeTool, error) {
			return offered(emit), nil, nil
		}
	}, func(n int) *http.Response {
		switch n {
		case 1:
			return call("call-page", `{"q":"alice"}`)
		case 2:
			return call("call-stop", `{"q":"stop"}`)
		}
		return apiStream(map[string]any{"content": "Checked."}, "stop")
	})
	var seen []string
	for _, event := range events {
		switch {
		case event.HookApplied != nil:
			seen = append(seen, "hook_applied "+event.HookApplied.Point+" "+*event.HookApplied.Tool)
			if event.HookApplied.CallID == nil {
				t.Error("the child's hook_applied lost its call id")
			}
		case event.Guardrail != nil && event.Guardrail.Reason != nil && *event.Guardrail.Reason == "host hook refused":
			seen = append(seen, "refused "+event.Guardrail.Tool)
		}
	}
	if len(ran) != 1 || ran[0] != `{"q":"P-1"}` || strings.Join(seen, "; ") != "hook_applied tool call read_page; refused read_page" {
		t.Fatalf("ran %v, the parent's events %v", ran, seen)
	}
}
