package runcontext

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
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
		} else if family == FamilyBudget {
			// The paragraph stays, without the sentence that names the tool left out (agent#419).
			if stable != "\n"+ExecutionInstructionsWithoutBudget || !strings.HasPrefix(guidance, ExecutionInstructionsWithoutBudget+"\n") || strings.Contains(stable+guidance, "request_budget_increase") {
				t.Errorf("budget left out, and the TASK EXECUTION paragraph still names the tool")
			}
		} else if stable != "\n"+ExecutionInstructions || !strings.HasPrefix(guidance, ExecutionInstructions+"\n") {
			t.Errorf("%s left out changed the TASK EXECUTION paragraph", family)
		}
	}
}

// agent#430: the history family leaves the four readers out of the author's offer only. The run still holds
// them, and the critic keeps read_window and search.
func TestTheHistoryFamilyLeavesTheReadersOutOfTheAuthorsOfferOnly(t *testing.T) {
	today, without := offerOf(t, nil)
	names, run := offerOf(t, func(s *Session) { s.LeaveOutTools = []string{FamilyHistory} })
	if !reflect.DeepEqual(names, today) {
		t.Fatalf("the run no longer holds every tool: %v", names)
	}
	for _, name := range today {
		if got, want := run.Context.HistoryLeftOut(name), slices.Contains(HistoryReaders, name); got != want {
			t.Errorf("%s left out of the author's offer: %v, want %v", name, got, want)
		}
		if without.Context.HistoryLeftOut(name) {
			t.Errorf("%s is left out with nothing named", name)
		}
	}
	if len(HistoryReaders) != 4 || !slices.Contains(ToolFamilies, FamilyHistory) {
		t.Fatalf("the history family: %v in %v", HistoryReaders, ToolFamilies)
	}
	run.Context.CriticReading = true
	for _, name := range gate.CriticReaders {
		if run.Context.HistoryLeftOut(name) {
			t.Errorf("the critic lost %s", name)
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

// agent#419: the paragraph without the budget sentence is the default's with that one sentence replaced, and
// the default's bytes are what they were.
func TestTheBudgetSentenceIsTheOnlyDifferenceBetweenTheTwoParagraphs(t *testing.T) {
	const budget = "When requests run low, finish the concrete result or call request_budget_increase with the reason and next concrete step. Desk owns budget extensions; this tool requests but never grants one."
	if !strings.Contains(ExecutionInstructions, budget) || strings.Contains(ExecutionInstructionsWithoutBudget, "request_budget_increase") {
		t.Fatal("the budget sentence is not where the default has it, or the other paragraph still names the tool")
	}
	if strings.Replace(ExecutionInstructions, budget, "When requests run low, finish the concrete result.", 1) != ExecutionInstructionsWithoutBudget {
		t.Fatal("the two paragraphs differ by more than the budget sentence")
	}
	if !strings.HasPrefix(ExecutionInstructions, "TASK EXECUTION: For work requiring several stages, use update_plan") || !strings.HasSuffix(ExecutionInstructions, "Current user instructions and host permissions remain authoritative.") || fmt.Sprintf("%x", sha256.Sum256([]byte(ExecutionInstructions))) != "b915635244403b40b659fa24008bcf06fd8be3a3cfe4953f3d6c55bef5d11a6c" {
		t.Fatalf("the default paragraph changed: %d bytes", len(ExecutionInstructions))
	}
}

// agent#419: a call to request_review with the review family left out is refused with its own sentence.
func TestARequestReviewLeftOutIsRefusedWithItsOwnSentence(t *testing.T) {
	_, run := offerOf(t, func(s *Session) { s.LeaveOutTools = []string{FamilyReview} })
	if run.Context.RefuseReview() != ReviewRefusal("left-out") || ReviewRefusal("left-out") == ReviewRefusal("outside") {
		t.Fatal("a request_review left out was not refused with its own sentence")
	}
	_, today := offerOf(t, nil)
	if today.Context.RefuseReview() != ReviewRefusal("outside") {
		t.Fatal("the refusal outside the author's run changed")
	}
}
