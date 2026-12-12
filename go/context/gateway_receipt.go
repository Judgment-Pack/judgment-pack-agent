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

// GatewayExecutionContext is the package-created per-acquisition receipt session. Under a run's
// delegation (Delegated), Scope is the scope identifier of its chain (spec RFC 0030 §2): under a chain
// bound to one, that identifier, which the executor sends as the request's scope, and a receipt whose
// scope is not it is withheld; under an unbound chain, "", so the executor sends no scope and a
// receipt that carries one is withheld. A run with no delegation holds its receipts to no scope.
type GatewayExecutionContext struct {
	ReceiptSession string
	Delegated      bool
	Scope          string
}

// GatewayInvocation returns a detached executor context, or false outside an admitted Gateway call.
func GatewayInvocation(ctx context.Context) (GatewayExecutionContext, bool) {
	v, ok := ctx.Value(gatewayInvocationKey{}).(GatewayExecutionContext)
	return v, ok
}
func beginGatewayInvocation(ctx context.Context, delegated bool, scope string) (context.Context, GatewayExecutionContext, error) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return ctx, GatewayExecutionContext{}, err
	}
	v := GatewayExecutionContext{ReceiptSession: "agent-" + hex.EncodeToString(nonce), Delegated: delegated, Scope: scope}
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

// GatewayReceiptRefusal is VerifyGatewayResult's error where it refuses for any reason but a descriptor
// pin's (#403). Check names the check that refused, one of the GatewayCheck names below; the TypeScript
// verifier's GatewayReceiptRefusal names the same check for the same input. Its message is the one sentence
// the verifier has always given, so a host that matches the message reads what it read before. A
// GatewayDescriptorRefusal unwraps to a GatewayReceiptRefusal whose Check is its Reason, so errors.As with a
// *GatewayReceiptRefusal reads the check of every refusal.
type GatewayReceiptRefusal struct{ Check string }

func (e *GatewayReceiptRefusal) Error() string { return "Gateway receipt verification failed" }

// The checks VerifyGatewayResult names, in the order it makes them (#403). The TypeScript verifier names the
// same with the same strings.
const (
	// GatewayCheckInput: the verification input: the context, the approval, the invocation's session, the
	// limit, the tool's name, and the arguments, a JSON object within its bound of the gateway's integers.
	GatewayCheckInput = "input"
	// GatewayCheckTrust: the receipt trust is not a valid pin (GatewayTrustProblem), for any reason but
	// GatewayDescriptorRunNotApproved, which is that reason's refusal.
	GatewayCheckTrust = "trust"
	// GatewayCheckApproval: the descriptor snapshot does not read, or the approval does not admit it or the tool.
	GatewayCheckApproval = "approval"
	// GatewayCheckEnvelope: the tool result is not exactly one text part of type and text and the structured
	// content, or it says isError.
	GatewayCheckEnvelope = "envelope"
	// GatewayCheckEnvelopeBound: the text is over the limit, or the result over the bound it is read within.
	GatewayCheckEnvelopeBound = "envelope-bound"
	// GatewayCheckEnvelopeJSON: the text or the structured content is not JSON the gateway's canonical form
	// reads: a duplicate member, a number outside its integers, a lone surrogate.
	GatewayCheckEnvelopeJSON = "envelope-json"
	// GatewayCheckEnvelopeTwins: the envelope is not exactly session, result, receipt and salts, or the text
	// and the structured content differ.
	GatewayCheckEnvelopeTwins = "envelope-twins"
	// GatewayCheckEvidence: the receipt, the salts or the result is not an object, the salts hold a member
	// other than args and statement, or the result carries a receipt member.
	GatewayCheckEvidence = "evidence"
	// GatewayCheckSession: the receipt is not this invocation's: its session, call index or previous signature.
	GatewayCheckSession = "session"
	// GatewayCheckSource: the receipt is not a version 3 acquisition of the pinned authority and the approved
	// source, or it carries an action.
	GatewayCheckSource = "source"
	// GatewayCheckScope: under a run's delegation, the receipt is not of the chain's scope identifier
	// (GatewayExecutionContext.Scope), or carries one under an unbound chain (spec RFC 0030 §2).
	GatewayCheckScope = "scope"
	// GatewayCheckSignature: the signature is not 128 lowercase hex characters, or does not verify.
	GatewayCheckSignature = "signature"
	// GatewayCheckAlgorithm: the receipt's alg member is neither absent nor "ES256".
	GatewayCheckAlgorithm = "algorithm"
	// GatewayCheckKey: the receipt's keyId is not the pinned key's, and no admission admits it.
	GatewayCheckKey = "key"
	// GatewayCheckArguments: the arguments commitment is not the call's, or its salt is not of its form.
	GatewayCheckArguments = "arguments"
	// GatewayCheckResult: the result digest is not the signed result's.
	GatewayCheckResult = "result"
	// GatewayCheckAcquisition: the acquisition is not an object of shape "mcp".
	GatewayCheckAcquisition = "acquisition"
	// GatewayCheckAdapter: the signed adapter identity is not exactly name, version and digest of their forms.
	GatewayCheckAdapter = "adapter"
	// GatewayCheckAdapterPin: the signed adapter identity is not the trust's pinned one.
	GatewayCheckAdapterPin = "adapter-pin"
	// GatewayCheckStatement: the statement is not the expected form's, and no descriptor reason names it.
	GatewayCheckStatement = "statement"
	// GatewayCheckEndpoint: the endpoint, transport or server is not the approval's, or a stdio approval's
	// receipt carries a transport or a server.
	GatewayCheckEndpoint = "endpoint"
	// GatewayCheckArtifact: the signed result's content is not an array or its isError not a boolean.
	GatewayCheckArtifact = "artifact"
	// GatewayCheckCancelled: the context was done. TypeScript throws the signal's reason instead.
	GatewayCheckCancelled = "cancelled"
)

// gatewayTextPart is a content part of exactly type "text" and a string text.
func gatewayTextPart(v *Value) bool {
	if v == nil || !v.IsObject() {
		return false
	}
	for _, key := range v.Keys() {
		if key != "type" && key != "text" {
			return false
		}
	}
	kind, text := v.Get("type"), v.Get("text")
	return kind.IsString() && kind.Str() == "text" && text.IsString()
}

// VerifyGatewayResult verifies signed receipt fields and exact artifact/call; descriptor taxonomy is separately
// approved. A refusal is a *GatewayReceiptRefusal naming its check, or a *GatewayDescriptorRefusal.
func VerifyGatewayResult(ctx context.Context, raw ToolResult, trust *GatewayReceiptTrust, approval *DescriptorApproval, snapshotBytes []byte, tool string, args json.RawMessage, invocation GatewayExecutionContext, maxBytes int) (ToolResult, string, error) {
	refuse := func(check string) (ToolResult, string, error) {
		return ToolResult{}, "", &GatewayReceiptRefusal{Check: check}
	}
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
	if ctx != nil && ctx.Err() != nil {
		return refuse(GatewayCheckCancelled)
	}
	if ctx == nil || approval == nil || invocation.ReceiptSession == "" || len(invocation.ReceiptSession) != 70 || !strings.HasPrefix(invocation.ReceiptSession, "agent-") || !gatewayHex(strings.TrimPrefix(invocation.ReceiptSession, "agent-"), 32) || maxBytes <= 0 || maxBytes > GatewayReceiptEnvelopeBytes || tool == "" || U16Length(tool) > 128 || len(args) > 1<<20 {
		return refuse(GatewayCheckInput)
	}
	// The arguments are input: a JSON object of the gateway's integers, read before the trust, as the
	// TypeScript verifier reads its own (#403).
	arguments, err := descriptorJSON(args, true)
	if _, ok := arguments.(map[string]any); err != nil || !ok {
		return refuse(GatewayCheckInput)
	}
	// A pin whose run capture it does not approve is the host's error, refused with its reason after the
	// verification input is read and before the response is, as the TypeScript verifier does (#398).
	trustProblem := GatewayTrustProblem(trust)
	if trustProblem == GatewayDescriptorRunNotApproved {
		return ToolResult{}, "", &GatewayDescriptorRefusal{Reason: trustProblem}
	}
	if trustProblem != "" {
		return refuse(GatewayCheckTrust)
	}
	snapshot, err := ReadDescriptorSnapshot(snapshotBytes)
	if err != nil || DescriptorApprovalProblem(snapshot, approval, tool, approval.ToolTaxonomies[tool]) != "" {
		return refuse(GatewayCheckApproval)
	}
	if len(raw.Content) != 1 || !gatewayTextPart(raw.Content[0].Value()) || raw.StructuredContent == nil || raw.IsError != nil && *raw.IsError || len(raw.additional) != 0 {
		return refuse(GatewayCheckEnvelope)
	}
	// Bound the supplied tree before serialization; a caller may bypass the transport parser.
	if len(raw.Content[0].Text()) > maxBytes {
		return refuse(GatewayCheckEnvelopeBound)
	}
	budget := 4*maxBytes + 1024
	if !gatewayBoundedValue(raw.Content[0].Value(), &budget, 0) || !gatewayBoundedValue(raw.StructuredContent, &budget, 0) {
		return refuse(GatewayCheckEnvelopeBound)
	}
	rawJSON := raw.JSON()
	if len(rawJSON) > 4*maxBytes+1024 {
		return refuse(GatewayCheckEnvelopeBound)
	}
	value, err := descriptorJSON(rawJSON, true)
	if err != nil {
		return refuse(GatewayCheckEnvelopeJSON)
	}
	outer, ok := value.(map[string]any)
	if !ok || !descriptorMembers(outer, []string{"content", "structuredContent"}, []string{"isError"}) || outer["isError"] == true {
		return refuse(GatewayCheckEnvelope)
	}
	content, ok := outer["content"].([]any)
	if !ok || len(content) != 1 {
		return refuse(GatewayCheckEnvelope)
	}
	part, ok := content[0].(map[string]any)
	if !ok || !descriptorMembers(part, []string{"type", "text"}, nil) || part["type"] != "text" {
		return refuse(GatewayCheckEnvelope)
	}
	text, ok := part["text"].(string)
	if !ok {
		return refuse(GatewayCheckEnvelope)
	}
	if len(text) > maxBytes {
		return refuse(GatewayCheckEnvelopeBound)
	}
	parsed, err := descriptorJSON([]byte(text), true)
	if err != nil {
		return refuse(GatewayCheckEnvelopeJSON)
	}
	envelope, ok := parsed.(map[string]any)
	if !ok || !descriptorMembers(envelope, []string{"session", "result", "receipt", "salts"}, nil) || descriptorCanonical(envelope) != descriptorCanonical(outer["structuredContent"]) {
		return refuse(GatewayCheckEnvelopeTwins)
	}
	receipt, rok := envelope["receipt"].(map[string]any)
	salts, sok := envelope["salts"].(map[string]any)
	artifact, aok := envelope["result"].(map[string]any)
	// The salts are unsigned: only the two the commitments open are admitted (#242: a verified
	// envelope is retained whole, so any other member would be unverified bytes kept as context).
	if !rok || !sok || !aok || !descriptorMembers(salts, nil, []string{"args", "statement"}) {
		return refuse(GatewayCheckEvidence)
	}
	if _, present := artifact["receipt"]; present {
		return refuse(GatewayCheckEvidence)
	}
	if envelope["session"] != invocation.ReceiptSession || receipt["sessionId"] != invocation.ReceiptSession || receipt["callIndex"] != int64(0) || receipt["prevSignature"] != nil {
		return refuse(GatewayCheckSession)
	}
	if receipt["receiptVersion"] != "3" || receipt["kind"] != "acquisition" || receipt["authority"] != trust.Authority || receipt["source"] != approval.Platform+"/"+approval.Operation {
		return refuse(GatewayCheckSource)
	}
	if _, present := receipt["action"]; present {
		return refuse(GatewayCheckSource)
	}
	// RFC 0030 §2: under a delegation, a receipt of another scope identifier than the chain's, of none
	// under a bound chain, or of any under an unbound chain, is not this call's answer.
	if scope, present := receipt["scope"]; invocation.Delegated && (invocation.Scope == "" && present || invocation.Scope != "" && scope != invocation.Scope) {
		return refuse(GatewayCheckScope)
	}
	signature, ok := receipt["signature"].(string)
	if !ok || !gatewayHex(signature, 64) {
		return refuse(GatewayCheckSignature)
	}
	sig, _ := hex.DecodeString(signature)
	alg, ok := gatewayRecordAlg(receipt)
	if !ok {
		return refuse(GatewayCheckAlgorithm)
	}
	key, ok := gatewayReceiptKey(ctx, trust, receipt)
	if !ok && ctx.Err() != nil {
		// Cancelled while a key's admission was looked up: TypeScript throws the signal's reason there.
		return refuse(GatewayCheckCancelled)
	}
	if !ok {
		return refuse(GatewayCheckKey)
	}
	unsigned := map[string]any{}
	for k, v := range receipt {
		if k != "signature" {
			unsigned[k] = v
		}
	}
	if !gatewayVerifies(alg, key, []byte("judgment-pack-gateway/receipt/3:"+descriptorCanonical(unsigned)), sig) {
		return refuse(GatewayCheckSignature)
	}
	call := map[string]any{"tool": tool, "arguments": arguments}
	commitment, err := gatewayCommitment(salts["args"], "args:", call)
	if err != nil || receipt["argumentsCommitment"] != commitment {
		return refuse(GatewayCheckArguments)
	}
	if receipt["resultDigest"] != gatewayDigest([]byte(descriptorCanonical(artifact))) {
		return refuse(GatewayCheckResult)
	}
	acquisition, ok := receipt["acquisition"].(map[string]any)
	if !ok || acquisition["shape"] != "mcp" {
		return refuse(GatewayCheckAcquisition)
	}
	adapter, ok := acquisition["adapter"].(map[string]any)
	if !ok || !descriptorMembers(adapter, []string{"name", "version", "digest"}, nil) {
		return refuse(GatewayCheckAdapter)
	}
	name, nok := adapter["name"].(string)
	version, vok := adapter["version"].(string)
	digest, dok := adapter["digest"].(string)
	if !nok || !vok || !dok || name == "" || U16Length(name) > 2048 || U16Length(version) > 256 || !strings.HasPrefix(digest, "sha256:") || !gatewayHex(strings.TrimPrefix(digest, "sha256:"), 32) {
		return refuse(GatewayCheckAdapter)
	}
	if pin := trust.Adapter; pin != nil && (name != pin.Name || version != pin.Version || digest != pin.Digest) {
		return refuse(GatewayCheckAdapterPin)
	}
	// The statement's form is chosen by the trust, never by the receipt: the customer form where the
	// approved binding's pin is marked Customer, the call alone otherwise. The other form is computed only
	// to name a refusal, and that reason is given last, with the pin's others.
	statementReason, ok := gatewayStatementRefusal(trust.Descriptors, approval.Binding, call, salts["statement"], acquisition["statement"])
	if !ok {
		return refuse(GatewayCheckStatement)
	}
	if approval.Endpoint != nil {
		serverRaw, _ := json.Marshal(snapshot.Server)
		server, err := descriptorJSON(serverRaw, true)
		if err != nil || acquisition["endpoint"] != *approval.Endpoint || acquisition["transport"] != "http" || descriptorCanonical(acquisition["server"]) != descriptorCanonical(server) {
			return refuse(GatewayCheckEndpoint)
		}
	} else {
		if _, present := acquisition["transport"]; present {
			return refuse(GatewayCheckEndpoint)
		}
		if _, present := acquisition["server"]; present {
			return refuse(GatewayCheckEndpoint)
		}
	}
	// Parse original signed artifact bytes, without replacing numeric lexemes through float64.
	artifactValue, err := ParseJSON([]byte(descriptorCanonical(artifact)))
	if err != nil {
		return refuse(GatewayCheckArtifact)
	}
	if content, present := artifact["content"]; present {
		if _, ok := content.([]any); !ok {
			return refuse(GatewayCheckArtifact)
		}
	}
	if flag, present := artifact["isError"]; present {
		if _, ok := flag.(bool); !ok {
			return refuse(GatewayCheckArtifact)
		}
	}
	if ctx.Err() != nil {
		return refuse(GatewayCheckCancelled)
	}
	// The descriptor pin's reasons are given last of the receipt's checks (#403): a receipt refused for
	// anything else, its signature and key first and its signed artifact's shape last, is never given one.
	if reason := gatewayDescriptorRefusal(trust.Descriptors, approval.Binding, acquisition); reason != "" {
		return ToolResult{}, "", &GatewayDescriptorRefusal{Reason: reason}
	}
	if statementReason != "" {
		return ToolResult{}, "", &GatewayDescriptorRefusal{Reason: statementReason}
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
