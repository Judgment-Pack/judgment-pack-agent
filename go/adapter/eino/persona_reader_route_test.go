package eino_test

// agent#449: under a decided turn route that does not offer the history readers, a call to a reader the host left
// out (by name or with the whole family) is answered as it is without a route: the left-out refusal and its
// guardrail. The route is kept, nothing is pending, no route_widened is said, and the next request offers what the
// first did.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

func offeredNames(request asked) []string {
	names := []string{}
	for name := range request.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestALeftOutHistoryReaderIsRefusedUnderADecidedRouteAndNeverWidensIt(t *testing.T) {
	for _, left := range [][]string{{"read_window"}, {"history"}} {
		for _, text := range []bool{false, true} {
			for _, offer := range [][]string{{}, {"lookup"}} {
				tier := "off"
				route := runcontext.RouteSelection{Route: "agent", Tier: &tier, Skills: []string{}, Tools: offer, Operations: "all", Planning: "withheld"}
				requests, events := conversation(t, func(run *adapter.Run) {
					if text {
						textTools(run)
					}
					run.Context.RunStore = &runcontext.DurableRunInput{Store: runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{}), ID: "route-reader"}
					run.Route = &route
					run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "rules", "tiers": []string{"off", "on"}}}
					run.LeaveOutTools = left
				}, func(n int, _ asked) *http.Response {
					if n == 1 {
						if text {
							return textCall("read_window", `{"id":"x"}`)
						}
						return call("read_window", `{"id":"x"}`)
					}
					return observationReply("Done.", nil)
				})
				label := left[0] + fmt.Sprint(offer)
				if len(requests) != 2 {
					t.Errorf("%s text=%v: %d requests, want 2; errors %s", label, text, len(requests), eventErrors(events))
					continue
				}
				if !text && !slices.Equal(offeredNames(requests[0]), offeredNames(requests[1])) {
					t.Errorf("%s: the route widened: first request offers %v, second %v", label, offeredNames(requests[0]), offeredNames(requests[1]))
				}
				if text && requests[0].system != requests[1].system {
					t.Errorf("%s: the route widened: the system text changed", label)
				}
				want := []string{"tool_call", "guardrail refused: " + runcontext.LeftOutRefusal("read_window"), "tool_result"}
				if got := historySequence(events, "read_window"); !slices.Equal(got, want) {
					t.Errorf("%s text=%v: the stream says %q, want %q", label, text, got, want)
				}
				for _, event := range events {
					if event.Error != nil {
						t.Errorf("%s text=%v: the run failed: %+v", label, text, event.Error)
					}
					if event.RouteWidened != nil {
						t.Errorf("%s text=%v: route_widened said", label, text)
					}
				}
			}
		}
	}
}

func eventErrors(events []contract.RunEvent) string {
	out := ""
	for _, event := range events {
		if event.Error != nil {
			raw, _ := json.Marshal(event.Error)
			out += string(raw)
		}
	}
	return out
}
