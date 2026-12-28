// ADR-0033: the host's hooks before and after a model call and a tool call, and at an approval. A hook is the host's
// code, run in the host's process; the package runs no tool through one and hands it no credential. A host with no
// hooks gets every request, call, result, record and digest it got before.
import type {McpToolResult} from './engine'
import {canonicalJSON} from './context/chat'
import {sha256} from './records'

/** The points whose change the records carry (`hook_applied.point`). */
export type HookPoint='model request'|'tool call'|'tool result'
/** What a hook answers: nothing (the call goes on as it is), a change, or a refusal with the host's words. */
export type HookRefusal={refuse:string}
type Answer<T>=void|undefined|null|T|HookRefusal
type Awaitable<T>=T|Promise<T>

export interface HookModelRequest {role:string;suffix:string;method:'GET'|'POST';body:string}
export interface HookModelAnswer {role:string;status:number;body:string}
export interface HookToolCall {name:string;callId?:string;args:Record<string,unknown>}
export interface HookToolResult {name:string;callId?:string;args:Record<string,unknown>;result:McpToolResult}
/**
 * An approval as the gate holds it: `by` `policy` where the host's approval policy has just answered (`allow`, `ask` or
 * `refuse`), `person` where the person's decision continues the run (`allow`).
 */
export interface HookApproval {name:string;tool:string;callId?:string;args:Record<string,unknown>;answer:'allow'|'ask'|'refuse';by:'policy'|'person'}

/**
 * The host's hooks. Each is handed the call's AbortSignal: once it aborts the call is refused, and the run does not wait
 * for the hook to settle.
 */
export interface HostHooks {
 /** Before a model call, with the request as the adapter built it: change its body, or refuse it. */
 beforeModel?:(request:Readonly<HookModelRequest>,signal:AbortSignal)=>Awaitable<Answer<{body:string}>>
 /** After a model call, with its answer whole: observe or refuse it. A hook never changes what the model wrote. */
 afterModel?:(answer:Readonly<HookModelAnswer>,signal:AbortSignal)=>Awaitable<Answer<never>>
 /** Before a call of a host tool, with the call as the model proposed it (after the output guard): change its arguments, or
  * refuse it. The package's own tools, delegate_tasks among them, pass no tool hook (ADR-0033, #470). */
 beforeTool?:(call:Readonly<HookToolCall>,signal:AbortSignal)=>Awaitable<Answer<{args:Record<string,unknown>}>>
 /** After a call of a host tool, with its result (a receipt already verified): replace the result, or refuse it. */
 afterTool?:(result:Readonly<HookToolResult>,signal:AbortSignal)=>Awaitable<Answer<{result:McpToolResult}>>
 /** At an approval asked for and answered: observe or refuse. A hook never grants. */
 approval?:(approval:Readonly<HookApproval>,signal:AbortSignal)=>Awaitable<Answer<never>>
}

export type HookOutcome<T>={kind:'pass'}|{kind:'change';value:T}|{kind:'refuse';detail:string}|{kind:'stopped';reason:unknown}

const REASON_BYTES=512
const bounded=(text:string)=>{const cut=[...text].slice(0,REASON_BYTES).join('');return cut.length===0?'no reason given':cut}
/** The guardrail's detail for a hook's refusal: the host's words, bounded, or the fixed words for a hook that threw. */
export const hookRefusalDetail=(point:string,reason:string)=>`The host's hook refused the ${point}: ${bounded(reason)}. Nothing refused was sent or run.`
export const HOOK_FAILED='the hook failed'
export const HOOK_ANSWER_UNREADABLE='the hook answered with nothing a hook at this point may answer'
/** Why a before-tool hook's change to a write the durable writer records is refused (ADR-0033), as Go's HookRecordedWriteRefusal. */
export const HOOK_RECORDED_WRITE_REFUSAL='a hook may not change a write the run records'
export const HOOK_STOPPED='the run stopped before the hook answered'

/**
 * One hook run: a throw, or an answer a hook at this point may not give, refuses (fail closed, never silently passed). An
 * answer with no member, `{}`, has nothing to change and passes, as Go's zero answer does. `read` takes the change member
 * out of an answer, or undefined where the answer holds none this point admits; the change is a copy, so the host keeps
 * no hold on what the package then checks and sends. The hook is raced against `signal`: once it aborts the outcome is
 * `stopped`, and the run does not wait for the hook to settle.
 */
export async function runHook<I,T>(hook:((input:Readonly<I>,signal:AbortSignal)=>Awaitable<Answer<unknown>>)|undefined,input:I,read?:(answer:Record<string,unknown>)=>T|undefined,signal:AbortSignal=new AbortController().signal):Promise<HookOutcome<T>>{
 if(hook===undefined)return {kind:'pass'}
 if(signal.aborted)return {kind:'stopped',reason:signal.reason}
 let answer:unknown
 let onAbort:(()=>void)|undefined
 const stopped=new Promise<{stopped:true}>(resolve=>{onAbort=()=>resolve({stopped:true});signal.addEventListener('abort',onAbort,{once:true})})
 try{
  const raced=await Promise.race([Promise.resolve().then(()=>hook(Object.freeze(structuredClone(input)),signal)).then(value=>({value})),stopped])
  if('stopped'in raced)return {kind:'stopped',reason:signal.reason}
  answer=raced.value
 }catch{return signal.aborted?{kind:'stopped',reason:signal.reason}:{kind:'refuse',detail:HOOK_FAILED}}
 finally{signal.removeEventListener('abort',onAbort!)}
 if(answer===undefined||answer===null)return {kind:'pass'}
 if(typeof answer!=='object'||Array.isArray(answer))return {kind:'refuse',detail:HOOK_ANSWER_UNREADABLE}
 const held=answer as Record<string,unknown>
 if(Object.hasOwn(held,'refuse'))return {kind:'refuse',detail:typeof held.refuse==='string'?held.refuse:HOOK_ANSWER_UNREADABLE}
 if(Reflect.ownKeys(held).length===0)return {kind:'pass'}
 let value:T|undefined
 try{value=structuredClone(read?.(held))}catch{return {kind:'refuse',detail:HOOK_ANSWER_UNREADABLE}}
 return value===undefined?{kind:'refuse',detail:HOOK_ANSWER_UNREADABLE}:{kind:'change',value}
}

/**
 * One host tool call's after-tool hook (ADR-0033), handed down the call to the durable writer. The writer runs it once the
 * call's receipt has verified and records its replacement on the call's row beside the host's original result, in the form
 * the record guard leaves of it (#343): the model is given that form, and a replay or a resume gives the stored replacement
 * again without running the hook. With no writer the call's wrapper runs it.
 */
export interface AfterToolHold {
 run:(result:McpToolResult)=>Promise<McpToolResult|undefined>
 ran:boolean
 given?:McpToolResult
 shown?:McpToolResult
 digest?:string
 replayed:boolean
}
/** Sets the replacement the model is given, in the form the record holds it, and its digest. */
export function keepReplacement(hold:AfterToolHold,shown:McpToolResult){hold.shown=shown;hold.digest=hookDigest(shown)}

/** The digest a `hook_applied` record carries: of the text itself (a model request's body) or of its canonical JSON. */
export const hookDigest=(value:unknown)=>`sha256:${sha256(typeof value==='string'?value:canonicalJSON(value))}`

/** The strings a changed JSON body holds that the body the adapter built does not: what the output guard reads (ADR-0033). */
export function changedStrings(original:string,changed:string):string[]{
 const parse=(text:string)=>{try{return {ok:true as const,value:JSON.parse(text) as unknown}}catch{return {ok:false as const}}}
 const before=parse(original),after=parse(changed)
 if(!after.ok)return changed===original?[]:[changed]
 const held=new Set<string>()
 const collect=(v:unknown,into:(s:string)=>void)=>{const walk=(x:unknown):void=>{if(typeof x==='string')into(x);else if(Array.isArray(x))x.forEach(walk);else if(x&&typeof x==='object')for(const [k,item] of Object.entries(x)){into(k);walk(item)}};walk(v)}
 if(before.ok)collect(before.value,s=>held.add(s))
 const out:string[]=[]
 collect(after.value,s=>{if(!held.has(s))out.push(s)})
 return out
}
