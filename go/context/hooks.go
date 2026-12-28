package runcontext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/wire"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/internal/owntools"
)

// ADR-0033: the host's hooks before and after a model call and a tool call, and at an approval. A hook is the host's
// code, run in the host's process; the package runs no tool through one and hands it no credential. A host with no
// hooks gets every request, call, result, record and digest it got before.

// HookModelRequest is a model request as the adapter built it.
type HookModelRequest struct {
	Role, Suffix, Method string
	Body                 []byte
}

// HookModelAnswer is a model call's answer, read whole.
type HookModelAnswer struct {
	Role   string
	Status int
	Body   []byte
}

// HookToolCall is a call of a host tool as the model proposed it, after the output guard.
type HookToolCall struct {
	Name, CallID string
	Args         json.RawMessage
}

// HookToolResult is a host tool's result, its receipt (where it has one) already verified.
type HookToolResult struct {
	Name, CallID string
	Args         json.RawMessage
	Result       ToolResult
}

// HookApproval is an approval as the gate holds it: By "policy" where the host's approval policy has just answered
// (Answer "allow", "ask" or "refuse"), "person" where the person's allow continues the run.
type HookApproval struct {
	Name, Tool, CallID string
	Args               json.RawMessage
	Answer, By         string
}

// HookAnswer is what a hook answers. The zero answer lets the call go on as it is. Refused refuses it, in the host's
// words (Refuse). Otherwise the one member the point admits changes it: Body before a model call, Args before a tool
// call, Result after one. An answer holding a member its point does not admit refuses (fail closed).
type HookAnswer struct {
	Refused bool
	Refuse  string
	Body    []byte
	Args    json.RawMessage
	Result  *ToolResult
}

// HostHooks are the host's hooks (Session.Hooks). Each is optional; an error or a panic refuses the call. Each is
// handed the call's context: once it is done the call is refused, and the run does not wait for the hook to return.
type HostHooks struct {
	// BeforeModel may change the request's body or refuse it.
	BeforeModel func(context.Context, HookModelRequest) (HookAnswer, error)
	// AfterModel may only refuse the answer: a hook never changes what the model wrote.
	AfterModel func(context.Context, HookModelAnswer) (HookAnswer, error)
	// BeforeTool may change the call's arguments or refuse it. It and AfterTool hold the calls of the host's tools; the
	// package's own tools, delegate_tasks among them, pass neither (ADR-0033, #470).
	BeforeTool func(context.Context, HookToolCall) (HookAnswer, error)
	// AfterTool may replace the result or refuse it.
	AfterTool func(context.Context, HookToolResult) (HookAnswer, error)
	// Approval may only refuse: nothing it answers grants.
	Approval func(context.Context, HookApproval) (HookAnswer, error)
}

const hookReasonRunes = 512

// HookFailed and HookAnswerUnreadable are a refusal's words where the hook failed, or answered what its point does not
// admit; HookStopped where the run stopped before the hook answered.
const (
	HookFailed           = "the hook failed"
	HookAnswerUnreadable = "the hook answered with nothing a hook at this point may answer"
	HookStopped          = "the run stopped before the hook answered"
)

// HookRefusalDetail is the guardrail's detail for a hook's refusal: the host's words, bounded.
func HookRefusalDetail(point, reason string) string {
	runes := []rune(reason)
	if len(runes) > hookReasonRunes {
		runes = runes[:hookReasonRunes]
	}
	if len(runes) == 0 {
		runes = []rune("no reason given")
	}
	return "The host's hook refused the " + point + ": " + string(runes) + ". Nothing refused was sent or run."
}

type hookOutcome int

const (
	hookPass hookOutcome = iota
	hookChange
	hookRefuse
	// hookStopped is the call's context done before the hook answered: the call is refused as cancelled.
	hookStopped
)

// runHook runs one hook; admits names the one change member the point admits ("" for none). The hook runs on its own
// goroutine, raced against ctx: once ctx is done the call is refused (hookStopped), and the run does not wait for a hook
// that never returns.
func runHook[I any](ctx context.Context, hook func(context.Context, I) (HookAnswer, error), input I, admits string) (hookOutcome, HookAnswer, string) {
	if ctx.Err() != nil {
		return hookStopped, HookAnswer{}, HookStopped
	}
	type answered struct {
		outcome hookOutcome
		answer  HookAnswer
		detail  string
	}
	done := make(chan answered, 1)
	go func() {
		outcome, answer, detail := callHook(ctx, hook, input, admits)
		done <- answered{outcome, answer, detail}
	}()
	select {
	case held := <-done:
		return held.outcome, held.answer, held.detail
	case <-ctx.Done():
		return hookStopped, HookAnswer{}, HookStopped
	}
}

func callHook[I any](ctx context.Context, hook func(context.Context, I) (HookAnswer, error), input I, admits string) (outcome hookOutcome, answer HookAnswer, detail string) {
	defer func() {
		if recover() != nil {
			outcome, answer, detail = hookRefuse, HookAnswer{}, HookFailed
		}
	}()
	answer, err := hook(ctx, input)
	if err != nil {
		return hookRefuse, HookAnswer{}, HookFailed
	}
	if answer.Refused {
		return hookRefuse, answer, answer.Refuse
	}
	held := map[string]bool{"body": answer.Body != nil, "args": answer.Args != nil, "result": answer.Result != nil}
	any := false
	for member, set := range held {
		if set && member != admits {
			return hookRefuse, HookAnswer{}, HookAnswerUnreadable
		}
		any = any || set
	}
	if answer.Refuse != "" {
		return hookRefuse, HookAnswer{}, HookAnswerUnreadable
	}
	if !any {
		return hookPass, answer, ""
	}
	return hookChange, answer, ""
}

// HookDigest is the digest a hook_applied record carries: of the bytes themselves.
func HookDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// HookNumberOutOfRange is why a call holding a number out of the float64 range is refused before a before-tool hook.
const HookNumberOutOfRange = "the call holds a number out of range"

// holdsNonFinite is whether raw JSON holds a number that reads as an infinity.
func holdsNonFinite(raw []byte) bool {
	value, err := ParseJSON(raw)
	if err != nil {
		return false
	}
	var walk func(*Value) bool
	walk = func(v *Value) bool {
		switch v.kind {
		case KindNumber:
			return math.IsInf(v.n, 0) || math.IsNaN(v.n)
		case KindArray:
			for _, item := range v.a {
				if walk(item) {
					return true
				}
			}
		case KindObject:
			for _, m := range v.o {
				if walk(m.val) {
					return true
				}
			}
		}
		return false
	}
	return walk(value)
}

func hookCanonical(raw []byte) ([]byte, bool) {
	value, err := ParseJSON(raw)
	if err != nil {
		return nil, false
	}
	return []byte(CanonicalJSON(value)), true
}

// ChangedStrings is the strings a changed JSON body holds that the body the adapter built does not: what the output guard reads.
func ChangedStrings(original, changed []byte) []string {
	var after any
	if json.Unmarshal(changed, &after) != nil {
		if bytes.Equal(original, changed) {
			return nil
		}
		return []string{string(changed)}
	}
	held := map[string]bool{}
	var collect func(any, func(string))
	collect = func(v any, into func(string)) {
		switch x := v.(type) {
		case string:
			into(x)
		case []any:
			for _, item := range x {
				collect(item, into)
			}
		case map[string]any:
			for key, item := range x {
				into(key)
				collect(item, into)
			}
		}
	}
	var before any
	if json.Unmarshal(original, &before) == nil {
		collect(before, func(s string) { held[s] = true })
	}
	out := []string{}
	collect(after, func(s string) {
		if !held[s] {
			out = append(out, s)
		}
	})
	return out
}

// copiedHooks is the host's hooks as a session admits them (ADR-0033): copied once, so a host that changes its own
// HostHooks afterwards does not change the session's.
func copiedHooks(hooks *HostHooks) *HostHooks {
	if hooks == nil {
		return nil
	}
	held := *hooks
	return &held
}

func (c *SessionContext) hooks() *HostHooks {
	if c == nil {
		return nil
	}
	return c.hostHooks
}

func (c *SessionContext) hookRefused(tool, detail, callID string) {
	reason := "host hook refused"
	notice := &contract.RunEventGuardrail{Type: "guardrail", Tool: tool, Action: "refused", Reason: &reason, Detail: detail}
	c.GuardrailCallIDs().stamp(notice, callID)
	c.notices = append(c.notices, contract.RunEvent{Guardrail: notice})
}

func (c *SessionContext) hookApplied(point, digest, tool, callID string) {
	notice := &contract.RunEventHookApplied{Type: "hook_applied", Point: point, Action: "changed", Digest: digest}
	if tool != "" {
		notice.Tool = &tool
	}
	// The guardrail's rule (ADR-0031): an id of 1 to 256 UTF-16 code units, so the two records of one call join.
	if callID != "" && U16Length(callID) <= 256 {
		notice.CallID = &callID
	}
	c.notices = append(c.notices, contract.RunEvent{HookApplied: notice})
}

// HookModelRequest runs the host's before-model hook on a request the adapter built and returns the body to send. The
// adapter calls it before any of its own request shaping, so a changed body is converted for a fallback connection and
// clamped to the output ceiling as the adapter's own is, and no safeguard is behind the hook. A changed body is read
// again as the adapter's own would be: what the hook added passes the output guard, which refuses it whole (model
// input is never rewritten), and the whole body the input budget; the adapter's CheckPhysicalRequest, request limit and
// usage budget then count it as they count any request. A recovered request sent again is the stored one: the adapter
// does not run the hook for it, and nothing new is recorded.
func (c *SessionContext) HookModelRequest(ctx context.Context, role, suffix, method string, body []byte) ([]byte, error) {
	hooks := c.hooks()
	if hooks == nil || hooks.BeforeModel == nil || method == http.MethodGet {
		return body, nil
	}
	outcome, answer, detail := runHook(ctx, hooks.BeforeModel, HookModelRequest{Role: role, Suffix: suffix, Method: http.MethodPost, Body: bytes.Clone(body)}, "body")
	switch outcome {
	case hookStopped:
		return nil, failure.Cancelled
	case hookRefuse:
		detail = HookRefusalDetail("model request", detail)
		c.hookRefused("model request", detail, "")
		return nil, failure.Authored("permission", detail, "desk")
	case hookPass:
		return body, nil
	}
	if bytes.Equal(answer.Body, body) {
		return body, nil
	}
	if c.Policy != nil && len(answer.Body) > InputBytes(*c.Policy) {
		return nil, ErrContextBudget
	}
	if c.Output != nil {
		if err := c.Output.Whole(ChangedStrings(body, answer.Body), "model request"); err != nil {
			return nil, err
		}
	}
	c.hookApplied("model request", HookDigest(answer.Body), "", "")
	return bytes.Clone(answer.Body), nil
}

// HookModelAnswer runs the host's after-model hook on a model call's answer, read whole: it may refuse the answer and
// never changes it. The answer is handed on with the bytes it arrived with.
func (c *SessionContext) HookModelAnswer(ctx context.Context, role string, response *http.Response) (*http.Response, error) {
	hooks := c.hooks()
	if hooks == nil || hooks.AfterModel == nil || response == nil {
		return response, nil
	}
	// The answer is read within the bound a durable model answer is held to, and refused past it.
	data, err := io.ReadAll(io.LimitReader(response.Body, wire.DurableModelBytes+1))
	response.Body.Close()
	if err != nil || len(data) > wire.DurableModelBytes {
		return nil, failure.Authored("connection-lost", "The model's answer could not be read whole.", "model")
	}
	outcome, _, detail := runHook(ctx, hooks.AfterModel, HookModelAnswer{Role: role, Status: response.StatusCode, Body: bytes.Clone(data)}, "")
	if outcome == hookStopped {
		return nil, failure.Cancelled
	}
	if outcome != hookPass {
		detail = HookRefusalDetail("model answer", detail)
		c.hookRefused("model answer", detail, "")
		return nil, failure.Authored("permission", detail, "desk")
	}
	response.Body = io.NopCloser(bytes.NewReader(data))
	return response, nil
}

// HookRecordedWriteRefusal is why a before-tool hook's change to a write the durable writer records is refused (ADR-0033).
const HookRecordedWriteRefusal = "a hook may not change a write the run records"

// PackageTool marks a tool the package itself declares beside the host's tools, such as the delegation coordinator's
// delegate_tasks (ADR-0033, #470): the host's before-tool and after-tool hooks hold none of its calls. Only the package
// holds the mark; any other, nil among them, leaves the tool as it was.
func PackageTool(tool HostTool, mark *owntools.Mark) HostTool {
	if mark == owntools.Package {
		tool.packageTool = true
	}
	return tool
}

// packageOwned is a tool the package declared itself among the session's host tools: one it marked, or its registered
// delegate_plan_steps (RegisteredTaskDelegationTool), which only the run writer makes.
func packageOwned(tool HostTool) bool {
	return tool.packageTool || tool.taskDelegation != nil
}

// hookToolCall runs the host's before-tool hook on a call of a host tool, after the output guard and before the source
// gate: a refusal refuses the call, and a change is the call the gate then holds. A call the person's approval binds is
// the call as the model proposed it, so a hook may refuse it but never change it. So is a write the durable writer
// records (recorded): a resume answers that write from its row by the arguments the model proposed, which a hook that
// changes them each time would never match, so the write would run again. Its change is refused before anything is
// claimed.
func (c *SessionContext) hookToolCall(ctx context.Context, name string, args json.RawMessage, recorded bool) (json.RawMessage, error) {
	callID := CallIDOf(ctx)
	if holdsNonFinite(args) {
		// A number out of range would reach the tool as null once a hook's change is written back (#461): refused
		// before the hook sees it, as the TypeScript package refuses it.
		detail := HookRefusalDetail("tool call", HookNumberOutOfRange)
		c.hookRefused(name, detail, callID)
		return nil, failure.Authored("permission", detail, "tool")
	}
	outcome, answer, detail := runHook(ctx, c.hooks().BeforeTool, HookToolCall{Name: name, CallID: callID, Args: bytes.Clone(args)}, "args")
	if outcome == hookPass {
		return args, nil
	}
	if outcome == hookStopped {
		return nil, failure.Cancelled
	}
	if outcome == hookRefuse {
		detail = HookRefusalDetail("tool call", detail)
		c.hookRefused(name, detail, callID)
		return nil, failure.Authored("permission", detail, "tool")
	}
	changed, ok := hookCanonical(answer.Args)
	if !ok {
		detail = HookRefusalDetail("tool call", HookAnswerUnreadable)
		c.hookRefused(name, detail, callID)
		return nil, failure.Authored("permission", detail, "tool")
	}
	if original, ok := hookCanonical(args); ok && bytes.Equal(original, changed) {
		return args, nil
	}
	if c.Sources != nil && c.Sources.NeedsApproval(name) {
		detail = HookRefusalDetail("tool call", "a hook may not change a call that needs the person’s approval")
		c.hookRefused(name, detail, callID)
		return nil, failure.Authored("permission", detail, "tool")
	}
	if recorded {
		detail = HookRefusalDetail("tool call", HookRecordedWriteRefusal)
		c.hookRefused(name, detail, callID)
		return nil, failure.Authored("permission", detail, "tool")
	}
	c.hookApplied("tool call", HookDigest(changed), name, callID)
	return json.RawMessage(changed), nil
}

// afterToolHold is one host tool call's after-tool hook (ADR-0033), carried down the call's context to the durable
// writer. The writer runs it once the call's receipt has verified, and records its replacement on the call's row beside
// the host's original result, in the form the record guard leaves of it (#343): the model is given that form, and a
// replay or a resume gives the stored replacement again without running the hook. With no writer the call's wrapper
// runs it (hookToolResult).
type afterToolHold struct {
	run func(context.Context, ToolResult) (*ToolResult, error)
	// ran is the hook having run for this call; given is its replacement, nil where it passed.
	ran   bool
	given *ToolResult
	// shown is the replacement the model is given and digest the sha256 of its canonical JSON; replayed is a recorded
	// row answering the call, with shown its stored replacement (nil where it has none).
	shown    *ToolResult
	digest   string
	replayed bool
}

type afterToolKey struct{}

// afterToolHoldOf is the after-tool hook of the host call ctx belongs to, or nil.
func afterToolHoldOf(ctx context.Context) *afterToolHold {
	held, _ := ctx.Value(afterToolKey{}).(*afterToolHold)
	return held
}

// keep sets the replacement the model is given, in the form the record holds it.
func (h *afterToolHold) keep(shown ToolResult) {
	shown.Receipt = ""
	h.shown, h.digest = &shown, HookDigest([]byte(CanonicalJSON(shown.Value())))
}

// afterToolHold is the after-tool hook for a call of name with args. The hook is shown the result without its receipt:
// an external read's checked result once its receipt has verified, any other result as the host answered it.
func (c *SessionContext) afterToolHold(ctx context.Context, name string, args json.RawMessage) *afterToolHold {
	callID := CallIDOf(ctx)
	hook := c.hooks().AfterTool
	hold := &afterToolHold{}
	hold.run = func(ctx context.Context, result ToolResult) (*ToolResult, error) {
		hold.ran = true
		body := result
		if admission := receiptAdmissionOf(ctx); admission != nil {
			if err := admission.admit(result); err != nil {
				return nil, err
			}
			body, _, _ = admission.outcome()
		}
		body = body.Clone()
		body.Receipt = ""
		outcome, answer, detail := runHook(ctx, hook, HookToolResult{Name: name, CallID: callID, Args: bytes.Clone(args), Result: body.Clone()}, "result")
		switch outcome {
		case hookPass:
			return nil, nil
		case hookStopped:
			return nil, failure.Cancelled
		case hookRefuse:
			detail = HookRefusalDetail("tool result", detail)
			c.hookRefused(name, detail, callID)
			return nil, failure.Authored("permission", detail, "tool")
		}
		shown := answer.Result.Clone()
		if CanonicalJSON(shown.Value()) == CanonicalJSON(body.Value()) {
			return nil, nil
		}
		return &shown, nil
	}
	return hold
}

// hookToolResult answers a host tool call whose after-tool hook hold carries, with the result the durable writer (or,
// with none, ExecuteDurableHost) answered. The receipt is checked on the host's own result before any hook sees it and
// stays the one verified for it, on the result and on the call's receipt check alike, so tool_result.source.receipt
// carries it; the model reads the replacement, which the adapter frames and guards as it does any result. A replayed
// call is given its stored replacement, and no second hook_applied is made for it.
func (c *SessionContext) hookToolResult(ctx context.Context, name string, hold *afterToolHold, result ToolResult) (ToolResult, error) {
	if !hold.replayed && !hold.ran {
		given, err := hold.run(ctx, result)
		if err != nil {
			return ToolResult{}, err
		}
		if given != nil {
			hold.keep(*given)
		}
	}
	if hold.shown == nil {
		return result, nil
	}
	shown := *hold.shown
	if admission := receiptAdmissionOf(ctx); admission != nil {
		if err := admission.admit(result); err != nil {
			return ToolResult{}, err
		}
		if err := admission.deliver(func(held ToolResult) (ToolResult, error) {
			out := shown.Clone()
			out.Receipt = held.Receipt
			return out, nil
		}); err != nil {
			return ToolResult{}, err
		}
	}
	if !hold.replayed {
		c.hookApplied("tool result", hold.digest, name, CallIDOf(ctx))
	}
	out := shown.Clone()
	out.Receipt = result.Receipt
	return out, nil
}
