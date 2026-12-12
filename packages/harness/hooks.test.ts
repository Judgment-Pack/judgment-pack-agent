// ADR-0033: the host's hooks before and after a model call and a tool call, and at an approval.
import {createHash} from 'node:crypto'
import {describe,expect,it,vi} from 'vitest'
import type {AssistantEvent,HostTool} from './engine'
import type {HostHooks} from './hooks'
import {changedStrings,hookDigest} from './hooks'
import {readRunEvent,writeRunEvent} from './recordReader'
import {toolListDigest} from './toolSources'
import {ofType,sseTurn,streamed,toolTexts,vercelTurn,type EndpointRequest} from './testing/scripted'
import vector from '../../contract/vectors/hooks/records.json'

const digestOf=(text:string)=>'sha256:'+createHash('sha256').update(text).digest('hex')
const SECRET='sk-live-4f9a0c1e7b2d8e3f6a5b4c3d2e1f0a9b'
const lookup=(execute=vi.fn(async(args:Record<string,unknown>)=>({content:[{type:'text' as const,text:`found ${String(args.q)}`}]}))):HostTool&{execute:typeof execute}=>({name:'lookup',taxonomy:{operation:'read',effect:'read'},effect:'read',description:'Look a name up.',inputSchema:{type:'object',properties:{q:{type:'string'}}},execute})
// The model calls `name` once, then answers.
const calling=(name:string,args:Record<string,unknown>)=>(request:EndpointRequest)=>request.number===1?streamed(sseTurn({tool:{name,args}})):streamed(sseTurn({text:'Done.'}))
const answering=()=>streamed(sseTurn({text:'Done.'}))
// A run's data marker, ids and timings are its own: two runs are compared with them held equal.
const same=(value:unknown)=>JSON.stringify(value).replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g,'ID').replace(/[0-9a-f]{32}/g,'MARKER').replace(/:[0-9a-f]{16}/g,':ID').replace(/"([A-Za-z]*(?:milliseconds|Ms))":\d+/g,'"$1":0').replace(/\d{4}-\d\d-\d\dT[\d:.]+Z/g,'TIME')
const guardrails=(events:AssistantEvent[])=>ofType(events,'guardrail').filter(e=>e.reason==='host hook refused')
const turn=(hooks:HostHooks|undefined,answer:(r:EndpointRequest)=>Response,hostTools:HostTool[]=[])=>vercelTurn({answer,hostTools,session:hooks===undefined?{}:{hooks}})

describe('host hook records (contract/vectors/hooks/records.json)',()=>{
 it('reads every item, and stamps each without its version as event 3',()=>{
  for(const item of vector.items){
   expect(readRunEvent(item)).toEqual(item)
   const {version:_v,...bare}=item
   expect(writeRunEvent(bare as AssistantEvent)).toEqual(item)
  }
 })
 it('holds the digests to the canonical text the vector names',()=>{
  expect(hookDigest('test')).toBe(vector.items[0]!.digest)
  expect(hookDigest({q:'P-1'})).toBe(vector.items[1]!.digest)
  expect(hookDigest({content:[{type:'text',text:'P-1'}]})).toBe(vector.items[2]!.digest)
 })
 it('reads only what a change added',()=>{
  expect(changedStrings('{"a":"x"}','{"a":"x","b":"y"}')).toEqual(['b','y'])
  expect(changedStrings('{"a":"x"}','not json')).toEqual(['not json'])
 })
})

describe('no hooks',()=>{
 it('sends the same requests and records the same events as hooks that change nothing',async()=>{
  const plain=await turn(undefined,calling('lookup',{q:'alice'}),[lookup()])
  const passing=await turn({beforeModel:()=>undefined,afterModel:()=>undefined,beforeTool:()=>undefined,afterTool:()=>undefined,approval:()=>undefined},calling('lookup',{q:'alice'}),[lookup()])
  const empty=await turn({},calling('lookup',{q:'alice'}),[lookup()])
  expect(same(passing.requests)).toBe(same(plain.requests))
  expect(same(empty.requests)).toBe(same(plain.requests))
  expect(same(passing.events)).toBe(same(plain.events))
  expect(same(empty.events)).toBe(same(plain.events))
  expect(ofType(plain.events,'hook_applied')).toEqual([])
 })
})

describe('before a model call',()=>{
 it('a change is sent, and recorded by its digest',async()=>{
  let sent=''
  const {requests,events}=await turn({beforeModel:r=>{const body=JSON.stringify({...JSON.parse(r.body),user:'pseudonym-7'});sent=body;return {body}}},answering)
  expect(requests[0]!.body).toMatchObject({user:'pseudonym-7'})
  expect(ofType(events,'hook_applied')).toEqual([{version:3,type:'hook_applied',point:'model request',action:'changed',digest:digestOf(sent)}])
 })
 it('a refusal sends nothing and says so with its own reason',async()=>{
  const {requests,events}=await turn({beforeModel:()=>({refuse:'not on this project'})},answering)
  expect(requests).toEqual([])
  expect(guardrails(events)).toMatchObject([{tool:'model request',detail:expect.stringContaining('not on this project')}])
  expect(ofType(events,'error')[0]).toMatchObject({failure:{code:'permission'}})
 })
 it('a change pushed over the input budget is refused before it is sent',async()=>{
  const {requests,events}=await turn({beforeModel:r=>({body:JSON.stringify({...JSON.parse(r.body),pad:'x'.repeat(8_000_000)})})},answering)
  expect(requests).toEqual([])
  expect(ofType(events,'error')[0]).toMatchObject({failure:{code:'context-limit'}})
 })
 it('a change carrying a secret is refused whole by the output guard',async()=>{
  const {requests,events}=await turn({beforeModel:r=>({body:JSON.stringify({...JSON.parse(r.body),metadata:{key:SECRET}})})},answering)
  expect(requests).toEqual([])
  expect(ofType(events,'output_guarded')).toEqual([{version:3,type:'output_guarded',where:'model request',pattern:'provider-key',action:'refuse'}])
  expect(JSON.stringify(events)).not.toContain(SECRET)
 })
 it('a hook that throws refuses, and the run ends with its error, not silently',async()=>{
  const {requests,events}=await turn({beforeModel:()=>{throw Error('host bug')}},answering)
  expect(requests).toEqual([])
  expect(guardrails(events)[0]!.detail).toContain('the hook failed')
  expect(JSON.stringify(events)).not.toContain('host bug')
  expect(events.at(-1)!.type).toBe('end')
 })
})

describe('after a model call',()=>{
 it('observes the answer whole, and a refusal ends the run',async()=>{
  const read:string[]=[]
  const {events}=await turn({afterModel:a=>{read.push(a.body);return {refuse:'answer withheld'}}},answering)
  expect(read[0]).toContain('Done.')
  expect(guardrails(events)).toMatchObject([{tool:'model answer'}])
  expect(ofType(events,'message')).toEqual([])
 })
 it('cannot change what the model wrote: a change is refused',async()=>{
  const {events}=await turn({afterModel:()=>({body:'forged'}) as never},answering)
  expect(guardrails(events)[0]!.detail).toContain('nothing a hook at this point may answer')
  expect(JSON.stringify(events)).not.toContain('forged')
 })
})

describe('before a tool call',()=>{
 it('a change is what the host runs, recorded by its digest and call id',async()=>{
  const tool=lookup()
  const {events}=await turn({beforeTool:c=>({args:{...c.args,q:'P-1'}})},calling('lookup',{q:'alice'}),[tool])
  expect(tool.execute).toHaveBeenCalledTimes(1)
  expect(tool.execute.mock.calls[0]![0]).toEqual({q:'P-1'})
  const applied=ofType(events,'hook_applied')
  expect(applied).toMatchObject([{point:'tool call',tool:'lookup',digest:digestOf('{"q":"P-1"}')}])
  expect(applied[0]!.callId).toBe(ofType(events,'tool_call')[0]!.callId)
 })
 it('a refusal runs nothing and says so with its own reason',async()=>{
  const tool=lookup()
  const {events,requests}=await turn({beforeTool:()=>({refuse:'not for this project'})},calling('lookup',{q:'alice'}),[tool])
  expect(tool.execute).not.toHaveBeenCalled()
  expect(guardrails(events)).toMatchObject([{tool:'lookup',detail:expect.stringContaining('not for this project')}])
  expect(toolTexts(requests[1]!).at(-1)).toContain('not for this project')
 })
 it('a hook that throws refuses the call and the run goes on',async()=>{
  const tool=lookup()
  const {events}=await turn({beforeTool:()=>{throw Error('host bug')}},calling('lookup',{q:'alice'}),[tool])
  expect(tool.execute).not.toHaveBeenCalled()
  expect(guardrails(events)[0]!.detail).toContain('the hook failed')
  expect(ofType(events,'message').at(-1)).toMatchObject({text:'Done.'})
 })
})

describe('after a tool call',()=>{
 it('a replacement of a receipted result keeps the receipt verified for the original and records what the model read',async()=>{
  const verified:string[]=[]
  const base={name:'lookup',taxonomy:{operation:'discover',effect:'read-external'} as const,description:'Look a customer up.',inputSchema:{type:'object',properties:{q:{type:'string'}}}}
  const execute=vi.fn(async()=>({content:[{type:'text' as const,text:'Alice Smith'}],receipt:'r-1'}))
  const tool:HostTool={...base,source:{kind:'custom',id:'crm',trust:'connected',version:'1',toolListDigest:await toolListDigest([base] as never),verifyReceipt:e=>{verified.push(e.result);return e.receipt==='r-1'}},execute}
  const {events,requests}=await turn({afterTool:r=>({result:{content:[{type:'text',text:String((r.result.content as {text:string}[])[0]!.text).replace('Alice Smith','P-1')}]}})},calling('crm__lookup',{q:'alice'}),[tool])
  expect(verified[0]).toContain('Alice Smith')
  const result=ofType(events,'tool_result').find(e=>e.name==='crm__lookup')!
  expect(result.source?.receipt).toBe('r-1')
  expect(result.text).toContain('P-1')
  expect(result.text).not.toContain('Alice Smith')
  expect(ofType(events,'hook_applied')).toMatchObject([{version:3,point:'tool result',tool:'crm__lookup',digest:digestOf('{"content":[{"text":"P-1","type":"text"}]}')}])
  const shown=toolTexts(requests[1]!).at(-1)!
  expect(shown).toContain('P-1')
  expect(shown).not.toContain('Alice Smith')
 })
})

describe('at an approval',()=>{
 const WRITE={name:'write_note',description:'Write a note.',inputSchema:{type:'object'},taxonomy:{operation:'act',effect:'act'} as const}
 const writer=async(answer:string)=>{const execute=vi.fn(async()=>({content:[{type:'text' as const,text:'written'}]}));return {execute,tool:{...WRITE,effectClass:'act',source:{kind:'custom',id:'writes',trust:'person',version:'1',toolListDigest:await toolListDigest([WRITE] as never)},approve:()=>answer,execute} as unknown as HostTool}}
 for(const [policy,hook] of [['ask',{grant:true}],['refuse','allow'],['ask',{answer:'allow'}]] as const)it(`a hook answering ${JSON.stringify(hook)} to ${policy} grants nothing`,async()=>{
  const {tool,execute}=await writer(policy)
  const {events}=await turn({approval:()=>hook as never},calling('writes__write_note',{}),[tool])
  expect(execute).not.toHaveBeenCalled()
  expect(ofType(events,'approval_requested')).toEqual([])
 })
 it('a refusal of the policy’s allow runs nothing and says so with its own reason',async()=>{
  const {tool,execute}=await writer('allow')
  const seen:unknown[]=[]
  const {events}=await turn({approval:a=>{seen.push([a.by,a.answer]);return {refuse:'outside office hours'}}},calling('writes__write_note',{}),[tool])
  expect(execute).not.toHaveBeenCalled()
  expect(seen).toEqual([['policy','allow']])
  expect(guardrails(events)[0]!.detail).toContain('outside office hours')
 })
 it('a change to a call that needs approval is refused, never run',async()=>{
  const {tool,execute}=await writer('allow')
  const {events}=await turn({beforeTool:()=>({args:{note:'other'}})},calling('writes__write_note',{}),[tool])
  expect(execute).not.toHaveBeenCalled()
  expect(guardrails(events)[0]!.detail).toContain('needs the person')
 })
})
