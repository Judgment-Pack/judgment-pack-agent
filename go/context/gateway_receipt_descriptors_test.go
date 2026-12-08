package runcontext

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// The descriptor pin (#396); packages/harness/gatewayReceiptDescriptors.test.ts holds the same
// cases. Every digest and name is made up: the synthetic approval's binding is tickets@sha256:aa…,
// and a capture here is three digests of one repeated hex pair.

func testCapture(c string) GatewayDescriptorPair {
	return GatewayDescriptorPair{Snapshot: "sha256:" + strings.Repeat(c+"1", 32), Statement: "sha256:" + strings.Repeat(c+"2", 32), Binding: "tickets@sha256:" + strings.Repeat(c+"3", 32)}
}

var (
	previousCapture = testCapture("a")
	currentCapture  = testCapture("b")
)

func provenanceOf(p GatewayDescriptorPair) map[string]any {
	return map[string]any{"snapshot": p.Snapshot, "statement": p.Statement, "binding": p.Binding}
}

func ticketsPin(run GatewayDescriptorPair, approved ...GatewayDescriptorPair) map[string]GatewayDescriptorPin {
	return map[string]GatewayDescriptorPin{"tickets": {Approved: approved, Run: run}}
}

// descriptorPath is a way a receipt is signed: by the pinned key, or by a short-lived key the pinned
// key admits, in either algorithm.
type descriptorPath struct {
	name     string
	alg      string
	admitted bool
}

var descriptorPaths = []descriptorPath{{"ed25519 pinned", "", false}, {"es256 pinned", GatewayAlgES256, false}, {"ed25519 admitted", "", true}, {"es256 admitted", GatewayAlgES256, true}}

// signedWith is the synthetic receipt carrying provenance (none where nil) in its acquisition,
// signed along path, and the trust it verifies under, without a descriptor pin.
func (path descriptorPath) signedWith(t *testing.T, provenance any) (map[string]any, *GatewayReceiptTrust) {
	t.Helper()
	return path.signedAs(t, provenance, nil)
}

// customerStatement is the statement commitment the gateway makes for a customer binding with a
// pinned descriptor snapshot: the vectors' call, with the binding reference and the snapshot.
func customerStatement(t *testing.T, binding, snapshot string) string {
	t.Helper()
	v := receiptVectors(t)
	var args any
	if err := json.Unmarshal(v.Args, &args); err != nil {
		t.Fatal(err)
	}
	return testCommit("statement:", string(receiptJSON(map[string]any{"tool": v.Tool, "arguments": args, "binding": binding, "descriptorSnapshot": snapshot})))
}

// signedAs is signedWith for a receipt whose acquisition states statement, where it is not nil, in
// place of the statement over the call alone.
func (path descriptorPath) signedAs(t *testing.T, provenance any, statement any) (map[string]any, *GatewayReceiptTrust) {
	t.Helper()
	set := func(receipt map[string]any) {
		if provenance != nil {
			receipt["acquisition"].(map[string]any)["descriptorProvenance"] = provenance
		}
		if statement != nil {
			receipt["acquisition"].(map[string]any)["statement"] = statement
		}
	}
	if path.admitted {
		rig := newAdmissionRig(t, path.alg)
		set(rig.receipt)
		signRecord(t, rig.pin, "judgment-pack-gateway/key-admission/1:", rig.admission)
		signRecord(t, rig.admitted, "judgment-pack-gateway/receipt/3:", rig.receipt)
		line := receiptJSON(rig.admission)
		return rig.receipt, &GatewayReceiptTrust{PublicKey: hex.EncodeToString(rig.pin.public()), Alg: path.alg, Authority: "gateway:test", Admission: func(context.Context, string) ([]byte, error) { return line, nil }}
	}
	pin := newTestSigner(t, path.alg)
	envelope, _, _ := syntheticReceipt(t, receiptVectors(t), nil)
	receipt := envelope["receipt"].(map[string]any)
	receipt["keyId"] = pin.keyID()
	if path.alg != "" {
		receipt["alg"] = path.alg
	}
	set(receipt)
	signRecord(t, pin, "judgment-pack-gateway/receipt/3:", receipt)
	return receipt, &GatewayReceiptTrust{PublicKey: hex.EncodeToString(pin.public()), Alg: path.alg, Authority: "gateway:test"}
}

// verdict is "" where the receipt verified, the reason of a descriptor refusal, or "refused" for
// any other refusal.
func verdict(t *testing.T, receipt map[string]any, trust *GatewayReceiptTrust) string {
	t.Helper()
	v := receiptVectors(t)
	envelope, _, _ := syntheticReceipt(t, v, nil)
	envelope["receipt"] = receipt
	_, _, err := VerifyGatewayResult(context.Background(), receiptOuter(t, envelope), trust, receiptApproval(nil), receiptSnapshot(nil), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session}, GatewayReceiptEnvelopeBytes)
	var refusal *GatewayDescriptorRefusal
	switch {
	case err == nil:
		return ""
	case errors.As(err, &refusal):
		return refusal.Reason
	}
	return "refused"
}

func TestGatewayReceiptDescriptorPin(t *testing.T) {
	clockAt(t, receiptServedAt)
	with := func(p GatewayDescriptorPair, change func(*GatewayDescriptorPair)) GatewayDescriptorPair {
		change(&p)
		return p
	}
	cases := []struct {
		name       string
		provenance any
		pin        map[string]GatewayDescriptorPin
		want       string
	}{
		{"the run's capture", provenanceOf(currentCapture), ticketsPin(currentCapture, previousCapture, currentCapture), ""},
		{"the run's capture, the only one approved", provenanceOf(currentCapture), ticketsPin(currentCapture, currentCapture), ""},
		{"no provenance", nil, ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance null", json.RawMessage("null"), ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance a string", currentCapture.Snapshot, ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance a member short", map[string]any{"snapshot": currentCapture.Snapshot, "statement": currentCapture.Statement}, ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance a member more", map[string]any{"snapshot": currentCapture.Snapshot, "statement": currentCapture.Statement, "binding": currentCapture.Binding, "note": "x"}, ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance in upper case", provenanceOf(with(currentCapture, func(p *GatewayDescriptorPair) { p.Snapshot = strings.ToUpper(p.Snapshot) })), ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance a binding without its digest", provenanceOf(with(currentCapture, func(p *GatewayDescriptorPair) { p.Binding = "tickets" })), ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"provenance a number", map[string]any{"snapshot": 1, "statement": currentCapture.Statement, "binding": currentCapture.Binding}, ticketsPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"another snapshot", provenanceOf(with(currentCapture, func(p *GatewayDescriptorPair) { p.Snapshot = "sha256:" + strings.Repeat("c1", 32) })), ticketsPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorPairNotApproved},
		{"another statement", provenanceOf(with(currentCapture, func(p *GatewayDescriptorPair) { p.Statement = "sha256:" + strings.Repeat("c2", 32) })), ticketsPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorPairNotApproved},
		{"another binding digest", provenanceOf(with(currentCapture, func(p *GatewayDescriptorPair) { p.Binding = "tickets@sha256:" + strings.Repeat("c3", 32) })), ticketsPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorPairNotApproved},
		{"another binding name", provenanceOf(with(currentCapture, func(p *GatewayDescriptorPair) { p.Binding = "notes@sha256:" + strings.Repeat("b3", 32) })), ticketsPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorPairNotApproved},
		{"the previous capture, approved, under a run on the current", provenanceOf(previousCapture), ticketsPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorPairNotRun},
		{"the previous capture under a run on it", provenanceOf(previousCapture), ticketsPin(previousCapture, previousCapture, currentCapture), ""},
		{"the current capture under a run on the previous", provenanceOf(currentCapture), ticketsPin(previousCapture, previousCapture, currentCapture), GatewayDescriptorPairNotRun},
		{"a binding the pin holds no entry for", provenanceOf(currentCapture), map[string]GatewayDescriptorPin{"notes": {Approved: []GatewayDescriptorPair{{Snapshot: currentCapture.Snapshot, Statement: currentCapture.Statement, Binding: "notes@sha256:" + strings.Repeat("b3", 32)}}, Run: GatewayDescriptorPair{Snapshot: currentCapture.Snapshot, Statement: currentCapture.Statement, Binding: "notes@sha256:" + strings.Repeat("b3", 32)}}}, GatewayDescriptorBindingNotPinned},
		{"the run's capture not approved", provenanceOf(currentCapture), ticketsPin(previousCapture, currentCapture), GatewayDescriptorRunNotApproved},
		{"no pin: the capture is ignored", provenanceOf(currentCapture), nil, ""},
		{"no pin: no provenance", nil, nil, ""},
		{"no pin: provenance of no form", "x", nil, ""},
		{"no pin: an unapproved capture", provenanceOf(testCapture("c")), nil, ""},
	}
	for _, path := range descriptorPaths {
		for _, c := range cases {
			t.Run(path.name+"/"+c.name, func(t *testing.T) {
				receipt, trust := path.signedWith(t, c.provenance)
				trust.Descriptors = c.pin
				if got := verdict(t, receipt, trust); got != c.want {
					t.Fatalf("verdict %q, want %q", got, c.want)
				}
			})
		}
	}
}

// A receipt whose signature or key fails is never given a provenance reason, and a pin whose run
// capture it does not approve is refused before the response is read.
func TestGatewayReceiptDescriptorPinOrder(t *testing.T) {
	clockAt(t, receiptServedAt)
	for _, path := range descriptorPaths {
		t.Run(path.name, func(t *testing.T) {
			receipt, trust := path.signedWith(t, provenanceOf(currentCapture))
			trust.Descriptors = ticketsPin(previousCapture, previousCapture, currentCapture)
			if got := verdict(t, receipt, trust); got != GatewayDescriptorPairNotRun {
				t.Fatalf("as signed: %q", got)
			}
			changed := maps.Clone(receipt)
			acquisition := maps.Clone(receipt["acquisition"].(map[string]any))
			acquisition["descriptorProvenance"] = provenanceOf(testCapture("c"))
			changed["acquisition"] = acquisition
			if got := verdict(t, changed, trust); got != "refused" {
				t.Fatalf("provenance changed after signing: %q", got)
			}
			delete(acquisition, "descriptorProvenance")
			if got := verdict(t, changed, trust); got != "refused" {
				t.Fatalf("provenance dropped after signing: %q", got)
			}
			other := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(newTestSigner(t, path.alg).public()), Alg: path.alg, Authority: "gateway:test", Admission: trust.Admission, Descriptors: trust.Descriptors}
			if got := verdict(t, receipt, other); got != "refused" {
				t.Fatalf("under another pinned key: %q", got)
			}
			// the run's capture not approved: refused so, though the response is not even a receipt
			trust.Descriptors = ticketsPin(previousCapture, currentCapture)
			if got := verdict(t, map[string]any{}, trust); got != GatewayDescriptorRunNotApproved {
				t.Fatalf("an unapproved run capture: %q", got)
			}
			if GatewayTrustProblem(trust) != GatewayDescriptorRunNotApproved {
				t.Fatal("trust problem")
			}
		})
	}
}

// The verification input is read before the pin's run capture (#398): an unapproved run capture with a
// malformed session is refused as the input, as the TypeScript verifier refuses it. And the call verifies
// under its own copy of the pin: a host that moves its run while a key's admission is looked up changes
// nothing this call accepts.
func TestGatewayReceiptDescriptorPinReadOnce(t *testing.T) {
	clockAt(t, receiptServedAt)
	v := receiptVectors(t)
	trust := &GatewayReceiptTrust{PublicKey: strings.Repeat("ab", 32), Authority: v.Authority, Descriptors: ticketsPin(previousCapture, currentCapture)}
	for _, session := range []string{"", "agent-", "unbound"} {
		_, _, err := VerifyGatewayResult(context.Background(), ToolResult{}, trust, receiptApproval(nil), receiptSnapshot(nil), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: session}, GatewayReceiptEnvelopeBytes)
		var refusal *GatewayDescriptorRefusal
		if err == nil || errors.As(err, &refusal) {
			t.Fatalf("session %q: %v", session, err)
		}
	}
	for _, path := range descriptorPaths[2:] {
		t.Run(path.name, func(t *testing.T) {
			receipt, trust := path.signedWith(t, provenanceOf(previousCapture))
			trust.Descriptors = ticketsPin(currentCapture, previousCapture, currentCapture)
			lookup := trust.Admission
			trust.Admission = func(ctx context.Context, keyID string) ([]byte, error) {
				entry := trust.Descriptors["tickets"]
				entry.Run = previousCapture
				trust.Descriptors["tickets"] = entry
				return lookup(ctx, keyID)
			}
			if got := verdict(t, receipt, trust); got != GatewayDescriptorPairNotRun {
				t.Fatalf("the pin moved during the lookup: %q", got)
			}
			if got := verdict(t, receipt, trust); got != "" {
				t.Fatalf("the next call, under the moved pin: %q", got)
			}
		})
	}
}

func TestGatewayReceiptDescriptorPinForm(t *testing.T) {
	pinOf := func(change func(map[string]GatewayDescriptorPin)) map[string]GatewayDescriptorPin {
		pin := ticketsPin(currentCapture, previousCapture, currentCapture)
		change(pin)
		return pin
	}
	entry := func(change func(*GatewayDescriptorPin)) func(map[string]GatewayDescriptorPin) {
		return func(pin map[string]GatewayDescriptorPin) {
			e := pin["tickets"]
			e.Approved = append([]GatewayDescriptorPair{}, e.Approved...)
			change(&e)
			pin["tickets"] = e
		}
	}
	rename := func(name string) func(map[string]GatewayDescriptorPin) {
		return func(pin map[string]GatewayDescriptorPin) {
			pin[name] = pin["tickets"]
			delete(pin, "tickets")
		}
	}
	four := []GatewayDescriptorPair{testCapture("a"), testCapture("b"), testCapture("c"), testCapture("d")}
	notes := GatewayDescriptorPair{Snapshot: currentCapture.Snapshot, Statement: currentCapture.Statement, Binding: "notes@sha256:" + strings.Repeat("b3", 32)}
	const malformed = "invalid pinned Gateway descriptor provenance"
	for _, c := range []struct {
		name string
		pin  map[string]GatewayDescriptorPin
		want string
	}{
		{"as made", pinOf(func(map[string]GatewayDescriptorPin) {}), ""},
		{"none", nil, ""},
		{"empty", map[string]GatewayDescriptorPin{}, malformed},
		{"four approved", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved = four })), ""},
		{"five approved", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved = append(four, testCapture("e")) })), malformed},
		{"none approved", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved = nil })), malformed},
		{"one approved twice", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved = []GatewayDescriptorPair{currentCapture, currentCapture} })), malformed},
		{"no run", pinOf(entry(func(e *GatewayDescriptorPin) { e.Run = GatewayDescriptorPair{} })), malformed},
		{"a run of another binding", pinOf(entry(func(e *GatewayDescriptorPin) { e.Run = notes })), malformed},
		{"an approved capture of another binding", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved[0] = notes })), malformed},
		{"a snapshot in upper case", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved[0].Snapshot = strings.ToUpper(e.Approved[0].Snapshot) })), malformed},
		{"a statement without its prefix", pinOf(entry(func(e *GatewayDescriptorPin) {
			e.Approved[0].Statement = strings.TrimPrefix(e.Approved[0].Statement, "sha256:")
		})), malformed},
		{"a binding without its digest", pinOf(entry(func(e *GatewayDescriptorPin) { e.Approved[0].Binding = "tickets" })), malformed},
		{"a run statement short", pinOf(entry(func(e *GatewayDescriptorPin) { e.Run.Statement = e.Run.Statement[:70] })), malformed},
		{"a binding name empty", pinOf(rename("")), malformed},
		{"a binding name of a dot", pinOf(rename(".")), malformed},
		{"a binding name with a slash", pinOf(rename("a/b")), malformed},
		{"a binding name with an at", pinOf(rename("tickets@x")), malformed},
		{"a binding name not its captures'", pinOf(rename("notes")), malformed},
		{"the run not approved", pinOf(entry(func(e *GatewayDescriptorPin) { e.Run = testCapture("c") })), GatewayDescriptorRunNotApproved},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := GatewayTrustProblem(&GatewayReceiptTrust{PublicKey: strings.Repeat("ab", 32), Authority: "gateway:test", Descriptors: c.pin}); got != c.want {
				t.Fatalf("problem %q, want %q", got, c.want)
			}
		})
	}
	// A pin malformed in one binding and with an unapproved run in another is malformed, whatever
	// order the map is walked in.
	both := ticketsPin(previousCapture, currentCapture)
	both["notes"] = GatewayDescriptorPin{Approved: []GatewayDescriptorPair{notes}, Run: GatewayDescriptorPair{}}
	for range 32 {
		if got := GatewayTrustProblem(&GatewayReceiptTrust{PublicKey: strings.Repeat("ab", 32), Authority: "gateway:test", Descriptors: both}); got != malformed {
			t.Fatalf("problem %q", got)
		}
	}
}

// The declared trust holds the package's own copy of the pin: the host's later edit of its map or
// of a capture in it changes nothing the gate verifies under.
func TestGatewayReceiptDescriptorPinIsDeclaredByCopy(t *testing.T) {
	v := receiptVectors(t)
	pin := newTestSigner(t, "")
	host := ticketsPin(currentCapture, previousCapture, currentCapture)
	trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(pin.public()), Authority: v.Authority, Descriptors: host}
	served := currentCapture
	execute := func(ctx context.Context, _ json.RawMessage) (ToolResult, error) {
		invocation, ok := GatewayInvocation(ctx)
		if !ok {
			return ToolResult{}, errors.New("invocation context missing")
		}
		envelope, _, _ := syntheticReceipt(t, v, nil)
		envelope["session"] = invocation.ReceiptSession
		receipt := envelope["receipt"].(map[string]any)
		receipt["sessionId"] = invocation.ReceiptSession
		receipt["keyId"] = pin.keyID()
		receipt["acquisition"].(map[string]any)["descriptorProvenance"] = provenanceOf(served)
		signRecord(t, pin, "judgment-pack-gateway/receipt/3:", receipt)
		return receiptOuter(t, envelope), nil
	}
	tool := HostTool{Name: v.Tool, Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read-external"}, Description: "approved", InputSchema: json.RawMessage(`{"type":"object"}`), Execute: execute, Source: &ToolSource{Kind: "mcp", ID: "tickets", Trust: "connected", ToolListDigest: receiptHash(receiptSnapshot(nil)), DescriptorSnapshot: receiptSnapshot(nil), DescriptorApproval: receiptApproval(nil), GatewayReceipt: trust, CurrentDescriptorSnapshot: func(context.Context) ([]byte, error) { return receiptSnapshot(nil), nil }}}
	declared, err := DeclareSources([]HostTool{tool}, nil)
	if err != nil || len(declared.HostTools) != 1 {
		t.Fatalf("declaration: %v", err)
	}
	want := cloneGatewayDescriptors(host)
	// the host moves its own run to the previous capture and replaces a capture in place
	entry := host["tickets"]
	entry.Run = previousCapture
	entry.Approved[1] = testCapture("c")
	host["tickets"] = entry
	host["notes"] = GatewayDescriptorPin{}
	if got := declared.HostTools[0].Source.GatewayReceipt.Descriptors; !reflect.DeepEqual(got, want) {
		t.Fatalf("the declared pin changed with the host's: %v", got)
	}
	rows := []contract.ProvenanceSourceFigures{}
	policy := Defaults
	gate := NewSourceGate(declared, &policy, "marker", "json-schema", func() *[]contract.ProvenanceSourceFigures { return &rows }, nil)
	offered := declared.HostTools[0]
	if _, err := gate.Call(context.Background(), offered.Name, v.Args, offered.Execute); err != nil {
		t.Fatalf("the run's capture was refused: %v", err)
	}
	served = previousCapture
	if _, err := gate.Call(context.Background(), offered.Name, v.Args, offered.Execute); err == nil {
		t.Fatal("a receipt of the previous capture was kept under a run on the current")
	}
}

// A source whose pin is malformed, or whose run capture its pin does not approve, is not declared.
func TestGatewayReceiptDescriptorPinRefusedAtDeclaration(t *testing.T) {
	v := receiptVectors(t)
	for _, pin := range []map[string]GatewayDescriptorPin{{}, ticketsPin(previousCapture, currentCapture)} {
		tool := HostTool{Name: v.Tool, Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read-external"}, Description: "approved", InputSchema: json.RawMessage(`{"type":"object"}`), Execute: func(context.Context, json.RawMessage) (ToolResult, error) { return ToolResult{}, nil }, Source: &ToolSource{Kind: "mcp", ID: "tickets", Trust: "connected", ToolListDigest: receiptHash(receiptSnapshot(nil)), DescriptorSnapshot: receiptSnapshot(nil), DescriptorApproval: receiptApproval(nil), GatewayReceipt: &GatewayReceiptTrust{PublicKey: strings.Repeat("ab", 32), Authority: v.Authority, Descriptors: pin}, CurrentDescriptorSnapshot: func(context.Context) ([]byte, error) { return receiptSnapshot(nil), nil }}}
		if _, err := DeclareSources([]HostTool{tool}, nil); err == nil || !strings.Contains(err.Error(), "Gateway receipt trust requires valid pins") {
			t.Fatalf("pin %v: %v", pin, err)
		}
	}
}

// The customer statement (#401). The form is the pin's choice: a binding marked Customer verifies
// only with the statement over the call, the approved binding reference and the run capture's
// snapshot; any other only with the statement over the call alone. Neither is accepted in the
// other's place, and a receipt is never read under both.
func TestGatewayReceiptCustomerStatement(t *testing.T) {
	clockAt(t, receiptServedAt)
	approved := receiptApproval(nil).Binding
	customerPin := func(run GatewayDescriptorPair, approved ...GatewayDescriptorPair) map[string]GatewayDescriptorPin {
		pin := ticketsPin(run, approved...)
		entry := pin["tickets"]
		entry.Customer = true
		pin["tickets"] = entry
		return pin
	}
	onRun := customerStatement(t, approved, currentCapture.Snapshot)
	cases := []struct {
		name       string
		statement  any
		provenance any
		pin        map[string]GatewayDescriptorPin
		want       string
	}{
		{"customer pin, the customer statement", onRun, provenanceOf(currentCapture), customerPin(currentCapture, previousCapture, currentCapture), ""},
		{"customer pin, the statement over the call alone", nil, provenanceOf(currentCapture), customerPin(currentCapture, currentCapture), GatewayDescriptorStatementDiffers},
		{"customer pin, another snapshot stated", customerStatement(t, approved, previousCapture.Snapshot), provenanceOf(currentCapture), customerPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorStatementDiffers},
		{"customer pin, another binding digest stated", customerStatement(t, currentCapture.Binding, currentCapture.Snapshot), provenanceOf(currentCapture), customerPin(currentCapture, currentCapture), GatewayDescriptorStatementDiffers},
		{"customer pin, another binding name stated", customerStatement(t, "notes@sha256:"+strings.Repeat("a", 64), currentCapture.Snapshot), provenanceOf(currentCapture), customerPin(currentCapture, currentCapture), GatewayDescriptorStatementDiffers},
		{"customer pin, a statement of no form", "x", provenanceOf(currentCapture), customerPin(currentCapture, currentCapture), GatewayDescriptorStatementDiffers},
		{"customer pin, the customer statement, no provenance: the pin's reason first", onRun, nil, customerPin(currentCapture, currentCapture), GatewayDescriptorProvenanceAbsent},
		{"customer pin, the earlier capture's receipt: the pin's reason first", customerStatement(t, approved, previousCapture.Snapshot), provenanceOf(previousCapture), customerPin(currentCapture, previousCapture, currentCapture), GatewayDescriptorPairNotRun},
		{"customer pin, a run on the earlier capture", customerStatement(t, approved, previousCapture.Snapshot), provenanceOf(previousCapture), customerPin(previousCapture, previousCapture, currentCapture), ""},
		{"plain pin, the customer statement", onRun, provenanceOf(currentCapture), ticketsPin(currentCapture, currentCapture), GatewayDescriptorStatementCustomer},
		{"plain pin, customer false, the customer statement", onRun, provenanceOf(currentCapture), map[string]GatewayDescriptorPin{"tickets": {Approved: []GatewayDescriptorPair{currentCapture}, Run: currentCapture, Customer: false}}, GatewayDescriptorStatementCustomer},
		{"plain pin, a customer statement over another snapshot", customerStatement(t, approved, previousCapture.Snapshot), provenanceOf(currentCapture), ticketsPin(currentCapture, previousCapture, currentCapture), "refused"},
		{"plain pin, a statement of no form", "x", provenanceOf(currentCapture), ticketsPin(currentCapture, currentCapture), "refused"},
		{"plain pin, the statement over the call alone", nil, provenanceOf(currentCapture), ticketsPin(currentCapture, currentCapture), ""},
		{"no pin, the customer statement", onRun, provenanceOf(currentCapture), nil, "refused"},
		{"no pin, the statement over the call alone", nil, nil, nil, ""},
		{"a pin for another binding marked customer, the customer statement", onRun, provenanceOf(currentCapture), map[string]GatewayDescriptorPin{"notes": {Approved: []GatewayDescriptorPair{{Snapshot: currentCapture.Snapshot, Statement: currentCapture.Statement, Binding: "notes@sha256:" + strings.Repeat("b3", 32)}}, Run: GatewayDescriptorPair{Snapshot: currentCapture.Snapshot, Statement: currentCapture.Statement, Binding: "notes@sha256:" + strings.Repeat("b3", 32)}, Customer: true}}, "refused"},
	}
	for _, path := range descriptorPaths {
		for _, c := range cases {
			t.Run(path.name+"/"+c.name, func(t *testing.T) {
				receipt, trust := path.signedAs(t, c.provenance, c.statement)
				trust.Descriptors = c.pin
				if got := verdict(t, receipt, trust); got != c.want {
					t.Fatalf("verdict %q, want %q", got, c.want)
				}
			})
		}
	}
}

// A customer statement's refusal is the last of the receipt's: a receipt whose endpoint fails is
// never given it.
func TestGatewayReceiptCustomerStatementOrder(t *testing.T) {
	clockAt(t, receiptServedAt)
	receipt, trust := descriptorPaths[0].signedAs(t, provenanceOf(currentCapture), nil)
	pin := ticketsPin(currentCapture, currentCapture)
	entry := pin["tickets"]
	entry.Customer = true
	pin["tickets"] = entry
	trust.Descriptors = pin
	v := receiptVectors(t)
	envelope, _, _ := syntheticReceipt(t, v, nil)
	envelope["receipt"] = receipt
	endpoint := "https://example.invalid/mcp"
	_, _, err := VerifyGatewayResult(context.Background(), receiptOuter(t, envelope), trust, receiptApproval(&endpoint), receiptSnapshot(&endpoint), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session}, GatewayReceiptEnvelopeBytes)
	var refusal *GatewayDescriptorRefusal
	if err == nil || errors.As(err, &refusal) {
		t.Fatalf("a receipt whose endpoint differs: %v", err)
	}
}

// #403: a receipt's other checks come before the pin's reasons, its signed artifact's shape and a
// cancellation among them; a descriptor refusal is a GatewayReceiptRefusal whose Check is its Reason.
func TestGatewayReceiptDescriptorReasonsLast(t *testing.T) {
	clockAt(t, receiptServedAt)
	v := receiptVectors(t)
	signed := func(artifact map[string]any) (map[string]any, *GatewayReceiptTrust) {
		envelope, trust, key := syntheticReceipt(t, v, nil)
		receipt := envelope["receipt"].(map[string]any)
		receipt["acquisition"].(map[string]any)["descriptorProvenance"] = provenanceOf(previousCapture)
		envelope["result"] = artifact
		receipt["resultDigest"] = receiptHash(receiptJSON(artifact))
		receiptSign(receipt, key)
		trust.Descriptors = ticketsPin(currentCapture, previousCapture, currentCapture)
		return envelope, trust
	}
	verify := func(envelope map[string]any, trust *GatewayReceiptTrust) error {
		_, _, err := VerifyGatewayResult(context.Background(), receiptOuter(t, envelope), trust, receiptApproval(nil), receiptSnapshot(nil), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session}, GatewayReceiptEnvelopeBytes)
		return err
	}
	var refusal *GatewayReceiptRefusal
	var reason *GatewayDescriptorRefusal
	err := verify(signed(v.Artifact))
	if !errors.As(err, &reason) || reason.Reason != GatewayDescriptorPairNotRun || !errors.As(err, &refusal) || refusal.Check != GatewayDescriptorPairNotRun {
		t.Fatalf("a well-formed artifact: %v", err)
	}
	for _, artifact := range []map[string]any{{"content": "seven"}, {"content": []any{}, "isError": "yes"}} {
		err := verify(signed(artifact))
		if errors.As(err, &reason) || !errors.As(err, &refusal) || refusal.Check != GatewayCheckArtifact {
			t.Fatalf("artifact %v: %v", artifact, err)
		}
	}
	// cancelled while a key's admission is looked up: refused as cancelled, never with the pin's reason
	receipt, trust := descriptorPaths[2].signedWith(t, provenanceOf(previousCapture))
	trust.Descriptors = ticketsPin(currentCapture, previousCapture, currentCapture)
	ctx, cancel := context.WithCancel(context.Background())
	lookup := trust.Admission
	trust.Admission = func(c context.Context, keyID string) ([]byte, error) { cancel(); return lookup(c, keyID) }
	envelope, _, _ := syntheticReceipt(t, v, nil)
	envelope["receipt"] = receipt
	_, _, err = VerifyGatewayResult(ctx, receiptOuter(t, envelope), trust, receiptApproval(nil), receiptSnapshot(nil), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session}, GatewayReceiptEnvelopeBytes)
	if errors.As(err, &reason) || !errors.As(err, &refusal) || refusal.Check != GatewayCheckCancelled {
		t.Fatalf("cancelled during the lookup: %v", err)
	}
}

// flippingContext is done from its Nth question on: Err answers nil until it has been asked after
// times, and context.Canceled from then.
type flippingContext struct {
	context.Context
	after, asked int
}

func (c *flippingContext) Err() error {
	c.asked++
	if c.asked > c.after {
		return context.Canceled
	}
	return nil
}

// #438: the verifier asks whether the context is done at the start and once more after the receipt's last
// check, before the pin's reasons are given, so a call cancelled in between is refused as cancelled and
// never with the pin's reason. The receipt here is signed by the pinned key, so no admission lookup asks.
func TestGatewayReceiptCancelledBeforeTheDescriptorReasons(t *testing.T) {
	clockAt(t, receiptServedAt)
	v := receiptVectors(t)
	envelope, trust, key := syntheticReceipt(t, v, nil)
	receipt := envelope["receipt"].(map[string]any)
	receipt["acquisition"].(map[string]any)["descriptorProvenance"] = provenanceOf(previousCapture)
	receiptSign(receipt, key)
	trust.Descriptors = ticketsPin(currentCapture, previousCapture, currentCapture)
	verify := func(ctx context.Context) error {
		_, _, err := VerifyGatewayResult(ctx, receiptOuter(t, envelope), trust, receiptApproval(nil), receiptSnapshot(nil), v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session}, GatewayReceiptEnvelopeBytes)
		return err
	}
	var refusal *GatewayReceiptRefusal
	var reason *GatewayDescriptorRefusal
	counting := &flippingContext{Context: context.Background(), after: 1 << 30}
	if err := verify(counting); !errors.As(err, &reason) || reason.Reason != GatewayDescriptorPairNotRun {
		t.Fatalf("a call never cancelled: %v", err)
	}
	if counting.asked < 2 {
		t.Fatalf("the context was asked %d times, not at the start and again before the pin's reasons", counting.asked)
	}
	// Done from the last question on: the one before the pin's reasons.
	err := verify(&flippingContext{Context: context.Background(), after: counting.asked - 1})
	if errors.As(err, &reason) || !errors.As(err, &refusal) || refusal.Check != GatewayCheckCancelled {
		t.Fatalf("cancelled before the pin's reasons: %v", err)
	}
}

// #403: a pin's entry read from JSON is read as the TypeScript verifier reads it: "customer": null, a
// customer that is not a boolean, or another member is malformed, never read as false or dropped.
func TestGatewayDescriptorPinJSON(t *testing.T) {
	capture, _ := json.Marshal(currentCapture)
	for _, c := range []struct {
		customer string
		ok       bool
		want     bool
	}{{"", true, false}, {`,"customer":true`, true, true}, {`,"customer":false`, true, false}, {`,"customer":null`, false, false}, {`,"customer":"true"`, false, false}, {`,"customer":1`, false, false}, {`,"note":true`, false, false}, {`,"Customer":true`, false, false}} {
		var trust GatewayReceiptTrust
		err := json.Unmarshal([]byte(`{"publicKey":"`+strings.Repeat("ab", 32)+`","authority":"gateway:test","descriptors":{"tickets":{"approved":[`+string(capture)+`],"run":`+string(capture)+c.customer+`}}}`), &trust)
		if c.ok != (err == nil) || err != nil && err.Error() != gatewayDescriptorPinMalformed {
			t.Fatalf("%s: %v", c.customer, err)
		}
		if c.ok && (trust.Descriptors["tickets"].Customer != c.want || GatewayTrustProblem(&trust) != "") {
			t.Fatalf("%s: read as %+v", c.customer, trust.Descriptors["tickets"])
		}
	}
}

// #438: a capture of a pin read from JSON is read as the TypeScript verifier reads it: exactly snapshot,
// statement and binding, so a member more, or one spelled in another letter case, is malformed and never
// dropped or matched to a field by case.
func TestGatewayDescriptorPairJSON(t *testing.T) {
	capture, _ := json.Marshal(currentCapture)
	more := strings.TrimSuffix(string(capture), "}") + `,"note":"x"}`
	cased := strings.Replace(string(capture), `"snapshot"`, `"Snapshot"`, 1)
	for name, c := range map[string]struct {
		approved, run string
		ok            bool
	}{
		"as made":                            {string(capture), string(capture), true},
		"an approved capture, a member more": {more, string(capture), false},
		"the run, a member more":             {string(capture), more, false},
		"a member in another case":           {string(capture), cased, false},
	} {
		var trust GatewayReceiptTrust
		err := json.Unmarshal([]byte(`{"publicKey":"`+strings.Repeat("ab", 32)+`","authority":"gateway:test","descriptors":{"tickets":{"approved":[`+c.approved+`],"run":`+c.run+`}}}`), &trust)
		if c.ok != (err == nil) || err != nil && err.Error() != gatewayDescriptorPinMalformed {
			t.Fatalf("%s: %v", name, err)
		}
		if c.ok && GatewayTrustProblem(&trust) != "" {
			t.Fatalf("%s: the pin read as made is refused: %q", name, GatewayTrustProblem(&trust))
		}
	}
}

// #403: a source declared with a pin marked Customer keeps the mark in the package's own copy, whatever the
// host does to its own after, and its customer receipts verify through the gate.
func TestGatewayReceiptCustomerPinIsDeclaredByCopy(t *testing.T) {
	v := receiptVectors(t)
	pin := newTestSigner(t, "")
	host := ticketsPin(currentCapture, currentCapture)
	entry := host["tickets"]
	entry.Customer = true
	host["tickets"] = entry
	trust := &GatewayReceiptTrust{PublicKey: hex.EncodeToString(pin.public()), Authority: v.Authority, Descriptors: host}
	statement := customerStatement(t, receiptApproval(nil).Binding, currentCapture.Snapshot)
	execute := func(ctx context.Context, _ json.RawMessage) (ToolResult, error) {
		invocation, _ := GatewayInvocation(ctx)
		envelope, _, _ := syntheticReceipt(t, v, nil)
		envelope["session"] = invocation.ReceiptSession
		receipt := envelope["receipt"].(map[string]any)
		receipt["sessionId"] = invocation.ReceiptSession
		receipt["keyId"] = pin.keyID()
		receipt["acquisition"].(map[string]any)["descriptorProvenance"] = provenanceOf(currentCapture)
		receipt["acquisition"].(map[string]any)["statement"] = statement
		signRecord(t, pin, "judgment-pack-gateway/receipt/3:", receipt)
		return receiptOuter(t, envelope), nil
	}
	tool := HostTool{Name: v.Tool, Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read-external"}, Description: "approved", InputSchema: json.RawMessage(`{"type":"object"}`), Execute: execute, Source: &ToolSource{Kind: "mcp", ID: "tickets", Trust: "connected", ToolListDigest: receiptHash(receiptSnapshot(nil)), DescriptorSnapshot: receiptSnapshot(nil), DescriptorApproval: receiptApproval(nil), GatewayReceipt: trust, CurrentDescriptorSnapshot: func(context.Context) ([]byte, error) { return receiptSnapshot(nil), nil }}}
	declared, err := DeclareSources([]HostTool{tool}, nil)
	if err != nil || len(declared.HostTools) != 1 {
		t.Fatalf("declaration: %v", err)
	}
	entry.Customer = false
	host["tickets"] = entry
	if !declared.HostTools[0].Source.GatewayReceipt.Descriptors["tickets"].Customer {
		t.Fatal("the declared pin lost its customer mark")
	}
	rows := []contract.ProvenanceSourceFigures{}
	policy := Defaults
	gate := NewSourceGate(declared, &policy, "marker", "json-schema", func() *[]contract.ProvenanceSourceFigures { return &rows }, nil)
	offered := declared.HostTools[0]
	if _, err := gate.Call(context.Background(), offered.Name, v.Args, offered.Execute); err != nil {
		t.Fatalf("the customer receipt was refused: %v", err)
	}
}
