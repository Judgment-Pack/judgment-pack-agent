package eino_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/eino"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/relay"
)

// agent#456: routing.classifier.model resolves on the author's connection at admission and at dispatch alike.

func classifierModelRun(store runcontext.RunStore, id, model string) *adapter.Run {
	run := observationRun(store)
	run.Context.RunStore.ID = id
	run.Prompt, run.ModelName, run.Wire = "Answer this request.", "fixture", "openai-compatible"
	choice := map[string]any{"route": "agent", "tier": "off", "skills": []string{}, "tools": []string{}, "operations": "all", "planning": "withheld"}
	classifier := map[string]any{"labels": map[string]any{"cheap": choice, "general": choice}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000, "reasoning": "on"}
	if model != "" {
		classifier["model"] = model
	}
	run.Policy = runcontext.PolicyLayer{"version": 2, "routing": map[string]any{"mode": "auto", "tiers": []string{"off", "on"}, "classifier": classifier}}
	return run
}

func recordingModel(bodies *[]string, name *[]string) func(context.Context, string, relay.Request) (*http.Response, error) {
	return func(_ context.Context, _ string, request relay.Request) (*http.Response, error) {
		*bodies = append(*bodies, string(request.Body))
		if name != nil {
			*name = append(*name, "called")
		}
		if len(*bodies) == 1 {
			return observationReply(`{"label":"cheap"}`, nil), nil
		}
		return observationReply("Done.", nil), nil
	}
}

func bodyField(body, name string) string {
	var sent map[string]any
	_ = json.Unmarshal([]byte(body), &sent)
	held, _ := sent[name].(string)
	return held
}

func savedRoute(t *testing.T, store runcontext.RunStore, id string) *contract.TurnRoute {
	t.Helper()
	head, err := store.Load(context.Background(), id)
	if err != nil || head == nil {
		t.Fatalf("no saved run %s: %v", id, err)
	}
	value, _ := runcontext.ParseJSON(head.Checkpoint)
	saved, err := runcontext.ReadExecution(value)
	if err != nil || saved == nil || saved.TurnRoute == nil {
		t.Fatalf("no saved route: %v", err)
	}
	return saved.TurnRoute
}

// A policy whose author connection is not the run's: the model is admitted on the author connection's binding and the
// classifier is dispatched on it, to the author connection's wire, with its record read under that connection (a record
// the host holds for the same model under the run's own connection is not the one). The shared vector holds the records.
func TestTurnRouteEinoClassifierModelOnTheAuthorConnectionNotTheRuns(t *testing.T) {
	raw := readVector(t, "classifier-model-connections.json")
	for _, item := range raw.Items {
		t.Run(item.Note, func(t *testing.T) {
			store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
			run := classifierModelRun(store, "route-model-author-connection", item.Classifier)
			run.Policy["models"] = map[string]any{"author": map[string]any{"provider": item.AuthorConnection}}
			records := map[string]*contract.CapabilityEndpointCapabilities{}
			for model, record := range item.Records {
				held := &contract.CapabilityEndpointCapabilities{Tiers: &contract.CapabilityEndpointCapabilitiesTiers{Low: record.Low, Medium: record.Medium, High: record.High}}
				records[model] = held
			}
			decoy := &contract.CapabilityEndpointCapabilities{Tiers: &contract.CapabilityEndpointCapabilitiesTiers{Low: "decoy-low", Medium: "decoy-medium", High: "decoy-high"}}
			run.ModelCapabilities = map[string]map[string]*contract.CapabilityEndpointCapabilities{item.AuthorConnection: records, "owner-connection": {item.Classifier: decoy}}
			var primary, author []string
			run.Model = recordingModel(&primary, nil)
			run.PolicyConnections = map[string]adapter.PolicyConnection{item.AuthorConnection: {Wire: "openai-compatible", ModelName: item.AuthorModel, Model: recordingModel(&author, nil)}}
			if err := eino.New().Run(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if len(primary) != 0 || len(author) != 2 {
				t.Fatalf("the run's own connection saw %d requests, the author's %d", len(primary), len(author))
			}
			if bodyField(author[0], "model") != item.Expect.ClassifierModel || bodyField(author[0], "reasoning_effort") != item.Expect.ClassifierEffort || bodyField(author[1], "model") != item.AuthorModel {
				t.Fatalf("classifier request %s\nauthor request %s", author[0], author[1])
			}
			route := savedRoute(t, store, "route-model-author-connection")
			if route.Classifier == nil || route.Classifier.Status != "label" {
				t.Fatalf("classifier recorded %+v", route.Classifier)
			}
		})
	}
}

// The connection's own model, named explicitly, is the unset case: the same requests and the same classifier binding.
func TestTurnRouteEinoClassifierModelOwnIsUnset(t *testing.T) {
	ran := func(id, model string) ([]string, *contract.TurnRoute) {
		store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
		run := classifierModelRun(store, id, model)
		bodies := []string{}
		run.Model = recordingModel(&bodies, nil)
		if err := eino.New().Run(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		return bodies, savedRoute(t, store, id)
	}
	without, routeWithout := ran("route-model-own-none", "")
	with, routeWith := ran("route-model-own-named", "fixture")
	if len(with) != 2 || strings.Join(with, "\n") != strings.Join(without, "\n") {
		t.Fatalf("the connection's own model changed the requests:\n%v\n%v", with, without)
	}
	if routeWith.Classifier.Binding != routeWithout.Classifier.Binding || routeWith.Classifier.Status != "label" {
		t.Fatalf("the classifier's binding names the connection's own model: %+v %+v", routeWith.Classifier, routeWithout.Classifier)
	}
}

type connectionVector struct {
	Items []struct {
		Note             string
		Classifier       string
		AuthorConnection string
		AuthorModel      string
		Records          map[string]struct{ Low, Medium, High string }
		Expect           struct{ ClassifierModel, ClassifierEffort string }
	}
}

func readVector(t *testing.T, name string) connectionVector {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contract", "testdata", "routing", name))
	if err != nil {
		t.Fatal(err)
	}
	var vector connectionVector
	if err := json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	return vector
}

// A run saved with one classifier model is not resumed under another: the model is in the routing policy, so in the route's
// binding. Under the same model it resumes with the route retained and no request sent.
func TestTurnRouteEinoClassifierModelResumeRefusesAnotherModel(t *testing.T) {
	records := map[string]map[string]*contract.CapabilityEndpointCapabilities{"owner-connection": {
		"small": {Tiers: &contract.CapabilityEndpointCapabilitiesTiers{Low: "small-low", Medium: "small-medium", High: "small-high"}},
		"other": {Tiers: &contract.CapabilityEndpointCapabilitiesTiers{Low: "other-low", Medium: "other-medium", High: "other-high"}},
	}}
	store := runcontext.NewMemoryRunStore(runcontext.MemoryRunStoreOptions{})
	classifierRequests := 0
	attempt := func(model string, resume, interrupt bool) ([]contract.RunEvent, error) {
		run := classifierModelRun(store, "route-model-resume", model)
		run.ModelCapabilities = records
		run.Context.RunStore.Resume = resume
		events := []contract.RunEvent{}
		run.Emit = func(event contract.RunEvent) { events = append(events, event) }
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		run.Model = func(callCtx context.Context, _ string, request relay.Request) (*http.Response, error) {
			if strings.Contains(string(request.Body), "choose_turn_route") {
				classifierRequests++
				return observationReply(`{"label":"cheap"}`, nil), nil
			}
			if interrupt {
				cancel()
				<-callCtx.Done()
				return nil, callCtx.Err()
			}
			return observationReply("Done.", nil), nil
		}
		err := eino.New().Run(ctx, run)
		return events, err
	}
	said := func(events []contract.RunEvent) string {
		all := ""
		for _, event := range events {
			raw, _ := json.Marshal(event)
			all += string(raw)
		}
		return all
	}
	_, _ = attempt("small", false, true)
	retained := savedRoute(t, store, "route-model-resume")
	if retained.Classifier == nil || retained.Classifier.Status != "label" || classifierRequests != 1 {
		t.Fatalf("the interrupted run did not keep its classified route: %+v, %d classifier requests", retained.Classifier, classifierRequests)
	}
	events, _ := attempt("other", true, false)
	if got := said(events); !strings.Contains(got, `"detail":"The policy differs from the saved run."`) || !strings.Contains(got, `"code":"stale-state"`) || classifierRequests != 1 {
		t.Fatalf("resume under another classifier model: %d classifier requests, events %s", classifierRequests, got)
	}
	events, err := attempt("small", true, false)
	if got := said(events); err != nil || strings.Contains(got, `"type":"error"`) || classifierRequests != 1 {
		t.Fatalf("resume under the same classifier model: %v, %d classifier requests, events %s", err, classifierRequests, got)
	}
	if after := savedRoute(t, store, "route-model-resume"); after.BindingDigest != retained.BindingDigest || after.Classifier.Binding != retained.Classifier.Binding {
		t.Fatal("the resumed route is not the retained one")
	}
}
