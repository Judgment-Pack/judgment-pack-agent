package agent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/agent"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// ADR-0033: the agent route cannot hook its own model requests, so a model hook is refused, never skipped.
func TestTheAgentRouteRefusesModelHooks(t *testing.T) {
	pass := func(context.Context, runcontext.HookModelRequest) (runcontext.HookAnswer, error) {
		return runcontext.HookAnswer{}, nil
	}
	after := func(context.Context, runcontext.HookModelAnswer) (runcontext.HookAnswer, error) {
		return runcontext.HookAnswer{}, nil
	}
	for name, hooks := range map[string]*runcontext.HostHooks{
		"before": {BeforeModel: pass},
		"after":  {AfterModel: after},
	} {
		t.Run(name, func(t *testing.T) {
			var events []contract.RunEvent
			run := &adapter.Run{Hooks: hooks, Emit: func(event contract.RunEvent) { events = append(events, event) }}
			if err := agent.Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			refused := false
			for _, event := range events {
				if event.Error != nil && event.Error.Failure != nil && event.Error.Failure.Code == "configuration" && strings.Contains(event.Error.Message, "cannot run model hooks") {
					refused = true
				}
			}
			if !refused {
				t.Fatalf("model hook not refused on the agent route: %+v", events)
			}
		})
	}
}
