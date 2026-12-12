import type { Language } from './host'
/**
 * The engine contract, as ADR-0001 writes it.
 *
 * An engine is a module the page loads for one session. It receives everything
 * the desk has already decided — the runtime's prompt, the runtime's own tool
 * definitions, a bound `callTool`, the relay's base URL, the tier, an abort
 * signal — and returns a stream of events. Accept and Reject are the desk's
 * actions on the proposal, not engine calls.
 *
 * **Deliberately smaller than any framework's API.** What a framework offers
 * beyond this — its own approval pause, its own memory, its own file tools —
 * stays inside its adapter or is not used. That is the whole point of the slot:
 * the desk's promises are held below the loop, so swapping the loop changes
 * none of them.
 *
 * **`Engine`, not `AssistantEngine`.** The ADR writes the interface as
 * `AssistantEngine`, and this page already spells `AssistantEngine` as the
 * *identifier* a `desk.json` may name (`config/deskConfig.ts`). One name with
 * two meanings in one page is worse than a deviation recorded here: the id
 * keeps the name it has in configuration, and the adapter is `Engine`.
 *
 * **The session carries capabilities and never addresses.** `callTool` is a
 * function with no other member, so an engine cannot reach the transport the
 * ToolGate sits on, cannot open a second one, and cannot call a tool by any
 * route the gate does not see. `model.call` is the same shape for model
 * traffic. The member set is asserted whole in
 * `assistant/enforcement.test.ts`, because the guarantee is "there is nothing
 * else here" rather than "the obvious escape hatch is absent".
 *
 * **`model` is a capability, not a base URL — a deliberate deviation from
 * ADR-0001's contract sketch**, which wrote
 * `model: { family, baseUrl, model }` with `baseUrl` "the chassis relay". The
 * relay used to authenticate with this chassis' session token in the query, so
 * a `baseUrl` an engine could read was **this desk's credential in the engine's
 * hands** — an adapter holding it could open `/ws?token=…` itself with
 * `globalThis.WebSocket` and drive a third, ungated MCP connection.
 *
 * **That reading of the deviation is out of date, and the deviation stands.**
 * No address is a credential any more: the session id is held by the page and
 * sent on a header, so `/ws` spelled by page code is just a URL. Withholding it
 * was never the load-bearing part in any case — the id lives in
 * `sessionStorage`, which is same-origin readable, so an adapter that wanted it
 * could always have read it. What the capability actually buys is that the desk
 * decides **what** an engine can reach — one mount point, a validated path
 * suffix, no header outside the relay's own allow-list — rather than handing
 * over an address and hoping. So the engine is still handed no URL:
 * `model.call(suffix, init)` is a capability the desk binds, and it is the only
 * way an engine reaches a model at all.
 *
 * **What holds that, and what does not.** The member set below is asserted
 * whole, so an engine is *handed* nothing but the capability. It is not
 * prevented from reaching a global: in production an engine runs with the real
 * `fetch` and the real `WebSocket`, and one that spelled `/ws` itself would be
 * admitted on the session this page holds, which page code can read out of
 * `sessionStorage` exactly as it could once read the token there. The sealed
 * globals belong to the conformance suite, which runs every engine's leg with
 * `fetch`, `WebSocket`, `XMLHttpRequest` and `EventSource` replaced by throwing
 * sentinels — so an engine that reaches for one **fails the suite**. That is
 * regression coverage, not runtime isolation: an engine opening its own
 * connection is a bug this repository catches before it ships, not one the
 * running desk prevents.
 *
 * The conformance session holds that structurally rather than by inspection:
 * every leg runs with `fetch`, `WebSocket`, `XMLHttpRequest` and `EventSource`
 * replaced by throwing sentinels for the duration of the engine's run, so an
 * engine that reaches for any of them fails the leg. When the `vercel` adapter
 * lands, this capability is what is passed as the provider's `fetch` option,
 * so the shape survives the next chunk.
 */
import type { AssistantEngine, EndpointKind } from './host'
import type { NormalizedThinking } from './thinking'

/** One tool exactly as `tools/list` served it. Nothing is re-declared. */
export interface McpTool {
  _meta?: import('./toolTaxonomy').ToolTaxonomy
  taxonomy?: import('./toolTaxonomy').ToolTaxonomy
  annotations?: ReturnType<typeof import('./toolTaxonomy').taxonomyAnnotations>
  name: string
  description?: string
  inputSchema?: unknown
}

/**
 * One `tools/call` answer, in the shape the wire carries it. A content item is
 * open: beside text parts it may be an image part (`images.ts`).
 */
export interface McpToolResult {
  content?: { type?: string; text?: string; [member: string]: unknown }[]
  isError?: boolean
  structuredContent?: unknown
  /**
   * A host tool with a source only (ADR-0006): the receipt id the source gave for this call (a
   * gateway connection's), carried on the tool_result's source record and never shown to the model.
   */
  receipt?: string
}

/** ADR-0021: one host input offered while a run is in flight. */
export interface EngineInput { steer: { text: string } }

/**
 * The only way an engine reaches the runtime.
 *
 * A function and not an object: an object could grow a member, and the member
 * it would grow is the one that skips the gate.
 */
export type CallTool = (name: string, args: Record<string, unknown>) => Promise<McpToolResult>

/**
 * A tool the **desk** executes on the engine's behalf, beside the runtime's.
 *
 * The runtime's tools reach it over the ToolGate; a host tool never leaves the
 * page — the desk's own code runs it, under the desk's own budgets, and hands
 * the model an `McpToolResult` in the shape a runtime answer takes so an engine
 * treats the two alike. Today these are the research tools: a search and a
 * read through the configured gateway, and a citation into what was read.
 * None of them writes anything, and the slot is a member of the session so a
 * run that hands an engine none is a run in which none exists — an engine
 * cannot reach for one it was not handed, exactly as with `callTool`.
 *
 * The schema is the desk's, written in the subset every family's wire carries
 * (an object of string and integer properties, `required`, and nothing else),
 * so the narrowing notice a served schema can earn never fires for one.
 */
export interface HostTool {
  taxonomy?: import('./toolTaxonomy').ToolTaxonomy
  taxonomyLimit?: import('./toolTaxonomy').TaxonomyLimit
  annotations?: ReturnType<typeof import('./toolTaxonomy').taxonomyAnnotations>
 /** Host-authenticated artifact observations from the actual result; never model narration. */
 artifacts?:(result:McpToolResult,args:Record<string,unknown>)=>import('./storage/writer').ArtifactObservation[]

  /** Context retention is independent of topic, provider and action permissions. */
  contextPolicy?: import('./context/toolPolicy').ContextToolPolicy
  /** Host-declared effect, never supplied by model arguments. */
  effect?: 'read' | 'proposal' | 'workflow' | 'memory' | 'plan'
  /** Desk interaction; adapters pause before returning any user answer. */
  interaction?: 'question' | 'delegation'
  /** Explicit read-only capability offered to children; absent means parent-only. */
  delegation?: 'read' | 'research'
  /** Host-owned presentation, frozen when this tool is offered; never model arguments. */
  presentation?: { provider: string }
  /**
   * Where the tool comes from, for a tool a source outside the host serves (ADR-0006, `toolSources.ts`):
   * a gateway connection, a public MCP server or a tool the person created. The host still executes
   * it; the package maps its name to a wire-safe one, frames its description, holds it to its source's
   * bounds and reports it by source.
   */
  source?: import('./toolSources').ToolSource
  /** What a call of a tool with a source may do (ADR-0006): `act` unless the host declares otherwise. */
  effectClass?: import('./toolSources').EffectClass
  /** Whether each call needs the person's approval; by effect class where absent (`act` needs it). */
  approval?: import('./toolSources').Approval
  /**
   * The host's approval policy for a tool with a source whose calls need approval (ADR-0006,
   * ADR-0008): asked at each call with the call (`ApprovalRequest`: the wire name, the tool's own
   * name, its source record and a copy of its arguments) and answering at once, never waiting for the
   * person: `allow` runs the call, `refuse` refuses it, `ask` pauses the run (`approval_requested`)
   * until the person's decision continues it. Absent, every such call asks. The package holds no grant.
   */
  approve?: import('./toolSources').ApprovalPolicy
  name: string
  description: string
  inputSchema: unknown
  /**
   * `callId` is the id the call's `tool_call` and `tool_result` events carry, where the run's events
   * carry one (an interactive run's); the boundary keys a tool with a source's receipt and proposal
   * marks by it (ADR-0006).
   */
  execute: (args: Record<string, unknown>, signal: AbortSignal, callId?: string) => Promise<McpToolResult>
}

/**
 * What an engine may put in one model request, and the whole of it.
 *
 * A body, a signal, and headers the **protocol** needs. There is no URL member
 * because the address is the desk's, no method because every call on both wire
 * formats is a POST, and no credential because the page holds none.
 */
export interface ModelRequest {
  /** Protocol headers only. Anything outside the relay's allow-list is dropped. */
  headers?: Record<string, string>
  /**
   * `POST` where it is absent, which is what every model call is.
   *
   * **A closed pair rather than any method a caller names.** The relay
   * forwards the method verbatim, so an open member would let whoever holds a
   * capability ask the configured endpoint to *do* something nobody wrote
   * down, with the machine-held credential attached — the same argument that
   * makes the path's colon methods a closed list. `GET` is here because each
   * protocol's model listing is one, and the listing goes over this capability
   * for the reason everything else does: the page names a suffix, and the desk
   * builds the address.
   */
  method?: 'GET' | 'POST'
  /**
   * Required, because every model call has one. A `GET` states the empty
   * string and the desk sends none: `fetch` refuses a body on a `GET`, and an
   * optional member here would make a body something a caller could forget on
   * a `POST` rather than something it must decide.
   */
  body: string
  signal?: AbortSignal
}

/**
 * The only way an engine reaches a model.
 *
 * `suffix` is a path suffix — `chat/completions`, `v1/messages` — held to the
 * relay's own segment rule. It is not a URL and it may not carry a query of its
 * own: the desk builds the address, and the relay attaches the model credential
 * on the far side.
 */
export type ModelCall = (suffix: string, request: ModelRequest) => Promise<Response>

declare const requestSessionBoundary: unique symbol

/** Host-owned recording output, separate from raw model-policy declarations. */
export interface CorpusOutput {manifest:import('./corpus').CorpusManifest;guard:import('./corpus').CorpusRedactor;sink:import('./corpus').CorpusSink}

export interface AssistantSession {
  /** A resolved RequestSession carries the incompatible side of this private brand. */
  readonly [requestSessionBoundary]?:never
  /** ADR-0021: the host-owned in-flight input queue. Hosts append; engines drain at request boundaries. */
  input?: EngineInput[]
  /** ADR-0022: opt this run into a redacted evaluation-corpus recording. */
  record?: true
  /** Host-owned destination and the opened output guard for an opted-in recording. */
  corpus?: CorpusOutput
  /** Host-only route preference; policy must explicitly enable routing. */
  route?:import('./turnRoute').RouteSelection
  routeFacts?:Pick<import('./turnRoute').RouteFacts,'mode'|'attachments'|'artifact'>
  policy?: import('./policy').PolicyLayer
  policyProject?: import('./policy').PolicyLayer
  taskClass?: import('./policy').TaskClass
  paceUsed?: import('./policy').PaceUsed
  /** Host-connected model IDs available to this run. */
  policyConnections?: Record<string, import('./policy').PolicyConnection>
  policyRequests?: number

  /** Shared, provider-independent context policy and current scoped source copies. */
  context?: import('./context/session').ContextInput
  /** Test design proposes reviewed cases rather than a replacement pack. */
  purpose?: 'test-design' | 'brief' | 'graph'
  /** Reply language captured for this turn; wire keys and source quotations remain exact. */
  replyLanguage?: Language
  /** The runtime's prompt text, from `prompts/get`. */
  prompt: string
  /**
   * The runtime's **testing** prompt, for the refutation pass, or `''`.
   *
   * A second string rather than a capability, and read where the session's
   * other prompt is read: an engine cannot ask the runtime for a prompt —
   * `callTool` is the whole of its reach and `prompts/get` is not a tool — and
   * giving it one would be a second door beside the gate. Empty where the
   * runtime advertises no `test_pack`, or where no critic will run; a critic
   * with no testing prompt does not run (`criticCannotRun`).
   */
  testPrompt: string
  /** Permit a prose-only clarification; proposals still require the same explicit fenced envelope. */
  allowConversation?: boolean
  /**
   * The persona a conversation run opens with (agent#412): absent is the Desk's own and `'host'` a short neutral
   * line, for a host whose assistant does something else. The host's identity and rules go in `projectInstructions`;
   * the data rule and the layers are unchanged. A delegated child inherits it. Any other value is refused at open.
   */
  persona?: import('./engines/contract').Persona
  /**
   * Built-in tool families the run does not offer (agent#413): `edits`, `remember`, `review`, `plan`, `budget`. A call to
   * a tool left out is refused as an unoffered one; `plan` also leaves out the TASK EXECUTION paragraph, and without
   * `budget` a run at its request limit pauses as it does when an increase is refused. Unknown names are refused at
   * open; nothing named is today's offer. `history` (agent#430) leaves `list_context`, `read_context`, `read_window` and
   * `search` out of the author's offer only, refused with the left-out reason: a delegated child and the critic keep
   * their readers, and previews, overflow and compaction notices and the chat index still point at a reader, so it
   * suits a host whose whole chat fits in the prompt. Since agent#449 each of the four readers may also be named
   * by itself and is then left out as the family leaves it out; the chat index names only the readers the author is
   * offered, and naming the family with a reader is the family.
   */
  leaveOutTools?: readonly import('./engines/contract').LeaveOutName[]
  /** Optional presentation events; adapters without them still deliver final messages. */
  interactive?: boolean
  /**
   * The run's word on the critic (ADR-0010, `criticSwitch.ts`): `off`, `auto` or `on`, the person's
   * per-run control. It wins over `criticProject` and the policy table's `criticDefault` (`auto`).
   */
  critic?: import('./criticSwitch').CriticMode
  /** ADR-0010: the project's word on the critic, read where the run states none. */
  criticProject?: import('./criticSwitch').CriticMode
  /**
   * ADR-0010: the critic's reasoning tier, in the enum of the run's capability (a thinking tier on the
   * model capability, an effort on the agent capability). Absent, the author's tier; lower than the
   * author's is the host's explicit choice, honoured and recorded.
   */
  criticReasoning?: import('./criticSwitch').CriticTier
  /** ADR-0010: the run works on a pack that already exists; under `auto` its proposal is reviewed. */
  existingPack?: boolean
  /** ADR-0010: a human reviewer is assigned; the critic does not run, whatever the mode. */
  reviewerAssigned?: boolean
  /**
   * Retired in v0.9.1: any presence is refused; use `critic` (`on` or `off`).
   */
  adversarialReview?: boolean
  /**
   * The cases whose outcomes the host declares for the critic to compare
   * (agent#10): the pack's saved tests and any the request declares, each a row
   * of the runtime's matrix with its `source`. Read closed at the start of the
   * run (`readCriticCases`); a case the reader refuses ends the run before any
   * request.
   */
  criticCases?: import('./refutation').CriticCase[]
  /** The allow-listed tools, exactly as `tools/list` served them. */
  tools: McpTool[]
  /** Bound through the ToolGate. */
  callTool: CallTool
  /** The desk's own tools, executed on the page. Empty where the desk offers none. */
  hostTools: HostTool[]
  /**
   * ADR-0033: the host's hooks before and after a model call and a tool call of a host tool, and at an approval: the
   * host's code, in the host's process. Absent, nothing changes. Before a call a hook may change or refuse it; after a
   * model call and at an approval it may only refuse; after a tool call it may replace the result. A hook that throws refuses.
   */
  hooks?: import('./hooks').HostHooks
  /**
   * The skills the host declares for the run (ADR-0009, `skills.ts`), beside its host tools: each a
   * bundle of instructions from a source, with the digest the person approved (`pinnedDigest`). The
   * package admits each, lists the admitted ones in the system text, and loads one on the model's
   * `load_skill` call; a skill grants no tool. An actual ask_user offer also catalogues the pinned
   * asking-well method; its reserved name permits an explicit host method replacement. An ad hoc delegated
   * child is handed no skills; a declared subagent is handed exactly its definition's skills.
   */
  skills?: import('./skills').SkillDeclaration[]
  subagents?: import('./subagents').SubagentDeclaration[]
  childDefinition?: import('./subagents').Subagent
  /**
   * A capability and a name. No address, and no credential. `capabilities`:
   * members of the endpoint's own capability record where the host has them on
   * the session (agent#4), over its `endpointCapabilities` answer and the
   * family's default record.
   */
  model: { family: EndpointKind; model: string; call: ModelCall; capabilities?: Partial<import('./capabilities').ModelCapabilities> }
  /**
   * The tier, **normalized by the desk** — the tier the file asked for, the
   * wire members that expresses on this endpoint's family, and the state the
   * session starts in.
   *
   * ADR-0001: *"the tier maps to provider parameters in one desk-owned table,
   * per endpoint family, and the engine receives the normalized result."* So an
   * engine puts `wire.members` on the request and never decides what `on` means
   * for an endpoint; the table, the dialect fallback between the two Anthropic
   * spellings and the two states a tier cannot express are `assistant/thinking.ts`.
   */
  thinking?: NormalizedThinking
  signal: AbortSignal
}

/**
 * What an engine may say. The ADR's union, verbatim.
 *
 * `guardrail` is on it because the pane renders one stream; the events
 * themselves are emitted by the **desk's** gate rather than by an engine, and
 * the runner interleaves them. An engine that emitted its own would be
 * reporting on a guard it does not hold.
 */
export type AssistantEvent = ({version?:1|2|3} & AssistantEventBody)
type AssistantEventBody =
  | import('./repeatTools').RepeatDetected
  | ({type:'plan_revised';execution:string}&import('./execution/plan').PlanRevision)
  | ({type:'plan_drift_decided';execution:string}&import('./execution/plan').PlanDecision)
  | {type:'plan_departed';execution:string;revision:string;acceptedRevision:string;explanation:string;departures:import('./execution/plan').Departure[]}
  | ({type:'plan_completion_refused';execution:string}&import('./execution/plan').PlanRefusal)
  | {type:'approval_requested';purpose:'plan-drift';callId:string;plan:{execution:string;revision:string;candidateRevision:string;explanation:string;departures:import('./execution/plan').Departure[]}}
  | {type:'execution_checkpoint'; durable?:boolean; checkpoint:import('./execution/state').ExecutionCheckpoint}
  | {type:'budget_paused'; checkpoint:import('./execution/state').ExecutionCheckpoint}
  | {type:'compacted';turns:number;bytes:number;digest:string;mode:'index'|'summary'}
  | {type:'steered';bytes:number;atRequest:number}
  /**
   * ADR-0008: an act call paused for the person's decision, in place of its `tool_call`: never run,
   * written into the checkpoint's `approval`; the run then ends paused. Carried on the host's stream.
   */
  | { type: 'approval_requested'; purpose?:'tool-call'; runtime?:import('./runtimeActions').RuntimeApprovalBinding; callId: string; name: string; tool: string; source: import('./toolSources').SourceRecord; args: Record<string, unknown>; /** The text that runs, where args cannot say it (#275): a host renders `approvalShownArguments`. */ request?: string }
  /**
   * ADR-0009: a skill loaded by the model's `load_skill` call, between that call and its result: the
   * skill as a load names it (never its instructions) and its bytes. Carried on the host's stream.
   */
  | { type: 'skill_loaded'; skill: import('./skills').LoadedSkill; bytes: number }
  /** ADR-0009: a skill dropped by the model's `unload_skill` call, by its id. */
  | { type: 'skill_unloaded'; id: string }
  | { type:'edit_applied';document:string;line:number;bytes:number;valid:true }
  | { type:'edit_refused';document?:string;reason:string }
  | import('./records').ExportWritten
  | { type: 'memory_proposed'; memory: import('./memories').Memory }
  | { type: 'memory_recalled'; ids: string[]; digests: string[]; bytes: number }
  | { type: 'policy_resolved'; members: import('./policy').PolicyMembers }
  | {type:'route_decided'|'route_widened';route:import('./turnRoute').TurnRoute}
  | { type: 'connection_switched'; role:string; from:string; to:string; reason:import('./policy').FailoverClass }
  | { type: 'usage'; usage:import('./execution/state').UsageLedger }
  | {type:'recorded';id:string;bytes:number}
  | { type: 'retry'; attempt: number }
  | { type: 'response_recovery' }
  | { type: 'delegation_requested'; callId?:string; subagent?: import('./subagents').SubagentRecord; request: import('./delegationContract').DelegationRequest }
  | { type: 'delegated_task'; subagent?: import('./subagents').SubagentRecord; provider?: import('./policy').ProviderRecord; task: import('./delegationContract').DelegatedTask; principal?: import('./principal').PrincipalRecord }
  | { type: 'user_question'; id: string; question: import('./questions').UserQuestion }
  | { type: 'reasoning'; text: string; done: boolean }
  /**
   * The model's own prose in its final turn, outside the proposal fence: what
   * it said to the person, as it said it. Never written by the desk, and absent
   * where the model wrote nothing but the fence.
   */
  | { type: 'message'; text: string }
  /** ADR-0033: a host hook changed what passed one of its points; the digest of what passed instead. Event 3. */
  | { type: 'hook_applied'; point: import('./hooks').HookPoint; action: 'changed'; digest: string; tool?: string; callId?: string }
  | { type: 'output_guarded'; where: import('./outputGuard').OutputWhere; pattern: string; action: 'redact'|'refuse' }
  /**
   * The prose so far, whole each time. `taskId` (agent#16): a delegated child's prose so far, under its
   * task; absent, the run's own answer.
   */
  | { type: 'message_progress'; text: string; taskId?: string }
  /**
   * `origin` `harness` on a call the harness made itself, not the model: the
   * critic pass's own comparison of a declared case (agent#10 review row 8).
   */
  | { type: 'tool_call'; callId?: string; name: string; args: unknown; presentation?: { provider: string }; origin?: 'harness'; source?: import('./toolSources').SourceRecord; principal?: import('./principal').PrincipalRecord }
  | { type: 'tool_result'; callId?: string; name: string; isError: boolean; text: string; structured?: unknown; origin?: 'harness'; source?: import('./toolSources').SourceRecord; proposed?: true; principal?: import('./principal').PrincipalRecord }
  /**
   * `rewrote` and `refused` are the ToolGate's, on the wire. `narrowed` is the
   * desk's own report on the **contract it showed the model**: on a wire whose
   * schema dialect cannot carry a keyword the runtime served, one line per tool
   * that lost something, before the model is asked anything. It is not a guard
   * that fired — nothing was stopped — but it is the same kind of sentence: the
   * desk saying what it did rather than leaving it to be discovered.
   */
  | { type: 'guardrail'; tool: string; action: 'rewrote' | 'refused' | 'narrowed'; detail: string; reason?: 'approval refused' | 'host hook refused' | 'plan update refused' | 'approval pending' | 'approval stale' | 'skill withheld' | 'skill budget' | 'review refused' | 'policy refused' | 'pace warning' | 'subagent withheld' | 'memory refused' | 'edit refused' | 'subagent refused' | 'compaction refused' | 'output refused' | 'records expired' | 'identity changed' | 'approval downgraded' | 'steer refused' | 'failover refused' | 'record refused' | 'record version unsupported' | 'record member unsupported' | 'delegation refused'; refusal?: import('./principal').PrincipalRefusal; principal?: import('./principal').PrincipalRecord; callId?: string }
  | { type: 'thinking_unavailable'; detail: string }
  /**
   * `cases` and `incomplete` where the host declared cases (agent#10): each
   * comparison of a declared outcome with the runtime's, and the cases nothing
   * compared, each of which leaves `refuted` true. `figures`: what the critic cost.
   */
  | ({ type: 'critique'; provider?: import('./policy').ProviderRecord; refuted: boolean; checks: { tool: string; status: string }[]; text: string; cases?: import('./refutation').CaseComparison[]; incomplete?: string[]; figures?: import('./refutation').CriticFigures } & Partial<import('./records').RecordMembers>)
  /**
   * ADR-0010: the critic's decision, once per run, where the critic would start (before its critique)
   * or where it is skipped: the mode, whether it ran, why, its tier and, under `auto`, the trigger.
   */
  | ({ type: 'critic_decided' } & import('./criticSwitch').CriticDecision)
  /** `note` where something that ran after the proposal existed did not finish. */
  | { type: 'proposal'; edits?:import('./edits').Edit[]; document: unknown; unknowns: string[]; digest?:string; critique?: { refuted: boolean; incomplete?: string[] }; note?: ProposalNote }
  | { type: 'error'; message: string; failure?: import('./failures').AIFailure }
  | { type: 'end' }

/**
 * Something that ran after the proposal existed did not finish
 * (`refutation.ts`, `proposalNote`): its failure, classified, and a
 * host-authored sentence. The proposal is delivered all the same, with no
 * `critique`. `critic-unfinished`: the critic started and did not finish.
 * `turn-unfinished`: a proposal made through `propose_pack`, and a later
 * request of the turn failed, so nothing after the proposal ran.
 */
export interface ProposalNote {
  kind: 'critic-unfinished' | 'turn-unfinished'
  message: string
  failure: import('./failures').AIFailure
  /** On `critic-unfinished`: what the critic cost before it stopped (agent#10). */
  figures?: import('./refutation').CriticFigures
}

export type AgentAssistantSession = Omit<AssistantSession, 'model' | 'thinking'> & {
  agent: { family?: import('./policy').ProviderFamily; tiers?: Record<'low'|'medium'|'high',string>; model: string; run: import('./agent').AgentRun }
  effort?: import('./agent').CodexEffort
}
export type EngineSession = AssistantSession | AgentAssistantSession

/**
 * Internal request boundary. Operational inputs are explicitly selected; every
 * resolved value is reached through the incompatible branded value view. Adding
 * a host member cannot silently extend the request-builder surface.
 */
type RequestBoundary = {readonly [requestSessionBoundary]:'resolved'}
/** Only these operational inputs survive admission; future host members stay absent. */
export type RequestOperations = Pick<AssistantSession,'input'|'prompt'|'testPrompt'|'purpose'|'replyLanguage'|'allowConversation'|'persona'|'interactive'|'callTool'|'signal'> & {
 context?:Pick<import('./context/session').ContextInput,'currentRequest'|'currentState'|'phase'|'objective'|'artifactProposals'>
}
export interface RequestValueView {
 readonly [requestSessionBoundary]:'values'
 readonly member:(name:string)=>import('./policy').PolicyMember|undefined
 readonly tools:AssistantSession['tools']
 readonly hostTools:AssistantSession['hostTools']
 /** agent#430: every host tool the run holds, the history readers its host left out of the author's offer among them: what the critic's readers are drawn from, and a dispatch looks a name up in once its phase offered it. */
 readonly servedHostTools:AssistantSession['hostTools']
 readonly provider:import('./policy').ProviderRecord
 readonly sameBinding:(role:string)=>boolean
 readonly allowsTool:(name:string,kind:'runtime'|'host',phase:'author'|'critic'|'reformat')=>boolean
}
export interface RequestModelValues extends RequestValueView {
 readonly model:{family:EndpointKind;model:string;call:ModelCall}
 readonly capabilities:import('./capabilities').ModelCapabilities
 readonly reasoning?:NormalizedThinking
 readonly forRole:(role:string)=>RequestModelValues
 readonly withModel:(name:string)=>RequestModelValues
}
export interface RequestAgentValues extends RequestValueView {
 readonly agent:{family?:import('./policy').ProviderFamily;tiers?:Record<'low'|'medium'|'high',string>;model:string;run:import('./agent').AgentRun}
 readonly reasoning?:import('./agent').CodexEffort
 readonly forRole:(role:string)=>RequestAgentValues
}
export type RequestAssistantSession = RequestOperations & RequestBoundary & {readonly values:RequestModelValues}
export type RequestAgentAssistantSession = RequestOperations & RequestBoundary & {readonly values:RequestAgentValues}
export type RequestSession = RequestAssistantSession|RequestAgentAssistantSession
export type RequestSessionFor<T extends EngineSession> = T extends AgentAssistantSession ? RequestAgentAssistantSession : RequestAssistantSession

export interface Engine {
  readonly id: AssistantEngine
  start(session: EngineSession): AsyncIterable<AssistantEvent>
}
