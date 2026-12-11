package runcontext

import (
	"encoding/json"
	"testing"
)

// TestRouteClassifierModelAdmission holds routing.classifier.model's admission to the vector (agent#456): a model the
// host holds a record for, in the connection's family, is admitted; no record, another family and an agent capability
// are refused as the routing.classifier member, with the layer that stated it, before any request.
func TestRouteClassifierModelAdmission(t *testing.T) {
	for _, item := range readJSON(t, "contract/testdata/routing/classifier-model.json").Get("items").Items() {
		note := item.Get("note").Str()
		classifier := map[string]any{"labels": map[string]any{"report": map[string]any{"route": "agent", "tier": "low", "skills": []any{}, "tools": []any{}, "operations": "all", "planning": "withheld"}}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000}
		var stated map[string]any
		if err := json.Unmarshal([]byte(item.Get("classifier").Text()), &stated); err != nil {
			t.Fatal(err)
		}
		for key, value := range stated {
			classifier[key] = value
		}
		records := map[string]string{}
		for _, name := range item.Get("records").Keys() {
			records[name] = item.Get("records").Get(name).Str()
		}
		own := ""
		if item.Has("own") {
			own = item.Get("own").Str()
		}
		asked := 0
		host := PolicyHost{Connections: []string{"current"}, Families: map[string]string{"current": item.Get("authorFamily").Str()}, Agent: item.Get("agent").Truth(), Requests: 16,
			ClassifierModel: func(connection, model string) (string, bool) {
				asked++
				if connection != "current" {
					t.Fatalf("%s: asked on connection %q", note, connection)
				}
				if model == own && own != "" {
					return item.Get("authorFamily").Str(), true
				}
				family, ok := records[model]
				return family, ok
			}}
		table := PolicyLayer{"models": map[string]any{"author": map[string]any{"model": "current", "reasoning": "off"}}}
		if host.Agent {
			table = PolicyLayer{"models": map[string]any{"author": map[string]any{"model": "current", "reasoning": "none"}}}
		}
		run := PolicyLayer{"version": 2, "routing": map[string]any{"mode": "auto", "tiers": []any{"off"}, "classifier": classifier}}
		if host.Agent {
			run["routing"].(map[string]any)["tiers"] = []any{"none"}
		}
		resolved, err := ResolvePolicy(run, PolicyLayer{}, table, host)
		if !item.Get("admitted").Truth() {
			refusal, ok := err.(*PolicyRefusal)
			if !ok || refusal.Member != item.Get("member").Str() || refusal.Layer != item.Get("refusedLayer").Str() || refusal.Detail != item.Get("detail").Str() {
				t.Fatalf("%s: refused as %#v", note, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", note, err)
		}
		if _, present := stated["model"]; present != (asked == 1) || !present && asked != 0 {
			t.Fatalf("%s: the host was asked %d times", note, asked)
		}
		if got, _ := resolved.Members["routing.classifier"].Value.(map[string]any); got["model"] != stated["model"] {
			t.Fatalf("%s: recorded %v", note, got)
		}
	}
}

// With routing off the classifier member is dropped, so a model with no record is not asked about.
func TestRouteClassifierModelIgnoredWithRoutingOff(t *testing.T) {
	host := PolicyHost{Connections: []string{"current"}, Requests: 16, ClassifierModel: func(string, string) (string, bool) {
		t.Fatal("asked about a classifier model with routing off")
		return "", false
	}}
	table := PolicyLayer{"models": map[string]any{"author": map[string]any{"model": "current", "reasoning": "off"}}}
	run := PolicyLayer{"version": 2, "routing": map[string]any{"mode": "off"}}
	if _, err := ResolvePolicy(run, PolicyLayer{}, table, host); err != nil {
		t.Fatal(err)
	}
}

// An explicit empty or non-string model is refused at configuration, not read as absent.
func TestRouteClassifierModelReadsClosed(t *testing.T) {
	base := func(model any) map[string]any {
		return map[string]any{"mode": "auto", "tiers": []any{"off"}, "classifier": map[string]any{"labels": map[string]any{"report": map[string]any{"route": "agent", "skills": []any{}, "tools": "all", "operations": "all", "planning": "withheld"}}, "maxOutputTokens": 32, "timeoutMilliseconds": 1000, "model": model}}
	}
	if _, err := ReadRoutingPolicy(base("small")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []any{"", 7, "line\nbreak", string(make([]byte, 129))} {
		if _, err := ReadRoutingPolicy(base(bad)); err == nil {
			t.Fatalf("model %q admitted", bad)
		}
	}
}
