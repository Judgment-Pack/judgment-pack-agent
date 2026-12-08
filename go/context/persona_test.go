package runcontext

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

// The built-in tool families and what each holds (agent#413).
var familyTools = map[string][]string{
	FamilyEdits:    {"propose_edit", "propose_delete", "propose_insert", "undo_edit"},
	FamilyRemember: {"remember"},
	FamilyReview:   {RequestReview},
	FamilyPlan:     {"update_plan", "complete_plan_step"},
	FamilyBudget:   {"request_budget_increase"},
}

// offerOf is the host tools a conversation run's session offers, in order, and the run's context.
func offerOf(t *testing.T, mutate func(*Session)) ([]string, *Run) {
	t.Helper()
	session := modelSession()
	session.AllowConversation = true
	if mutate != nil {
		mutate(&session)
	}
	run, err := ContextualSession(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(run.Context.Close)
	names := []string{}
	for _, tool := range run.Session.HostTools {
		names = append(names, tool.Name)
	}
	return names, run
}

func TestTheOfferWithNothingLeftOutIsToday(t *testing.T) {
	today, run := offerOf(t, nil)
	// The offer a conversation run has always had, pinned by name and order.
	want := []string{"propose_edit", "propose_delete", "propose_insert", "undo_edit", "remember", "list_context", "read_context", "read_window", "search", "request_review", "update_plan", "complete_plan_step", "request_budget_increase"}
	if !reflect.DeepEqual(today, want) {
		t.Fatalf("the default offer changed: %v", today)
	}
	if run.Context.Execution.StableInstructions() != "\n"+ExecutionInstructions || !strings.HasPrefix(run.Context.Execution.Guidance(), ExecutionInstructions+"\n") {
		t.Fatal("the default system text lost the TASK EXECUTION paragraph")
	}
	for _, none := range [][]string{nil, {}} {
		names, again := offerOf(t, func(s *Session) { s.LeaveOutTools = none })
		if !reflect.DeepEqual(names, today) || again.Context.Execution.Guidance() == "" || again.Context.Execution.StableInstructions() != run.Context.Execution.StableInstructions() {
			t.Fatalf("an empty leave-out changed the offer: %v", names)
		}
	}
}

func TestEachFamilyLeftOutAloneChangesOnlyItsToolsAndItsText(t *testing.T) {
	today, _ := offerOf(t, nil)
	for family, tools := range familyTools {
		names, run := offerOf(t, func(s *Session) { s.LeaveOutTools = []string{family} })
		want := []string{}
		for _, name := range today {
			if !slices.Contains(tools, name) {
				want = append(want, name)
			}
		}
		if !reflect.DeepEqual(names, want) {
			t.Errorf("%s left out: offered %v, want %v", family, names, want)
		}
		// Only the plan family takes the TASK EXECUTION paragraph with it.
		stable, guidance := run.Context.Execution.StableInstructions(), run.Context.Execution.Guidance()
		if family == FamilyPlan {
			if stable != "" || strings.Contains(guidance, "TASK EXECUTION") {
				t.Errorf("plan left out but the TASK EXECUTION paragraph stayed")
			}
		} else if stable != "\n"+ExecutionInstructions || !strings.HasPrefix(guidance, ExecutionInstructions+"\n") {
			t.Errorf("%s left out changed the TASK EXECUTION paragraph", family)
		}
	}
}

func TestAnUnknownPersonaOrFamilyEndsTheRunBeforeAnyRequest(t *testing.T) {
	for _, mutate := range []func(*Session){
		func(s *Session) { s.Persona = "desk" },
		func(s *Session) { s.Persona = "Host" },
		func(s *Session) { s.LeaveOutTools = []string{"edit"} },
		func(s *Session) { s.LeaveOutTools = []string{FamilyPlan, "all"} },
		func(s *Session) { s.LeaveOutTools = []string{""} },
	} {
		session := modelSession()
		session.AllowConversation = true
		mutate(&session)
		if _, err := ContextualSession(context.Background(), session); err == nil || failure.Normalize(err, "context", time.Time{}).Code != "configuration" {
			t.Errorf("%+v opened, or failed with %v", session, err)
		}
	}
	if err := ReadPersona(PersonaHost); err != nil {
		t.Fatal(err)
	}
	if ReadPersona("") != nil {
		t.Fatal("the Desk's own persona was refused")
	}
}
