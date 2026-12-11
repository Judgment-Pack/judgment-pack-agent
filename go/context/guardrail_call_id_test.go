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

// turnCall is one call of a turn: its id, the tool's name and its arguments.
type turnCall struct{ id, name, args string }

// turnRunEvents runs calls in one turn through the boundary: every call is announced, then run, then every result is told.
func turnRunEvents(t *testing.T, run *Run, calls []turnCall) []contract.RunEvent {
	t.Helper()
	boundary := NewBoundary(run)
	defer boundary.Close()
	out := boundary.Open()
	for _, call := range calls {
		id := call.id
		events, _ := boundary.Event(contract.RunEvent{ToolCall: &contract.ToolCall{Type: "tool_call", CallID: &id, Name: call.name, Args: json.RawMessage(call.args)}})
		out = append(out, events...)
	}
	results := make([]contract.RunEvent, len(calls))
	for at, call := range calls {
		id, text, isError := call.id, "done", false
		if _, err := hostTool(t, run, call.name).Execute(WithCallID(context.Background(), id), json.RawMessage(call.args)); err != nil {
			text, isError = err.Error(), true
		}
		results[at] = contract.RunEvent{ToolResult: &contract.ToolResult{Type: "tool_result", CallID: &id, Name: call.name, IsError: isError, Text: text}}
	}
	for _, result := range results {
		events, _ := boundary.Event(result)
		out = append(out, events...)
	}
	events, _ := boundary.Event(contract.RunEvent{End: &contract.RunEventEnd{Type: "end"}})
	return append(out, events...)
}

func guardrailsOf(events []contract.RunEvent, tool string) []*contract.RunEventGuardrail {
	out := []*contract.RunEventGuardrail{}
	for _, event := range events {
		if g := event.Guardrail; g != nil && g.Tool == tool {
			out = append(out, g)
		}
	}
	return out
}

func callIDsOf(events []contract.RunEvent, tool string) []string {
	out := []string{}
	for _, g := range guardrailsOf(events, tool) {
		if g.CallID == nil {
			out = append(out, "")
		} else {
			out = append(out, *g.CallID)
		}
	}
	return out
}

const (
	planUnknownField = `{"explanation":"Start","plan":[{"step":"Inspect","status":"pending","bogus":1}]}`
	planTwoActive    = `{"explanation":"Start","plan":[{"step":"Inspect","status":"in_progress"},{"step":"Review","status":"in_progress"}]}`
)

func plainCallIDSession(t *testing.T, on *bool) Session {
	t.Helper()
	session := principalSession(t, &principalRan{}, -1, nil)
	if on != nil {
		session.Policy = PolicyLayer{"version": 2, "guardrail": map[string]any{"callId": *on}}
	}
	return session
}

func TestUpdatePlanRefusalNamesTheCallItRefuses(t *testing.T) {
	yes, no := true, false
	longExplanation := `{"explanation":"` + strings.Repeat("x", 2001) + `","plan":[{"step":"Inspect","status":"pending"}]}`
	want := vectorItems(t, "guardrail-call-id/plan-update-refused.json")[0]
	earlier := vectorItems(t, "plan/update-refused.json")[0]
	for name, args := range map[string]string{"an unknown step field": planUnknownField, "an explanation over 2000 characters": longExplanation, "a plan the rules refuse": planTwoActive} {
		call := []turnCall{{"c3", "update_plan", args}}
		on := guardrailsOf(turnRunEvents(t, openRun(t, plainCallIDSession(t, &yes)), call), "update_plan")
		if len(on) != 1 {
			t.Fatalf("%s: %d refusals", name, len(on))
		}
		raw, err := json.Marshal(contract.RunEvent{Guardrail: on[0]})
		if err != nil {
			t.Fatal(err)
		}
		if err := contract.CheckRecord("event", raw); err != nil {
			t.Fatalf("%s: event %s: %v", name, raw, err)
		}
		if got := asValue(t, contract.RunEvent{Guardrail: on[0]}); !sameSkillJSON(got, want) {
			t.Fatalf("%s, option on: %s, want %s", name, got.Text(), want.Text())
		}
		for _, setting := range []*bool{nil, &no} {
			off := guardrailsOf(turnRunEvents(t, openRun(t, plainCallIDSession(t, setting)), call), "update_plan")
			if len(off) != 1 || off[0].CallID != nil || !sameSkillJSON(asValue(t, contract.RunEvent{Guardrail: off[0]}), earlier) {
				t.Fatalf("%s, option off: %v", name, off)
			}
		}
	}
}

func TestCallsRefusedInOneTurnEachCarryTheirOwnID(t *testing.T) {
	yes := true
	calls := []turnCall{{"p1", "notes__delete_note", `{}`}, {"p2", "update_plan", planUnknownField}, {"p3", "update_plan", planTwoActive}, {"p4", "notes__read_note", `{}`}}
	session := principalSession(t, &principalRan{}, 0, nil)
	session.Policy = PolicyLayer{"version": 2, "guardrail": map[string]any{"callId": yes}}
	events := turnRunEvents(t, openRun(t, session), calls)
	if got := callIDsOf(events, "notes__delete_note"); !sameStrings(got, []string{"p1"}) {
		t.Fatalf("delete_note: %v", got)
	}
	if got := callIDsOf(events, "update_plan"); !sameStrings(got, []string{"p2", "p3"}) {
		t.Fatalf("update_plan: %v", got)
	}
	if got := guardrailsOf(events, "notes__read_note"); len(got) != 0 {
		t.Fatalf("read_note: %v", got)
	}
	session = principalSession(t, &principalRan{}, 0, nil)
	off := turnRunEvents(t, openRun(t, session), calls)
	for _, tool := range []string{"notes__delete_note", "update_plan"} {
		for _, id := range callIDsOf(off, tool) {
			if id != "" {
				t.Fatalf("option off: %s carries %q", tool, id)
			}
		}
	}
}

func TestMemoryRefusalNamesTheCallItRefuses(t *testing.T) {
	yes := true
	call := []turnCall{{"m1", "remember", `{"kind":"bad","text":""}`}}
	if got := callIDsOf(turnRunEvents(t, openRun(t, plainCallIDSession(t, &yes)), call), "remember"); !sameStrings(got, []string{"m1"}) {
		t.Fatalf("option on: %v", got)
	}
	if got := callIDsOf(turnRunEvents(t, openRun(t, plainCallIDSession(t, nil)), call), "remember"); !sameStrings(got, []string{""}) {
		t.Fatalf("option off: %v", got)
	}
}
