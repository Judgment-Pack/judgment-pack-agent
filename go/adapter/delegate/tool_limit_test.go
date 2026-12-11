package delegate

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/turn"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// TestToolCallsPerResponseLimit holds the coordinator to the limit the host set (agent#445): the call past it is
// refused with the sentence the vector gives, the parent's and a child's, at the lowered number and at 20.
func TestToolCallsPerResponseLimit(t *testing.T) {
	raw, err := os.ReadFile("../../../contract/testdata/budget/tool-call-limit.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Items []struct {
			Note     string
			Layer    struct{ Budget map[string]int }
			Admitted bool
			Limit    int
			Parent   string
			Child    string
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, item := range file.Items {
		if !item.Admitted {
			continue
		}
		checked++
		for _, child := range []bool{false, true} {
			c := &coordinator{}
			policy := runcontext.Policy{ToolCallsPerResponse: item.Layer.Budget["toolCallsPerResponse"]}
			c.shared.parent = &runcontext.SessionContext{Policy: &policy}
			var task *contract.DelegatedTask
			want := item.Parent
			if child {
				task, want = &contract.DelegatedTask{}, item.Child
			}
			for at := range item.Limit {
				if err := c.claimTool(task, nil); err != nil {
					t.Fatalf("%s: call %d of %d was refused: %v", item.Note, at+1, item.Limit, err)
				}
			}
			err := c.claimTool(task, nil)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s (child %v): the call past %d was answered %v, want %q", item.Note, child, item.Limit, err, want)
			}
			if got := c.toolLimitLocked(); got != item.Limit {
				t.Fatalf("%s: limit %d, want %d", item.Note, got, item.Limit)
			}
		}
	}
	if checked != 4 {
		t.Fatalf("checked %d admitted vectors, want 4", checked)
	}
	// Never raised: a value past 20 that reached the policy anyway is read as 20, and no parent is 20.
	if turn.ToolLimit(21) != turn.MaxTools || turn.ToolLimit(-1) != turn.MaxTools || (&coordinator{}).toolLimitLocked() != turn.MaxTools {
		t.Fatal("a value outside 1 to 20, or no parent, must give MaxTools")
	}
}
