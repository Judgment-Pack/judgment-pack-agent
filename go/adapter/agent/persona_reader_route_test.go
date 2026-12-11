package agent_test

// agent#449: under a decided turn route that does not offer the history readers, a call to a reader the host left
// out (by name or with the whole family) is answered as it is without a route: the left-out refusal and its
// guardrail. The route is kept, nothing is pending, no route_widened is said, and the invocation is not repeated
// under a wider offer.

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

func TestALeftOutHistoryReaderIsRefusedUnderADecidedRouteAndNeverWidensIt(t *testing.T) {
	for _, left := range [][]string{{"read_window"}, {"history"}} {
		route := runcontext.RouteSelection{Route: "agent", Skills: []string{}, Tools: []string{}, Operations: "all", Planning: "withheld"}
		var answered []adapter.AgentToolAnswer
		requests, events := agentConversation(t, func(run *adapter.Run) {
			if run.Context != nil { // the probe run of agentConversation has none
				run.Context.RunStore = &runcontext.DurableRunInput{Store: runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{}), ID: "route-reader"}
			}
			run.Route = &route
			run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "rules", "tiers": []string{"none", "low"}}}
			run.LeaveOutTools = left
		}, func(request adapter.AgentRequest, callbacks adapter.AgentCallbacks) error {
			answer, err := callbacks.Tool(context.Background(), adapter.AgentToolCall{ID: "call-1", Name: "read_window", Arguments: json.RawMessage(`{"id":"x"}`)})
			answered = append(answered, answer)
			return err
		})
		label := left[0]
		if len(requests) != 1 || len(answered) != 1 {
			for _, event := range events {
				raw, _ := json.Marshal(event)
				t.Log(string(raw))
			}
			t.Errorf("%s: %d invocations and %d answers, want one each (the route widened and the call was repeated)", label, len(requests), len(answered))
			continue
		}
		if !answered[0].IsError || answered[0].Text == "" {
			t.Errorf("%s: the call was not answered with a tool error: %+v", label, answered[0])
		}
		want := []string{"tool_call", "guardrail refused: " + runcontext.LeftOutRefusal("read_window"), "tool_result"}
		if got := historySequence(events, "read_window"); !slices.Equal(got, want) {
			t.Errorf("%s: the stream says %q, want %q", label, got, want)
		}
		for _, event := range events {
			assertNoWidening(t, label, event)
		}
	}
}

func assertNoWidening(t *testing.T, label string, event contract.RunEvent) {
	t.Helper()
	if event.RouteWidened != nil {
		t.Errorf("%s: route_widened said", label)
	}
	if event.Error != nil {
		raw, _ := json.Marshal(event.Error)
		t.Errorf("%s: the run failed: %s", label, raw)
	}
}
