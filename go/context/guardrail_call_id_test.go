package runcontext

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

// callIDSession is principalSession with guardrail.callId set (nil leaves it unset).
func callIDSession(t *testing.T, ran *principalRan, on *bool, execution *contract.Checkpoint) Session {
	t.Helper()
	session := principalSession(t, ran, 0, execution)
	if on != nil {
		session.Policy = PolicyLayer{"version": 2, "guardrail": map[string]any{"callId": *on}}
	}
	return session
}

func refusalOfDelete(t *testing.T, events []contract.RunEvent) contract.RunEvent {
	t.Helper()
	for _, event := range events {
		if g := event.Guardrail; g != nil && g.Reason != nil && *g.Reason == "delegation refused" && g.Tool == "notes__delete_note" {
			return event
		}
	}
	t.Fatal("no delegation refusal of notes__delete_note")
	return contract.RunEvent{}
}

func TestGuardrailCallIDNamesTheRefusedCallOnlyWhereTheHostAskedForIt(t *testing.T) {
	yes, no := true, false
	on := refusalOfDelete(t, principalRunEvents(t, openRun(t, callIDSession(t, &principalRan{}, &yes, nil))))
	raw, err := json.Marshal(on)
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.CheckRecord("event", raw); err != nil {
		t.Fatalf("event %s: %v", raw, err)
	}
	want := vectorItems(t, "guardrail-call-id/delegation-refused.json")[0]
	if got := asValue(t, on); !sameSkillJSON(got, want) || on.Guardrail.Version == nil || *on.Guardrail.Version != 3 {
		t.Fatalf("with the option on: %s, want %s", got.Text(), want.Text())
	}
	// Off or unset: principal/events.json's event, byte for byte, with no callId member.
	earlier := func(items []*Value) *Value {
		for _, item := range items {
			if item.Get("type").Str() == "guardrail" && item.Get("reason").Str() == "delegation refused" && item.Get("tool").Str() == "notes__delete_note" {
				return item
			}
		}
		return nil
	}(vectorItems(t, "principal/events.json"))
	for _, setting := range []*bool{nil, &no} {
		off := refusalOfDelete(t, principalRunEvents(t, openRun(t, callIDSession(t, &principalRan{}, setting, nil))))
		if got := asValue(t, off); !sameSkillJSON(got, earlier) || strings.Contains(got.Text(), "callId") {
			t.Fatalf("with the option off: %s, want %s", got.Text(), earlier.Text())
		}
	}
	// A run-level guardrail never carries one, and the call's own id is the tool events' id.
	for _, event := range principalRunEvents(t, openRun(t, callIDSession(t, &principalRan{}, &yes, nil))) {
		if g := event.Guardrail; g != nil && g.CallID != nil && (g.Tool != "notes__delete_note" || *g.CallID != "c2") {
			t.Fatalf("guardrail %s carries call id %q", g.Tool, *g.CallID)
		}
	}
}

func TestGuardrailCallIDCannotChangeAcrossAResume(t *testing.T) {
	yes, no := true, false
	saved := func(setting *bool) contract.Checkpoint {
		checkpoint := principalLastCheckpoint(principalRunEvents(t, openRun(t, callIDSession(t, &principalRan{}, setting, nil)))).Checkpoint
		checkpoint.Status = "running"
		return checkpoint
	}
	off, on := saved(nil), saved(&yes)
	for _, row := range []struct {
		name    string
		from    contract.Checkpoint
		setting *bool
	}{{"off to on", off, &yes}, {"on to unset", on, nil}, {"on to false", on, &no}} {
		_, err := ContextualSession(context.Background(), callIDSession(t, &principalRan{}, row.setting, &row.from))
		var held *failure.Error
		if !errors.As(err, &held) || held.Failure.Code != "stale-state" || !strings.Contains(err.Error(), "guardrail-call-id-changed") {
			t.Fatalf("%s: %v", row.name, err)
		}
	}
	ran := &principalRan{}
	events := principalRunEvents(t, openRun(t, callIDSession(t, ran, &yes, &on)))
	if !sameStrings(ran.get(), []string{"read_note"}) || refusalOfDelete(t, events).Guardrail.CallID == nil {
		t.Fatalf("the same setting did not continue: ran %v", ran.get())
	}
}

// stampedIf is the event as the boundary writes it (event 3 for one that names its call), or as the gate holds it.
func stampedIf(stamp bool, event contract.RunEvent) contract.RunEvent {
	if stamp {
		return contract.StampEvent(event)
	}
	return event
}

func TestSkillBudgetGuardrailNamesTheCallItRefuses(t *testing.T) {
	for _, on := range []bool{true, false} {
		skills, sources, _ := skillRun(t, false, 4)
		sources.UseCallIDs(GuardrailCallIDs(on))
		load, unload := skills.LoadSkillHost(), skills.UnloadSkillHost()
		for _, name := range []string{"expense_policy", "review_checklist"} {
			loadOrUnload(t, load, name)
			loadOrUnload(t, unload, name)
			loadOrUnload(t, load, name)
		}
		sources.TakeNotices()
		if _, err := load.Execute(WithCallID(context.Background(), "call_6_1"), json.RawMessage(`{"name":"issue_style"}`)); err == nil {
			t.Fatal("the load past the budget was not refused")
		}
		notices := sources.TakeNotices()
		want := vectorItems(t, "skills/budget.json")[1]
		if on {
			want = vectorItems(t, "guardrail-call-id/skill-budget.json")[0]
		}
		if len(notices) != 1 || !sameSkillJSON(asValue(t, stampedIf(on, notices[0])), want) || strings.Contains(asValue(t, notices[0]).Text(), "callId") != on {
			t.Fatalf("option %v: %s", on, asValue(t, notices).Text())
		}
	}
}
