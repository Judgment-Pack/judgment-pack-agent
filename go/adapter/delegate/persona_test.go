package delegate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/delegate"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/turn"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// childRequest is what one delegated child's model request carried: its system text and tool names.
type childRequest struct {
	system string
	tools  map[string]bool
	body   string
}

// childRuns runs one conversation whose parent delegates one task, and answers the requests the child made
// (agent#412, agent#413, agent#419): the child inherits the parent's persona and tool families left out.
func childRuns(t *testing.T, mutate func(*adapter.Run), childCall func(n int) *http.Response) ([]childRequest, []contract.RunEvent) {
	t.Helper()
	g := gate.New(gate.Options{})
	g.SetOffer(contract.ToolOffer{Tools: []contract.ToolOfferRuntimeTool{}, HostTools: []contract.ToolOfferHostTool{turn.DelegationTool(turn.TaskProfiles)}})
	var mu sync.Mutex
	var events []contract.RunEvent
	var children []childRequest
	parents := 0
	run := &adapter.Run{Wire: "openai-compatible", ModelName: "fixture", Thinking: "off", Prompt: "Answer.", AllowConversation: true, Critic: "off", Interactive: true,
		Gate:    g.Calls(),
		Context: &runcontext.Input{CurrentRequest: &runcontext.CurrentRequest{Message: "Answer", Input: "Answer"}},
		Children: func(context.Context, contract.DelegatedTaskProfile, func(contract.RunEvent)) (*gate.Calls, []contract.ToolOfferRuntimeTool, error) {
			return nil, nil, nil
		},
		Emit: func(e contract.RunEvent) { mu.Lock(); events = append(events, e); mu.Unlock() }}
	if mutate != nil {
		mutate(run)
	}
	run.Model = func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.Unmarshal(request.Body, &body); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if !bytes.Contains(request.Body, []byte(`"delegate_tasks"`)) {
			held := childRequest{tools: map[string]bool{}, body: string(request.Body)}
			for _, tool := range body.Tools {
				held.tools[tool.Function.Name] = true
			}
			for _, message := range body.Messages {
				if message.Role == "system" {
					_ = json.Unmarshal(message.Content, &held.system)
					break
				}
			}
			children = append(children, held)
			return childCall(len(children)), nil
		}
		parents++
		if parents == 1 {
			args := `{"tasks":[{"title":"First","objective":"Check the first claim.","profile":"review"}]}`
			return apiStream(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "delegate-1", "type": "function", "function": map[string]any{"name": "delegate_tasks", "arguments": args}}}}, "tool_calls"), nil
		}
		return apiStream(map[string]any{"content": "Done."}, "stop"), nil
	}
	if err := delegate.With(eino.New(), delegate.Options{}).Run(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return children, events
}

func TestADelegatedChildInheritsThePersonaAndTheToolFamiliesLeftOut(t *testing.T) {
	checked := func(int) *http.Response { return apiStream(map[string]any{"content": "Checked."}, "stop") }
	// Default parity: no options, and the child's persona, execution paragraph and tools are today's.
	today, _ := childRuns(t, nil, checked)
	if len(today) != 1 {
		t.Fatalf("child requests: %d", len(today))
	}
	if !strings.HasPrefix(today[0].system, turn.ConversationSystem+runcontext.DataRule+"\n"+runcontext.ExecutionInstructions) {
		t.Fatalf("the child's default system text changed: %.200s", today[0].system)
	}
	for _, name := range []string{"update_plan", "complete_plan_step", "request_budget_increase"} {
		if !today[0].tools[name] {
			t.Errorf("%s is not in the child's default offer", name)
		}
	}
	// Refusal: the options of the parent reach the child, whose call to a tool left out is refused as unoffered.
	left := func(run *adapter.Run) { run.Persona = "host"; run.LeaveOutTools = []string{"plan", "budget"} }
	children, events := childRuns(t, left, func(n int) *http.Response {
		if n == 1 {
			return apiStream(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call-1", "type": "function", "function": map[string]any{"name": "request_budget_increase", "arguments": `{"reason":"more","nextStep":"finish"}`}}}}, "tool_calls")
		}
		return checked(n)
	})
	if len(children) == 0 {
		t.Fatal("no child request")
	}
	if !strings.HasPrefix(children[0].system, turn.HostSystem) || strings.Contains(children[0].system, "TASK EXECUTION") {
		t.Fatalf("the child did not inherit the host persona and the plan family left out: %.200s", children[0].system)
	}
	for _, name := range []string{"update_plan", "complete_plan_step", "request_budget_increase"} {
		if children[0].tools[name] {
			t.Errorf("%s left out, and the child is offered it", name)
		}
	}
	if !children[0].tools["read_context"] {
		t.Error("the child lost its own tools")
	}
	// The child's call to a tool left out was refused, never run: the task counts no tool call and does not
	// finish as completed (a child's refused call ends the child; its events stay with the child).
	var last *contract.RunEventDelegatedTask
	for _, event := range events {
		if event.DelegatedTask != nil {
			last = event.DelegatedTask
		}
	}
	if last == nil || last.Task.State == "completed" || last.Task.ToolCalls != 0 {
		t.Fatalf("the child's call to a tool left out was not refused: %+v", last)
	}
}

// agent#430: a delegated child inherits the history family and still keeps read_window and search, which
// it reads the material given by reference with.
func TestADelegatedChildKeepsItsReadersWhenTheHistoryFamilyIsLeftOut(t *testing.T) {
	checked := func(int) *http.Response { return apiStream(map[string]any{"content": "Checked."}, "stop") }
	children, _ := childRuns(t, func(run *adapter.Run) { run.LeaveOutTools = []string{"history"} }, checked)
	if len(children) == 0 {
		t.Fatal("no child request")
	}
	for _, name := range gate.CriticReaders {
		if !children[0].tools[name] {
			t.Errorf("history left out, and the child lost %s", name)
		}
	}
}
