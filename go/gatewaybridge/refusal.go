package gatewaybridge

import (
	"regexp"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

// Code is one of the helper's refusal codes (ADR-0034 §4 and §6). The list is closed.
type Code string

// The refusal codes, the same list as the TypeScript helper's.
const (
	EndpointRefused         Code = "endpoint-refused"
	TransportRefused        Code = "transport-refused"
	DescriptorPinMissing    Code = "descriptor-pin-missing"
	PinMismatch             Code = "pin-mismatch"
	ToolNotPinned           Code = "tool-not-pinned"
	NotAdmitted             Code = "not-admitted"
	CredentialsUnavailable  Code = "credentials-unavailable"
	CredentialsMissing      Code = "credentials-missing"
	CredentialsMalformed    Code = "credentials-malformed"
	DelegationMissing       Code = "delegation-missing"
	DelegationUnexpected    Code = "delegation-unexpected"
	RequestTooLarge         Code = "request-too-large"
	ProtocolMismatch        Code = "protocol-mismatch"
	Unauthenticated         Code = "unauthenticated"
	Forbidden               Code = "forbidden"
	TransportSessionExpired Code = "transport-session-expired"
	Busy                    Code = "busy"
	RefusedByFront          Code = "refused-by-front"
	Redirected              Code = "redirected"
	RPCError                Code = "rpc-error"
	SnapshotNotServed       Code = "snapshot-not-served"
	GatewayRefused          Code = "gateway-refused"
	OutcomeUnknown          Code = "outcome-unknown"
	Timeout                 Code = "timeout"
	ConnectionFailed        Code = "connection-failed"
	AnswerTooLarge          Code = "answer-too-large"
	MalformedAnswer         Code = "malformed-answer"
	SnapshotChanged         Code = "snapshot-changed"
	StatementChanged        Code = "statement-changed"
	ToolUnlisted            Code = "tool-unlisted"
	TaxonomyChanged         Code = "taxonomy-changed"
	SnapshotUnnamed         Code = "snapshot-unnamed"
	ListMalformed           Code = "list-malformed"
)

// Codes is every refusal code, in the ADR's order.
var Codes = []Code{
	EndpointRefused, TransportRefused, DescriptorPinMissing, PinMismatch, ToolNotPinned, NotAdmitted,
	CredentialsUnavailable, CredentialsMissing, CredentialsMalformed, DelegationMissing, DelegationUnexpected,
	RequestTooLarge, ProtocolMismatch, Unauthenticated, Forbidden, TransportSessionExpired, Busy, RefusedByFront,
	Redirected, RPCError, SnapshotNotServed, GatewayRefused, OutcomeUnknown, Timeout, ConnectionFailed,
	AnswerTooLarge, MalformedAnswer, SnapshotChanged, StatementChanged, ToolUnlisted, TaxonomyChanged,
	SnapshotUnnamed, ListMalformed,
}

// Outcome is the failure catalogue's outcome of a refusal: whether the call ran.
type Outcome string

// The three outcomes a refusal carries.
const (
	NotStarted Outcome = "not-started"
	Refused    Outcome = "refused"
	Unknown    Outcome = "unknown"
)

// One fixed sentence per code. Nothing the host, the callback or the front wrote is ever added.
var sentences = map[Code]string{
	EndpointRefused:         "The gateway endpoint is not https, or http to a literal loopback address, with no user information, query or fragment.",
	TransportRefused:        "The helper setting given is not one it takes, or the transport takes its proxy from the environment, skips certificate checks or dials TLS itself.",
	DescriptorPinMissing:    "The receipt trust holds no descriptor pin for the approved binding.",
	PinMismatch:             "The approved snapshot, its digest, its approval and the receipt trust do not agree.",
	ToolNotPinned:           "The tool is not one the approved snapshot and approval hold for this helper.",
	NotAdmitted:             "The call is outside an admitted gateway invocation, or the helper is closed.",
	CredentialsUnavailable:  "The credentials callback failed, overran the deadline or answered another shape.",
	CredentialsMissing:      "The credentials callback answered an empty credential.",
	CredentialsMalformed:    "The credentials callback answered a value over its bound or one a header cannot carry.",
	DelegationMissing:       "The run is delegated and the credentials callback answered no delegation.",
	DelegationUnexpected:    "The run is not delegated and the credentials callback answered a delegation.",
	RequestTooLarge:         "The message is over the front's 1 MiB bound, or cannot be written as JSON.",
	ProtocolMismatch:        "The front answered another protocol version, no tools capability, or another server name than the trust's authority.",
	Unauthenticated:         "The front refused the bearer.",
	Forbidden:               "The front refused the request as forbidden.",
	TransportSessionExpired: "The front did not know the transport session again after one new session.",
	Busy:                    "The front is busy and forwarded nothing.",
	RefusedByFront:          "The front refused the request.",
	Redirected:              "The front answered with a redirect, which the helper never follows.",
	RPCError:                "The front answered a JSON-RPC error.",
	SnapshotNotServed:       "The front no longer serves the approved descriptor snapshot.",
	GatewayRefused:          "The gateway refused the call.",
	OutcomeUnknown:          "The front does not know whether the call ran.",
	Timeout:                 "The deadline passed or the call was aborted.",
	ConnectionFailed:        "The connection to the front failed.",
	AnswerTooLarge:          "The front's answer is over its bound.",
	MalformedAnswer:         "The front's answer is not one JSON-RPC response to this request.",
	SnapshotChanged:         "The front lists the tool under another descriptor snapshot.",
	StatementChanged:        "The front lists the tool under another descriptor statement.",
	ToolUnlisted:            "The front does not list an approved tool.",
	TaxonomyChanged:         "The front lists the tool with another taxonomy than the approved one.",
	SnapshotUnnamed:         "The front lists the tool with no descriptor snapshot.",
	ListMalformed:           "The front's tool list is malformed.",
}

var outcomeSentences = map[Outcome]string{
	NotStarted: " The call did not run.",
	Refused:    " The call was refused.",
	Unknown:    " Whether the call ran is unknown.",
}

// frontCodeForm is the only form of the front's own code a refusal copies.
var frontCodeForm = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

// Refusal is every failure of the helper. It unwraps to a tool failure of the package's catalogue,
// so a host tool returns it as it is. Code is the helper's, Outcome the catalogue's, and FrontCode
// the front's own code where it has the safe form. It carries no cause and no text from anyone else.
type Refusal struct {
	Code      Code
	Outcome   Outcome
	FrontCode string
	// passing is a 401, 429 or 503 answer, after which an observation lists once more, and wait the
	// time the answer named, within the cap. Neither reaches the host.
	passing bool
	wait    time.Duration
}

func refusal(code Code, outcome Outcome) *Refusal {
	return &Refusal{Code: code, Outcome: outcome}
}

// refusalWith is a refusal carrying the front's code, kept only where it has the safe form.
func refusalWith(code Code, outcome Outcome, front any) *Refusal {
	r := refusal(code, outcome)
	if text, ok := front.(string); ok && frontCodeForm.MatchString(text) {
		r.FrontCode = text
	}
	return r
}

func (r *Refusal) detail() string {
	sentence := sentences[r.Code]
	if r.FrontCode != "" && frontCodeForm.MatchString(r.FrontCode) {
		sentence += " The front's code is " + r.FrontCode + "."
	}
	return "GatewayBridgeRefusal " + string(r.Code) + ": " + sentence + outcomeSentences[r.Outcome]
}

// Error is the refusal's fixed sentence.
func (r *Refusal) Error() string { return r.detail() }

// Failure is the refusal as the package's failure: tool-failed, from the tool, with its outcome.
func (r *Refusal) Failure() contract.Failure {
	f := failure.New("tool-failed", "tool", string(r.Outcome))
	detail := r.detail()
	f.Detail = &detail
	return f
}

// Unwrap is the refusal's failure as the package's own error type, which its normalizer reads.
func (r *Refusal) Unwrap() error { return &failure.Error{Failure: r.Failure()} }

// before is a refusal met before a call's own message was sent: the call did not run, whatever the
// outcome of the earlier request.
func before(err error) error {
	if r, ok := err.(*Refusal); ok && r.Outcome != NotStarted {
		return &Refusal{Code: r.Code, Outcome: NotStarted, FrontCode: r.FrontCode}
	}
	return err
}
