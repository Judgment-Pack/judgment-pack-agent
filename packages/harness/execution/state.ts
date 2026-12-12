import {validRepeatTools,validRepeatRecordCustody,type RepeatTools} from '../repeatTools'
import {validTurnRoute,type TurnRoute} from '../turnRoute'
import {validRuntimeBinding} from '../runtimeActions'
import {validUsageJournal,type UsageBudgetJournal} from '../storage/usageJournal'
import {validRecordedStep} from './planActions'
import {planStepId,validPlanState,type PlanState} from './plan'
import {validDurable} from '../storage/durable'
import {validHandoff} from '../storage/handoff'
import {mutateCheckpoint} from './mutation'
import {checkRecord} from '../recordReader'
import {validPrincipalRecord,type PrincipalRecord} from '../principal'
import {validOutputCounts,type OutputCounts} from '../outputGuard'
import {validDraft,type DraftCheckpoint} from '../edits'
import { validMemories, type Memories } from '../memories'
import {validSubagentRecord} from '../subagents'
import {readCompletion,type ModelCompletion} from '../completion'
import {AIFailureError,failure,readFailure,type AIFailure} from '../failures'
import type {McpToolResult} from '../engine'
import {MAX_TURNS} from '../engines/contract'
import {utf8Bytes} from '../context/policy'
import {validCriticRecord,type CriticRecord} from '../criticSwitch'
import {canonicalJSON} from '../context/chat'
import {CHECKPOINT_SCHEMA,PROVENANCE_SCHEMA,recordDigest,validRecordHeader,sha256} from '../records'

export const REQUEST_INCREMENT = 10
export const MAX_REQUEST_ALLOWANCE = 100
export const MAX_CHECKPOINT_BYTES = 4 * 1024 * 1024
export interface TaskStep {id?:string;step:string;status:'pending'|'in_progress'|'completed'|'not-needed';detail?:string;dependsOn?:string[];budget?:{requests:number};delegation?:import('../subagents').SubagentRecord;origin?:import('./plan').PlanOrigin;evidence?:import('./plan').StepEvidence;notNeededReason?:string}
export interface Operation {id:string;name:string;args:unknown;status:'running'|'complete'|'failed'|'interrupted';result?:McpToolResult}
export interface RetainedEntry {id:string;kind:'history'|'artifact'|'request'|'tool';label:string;value:unknown;valueJSON?:string;revision?:string;bytes:number;digest:string}
/**
 * One model request's row. `attempt`, `failure` and `waitMs` record a request the provider refused and that was
 * retried (engines/vercel/retry.ts): the refused attempt's row carries its failure and the wait before the next, and
 * the attempt that answered carries its number.
 */
export interface CompletionRecord {schema?:typeof PROVENANCE_SCHEMA;version?:1;digest?:string;retainUntil?:string;records?:import("../outputGuard").RecordMarker;request:number;phase:'work'|'synthesis'|'review';result:ModelCompletion;attempt?:number;failure?:AIFailure;waitMs?:number;connection?:string;role?:string}
/**
 * The digest of one request body the adapter sent (ADR-0005): which it was, counted from 1 in the
 * order sent (each model request, a retried attempt its own; on the agent wire each agent run), and
 * the SHA-256 of its text, lower-case hex. The contract's `provenance.json#/$defs/promptDigest`.
 */
export interface PromptDigest {request:number;sha256:string}
export interface CompactionSummary {digest:string;turns:number;bytes:number;summary:string;digests:string[]}
export interface CompactionReport {mode:'index'|'summary';summaries:CompactionSummary[]}
export interface SteerReport {queued:{text:string;bytes:number}[];delivered:{bytes:number;atRequest:number}[]}
export function validSteers(v:unknown):v is SteerReport{
 return object(v)&&exact(v,['queued','delivered'])&&Array.isArray(v.queued)&&Array.isArray(v.delivered)&&v.queued.length<=256&&v.delivered.length<=256&&v.queued.every(row=>object(row)&&exact(row,['text','bytes'])&&typeof row.text==='string'&&row.text.length>0&&count(row.bytes)&&Number(row.bytes)>0&&utf8Bytes(row.text)===row.bytes)&&v.delivered.every(row=>object(row)&&exact(row,['bytes','atRequest'])&&count(row.bytes)&&Number(row.bytes)>0&&count(row.atRequest)&&Number(row.atRequest)>0)
}
export interface UsageTokens {inputTokens?:number;outputTokens?:number;reasoningTokens?:number;cacheReadTokens?:number;cacheWriteTokens?:number}
export interface UsageRow {source:string;connection:string;role:string;model?:string;requests:number;invocations:number;milliseconds:number;bytes:number;tokens?:UsageTokens}
export interface UsageLedger {rows:UsageRow[]}
/** The most prompt digests a checkpoint keeps, the newest: three attempts at each request of the largest allowance. */
export const MAX_PROMPT_DIGESTS = 300
/** A local execution record, never permissions, evidence approval or private reasoning. */
export interface ExecutionCheckpoint {
 schema?:typeof CHECKPOINT_SCHEMA;digest?:string;retainUntil?:string;records?:import("../outputGuard").RecordMarker;
 durable?:import('../storage/writer').DurableBook;
 usageBudget?:UsageBudgetJournal;
 turnRoute?:TurnRoute;
 repeatTools?:RepeatTools;
 /** ADR-0029: the principal a delegated run acts as and for (checkpoint 4 only). */
 principal?:PrincipalRecord;
 handoff?:import('../storage/handoff').DurableHandoff;
 version:1|2|3|4|5|6|7;id:string;requestKey:string;phase:'plan'|'work';status:'running'|'paused'|'complete'|'stopped';
 unit:'model-requests'|'provider-managed';used:number;limit:number;requestCap?:number;grants:{from:number;to:number;at:string}[];
 plan:TaskStep[];planState?:PlanState;explanation:string;operations:Operation[];
 completions?:CompletionRecord[];
 context:{scope:string;entries:RetainedEntry[]};reason?:string;
 /** agent#7: the turn's experimental_test_cases calls so far, carried as `used` is. */
 testCalls?:number;
 /** agent#18: each delegated child's cost and time, each batch's total and the parent's own, carried as `used` is. */
 delegation?:DelegationFigures;
 /** ADR-0005: the digest of every request body the adapter sent, in order, carried as `used` is. */
 prompts?:PromptDigest[];
 /** ADR-0006: the run report's rows by source, the Runtime's first, carried as `used` is. */
 sources?:SourceFigures[];
 sourceIdentities?:SourceIdentityState[];
 /** ADR-0008: the act call the run paused at for the person's decision, and what became of it. */
 approval?:ApprovalRecord;
 /** ADR-0009: the skills loaded, in load order, carried through a resume (`skills.ts`, SkillGate). */
 skills?:SkillLoad[];
 outputGuard?:OutputCounts;
 memories?:Memories;
 draft?:DraftCheckpoint;
 /**
  * ADR-0010: the critic's decision (`criticSwitch.ts`): written when the run decides, and before that,
  * under auto, when the model's request_review is taken; carried through a resume.
  */
 policy?:import('../policy').PolicyMembers;
 crossProvider?:import('../policy').CrossProvider[];
 compaction?:CompactionReport;
 steers?:SteerReport;
 usage?:UsageLedger;
 childUsage?:{id:string;usage:UsageLedger}[];
 failover?:{role:string;connection:string;consumed:number;history:{from:string;to:string;reason:import('../policy').FailoverClass}[]}[];
 critic?:CriticRecord;
}
export function validCompaction(v:unknown):v is CompactionReport{
 const digest=(x:unknown)=>typeof x==='string'&&/^[a-f0-9]{64}$/.test(x)
 return object(v)&&exact(v,['mode','summaries'])&&['index','summary'].includes(String(v.mode))&&Array.isArray(v.summaries)&&v.summaries.length<=100&&v.summaries.every(row=>object(row)&&exact(row,['digest','turns','bytes','summary','digests'])&&digest(row.digest)&&count(row.turns)&&Number(row.turns)>0&&count(row.bytes)&&Number(row.bytes)>0&&typeof row.summary==='string'&&Array.isArray(row.digests)&&row.digests.length>0&&row.digests.every(digest))
}
/** One loaded skill as the checkpoint keeps it (ADR-0009; `provenance.json#/$defs/skillLoad`). */
export interface SkillLoad {id:string;digest:string;bytes:number;loadedAt:string}
/** The checkpoint's loaded skills, read closed (ADR-0009). */
export function validSkillLoads(value:unknown):value is SkillLoad[]{
 return Array.isArray(value)&&value.length<=64&&new Set(value.map(load=>object(load)?load.id:undefined)).size===value.length&&value.every(load=>object(load)&&exact(load,['id','digest','bytes','loadedAt'])&&typeof load.id==='string'&&/^[A-Za-z][A-Za-z0-9-]{0,23}$/.test(load.id)&&typeof load.digest==='string'&&/^sha256:[0-9a-f]{64}$/.test(load.digest)&&count(load.bytes)&&typeof load.loadedAt==='string'&&Number.isFinite(Date.parse(load.loadedAt)))
}
/**
 * One act call paused for the person's decision (ADR-0008; `checkpoint.json#/$defs/approval`): the
 * call as the model made it, and its state. `asked`: pending, the status paused; `approved`, written
 * and acknowledged before the call runs; `refused`, with the refused result; `executed`, with the
 * result, written and acknowledged before anything else; `answered` once the continuation request
 * carrying the result has been sent.
 */
export interface ApprovalRecord {runtime?:import('../runtimeActions').RuntimeApprovalBinding;/** The model's text, where a Go writer's args cannot say it (#275). */request?:string;callId:string;name:string;tool:string;source:import('../toolSources').SourceRecord;args:Record<string,unknown>;state:'asked'|'approved'|'refused'|'executed'|'answered';decidedAt?:string;note?:string;result?:McpToolResult;marker?:string}
/** The person's decision on a paused act call (ADR-0008; `checkpoint.json#/$defs/approvalDecision`), handed to the run as `context.approval`. */
export interface ApprovalDecision {callId:string;approved:boolean;note?:string;/** The digest of the text the person was shown (#275, `approvalShownDigest`). */shownDigest?:string}
const APPROVAL_STATES=['asked','approved','refused','executed','answered']
const WIRE_NAME=/^[A-Za-z0-9_-]{1,64}$/
/** A source record as an approval carries it, read closed (`tool-offer.json#/$defs/sourceRecord`). */
function validRecord(v:unknown):boolean{
 return object(v)&&exact(v,['kind','id','trust','version','toolListDigest','tool','receipt','identity','identityDigest'])&&['runtime','gateway','mcp','custom','exchange'].includes(String(v.kind))&&typeof v.id==='string'&&/^[A-Za-z][A-Za-z0-9-]{0,23}$/.test(v.id)&&['first-party','connected','public','person'].includes(String(v.trust))&&(v.version===undefined||typeof v.version==='string'&&v.version.length>=1&&v.version.length<=64)&&(v.toolListDigest===undefined||typeof v.toolListDigest==='string'&&/^sha256:[0-9a-f]{64}$/.test(v.toolListDigest))&&(v.tool===undefined||text(v.tool,128))&&(v.receipt===undefined||text(v.receipt,128))&&(v.identity===undefined||object(v.identity)&&exact(v.identity,['kind','label'])&&['person','service','connection'].includes(String(v.identity.kind))&&text(v.identity.label,128)&&v.identity.label.length>=1)&&(v.identityDigest===undefined||typeof v.identityDigest==='string'&&/^sha256:[0-9a-f]{64}$/.test(v.identityDigest))
}
/** The checkpoint's approval, read closed (ADR-0008). */
export function validApproval(v:unknown):v is ApprovalRecord{
 return object(v)&&exact(v,['callId','name','tool','source','args','state','decidedAt','note','result','marker','runtime','request'])&&(v.request===undefined||typeof v.request==='string'&&v.request.length>0&&object(v.source)&&v.source.kind!=='runtime')&&(v.runtime===undefined||validRuntimeBinding(v.runtime)&&object(v.source)&&v.source.kind==='runtime')&&text(v.callId,256)&&v.callId.length>=1&&typeof v.name==='string'&&WIRE_NAME.test(v.name)&&text(v.tool,128)&&v.tool.length>=1&&validRecord(v.source)&&object(v.args)&&APPROVAL_STATES.includes(String(v.state))&&(v.decidedAt===undefined||typeof v.decidedAt==='string'&&Number.isFinite(Date.parse(v.decidedAt)))&&(v.note===undefined||text(v.note,2000))&&(v.result===undefined||object(v.result))&&(v.marker===undefined||typeof v.marker==='string'&&/^[0-9a-f]{32}$/.test(v.marker))
}
/** The person's decision, read closed (ADR-0008), or undefined where it is not one. */
export function readApprovalDecision(v:unknown):ApprovalDecision|undefined{
 if(!object(v)||!exact(v,['callId','approved','note','shownDigest'])||!text(v.callId,256)||v.callId.length<1||typeof v.approved!=='boolean'||v.note!==undefined&&!text(v.note,2000)||v.shownDigest!==undefined&&(typeof v.shownDigest!=='string'||!/^sha256:[a-f0-9]{64}$/.test(v.shownDigest)))return
 return {callId:v.callId,approved:v.approved,...(v.note===undefined?{}:{note:v.note as string}),...(v.shownDigest===undefined?{}:{shownDigest:v.shownDigest as string})}
}
/**
 * The text a host renders for a call held for approval: what the approved call runs (#275). A stored record's
 * args are the parsed form, so where the record keeps the model's text, that is what runs; otherwise it is args'
 * canonical JSON. Takes the checkpoint's approval or an approval_requested event, live or stored.
 * `ApprovalShownArguments` in go/context/sources.go is its twin.
 */
export function approvalShownArguments(asked: { request?: string; args?: Record<string, unknown> }): string {
  return asked.request ?? canonicalJSON(asked.args ?? {})
}
/**
 * What a host binds an approval reference to: the SHA-256 of `approvalShownArguments`' UTF-8 bytes (#275). A digest
 * over args cannot tell 9007199254740992 from 9007199254740993. `ApprovalShownDigest` in go/context/sources.go is its twin.
 */
export function approvalShownDigest(asked: { request?: string; args?: Record<string, unknown> }): string {
  return `sha256:${sha256(approvalShownArguments(asked))}`
}
/**
 * What a decision must prove (#275), or the refusal's words where it does not. A stored record's args are the parsed
 * form, so a host that shows them shows another number than the one that runs where a text is kept: approving such a
 * call needs the digest of the text the person was shown. A digest sent must match on any call. A refusal runs nothing
 * and needs none. `approvalDecisionHolds` in go/context/sources.go is its twin.
 */
export function approvalNotShown(asked:{request?:string;args?:Record<string,unknown>},decision:{approved:boolean;shownDigest?:string}):string|undefined{
 if(!decision.approved||decision.shownDigest===undefined&&asked.request===undefined||decision.shownDigest===approvalShownDigest(asked))return undefined
 return 'ApprovalNotShown: this call runs exactly as the model wrote it, because its parsed form cannot say that text, so an approval must prove what the person was shown, and this decision does not. Nothing was decided or run, and the pause stands. Show the person approvalShownArguments, the text that runs, as a string and never parsed, and send approvalShownDigest as the decision\'s shownDigest.'
}
/** The refused result an act call the person refused carries (ADR-0008): never run. */
export function refusedResult(name:string):McpToolResult{
 const held={...failure('permission','tool','not-started'),detail:`The person refused this call of ${name}; it was not run and nothing was changed.`}
 return {isError:true,content:[{type:'text',text:held.detail}],structuredContent:{failure:held}}
}
/** What an approved call restored before its result was written carries (ADR-0008): it may have run, and it is not run again. */
export function unknownOutcome(name:string):McpToolResult{
 const held={...failure('unknown','tool','unknown'),detail:`This call of ${name} was approved, and the run stopped before its result was written, so it may have run. It was not run again: check its outcome before calling it again.`}
 return {isError:true,content:[{type:'text',text:held.detail}],structuredContent:{failure:held}}
}
/**
 * One source's row of the run report (ADR-0006, `toolSources.ts`): the contract's
 * `provenance.json#/$defs/sourceFigures`. The Runtime's row is source `runtime`, kind `runtime`.
 */
export interface IdentityFigures {identity:import('../toolSources').SourceIdentity;calls:number}
/** ADR-0019: per-source pin, latched withholding and service approval history, separate from figures. */
export interface SourceIdentityState {source:string;identityDigest:string;withheld:boolean;serviceAsked:boolean}
export function validSourceIdentities(value:unknown):value is SourceIdentityState[] {
 return Array.isArray(value)&&value.length<=64&&new Set(value.map(row=>row?.source)).size===value.length&&value.every(row=>object(row)&&exact(row,['source','identityDigest','withheld','serviceAsked'])&&typeof row.source==='string'&&/^[A-Za-z][A-Za-z0-9-]{0,23}$/.test(row.source)&&typeof row.identityDigest==='string'&&/^sha256:[0-9a-f]{64}$/.test(row.identityDigest)&&typeof row.withheld==='boolean'&&typeof row.serviceAsked==='boolean')
}
export interface SourceFigures {source:string;kind:'runtime'|'gateway'|'mcp'|'custom'|'exchange';calls:number;refused:number;proposed:number;bytes:number;milliseconds:number;/** ADR-0009: the source's skills the model loaded, each load counted; on a source that declares a skill. */skills?:number;/** ADR-0019: calls the host ran, grouped by reported identity. */identities?:IdentityFigures[]}
/** The run report's rows, read closed (`checkpoint.json`, sources). */
export function validSourceFigures(value:unknown):value is SourceFigures[]{
 return Array.isArray(value)&&value.length<=64&&value.every(row=>object(row)&&exact(row,['source','kind','calls','refused','proposed','bytes','milliseconds','skills','identities'])&&typeof row.source==='string'&&/^[A-Za-z][A-Za-z0-9-]{0,23}$/.test(row.source)&&['runtime','gateway','mcp','custom','exchange'].includes(String(row.kind))&&count(row.calls)&&count(row.refused)&&count(row.proposed)&&count(row.bytes)&&count(row.milliseconds)&&(row.skills===undefined||count(row.skills))&&(row.identities===undefined||Array.isArray(row.identities)&&row.identities.every(item=>object(item)&&exact(item,['identity','calls'])&&object(item.identity)&&exact(item.identity,['kind','label'])&&['person','service','connection'].includes(String(item.identity.kind))&&typeof item.identity.label==='string'&&item.identity.label.length>=1&&item.identity.label.length<=128&&count(item.calls))))
}
export function validUsage(value:unknown):value is UsageLedger{
 const row=(v:unknown)=>object(v)&&exact(v,['source','connection','role','requests','invocations','milliseconds','bytes','tokens','model'])&&(v.model===undefined||text(v.model,200)&&v.model.length>0)&&text(v.source,128)&&v.source.length>0&&text(v.connection,128)&&v.connection.length>0&&text(v.role,128)&&v.role.length>0&&count(v.requests)&&count(v.invocations)&&count(v.milliseconds)&&count(v.bytes)&&(v.tokens===undefined||validTokens(v.tokens)&&Object.keys(v.tokens as object).length>0)
 return object(value)&&exact(value,['rows'])&&Array.isArray(value.rows)&&value.rows.length<=256&&value.rows.every(row)
}
/** Token counts the provider reported, summed; a member is absent where no request reported it (agent#18). */
export interface TokenFigures {inputTokens?:number;outputTokens?:number;reasoningTokens?:number;cacheReadTokens?:number;cacheWriteTokens?:number}
const TOKEN_KEYS=['inputTokens','outputTokens','reasoningTokens','cacheReadTokens','cacheWriteTokens'] as const
/**
 * One delegated child's figures (agent#18): its model, its model requests (none on an agent capability,
 * where the provider runs its own loop; agentRuns counts its runs there), its tool calls, the provider's
 * token counts where reported, the time to its first answer byte and its whole duration.
 */
export interface ChildFigures {problem?:string;subagent?:import('../subagents').SubagentRecord;task:string;batch:number;profile:string;model?:string;state:'queued'|'running'|'complete'|'failed'|'interrupted';modelRequests?:number;toolCalls:number;agentRuns?:number;tokens?:TokenFigures;firstByteMs?:number;durationMs:number;partial?:true;reused?:true}
/** A batch's sums, and its wall time from its first child's start to its last child's end. modelRequests counts model requests only: absent on an agent capability (agent#71). */
export interface FiguresTotal {modelRequests?:number;toolCalls:number;agentRuns?:number;tokens?:TokenFigures;durationMs:number}
export interface BatchFigures {batch:number;children:ChildFigures[];total:FiguresTotal}
/** The parent's own: its model, its own model requests (the response's less its children's; none on an agent capability), and its own token counts. */
export interface ParentFigures {model:string;modelRequests?:number;agentRuns?:number;tokens?:TokenFigures}
export interface DelegationFigures {batches:BatchFigures[];parent:ParentFigures}
const count=(v:unknown,max=Number.MAX_SAFE_INTEGER)=>Number.isSafeInteger(v)&&Number(v)>=0&&Number(v)<=max
const exact=(v:Record<string,unknown>,names:readonly string[])=>Object.keys(v).every(k=>names.includes(k))
function validTokens(v:unknown):boolean{return object(v)&&exact(v,TOKEN_KEYS)&&TOKEN_KEYS.every(k=>v[k]===undefined||count(v[k]))}
/**
 * The checkpoint's delegation figures, read closed (agent#18). `unit` is the checkpoint's: where it counts
 * model requests each figure carries modelRequests; where the provider manages them (an agent capability)
 * the member is optional and the agent capability's figures omit it (agent#71).
 */
export function validDelegationFigures(v:unknown,unit:'model-requests'|'provider-managed'='model-requests'):v is DelegationFigures {
 const DAY=86400000
 const requests=(x:Record<string,unknown>,max=Number.MAX_SAFE_INTEGER)=>x.modelRequests===undefined?unit==='provider-managed':count(x.modelRequests,max)
 const tokens=(x:Record<string,unknown>)=>x.tokens===undefined||validTokens(x.tokens)
 const child=(c:unknown)=>object(c)&&exact(c,['task','batch','profile','model','state','modelRequests','toolCalls','agentRuns','tokens','firstByteMs','durationMs','partial','reused','subagent','problem'])&&(c.subagent===undefined||validSubagentRecord(c.subagent))&&text(c.task,36)&&/^[a-f0-9-]{36}$/.test(c.task)&&count(c.batch,100)&&Number(c.batch)>=1&&text(c.profile,48)&&(c.model===undefined||text(c.model,200))&&['queued','running','complete','failed','interrupted'].includes(String(c.state))&&requests(c,100)&&count(c.toolCalls,100)&&(c.agentRuns===undefined||count(c.agentRuns,100))&&tokens(c)&&(c.firstByteMs===undefined||count(c.firstByteMs,DAY))&&count(c.durationMs,DAY)&&(c.partial===undefined||c.partial===true)&&(c.reused===undefined||c.reused===true)
 const total=(t:unknown)=>object(t)&&exact(t,['modelRequests','toolCalls','agentRuns','tokens','durationMs'])&&requests(t)&&count(t.toolCalls)&&(t.agentRuns===undefined||count(t.agentRuns))&&tokens(t)&&count(t.durationMs,DAY)
 const batch=(b:unknown)=>object(b)&&exact(b,['batch','children','total'])&&count(b.batch,100)&&Number(b.batch)>=1&&Array.isArray(b.children)&&b.children.length>=1&&b.children.length<=3&&b.children.every(child)&&total(b.total)
 const parent=(p:unknown)=>object(p)&&exact(p,['model','modelRequests','agentRuns','tokens'])&&text(p.model,200)&&requests(p)&&(p.agentRuns===undefined||count(p.agentRuns))&&tokens(p)
 return object(v)&&exact(v,['batches','parent'])&&Array.isArray(v.batches)&&v.batches.length<=20&&v.batches.every(batch)&&parent(v.parent)
}
const object=(v:unknown):v is Record<string,unknown>=>!!v&&typeof v==='object'&&!Array.isArray(v)
const text=(v:unknown,max:number):v is string=>typeof v==='string'&&v.length<=max
const validPolicy=(v:unknown):boolean=>object(v)&&Object.keys(v).length<=512&&Object.values(v).every(member=>object(member)&&exact(member,['value','layer','source'])&&['run','project','table'].includes(String(member.layer))&&(member.source===undefined||['layer','model-default','discovered'].includes(String(member.source)))&&(member.source!=='model-default'||!Object.hasOwn(member,'value'))&&(member.source!=='discovered'||Object.hasOwn(member,'value')))
export function validTaskSteps(value:unknown):value is TaskStep[] {
 return Array.isArray(value)&&value.length>0&&value.length<=20&&value.every(s=>validRecordedStep(s)&&object(s)&&exact(s,['id','step','status','detail','origin','evidence','notNeededReason','dependsOn','budget','delegation'])&&(s.id===undefined||planStepId(s.id))&&text(s.step,1000)&&!!s.step.trim()&&['pending','in_progress','completed','not-needed'].includes(String(s.status))&&(s.detail===undefined||text(s.detail,1500)))&&value.filter(s=>s.status==='in_progress').length<=1
}
export const validRequestCap=(value:unknown):value is number=>Number.isInteger(value)&&Number(value)>=1&&Number(value)<=MAX_TURNS
export function readExecution(value:unknown):ExecutionCheckpoint|undefined {
 if(value===undefined)return
 checkRecord('checkpoint',value)
 const fail=():never=>{throw Error('Saved execution progress is invalid. History was left untouched.')}
 if(!object(value)||utf8Bytes(JSON.stringify(value))>MAX_CHECKPOINT_BYTES||![1,2,3,4,5,6,7].includes(Number(value.version))||!text(value.id,100)||!value.id||!text(value.requestKey,64)||!/^[a-f0-9]{64}$/.test(value.requestKey)||!['plan','work'].includes(String(value.phase))||!['running','paused','complete','stopped'].includes(String(value.status))||!['model-requests','provider-managed'].includes(String(value.unit)))return fail()
 const metadata=['schema','digest','retainUntil'].some(name=>Object.hasOwn(value,name))
 if(metadata&&!validRecordHeader(value,CHECKPOINT_SCHEMA))return fail()
 if(value.repeatTools!==undefined&&(Number(value.version)<3||!validRepeatTools(value.repeatTools)))return fail()
 if(!validRepeatRecordCustody(value))return fail()
 const nativeBook=value.durable as import('../storage/writer').DurableBook|undefined
 if(nativeBook?.dispatches?.some(row=>row.planPause&&(typeof row.planPause.callId!=='string'||row.planPause.callId.length<1||row.planPause.callId.length>256||!/^sha256:[a-f0-9]{64}$/.test(row.planPause.revision)||!/^sha256:[a-f0-9]{64}$/.test(row.planPause.candidateRevision)||Number(value.version)<3||row.kind!=='agent'||row.state!=='unknown'||!row.read||row.scope.execution!==value.id||row.scope.role!=='author'||row.scope.task!==undefined)))return fail()
 for(const decision of (value.planState as import('./plan').PlanState|undefined)?.decisions??[]){if(!decision.nativeInvocation)continue;const row=nativeBook?.dispatches?.find(row=>row.id===decision.nativeInvocation!.dispatchId);if(Number(value.version)<3||!row?.planPause||row.requestDigest!==decision.nativeInvocation.requestDigest||row.planPause.callId!==decision.callId||row.planPause.revision!==decision.revision||row.planPause.candidateRevision!==decision.candidateRevision)return fail()}
 const schedule=(value.planState as import('./plan').PlanState|undefined)?.taskSchedule
 if(schedule&&(schedule.binding.execution!==value.id||schedule.binding.unit!==value.unit))return fail()
 const coordinator=(value.planState as import('./plan').PlanState|undefined)?.taskCoordinator
 if(coordinator&&(Number(value.version)<3||coordinator.run!==value.id||coordinator.execution!==value.id||value.unit!=='provider-managed'||coordinator.scopeDigest!==`sha256:${sha256(canonicalJSON({execution:value.id,role:'author'}))}`))return fail()
 const envelope=(value.planState as import('./plan').PlanState|undefined)?.taskEnvelope
 if(envelope&&(envelope.run!==value.id||envelope.execution!==value.id||value.unit!=='provider-managed'))return fail()
 if(!Number.isInteger(value.used)||Number(value.used)<0||!Number.isInteger(value.limit)||Number(value.limit)<1||Number(value.limit)>MAX_REQUEST_ALLOWANCE||Number(value.used)>Number(value.limit)||!Array.isArray(value.grants)||value.grants.length>8)return fail()
 const capped=Object.hasOwn(value,'requestCap')
 if(capped&&(value.unit!=='model-requests'||!validRequestCap(value.requestCap)||value.limit!==value.requestCap||value.grants.length!==0))return fail()
 let limit=capped?Number(value.requestCap):value.unit==='model-requests'?MAX_TURNS:1
 for(const grant of value.grants){if(!object(grant)||grant.from!==limit||!Number.isInteger(grant.to)||Number(grant.to)<=limit||Number(grant.to)>MAX_REQUEST_ALLOWANCE||typeof grant.at!=='string'||!Number.isFinite(Date.parse(grant.at)))return fail();limit=Number(grant.to)}
 if(value.limit!==limit||!Array.isArray(value.plan)||(value.plan.length&&!validTaskSteps(value.plan))||!text(value.explanation,2000)||(value.reason!==undefined&&!text(value.reason,2000))||(value.testCalls!==undefined&&(!Number.isInteger(value.testCalls)||Number(value.testCalls)<0||Number(value.testCalls)>400))||(value.delegation!==undefined&&!validDelegationFigures(value.delegation,value.unit as 'model-requests'|'provider-managed')))return fail()
 if(!validPlanState(value.plan as TaskStep[],value.planState))return fail()
 if(value.completions!==undefined&&(!Array.isArray(value.completions)||value.completions.length>MAX_REQUEST_ALLOWANCE||value.completions.some(row=>!object(row)||!Number.isInteger(row.request)||Number(row.request)<1||Number(row.request)>Number(value.used)||!['work','synthesis','review'].includes(String(row.phase))||!readCompletion(row.result)||row.attempt!==undefined&&(!Number.isInteger(row.attempt)||Number(row.attempt)<1||Number(row.attempt)>3)||row.failure!==undefined&&!readFailure(row.failure)||row.waitMs!==undefined&&(!Number.isInteger(row.waitMs)||Number(row.waitMs)<0||Number(row.waitMs)>86400000)||row.connection!==undefined&&(!text(row.connection,128)||!row.connection)||row.role!==undefined&&(!text(row.role,128)||!row.role)||['schema','digest','retainUntil'].some(name=>Object.hasOwn(row,name))&&!validRecordHeader(row,PROVENANCE_SCHEMA))))return fail()
 if(value.prompts!==undefined&&(!Array.isArray(value.prompts)||value.prompts.length>MAX_PROMPT_DIGESTS||value.prompts.some((row,at,rows)=>!object(row)||!exact(row,['request','sha256'])||!Number.isSafeInteger(row.request)||Number(row.request)<1||at>0&&Number(row.request)<=Number((rows[at-1] as Record<string,unknown>).request)||typeof row.sha256!=='string'||!/^[a-f0-9]{64}$/.test(row.sha256))))return fail()
 if(value.sourceIdentities!==undefined&&!validSourceIdentities(value.sourceIdentities))return fail()
 if(value.sources!==undefined&&!validSourceFigures(value.sources))return fail()
 if(value.approval!==undefined&&!validApproval(value.approval))return fail()
 if(value.outputGuard!==undefined&&!validOutputCounts(value.outputGuard))return fail()
 if(value.memories!==undefined&&!validMemories(value.memories))return fail()
 if(value.draft!==undefined&&!validDraft(value.draft))return fail()
 if(value.skills!==undefined&&!validSkillLoads(value.skills))return fail()
 if(value.critic!==undefined&&!validCriticRecord(value.critic))return fail()
 if(value.compaction!==undefined&&!validCompaction(value.compaction))return fail()
 if(value.steers!==undefined&&!validSteers(value.steers))return fail()
 if(value.failover!==undefined&&(!Array.isArray(value.failover)||value.failover.length>64||new Set(value.failover.map(r=>object(r)?r.role:undefined)).size!==value.failover.length||value.failover.some(r=>!object(r)||!exact(r,['role','connection','history','consumed'])||!count(r.consumed,256)||!text(r.role,128)||!r.role||!text(r.connection,128)||!r.connection||!Array.isArray(r.history)||r.history.length>256||r.consumed!==r.history.length||r.history.some(h=>!object(h)||!exact(h,['from','to','reason'])||!text(h.from,128)||!h.from||!text(h.to,128)||!h.to||!['unavailable','rate-limited','timeout'].includes(String(h.reason))))))return fail()
 if(value.childUsage!==undefined&&(!Array.isArray(value.childUsage)||value.childUsage.length>256||new Set(value.childUsage.map(r=>object(r)?r.id:undefined)).size!==value.childUsage.length||value.childUsage.some(r=>!object(r)||!exact(r,['id','usage'])||!text(r.id,128)||!r.id||!validUsage(r.usage))))return fail()
 if(value.usage!==undefined&&!validUsage(value.usage))return fail()
 if(value.policy!==undefined&&!validPolicy(value.policy))return fail()
 if(value.turnRoute!==undefined&&(Number(value.version)<3||!validTurnRoute(value.turnRoute)))return fail()
 if(value.usageBudget!==undefined&&(Number(value.version)<3||!validUsageJournal(value.usageBudget)))return fail()
 if(value.durable!==undefined&&!validDurable(value.durable)||value.handoff!==undefined&&!validHandoff(value.handoff))return fail()
 // ADR-0029, #275: each version holds exactly what it says: principal on 4 and 6, approval.request on 5 and 6.
 if((value.version===4||value.version===6)!==(value.principal!==undefined)||value.principal!==undefined&&!validPrincipalRecord(value.principal))return fail()
 if((value.version===5||value.version===6)!==((value.approval as {request?:unknown}|undefined)?.request!==undefined))return fail()
 if(!Array.isArray(value.operations)||value.operations.length>400||new Set(value.operations.map(o=>o.id)).size!==value.operations.length)return fail()
 for(const op of value.operations){if(!object(op)||!text(op.id,100)||!text(op.name,150)||!['running','complete','failed','interrupted'].includes(String(op.status))||op.result!==undefined&&(!object(op.result)||(op.result.content!==undefined&&(!Array.isArray(op.result.content)||op.result.content.some(p=>!object(p)||p.type!==undefined&&typeof p.type!=='string'||p.text!==undefined&&typeof p.text!=='string')))))return fail()}
 if(!object(value.context)||!text(value.context.scope,100)||!Array.isArray(value.context.entries)||value.context.entries.length>800||new Set(value.context.entries.map(e=>e.id)).size!==value.context.entries.length)return fail()
 for(const e of value.context.entries){if(!object(e)||!text(e.id,300)||!e.id.startsWith(value.context.scope+':')||!['history','artifact','request','tool'].includes(String(e.kind))||!text(e.label,1000)||typeof e.digest!=='string'||!/^[a-f0-9]{64}$/.test(e.digest)||e.revision!==undefined&&!text(e.revision,256)||!Number.isInteger(e.bytes)||Number(e.bytes)<0||!Object.hasOwn(e,'value'))return fail()}
 const result=structuredClone(value) as unknown as ExecutionCheckpoint
 return result
}
/** A stopped API request can fail exactly at the ceiling; recovery still needs an explicit grant. */
export function canExtendInterruptedExecution(saved:ExecutionCheckpoint|undefined):boolean {
 return !!saved&&saved.requestCap===undefined&&saved.unit==='model-requests'&&saved.status==='stopped'&&saved.used===saved.limit&&saved.limit<MAX_REQUEST_ALLOWANCE
}
/** Explicit UI action only. Increasing compute does not alter tool/action consent. */
export function extendExecution(checkpoint:ExecutionCheckpoint,interrupted=false):ExecutionCheckpoint {
 const saved=readExecution(checkpoint)!
 if(saved.requestCap!==undefined||(saved.status!=='paused'&&!(interrupted&&canExtendInterruptedExecution(saved)))||saved.unit!=='model-requests'||saved.limit>=MAX_REQUEST_ALLOWANCE)throw Error('This execution cannot receive another request allowance.')
 const limit=Math.min(MAX_REQUEST_ALLOWANCE,saved.limit+REQUEST_INCREMENT)
 const extended=structuredClone(saved)
 mutateCheckpoint(extended,{version:saved.version===3?3:2,limit,status:'running',reason:undefined,grants:[...saved.grants,{from:saved.limit,to:limit,at:new Date().toISOString()}]})
 if(extended.schema)mutateCheckpoint(extended,{digest:recordDigest(extended)})
 return extended
}
export class RequestCapRefusal extends AIFailureError {constructor(code:'configuration'|'stale-state'='configuration'){super({...failure(code,'context','not-started'),detail:'The fixed request cap must match the admitted API execution and cannot change after initialization.'})}}
export class ExecutionPaused extends Error {readonly failureCode='request-limit';constructor(){super('Work paused at the approved request limit. Continue with an additional allowance, or keep the completed work.')}}

/**
 * The decision a coordinator's parent open is given (#305). The response's first open takes the host's decision and
 * refuses it where it is stale, as any open does. A later open of the same response is given it only where the
 * checkpoint does not show it taken: not the act call's decision past asked, and not a Plan decision that
 * planState.decisions holds while no Plan pause of that call id waits (#317). A decision for another call is still
 * given, and refused there as stale.
 */
export function decisionForParentOpen<T extends {callId?:unknown}>(given:T|undefined,execution:{approval?:{callId:string;state:string};planState?:{pending?:{callId:string};decisions?:{callId:string}[]}}|undefined,opened:boolean):T|undefined{
 if(given===undefined||!opened||execution===undefined)return given
 if(execution.approval!==undefined&&execution.approval.callId===given.callId&&execution.approval.state!=='asked')return undefined
 const plan=execution.planState
 if(plan&&plan.pending?.callId!==given.callId&&(plan.decisions??[]).some(row=>row.callId===given.callId))return undefined
 return given
}
