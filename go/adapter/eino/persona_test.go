package eino_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/turn"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// asked is one model request as these tests read it: the system text and the names offered.
type asked struct {
	system string
	tools  map[string]bool
	body   string
}

// conversation runs one scripted conversation (agent#412, agent#413): script answers each request in
// turn, and the requests and the run's events come back.
func conversation(t *testing.T, mutate func(*adapter.Run), script func(n int, request asked) *http.Response) ([]asked, []contract.RunEvent) {
	t.Helper()
	requests := []asked{}
	events := []contract.RunEvent{}
	run := &adapter.Run{Wire: "openai-compatible", ModelName: "fixture", Thinking: "off", Prompt: "Say hello.", AllowConversation: true,
		Context: &runcontext.Input{CurrentRequest: &runcontext.CurrentRequest{Message: "Say hello.", Input: "Say hello."}},
		Emit:    func(e contract.RunEvent) { events = append(events, e) }}
	run.HostTools = []runcontext.HostTool{{Name: "lookup", Description: "Read one value.", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`), Effect: "read", Taxonomy: &runcontext.ToolTaxonomy{Operation: "read", Effect: "read"},
		Execute: func(context.Context, json.RawMessage) (runcontext.ToolResult, error) {
			return runcontext.Answer(runcontext.ObjectOf("value", runcontext.String("one"))), nil
		}}}
	g := gate.New(gate.Options{})
	g.SetOffer(contract.ToolOffer{})
	run.Gate = g.Calls()
	run.EnrollContext = func(_ context.Context, offered adapter.ContextOffer) error {
		return g.EnrollContext(offered.ID, offered.HostTools)
	}
	if mutate != nil {
		mutate(run)
	}
	run.Model = func(_ context.Context, _ string, r relay.Request) (*http.Response, error) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		request := asked{tools: map[string]bool{}, body: string(r.Body)}
		for _, tool := range body.Tools {
			request.tools[tool.Function.Name] = true
		}
		for _, message := range body.Messages {
			var text string
			if message.Role == "system" && json.Unmarshal(message.Content, &text) == nil {
				request.system = text
				break
			}
		}
		requests = append(requests, request)
		return script(len(requests), request), nil
	}
	_ = eino.New().Run(context.Background(), run)
	return requests, events
}

func say(string) func(int, asked) *http.Response {
	return func(int, asked) *http.Response { return observationReply("Hello.", nil) }
}

func call(name, args string) *http.Response {
	return observationReply("", []any{map[string]any{"index": 0, "id": "call-1", "type": "function", "function": map[string]any{"name": name, "arguments": args}}})
}

func withProjectInstructions(run *adapter.Run) {
	run.Host = runcontext.HostFuncs{ProjectInstructionsFunc: func(context.Context) (string, error) {
		return "Answer as the help line of a synthetic shop; keep it short.", nil
	}}
}

func TestTheHostPersonaReplacesOnlyTheDeskPersona(t *testing.T) {
	desk, _ := conversation(t, withProjectInstructions, say(""))
	host, _ := conversation(t, func(run *adapter.Run) { withProjectInstructions(run); run.Persona = "host" }, say(""))
	if len(desk) != 1 || len(host) != 1 {
		t.Fatalf("requests: %d and %d", len(desk), len(host))
	}
	// Default: today's persona opens the system text, then the data rule, then the execution paragraph, then the host's part.
	if !strings.HasPrefix(desk[0].system, turn.ConversationSystem+runcontext.DataRule+"\n"+runcontext.ExecutionInstructions) {
		t.Fatalf("the default system text changed: %.200s", desk[0].system)
	}
	// The option: no Desk persona; the neutral line, the data rule, and the project instructions in that order.
	system := host[0].system
	if strings.Contains(system, "judgment-pack desk") || strings.Contains(system, "authoring") || strings.Contains(system, turn.ConversationSystem[:60]) {
		t.Fatalf("the Desk persona is in the host persona's system text: %.300s", system)
	}
	persona, rule, header, text := strings.Index(system, turn.HostSystem), strings.Index(system, runcontext.DataRule), strings.Index(system, runcontext.ProjectInstructionsHeader), strings.Index(system, "Answer as the help line")
	if persona != 0 || !(persona < rule && rule < header && header < text) {
		t.Fatalf("layer order: persona %d, data rule %d, project instructions header %d, text %d", persona, rule, header, text)
	}
	// Everything else is the default's, byte for byte.
	if strings.Replace(desk[0].system, turn.ConversationSystem, turn.HostSystem, 1) != system {
		t.Fatal("the option changed more than the persona line")
	}
	if len(desk[0].tools) != len(host[0].tools) {
		t.Fatal("the persona changed the offer")
	}
}

func TestAnUnknownPersonaOrFamilyIsRefusedBeforeAnyRequest(t *testing.T) {
	for _, mutate := range []func(*adapter.Run){
		func(run *adapter.Run) { run.Persona = "desk" },
		func(run *adapter.Run) { run.LeaveOutTools = []string{"plans"} },
	} {
		requests, events := conversation(t, mutate, say(""))
		refused := false
		for _, event := range events {
			if event.Error != nil && event.Error.Failure != nil && event.Error.Failure.Code == "configuration" {
				refused = true
			}
		}
		if len(requests) != 0 || !refused {
			t.Errorf("an unknown value was not refused before the first request: %d requests, events %d", len(requests), len(events))
		}
	}
}

// probes is one call to a tool of each family, and what the refusal of it says where the family is left
// out (agent#419): the sentence of the unoffered path, which a refusal by the gate behind it does not
// word the same way.
var probes = map[string]struct{ tool, args, refusal string }{
	"edits":    {"propose_edit", `{"document":"x","find":"a","replace":"b"}`, runcontext.LeftOutRefusal("propose_edit")},
	"remember": {"remember", `{"content":"a fact"}`, gate.UnofferedRefusal(runcontext.LeftOutRefusal("remember"))},
	"review":   {"request_review", `{"reason":"look again"}`, gate.UnofferedRefusal(runcontext.ReviewRefusal("left-out"))},
	"plan":     {"update_plan", `{"explanation":"Inspect.","plan":[{"step":"Inspect","status":"pending"}]}`, "update_plan is not one of the tools this assistant may call"},
	"budget":   {"request_budget_increase", `{"reason":"more","nextStep":"finish"}`, "request_budget_increase is not one of the tools this assistant may call"},
	"history":  {"read_window", `{"id":"x"}`, gate.UnofferedRefusal(runcontext.LeftOutRefusal("read_window"))},
}

// textTools is a run on an endpoint without native tool calls: the tools are described in the system
// text, and a call is written in the answer's text.
func textTools(run *adapter.Run) {
	off := false
	run.Capabilities = &contract.CapabilityEndpointCapabilities{NativeToolCalls: &off}
}

// textCall is the call a model writes where it has no native ones.
func textCall(name, args string) *http.Response {
	return observationReply("```json\n{\"tool\":\""+name+"\",\"arguments\":"+args+"}\n```", nil)
}

// offers is whether a request offered the tool: in its native tools, or described in its system text.
func offers(request asked, tool string, text bool) bool {
	if text {
		return strings.Contains(request.system, "\n- "+tool+": ")
	}
	return request.tools[tool]
}

func TestACallToAToolLeftOutIsRefusedAsUnoffered(t *testing.T) {
	for _, text := range []bool{false, true} {
		base := func(run *adapter.Run) {
			if text {
				textTools(run)
			}
		}
		reply := func(tool, args string) *http.Response {
			if text {
				return textCall(tool, args)
			}
			return call(tool, args)
		}
		today, _ := conversation(t, base, say(""))
		for family, probe := range probes {
			if !offers(today[0], probe.tool, text) {
				t.Fatalf("text=%v: %s is not in the default offer", text, probe.tool)
			}
			requests, events := conversation(t, func(run *adapter.Run) { base(run); run.LeaveOutTools = []string{family} }, func(n int, _ asked) *http.Response {
				if n == 1 {
					return reply(probe.tool, probe.args)
				}
				return observationReply("Done.", nil)
			})
			if len(requests) < 2 {
				t.Fatalf("text=%v %s: %d requests", text, family, len(requests))
			}
			if offers(requests[0], probe.tool, text) {
				t.Errorf("text=%v %s left out, and %s is offered", text, family, probe.tool)
			}
			for _, name := range []string{"propose_edit", "propose_delete", "propose_insert", "undo_edit", "remember", "request_review", "update_plan", "complete_plan_step", "request_budget_increase"} {
				if offers(today[0], name, text) && !offers(requests[0], name, text) && familyOf(name) != family {
					t.Errorf("text=%v %s left out took %s with it", text, family, name)
				}
			}
			// The text of the system: the TASK EXECUTION paragraph goes with the plan family only, and
			// the budget sentence with the budget family only.
			if has := strings.Contains(requests[0].system, "TASK EXECUTION"); has == (family == "plan") {
				t.Errorf("text=%v %s left out: the TASK EXECUTION paragraph present=%v", text, family, has)
			}
			if has := strings.Contains(requests[0].system, "request_budget_increase"); has && family == "budget" {
				t.Errorf("text=%v budget left out, and the system text still names request_budget_increase", text)
			}
			// The call was refused by the unoffered path, with its own sentence, and never run.
			refused := 0
			for _, event := range events {
				if r := event.ToolResult; r != nil && r.Name == probe.tool {
					refused++
					if !r.IsError || !strings.Contains(r.Text, probe.refusal) {
						t.Errorf("text=%v %s left out: %s answered %q (error %v), want %q", text, family, probe.tool, r.Text, r.IsError, probe.refusal)
					}
				}
			}
			if refused != 1 {
				t.Errorf("text=%v %s left out: %d results of %s", text, family, refused, probe.tool)
			}
		}
	}
}

// With nothing left out the offer and the system text are today's, on both the native and the text wire.
func TestNothingLeftOutIsTodaysOfferAndSystemText(t *testing.T) {
	for _, text := range []bool{false, true} {
		base := func(run *adapter.Run) {
			if text {
				textTools(run)
			}
		}
		today, _ := conversation(t, base, say(""))
		for _, set := range [][]string{nil, {}} {
			again, _ := conversation(t, func(run *adapter.Run) { base(run); run.LeaveOutTools = set }, say(""))
			if again[0].system != today[0].system || len(again[0].tools) != len(today[0].tools) {
				t.Fatalf("text=%v: an empty LeaveOutTools changed the run", text)
			}
		}
		want := turn.ConversationSystem + runcontext.DataRule + "\n" + runcontext.ExecutionInstructions
		if !strings.HasPrefix(today[0].system, want) {
			t.Fatalf("text=%v: the default system text changed: %.200s", text, today[0].system)
		}
		for _, probe := range probes {
			if !offers(today[0], probe.tool, text) {
				t.Errorf("text=%v: %s is not offered by default", text, probe.tool)
			}
		}
	}
}

// agent#430: the history family takes all four readers out of the author's offer on both wires; on the
// native wire the system text stays byte for byte, the data rule that names two of them included.
func TestTheHistoryFamilyTakesTheFourReadersOutOfTheAuthorsOffer(t *testing.T) {
	for _, text := range []bool{false, true} {
		base := func(run *adapter.Run) {
			if text {
				textTools(run)
			}
		}
		today, _ := conversation(t, base, say(""))
		left, _ := conversation(t, func(run *adapter.Run) { base(run); run.LeaveOutTools = []string{"history"} }, say(""))
		for _, name := range runcontext.HistoryReaders {
			if !offers(today[0], name, text) {
				t.Fatalf("text=%v: %s is not in the default offer", text, name)
			}
			if offers(left[0], name, text) {
				t.Errorf("text=%v: history left out, and %s is offered", text, name)
			}
		}
		if !strings.Contains(left[0].system, runcontext.DataRule) {
			t.Errorf("text=%v: the data rule changed with the history family", text)
		}
		if !text && (left[0].system != today[0].system || len(left[0].tools) != len(today[0].tools)-len(runcontext.HistoryReaders)) {
			t.Errorf("the history family changed more than the four readers: %d tools of %d", len(left[0].tools), len(today[0].tools))
		}
	}
}

// familyOf names the family a built-in tool belongs to, for the checks above.
func familyOf(tool string) string {
	switch tool {
	case "propose_edit", "propose_delete", "propose_insert", "undo_edit":
		return "edits"
	case "remember":
		return "remember"
	case "request_review":
		return "review"
	case "update_plan", "complete_plan_step":
		return "plan"
	case "request_budget_increase":
		return "budget"
	case "list_context", "read_context", "read_window", "search":
		return "history"
	}
	return "-"
}

func TestWithoutTheBudgetFamilyARunAtItsLimitPausesAsItDoesWhenAnIncreaseIsRefused(t *testing.T) {
	two := 3
	keepLooking := func(int, asked) *http.Response { return call("lookup", `{}`) }
	setCap := func(run *adapter.Run) { run.Context.RequestCap = &two }
	kinds := func(events []contract.RunEvent) string {
		out := []string{}
		for _, event := range events {
			switch {
			case event.BudgetPaused != nil:
				out = append(out, "budget_paused")
			case event.End != nil:
				out = append(out, "end")
			case event.Error != nil:
				out = append(out, "error")
			}
		}
		return strings.Join(out, ",")
	}
	_, today := conversation(t, setCap, keepLooking)
	requests, without := conversation(t, func(run *adapter.Run) { setCap(run); run.LeaveOutTools = []string{"budget"} }, keepLooking)
	if kinds(today) != "budget_paused,end" || kinds(without) != kinds(today) {
		t.Fatalf("at the limit: default %q, budget left out %q", kinds(today), kinds(without))
	}
	if requests[0].tools["request_budget_increase"] || !requests[0].tools["lookup"] {
		t.Fatal("the budget tool is offered, or the run's own tools are not")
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
// call and its result, as every TypeScript engine does and as the other families left out do, on both wires.
func TestACallToAHistoryReaderLeftOutEarnsItsGuardrailBetweenTheCallAndTheResult(t *testing.T) {
	for _, text := range []bool{false, true} {
		for _, name := range runcontext.HistoryReaders {
			_, events := conversation(t, func(run *adapter.Run) {
				if text {
					textTools(run)
				}
				run.LeaveOutTools = []string{"history"}
			}, func(n int, _ asked) *http.Response {
				if n == 1 {
					if text {
						return textCall(name, `{"id":"x"}`)
					}
					return call(name, `{"id":"x"}`)
				}
				return observationReply("Done.", nil)
			})
			want := []string{"tool_call", "guardrail refused: " + runcontext.LeftOutRefusal(name), "tool_result"}
			if got := historySequence(events, name); !slices.Equal(got, want) {
				t.Errorf("text=%v %s: the stream says %q, want %q", text, name, got, want)
			}
		}
	}
}

// agent#434: only on a native wire is the system text unchanged with the history family left out. On a text-tool
// endpoint the tools are described in the system text, so that section shrinks by exactly the four readers' entries
// and the rest of the text, the data rule included, stays.
func TestTheHistoryFamilyShrinksTheDescribedToolsOnATextToolEndpoint(t *testing.T) {
	today, _ := conversation(t, textTools, say(""))
	left, _ := conversation(t, func(run *adapter.Run) { textTools(run); run.LeaveOutTools = []string{"history"} }, say(""))
	if len(left[0].system) >= len(today[0].system) || len(left[0].tools) != 0 || len(today[0].tools) != 0 {
		t.Fatalf("the described tools did not shrink: %d bytes of %d, native tools %d and %d", len(left[0].system), len(today[0].system), len(left[0].tools), len(today[0].tools))
	}
	// Take each reader's entry out of today's text: what is left is the text the run with the family left out is given.
	entries := today[0].system
	for _, name := range runcontext.HistoryReaders {
		head := strings.Index(entries, "\n- "+name+": ")
		if head < 0 {
			t.Fatalf("%s is not described in today's text", name)
		}
		end := strings.Index(entries[head+1:], "\n- ")
		if end < 0 {
			t.Fatalf("%s is the last tool described, so its entry has no end this test can read", name)
		}
		entries = entries[:head] + entries[head+1+end:]
	}
	if entries != left[0].system {
		t.Errorf("the text changed by more than the four readers' entries:\nleft out: %.300q\nwithout their entries: %.300q", left[0].system, entries)
	}
	if !strings.Contains(left[0].system, runcontext.DataRule) {
		t.Error("the data rule changed with the history family")
	}
}

// agent#434: the eino critic keeps read_window and search when the author's offer goes without the readers; it
// reads them from every tool the run holds, so a refactor that moved the critic's offer before CriticReading is set
// would strip them silently.
func TestTheEinoCriticKeepsItsReadersWhenTheHistoryFamilyIsLeftOut(t *testing.T) {
	for _, text := range []bool{false, true} {
		for _, left := range [][]string{nil, {"history"}} {
			requests, _ := conversation(t, func(run *adapter.Run) {
				if text {
					textTools(run)
				}
				run.Critic = "on"
				run.TestPrompt = "Review the pack."
				run.Prompt = "Draft a pack."
				run.LeaveOutTools = left
			}, func(n int, _ asked) *http.Response {
				if n == 1 {
					return observationReply("```json\n{\"proposal\":{\"document\":{\"id\":\"pack\"},\"unknowns\":[]}}\n```", nil)
				}
				return observationReply("No counterexample found.", nil)
			})
			if len(requests) < 2 {
				t.Fatalf("text=%v left %v: %d requests, want the author's and the critic's", text, left, len(requests))
			}
			for _, name := range gate.CriticReaders {
				if !offers(requests[len(requests)-1], name, text) {
					t.Errorf("text=%v left %v: the critic is not offered %s", text, left, name)
				}
			}
			for _, name := range runcontext.HistoryReaders {
				if offers(requests[0], name, text) == (len(left) > 0) {
					t.Errorf("text=%v left %v: the author's offer of %s is %v", text, left, name, len(left) == 0)
				}
			}
		}
	}
}

// agent#434: the repeat-work and reserved-for-a-final-answer checks come before the left-out refusal, as every
// TypeScript engine orders them. A model that keeps calling a reader left out is refused with the left-out reason
// and its guardrail until the refusals count as repeated work; then a call is turned away as repeated, and at the
// last request as reserved for a final answer, each with no guardrail of the left-out kind.
func TestARepeatedCallToAHistoryReaderLeftOutIsRejectedAsRepeatedWorkBeforeItIsRefusedAsLeftOut(t *testing.T) {
	_, events := conversation(t, func(run *adapter.Run) { run.LeaveOutTools = []string{"history"} }, func(int, asked) *http.Response {
		return call("read_window", `{"id":"x"}`)
	})
	var refused, repeated, reserved int
	guarded := false
	for _, event := range events {
		switch {
		case event.Guardrail != nil && event.Guardrail.Tool == "read_window":
			guarded = true
		case event.ToolResult != nil && event.ToolResult.Name == "read_window":
			switch text := event.ToolResult.Text; {
			case strings.Contains(text, runcontext.LeftOutRefusal("read_window")):
				refused++
				if !guarded {
					t.Error("a call refused as left out earned no guardrail")
				}
			case strings.Contains(text, "repeats completed work"):
				repeated++
				if guarded {
					t.Error("a call rejected as repeated work was refused as left out first")
				}
			case strings.Contains(text, "reserved for a final answer"):
				reserved++
				if guarded {
					t.Error("a call reserved for a final answer was refused as left out first")
				}
			default:
				t.Errorf("an answer of no known kind: %.120s", text)
			}
			guarded = false
		}
	}
	if refused == 0 || repeated == 0 || reserved == 0 {
		t.Errorf("refused as left out %d, rejected as repeated work %d, reserved for a final answer %d: each kind should appear", refused, repeated, reserved)
	}
}
