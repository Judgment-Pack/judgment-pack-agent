package delegate

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/turn"
	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter/wire"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/internal/owntools"
)

// planned is one task of a batch, ready to run.
type planned struct {
	subagent   *runcontext.Subagent
	request    contract.DelegatedTaskTaskRequest
	profile    *turn.TaskProfile
	budget     turn.TaskBudget
	references []*runcontext.Entry
	visible    map[string]bool
	thread     *runcontext.TaskThread
}

// delegateTool is delegate_tasks, executed in the parent's step: one batch at a time.
func (c *coordinator) delegateTool() runcontext.HostTool {
	declared := turn.DelegationTool(c.profiles)
	var mu sync.Mutex
	taxonomy := wire.CloneTaxonomy(wire.TaxonomyFromContract(declared.Taxonomy))
	// ADR-0033 (#470): delegate_tasks is the package's own tool, which the host's tool hooks never hold.
	tool := runcontext.PackageTool(runcontext.HostTool{Name: declared.Name, Taxonomy: taxonomy, Description: declared.Description, InputSchema: declared.InputSchema, Interaction: "delegation"}, owntools.Package)
	tool.Execute = func(ctx context.Context, args json.RawMessage) (runcontext.ToolResult, error) {
		request, err := turn.ReadDelegationRequest(args)
		if err != nil {
			return runcontext.ToolResult{}, err
		}
		mu.Lock()
		defer mu.Unlock()
		tasks, err := c.runBatch(ctx, request)
		if err != nil {
			return runcontext.ToolResult{}, err
		}
		if err := ctx.Err(); err != nil {
			return runcontext.ToolResult{}, failure.Cancelled
		}
		answered := c.batchAnswer(tasks)
		c.batchMu.Lock()
		for _, held := range c.pending {
			_ = c.chat.KeepResult(held.key, held.kept)
		}
		c.pending = nil
		c.batchMu.Unlock()
		return answered, nil
	}
	return tool
}

// resolve is an entry of the parent's context by its id, or by the id the host gave a document;
// never another chat's.
func (c *coordinator) resolve(reference string) *runcontext.Entry {
	entries := c.chat.Entries()
	for _, entry := range entries {
		if entry.ID == reference {
			return entry
		}
	}
	prefix := c.chat.Scope() + ":" + reference + ":"
	var found *runcontext.Entry
	for _, entry := range entries {
		if strings.HasPrefix(entry.ID, prefix) && len(entry.ID) == len(prefix)+16 {
			found = entry
		}
	}
	return found
}

func (c *coordinator) plan(request contract.DelegatedTaskTaskRequest) (*planned, error) {
	var profile *turn.TaskProfile
	for at := range c.profiles {
		if c.profiles[at].ID == request.Profile {
			profile = &c.profiles[at]
		}
	}
	var definition *runcontext.Subagent
	if c.run.Context != nil && c.run.Context.Execution != nil && (len(c.run.Subagents) > 0 || request.Subagent != nil) {
		tools, err := runcontext.DeclareSources(c.run.HostTools, nil)
		if err != nil {
			return nil, err
		}
		policy := c.policy
		values := map[string]any{}
		for name, member := range c.parentPolicy() {
			if strings.HasPrefix(name, "budget.") {
				values[strings.TrimPrefix(name, "budget.")] = member.Value
			}
		}
		raw, _ := json.Marshal(values)
		if err := json.Unmarshal(raw, &policy); err != nil {
			return nil, err
		}
		names := []string{}
		for _, tool := range tools.HostTools {
			names = append(names, tool.Name)
		}
		skills, err := runcontext.DeclareSkills(c.run.Skills, names, policy, tools.Sources)
		if err != nil {
			return nil, err
		}
		admitted, notices, err := runcontext.DeclareSubagents(c.run.Subagents, tools.HostTools, skills.Skills, policy)
		if err != nil {
			return nil, err
		}
		_, kept, cut := runcontext.CatalogueSubagents(admitted, policy, "")
		for _, event := range append(notices, cut...) {
			c.deliver(event)
		}
		for _, s := range kept {
			if s.ID == request.Profile {
				held := s
				definition = &held
			}
		}
	}

	c.shared.mu.Lock()
	if c.shared.parent != nil {
		for _, s := range c.shared.parent.Subagents {
			if s.ID == request.Profile {
				held := s
				definition = &held
			}
		}
	}
	c.shared.mu.Unlock()
	if request.Subagent != nil && (definition == nil || definition.Digest == nil || *definition.Digest != request.Subagent.Digest) {
		definition = nil
		profile = nil
	}
	if profile == nil && definition != nil {
		held := runcontext.SubagentProfile(*definition)
		profile = &held
	}
	if profile == nil {
		c.deliver(runcontext.SubagentNotice(request.Profile, "The requested sub-agent or profile is not available.", "subagent refused"))
	}
	if definition != nil {
		request.Subagent = runcontext.SubagentRecord(*definition)
	}
	var thread *runcontext.TaskThread
	if request.Resume != nil {
		thread = c.chat.Task(*request.Resume)
		if thread == nil {
			return nil, failure.ToolInput("There is no finished task " + *request.Resume + " in this chat to resume. Resume a task this chat’s delegations completed, by the id its result gave.")
		}
		if thread.Profile != request.Profile {
			return nil, failure.ToolInput("Task " + *request.Resume + " ran as " + thread.Profile + "; a resumed task keeps its profile.")
		}
	}
	var references []*runcontext.Entry
	var missing []string
	for _, name := range request.References {
		entry := c.resolve(name)
		if entry == nil {
			quoted, _ := json.Marshal(name)
			missing = append(missing, string(quoted))
		}
		references = append(references, entry)
	}
	if len(missing) > 0 {
		return nil, failure.ToolInput("Not in your context: " + strings.Join(missing, ", ") + ". Pass a contextId from list_context or a result reference, or a document id.")
	}
	visible := map[string]bool{}
	if thread != nil {
		visible = thread.Visible
	}
	for _, entry := range references {
		c.chat.Reveal(visible, entry.ID)
	}
	budget := turn.ProfileBudget(turn.TaskProfile{})
	if profile != nil {
		budget = turn.ProfileBudget(*profile)
	}
	return &planned{subagent: definition, request: request, profile: profile, budget: budget, references: references, visible: visible, thread: thread}, nil
}

// childModelName is the admitted role's model, falling back to the profile's legacy selection.
func (c *coordinator) childModelName(profile turn.TaskProfile) string {
	binding, _, _, err := c.childBinding(profile)
	if err != nil {
		return c.run.ModelName
	}
	if binding.Agent != nil {
		return binding.Agent.Model
	}
	return binding.ModelName
}

// reuseKey is the key an identical task is found by in this chat (agent#17).
func reuseKey(p *planned, model string, providers ...*contract.ProvenanceProvider) string {
	var ids []string
	for _, entry := range p.references {
		ids = append(ids, entry.ID)
	}
	sort.Strings(ids)
	if ids == nil {
		ids = []string{}
	}
	value := runcontext.ObjectOf("profile", runcontext.String(p.request.Profile), "model", runcontext.String(model),
		"objective", runcontext.String(p.request.Objective))
	held := runcontext.Array()
	for _, id := range ids {
		held.Append(runcontext.String(id))
	}
	value.Set("references", held)
	if len(providers) > 0 && providers[0] != nil {
		value.Set("provider", runcontext.ObjectOf("connection", runcontext.String(providers[0].Connection), "family", runcontext.String(providers[0].Family)))
	}
	if p.subagent != nil {
		value.Set("subagentDigest", runcontext.String(*p.subagent.Digest))
	}
	return string(value.JSON())
}

// brief is what a child is sent: its profile's instructions, the rules, and its brief's line.
func (c *coordinator) brief(p *planned, profile turn.TaskProfile) string {
	brief := turn.Brief{Objective: p.request.Objective, TimeLimitSeconds: int64(p.budget.Milliseconds+500) / 1000}
	for _, entry := range p.references {
		brief.References = append(brief.References, contract.DelegatedTaskBriefReference{ID: entry.ID, Label: entry.Label, Kind: entry.Kind, Bytes: int64(entry.Bytes)})
	}
	if p.thread != nil {
		for _, exchange := range p.thread.Exchanges {
			var held contract.DelegatedTaskEarlierWork
			_ = json.Unmarshal(exchange.JSON(), &held)
			brief.EarlierWork = append(brief.EarlierWork, held)
		}
	}
	return turn.ChildPrompt(profile, brief)
}

// childRun is what one run of a child left.
type childRun struct {
	text, progress, failed, streamed string
	questions                        []*runcontext.Value
	paused                           bool
	err                              error
}

// childLink attaches a child's context to its grant, its tool budget and its meter, and hands its
// boundary the parent's source gate (ADR-0006): the child's source calls count against the turn and
// reach the parent's report, as its test calls do.
type childLink struct {
	coordinator *coordinator
	definition  *runcontext.Subagent
	limit       int
	calls       func(*contract.DelegatedTask) int64
	task        *contract.DelegatedTask
	budget      turn.TaskBudget
	m           *meter
	sources     func() *runcontext.SourceGate
	policy      *runcontext.DelegatedPolicy
}

func (l childLink) DelegatedPolicy() *runcontext.DelegatedPolicy { return l.policy }

// ParentSources is the source gate of the run that delegated this one, or nil.
func (l childLink) ParentSources() *runcontext.SourceGate { return l.sources() }

// ParentPrincipal is the principal of the run that delegated this one, or nil (ADR-0029).
func (l childLink) ParentPrincipal() *runcontext.OpenedPrincipal {
	return l.coordinator.parentPrincipal()
}

func (l childLink) Attach(sc *runcontext.SessionContext) {
	sc.TaskDispatchCharge = func(ctx context.Context, kind, role string) error {
		// #304: a request is not sent once the child's provider time is spent.
		if limit := l.m.limit; limit != nil && limit.exhausted() {
			limit.refuse()
			return timeLimitRefusal()
		}
		if kind == "model" {
			return l.coordinator.chargeChild(l.task, l.budget, true)
		}
		if err := l.coordinator.released(ctx); err != nil {
			return err
		}
		if l.definition != nil && l.coordinator.childRuns(l.task.ID) >= int(l.definition.Bounds.AgentRuns) {
			return failure.ToolInput("The declared sub-agent invocation bound was reached.")
		}
		if err := l.coordinator.admitRun(l.task); err != nil {
			return err
		}
		l.coordinator.edit(func() { l.task.Attempts++ })
		return nil
	}

	sc.Execution.ToolAllowance = func() *runcontext.ToolAllowance {
		return &runcontext.ToolAllowance{Used: int(l.calls(l.task)), Limit: int(l.budget.ToolCalls), Scope: "task"}
	}
	l.m.mu.Lock()
	l.m.contexts = append(l.m.contexts, sc)
	l.m.mu.Unlock()
}

// runChild is one run of a child on the adapter, into run.
func (c *coordinator) runChild(ctx context.Context, p *planned, profile turn.TaskProfile, task *contract.DelegatedTask, objective, prompt string, limit int, offered bool, m *meter, run *childRun) error {
	if err := runcontext.RequireOpenedPrincipal(c.parentPrincipal(), c.run.Context); err != nil {
		return err
	}
	var mu sync.Mutex
	emit := func(event contract.RunEvent) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case event.Usage != nil:
			c.usageMu.Lock()
			defer c.usageMu.Unlock()
			c.shared.mu.Lock()
			if parent := c.shared.parent; parent != nil && len(m.contexts) > 0 {
				child := m.contexts[len(m.contexts)-1]
				parent.Execution.MergeChildUsage(child.Execution.State().ID, event.Usage.Usage, delegatedRole(parent.ResolvedPolicy, profile.ID, parent.Subagents))
			}
			c.shared.mu.Unlock()
		case event.ExecutionCheckpoint != nil:
			c.usageMu.Lock()
			defer c.usageMu.Unlock()
			c.shared.mu.Lock()
			if parent := c.shared.parent; parent != nil && event.ExecutionCheckpoint.Checkpoint.Usage != nil {
				parent.Execution.MergeChildUsage(event.ExecutionCheckpoint.Checkpoint.ID, *event.ExecutionCheckpoint.Checkpoint.Usage, delegatedRole(parent.ResolvedPolicy, profile.ID, parent.Subagents))
			}
			c.shared.mu.Unlock()
		case event.OutputGuarded != nil:
			c.shared.mu.Lock()
			parent := c.shared.parent
			c.shared.mu.Unlock()
			if parent != nil && parent.Output != nil {
				parent.Output.Adopt(event.OutputGuarded.Pattern)
			}
			c.deliver(event)
		case event.Guardrail != nil && event.Guardrail.Reason != nil && *event.Guardrail.Reason == "output refused":
			c.deliver(event)
		// ADR-0033: a child runs under the parent's hooks, so what they changed or refused in it is the parent's record too.
		case event.HookApplied != nil, event.Guardrail != nil && event.Guardrail.Reason != nil && *event.Guardrail.Reason == "host hook refused":
			c.deliver(event)
		case event.Message != nil:
			if run.text != "" {
				run.text += "\n\n"
			}
			run.text += event.Message.Text
			run.progress = ""
		case event.MessageProgress != nil:
			run.progress = event.MessageProgress.Text
			run.streamed = event.MessageProgress.Text
			id := task.ID
			c.deliver(contract.RunEvent{MessageProgress: &contract.RunEventMessageProgress{Type: "message_progress", Text: event.MessageProgress.Text, TaskID: &id}})
		case event.Guardrail != nil && event.Guardrail.Reason != nil && (*event.Guardrail.Reason == "subagent refused" || *event.Guardrail.Reason == "failover refused"):
			c.deliver(event)
		case event.Error != nil:
			run.failed = event.Error.Message
			if event.Error.Failure != nil {
				if held, ok := failure.Read(*event.Error.Failure); ok {
					task.Failure = &held
				}
			}
		case event.BudgetPaused != nil:
			run.paused = true
		case event.Proposal != nil:
			run.questions = append(run.questions, c.proposalQuestion(p, task, event.Proposal))
		case event.Guardrail != nil && event.Guardrail.Tool == "proposal":
			run.questions = append(run.questions, openQuestion("proposal", "The child wrote a proposal, which this conversation does not take; it was not kept.", ""))
		case event.UserQuestion != nil:
			run.questions = append(run.questions, openQuestion("question", questionText(event.UserQuestion.Question), ""))
		}
	}
	calls, tools, err := c.run.Children(ctx, profile, emit)
	if err != nil {
		return err
	}
	binding, id, policy, err := c.childBinding(profile)
	if err != nil {
		return err
	}
	name := binding.ModelName
	if binding.Agent != nil {
		name = binding.Agent.Model
	}
	var projection *runcontext.DelegatedPolicy
	c.shared.mu.Lock()
	parent := c.shared.parent
	c.shared.mu.Unlock()
	role := delegatedRole(c.parentPolicy(), profile.ID, c.run.Subagents)
	if parent != nil {
		role = delegatedRole(parent.ResolvedPolicy, profile.ID, parent.Subagents)
		projection, err = parent.DelegatedPolicy(role, id, name)
	} else if c.run.Context != nil && c.run.Context.Execution != nil && c.run.Context.Execution.Policy != nil {
		projection, err = runcontext.RestoredDelegatedPolicy(c.run.Context.Execution, role, id, name)
	}
	if err != nil {
		return err
	}
	c.childMu.Lock()
	c.models[task.ID] = name
	c.childMu.Unlock()
	var hosts []runcontext.HostTool
	if offered {
		hosts = c.childHostTools(profile)
		if p.subagent != nil {
			hosts = nil
			tools = nil
			for _, tool := range c.run.HostTools {
				name := tool.Name
				if tool.Source != nil {
					name = runcontext.WireName(tool.Source.ID, tool.Name)
				}
				if slices.Contains(p.subagent.Tools, name) {
					hosts = append(hosts, tool)
				}
			}
		}
	} else {
		tools = nil
	}
	if c.run.Agent == nil && limit < 1 {
		return failure.Err("request-limit", "context", "not-started")
	}
	// ADR-0029: under a delegation a child runs only with the link the issuing host narrowed for it,
	// verified here and at its opening. A child it cannot have is refused by name and recorded; nothing
	// of it starts.
	childPrincipal, refused, err := c.narrowedChild(ctx, task, profile.ID, hosts)
	if err != nil {
		return err
	}
	if refused != nil {
		detail := runcontext.PrincipalRefusalDetail(turn.DelegateTool, *refused)
		reason := "delegation refused"
		c.deliver(contract.StampEvent(contract.RunEvent{Guardrail: &contract.RunEventGuardrail{Type: "guardrail", Tool: turn.DelegateTool, Action: "refused", Detail: detail, Reason: &reason, Refusal: refused.Contract(), Principal: c.parentPrincipal().Record.Contract()}}))
		held := failure.New("permission", "tool", "not-started")
		held.Detail = &detail
		run.failed = detail
		c.edit(func() { task.Failure = &held })
		return nil
	}
	input := &runcontext.Input{Principal: childPrincipal, Objective: objective, Chat: c.chat.ChildScope(p.visible), Link: childLink{coordinator: c, definition: p.subagent, limit: limit, calls: c.toolCalls, task: task, budget: p.budget, m: m, sources: c.parentSources, policy: projection}}
	if c.run.Agent == nil {
		cap := min(limit, runcontext.MaxTurns)
		input.RequestCap = &cap
	}
	if parent := c.run.Context; parent != nil {
		input.ConnectionRevisions = parent.ConnectionRevisions
		input.Configuration, input.Phase, input.ArtifactProposals, input.Memory, input.Runtime, input.Authorize, input.Connection =
			parent.Configuration, parent.Phase, parent.ArtifactProposals, parent.Memory, parent.Runtime, parent.Authorize, parent.Connection
	}
	runcontext.ChildPersistence(c.run.Context, input, task.ID)
	child := *c.run
	if projection != nil {
		child.Thinking = ""
	}
	child.ModelName = name
	if c.run.Agent != nil {
		child.Model = nil
		child.Agent = c.childAgent(task, name, m, binding.Agent, p.subagent)
	} else {
		adapter.BindPhysicalModel(&child, c.childPhysicalModel(task, p.budget, m, binding.Model))
	}
	// The child is admitted as its resolved role, not the parent's author. Its own
	// binding keeps the coordinator's accounting wrappers through adapter admission.
	child.Wire = binding.Wire
	child.Capabilities = binding.Capabilities
	if policy != nil {
		child.Policy, child.PolicyProject = policy, nil
		child.TaskClass, child.Critic, child.CriticProject, child.CriticReasoning = "", "off", "", ""
		input.Connection = id
		child.PolicyConnections = map[string]adapter.PolicyConnection{}
		bindings := map[string]adapter.PolicyConnection{}
		parentID := c.run.ModelName
		if c.run.Agent != nil {
			parentID = c.run.Agent.Model
		}
		if c.run.Context != nil && c.run.Context.Connection != "" {
			parentID = c.run.Context.Connection
		}
		bindings[parentID] = adapter.PolicyConnection{ModelName: c.run.ModelName, Wire: c.run.Wire, Model: c.run.Model, Agent: c.run.Agent, Capabilities: c.run.Capabilities}
		for id, bound := range c.run.PolicyConnections {
			bindings[id] = bound
		}
		for id, bound := range bindings {
			if bound.Agent != nil {
				bound.Agent = c.childAgent(task, bound.Agent.Model, m, bound.Agent, p.subagent)
			} else {
				bound = adapter.BindPolicyPhysicalModel(bound, c.childPhysicalModel(task, p.budget, m, bound.Model))
			}
			child.PolicyConnections[id] = bound
		}
		var requests *int
		if concurrency, ok := policy["concurrency"].(map[string]any); ok {
			capacity := int(concurrency["requests"].(float64))
			requests = &capacity
		}
		child.Models = func() (runcontext.RunModels, error) {
			return runcontext.RunModels{Critic: name, Child: name, ConcurrentRequests: requests}, nil
		}
	}
	child.Gate = calls
	child.Tools = tools
	child.HostTools = c.wrapHostTools(hosts, task, &p.budget)
	child.Prompt = prompt
	child.TestPrompt = ""
	child.Purpose = ""
	child.AllowConversation = true
	child.Interactive = true
	child.Review = nil
	child.Critic = "off"
	child.Cases = nil
	// ADR-0009: a child is handed no skills; it inherits none of the parent's loaded set.
	child.Skills = nil
	child.Subagents = nil
	child.ChildDefinition = p.subagent
	if p.subagent != nil {
		for _, skill := range c.run.Skills {
			if slices.Contains(p.subagent.Skills, skill.ID) {
				child.Skills = append(child.Skills, skill)
			}
		}
		budget, _ := child.Policy["budget"].(map[string]any)
		if budget == nil {
			budget = map[string]any{}
		}
		budget["maxInputBytes"] = float64(p.subagent.Bounds.Bytes)
		budget["toolResultBytes"] = float64(p.subagent.Bounds.ResultBytes)
		if !c.taskStepsEnabled() {
			// #304: in a task-steps run the sub-agent's time bound is the child's provider time (limitClock), not the
			// engine's turn wall clock, whose expiry inside a durable commit would close the whole run.
			budget["turnMilliseconds"] = float64(p.subagent.Bounds.Milliseconds)
		}
		child.Policy["budget"] = budget
	}
	child.Context = input
	child.Children = nil
	child.BeforeRuntimeCall = func(context.Context, string) error { return c.claimTool(task, &p.budget) }
	child.Emit = emit
	return c.inner.Run(ctx, &child)
}

// childHostTools are the parent's host tools a child of profile is offered (childOffer): those with
// no interaction whose delegation member is a capability the profile lists.
func (c *coordinator) childHostTools(profile turn.TaskProfile) []runcontext.HostTool {
	var out []runcontext.HostTool
	for _, tool := range c.run.HostTools {
		if tool.Interaction != "" || tool.Delegation == "" {
			continue
		}
		for _, capability := range profile.Capabilities {
			if capability == tool.Delegation {
				out = append(out, tool)
				break
			}
		}
	}
	return out
}

// proposalQuestion keeps a document a child proposed in the chat's ledger for the parent to read
// (agent#16): never applied or shown for review.
func (c *coordinator) proposalQuestion(p *planned, task *contract.DelegatedTask, proposal *contract.RunEventProposal) *runcontext.Value {
	document, _ := runcontext.ParseJSON(mustJSON(proposal.Document))
	unknowns := runcontext.Array()
	for _, unknown := range proposal.Unknowns {
		unknowns.Append(runcontext.String(unknown))
	}
	kept, err := c.ledger.Retain(runcontext.Document{ID: "task-proposal-" + task.ID, Kind: "tool", Label: "Document proposed by delegated task “" + task.Title + "”",
		Value: runcontext.ObjectOf("document", document, "unknowns", unknowns)}, false)
	if err != nil || kept == nil {
		return openQuestion("proposal", "The child proposed a document. It was not applied or shown for review, and the retained-context bound left no room to keep it.", "")
	}
	c.chat.Reveal(p.visible, kept.ID)
	return openQuestion("proposal", "The child proposed a document. It was not applied or shown for review: read it with read_window at ref, and propose it yourself if it should be.", kept.ID)
}

// taskDelegationTool uses the original registered writer action. Native execution normalizes it
// before release; model execution runs through the same bounded batch path as delegate_tasks.
func (c *coordinator) taskDelegationTool(native bool) (runcontext.HostTool, error) {
	binding := c.run.Context.Persistence
	return binding.Writer.TaskDelegationTool(*binding, func(ctx context.Context, request contract.DelegatedTaskRequest) (runcontext.ToolResult, error) {
		if native {
			return runcontext.ToolResult{}, failure.Authored("configuration", "delegate_plan_steps ends the parent's invocation; no child can run inside the held native account.", "desk")
		}
		c.taskActionMu.Lock()
		defer c.taskActionMu.Unlock()
		tasks, err := c.runBatch(ctx, request)
		if err != nil {
			return runcontext.ToolResult{}, err
		}
		if err = ctx.Err(); err != nil {
			return runcontext.ToolResult{}, failure.Cancelled
		}
		answered := c.batchAnswer(tasks)
		c.batchMu.Lock()
		for _, held := range c.pending {
			_ = c.chat.KeepResult(held.key, held.kept)
		}
		c.pending = nil
		c.batchMu.Unlock()
		return answered, nil
	})
}
func (c *coordinator) bindTaskDelegation(ctx context.Context, request contract.DelegatedTaskRequest, tasks []*contract.DelegatedTask) error {
	if c.run.Context == nil || c.run.Context.Persistence == nil {
		return nil
	}
	binding := c.run.Context.Persistence
	return binding.Writer.BindTaskDelegation(ctx, *binding, request, tasks)
}
