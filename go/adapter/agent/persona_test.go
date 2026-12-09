package agent_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/agent"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/turn"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
)

// The persona and the tool families a run leaves out, on the agent capability (agent#412, agent#413,
// agent#419): the request the invocation is given, and a call to a tool left out.

// leftOutProbes is one call to a tool of each family, and what the refusal of it says: the sentence of
// the unoffered path.
var leftOutProbes = map[string]struct{ tool, args, refusal string }{
	"edits":    {"propose_edit", `{"document":"x","find":"a","replace":"b"}`, runcontext.LeftOutRefusal("propose_edit")},
	"remember": {"remember", `{"content":"a fact"}`, gate.UnofferedRefusal(runcontext.LeftOutRefusal("remember"))},
	"review":   {"request_review", `{"reason":"look again"}`, gate.UnofferedRefusal(runcontext.ReviewRefusal("left-out"))},
	"plan":     {"update_plan", `{"explanation":"Inspect.","plan":[{"step":"Inspect","status":"pending"}]}`, "update_plan is not one of the tools this assistant may call"},
	"budget":   {"request_budget_increase", `{"reason":"more","nextStep":"finish"}`, "request_budget_increase is not one of the tools this assistant may call"},
	"history":  {"read_window", `{"id":"x"}`, gate.UnofferedRefusal(runcontext.LeftOutRefusal("read_window"))},
}

// agentOffered is whether the invocation's request offers the built-in tool, under its name or an alias.
func agentOffered(request adapter.AgentRequest, name string) bool {
	for _, tool := range request.Tools {
		if tool.Name == name || strings.HasPrefix(tool.Description, name+":") {
			return true
		}
	}
	return false
}

// agentConversation runs one conversation on the agent capability: the script is the invocation, given
// its request and callbacks; the requests it saw and the run's events come back.
func agentConversation(t *testing.T, mutate func(*adapter.Run), script func(adapter.AgentRequest, adapter.AgentCallbacks) error) ([]adapter.AgentRequest, []contract.RunEvent) {
	t.Helper()
	var mu sync.Mutex
	var events []contract.RunEvent
	var requests []adapter.AgentRequest
	emit := func(event contract.RunEvent) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}
	g := gate.New(gate.Options{Runtime: emptyRuntime, Granted: gate.Ceiling, Emit: emit})
	// The gate's offer holds request_review as the host declares it, unless the run leaves it out.
	probe := &adapter.Run{}
	if mutate != nil {
		mutate(probe)
	}
	var review []contract.ToolOfferHostTool
	if !slices.Contains(probe.LeaveOutTools, "review") {
		review = runcontext.OfferedReviewTool(runcontext.Session{}, runcontext.Defaults)
	}
	offer, err := g.Open(context.Background(), review)
	if err != nil {
		t.Fatal(err)
	}
	run := &adapter.Run{ModelName: "agent-model", Gate: g.Calls(), Tools: offer.Tools, Prompt: "Say hello.", AllowConversation: true, Emit: emit,
		Context: &runcontext.Input{CurrentRequest: &runcontext.CurrentRequest{Message: "Say hello.", Input: "Say hello."}},
		EnrollContext: func(_ context.Context, offered adapter.ContextOffer) error {
			return g.EnrollContext(offered.ID, offered.HostTools)
		},
		Agent: &adapter.Agent{Model: "agent-model", Run: func(ctx context.Context, request adapter.AgentRequest, callbacks adapter.AgentCallbacks) error {
			mu.Lock()
			requests = append(requests, request)
			mu.Unlock()
			if script != nil {
				if err := script(request, callbacks); err != nil {
					return err
				}
			}
			return callbacks.Event(ctx, adapter.AgentEvent{Type: "message", ID: "final", Text: "Hello.", Phase: "final"})
		}}}
	if mutate != nil {
		mutate(run)
	}
	if err := agent.New().Run(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return requests, events
}

func TestTheAgentRouteOffersTodaysToolsAndSystemTextWithNothingLeftOut(t *testing.T) {
	today, _ := agentConversation(t, nil, nil)
	if len(today) != 1 {
		t.Fatalf("invocations: %d", len(today))
	}
	for family, probe := range leftOutProbes {
		if !agentOffered(today[0], probe.tool) {
			t.Errorf("%s: %s is not offered by default", family, probe.tool)
		}
	}
	if !strings.HasPrefix(today[0].Instructions, turn.ConversationSystem) || !strings.Contains(today[0].Prompt, runcontext.ExecutionInstructions) {
		t.Fatalf("the default instructions or execution paragraph changed: %.200s", today[0].Instructions)
	}
	for _, set := range [][]string{nil, {}} {
		again, _ := agentConversation(t, func(run *adapter.Run) { run.LeaveOutTools = set }, nil)
		if len(again) != 1 || again[0].Instructions != today[0].Instructions || again[0].Prompt != today[0].Prompt || len(again[0].Tools) != len(today[0].Tools) {
			t.Fatal("an empty LeaveOutTools changed the invocation")
		}
	}
	// The host persona replaces the persona line and nothing else.
	host, _ := agentConversation(t, func(run *adapter.Run) { run.Persona = "host" }, nil)
	if host[0].Instructions != strings.Replace(today[0].Instructions, turn.ConversationSystem, turn.HostSystem, 1) || host[0].Prompt != today[0].Prompt || len(host[0].Tools) != len(today[0].Tools) {
		t.Fatalf("the host persona changed more than the persona line: %.200s", host[0].Instructions)
	}
}

func TestACallOnTheAgentRouteToAToolLeftOutIsRefusedAsUnoffered(t *testing.T) {
	today, _ := agentConversation(t, nil, nil)
	for family, probe := range leftOutProbes {
		var answer adapter.AgentToolAnswer
		requests, events := agentConversation(t, func(run *adapter.Run) { run.LeaveOutTools = []string{family} }, func(request adapter.AgentRequest, callbacks adapter.AgentCallbacks) error {
			var err error
			answer, err = callbacks.Tool(context.Background(), adapter.AgentToolCall{ID: "call-1", Name: probe.tool, Arguments: json.RawMessage(probe.args)})
			return err
		})
		if len(requests) == 0 {
			for _, event := range events {
				if event.Error != nil {
					t.Fatalf("%s left out: the run failed: %+v %+v", family, event.Error, event.Error.Failure)
				}
			}
			t.Fatalf("%s left out: no invocation", family)
		}
		if agentOffered(requests[0], probe.tool) {
			t.Errorf("%s left out, and %s is offered", family, probe.tool)
		}
		for other, held := range leftOutProbes {
			if other != family && agentOffered(today[0], held.tool) && !agentOffered(requests[0], held.tool) {
				t.Errorf("%s left out took %s with it", family, held.tool)
			}
		}
		if has := strings.Contains(requests[0].Prompt+requests[0].Instructions, "TASK EXECUTION"); has == (family == "plan") {
			t.Errorf("%s left out: the TASK EXECUTION paragraph present=%v", family, has)
		}
		if family == "budget" && strings.Contains(requests[0].Prompt+requests[0].Instructions, "request_budget_increase") {
			t.Error("budget left out, and the guidance still names request_budget_increase")
		}
		if !answer.IsError || !strings.Contains(answer.Text, probe.refusal) {
			t.Errorf("%s left out: %s answered %q (error %v), want %q", family, probe.tool, answer.Text, answer.IsError, probe.refusal)
		}
		for _, event := range events {
			if r := event.ToolResult; r != nil && r.Name == probe.tool && !r.IsError {
				t.Errorf("%s left out, and %s ran", family, probe.tool)
			}
		}
	}
}

// agent#430: a run that leaves the history readers out of the author's offer still gives the critic
// read_window and search, drawn from every tool the run holds rather than from the author's offer.
func TestTheCriticKeepsItsReadersWhenTheHistoryFamilyIsLeftOut(t *testing.T) {
	for _, left := range [][]string{nil, {"history"}} {
		var sent []adapter.AgentRequest
		g := gate.New(gate.Options{Runtime: emptyRuntime, Granted: gate.Ceiling})
		offer, err := g.Open(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		run := &adapter.Run{ModelName: "connected", Prompt: "Draft a pack.", TestPrompt: "Review the pack.", Critic: "on", LeaveOutTools: left, Gate: g.Calls(), Tools: offer.Tools, Emit: func(contract.RunEvent) {},
			Context: &runcontext.Input{CurrentRequest: &runcontext.CurrentRequest{Message: "Draft a pack.", Input: "Draft a pack."}},
			Agent: &adapter.Agent{Model: "connected", Run: func(ctx context.Context, r adapter.AgentRequest, cb adapter.AgentCallbacks) error {
				sent = append(sent, r)
				text := "No counterexample found."
				if r.Phase == "author" {
					text = "```json\n{\"proposal\":{\"document\":{\"id\":\"pack\"},\"unknowns\":[]}}\n```"
				}
				return cb.Event(ctx, adapter.AgentEvent{Type: "message", ID: "reply", Text: text, Phase: "final"})
			}}}
		if err := agent.New().Run(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		if len(sent) != 2 || sent[0].Phase != "author" || sent[1].Phase != "critic" {
			t.Fatalf("left %v: %d invocations", left, len(sent))
		}
		for _, name := range gate.CriticReaders {
			if !agentOffered(sent[1], name) {
				t.Errorf("left %v: the critic is not offered %s", left, name)
			}
		}
		for _, name := range runcontext.HistoryReaders {
			if agentOffered(sent[0], name) == (len(left) > 0) {
				t.Errorf("left %v: the author's offer of %s is %v", left, name, len(left) == 0)
			}
		}
	}
}

// historySequence is what a run's stream says of one call to name, in order: the call, the guardrail, the result.
func historySequence(events []contract.RunEvent, name string) []string {
	var out []string
	for _, event := range events {
		switch {
		case event.ToolCall != nil && event.ToolCall.Name == name:
			out = append(out, "tool_call")
		case event.Guardrail != nil && event.Guardrail.Tool == name:
			out = append(out, "guardrail "+event.Guardrail.Action+": "+event.Guardrail.Detail)
			if event.Guardrail.Reason != nil {
				out = append(out, "reason "+*event.Guardrail.Reason)
			}
		case event.ToolResult != nil && event.ToolResult.Name == name:
			out = append(out, "tool_result")
		}
	}
	return out
}

// agent#434: the author's call to a history reader left out puts a guardrail refused on the stream between the
// call and its result, as every TypeScript engine does and as the other families left out do.
func TestACallToAHistoryReaderLeftOutEarnsItsGuardrailBetweenTheCallAndTheResult(t *testing.T) {
	for _, name := range runcontext.HistoryReaders {
		_, events := agentConversation(t, func(run *adapter.Run) { run.LeaveOutTools = []string{"history"} }, func(request adapter.AgentRequest, callbacks adapter.AgentCallbacks) error {
			_, err := callbacks.Tool(context.Background(), adapter.AgentToolCall{ID: "call-1", Name: name, Arguments: json.RawMessage(`{"id":"x"}`)})
			return err
		})
		want := []string{"tool_call", "guardrail refused: " + runcontext.LeftOutRefusal(name), "tool_result"}
		if got := historySequence(events, name); !slices.Equal(got, want) {
			t.Errorf("%s: the stream says %q, want %q", name, got, want)
		}
	}
}
