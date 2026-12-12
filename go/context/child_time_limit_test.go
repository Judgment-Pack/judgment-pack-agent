package runcontext

import (
	"testing"
)

// ADR-0032: delegation.childTimeLimit takes task-fails or run-stops, refuses anything else, and is absent from the
// resolved policy when no layer sets it (the default, a task that fails and a parent that carries on, is the absence).
func TestChildTimeLimitMember(t *testing.T) {
	resolve := func(layer PolicyLayer) (ResolvedPolicy, error) {
		session, err := NewSessionContext(Session{Policy: layer, Model: &ModelSession{Family: "openai-compatible", Model: "parent"}})
		if err != nil {
			return ResolvedPolicy{}, err
		}
		defer session.Close()
		return ResolvedPolicy{Members: session.ResolvedPolicy}, nil
	}
	if resolved, err := resolve(PolicyLayer{"version": 2}); err != nil {
		t.Fatal(err)
	} else if member, present := resolved.Members[ChildTimeLimitMember]; present || ChildTimeLimitStopsRun(resolved.Members) {
		t.Fatalf("an unset member is absent and does not stop the run: %+v", member)
	}
	for value, stops := range map[string]bool{ChildTimeLimitTaskFails: false, ChildTimeLimitRunStops: true} {
		resolved, err := resolve(PolicyLayer{"version": 2, "delegation": map[string]any{"childTimeLimit": value}})
		if err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		if resolved.Members[ChildTimeLimitMember].Value != value || ChildTimeLimitStopsRun(resolved.Members) != stops {
			t.Fatalf("%s: %+v", value, resolved.Members[ChildTimeLimitMember])
		}
	}
	for label, value := range map[string]any{"other value": "retry", "number": 1, "bool": true} {
		if _, err := resolve(PolicyLayer{"version": 2, "delegation": map[string]any{"childTimeLimit": value}}); err == nil {
			t.Fatalf("%s: want a refusal of the record, got %v", label, err)
		}
	}
	// A format-1 layer cannot carry it: a reader of the earlier format refuses the member (ADR-0032).
	if _, err := resolve(PolicyLayer{"delegation": map[string]any{"childTimeLimit": ChildTimeLimitRunStops}}); err == nil {
		t.Fatal("a layer without version 2 carried the member")
	}
}
