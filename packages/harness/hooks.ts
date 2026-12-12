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

export interface HostHooks {
 /** Before a model call, with the request as the adapter built it: change its body, or refuse it. */
 beforeModel?:(request:Readonly<HookModelRequest>)=>Awaitable<Answer<{body:string}>>
 /** After a model call, with its answer whole: observe or refuse it. A hook never changes what the model wrote. */
 afterModel?:(answer:Readonly<HookModelAnswer>)=>Awaitable<Answer<never>>
 /** Before a tool call, with the call as the model proposed it (after the output guard): change its arguments, or refuse it. */
 beforeTool?:(call:Readonly<HookToolCall>)=>Awaitable<Answer<{args:Record<string,unknown>}>>
 /** After a tool call, with its result (a receipt already verified): replace the result, or refuse it. */
 afterTool?:(result:Readonly<HookToolResult>)=>Awaitable<Answer<{result:McpToolResult}>>
 /** At an approval asked for and answered: observe or refuse. A hook never grants. */
 approval?:(approval:Readonly<HookApproval>)=>Awaitable<Answer<never>>
}

export type HookOutcome<T>={kind:'pass'}|{kind:'change';value:T}|{kind:'refuse';detail:string}

const REASON_BYTES=512
const bounded=(text:string)=>{const cut=[...text].slice(0,REASON_BYTES).join('');return cut.length===0?'no reason given':cut}
/** The guardrail's detail for a hook's refusal: the host's words, bounded, or the fixed words for a hook that threw. */
export const hookRefusalDetail=(point:string,reason:string)=>`The host's hook refused the ${point}: ${bounded(reason)}. Nothing refused was sent or run.`
export const HOOK_FAILED='the hook failed'
export const HOOK_ANSWER_UNREADABLE='the hook answered with nothing a hook at this point may answer'

/**
 * One hook run: a throw, or an answer a hook at this point may not give, refuses (fail closed, never silently passed).
 * `read` takes the change member out of an answer, or undefined where the answer holds none this point admits.
 */
export async function runHook<I,T>(hook:((input:Readonly<I>)=>Awaitable<Answer<unknown>>)|undefined,input:I,read?:(answer:Record<string,unknown>)=>T|undefined):Promise<HookOutcome<T>>{
 if(hook===undefined)return {kind:'pass'}
 let answer:unknown
 try{answer=await hook(Object.freeze(structuredClone(input)))}catch{return {kind:'refuse',detail:HOOK_FAILED}}
 if(answer===undefined||answer===null)return {kind:'pass'}
 if(typeof answer!=='object'||Array.isArray(answer))return {kind:'refuse',detail:HOOK_ANSWER_UNREADABLE}
 const held=answer as Record<string,unknown>
 if(Object.hasOwn(held,'refuse'))return {kind:'refuse',detail:typeof held.refuse==='string'?held.refuse:HOOK_ANSWER_UNREADABLE}
 const value=read?.(held)
 return value===undefined?{kind:'refuse',detail:HOOK_ANSWER_UNREADABLE}:{kind:'change',value}
}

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
