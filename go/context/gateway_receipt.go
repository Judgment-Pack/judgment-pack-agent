package runcontext

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

const GatewayReceiptEnvelopeBytes = (8 << 20) + 4096

// GatewayReceiptTrust is provisioned independently of any response or model input.
//
// PublicKey is the gateway's key in lowercase hex, of the algorithm Alg names: without Alg, an
// Ed25519 key (32 bytes); with Alg "ES256", a P-256 key as a compressed point (33 bytes), the
// form the gateway's /publickey answers. Alg is never inferred from the key's length.
//
// Admission, optional, returns the key-admission statement that admits keyID (the gateway's
// ADR-0068): the bytes GET /publickey/admission/{keyID} answers at the gateway, or nil where none
// does. It is called only for a receipt whose keyId is not the pinned key's, which a gateway with
// receiptKeyWindow signs with a short-lived key. The statement is verified against the pin on
// every call; its bytes are evidence, not trust, so the host may fetch them through the same
// front and cache them. Without Admission such a receipt is refused, as before.
//
// Descriptors, optional, pins descriptor provenance (#396; the gateway's SPEC §9): per binding
// name, the descriptor captures the host approved and the one the run started under. A receipt of
// a call whose source is approved under a pinned binding verifies only where its acquisition's
// descriptorProvenance is that run capture, all three members; a binding with no entry is refused
// while the pin holds entries for others. A failing receipt is refused with a
// GatewayDescriptorRefusal, after its signature and key verified. A nil Descriptors reads no
// provenance, as before; an empty non-nil one is malformed.
//
// A pin marked Customer says its binding's source is a customer binding with a pinned descriptor
// snapshot, whose statement the gateway makes over the call, the binding reference and the
// snapshot's digest (#401). Its receipts verify only with that statement, over
// DescriptorApproval.Binding and the run capture's snapshot; any other binding's verify only with
// the statement over the call alone.
type GatewayReceiptTrust struct {
	PublicKey   string                                                  `json:"publicKey"`
	Alg         string                                                  `json:"alg,omitempty"`
	Authority   string                                                  `json:"authority"`
	Adapter     *GatewayAdapterIdentity                                 `json:"adapter,omitempty"`
	Descriptors map[string]GatewayDescriptorPin                         `json:"descriptors,omitempty"`
	Admission   func(ctx context.Context, keyID string) ([]byte, error) `json:"-"`
}

// GatewayAdapterIdentity is an optional independent pin; omission leaves adapter identity unverified.
type GatewayAdapterIdentity struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}
type gatewayInvocationKey struct{}

// GatewayExecutionContext is the package-created per-acquisition receipt session.
type GatewayExecutionContext struct{ ReceiptSession string }

// GatewayInvocation returns a detached executor context, or false outside an admitted Gateway call.
func GatewayInvocation(ctx context.Context) (GatewayExecutionContext, bool) {
	v, ok := ctx.Value(gatewayInvocationKey{}).(GatewayExecutionContext)
	return v, ok
}
func beginGatewayInvocation(ctx context.Context) (context.Context, GatewayExecutionContext, error) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return ctx, GatewayExecutionContext{}, err
	}
	v := GatewayExecutionContext{ReceiptSession: "agent-" + hex.EncodeToString(nonce)}
	return context.WithValue(ctx, gatewayInvocationKey{}, v), v, nil
}
func GatewayTrustProblem(trust *GatewayReceiptTrust) string {
	if trust == nil || trust.Adapter != nil && (trust.Adapter.Name == "" || U16Length(trust.Adapter.Name) > 2048 || U16Length(trust.Adapter.Version) > 256 || !strings.HasPrefix(trust.Adapter.Digest, "sha256:") || !gatewayHex(strings.TrimPrefix(trust.Adapter.Digest, "sha256:"), 32)) || len(trust.Authority) == 0 || U16Length(trust.Authority) > 256 {
		return "invalid pinned Gateway receipt trust"
	}
	if _, ok := gatewayKeyHex(trust.Alg, trust.PublicKey, false); !ok {
		return "invalid pinned Gateway receipt trust"
	}
	return gatewayDescriptorPinProblem(trust.Descriptors)
}
func gatewayHex(s string, n int) bool {
	if len(s) != n*2 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func gatewayDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}
func gatewayCommitment(salt any, label string, v any) (string, error) {
	text, ok := salt.(string)
	if !ok || !gatewayHex(text, 32) {
		return "", errors.New("invalid salt")
	}
	raw, _ := hex.DecodeString(text)
	return gatewayDigest(append(append(raw, []byte(label)...), []byte(descriptorCanonical(v))...)), nil
}
func gatewayReceiptError() error { return errors.New("Gateway receipt verification failed") }

// VerifyGatewayResult verifies signed receipt fields and exact artifact/call; descriptor taxonomy is separately approved.
func VerifyGatewayResult(ctx context.Context, raw ToolResult, trust *GatewayReceiptTrust, approval *DescriptorApproval, snapshotBytes []byte, tool string, args json.RawMessage, invocation GatewayExecutionContext, maxBytes int) (ToolResult, string, error) {
	fail := func() (ToolResult, string, error) { return ToolResult{}, "", gatewayReceiptError() }
	// The trust is read once, here (#398): the call verifies under its own copy of the pins, so nothing the
	// host does to its trust while a key's admission is looked up changes what this call accepts.
	if trust != nil {
		pinned := *trust
		pinned.Descriptors = cloneGatewayDescriptors(trust.Descriptors)
		if trust.Adapter != nil {
			adapter := *trust.Adapter
			pinned.Adapter = &adapter
		}
		trust = &pinned
	}
	if ctx == nil || ctx.Err() != nil || approval == nil || invocation.ReceiptSession == "" || len(invocation.ReceiptSession) != 70 || !strings.HasPrefix(invocation.ReceiptSession, "agent-") || !gatewayHex(strings.TrimPrefix(invocation.ReceiptSession, "agent-"), 32) || maxBytes <= 0 || maxBytes > GatewayReceiptEnvelopeBytes || tool == "" || U16Length(tool) > 128 || len(args) > 1<<20 {
		return fail()
	}
	// A pin whose run capture it does not approve is the host's error, refused with its reason after the
	// verification input is read and before the response is, as the TypeScript verifier does (#398).
	trustProblem := GatewayTrustProblem(trust)
	if trustProblem == GatewayDescriptorRunNotApproved {
		return ToolResult{}, "", &GatewayDescriptorRefusal{Reason: trustProblem}
	}
	if trustProblem != "" {
		return fail()
	}
	snapshot, err := ReadDescriptorSnapshot(snapshotBytes)
	if err != nil || DescriptorApprovalProblem(snapshot, approval, tool, approval.ToolTaxonomies[tool]) != "" {
		return fail()
	}
	// Bound the supplied tree before serialization; a caller may bypass the transport parser.
	if len(raw.Content) != 1 || raw.Content[0].Type() != "text" || len(raw.Content[0].Text()) > maxBytes || len(raw.additional) != 0 {
		return fail()
	}
	budget := 4*maxBytes + 1024
	if !gatewayBoundedValue(raw.Content[0].Value(), &budget, 0) || !gatewayBoundedValue(raw.StructuredContent, &budget, 0) {
		return fail()
	}
	rawJSON := raw.JSON()
	if len(rawJSON) > 4*maxBytes+1024 {
		return fail()
	}
	value, err := descriptorJSON(rawJSON, true)
	if err != nil {
		return fail()
	}
	outer, ok := value.(map[string]any)
	if !ok || !descriptorMembers(outer, []string{"content", "structuredContent"}, []string{"isError"}) || outer["isError"] == true {
		return fail()
	}
	content, ok := outer["content"].([]any)
	if !ok || len(content) != 1 {
		return fail()
	}
	part, ok := content[0].(map[string]any)
	if !ok || !descriptorMembers(part, []string{"type", "text"}, nil) || part["type"] != "text" {
		return fail()
	}
	text, ok := part["text"].(string)
	if !ok || len(text) > maxBytes {
		return fail()
	}
	parsed, err := descriptorJSON([]byte(text), true)
	if err != nil {
		return fail()
	}
	envelope, ok := parsed.(map[string]any)
	if !ok || !descriptorMembers(envelope, []string{"session", "result", "receipt", "salts"}, nil) || descriptorCanonical(envelope) != descriptorCanonical(outer["structuredContent"]) {
		return fail()
	}
	receipt, rok := envelope["receipt"].(map[string]any)
	salts, sok := envelope["salts"].(map[string]any)
	artifact, aok := envelope["result"].(map[string]any)
	// The salts are unsigned: only the two the commitments open are admitted (#242: a verified
	// envelope is retained whole, so any other member would be unverified bytes kept as context).
	if !rok || !sok || !aok || !descriptorMembers(salts, nil, []string{"args", "statement"}) {
		return fail()
	}
	if _, present := artifact["receipt"]; present {
		return fail()
	}
	if envelope["session"] != invocation.ReceiptSession || receipt["sessionId"] != invocation.ReceiptSession || receipt["callIndex"] != int64(0) || receipt["prevSignature"] != nil || receipt["receiptVersion"] != "3" || receipt["kind"] != "acquisition" || receipt["authority"] != trust.Authority || receipt["source"] != approval.Platform+"/"+approval.Operation {
		return fail()
	}
	if _, present := receipt["action"]; present {
		return fail()
	}
	signature, ok := receipt["signature"].(string)
	if !ok || !gatewayHex(signature, 64) {
		return fail()
	}
	sig, _ := hex.DecodeString(signature)
	alg, ok := gatewayRecordAlg(receipt)
	if !ok {
		return fail()
	}
	key, ok := gatewayReceiptKey(ctx, trust, receipt)
	if !ok {
		return fail()
	}
	unsigned := map[string]any{}
	for k, v := range receipt {
		if k != "signature" {
			unsigned[k] = v
		}
	}
	if !gatewayVerifies(alg, key, []byte("judgment-pack-gateway/receipt/3:"+descriptorCanonical(unsigned)), sig) {
		return fail()
	}
	arguments, err := descriptorJSON(args, true)
	if _, ok := arguments.(map[string]any); err != nil || !ok {
		return fail()
	}
	call := map[string]any{"tool": tool, "arguments": arguments}
	commitment, err := gatewayCommitment(salts["args"], "args:", call)
	if err != nil || receipt["argumentsCommitment"] != commitment || receipt["resultDigest"] != gatewayDigest([]byte(descriptorCanonical(artifact))) {
		return fail()
	}
	acquisition, ok := receipt["acquisition"].(map[string]any)
	if !ok || acquisition["shape"] != "mcp" {
		return fail()
	}
	adapter, ok := acquisition["adapter"].(map[string]any)
	if !ok || !descriptorMembers(adapter, []string{"name", "version", "digest"}, nil) {
		return fail()
	}
	name, nok := adapter["name"].(string)
	version, vok := adapter["version"].(string)
	digest, dok := adapter["digest"].(string)
	if !nok || !vok || !dok || name == "" || U16Length(name) > 2048 || U16Length(version) > 256 || !strings.HasPrefix(digest, "sha256:") || !gatewayHex(strings.TrimPrefix(digest, "sha256:"), 32) {
		return fail()
	}
	if pin := trust.Adapter; pin != nil && (name != pin.Name || version != pin.Version || digest != pin.Digest) {
		return fail()
	}
	// The statement's form is chosen by the trust, never by the receipt: the customer form where
	// the approved binding's pin is marked Customer, the call alone otherwise. The other form is
	// computed only to name a refusal, and that reason is given last, with the pin's others.
	statementReason, ok := gatewayStatementRefusal(trust.Descriptors, approval.Binding, call, salts["statement"], acquisition["statement"])
	if !ok {
		return fail()
	}
	if approval.Endpoint != nil {
		serverRaw, _ := json.Marshal(snapshot.Server)
		server, err := descriptorJSON(serverRaw, true)
		if err != nil || acquisition["endpoint"] != *approval.Endpoint || acquisition["transport"] != "http" || descriptorCanonical(acquisition["server"]) != descriptorCanonical(server) {
			return fail()
		}
	} else {
		if _, present := acquisition["transport"]; present {
			return fail()
		}
		if _, present := acquisition["server"]; present {
			return fail()
		}
	}
	// The descriptor pin is read last of the receipt's checks: a receipt refused for anything
	// else, its signature and key first, is never given a provenance reason.
	if reason := gatewayDescriptorRefusal(trust.Descriptors, approval.Binding, acquisition); reason != "" {
		return ToolResult{}, "", &GatewayDescriptorRefusal{Reason: reason}
	}
	if statementReason != "" {
		return ToolResult{}, "", &GatewayDescriptorRefusal{Reason: statementReason}
	}
	// Parse original signed artifact bytes, without replacing numeric lexemes through float64.
	artifactValue, err := ParseJSON([]byte(descriptorCanonical(artifact)))
	if err != nil {
		return fail()
	}
	if content, present := artifact["content"]; present {
		if _, ok := content.([]any); !ok {
			return fail()
		}
	}
	if flag, present := artifact["isError"]; present {
		if _, ok := flag.(bool); !ok {
			return fail()
		}
	}
	if ctx.Err() != nil {
		return fail()
	}
	result := ReadToolResult(artifactValue)
	result.Receipt = signature
	return result, signature, nil
}

// gatewayBoundedValue limits supplied trees before JSON serialization, including cycles/depth.
func gatewayBoundedValue(v *Value, budget *int, depth int) bool {
	if v == nil {
		return true
	}
	if depth > 128 || *budget < 1 {
		return false
	}
	*budget -= 1
	if v.IsString() {
		*budget -= len(v.Str())
	} else if v.IsArray() {
		for _, item := range v.Items() {
			if !gatewayBoundedValue(item, budget, depth+1) {
				return false
			}
		}
	} else if v.IsObject() {
		for _, key := range v.Keys() {
			*budget -= len(key) + 3
			if !gatewayBoundedValue(v.Get(key), budget, depth+1) {
				return false
			}
		}
	} else {
		*budget -= 32
	}
	return *budget >= 0
}
