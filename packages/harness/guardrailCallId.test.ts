// @vitest-environment node
// ADR-0031 at the session boundary: with guardrail.callId on, the guardrail that refuses one call carries that
// call's id and is event 3; off, its bytes are what the earlier release wrote; a resume keeps the setting.
import {describe,it,expect,beforeEach} from 'vitest'
import chains from '../../contract/vectors/principal/chains.json'
import delegationVector from '../../contract/vectors/guardrail-call-id/delegation-refused.json'
import principalEvents from '../../contract/vectors/principal/events.json'
import planVector from '../../contract/vectors/guardrail-call-id/plan-update-refused.json'
import planOff from '../../contract/vectors/plan/update-refused.json'
import {managedContext} from './context/managed'
import {readRunEvent} from './recordReader'
import {type ExecutionCheckpoint} from './execution/state'
import {toolListDigest} from './toolSources'
import {normalize} from './thinking'
import {configureHarness} from './host'
import {testHost} from './testing/host'
import type {RunPrincipal} from './principal'
import type {AssistantEvent,AssistantSession,HostTool} from './engine'

beforeEach(()=>configureHarness(testHost()))
const T='2026-10-30T01:00:00.000Z'
// The vector's chains, by name: root, child, reissued, otherActor, otherSubject.
const CHAINS={root:0,child:1,reissued:2,otherActor:3,otherSubject:4} as const
const principalOf=(chain:keyof typeof CHAINS='root',over:Partial<RunPrincipal>={}):RunPrincipal=>({chain:JSON.stringify(chains.items[CHAINS[chain]]),keys:chains.keys,software:chains.software,audience:chains.audience,clock:()=>Date.parse(T),admission:()=>({admission:'admit'}),...over})

async function hostTools(ran:string[]):Promise<HostTool[]>{
 const group=([['read_note','read'],['delete_note','act']] as const).map(([name,effect]):HostTool=>({name,description:name,inputSchema:{type:'object'},taxonomy:{operation:effect,effect} as HostTool['taxonomy'],...(effect==='act'?{approve:()=>'allow' as const}:{}),execute:async()=>{ran.push(name);return {content:[{type:'text',text:'done'}]}},source:{kind:'custom',id:'notes',trust:'first-party'} as HostTool['source']}))
 const digest=await toolListDigest(group.map(t=>({name:t.name,description:t.description,inputSchema:t.inputSchema,taxonomy:t.taxonomy})) as never)
 return group.map(t=>({...t,source:{...t.source!,toolListDigest:digest}}))
}
const session=(tools:HostTool[],principal?:RunPrincipal,execution?:ExecutionCheckpoint,callId?:boolean,conversation=false):AssistantSession=>({...(conversation?{allowConversation:true}:{}),...(callId===undefined?{}:{policy:{version:2,guardrail:{callId}}}),prompt:'Current request',testPrompt:'',tools:[],hostTools:tools,callTool:async()=>({content:[]}),model:{family:'openai-compatible',model:'small',call:async()=>{throw Error('no model call here')}},thinking:normalize('off','openai-compatible'),signal:new AbortController().signal,context:{currentRequest:{message:'Current request',input:'Current request'},...(principal?{principal}:{}),...(execution?{execution}:{})}} as AssistantSession)

async function run(given:AssistantSession):Promise<AssistantEvent[]>{
 const events:AssistantEvent[]=[]
 for await(const event of managedContext(given,async function*(ready){
  for(const [id,name] of [['c1','notes__read_note'],['c2','notes__delete_note']] as const){
   const tool=ready.values.hostTools.find(t=>t.name===name)!
   yield {type:'tool_call' as const,callId:id,name,args:{}}
   let text='done',isError=false
   try{await tool.execute({},ready.signal,id)}catch(error){text=(error as Error).message;isError=true}
   yield {type:'tool_result' as const,callId:id,name,isError,text}
  }
  yield {type:'end' as const}
 }))events.push(event)
 return events
}
const checkpointOf=(events:AssistantEvent[])=>[...events].reverse().find(e=>e.type==='execution_checkpoint') as Extract<AssistantEvent,{type:'execution_checkpoint'}>|undefined


const refusalOf=(events:AssistantEvent[])=>events.find(e=>e.type==='guardrail'&&e.reason==='delegation refused') as Extract<AssistantEvent,{type:'guardrail'}>

describe('a guardrail that carries the call it refuses (ADR-0031)',()=>{
 it('names the refused call by the id its tool_call and tool_result carry, as event 3, and both readers read it',async()=>{
  const events=await run(session(await hostTools([]),principalOf(),undefined,true))
  const refusal=refusalOf(events)
  expect(JSON.parse(JSON.stringify(refusal))).toEqual(delegationVector.items[0])
  const same=events.filter(e=>(e.type==='tool_call'||e.type==='tool_result')&&e.name==='notes__delete_note').map(e=>(e as {callId:string}).callId)
  expect(same).toEqual(['c2','c2'])
  expect(readRunEvent(JSON.parse(JSON.stringify(refusal)))).toEqual(refusal)
  // A run-level refusal never carries one, and a guardrail that is of one call never carries it with the option off.
  expect(events.filter(e=>e.type==='guardrail'&&e!==refusal).every(e=>(e as {callId?:string}).callId===undefined)).toBe(true)
 })
 it('writes the bytes the earlier release wrote with the option off or false',async()=>{
  const bare=refusalOf(await run(session(await hostTools([]),principalOf())))
  for(const setting of [undefined,false]){
   const held=refusalOf(await run(session(await hostTools([]),principalOf(),undefined,setting)))
   expect(JSON.stringify(held)).toBe(JSON.stringify(bare))
   expect('callId' in held).toBe(false)
  }
  expect(JSON.stringify(bare)).toBe(JSON.stringify({...bare,callId:undefined}))
  // The same event with the option off is principal/events.json's, byte for byte.
  expect(JSON.parse(JSON.stringify(bare))).toEqual(principalEvents.items.find(e=>e.reason==='delegation refused'&&e.tool==='notes__delete_note'))
 })
 it('continues a run only under the setting it began with (guardrail-call-id-changed)',async()=>{
  const off=checkpointOf(await run(session(await hostTools([]),principalOf())))!.checkpoint
  const on=checkpointOf(await run(session(await hostTools([]),principalOf(),undefined,true)))!.checkpoint
  expect(on.policy!['guardrail.callId']).toMatchObject({value:true})
  expect(off.policy!['guardrail.callId']).toBeUndefined()
  for(const [saved,setting] of [[off,true],[on,undefined],[on,false]] as const){
   const ran:string[]=[]
   const events=await run(session(await hostTools(ran),principalOf(),{...structuredClone(saved),status:'running'},setting))
   expect(ran).toEqual([])
   expect(events.find(e=>e.type==='error')).toMatchObject({failure:{code:'stale-state'}})
   expect(JSON.stringify(events)).toContain('guardrail-call-id-changed')
  }
  const ran:string[]=[]
  const events=await run(session(await hostTools(ran),principalOf(),{...structuredClone(on),status:'running'},true))
  expect(ran).toEqual(['read_note'])
  expect(refusalOf(events)).toMatchObject({callId:'c2',version:3})
 })
})

// Calls made in one turn: every call is announced, all run at once, then every result is told, as an engine that runs a turn's calls together does.
type Call={id:string;name:string;args:Record<string,unknown>}
async function turn(given:AssistantSession,calls:Call[]):Promise<AssistantEvent[]>{
 const events:AssistantEvent[]=[]
 for await(const event of managedContext(given,async function*(ready){
  const tools=calls.map(c=>ready.values.hostTools.find(t=>t.name===c.name)!)
  for(const c of calls)yield {type:'tool_call' as const,callId:c.id,name:c.name,args:c.args}
  const done=await Promise.all(calls.map(async(c,at)=>{try{await tools[at]!.execute(c.args,ready.signal,c.id);return {isError:false,text:'done'}}catch(error){return {isError:true,text:(error as Error).message}}}))
  for(const [at,c] of calls.entries())yield {type:'tool_result' as const,callId:c.id,name:c.name,isError:done[at]!.isError,text:done[at]!.text}
  yield {type:'end' as const}
 }))events.push(event)
 return events
}
const guardrails=(events:AssistantEvent[],tool:string)=>events.filter(e=>e.type==='guardrail'&&e.tool===tool) as Extract<AssistantEvent,{type:'guardrail'}>[]
const idsOf=(events:AssistantEvent[],tool:string)=>guardrails(events,tool).map(e=>(e as {callId?:string}).callId)
const unknownField:Call={id:'c3',name:'update_plan',args:{explanation:'Start',plan:[{step:'Inspect',status:'pending',bogus:1}]}}
const longExplanation:Call={id:'c3',name:'update_plan',args:{explanation:'x'.repeat(2001),plan:[{step:'Inspect',status:'pending'}]}}

describe('an update_plan refusal that carries the call it refuses (ADR-0031)',()=>{
 // The two early refusals (an unknown step field, an over-long explanation) and the plan rules' own: each is the call's.
 it.each([['an unknown step field',unknownField],['an explanation over 2000 characters',longExplanation],['a plan the rules refuse',{id:'c3',name:'update_plan',args:{explanation:'Start',plan:[{step:'Inspect',status:'in_progress'},{step:'Review',status:'in_progress'}]}}]] as const)('names the call with the option on, for %s, and not with it off',async(_,call)=>{
  const on=guardrails(await turn(session(await hostTools([]),undefined,undefined,true,true),[call]),'update_plan')
  expect(on.map(e=>JSON.parse(JSON.stringify(e)))).toEqual(planVector.items)
  expect(readRunEvent(JSON.parse(JSON.stringify(on[0])))).toEqual(on[0])
  for(const setting of [undefined,false]){
   const off=guardrails(await turn(session(await hostTools([]),undefined,undefined,setting,true),[call]),'update_plan')
   expect(off.map(e=>JSON.parse(JSON.stringify(e)))).toEqual(planOff.items)
   expect(JSON.stringify(off[0])).not.toContain('callId')
  }
 })
})

describe('calls refused in one turn',()=>{
 it('each carries its own id, and none carries another call\'s',async()=>{
  const calls:Call[]=[{id:'p1',name:'notes__delete_note',args:{}},{id:'p2',name:'update_plan',args:unknownField.args},{id:'p3',name:'update_plan',args:longExplanation.args},{id:'p4',name:'notes__read_note',args:{}}]
  const events=await turn(session(await hostTools([]),principalOf(),undefined,true,true),calls)
  expect(idsOf(events,'notes__delete_note')).toEqual(['p1'])
  expect(idsOf(events,'update_plan').sort()).toEqual(['p2','p3'])
  expect(guardrails(events,'notes__read_note')).toEqual([])
  // Off, none of them carries one.
  const off=await turn(session(await hostTools([]),principalOf(),undefined,undefined,true),calls)
  expect([...idsOf(off,'notes__delete_note'),...idsOf(off,'update_plan')]).toEqual([undefined,undefined,undefined])
  // A call's id is the one its own tool_call carries: the plan refusals are told apart by their order of arrival.
  expect(idsOf(events,'update_plan')).toEqual(events.filter(e=>e.type==='tool_call'&&e.name==='update_plan').map(e=>(e as {callId:string}).callId))
 })
})

describe('a memory refusal that carries the call it refuses (ADR-0031)',()=>{
 it('names the call with the option on, and not with it off',async()=>{
  const call:Call={id:'m1',name:'remember',args:{kind:'bad',text:''}}
  expect(idsOf(await turn(session(await hostTools([]),undefined,undefined,true,true),[call]),'remember')).toEqual(['m1'])
  expect(idsOf(await turn(session(await hostTools([]),undefined,undefined,undefined,true),[call]),'remember')).toEqual([undefined])
 })
})
