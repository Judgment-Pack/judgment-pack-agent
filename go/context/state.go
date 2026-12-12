package runcontext

// The execution checkpoint (the port of packages/harness/execution/state.ts): a local execution
// record, never permissions, evidence approval or private reasoning. The checkpoint itself is
// contract.Checkpoint (checkpoint.json); this file is what reads one closed, what extends its
// request allowance, and the pause its ceiling earns.

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/internal/runtimeactions"
)

// taskID is a delegated task's id, and digest64 a SHA-256 as hex.
var (
	taskID   = regexp.MustCompile(`^[a-f0-9-]{36}$`)
	digest64 = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// MaxTurns is the model requests one response may make before it pauses (MAX_TURNS in
// engines/contract.ts, which the turn package ports; state_test.go holds it equal to the
// contract's desk-limits vector).
const MaxTurns = 20

// RequestIncrement is how many requests one grant adds.
const RequestIncrement = 10

// MaxRequestAllowance is the most requests any grant may reach.
const MaxRequestAllowance = 100

// MaxCheckpointBytes is the largest a serialized checkpoint may be.
const MaxCheckpointBytes = 4 * 1024 * 1024

// MaxPromptDigests is MAX_PROMPT_DIGESTS: the most prompt digests a checkpoint keeps, the newest,
// three attempts at each request of the largest allowance (ADR-0005).
const MaxPromptDigests = 300

// ExecutionPaused is the work paused at the approved request limit (ExecutionPaused), as an error
// of class request-limit.
type ExecutionPaused struct{}

// Error is the sentence the person reads.
func (e *ExecutionPaused) Error() string {
	return "Work paused at the approved request limit. Continue with an additional allowance, or keep the completed work."
}

// FailureCode is the class the error names (failure.Coded).
func (e *ExecutionPaused) FailureCode() string { return "request-limit" }

// ErrExecutionPaused is the one ExecutionPaused value; errors.Is finds it.
var ErrExecutionPaused = &ExecutionPaused{}

var errSavedExecution = &authoredError{"Saved execution progress is invalid. History was left untouched."}

// errNoAllowance is what an execution that cannot receive another request allowance is told.
var errNoAllowance = &authoredError{"This execution cannot receive another request allowance."}

func isObject(v *Value) bool { return v.IsObject() }

func isText(v *Value, max int) bool { return v.IsString() && U16Length(v.Str()) <= max }

// isCount reports a safe integer from 0 to max.
func isCount(v *Value, max float64) bool {
	return isInteger(v) && v.Num() >= 0 && v.Num() <= max && v.Num() <= 9007199254740991
}

// hasOnly reports an object whose every member the names list names.
func hasOnly(v *Value, names ...string) bool {
	for _, key := range v.Keys() {
		known := false
		for _, name := range names {
			if key == name {
				known = true
			}
		}
		if !known {
			return false
		}
	}
	return true
}

func oneOf(v *Value, names ...string) bool {
	if !v.IsString() {
		return false
	}
	for _, name := range names {
		if v.Str() == name {
			return true
		}
	}
	return false
}

var tokenKeys = []string{"inputTokens", "outputTokens", "reasoningTokens", "cacheReadTokens", "cacheWriteTokens"}

func validTokens(v *Value) bool {
	if !isObject(v) || !hasOnly(v, tokenKeys...) {
		return false
	}
	for _, key := range tokenKeys {
		if held := v.Get(key); held != nil && !isCount(held, 9007199254740991) {
			return false
		}
	}
	return true
}

// validUsage reads the closed ledger, including the model identity and provider-reported counts.
func validUsage(v *Value) bool {
	if !isObject(v) || !hasOnly(v, "rows") || !v.Get("rows").IsArray() || v.Get("rows").Len() > 256 {
		return false
	}
	for _, row := range v.Get("rows").Items() {
		if !isObject(row) || !hasOnly(row, "source", "connection", "role", "model", "requests", "invocations", "milliseconds", "bytes", "tokens") {
			return false
		}
		for _, key := range []string{"source", "connection", "role"} {
			if !isText(row.Get(key), 128) || row.Get(key).Str() == "" {
				return false
			}
		}
		if model := row.Get("model"); model != nil && (!isText(model, 200) || model.Str() == "") {
			return false
		}
		for _, key := range []string{"requests", "invocations", "milliseconds", "bytes"} {
			if !isCount(row.Get(key), 9007199254740991) {
				return false
			}
		}
		if tokens := row.Get("tokens"); tokens != nil && (!validTokens(tokens) || tokens.Len() == 0) {
			return false
		}
	}
	return true
}

// ValidDelegationFigures is validDelegationFigures: the checkpoint's delegation figures, read
// closed (agent#18). unit is the checkpoint's: where it is model-requests each figure carries
// modelRequests; where it is provider-managed the member is optional, absent on an agent
// capability's figures (agent#71).
func ValidDelegationFigures(v *Value, unit string) bool {
	const day = 86400000
	// requests reads a figure's modelRequests, which only a provider-managed unit may leave out.
	requests := func(x *Value, max float64) bool {
		held := x.Get("modelRequests")
		if held == nil {
			return unit == "provider-managed"
		}
		return isCount(held, max)
	}
	tokens := func(x *Value) bool { return x.Get("tokens") == nil || validTokens(x.Get("tokens")) }
	child := func(c *Value) bool {
		if !isObject(c) || !hasOnly(c, "task", "batch", "profile", "model", "state", "modelRequests", "toolCalls",
			"agentRuns", "tokens", "firstByteMs", "durationMs", "partial", "reused", "subagent", "problem") {
			return false
		}
		if record := c.Get("subagent"); record != nil && !ValidSubagentRecord(record) {
			return false
		}
		task := c.Get("task")
		if !isText(task, 36) || !taskID.MatchString(task.Str()) {
			return false
		}
		if !isCount(c.Get("batch"), 100) || c.Get("batch").Num() < 1 || !isText(c.Get("profile"), 48) {
			return false
		}
		if model := c.Get("model"); model != nil && !isText(model, 200) {
			return false
		}
		if !oneOf(c.Get("state"), "queued", "running", "complete", "failed", "interrupted") {
			return false
		}
		if !requests(c, 100) || !isCount(c.Get("toolCalls"), 100) {
			return false
		}
		if runs := c.Get("agentRuns"); runs != nil && !isCount(runs, 100) {
			return false
		}
		if !tokens(c) {
			return false
		}
		if first := c.Get("firstByteMs"); first != nil && !isCount(first, day) {
			return false
		}
		if !isCount(c.Get("durationMs"), day) {
			return false
		}
		if partial := c.Get("partial"); partial != nil && !partial.Truth() {
			return false
		}
		if reused := c.Get("reused"); reused != nil && !reused.Truth() {
			return false
		}
		return true
	}
	total := func(t *Value) bool {
		if !isObject(t) || !hasOnly(t, "modelRequests", "toolCalls", "agentRuns", "tokens", "durationMs") {
			return false
		}
		if !requests(t, 9007199254740991) || !isCount(t.Get("toolCalls"), 9007199254740991) {
			return false
		}
		if runs := t.Get("agentRuns"); runs != nil && !isCount(runs, 9007199254740991) {
			return false
		}
		return tokens(t) && isCount(t.Get("durationMs"), day)
	}
	batch := func(b *Value) bool {
		if !isObject(b) || !hasOnly(b, "batch", "children", "total") {
			return false
		}
		if !isCount(b.Get("batch"), 100) || b.Get("batch").Num() < 1 {
			return false
		}
		children := b.Get("children")
		if !children.IsArray() || children.Len() < 1 || children.Len() > 3 {
			return false
		}
		for _, one := range children.Items() {
			if !child(one) {
				return false
			}
		}
		return total(b.Get("total"))
	}
	parent := func(p *Value) bool {
		if !isObject(p) || !hasOnly(p, "model", "modelRequests", "agentRuns", "tokens") {
			return false
		}
		if !isText(p.Get("model"), 200) || !requests(p, 9007199254740991) {
			return false
		}
		if runs := p.Get("agentRuns"); runs != nil && !isCount(runs, 9007199254740991) {
			return false
		}
		return tokens(p)
	}
	if !isObject(v) || !hasOnly(v, "batches", "parent") {
		return false
	}
	batches := v.Get("batches")
	if !batches.IsArray() || batches.Len() > 20 {
		return false
	}
	for _, one := range batches.Items() {
		if !batch(one) {
			return false
		}
	}
	return parent(v.Get("parent"))
}

// ValidTaskSteps is validTaskSteps: one to twenty steps, at most one in progress.
func ValidTaskSteps(value *Value) bool {
	if !value.IsArray() || value.Len() == 0 || value.Len() > 20 {
		return false
	}
	running := 0
	for _, step := range value.Items() {
		if !isObject(step) || !hasOnly(step, "id", "step", "status", "detail", "origin", "evidence", "notNeededReason", "dependsOn", "budget", "delegation") || !validRecordedStep(step) || step.Has("id") && !planStepID(step.Get("id")) || !isText(step.Get("step"), 1000) || strings.TrimSpace(step.Get("step").Str()) == "" {
			return false
		}
		if !oneOf(step.Get("status"), "pending", "in_progress", "completed", "not-needed") {
			return false
		}
		if detail := step.Get("detail"); detail != nil && !isText(detail, 1500) {
			return false
		}
		if step.Get("status").Str() == "in_progress" {
			running++
		}
	}
	return running <= 1
}

// ReadExecution is readExecution: the saved execution progress where it is one the reader admits,
// or the sentence saying it is not. A nil value is no saved progress at all.
func ReadExecution(value *Value) (*contract.Checkpoint, error) {
	if value == nil {
		return nil, nil
	}
	if !isObject(value) || UTF8Bytes(value.Text()) > MaxCheckpointBytes {
		return nil, errSavedExecution
	}
	if err := contract.CheckRecord("checkpoint", value.JSON()); err != nil {
		return nil, err
	}
	version := value.Get("version")
	if version == nil || version.Kind() != KindNumber || (version.Num() != 1 && version.Num() != 2 && version.Num() != 3 && version.Num() != 4 && version.Num() != 5 && version.Num() != 6 && version.Num() != 7) ||
		!isText(value.Get("id"), 100) || value.Get("id").Str() == "" ||
		!isText(value.Get("requestKey"), 64) || !digest64.MatchString(value.Get("requestKey").Str()) ||
		!oneOf(value.Get("phase"), "plan", "work") ||
		!oneOf(value.Get("status"), "running", "paused", "complete", "stopped") ||
		!oneOf(value.Get("unit"), "model-requests", "provider-managed") {
		return nil, errSavedExecution
	}
	// ADR-0029, #275: each version holds exactly what it says: principal on 4 and 6, approval.request on 5 and 6.
	if CheckpointHoldsRequest(int(version.Num())) != value.Get("approval").Has("request") {
		return nil, errSavedExecution
	}
	if CheckpointHoldsPrincipal(int(version.Num())) != value.Has("principal") || value.Has("principal") && !validPrincipalValue(value.Get("principal")) {
		return nil, errSavedExecution
	}
	if value.Get("approval").Has("runtime") && version.Num() < 3 {
		return nil, errSavedExecution
	}
	if value.Has("turnRoute") {
		if version.Num() < 3 {
			return nil, errSavedExecution
		}
		var route TurnRoute
		if e := json.Unmarshal(value.Get("turnRoute").JSON(), &route); e != nil || !ValidTurnRoute(route) {
			return nil, errSavedExecution
		}
	}
	if value.Has("repeatTools") && (version.Num() < 3 || !validRepeatTools(value.Get("repeatTools"))) {
		return nil, errSavedExecution
	}
	if !validRepeatRecordCustody(value) {
		return nil, errSavedExecution
	}
	if value.Has("usageBudget") {
		if version.Num() < 3 {
			return nil, errSavedExecution
		}
		if _, err := readUsageJournal(value.Get("usageBudget")); err != nil {
			return nil, err
		}
	}
	if !validPlanState(value.Get("plan"), value.Get("planState")) {
		return nil, errSavedExecution
	}
	metadata := value.Has("schema") || value.Has("digest") || value.Has("retainUntil")
	if metadata && !ValidRecordHeader(value, CheckpointSchema) {
		return nil, errSavedExecution
	}
	used, limit := value.Get("used"), value.Get("limit")
	grants := value.Get("grants")
	if !isInteger(used) || used.Num() < 0 || !isInteger(limit) || limit.Num() < 1 || limit.Num() > MaxRequestAllowance ||
		used.Num() > limit.Num() || !grants.IsArray() || grants.Len() > 8 {
		return nil, errSavedExecution
	}
	if value.Has("requestCap") {
		cap := value.Get("requestCap")
		if !isInteger(cap) || cap.Num() < 1 || cap.Num() > MaxTurns || value.Get("unit").Str() != "model-requests" || cap.Num() != limit.Num() || grants.Len() != 0 {
			return nil, errSavedExecution
		}
	}
	chained := float64(MaxTurns)
	if value.Has("requestCap") {
		chained = value.Get("requestCap").Num()
	}
	if value.Get("unit").Str() != "model-requests" {
		chained = 1
	}
	for _, grant := range grants.Items() {
		from, to, at := grant.Get("from"), grant.Get("to"), grant.Get("at")
		if !isObject(grant) || from == nil || from.Kind() != KindNumber || from.Num() != chained ||
			!isInteger(to) || to.Num() <= chained || to.Num() > MaxRequestAllowance ||
			!at.IsString() || !parsableDate(at.Str()) {
			return nil, errSavedExecution
		}
		chained = to.Num()
	}
	plan := value.Get("plan")
	if pin := value.Get("planState").Get("taskCoordinator"); pin != nil {
		coordinator, e := readTaskCoordinatorBinding(pin)
		scope, _ := canonicalRaw(DurableScope{Execution: planText(value.Get("id")), Role: "author"})
		if e != nil || version.Num() < 3 || coordinator.Run != planText(value.Get("id")) || coordinator.Execution != planText(value.Get("id")) || coordinator.ScopeDigest != durableDigest(scope) || planText(value.Get("unit")) != "provider-managed" {
			return nil, errSavedExecution
		}
	}
	if envelope := value.Get("planState").Get("taskEnvelope"); envelope != nil && (planText(envelope.Get("run")) != planText(value.Get("id")) || planText(envelope.Get("execution")) != planText(value.Get("id")) || planText(value.Get("unit")) != "provider-managed") {
		return nil, errSavedExecution
	}
	if schedule := value.Get("planState").Get("taskSchedule"); schedule != nil && (planText(schedule.Get("binding").Get("execution")) != planText(value.Get("id")) || planText(schedule.Get("binding").Get("unit")) != planText(value.Get("unit"))) {
		return nil, errSavedExecution
	}
	if limit.Num() != chained || !plan.IsArray() || (plan.Len() > 0 && !ValidTaskSteps(plan)) ||
		!isText(value.Get("explanation"), 2000) {
		return nil, errSavedExecution
	}
	if reason := value.Get("reason"); reason != nil && !isText(reason, 2000) {
		return nil, errSavedExecution
	}
	if calls := value.Get("testCalls"); calls != nil && (!isInteger(calls) || calls.Num() < 0 || calls.Num() > 400) {
		return nil, errSavedExecution
	}
	if figures := value.Get("delegation"); figures != nil && !ValidDelegationFigures(figures, value.Get("unit").Str()) {
		return nil, errSavedExecution
	}
	for _, row := range value.Get("durable").Get("dispatches").Items() {
		if row.Has("planPause") && (!isText(row.Get("planPause").Get("callId"), 256) || planText(row.Get("planPause").Get("callId")) == "" || !recordDigestPattern.MatchString(planText(row.Get("planPause").Get("revision"))) || !recordDigestPattern.MatchString(planText(row.Get("planPause").Get("candidateRevision"))) || version.Num() < 3 || planText(row.Get("kind")) != "agent" || !row.Get("read").Truth() || planText(row.Get("state")) != "unknown" || planText(row.Get("scope").Get("execution")) != planText(value.Get("id")) || planText(row.Get("scope").Get("role")) != "author" || row.Get("scope").Has("task")) {
			return nil, errSavedExecution
		}
	}
	for _, decision := range value.Get("planState").Get("decisions").Items() {
		marker := decision.Get("nativeInvocation")
		if marker == nil {
			continue
		}
		matched := false
		for _, row := range value.Get("durable").Get("dispatches").Items() {
			pause := row.Get("planPause")
			if planText(row.Get("id")) == planText(marker.Get("dispatchId")) && planText(row.Get("requestDigest")) == planText(marker.Get("requestDigest")) && pause != nil && planText(pause.Get("callId")) == planText(decision.Get("callId")) && planText(pause.Get("revision")) == planText(decision.Get("revision")) && planText(pause.Get("candidateRevision")) == planText(decision.Get("candidateRevision")) {
				matched = true
			}
		}
		if version.Num() < 3 || !matched {
			return nil, errSavedExecution
		}
	}
	if durable := value.Get("durable"); durable != nil && !ValidDurable(durable) {
		return nil, failure.ToolInput("The saved execution is not valid.")
	}
	if handoff := value.Get("handoff"); handoff != nil && !ValidHandoff(handoff) {
		return nil, errSavedExecution
	}
	if identities := value.Get("sourceIdentities"); identities != nil && !ValidSourceIdentities(identities) {
		return nil, errSavedExecution
	}
	if sources := value.Get("sources"); sources != nil && !ValidSourceFigures(sources) {
		return nil, errSavedExecution
	}
	if counts := value.Get("outputGuard"); counts != nil {
		if !counts.IsObject() {
			return nil, errSavedExecution
		}
		for _, key := range counts.Keys() {
			v := counts.Get(key)
			if !outputName.MatchString(key) || v.kind != KindNumber || v.Num() < 0 || v.Num() > 9007199254740991 || v.Num() != float64(int64(v.Num())) {
				return nil, errSavedExecution
			}
		}
	}
	if draft := value.Get("draft"); draft != nil && !ValidDraft(draft) {
		return nil, errSavedExecution
	}
	if memories := value.Get("memories"); memories != nil && !ValidMemories(memories) {
		return nil, errSavedExecution
	}
	if skills := value.Get("skills"); skills != nil && !ValidSkillLoads(skills) {
		return nil, errSavedExecution
	}
	if policy := value.Get("policy"); policy != nil {
		if !policy.IsObject() || policy.Len() > 512 {
			return nil, errSavedExecution
		}
		for _, name := range policy.Keys() {
			member := policy.Get(name)
			if !isObject(member) || !hasOnly(member, "value", "layer", "source") || !oneOf(member.Get("layer"), "run", "project", "table") {
				return nil, errSavedExecution
			}
			source := member.Get("source")
			if source != nil {
				if !oneOf(source, "layer", "model-default", "discovered") || source.Str() == "model-default" && member.Has("value") || source.Str() == "discovered" && !member.Has("value") {
					return nil, errSavedExecution
				}
			}
		}
	}
	// ADR-0010: the critic's decision, or the model's ask before it, read closed.
	if critic := value.Get("critic"); critic != nil {
		var held contract.CheckpointCritic
		if !isObject(critic) || json.Unmarshal(critic.JSON(), &held) != nil || !ValidCriticRecord(&held) {
			return nil, errSavedExecution
		}
	}
	if approval := value.Get("approval"); approval != nil && !ValidApproval(approval) {
		return nil, errSavedExecution
	}
	if compaction := value.Get("compaction"); compaction != nil {
		if !isObject(compaction) || !hasOnly(compaction, "mode", "summaries") || !oneOf(compaction.Get("mode"), "index", "summary") || !compaction.Get("summaries").IsArray() || compaction.Get("summaries").Len() > 100 {
			return nil, errSavedExecution
		}
		for _, row := range compaction.Get("summaries").Items() {
			if !isObject(row) || !hasOnly(row, "digest", "turns", "bytes", "summary", "digests") || !row.Get("digest").IsString() || !digest64.MatchString(row.Get("digest").Str()) || !isInteger(row.Get("turns")) || row.Get("turns").Num() < 1 || !isInteger(row.Get("bytes")) || row.Get("bytes").Num() < 1 || !row.Get("summary").IsString() || !row.Get("digests").IsArray() || row.Get("digests").Len() < 1 {
				return nil, errSavedExecution
			}
			for _, digest := range row.Get("digests").Items() {
				if !digest.IsString() || !digest64.MatchString(digest.Str()) {
					return nil, errSavedExecution
				}
			}
		}
	}
	if prompts := value.Get("prompts"); prompts != nil {
		if !prompts.IsArray() || prompts.Len() > MaxPromptDigests {
			return nil, errSavedExecution
		}
		last := 0.0
		for _, row := range prompts.Items() {
			request, sha := row.Get("request"), row.Get("sha256")
			if !isObject(row) || !hasOnly(row, "request", "sha256") || !isInteger(request) || request.Num() < 1 || request.Num() <= last ||
				!sha.IsString() || !digest64.MatchString(sha.Str()) {
				return nil, errSavedExecution
			}
			last = request.Num()
		}
	}
	if completions := value.Get("completions"); completions != nil {
		if !completions.IsArray() || completions.Len() > MaxRequestAllowance {
			return nil, errSavedExecution
		}
		for _, row := range completions.Items() {
			if !isObject(row) || !isInteger(row.Get("request")) || row.Get("request").Num() < 1 ||
				row.Get("request").Num() > used.Num() || !oneOf(row.Get("phase"), "work", "synthesis", "review") {
				return nil, errSavedExecution
			}
			if _, ok := readCompletionValue(row.Get("result")); !ok {
				return nil, errSavedExecution
			}
			if attempt := row.Get("attempt"); attempt != nil && (!isInteger(attempt) || attempt.Num() < 1 || attempt.Num() > 3) {
				return nil, errSavedExecution
			}
			if held := row.Get("failure"); held != nil {
				if _, ok := readFailureValue(held); !ok {
					return nil, errSavedExecution
				}
			}
			if wait := row.Get("waitMs"); wait != nil && (!isInteger(wait) || wait.Num() < 0 || wait.Num() > 86400000) {
				return nil, errSavedExecution
			}
			rowMetadata := row.Has("schema") || row.Has("digest") || row.Has("retainUntil")
			if rowMetadata && !ValidRecordHeader(row, ProvenanceSchema) {
				return nil, errSavedExecution
			}
		}
	}
	if rows := value.Get("failover"); rows != nil {
		if !rows.IsArray() || rows.Len() > 64 || !uniqueIDs(rows, "role") {
			return nil, errSavedExecution
		}
		for _, row := range rows.Items() {
			if !isObject(row) || !hasOnly(row, "role", "connection", "history", "consumed") || !isText(row.Get("role"), 128) || row.Get("role").Str() == "" || !isText(row.Get("connection"), 128) || row.Get("connection").Str() == "" || !isCount(row.Get("consumed"), 256) || !row.Get("history").IsArray() || row.Get("consumed").Num() != float64(row.Get("history").Len()) {
				return nil, errSavedExecution
			}
			for _, h := range row.Get("history").Items() {
				if !isObject(h) || !hasOnly(h, "from", "to", "reason") || !isText(h.Get("from"), 128) || h.Get("from").Str() == "" || !isText(h.Get("to"), 128) || h.Get("to").Str() == "" || !oneOf(h.Get("reason"), "unavailable", "rate-limited", "timeout") {
					return nil, errSavedExecution
				}
			}
		}
	}
	if rows := value.Get("childUsage"); rows != nil {
		if !rows.IsArray() || rows.Len() > 256 || !uniqueIDs(rows, "id") {
			return nil, errSavedExecution
		}
		for _, row := range rows.Items() {
			if !isObject(row) || !hasOnly(row, "id", "usage") || !isText(row.Get("id"), 128) || row.Get("id").Str() == "" || !validUsage(row.Get("usage")) {
				return nil, errSavedExecution
			}
		}
	}
	if usage := value.Get("usage"); usage != nil && !validUsage(usage) {
		return nil, errSavedExecution
	}
	operations := value.Get("operations")
	if !operations.IsArray() || operations.Len() > 400 || !uniqueIDs(operations, "id") {
		return nil, errSavedExecution
	}
	for _, op := range operations.Items() {
		if !isObject(op) || !isText(op.Get("id"), 100) || !isText(op.Get("name"), 150) ||
			!oneOf(op.Get("status"), "running", "complete", "failed", "interrupted") {
			return nil, errSavedExecution
		}
		if result := op.Get("result"); result != nil {
			if !isObject(result) {
				return nil, errSavedExecution
			}
			if content := result.Get("content"); content != nil {
				if !content.IsArray() {
					return nil, errSavedExecution
				}
				for _, part := range content.Items() {
					if !isObject(part) {
						return nil, errSavedExecution
					}
					if kind := part.Get("type"); kind != nil && !kind.IsString() {
						return nil, errSavedExecution
					}
					if text := part.Get("text"); text != nil && !text.IsString() {
						return nil, errSavedExecution
					}
				}
			}
		}
	}
	held := value.Get("context")
	if !isObject(held) || !isText(held.Get("scope"), 100) || !held.Get("entries").IsArray() ||
		held.Get("entries").Len() > 800 || !uniqueIDs(held.Get("entries"), "id") {
		return nil, errSavedExecution
	}
	for _, e := range held.Get("entries").Items() {
		if !isObject(e) || !isText(e.Get("id"), 300) || !strings.HasPrefix(e.Get("id").Str(), held.Get("scope").Str()+":") ||
			!oneOf(e.Get("kind"), "history", "artifact", "request", "tool") || !isText(e.Get("label"), 1000) ||
			!e.Get("digest").IsString() || !digest64.MatchString(e.Get("digest").Str()) {
			return nil, errSavedExecution
		}
		if revision := e.Get("revision"); revision != nil && !isText(revision, 256) {
			return nil, errSavedExecution
		}
		if !isInteger(e.Get("bytes")) || e.Get("bytes").Num() < 0 || !e.Has("value") {
			return nil, errSavedExecution
		}
	}
	var out contract.Checkpoint
	if err := json.Unmarshal(value.JSON(), &out); err != nil {
		return nil, errSavedExecution
	}
	return &out, nil
}

func uniqueIDs(list *Value, member string) bool {
	seen := map[string]bool{}
	for _, item := range list.Items() {
		id := item.Get(member)
		key := ""
		if id != nil {
			key = string(id.JSON())
		}
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func readCompletionValue(v *Value) (contract.ProvenanceCompletion, bool) {
	if !isObject(v) {
		return contract.ProvenanceCompletion{}, false
	}
	var held contract.ProvenanceCompletion
	if json.Unmarshal(v.JSON(), &held) != nil {
		return contract.ProvenanceCompletion{}, false
	}
	return failure.ReadCompletion(held)
}

func readFailureValue(v *Value) (contract.Failure, bool) {
	if !isObject(v) {
		return contract.Failure{}, false
	}
	var held contract.Failure
	if json.Unmarshal(v.JSON(), &held) != nil {
		return contract.Failure{}, false
	}
	return failure.Read(held)
}

// parsableDate reports a date Date.parse reads as a finite time.
func parsableDate(text string) bool {
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02T15:04:05.000Z0700", "2006-01-02", "2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if _, err := time.Parse(layout, text); err == nil {
			return true
		}
	}
	return false
}

// CanExtendInterruptedExecution is canExtendInterruptedExecution: a stopped API request can fail
// exactly at the ceiling; recovery still needs an explicit grant.
func CanExtendInterruptedExecution(saved *contract.Checkpoint) bool {
	return saved != nil && saved.RequestCap == nil && saved.Unit == "model-requests" && saved.Status == "stopped" &&
		saved.Used == saved.Limit && saved.Limit < MaxRequestAllowance
}

// ExtendExecution is extendExecution: an explicit UI action only. Increasing compute does not
// alter tool or action consent.
func ExtendExecution(checkpoint contract.Checkpoint, interrupted bool, now time.Time) (*contract.Checkpoint, error) {
	raw, err := json.Marshal(checkpoint)
	if err != nil {
		return nil, errSavedExecution
	}
	value, err := ParseJSON(raw)
	if err != nil {
		return nil, errSavedExecution
	}
	saved, err := ReadExecution(value)
	if err != nil {
		return nil, err
	}
	if saved.RequestCap != nil || (saved.Status != "paused" && !(interrupted && CanExtendInterruptedExecution(saved))) ||
		saved.Unit != "model-requests" || saved.Limit >= MaxRequestAllowance {
		return nil, errNoAllowance
	}
	limit := saved.Limit + RequestIncrement
	if limit > MaxRequestAllowance {
		limit = MaxRequestAllowance
	}
	out, _, err := MutateCheckpoint(*saved, CheckpointPatch{"Version": func() int64 {
		if saved.Version >= 3 {
			return 3
		}
		return int64(contract.CheckpointVersion)
	}(), "Limit": limit, "Status": "running", "Reason": nil, "Grants": append(append([]contract.CheckpointGrant{}, saved.Grants...), contract.CheckpointGrant{From: saved.Limit, To: limit, At: now.UTC().Format("2006-01-02T15:04:05.000Z")})})
	if err != nil {
		return nil, err
	}
	if out.Schema != nil {
		raw, _ := json.Marshal(out)
		value, _ := ParseJSON(raw)
		digest := RecordDigest(value)
		out, _, err = MutateCheckpoint(out, CheckpointPatch{"Digest": &digest})
		if err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// handoffStates are the states of a delegation handoff on an agent capability (ADR-0007).
var handoffStates = []string{"released", "children", "answered", "continued"}

// ValidHandoff is the checkpoint's delegation handoff (ADR-0007), read closed: its call id, its
// batch's number, its state, the call's arguments, at most three task records, each with its id and
// state, and the call's result, present once the state is answered or continued and absent before.
func ValidHandoff(v *Value) bool {
	var held contract.CheckpointHandoff
	if !isObject(v) || json.Unmarshal(v.JSON(), &held) != nil {
		return false
	}
	if held.CallID == "" || U16Length(held.CallID) > 256 || held.Batch < 1 || held.Batch > 5 ||
		!oneOf(v.Get("state"), handoffStates...) || len(held.Request.Tasks) < 1 || len(held.Request.Tasks) > 3 ||
		!v.Get("tasks").IsArray() || len(held.Tasks) > len(held.Request.Tasks) {
		return false
	}
	seen := map[string]bool{}
	for _, task := range v.Get("tasks").Items() {
		id := task.Get("id")
		if !isText(id, 36) || !taskID.MatchString(id.Str()) || seen[id.Str()] ||
			!oneOf(task.Get("state"), "queued", "running", "complete", "failed", "interrupted") {
			return false
		}
		seen[id.Str()] = true
	}
	answered := held.State == "answered" || held.State == "continued"
	return answered == (held.Answer != nil)
}

// ValidSourceIdentities reads ADR-0019's checkpoint state closed, including unique source ids.
func ValidSourceIdentities(value *Value) bool {
	if !value.IsArray() || value.Len() > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, row := range value.Items() {
		if !isObject(row) || !hasOnly(row, "source", "identityDigest", "withheld", "serviceAsked") || !row.Get("source").IsString() || !sourceID.MatchString(row.Get("source").Str()) || !row.Get("identityDigest").IsString() || !sourceDigest.MatchString(row.Get("identityDigest").Str()) || (row.Get("withheld") == nil || row.Get("withheld").Kind() != KindBool) || (row.Get("serviceAsked") == nil || row.Get("serviceAsked").Kind() != KindBool) || seen[row.Get("source").Str()] {
			return false
		}
		seen[row.Get("source").Str()] = true
	}
	return true
}

// approvalStates are the states of an act call paused for the person's decision (ADR-0008).
var approvalStates = []string{"asked", "approved", "refused", "executed", "answered"}

var approvalWireName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ValidSkillLoads are the checkpoint's loaded skills (ADR-0009; validSkillLoads), read closed: at most
// 64, each its id (once), its digest, its bytes and when it was loaded.
func ValidSkillLoads(v *Value) bool {
	if !v.IsArray() || v.Len() > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, load := range v.Items() {
		if !isObject(load) || !hasOnly(load, "id", "digest", "bytes", "loadedAt") || !load.Get("id").IsString() ||
			!sourceID.MatchString(load.Get("id").Str()) || seen[load.Get("id").Str()] || !load.Get("digest").IsString() ||
			!sourceDigest.MatchString(load.Get("digest").Str()) || !isInteger(load.Get("bytes")) || load.Get("bytes").Num() < 0 ||
			!load.Get("loadedAt").IsString() || !parsableDate(load.Get("loadedAt").Str()) {
			return false
		}
		seen[load.Get("id").Str()] = true
	}
	return true
}

// approvalMarker is the framing marker an approval carries: 128 random bits, as hex (DataMarker).
var approvalMarker = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidApproval is the checkpoint's approval (ADR-0008; validApproval), read closed: its call id,
// its wire name, the tool's own name, its source record, its arguments (an object), its state, and
// where present when it was decided, the person's note, the result and the run's framing marker.
func ValidApproval(v *Value) bool {
	var held contract.CheckpointApproval
	if !isObject(v) || json.Unmarshal(v.JSON(), &held) != nil {
		return false
	}
	if held.Runtime != nil && (!runtimeactions.ValidBinding(*held.Runtime) || held.Source.Kind != "runtime") {
		return false
	}
	// A Runtime call is bound by its binding and never keeps a text; a kept text is a string, or absent.
	if request := v.Get("request"); request != nil && (!request.IsString() || request.Str() == "" || held.Source.Kind == "runtime") {
		return false
	}
	source := v.Get("source")
	if held.CallID == "" || U16Length(held.CallID) > 256 || !approvalWireName.MatchString(held.Name) ||
		held.Tool == "" || U16Length(held.Tool) > 128 || !v.Get("args").IsObject() || !oneOf(v.Get("state"), approvalStates...) ||
		!isObject(source) || !oneOf(source.Get("kind"), "runtime", "gateway", "mcp", "custom", "exchange") || !sourceID.MatchString(held.Source.ID) ||
		!oneOf(source.Get("trust"), "first-party", "connected", "public", "person") {
		return false
	}
	if held.Source.Version != nil && (U16Length(*held.Source.Version) < 1 || U16Length(*held.Source.Version) > 64) ||
		held.Source.ToolListDigest != nil && !sourceDigest.MatchString(*held.Source.ToolListDigest) ||
		held.Source.Tool != nil && U16Length(*held.Source.Tool) > 128 || held.Source.Receipt != nil && U16Length(*held.Source.Receipt) > 128 {
		return false
	}
	if held.DecidedAt != nil && !parsableDate(*held.DecidedAt) || held.Note != nil && U16Length(*held.Note) > 2000 {
		return false
	}
	if held.Marker != nil && !approvalMarker.MatchString(*held.Marker) {
		return false
	}
	return v.Get("result") == nil || isObject(v.Get("result"))
}

// RefusedResult is the refused result an act call the person refused carries (ADR-0008;
// refusedResult): never run.
func RefusedResult(name string) ToolResult {
	return failedResult(failure.Authored("permission", RefusedDetail(name), "tool"), "not-started")
}

// RefusedDetail is the sentence of the refused result and of the guardrail that says the person
// refused the call.
func RefusedDetail(name string) string {
	return "The person refused this call of " + name + "; it was not run and nothing was changed."
}

// UnknownOutcome is what an approved call restored before its result was written carries (ADR-0008;
// unknownOutcome): it may have run, and it is not run again.
func UnknownOutcome(name string) ToolResult {
	return failedResult(failure.Authored("unknown", "This call of "+name+" was approved, and the run stopped before its result was written, so it may have run. It was not run again: check its outcome before calling it again.", "tool"), "unknown")
}

// failedResult is a failure as the result the model reads, with its outcome.
func failedResult(err *failure.Error, outcome string) ToolResult {
	held := err.Failure
	held.Outcome = outcome
	detail := ""
	if held.Detail != nil {
		detail = *held.Detail
	}
	encoded, _ := json.Marshal(map[string]any{"failure": held})
	structured, _ := ParseJSON(encoded)
	return ResultOf([]Content{TextContent(detail)}, structured).WithIsError(true)
}

// DecisionForParentOpen is the decision a coordinator's parent open is given (#305). The response's first open takes the
// host's decision and refuses it where it is stale, as any open does. A later open of the same response is given it only
// where the checkpoint does not show it taken: not the act call's decision past asked, and not a Plan decision that
// planState.decisions holds while no Plan pause of that call id waits (#317). A decision for another call is still
// given, and refused there as stale.
func DecisionForParentOpen(given *contract.CheckpointApprovalDecision, execution *contract.Checkpoint, opened bool) *contract.CheckpointApprovalDecision {
	if given == nil || !opened || execution == nil {
		return given
	}
	if execution.Approval != nil && execution.Approval.CallID == given.CallID && execution.Approval.State != "asked" {
		return nil
	}
	if plan := execution.PlanState; plan != nil && (plan.Pending == nil || plan.Pending.CallID != given.CallID) &&
		slices.ContainsFunc(plan.Decisions, func(row contract.CheckpointPlanDecision) bool { return row.CallID == given.CallID }) {
		return nil
	}
	return given
}
