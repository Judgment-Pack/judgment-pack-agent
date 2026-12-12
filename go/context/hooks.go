package runcontext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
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

// HostHooks are the host's hooks (Session.Hooks). Each is optional; an error or a panic refuses the call.
type HostHooks struct {
	// BeforeModel may change the request's body or refuse it.
	BeforeModel func(context.Context, HookModelRequest) (HookAnswer, error)
	// AfterModel may only refuse the answer: a hook never changes what the model wrote.
	AfterModel func(context.Context, HookModelAnswer) (HookAnswer, error)
	// BeforeTool may change the call's arguments or refuse it.
	BeforeTool func(context.Context, HookToolCall) (HookAnswer, error)
	// AfterTool may replace the result or refuse it.
	AfterTool func(context.Context, HookToolResult) (HookAnswer, error)
	// Approval may only refuse: nothing it answers grants.
	Approval func(context.Context, HookApproval) (HookAnswer, error)
}

const hookReasonRunes = 512

// HookFailed and HookAnswerUnreadable are a refusal's words where the hook failed, or answered what its point does not admit.
const (
	HookFailed           = "the hook failed"
	HookAnswerUnreadable = "the hook answered with nothing a hook at this point may answer"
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
)

// runHook runs one hook; admits names the one change member the point admits ("" for none).
func runHook[I any](ctx context.Context, hook func(context.Context, I) (HookAnswer, error), input I, admits string) (outcome hookOutcome, answer HookAnswer, detail string) {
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
	if callID != "" && len(callID) <= 256 {
		notice.CallID = &callID
	}
	c.notices = append(c.notices, contract.RunEvent{HookApplied: notice})
}

// HookModelRequest runs the host's before-model hook on a request the adapter built and returns the body to send. A
// changed body is read again as the adapter's own would be: what the hook added passes the output guard, which
// refuses it whole (model input is never rewritten), and the whole body the input budget; the adapter's
// CheckPhysicalRequest, request limit and usage budget then count it as they count any request.
func (c *SessionContext) HookModelRequest(ctx context.Context, role, suffix, method string, body []byte) ([]byte, error) {
	hooks := c.hooks()
	if hooks == nil || hooks.BeforeModel == nil || method == http.MethodGet {
		return body, nil
	}
	outcome, answer, detail := runHook(ctx, hooks.BeforeModel, HookModelRequest{Role: role, Suffix: suffix, Method: http.MethodPost, Body: bytes.Clone(body)}, "body")
	switch outcome {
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
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		return nil, failure.Authored("connection-lost", "The model's answer could not be read whole.", "model")
	}
	outcome, _, detail := runHook(ctx, hooks.AfterModel, HookModelAnswer{Role: role, Status: response.StatusCode, Body: bytes.Clone(data)}, "")
	if outcome != hookPass {
		detail = HookRefusalDetail("model answer", detail)
		c.hookRefused("model answer", detail, "")
		return nil, failure.Authored("permission", detail, "desk")
	}
	response.Body = io.NopCloser(bytes.NewReader(data))
	return response, nil
}

// hookToolCall runs the host's before-tool hook on a call of a host tool, after the output guard and before the source
// gate: a refusal refuses the call, and a change is the call the gate then holds. A call the person's approval binds is
// the call as the model proposed it, so a hook may refuse it but never change it.
func (c *SessionContext) hookToolCall(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	callID := CallIDOf(ctx)
	outcome, answer, detail := runHook(ctx, c.hooks().BeforeTool, HookToolCall{Name: name, CallID: callID, Args: bytes.Clone(args)}, "args")
	if outcome == hookPass {
		return args, nil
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
	c.hookApplied("tool call", HookDigest(changed), name, callID)
	return json.RawMessage(changed), nil
}

// hookToolResult runs the host's after-tool hook on a host tool's result. The receipt is checked on the host's own
// result before any hook sees it and stays the one verified for it; the model reads the replacement, which the
// adapter frames and guards as it does any result.
func (c *SessionContext) hookToolResult(ctx context.Context, name string, args json.RawMessage, result ToolResult) (ToolResult, error) {
	callID := CallIDOf(ctx)
	admission := receiptAdmissionOf(ctx)
	body := result
	var receipt *Value
	if admission != nil {
		if err := admission.admit(result); err != nil {
			return ToolResult{}, err
		}
		body, _, _ = admission.outcome()
	} else {
		value := result.Value()
		receipt = value.Get("receipt")
		if receipt != nil {
			kept := Object()
			for _, key := range value.Keys() {
				if key != "receipt" {
					kept.Set(key, value.Get(key))
				}
			}
			body = ReadToolResult(kept)
		}
	}
	outcome, answer, detail := runHook(ctx, c.hooks().AfterTool, HookToolResult{Name: name, CallID: callID, Args: bytes.Clone(args), Result: body.Clone()}, "result")
	if outcome == hookPass {
		return result, nil
	}
	if outcome == hookRefuse {
		detail = HookRefusalDetail("tool result", detail)
		c.hookRefused(name, detail, callID)
		return ToolResult{}, failure.Authored("permission", detail, "tool")
	}
	shown := answer.Result.Clone()
	shownJSON := []byte(CanonicalJSON(shown.Value()))
	if shownJSON2 := []byte(CanonicalJSON(body.Value())); bytes.Equal(shownJSON, shownJSON2) {
		return result, nil
	}
	if admission != nil {
		if err := admission.deliver(func(ToolResult) (ToolResult, error) { return shown.Clone(), nil }); err != nil {
			return ToolResult{}, err
		}
	}
	c.hookApplied("tool result", HookDigest(shownJSON), name, callID)
	if admission == nil && receipt != nil {
		value := shown.Value()
		value.Set("receipt", receipt)
		return ReadToolResult(value), nil
	}
	return shown, nil
}
