package gatewaybridge

// The cross-repository leg (ADR-0034, test 12): the helper as a host uses it, against the MCP front of
// a real gateway at the pinned commit, with receipts signed by that gateway's own signer. The package
// verifies each receipt; nothing here signs one. scripts/gateway-receipt-check.mjs starts the
// producer and names its fixture in JP_AGENT_GATEWAY_FIXTURE. Without it these tests are skipped.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
)

// liveFront is one flow of the producer's fixture: a front, its signer's trust and the approved
// declaration, with the descriptor provenance the signer puts in each live receipt.
type liveFront struct {
	EngineVersion  string                            `json:"engineVersion"`
	URL            string                            `json:"url"`
	SnapshotText   string                            `json:"snapshotText"`
	SnapshotDigest string                            `json:"snapshotDigest"`
	Tool           string                            `json:"tool"`
	Trust          runcontext.GatewayReceiptTrust    `json:"trust"`
	Approval       runcontext.DescriptorApproval     `json:"approval"`
	Descriptors    *runcontext.GatewayDescriptorPair `json:"descriptors"`
	Stdio          *liveFront                        `json:"stdio"`
	Engine57       *liveFront                        `json:"engine57"`
}

func liveFronts(t *testing.T) liveFront {
	t.Helper()
	path := os.Getenv("JP_AGENT_GATEWAY_FIXTURE")
	if path == "" {
		t.Skip("the real gateway producer was not started")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f liveFront
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Stdio == nil || f.Engine57 == nil {
		t.Fatal("the producer's fixture lacks a flow")
	}
	return f
}

// livePin is the pin a host gives for the flow's approved declaration: the trust with a descriptor
// pin for the binding, its run capture the provenance the producer wrote.
func livePin(t *testing.T, f liveFront) Pin {
	t.Helper()
	if f.Descriptors == nil {
		t.Fatal("the producer wrote no descriptor provenance for the live operation")
	}
	trust := f.Trust
	name := f.Approval.Binding[:strings.IndexByte(f.Approval.Binding, '@')]
	run := *f.Descriptors
	trust.Descriptors = map[string]runcontext.GatewayDescriptorPin{name: {Approved: []runcontext.GatewayDescriptorPair{run}, Run: run}}
	approval := f.Approval
	return Pin{Snapshot: []byte(f.SnapshotText), Digest: f.SnapshotDigest, Approval: &approval, Trust: &trust, Tools: []string{f.Tool}}
}

func liveBridge(t *testing.T, f liveFront, pin Pin, asked *[]Purpose) *Bridge {
	t.Helper()
	credentials := func(_ context.Context, request CredentialRequest) (Credentials, error) {
		*asked = append(*asked, request.Purpose)
		return Credentials{Bearer: "synthetic-bridge-bearer"}, nil
	}
	b, err := New(Options{Endpoint: f.URL, Credentials: credentials, Source: Source{ID: "tickets", Trust: "connected"}, Pin: pin})
	if err != nil {
		t.Fatalf("the helper was not made for the real front: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// At engine version 58, for the remote and the stdio flow: the front's listing holds the pin, the call
// goes through the package's source gate, and the package verifies the real signer's receipt.
func TestGatewayLiveCallIsVerified(t *testing.T) {
	fronts := liveFronts(t)
	for _, f := range []liveFront{fronts, *fronts.Stdio} {
		if f.EngineVersion != "58" {
			t.Fatalf("the producer ran engine version %q, want 58", f.EngineVersion)
		}
		var asked []Purpose
		b := liveBridge(t, f, livePin(t, f), &asked)
		observed, err := b.CurrentDescriptorSnapshot(context.Background())
		if err != nil {
			t.Fatalf("the real front's listing was refused: %v", err)
		}
		if !bytes.Equal(observed, []byte(f.SnapshotText)) {
			t.Fatal("the observation returned other bytes than the pin's")
		}
		done := callThroughGate(t, b.Tools(), f.Tool, `{"id":7}`, "call-1")
		if done.declared != nil || done.err != nil || done.gateErr != nil {
			t.Fatalf("the call through the gate: %v, %v, %v", done.declared, done.err, done.gateErr)
		}
		if !done.ran || !strings.HasPrefix(done.receiptSession, "agent-") {
			t.Fatalf("the call ran %v in session %q", done.ran, done.receiptSession)
		}
		if done.gateResult.IsError != nil && *done.gateResult.IsError {
			t.Fatal("the verified result is an error")
		}
		if len(asked) == 0 || asked[0] != PurposeInitialize || asked[len(asked)-1] != PurposeCall {
			t.Fatalf("the callback was asked for %v", asked)
		}
	}
}

// One version below, the front's signer mints another session id than the one the call named, and the
// package withholds the result: the minimum engine version the host guide states.
func TestGatewayLiveEngine57IsWithheld(t *testing.T) {
	f := *liveFronts(t).Engine57
	var asked []Purpose
	b := liveBridge(t, f, livePin(t, f), &asked)
	done := callThroughGate(t, b.Tools(), f.Tool, `{"id":7}`, "call-1")
	if done.declared != nil || !done.ran || done.err != nil {
		t.Fatalf("the call did not reach the front: %v, %v", done.declared, done.err)
	}
	if done.gateErr == nil {
		t.Fatal("the package kept a result whose receipt names another session")
	}
}

// A pin whose run capture names another statement than the front serves is refused at the first
// observation, before any call is sent.
func TestGatewayLiveAnotherStatementIsRefused(t *testing.T) {
	f := liveFronts(t)
	pin := livePin(t, f)
	name := f.Approval.Binding[:strings.IndexByte(f.Approval.Binding, '@')]
	entry := pin.Trust.Descriptors[name]
	entry.Run.Statement = "sha256:" + strings.Repeat("e7", 32)
	entry.Approved = []runcontext.GatewayDescriptorPair{entry.Run}
	pin.Trust.Descriptors[name] = entry
	var asked []Purpose
	b := liveBridge(t, f, pin, &asked)
	wantRefusal(t, observe(b), StatementChanged, NotStarted)
	for _, purpose := range asked {
		if purpose == PurposeCall {
			t.Fatal("a call was sent")
		}
	}
}
