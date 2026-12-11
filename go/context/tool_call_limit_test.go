package runcontext

import (
	"encoding/json"
	"testing"
)

// TestToolCallsPerResponseAdmission holds policy admission to the vector (agent#445): 1 to 20 are admitted and
// recorded in the resolved policy with the layer that stated them, 0 and 21 are refused at configuration, and a layer
// that does not state the member leaves nothing recorded for it (feature-free runs keep their records byte for byte).
func TestToolCallsPerResponseAdmission(t *testing.T) {
	table := PolicyLayer{"models": map[string]any{"author": map[string]any{"model": "current", "reasoning": "off"}}}
	host := PolicyHost{Connections: []string{"current"}, Requests: 16}
	for _, item := range readJSON(t, "contract/testdata/budget/tool-call-limit.json").Get("items").Items() {
		run := PolicyLayer{}
		if err := json.Unmarshal([]byte(item.Get("layer").Text()), &run); err != nil {
			t.Fatal(err)
		}
		resolved, err := ResolvePolicy(run, PolicyLayer{}, table, host)
		note := item.Get("note").Str()
		if !item.Get("admitted").Truth() {
			if err == nil {
				t.Fatalf("%s: admitted", note)
			}
			refusal, ok := err.(*PolicyRefusal)
			if !ok || refusal.Member != item.Get("member").Str() || refusal.Layer != item.Get("refusedLayer").Str() {
				t.Fatalf("%s: refused as %v", note, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", note, err)
		}
		member, present := resolved.Members["budget.toolCallsPerResponse"]
		if present != item.Get("recorded").Truth() {
			t.Fatalf("%s: recorded %v, want %v", note, present, item.Get("recorded").Truth())
		}
		if present && (member.Layer != "run" || int(member.Value.(float64)) != int(item.Get("limit").Num())) {
			t.Fatalf("%s: recorded %+v", note, member)
		}
	}
	if Defaults.ToolCallsPerResponse != 0 {
		t.Fatal("the table carries no default for the member")
	}
}
