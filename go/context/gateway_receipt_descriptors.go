package runcontext

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// The descriptor pin (#396): which descriptor capture a gateway receipt may name. From gateway
// v0.45.0 a receipt's acquisition carries descriptorProvenance {snapshot, statement, binding} where
// the platform was captured under a signed statement (the gateway's SPEC §9), inside what is
// signed. A trust with Descriptors holds, per binding name, the captures the host approved and the
// one its run started under, and a receipt is accepted only where it names that one. A trust
// without Descriptors reads no provenance, as before.

// GatewayDescriptorPairsPerBinding bounds a binding's approved captures: typically the current one
// and the previous one, held together while the gateway is repinned.
const GatewayDescriptorPairsPerBinding = 4

// The reasons a descriptor pin refuses, each the Reason of a GatewayDescriptorRefusal. The
// TypeScript verifier gives the same strings.
const (
	// GatewayDescriptorBindingNotPinned: the pin holds no entry for the binding the call's source
	// is approved under (DescriptorApproval.Binding's name), though it holds entries for others.
	GatewayDescriptorBindingNotPinned = "descriptor-binding-not-pinned"
	// GatewayDescriptorProvenanceAbsent: the receipt's acquisition carries no descriptorProvenance,
	// or one that is not exactly {snapshot, statement, binding} of their forms.
	GatewayDescriptorProvenanceAbsent = "descriptor-provenance-absent"
	// GatewayDescriptorPairNotApproved: the receipt names a capture the binding's pin does not
	// approve.
	GatewayDescriptorPairNotApproved = "descriptor-pair-not-approved"
	// GatewayDescriptorPairNotRun: the receipt names an approved capture that is not the one the
	// run started under.
	GatewayDescriptorPairNotRun = "descriptor-pair-not-run"
	// GatewayDescriptorRunNotApproved: the run's own capture is not among its binding's approved
	// ones. This is the host's error: GatewayTrustProblem gives it, and VerifyGatewayResult refuses
	// with it after it reads its input and before it reads the response.
	GatewayDescriptorRunNotApproved = "descriptor-run-not-approved"
	// GatewayDescriptorStatementDiffers: the binding's pin is marked Customer and the receipt's
	// statement is not the customer statement of this call: the call, the approved binding
	// reference and the run capture's snapshot.
	GatewayDescriptorStatementDiffers = "descriptor-statement-differs"
	// GatewayDescriptorStatementCustomer: the receipt's statement is the customer statement of
	// this call, and the binding's pin is not marked Customer. This is the host's error: the pin
	// must say so before such a receipt verifies.
	GatewayDescriptorStatementCustomer = "descriptor-statement-customer"
)

// GatewayDescriptorPair is a descriptor capture as a receipt's acquisition.descriptorProvenance
// names it: Snapshot, the digest of the descriptor snapshot, and Statement, the digest of the
// signed capture statement, each "sha256:" and 64 lowercase hex characters; and Binding, the
// binding reference the snapshot was captured under, name@sha256:<64 lowercase hex>. The gateway's
// connect prints the three.
type GatewayDescriptorPair struct {
	Snapshot  string `json:"snapshot"`
	Statement string `json:"statement"`
	Binding   string `json:"binding"`
}

// UnmarshalJSON reads a capture as the TypeScript verifier reads one (#438): exactly snapshot, statement
// and binding, spelled so. A member of any other name, in any letter case, is refused with the malformed
// pin's text where Go's decoder would drop it or match it to a field by case.
func (p *GatewayDescriptorPair) UnmarshalJSON(data []byte) error {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	for name := range members {
		if name != "snapshot" && name != "statement" && name != "binding" {
			return errors.New(gatewayDescriptorPinMalformed)
		}
	}
	type capture GatewayDescriptorPair
	var read capture
	if err := json.Unmarshal(data, &read); err != nil {
		return err
	}
	*p = GatewayDescriptorPair(read)
	return nil
}

// GatewayDescriptorPin is one binding's pin: Approved, the captures the host approved (1 to
// GatewayDescriptorPairsPerBinding, distinct), and Run, the one the run started under, which must
// be among them. Every capture's binding reference names the binding the pin is held under.
// Customer says the binding's source is a customer binding with a pinned descriptor snapshot: its
// receipts carry the customer statement, and only that one verifies.
type GatewayDescriptorPin struct {
	Approved []GatewayDescriptorPair `json:"approved"`
	Run      GatewayDescriptorPair   `json:"run"`
	Customer bool                    `json:"customer,omitempty"`
}

// GatewayDescriptorRefusal is VerifyGatewayResult's error where the trust's descriptor pin refuses:
// a receipt whose signature and key verified, or a pin whose run capture it does not approve.
// Reason is one of the GatewayDescriptor reasons above.
type GatewayDescriptorRefusal struct{ Reason string }

func (e *GatewayDescriptorRefusal) Error() string {
	return "Gateway receipt verification failed: " + e.Reason
}

// Unwrap is the refusal as a GatewayReceiptRefusal whose Check is the Reason (#403), so errors.As with a
// *GatewayReceiptRefusal reads the check of every refusal VerifyGatewayResult gives.
func (e *GatewayDescriptorRefusal) Unwrap() error { return &GatewayReceiptRefusal{Check: e.Reason} }

// gatewayDescriptorPinMalformed is the problem of a pin that is not of its form.
const gatewayDescriptorPinMalformed = "invalid pinned Gateway descriptor provenance"

// UnmarshalJSON reads a pin's entry as the TypeScript verifier reads one (#403): only approved, run and
// customer, and customer, where present, true or false. An entry of any other member, or whose customer
// is null or not a boolean, is refused with the malformed pin's text, so "customer": null is never read as
// false.
func (p *GatewayDescriptorPin) UnmarshalJSON(data []byte) error {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	for name, value := range members {
		switch name {
		case "approved", "run":
		case "customer":
			if v := bytes.TrimSpace(value); !bytes.Equal(v, []byte("true")) && !bytes.Equal(v, []byte("false")) {
				return errors.New(gatewayDescriptorPinMalformed)
			}
		default:
			return errors.New(gatewayDescriptorPinMalformed)
		}
	}
	type entry GatewayDescriptorPin
	var read entry
	if err := json.Unmarshal(data, &read); err != nil {
		return err
	}
	*p = GatewayDescriptorPin(read)
	return nil
}

// gatewayBindingName is the gateway's binding name: nonempty, neither "." nor "..", and without
// slash, backslash or "@".
func gatewayBindingName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\@")
}

// gatewayBindingRef is a binding reference's name, where ref is name@sha256:<64 lowercase hex>.
func gatewayBindingRef(ref string) (string, bool) {
	name, pin, ok := strings.Cut(ref, "@")
	if !ok || !gatewayBindingName(name) || !gatewayDigestForm(pin) {
		return "", false
	}
	return name, true
}

func gatewayDigestForm(s string) bool {
	return strings.HasPrefix(s, "sha256:") && gatewayHex(strings.TrimPrefix(s, "sha256:"), 32)
}

// gatewayPairOf is p where it is a capture of the binding named name.
func gatewayPairOf(p GatewayDescriptorPair, name string) bool {
	bound, ok := gatewayBindingRef(p.Binding)
	return ok && bound == name && gatewayDigestForm(p.Snapshot) && gatewayDigestForm(p.Statement)
}

// gatewayDescriptorPinProblem is why pin is no descriptor pin, or "" where it is one or is nil: a
// pin that names no binding, a binding name not of its form, a binding with no approved capture,
// more than GatewayDescriptorPairsPerBinding or the same one twice, or a capture not of its form or
// of another binding, is malformed. A pin whose only fault is a run capture its binding does not
// approve gives GatewayDescriptorRunNotApproved. Every binding is read for form first, so the
// answer does not depend on the order the map is walked in.
func gatewayDescriptorPinProblem(pin map[string]GatewayDescriptorPin) string {
	if pin == nil {
		return ""
	}
	const malformed = gatewayDescriptorPinMalformed
	if len(pin) == 0 {
		return malformed
	}
	for name, entry := range pin {
		if !gatewayBindingName(name) || len(entry.Approved) < 1 || len(entry.Approved) > GatewayDescriptorPairsPerBinding || !gatewayPairOf(entry.Run, name) {
			return malformed
		}
		for i, p := range entry.Approved {
			if !gatewayPairOf(p, name) || slices.Contains(entry.Approved[:i], p) {
				return malformed
			}
		}
	}
	for _, entry := range pin {
		if !slices.Contains(entry.Approved, entry.Run) {
			return GatewayDescriptorRunNotApproved
		}
	}
	return ""
}

// gatewayProvenance is the capture an acquisition's descriptorProvenance names: exactly snapshot,
// statement and binding, each a string of its form.
func gatewayProvenance(acquisition map[string]any) (GatewayDescriptorPair, bool) {
	value, ok := acquisition["descriptorProvenance"].(map[string]any)
	if !ok || !descriptorMembers(value, []string{"snapshot", "statement", "binding"}, nil) {
		return GatewayDescriptorPair{}, false
	}
	snapshot, sok := value["snapshot"].(string)
	statement, tok := value["statement"].(string)
	binding, bok := value["binding"].(string)
	if !sok || !tok || !bok {
		return GatewayDescriptorPair{}, false
	}
	if _, ok := gatewayBindingRef(binding); !ok || !gatewayDigestForm(snapshot) || !gatewayDigestForm(statement) {
		return GatewayDescriptorPair{}, false
	}
	return GatewayDescriptorPair{Snapshot: snapshot, Statement: statement, Binding: binding}, true
}

// gatewayDescriptorRefusal is the reason pin refuses a receipt's acquisition, for a call whose
// source is approved under the binding reference approvedBinding, or "" where it accepts it. The
// pin's entry is chosen by the approved binding's name, never by the response. Without a pin
// nothing is read.
func gatewayDescriptorRefusal(pin map[string]GatewayDescriptorPin, approvedBinding string, acquisition map[string]any) string {
	if pin == nil {
		return ""
	}
	name, _, _ := strings.Cut(approvedBinding, "@")
	entry, ok := pin[name]
	if !ok {
		return GatewayDescriptorBindingNotPinned
	}
	p, ok := gatewayProvenance(acquisition)
	if !ok {
		return GatewayDescriptorProvenanceAbsent
	}
	if !slices.Contains(entry.Approved, p) {
		return GatewayDescriptorPairNotApproved
	}
	if p != entry.Run {
		return GatewayDescriptorPairNotRun
	}
	return ""
}

// gatewayStatementRefusal reads a receipt's statement commitment, got, for call ({tool, arguments})
// under the binding reference approvedBinding. ok is false where the receipt is refused with no
// reason of the pin's: a statement that is not the expected form's, with nothing more to say. A
// reason is a descriptor refusal the caller gives after the pin's other checks; "" with ok accepts.
//
// The expected form is the pin's alone: the customer form, over call, approvedBinding and the run
// capture's snapshot, where the binding's entry is marked Customer; call otherwise. The other form
// is computed only for a pinned binding and only to name the refusal, never to accept.
func gatewayStatementRefusal(pin map[string]GatewayDescriptorPin, approvedBinding string, call map[string]any, salt, got any) (reason string, ok bool) {
	name, _, _ := strings.Cut(approvedBinding, "@")
	entry, pinned := pin[name]
	plain, err := gatewayCommitment(salt, "statement:", descriptorCanonical(call))
	if err != nil {
		return "", false
	}
	if !pinned {
		return "", got == plain
	}
	customer, err := gatewayCommitment(salt, "statement:", descriptorCanonical(map[string]any{"tool": call["tool"], "arguments": call["arguments"], "binding": approvedBinding, "descriptorSnapshot": entry.Run.Snapshot}))
	if err != nil {
		return "", false
	}
	switch {
	case entry.Customer && got == customer, !entry.Customer && got == plain:
		return "", true
	case entry.Customer:
		return GatewayDescriptorStatementDiffers, true
	case got == customer:
		return GatewayDescriptorStatementCustomer, true
	}
	return "", false
}

// cloneGatewayDescriptors is the package's own copy of a declared pin.
func cloneGatewayDescriptors(pin map[string]GatewayDescriptorPin) map[string]GatewayDescriptorPin {
	if pin == nil {
		return nil
	}
	out := make(map[string]GatewayDescriptorPin, len(pin))
	for name, entry := range pin {
		entry.Approved = slices.Clone(entry.Approved)
		out[name] = entry
	}
	return out
}
