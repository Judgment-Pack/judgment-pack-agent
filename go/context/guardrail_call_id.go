package runcontext

import "github.com/Judgment-Pack/judgment-pack-agent/go/contract"

// GuardrailCallIDMember is the resolved policy member that turns the call id of a guardrail on (ADR-0031).
// It has no default: a host that does not set it gets no member in any record, and its events are byte for
// byte what the earlier release wrote.
const GuardrailCallIDMember = "guardrail.callId"

// GuardrailCallIDs is the setting: true where the resolved policy holds `guardrail.callId: true`. A guardrail
// that refuses one call then carries the id of that call, the one its tool_call or tool_result carries.
type GuardrailCallIDs bool

// GuardrailCallIDsOf reads the setting from a resolved policy.
func GuardrailCallIDsOf(members PolicyMembers) GuardrailCallIDs {
	on, _ := members[GuardrailCallIDMember].Value.(bool)
	return GuardrailCallIDs(on)
}

// stamp puts callID on notice where the setting is on and the call has an id the event schema holds
// (1 to 256 characters). A notice that is not of one call is never given to it.
func (on GuardrailCallIDs) stamp(notice *contract.RunEventGuardrail, callID string) {
	if on && notice != nil && callID != "" && U16Length(callID) <= 256 {
		held := callID
		notice.CallID = &held
	}
}

// GuardrailCallIDs is the run's setting, from its resolved policy.
func (c *SessionContext) GuardrailCallIDs() GuardrailCallIDs {
	if c == nil {
		return false
	}
	return GuardrailCallIDsOf(c.ResolvedPolicy)
}

// guardrailCallIDChanged is the resume check of the setting (ADR-0031): the checkpoint's resolved policy and
// the run's must agree on it, as they must on the principals (ADR-0029). It answers the message of the refusal.
func guardrailCallIDChanged(saved map[string]contract.PolicyMember, current PolicyMembers) bool {
	was := string(saved[GuardrailCallIDMember].Value) == "true"
	return GuardrailCallIDs(was) != GuardrailCallIDsOf(current)
}
