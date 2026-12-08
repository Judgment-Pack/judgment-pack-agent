package eino_test

import (
	"context"
	"encoding/json"
	"net/http"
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

func TestACallToAToolLeftOutIsRefusedAsUnoffered(t *testing.T) {
	today, _ := conversation(t, nil, say(""))
	for family, probe := range map[string]struct{ tool, args string }{
		"edits":    {"propose_edit", `{"document":"x","find":"a","replace":"b"}`},
		"remember": {"remember", `{"content":"a fact"}`},
		"review":   {"request_review", `{"reason":"look again"}`},
		"plan":     {"update_plan", `{"explanation":"Inspect.","plan":[{"step":"Inspect","status":"pending"}]}`},
		"budget":   {"request_budget_increase", `{"reason":"more","nextStep":"finish"}`},
	} {
		if !today[0].tools[probe.tool] {
			t.Fatalf("%s is not in the default offer", probe.tool)
		}
		requests, events := conversation(t, func(run *adapter.Run) { run.LeaveOutTools = []string{family} }, func(n int, _ asked) *http.Response {
			if n == 1 {
				return call(probe.tool, probe.args)
			}
			return observationReply("Done.", nil)
		})
		if len(requests) < 2 {
			t.Fatalf("%s: %d requests", family, len(requests))
		}
		if requests[0].tools[probe.tool] {
			t.Errorf("%s left out, and %s is offered", family, probe.tool)
		}
		for name := range today[0].tools {
			if !requests[0].tools[name] && !strings.Contains(familyOf(name), family) {
				t.Errorf("%s left out took %s with it", family, name)
			}
		}
		// The text of the system: the TASK EXECUTION paragraph goes with the plan family only.
		if has := strings.Contains(requests[0].system, "TASK EXECUTION"); has == (family == "plan") {
			t.Errorf("%s left out: the TASK EXECUTION paragraph present=%v", family, has)
		}
		refused := false
		for _, event := range events {
			if r := event.ToolResult; r != nil && r.Name == probe.tool {
				refused = r.IsError && strings.Contains(strings.ToLower(r.Text), "refused") || r.IsError && family == "edits"
			}
		}
		if !refused {
			t.Errorf("%s left out, and a call to %s was not refused", family, probe.tool)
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
