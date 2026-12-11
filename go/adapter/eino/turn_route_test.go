package eino_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

func TestTurnRouteActualEinoResolvedAndClassifier(t *testing.T) {
	for _, mode := range []string{"host", "widen", "classifier"} {
		t.Run(mode, func(t *testing.T) {
			store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
			run := observationRun(store)
			run.Context.RunStore.ID = "route-eino"
			run.Prompt = "Answer."
			tier := "off"
			choice := runcontext.RouteSelection{Route: "agent", Tier: &tier, Skills: []string{}, Tools: []string{}, Operations: "all", Planning: "withheld"}
			run.Route = &choice
			run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "rules", "tiers": []string{"off", "on"}}}
			executes := 0
			run.HostTools = []runcontext.HostTool{{Name: "lookup", Description: "Read one value.", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`), Effect: "read", Taxonomy: &runcontext.ToolTaxonomy{Operation: "read", Effect: "read"}, Execute: func(context.Context, json.RawMessage) (runcontext.ToolResult, error) {
				executes++
				return runcontext.ToolResult{}, nil
			}}}
			if mode == "classifier" {
				run.Route = nil
				run.Policy["routing"] = map[string]any{"mode": "auto", "tiers": []string{"off", "on"}, "classifier": map[string]any{"labels": map[string]any{"cheap": choice}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000}}
			}
			var failures []contract.RunEvent
			run.Emit = func(e contract.RunEvent) {
				if e.Error != nil {
					failures = append(failures, e)
				}
			}
			bodies := []string{}
			run.Model = func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
				bodies = append(bodies, string(request.Body))
				if len(bodies) == 1 {
					if mode == "classifier" {
						return observationReply(`{"label":"cheap"}`, nil), nil
					}
					if mode == "widen" {
						return observationReply("", []any{map[string]any{"index": 0, "id": "withheld", "type": "function", "function": map[string]any{"name": "lookup", "arguments": "{}"}}}), nil
					}
				}
				return observationReply("Done.", nil), nil
			}
			if err := eino.New().Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if len(failures) > 0 {
				raw, _ := json.Marshal(failures)
				t.Fatalf("actual route failed %s", raw)
			}
			want := 1
			if mode != "host" {
				want = 2
			}
			if len(bodies) != want || executes != 0 {
				t.Fatalf("physical/execute counts=%d/%d, wanted%d/0", len(bodies), executes, want)
			}
			if mode == "classifier" {
				var body map[string]any
				json.Unmarshal([]byte(bodies[0]), &body)
				if body["max_tokens"] != float64(32) && body["max_completion_tokens"] != float64(32) {
					t.Fatalf("classifier ceiling lost: %s", bodies[0])
				}
			} else if strings.Contains(bodies[0], "lookup") {
				t.Fatal("withheld tool reached first request")
			}
			if mode == "widen" && !strings.Contains(bodies[1], "lookup") {
				t.Fatal("widened full offer absent")
			}
			head, err := store.Load(context.Background(), "route-eino")
			if err != nil || head == nil {
				t.Fatal(err)
			}
			value, err := runcontext.ParseJSON(head.Checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := runcontext.ReadExecution(value)
			if err != nil || saved == nil || saved.Version != 3 || saved.TurnRoute == nil {
				t.Fatalf("missing admitted route %v", err)
			}
			if mode == "classifier" {
				if saved.TurnRoute.DecidedBy != "classifier" || saved.TurnRoute.Classifier == nil || saved.TurnRoute.Classifier.PromptDigest != "sha256:"+saved.Prompts[0].Sha256 {
					t.Fatalf("classifier identity not retained: %+v", saved.TurnRoute)
				}
				found := false
				for _, row := range saved.Usage.Rows {
					if row.Role == "classifier" && row.Requests == 1 && row.Tokens != nil && row.Tokens.InputTokens != nil && *row.Tokens.InputTokens == 12 {
						found = true
					}
				}
				if !found {
					t.Fatal("actual classifier usage line missing")
				}
			}
		})
	}
}

func TestTurnRouteEinoInvalidOutputCeilingNeverDispatches(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		ceiling int
	}{{"negative", -1}, {"above-reserve", 1000000000}} {
		t.Run(fixture.name, func(t *testing.T) {
			store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
			run := routeClassifierRun(store)
			run.Policy["budget"] = map[string]any{"outputTokens": 1024}
			run.RequestOutputCeiling = fixture.ceiling
			calls, ends := 0, 0
			var failures []*contract.RunEventError
			run.Emit = func(event contract.RunEvent) {
				if event.Error != nil {
					failures = append(failures, event.Error)
				}
				if event.End != nil {
					ends++
				}
			}
			run.Model = func(context.Context, string, relay.Request) (*http.Response, error) {
				calls++
				return observationReply(`{"label":"cheap"}`, nil), nil
			}
			if err := eino.New().Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			const detail = "The physical output ceiling is outside the admitted output reserve."
			if len(failures) != 1 || failures[0].Failure == nil || failures[0].Failure.Code != "configuration" || failures[0].Failure.Source != "context" || failures[0].Failure.Detail == nil || *failures[0].Failure.Detail != detail || ends != 1 {
				t.Fatalf("missing output-ceiling configuration refusal or terminal event: failures=%+v ends=%d", failures, ends)
			}
			if calls != 0 {
				t.Fatalf("invalid output ceiling %d dispatched %d model requests before configuration refusal", fixture.ceiling, calls)
			}
			checkpoint := routeCheckpoint(t, store)
			if checkpoint.Used != 0 || checkpoint.Durable != nil && len(checkpoint.Durable.Dispatches) != 0 {
				t.Fatal("invalid output ceiling consumed a request or retained a physical dispatch claim")
			}
		})
	}
}

func TestTurnRouteEinoClassifierShowsLabelDescriptions(t *testing.T) {
	for _, described := range []bool{false, true} {
		name := "undescribed"
		if described {
			name = "described"
		}
		t.Run(name, func(t *testing.T) {
			store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
			run := observationRun(store)
			run.Context.RunStore.ID = "route-eino-descriptions"
			run.Prompt = "Answer."
			tier := "off"
			choice := map[string]any{"route": "agent", "tier": tier, "skills": []string{}, "tools": []string{}, "operations": "all", "planning": "withheld"}
			cheap := map[string]any{}
			for k, v := range choice {
				cheap[k] = v
			}
			if described {
				cheap["description"] = "Settings and account questions."
			}
			run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "auto", "tiers": []string{"off", "on"}, "classifier": map[string]any{"labels": map[string]any{"cheap": cheap, "general": choice}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000}}}
			bodies := []string{}
			run.Model = func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
				bodies = append(bodies, string(request.Body))
				if len(bodies) == 1 {
					return observationReply(`{"label":"cheap"}`, nil), nil
				}
				return observationReply("Done.", nil), nil
			}
			if err := eino.New().Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if len(bodies) != 2 {
				t.Fatalf("physical calls=%d, wanted 2", len(bodies))
			}
			block := "Declared route labels:"
			if strings.Contains(bodies[0], block) != described || strings.Contains(bodies[0], "cheap: Settings and account questions.") != described || strings.Contains(bodies[1], "Settings and account questions.") || strings.Contains(bodies[1], block) {
				t.Fatalf("label descriptions are shown to the classifier only: %s", bodies[0])
			}
			if described && !strings.Contains(bodies[0], `- cheap: Settings and account questions.\n- general`) {
				t.Fatalf("labels not listed in sorted order: %s", bodies[0])
			}
			head, err := store.Load(context.Background(), "route-eino-descriptions")
			if err != nil || head == nil {
				t.Fatal(err)
			}
			value, err := runcontext.ParseJSON(head.Checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := runcontext.ReadExecution(value)
			if err != nil || saved == nil || saved.TurnRoute == nil || saved.TurnRoute.DecidedBy != "classifier" || saved.TurnRoute.Reason != "cheap" {
				t.Fatalf("classifier route not recorded: %v", err)
			}
			route, _ := json.Marshal(saved.TurnRoute)
			if strings.Contains(string(route), "description") || saved.TurnRoute.Classifier == nil || saved.TurnRoute.Classifier.PromptDigest != "sha256:"+saved.Prompts[0].Sha256 {
				t.Fatalf("route record carries the description or lost the prompt digest: %s", route)
			}
		})
	}
}

// #429: the classifier's instruction text and the digest of the whole request are the contract's
// vector. The instruction text is the same in both languages, and so is its digest; the whole request
// is each engine's own bytes (the Go engine streams and writes a schema's members sorted), so each
// engine holds to its own, and the TypeScript engines to theirs. The undescribed case is the request
// v0.17.0 built, before label descriptions.
func TestTurnRouteEinoClassifierRequestIsTheContractsVector(t *testing.T) {
	raw, err := os.ReadFile("../../../contract/fixtures/turn-route/classifier-request.json")
	if err != nil {
		t.Fatal(err)
	}
	type request struct {
		Body         string `json:"body"`
		PromptDigest string `json:"promptDigest"`
	}
	var vector struct {
		Run struct {
			Prompt          string   `json:"prompt"`
			Model           string   `json:"model"`
			Wire            string   `json:"wire"`
			MaxOutputTokens int      `json:"maxOutputTokens"`
			Tiers           []string `json:"tiers"`
		} `json:"run"`
		Cases []struct {
			ID           string  `json:"id"`
			Description  *string `json:"description"`
			System       string  `json:"system"`
			SystemSha256 string  `json:"systemSha256"`
			Go           request `json:"go"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil || len(vector.Cases) < 3 {
		t.Fatalf("vector: %v", err)
	}
	for _, c := range vector.Cases {
		t.Run(c.ID, func(t *testing.T) {
			store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
			run := observationRun(store)
			run.Context.RunStore.ID = "route-eino-request"
			run.Prompt, run.ModelName, run.Wire = vector.Run.Prompt, vector.Run.Model, vector.Run.Wire
			choice := map[string]any{"route": "agent", "tier": "off", "skills": []string{}, "tools": []string{}, "operations": "all", "planning": "withheld"}
			cheap := map[string]any{}
			for k, v := range choice {
				cheap[k] = v
			}
			if c.Description != nil {
				cheap["description"] = *c.Description
			}
			run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "auto", "tiers": vector.Run.Tiers, "classifier": map[string]any{"labels": map[string]any{"cheap": cheap, "general": choice}, "maxOutputTokens": vector.Run.MaxOutputTokens, "timeoutMilliseconds": 1000}}}
			bodies := []string{}
			run.Model = func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
				bodies = append(bodies, string(request.Body))
				if len(bodies) == 1 {
					return observationReply(`{"label":"cheap"}`, nil), nil
				}
				return observationReply("Done.", nil), nil
			}
			if err := eino.New().Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if len(bodies) != 2 {
				t.Fatalf("physical calls=%d, wanted 2", len(bodies))
			}
			head, err := store.Load(context.Background(), "route-eino-request")
			if err != nil || head == nil {
				t.Fatal(err)
			}
			value, err := runcontext.ParseJSON(head.Checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := runcontext.ReadExecution(value)
			if err != nil || saved == nil || saved.TurnRoute == nil || saved.TurnRoute.Classifier == nil || len(saved.Prompts) == 0 {
				t.Fatalf("classifier route not recorded: %v", err)
			}
			var sent struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal([]byte(bodies[0]), &sent); err != nil || len(sent.Messages) == 0 {
				t.Fatalf("the request: %v", err)
			}
			system := sent.Messages[0].Content
			if sum := sha256.Sum256([]byte(system)); system != c.System || hex.EncodeToString(sum[:]) != c.SystemSha256 {
				t.Fatalf("the classifier's instruction text is\n%q\nnot\n%q", system, c.System)
			}
			if bodies[0] != c.Go.Body || saved.TurnRoute.Classifier.PromptDigest != c.Go.PromptDigest || c.Go.PromptDigest != "sha256:"+saved.Prompts[0].Sha256 {
				t.Fatalf("the classifier's request is\n%s\nwith prompt digest %s, not\n%s\n%s", bodies[0], saved.TurnRoute.Classifier.PromptDigest, c.Go.Body, c.Go.PromptDigest)
			}
		})
	}
}

// #446: routing.classifier.reasoning is the classifier request's own setting. The classifier request carries it, the
// author's request never does, the route record keeps it, and the route's bindingDigest differs from the same policy
// without it. Absent, the classifier request is what the contract's vector holds (the test above).
func TestTurnRouteEinoClassifierReasoningIsTheClassifiersOwn(t *testing.T) {
	ran := func(t *testing.T, id string, reasoning string) ([]string, *contract.TurnRoute) {
		store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
		run := observationRun(store)
		run.Context.RunStore.ID = id
		run.Prompt, run.ModelName, run.Wire = "Answer this request.", "fixture", "openai-compatible"
		choice := map[string]any{"route": "agent", "tier": "off", "skills": []string{}, "tools": []string{}, "operations": "all", "planning": "withheld"}
		classifier := map[string]any{"labels": map[string]any{"cheap": choice, "general": choice}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000}
		if reasoning != "" {
			classifier["reasoning"] = reasoning
		}
		run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "auto", "tiers": []string{"off", "on"}, "classifier": classifier}}
		bodies := []string{}
		run.Model = func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
			bodies = append(bodies, string(request.Body))
			if len(bodies) == 1 {
				return observationReply(`{"label":"cheap"}`, nil), nil
			}
			return observationReply("Done.", nil), nil
		}
		if err := eino.New().Run(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		head, err := store.Load(context.Background(), id)
		if err != nil || head == nil || len(bodies) != 2 {
			t.Fatalf("%s: head %v, %d calls: %v %v", id, head != nil, len(bodies), err, bodies)
		}
		value, _ := runcontext.ParseJSON(head.Checkpoint)
		saved, err := runcontext.ReadExecution(value)
		if err != nil || saved == nil || saved.TurnRoute == nil || saved.TurnRoute.Classifier == nil {
			t.Fatalf("classifier route not recorded: %v", err)
		}
		return bodies, saved.TurnRoute
	}
	without, routeWithout := ran(t, "route-reasoning-none", "")
	with, routeWith := ran(t, "route-reasoning-on", "on")
	effort := func(body string) string {
		var sent struct {
			Effort string `json:"reasoning_effort"`
		}
		_ = json.Unmarshal([]byte(body), &sent)
		return sent.Effort
	}
	if effort(with[0]) == "" || effort(with[0]) == effort(without[0]) {
		t.Fatalf("the classifier request lacks the setting:\n%s\n%s", with[0], without[0])
	}
	if with[1] != without[1] {
		t.Fatalf("the author's request changed with the classifier's setting:\n%s\n%s", with[1], without[1])
	}
	if routeWith.BindingDigest == routeWithout.BindingDigest {
		t.Fatal("the setting is not bound into the route's bindingDigest")
	}
	if _, err := runcontext.ReadRoutingPolicy(map[string]any{"mode": "auto", "tiers": []string{"off"}, "classifier": map[string]any{"labels": map[string]any{"cheap": map[string]any{"route": "agent", "skills": []string{}, "tools": "all", "operations": "all", "planning": "withheld"}}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000, "reasoning": "deep"}}); err == nil {
		t.Fatal("a reasoning value outside a binding's values is admitted")
	}
}

// #456: routing.classifier.model runs the classifier on a named model of the author's connection. The classifier request
// names it and is built from its own capability record, the author's request keeps the run's model, the route's
// bindingDigest and the classifier's binding differ from the same policy without it, and a model the host holds no
// record for, or whose record is in another family, is refused when the policy is admitted, before any request.
func TestTurnRouteEinoClassifierModelIsTheClassifiersOwn(t *testing.T) {
	small := &contract.CapabilityEndpointCapabilities{Tiers: &contract.CapabilityEndpointCapabilitiesTiers{Low: "small-low", Medium: "small-medium", High: "small-high"}}
	ran := func(t *testing.T, id, model string, records map[string]*contract.CapabilityEndpointCapabilities) ([]string, *contract.TurnRoute, []contract.RunEvent) {
		store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
		run := observationRun(store)
		run.Context.RunStore.ID = id
		run.Prompt, run.ModelName, run.Wire = "Answer this request.", "fixture", "openai-compatible"
		if records != nil {
			run.ModelCapabilities = map[string]map[string]*contract.CapabilityEndpointCapabilities{"owner-connection": records}
		}
		events := []contract.RunEvent{}
		run.Emit = func(event contract.RunEvent) { events = append(events, event) }
		choice := map[string]any{"route": "agent", "tier": "off", "skills": []string{}, "tools": []string{}, "operations": "all", "planning": "withheld"}
		classifier := map[string]any{"labels": map[string]any{"cheap": choice, "general": choice}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000, "reasoning": "on"}
		if model != "" {
			classifier["model"] = model
		}
		run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "auto", "tiers": []string{"off", "on"}, "classifier": classifier}}
		bodies := []string{}
		run.Model = func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
			bodies = append(bodies, string(request.Body))
			if len(bodies) == 1 {
				return observationReply(`{"label":"cheap"}`, nil), nil
			}
			return observationReply("Done.", nil), nil
		}
		if err := eino.New().Run(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		head, err := store.Load(context.Background(), id)
		if err != nil || head == nil {
			return bodies, nil, events
		}
		value, _ := runcontext.ParseJSON(head.Checkpoint)
		saved, err := runcontext.ReadExecution(value)
		if err != nil || saved == nil {
			return bodies, nil, events
		}
		return bodies, saved.TurnRoute, events
	}
	field := func(body, name string) string {
		var sent map[string]any
		_ = json.Unmarshal([]byte(body), &sent)
		held, _ := sent[name].(string)
		return held
	}
	without, routeWithout, _ := ran(t, "route-model-none", "", nil)
	with, routeWith, _ := ran(t, "route-model-small", "small", map[string]*contract.CapabilityEndpointCapabilities{"small": small})
	if len(without) != 2 || len(with) != 2 || routeWith == nil || routeWithout == nil || routeWith.Classifier == nil || routeWithout.Classifier == nil {
		t.Fatalf("runs did not finish: %d and %d calls", len(without), len(with))
	}
	if field(without[0], "model") != "fixture" || field(with[0], "model") != "small" {
		t.Fatalf("the classifier request names %q, and without the member %q", field(with[0], "model"), field(without[0], "model"))
	}
	if field(with[1], "model") != "fixture" || with[1] != without[1] {
		t.Fatalf("the author's request changed with the classifier's model:\n%s\n%s", with[1], without[1])
	}
	if field(with[0], "reasoning_effort") != "small-medium" || field(without[0], "reasoning_effort") == "small-medium" {
		t.Fatalf("the classifier's reasoning is not resolved against its own record: %q, and without the member %q", field(with[0], "reasoning_effort"), field(without[0], "reasoning_effort"))
	}
	if routeWith.BindingDigest == routeWithout.BindingDigest || routeWith.Classifier.Binding == routeWithout.Classifier.Binding {
		t.Fatal("the model is not bound into the route's bindingDigest and the classifier's binding")
	}
	if routeWith.Classifier.Status != "label" || routeWith.Classifier.Label == nil || *routeWith.Classifier.Label != "cheap" {
		t.Fatalf("classifier recorded %+v", routeWith.Classifier)
	}
	refused := map[string]map[string]*contract.CapabilityEndpointCapabilities{
		"no record":      {"small": small},
		"empty record":   {"ghost": {}},
		"another family": {"ghost": {Family: func() *string { s := "anthropic"; return &s }()}},
	}
	for name, records := range refused {
		bodies, route, events := ran(t, "route-model-"+strings.ReplaceAll(name, " ", "-"), "ghost", records)
		said := ""
		for _, event := range events {
			raw, _ := json.Marshal(event)
			said += string(raw)
		}
		if len(bodies) != 0 || route != nil || !strings.Contains(said, "routing.classifier") {
			t.Fatalf("%s: %d requests, route %v, events %s", name, len(bodies), route != nil, said)
		}
	}
}
