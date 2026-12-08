package runcontext

import (
	"errors"
	"slices"
	"strings"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// PersonaHost is the one persona a run may name besides the Desk's own (the empty one): the neutral
// line a host's assistant opens with in place of the Desk's persona (agent#412). The host's identity
// and rules reach the model through ProjectInstructions, framed as instructions, never as system
// text of its own.
const PersonaHost = "host"

// Personas is the closed set of personas a run may name.
var Personas = []string{PersonaHost}

// The built-in tool families a run may leave out of its offer (agent#413), and the tools each holds.
const (
	FamilyEdits    = "edits"    // propose_edit, propose_delete, propose_insert, undo_edit
	FamilyRemember = "remember" // remember
	FamilyReview   = "review"   // request_review
	FamilyPlan     = "plan"     // update_plan, complete_plan_step, and the TASK EXECUTION paragraph
	FamilyBudget   = "budget"   // request_budget_increase
	FamilyHistory  = "history"  // list_context, read_context, read_window, search, in the author's run only
)

// ToolFamilies is the closed set of names a run's LeaveOutTools may carry.
var ToolFamilies = []string{FamilyEdits, FamilyRemember, FamilyReview, FamilyPlan, FamilyBudget, FamilyHistory}

// HistoryReaders are the four readers of what the run retains that the history family leaves out of the
// author's offer (agent#430).
var HistoryReaders = []string{"list_context", "read_context", ReadTool, SearchTool}

// ReadPersona is readPersona: the run's persona, closed before any request. It answers the sentence a
// configuration failure carries.
func ReadPersona(persona string) error {
	if persona != "" && !slices.Contains(Personas, persona) {
		return errors.New("The session's persona must be " + strings.Join(Personas, " or ") + ", or absent for the Desk's own.")
	}
	return nil
}

// ReadLeaveOutTools is readLeaveOutTools: the families the run leaves out, as a set, each one of the
// closed names and none repeated beyond what a set holds; an unknown name is refused, never ignored.
func ReadLeaveOutTools(names []string) (map[string]bool, error) {
	left := map[string]bool{}
	for _, name := range names {
		if !slices.Contains(ToolFamilies, name) {
			return nil, errors.New("The session's leaveOutTools names a tool family that is none of " + strings.Join(ToolFamilies, ", ") + ".")
		}
		left[name] = true
	}
	return left, nil
}

// LeftOutRefusal is the reason a call to a tool whose family the host left out is refused
// (agent#423), worded as the review family's left-out reason is.
func LeftOutRefusal(tool string) string { return tool + " is left out of this run by its host." }

// familyLeftOut reports whether the run's host left the family out of the offer, from the set
// admitted when the run opened, never from the raw request value.
func (c *SessionContext) familyLeftOut(family string) bool {
	return c.leftOut[family]
}

// HistoryLeftOut reports whether name is a history reader the run's host left out of the author's offer
// (agent#430). Only the author loses them: a delegated child keeps the readers it reads its references
// with, and the critic keeps read_window and search, as both are offered them today. The data rule,
// which names read_window and read_context, stays word for word.
func (c *SessionContext) HistoryLeftOut(name string) bool {
	return c.familyLeftOut(FamilyHistory) && c.objective == "" && !c.admittedChild && !c.CriticReading && !c.Reformatting && slices.Contains(HistoryReaders, name)
}

// RefuseHistory refuses a call to a history reader the host left out of the author's offer (agent#434): the
// guardrail, with no reason of its own, put on the stream before the call's result as TypeScript's
// refuse(name, leftOutRefusal(name)) puts it, and the left-out sentence the model is told. Nothing runs.
func (c *SessionContext) RefuseHistory(name string) string {
	detail := LeftOutRefusal(name)
	c.notices = append(c.notices, contract.RunEvent{Guardrail: &contract.RunEventGuardrail{Type: "guardrail", Tool: name, Action: "refused", Detail: detail}})
	return detail
}
