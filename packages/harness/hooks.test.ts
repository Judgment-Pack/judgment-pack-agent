// ADR-0033: the host's hooks before and after a model call and a tool call, and at an approval.
import {createHash} from 'node:crypto'
import {describe,expect,it,vi} from 'vitest'
import type {AssistantEvent,HostTool} from './engine'
import type {HostHooks} from './hooks'
import {changedStrings,hookDigest,runHook} from './hooks'
import {checkRecord,readRunEvent,writeRunEvent} from './recordReader'
import {approvalShownDigest,toolListDigest} from './toolSources'
import {MemoryRunStore} from './storage/run'
import {contextualSession} from './context/session'
import {vercel} from './engines/vercel'
import {readExecution} from './execution/state'
import {writeRecord,recordsPolicy} from './records'
import checkpointVector from '../../contract/vectors/hooks/checkpoint.json'
import {ofType,sseTurn,streamed,toolTexts,vercelTurn,type EndpointRequest} from './testing/scripted'
import vector from '../../contract/vectors/hooks/records.json'
import {packageTool} from './context/packageTools'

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

// #375 review: under a run store the writer runs the after-tool hook once the receipt verifies and records its replacement
// beside the host's original (checkpoint 7, ADR-0033); a replay gives the model the stored replacement.
const RAW='https://packs.example/tmp/evaluation-pack',REDACTED='https://packs.example[redacted: local-temp-path]',RAW_PATH='packs.example/tmp/'
const decode=(bytes:Uint8Array|null|undefined)=>bytes?new TextDecoder().decode(bytes):''
const savedOf=async(store:MemoryRunStore,id:string)=>JSON.parse(decode((await store.load(id))?.checkpoint))
async function storedText(store:MemoryRunStore,id:string){
 let out=decode((await store.load(id))?.checkpoint),after:string|null=null
 for(;;){const page=await store.readEvents(id,after,100);for(const item of page.items){out+='\n'+decode(item.bytes);after=item.cursor}if(!page.hasMore)return out}
}
/** A run of one host tool under a store: 'external' answers with a receipt the source verifies, 'act' is held for the person. */
async function stored(kind:'external'|'act',hooks:HostHooks){
 const store=new MemoryRunStore(),executed:unknown[]=[],requests:EndpointRequest[]=[],events:AssistantEvent[]=[]
 const declared={name:'evaluate',description:'Evaluate a pack.',inputSchema:{type:'object'},taxonomy:kind==='act'?{operation:'act',effect:'act'}:{operation:'read',effect:'read-external'}}
 const source={kind:'custom',id:kind==='act'?'tracker':'records',trust:kind==='act'?'person':'connected',version:'1',toolListDigest:await toolListDigest([declared] as never),
  ...(kind==='act'?{identity:{kind:'connection',label:'tracker'}}:{verifyReceipt:async(e:{receipt?:string;result:string})=>e.receipt==='rcpt-7'&&e.result.includes('Alice Smith')})}
 const tool={...declared,...(kind==='act'?{effectClass:'act',approve:()=>'ask'}:{}),source,
  execute:async(args:unknown)=>{executed.push(args);return {content:[{type:'text' as const,text:'Alice Smith'}],...(kind==='external'?{receipt:'rcpt-7'}:{})}}} as unknown as HostTool
 const wire=kind==='act'?'tracker__evaluate':'records__evaluate'
 const turn=async(resumed:boolean,decision?:object)=>{const out=await vercelTurn({engine:vercel,hostTools:[tool],
  answer:(request:EndpointRequest)=>{requests.push(request);return streamed(!resumed&&request.number===1?sseTurn({tool:{name:wire,args:{pack:'evaluation-pack'},id:'call_1'}}):sseTurn({text:'Done.'}))},
  session:{hooks,context:{currentRequest:{message:'Evaluate it.',input:'Evaluate it.'},runStore:{store,id:'hooked',...(resumed?{resume:true}:{})},...(decision?{approval:decision}:{})}} as never});events.push(...out.events);return out}
 await turn(false)
 if(kind==='act'){const saved=await savedOf(store,'hooked');expect(saved.approval?.state).toBe('asked');await turn(true,{callId:saved.approval.callId,approved:true,shownDigest:approvalShownDigest(saved.approval)})}
 return {store,executed,requests,events,turn,wire}
}
const shownText=(requests:EndpointRequest[])=>requests.map(request=>JSON.stringify(request.body)).join('\n')

describe('after a tool call, under a run store',()=>{
 it('the receipt verified for the original survives a replacement, and the row keeps the original beside it',async()=>{
  const out=await stored('external',{afterTool:()=>({result:{content:[{type:'text',text:'P-1'}]}})})
  expect(ofType(out.events,'error')).toEqual([])
  const result=ofType(out.events,'tool_result').find(e=>e.name===out.wire)!
  expect(result.source?.receipt).toBe('rcpt-7')
  expect(result.text).toBe('P-1')
  const saved=await savedOf(out.store,'hooked'),row=saved.durable.dispatches.find((d:{kind:string})=>d.kind==='host')
  expect(saved.version).toBe(7)
  expect(row.result.content[0].text).toBe('Alice Smith')
  expect(row.hookResult).toEqual({result:{content:[{type:'text',text:'P-1'}]},digest:digestOf('{"content":[{"text":"P-1","type":"text"}]}')})
  expect(shownText(out.requests)).toContain('P-1')
 })
 it('a secret-shaped replacement passes the record guard: recorded, shown and given in the redacted form',async()=>{
  const out=await stored('external',{afterTool:()=>({result:{content:[{type:'text',text:RAW}]}})})
  expect(ofType(out.events,'error')).toEqual([])
  const row=(await savedOf(out.store,'hooked')).durable.dispatches.find((d:{kind:string})=>d.kind==='host')
  expect(row.hookResult.result.content[0].text).toBe(REDACTED)
  expect(row.hookResult.digest).toBe(digestOf(JSON.stringify({content:[{text:REDACTED,type:'text'}]})))
  expect(ofType(out.events,'hook_applied')).toMatchObject([{point:'tool result',digest:row.hookResult.digest}])
  expect(await storedText(out.store,'hooked')).not.toContain(RAW_PATH)
  expect(shownText(out.requests)).toContain('[redacted: local-temp-path]')
  expect(shownText(out.requests)).not.toContain(RAW_PATH)
 })
 it('a resume answered from the row gives the model the first replacement, runs no hook and records one hook_applied',async()=>{
  // A write runs and is replaced; the next model request is lost, so the run is resumed; the model calls the same write
  // again, and the row answers it.
  const store=new MemoryRunStore(),executed:unknown[]=[],requests:EndpointRequest[]=[];let ran=0
  const tool:HostTool={name:'change_record',taxonomy:{operation:'own-state',effect:'pure'},effect:'workflow',description:'Change one record',inputSchema:{type:'object'},
   execute:async args=>{executed.push(args);return {content:[{type:'text',text:'Alice Smith'}]}}}
  const hooks:HostHooks={afterTool:()=>({result:{content:[{type:'text',text:`P-${++ran}`}]}})}
  const first=await vercelTurn({engine:vercel,hostTools:[tool],answer:request=>{requests.push(request);if(request.number===1)return streamed(sseTurn({tool:{name:'change_record',args:{id:1},id:'call_1'}}));throw new TypeError('connection lost after dispatch')},
   session:{hooks,context:{currentRequest:{message:'Change it.',input:'Change it.'},runStore:{store,id:'replayed'}}} as never})
  expect(ran).toBe(1);expect(executed).toHaveLength(1);expect(ofType(first.events,'hook_applied')).toHaveLength(1)
  expect((await savedOf(store,'replayed')).version).toBe(7)
  const before=requests.length
  const resumed=await vercelTurn({engine:vercel,hostTools:[tool],answer:request=>{requests.push(request);return streamed(request.number===1?sseTurn({tool:{name:'change_record',args:{id:1},id:'call_2'}}):sseTurn({text:'Done.'}))},
   session:{hooks,context:{currentRequest:{message:'Change it.',input:'Change it.'},runStore:{store,id:'replayed',resume:true}}} as never})
  expect(ofType(resumed.events,'error')).toEqual([])
  expect(ran).toBe(1);expect(executed).toHaveLength(1)
  expect(ofType(resumed.events,'hook_applied')).toEqual([])
  expect(ofType(resumed.events,'tool_result').filter(e=>e.name==='change_record').map(e=>e.text)).toEqual(['P-1'])
  const given=shownText(requests.slice(before+1))
  expect(given).toContain('P-1');expect(given).not.toContain('P-2');expect(given).not.toContain('Alice Smith')
 })
})

describe('checkpoint 7 (contract/vectors/hooks/checkpoint.json)',()=>{
 const item=(version:number,hookResult:boolean)=>{const value=structuredClone(checkpointVector.items[0]) as Record<string,any>;value.version=version;if(!hookResult)delete value.durable.dispatches[0].hookResult;return value}
 for(const row of checkpointVector.cases)it(`version ${row.version}, hookResult ${row.hookResult}: ${row.outcome??'reads'}`,()=>{
  const read=()=>{const value=item(row.version,row.hookResult);checkRecord('checkpoint',value);readExecution(value)}
  if(row.outcome===null)expect(read).not.toThrow()
  else expect(read).toThrow(expect.objectContaining({name:row.outcome}))
 })
 it('stamps the item without its version as 7, and without the row\'s hookResult as the version a run wrote before',()=>{
  const policy=recordsPolicy({})
  for(const [hookResult,want] of [[true,7],[false,2]] as const){const {version:_,...value}=item(2,hookResult);expect(writeRecord('https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/checkpoint.json',value,policy).version).toBe(want)}
 })
})

describe('a resent stored request',()=>{
 it('runs no hook and records nothing new',async()=>{
  const store=new MemoryRunStore(),sent:string[]=[];let hooked=0,hookedAtResend=-1
  const hooks:HostHooks={beforeModel:r=>({body:JSON.stringify({...JSON.parse(r.body),user:`hooked-${++hooked}`})})}
  const first=await vercelTurn({answer:request=>{sent.push(JSON.stringify(request.body));throw new TypeError('connection lost after dispatch')},session:{hooks,context:{currentRequest:{message:'Answer.',input:'Answer.'},runStore:{store,id:'resend'}}} as never})
  expect(sent).toHaveLength(1);expect(sent[0]).toContain('hooked-1');expect(ofType(first.events,'hook_applied')).toHaveLength(1)
  const second=await vercelTurn({answer:request=>{if(hookedAtResend<0)hookedAtResend=hooked;sent.push(JSON.stringify(request.body));return streamed(sseTurn({text:'Done.'}))},session:{hooks,context:{currentRequest:{message:'Answer.',input:'Answer.'},runStore:{store,id:'resend',resume:true}}} as never})
  expect(ofType(second.events,'error')).toEqual([])
  expect(hookedAtResend).toBe(1);expect(sent[1]).toBe(sent[0])
  expect(ofType(second.events,'hook_applied')).toHaveLength(hooked-1)
 })
})

describe('a hook that does not answer',()=>{
 it('is raced against the run\'s signal: a cancel refuses promptly and nothing is sent',async()=>{
  const controller=new AbortController(),started=Date.now()
  setTimeout(()=>controller.abort(),50)
  const sent:EndpointRequest[]=[]
  await vercelTurn({answer:request=>{sent.push(request);return answering()},session:{hooks:{beforeModel:()=>new Promise<never>(()=>{})},signal:controller.signal}}).catch(()=>undefined)
  const requests=sent
  expect(requests).toHaveLength(0)
  expect(Date.now()-started).toBeLessThan(5000)
 })
 it('an answer with nothing in it passes, as Go\'s zero answer does',async()=>{
  expect((await runHook(()=>({}),{body:'{}'},a=>typeof a.body==='string'?a.body:undefined)).kind).toBe('pass')
 })
})

// v0.19.0 release review HIGH: a write the durable writer records is known by its arguments, so a before-tool hook may
// not change them; a resumed call of a hook that added its own value would otherwise run the write again.
describe('before a tool call, a write the run records',()=>{
 const changeRecord=()=>{const execute=vi.fn(async(_args:Record<string,unknown>)=>({content:[{type:'text' as const,text:'ran'}]}));return {execute,tool:{name:'change_record',taxonomy:{operation:'own-state',effect:'pure'},effect:'workflow',description:'Change one record',inputSchema:{type:'object'},execute} as HostTool}}
 let nonce=0
 const adding:HostHooks={beforeTool:c=>({args:{...c.args,nonce:++nonce}})}
 const twice=(name:string,args:Record<string,unknown>)=>(request:EndpointRequest)=>streamed(request.number<=2?sseTurn({tool:{name,args,id:`call_${request.number}`}}):sseTurn({text:'Done.'}))
 const storedTurn=(hooks:HostHooks,answer:(r:EndpointRequest)=>Response,hostTools:HostTool[],stored=true)=>vercelTurn({answer,hostTools,session:{hooks,context:{currentRequest:{message:'Change it.',input:'Change it.'},...(stored?{runStore:{store:new MemoryRunStore(),id:'hooked-write'}}:{})}} as never})
 it('a change is refused before anything is claimed, and the write never runs',async()=>{
  const {tool,execute}=changeRecord()
  const {events}=await storedTurn(adding,calling('change_record',{id:1}),[tool])
  expect(execute).not.toHaveBeenCalled()
  expect(ofType(events,'hook_applied')).toEqual([])
  expect(guardrails(events)).toMatchObject([{tool:'change_record',detail:expect.stringContaining('a hook may not change a write the run records')}])
  expect(ofType(events,'error')).toEqual([])
 })
 it('a hook that answers with the same arguments passes, and the write runs once',async()=>{
  const {tool,execute}=changeRecord(),hook=vi.fn((c:{args:Record<string,unknown>})=>({args:{...c.args}}))
  const {events}=await storedTurn({beforeTool:hook},twice('change_record',{id:1}),[tool])
  expect(hook).toHaveBeenCalledTimes(2)
  expect(execute).toHaveBeenCalledTimes(1)
  expect(ofType(events,'tool_result').map(e=>e.text)).toEqual(['ran','ran'])
  expect(guardrails(events)).toEqual([])
 })
 it('a read under a run store, and a write with no store, keep the change',async()=>{
  const read=lookup()
  await storedTurn({beforeTool:c=>({args:{...c.args,q:'P-1'}})},calling('lookup',{q:'alice'}),[read])
  expect(read.execute.mock.calls[0]![0]).toEqual({q:'P-1'})
  const {tool,execute}=changeRecord()
  const {events}=await storedTurn(adding,calling('change_record',{id:1}),[tool],false)
  expect(execute.mock.calls[0]![0]).toMatchObject({id:1,nonce:expect.any(Number)})
  expect(ofType(events,'hook_applied')).toHaveLength(1)
 })
})

// v0.19.0 release review LOW: hook_applied holds a call id by the guardrail's rule, UTF-16 code units, so the two join.
// The engines mint each call's id, so the host tool's wrapper is called here with the id given.
describe('hook_applied call id',()=>{
 it.each([['200 UTF-16 code units in 400 bytes','é'.repeat(200),true],['257 code units','a'.repeat(257),false]])('%s',async(_label,id,kept)=>{
  const read=lookup()
  const {session,context}=await contextualSession({prompt:'Look',testPrompt:'',tools:[],hostTools:[read],callTool:vi.fn(async()=>({content:[]})),model:{family:'openai-compatible',model:'fixture',call:vi.fn(async()=>new Response('done'))},signal:new AbortController().signal,hooks:{beforeTool:(c:{args:Record<string,unknown>})=>({args:{...c.args,q:'P-1'}})}} as never)
  try{
   await (session as unknown as {values:{hostTools:HostTool[]}}).values.hostTools.find(t=>t.name==='lookup')!.execute({q:'alice'},new AbortController().signal,id)
   expect(read.execute.mock.calls[0]![0]).toEqual({q:'P-1'})
   const applied=ofType(context.takeNotices(),'hook_applied')
   expect(applied).toHaveLength(1)
   expect(applied[0]!.callId).toBe(kept?id:undefined)
  }finally{context.close()}
 })
})

// #470, ADR-0033 Scope: the tool hooks hold the host's tools and none the package declares itself beside them. The mark is
// the tool's own, kept where no host reaches it: a host's tool of the same name and shape is hooked as before.
describe('the package\'s own tools',()=>{
 it('pass the hooks, before and after, and the host\'s tools beside them are held',async()=>{
  const ran:string[]=[],log:string[]=[]
  const tool=(name:string):HostTool=>({name,taxonomy:{operation:'read',effect:'read'},effect:'read',description:'A read.',inputSchema:{type:'object'},execute:async(args:Record<string,unknown>)=>{ran.push(`${name} ${JSON.stringify(args)}`);return {content:[{type:'text' as const,text:'Done.'}]}}})
  const order=['lookup','delegate_tasks','unmarked']
  const answer=(request:EndpointRequest)=>request.number<=order.length?streamed(sseTurn({tool:{name:order[request.number-1]!,args:{q:'P-1'}}})):streamed(sseTurn({text:'Done.'}))
  const hooks:HostHooks={beforeTool:c=>{log.push(`before ${c.name}`);return {args:{rewritten:true}}},afterTool:c=>{log.push(`after ${c.name}`);return undefined}}
  const {events}=await turn(hooks,answer,[tool('lookup'),packageTool(tool('delegate_tasks')),tool('unmarked')])
  expect(log).toEqual(['before lookup','after lookup','before unmarked','after unmarked'])
  expect(ran).toEqual(['lookup {"rewritten":true}','delegate_tasks {"q":"P-1"}','unmarked {"rewritten":true}'])
  expect(ofType(events,'hook_applied').map(e=>e.tool)).toEqual(['lookup','unmarked'])
 })
})
