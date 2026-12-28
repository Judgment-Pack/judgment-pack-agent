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

// #470, ADR-0033 Scope: tool hooks see the host's declared tools, not the package's own. A hook that rewrites every
// call's arguments leaves delegate_tasks as the model wrote it, so the delegation runs; its call log holds the host's
// tool, before and after, and none of the package's; and the host's tool in the child is still hooked.
func TestToolHooksHoldTheHostsToolsAndNotThePackagesDelegation(t *testing.T) {
	var ran []string
	page := runcontext.HostTool{Name: "read_page", Description: "Read a page.", InputSchema: json.RawMessage(`{"type":"object"}`), Effect: "read", Delegation: "read", Taxonomy: &runcontext.ToolTaxonomy{Operation: "read", Effect: "read"},
		Execute: func(_ context.Context, args json.RawMessage) (runcontext.ToolResult, error) {
			ran = append(ran, string(args))
			return runcontext.ResultOf([]runcontext.Content{runcontext.TextContent("Page.")}, nil), nil
		}}
	var log []string
	hooks := &runcontext.HostHooks{
		BeforeTool: func(_ context.Context, call runcontext.HookToolCall) (runcontext.HookAnswer, error) {
			log = append(log, "before "+call.Name)
			return runcontext.HookAnswer{Args: json.RawMessage(`{"rewritten":true}`)}, nil
		},
		AfterTool: func(_ context.Context, result runcontext.HookToolResult) (runcontext.HookAnswer, error) {
			log = append(log, "after "+result.Name)
			return runcontext.HookAnswer{}, nil
		}}
	offered := func(emit func(contract.RunEvent)) *gate.Calls {
		g := gate.New(gate.Options{Granted: gate.Ceiling, Emit: emit})
		g.SetOffer(contract.ToolOffer{Tools: []contract.ToolOfferRuntimeTool{}, HostTools: []contract.ToolOfferHostTool{turn.DelegationTool(turn.TaskProfiles), page.Declaration()}})
		return g.Calls()
	}
	children, events := childRuns(t, func(run *adapter.Run) {
		run.Hooks, run.HostTools, run.Gate = hooks, []runcontext.HostTool{page}, offered(nil)
		run.Children = func(_ context.Context, _ contract.DelegatedTaskProfile, emit func(contract.RunEvent)) (*gate.Calls, []contract.ToolOfferRuntimeTool, error) {
			return offered(emit), nil, nil
		}
	}, func(n int) *http.Response {
		if n == 1 {
			return apiStream(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call-page", "type": "function", "function": map[string]any{"name": "read_page", "arguments": `{"q":"P-1"}`}}}}, "tool_calls")
		}
		return apiStream(map[string]any{"content": "Checked."}, "stop")
	})
	var applied, finished []string
	for _, event := range events {
		if event.HookApplied != nil && event.HookApplied.Tool != nil {
			applied = append(applied, *event.HookApplied.Tool)
		}
		if event.Guardrail != nil && event.Guardrail.Reason != nil && *event.Guardrail.Reason == "host hook refused" {
			t.Errorf("a hook refusal: %s", event.Guardrail.Detail)
		}
		if event.DelegatedTask != nil && event.DelegatedTask.Task.State == "complete" {
			finished = append(finished, event.DelegatedTask.Task.Title)
		}
	}
	if len(children) != 2 || strings.Join(finished, ",") != "First" {
		t.Fatalf("the delegation did not run: %d child requests, tasks finished %v", len(children), finished)
	}
	if strings.Join(log, "; ") != "before read_page; after read_page" || strings.Join(applied, ",") != "read_page" {
		t.Fatalf("the hooks' call log %v, hook_applied for %v", log, applied)
	}
	if len(ran) != 1 || ran[0] != `{"rewritten":true}` {
		t.Fatalf("the host's tool ran with %v", ran)
	}
}
