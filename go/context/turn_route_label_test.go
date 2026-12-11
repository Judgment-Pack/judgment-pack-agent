package runcontext

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func readRouteFixture(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile("../../contract/fixtures/turn-route/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

// The first classifier case of the decision fixture is the base: one label, one rule, one catalogue.
func classifierDecisionInput(t *testing.T) (policy map[string]any, catalogue RouteCatalogue, facts RouteFacts, binding any, record *RouteClassifierRecord) {
	t.Helper()
	var v struct {
		Cases []struct {
			ID    string `json:"id"`
			Input struct {
				Policy     map[string]any         `json:"policy"`
				Catalogue  RouteCatalogue         `json:"catalogue"`
				Facts      RouteFacts             `json:"facts"`
				Binding    any                    `json:"binding"`
				Classifier *RouteClassifierRecord `json:"classifier"`
			} `json:"input"`
		} `json:"cases"`
	}
	readRouteFixture(t, "decision.json", &v)
	for _, c := range v.Cases {
		if c.ID == "classifier-third" {
			return c.Input.Policy, c.Input.Catalogue, c.Input.Facts, c.Input.Binding, c.Input.Classifier
		}
	}
	t.Fatal("classifier-third missing")
	return
}

func withLabelMember(t *testing.T, policy map[string]any, label string, member map[string]any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(policy)
	var copy map[string]any
	if err := json.Unmarshal(raw, &copy); err != nil {
		t.Fatal(err)
	}
	labels := copy["classifier"].(map[string]any)["labels"].(map[string]any)
	for k, v := range member {
		labels[label].(map[string]any)[k] = v
	}
	return copy
}

// routingPolicyText is the policy as JSON text with the label's members set to the case's, each
// written as the case wrote it: a lone surrogate escape stays one, which a map[string]any cannot keep.
func routingPolicyText(t *testing.T, policy map[string]any, label string, member json.RawMessage) []byte {
	t.Helper()
	members := func(raw []byte) map[string]json.RawMessage {
		var out map[string]json.RawMessage
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	text := func(value map[string]json.RawMessage) []byte {
		out, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	base, _ := json.Marshal(policy)
	top := members(base)
	classifier := members(top["classifier"])
	labels := members(classifier["labels"])
	one := members(labels[label])
	for k, v := range members(member) {
		one[k] = v
	}
	labels[label] = text(one)
	classifier["labels"] = text(labels)
	top["classifier"] = text(classifier)
	return text(top)
}

// readRoutingPolicyText reads a routing policy from its JSON text, as a Go host that decodes the
// struct itself does: the label's own reader sees the text of each description.
func readRoutingPolicyText(text []byte) (RoutingPolicy, error) {
	var p RoutingPolicy
	d := json.NewDecoder(bytes.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil || !ValidRoutingPolicy(p) {
		return p, ErrTurnRouteInvalid
	}
	return p, nil
}

func TestRouteLabelDescriptionBounds(t *testing.T) {
	policy, _, _, _, _ := classifierDecisionInput(t)
	type routeCase struct {
		ID     string          `json:"id"`
		Member json.RawMessage `json:"member"`
		Lone   bool            `json:"lone"`
	}
	var v struct {
		Label  string      `json:"label"`
		Accept []routeCase `json:"accept"`
		Refuse []routeCase `json:"refuse"`
	}
	readRouteFixture(t, "label-description.json", &v)
	if len(v.Accept) == 0 || len(v.Refuse) == 0 {
		t.Fatal("fixture has no cases")
	}
	typed := func(t *testing.T, c routeCase) map[string]any {
		var member map[string]any
		if err := json.Unmarshal(c.Member, &member); err != nil {
			t.Fatal(err)
		}
		return withLabelMember(t, policy, v.Label, member)
	}
	lone := 0
	for _, c := range v.Accept {
		t.Run("accept/"+c.ID, func(t *testing.T) {
			if _, err := readRoutingPolicyText(routingPolicyText(t, policy, v.Label, c.Member)); err != nil {
				t.Fatalf("the JSON text is refused: %v", err)
			}
			if _, err := ReadRoutingPolicy(typed(t, c)); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
	for _, c := range v.Refuse {
		if c.Lone {
			lone++
		}
		t.Run("refuse/"+c.ID, func(t *testing.T) {
			if _, err := readRoutingPolicyText(routingPolicyText(t, policy, v.Label, c.Member)); !errors.Is(err, ErrTurnRouteInvalid) {
				t.Fatalf("the JSON text is accepted or the error is wrong: %v", err)
			}
			// A policy held as typed values has no lone surrogate escape left to see, only the U+FFFD that
			// Go's decoder put there, which the reader refuses (#435).
			if _, err := ReadRoutingPolicy(typed(t, c)); !errors.Is(err, ErrTurnRouteInvalid) {
				t.Fatalf("accepted or wrong error: %v", err)
			}
		})
	}
	if lone == 0 {
		t.Fatal("the fixture holds no lone surrogate case")
	}
	// A policy built in process is held to the same bounds as one read from JSON.
	empty, long := "", strings.Repeat("a", 201)
	for name, d := range map[string]*string{"empty": &empty, "long": &long} {
		p, err := ReadRoutingPolicy(policy)
		if err != nil {
			t.Fatal(err)
		}
		label := p.Classifier.Labels[v.Label]
		label.Description = d
		p.Classifier.Labels[v.Label] = label
		if ValidRoutingPolicy(p) {
			t.Fatalf("%s description accepted", name)
		}
	}
}

// #444: a routing rule's member names, and its route selection's, are matched exactly, as TypeScript reads them.
func TestRoutingRuleMemberNamesAreExact(t *testing.T) {
	policy, _, _, _, _ := classifierDecisionInput(t)
	rule := map[string]any{"id": "r", "when": map[string]any{"mode": "chat"}, "route": map[string]any{"route": "agent", "skills": []any{}, "tools": "all", "operations": "all", "planning": "offered"}}
	read := func(rule map[string]any) error {
		p := map[string]any{"mode": policy["mode"], "tiers": policy["tiers"], "rules": []any{rule}}
		_, err := ReadRoutingPolicy(p)
		return err
	}
	if err := read(rule); err != nil {
		t.Fatalf("the exact rule is refused: %v", err)
	}
	for name, mutate := range map[string]func(map[string]any){
		"rule member": func(r map[string]any) { r["ID"] = r["id"]; delete(r, "id") },
		"selection member": func(r map[string]any) {
			s := r["route"].(map[string]any)
			s["Route"] = s["route"]
			delete(s, "route")
		},
	} {
		copy := map[string]any{"id": rule["id"], "when": rule["when"], "route": map[string]any{}}
		for k, v := range rule["route"].(map[string]any) {
			copy["route"].(map[string]any)[k] = v
		}
		mutate(copy)
		if err := read(copy); !errors.Is(err, ErrTurnRouteInvalid) {
			t.Fatalf("%s in another letter case: %v", name, err)
		}
	}
}

func TestRouteClassifierGuidanceFixture(t *testing.T) {
	var v struct {
		Instructions string `json:"instructions"`
		Cases        []struct {
			ID       string             `json:"id"`
			Labels   map[string]*string `json:"labels"`
			Expected string             `json:"expected"`
		} `json:"cases"`
	}
	readRouteFixture(t, "classifier-guidance.json", &v)
	for _, c := range v.Cases {
		t.Run(c.ID, func(t *testing.T) {
			labels := map[string]RouteLabel{}
			for name, d := range c.Labels {
				labels[name] = RouteLabel{Description: d}
			}
			if got := RouteClassifierGuidance(labels); got != c.Expected {
				t.Fatalf("guidance\n%q\nwanted\n%q", got, c.Expected)
			}
		})
	}
	// Byte-identical to the instruction line v0.17.0 sent: no description, nothing added.
	if got := RouteClassifierGuidance(map[string]RouteLabel{"a": {}, "b": {}}); got != v.Instructions {
		t.Fatalf("undescribed guidance changed: %q", got)
	}
}

func TestRouteLabelDescriptionNeverChangesTheDecisionOnlyTheBinding(t *testing.T) {
	policy, catalogue, facts, binding, record := classifierDecisionInput(t)
	plain, err := ReadRoutingPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	described, err := ReadRoutingPolicy(withLabelMember(t, policy, "small", map[string]any{"description": "Short lookups."}))
	if err != nil {
		t.Fatal(err)
	}
	if described.Classifier.Labels["small"].Description == nil {
		t.Fatal("description not read")
	}
	decide := func(p RoutingPolicy) (TurnRoute, string) {
		r, e := DecideTurnRoute(p, catalogue, facts, binding, nil, record)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(r)
		return r, string(b)
	}
	want, wantJSON := decide(plain)
	got, gotJSON := decide(described)
	if want.DecidedBy != "classifier" || want.Reason != "small" || strings.Contains(gotJSON, "description") || gotJSON != wantJSON || !reflect.DeepEqual(want, got) {
		t.Fatalf("a description changed the decision:\n%s\n%s", wantJSON, gotJSON)
	}
	if !ValidTurnRoute(got) {
		t.Fatal("decision with a described label is not a valid route")
	}
	// The description is policy text: the digest of a binding that holds the policy moves with it.
	if RouteDigest(map[string]any{"policy": plain}) == RouteDigest(map[string]any{"policy": described}) {
		t.Fatal("a changed description left the policy binding unchanged")
	}
	if RouteDigest(map[string]any{"policy": plain}) != RouteDigest(map[string]any{"policy": plain}) {
		t.Fatal("digest is not stable")
	}
}

// #425: the classifier's output ceiling is at most 256 tokens and its deadline at most 30000 milliseconds; the minimums are one.
func TestRouteClassifierCaps(t *testing.T) {
	policy, _, _, _, _ := classifierDecisionInput(t)
	with := func(member string, value int) map[string]any {
		raw, _ := json.Marshal(policy)
		var copy map[string]any
		if err := json.Unmarshal(raw, &copy); err != nil {
			t.Fatal(err)
		}
		copy["classifier"].(map[string]any)[member] = value
		return copy
	}
	for _, c := range []struct {
		member string
		value  int
		ok     bool
	}{
		{"maxOutputTokens", 256, true}, {"maxOutputTokens", 257, false}, {"maxOutputTokens", 1, true}, {"maxOutputTokens", 0, false},
		{"timeoutMilliseconds", 30000, true}, {"timeoutMilliseconds", 30001, false}, {"timeoutMilliseconds", 1, true}, {"timeoutMilliseconds", 0, false},
	} {
		if _, err := ReadRoutingPolicy(with(c.member, c.value)); (err == nil) != c.ok {
			t.Fatalf("%s %d: accepted=%v, wanted %v", c.member, c.value, err == nil, c.ok)
		}
	}
}

// #433: a route selection's tier is one to 100 UTF-16 code units. The schema's maxLength counts code points, so a
// text of astral characters can pass it and be refused here; TypeScript reads the same cases (turnRouteLabels.test.ts).
func TestRouteSelectionTierBoundIsInUTF16Units(t *testing.T) {
	var v struct {
		Accept []RouteSelection `json:"accept"`
		Refuse []RouteSelection `json:"refuse"`
	}
	readRouteFixture(t, "tier-bound.json", &v)
	if len(v.Accept) == 0 || len(v.Refuse) == 0 {
		t.Fatal("fixture has no cases")
	}
	for i, s := range v.Accept {
		if !ValidRouteSelection(s) {
			t.Errorf("accept %d (%d units) refused", i, U16Length(*s.Tier))
		}
	}
	for i, s := range v.Refuse {
		if ValidRouteSelection(s) {
			t.Errorf("refuse %d (%d units) accepted", i, U16Length(*s.Tier))
		}
	}
}
