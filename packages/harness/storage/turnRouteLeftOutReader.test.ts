import {describe,expect,it,vi} from 'vitest'
import {vercel} from '../engines/vercel'
import {deepagents} from '../engines/deepagents'
import {MemoryRunStore} from './run'
import {leftOutRefusal} from '../engines/contract'
import type {AssistantEvent,AssistantSession} from '../engine'
import type {RouteSelection} from '../turnRoute'

// agent#449: under a decided turn route that does not offer the history readers, a call to a reader the host left out (by name, or with the whole family) is answered as it is without a route: the left-out refusal and its guardrail. The route is kept, nothing is pending, no route_widened is said, and the next request offers what the first did. go/adapter/eino and go/adapter/agent carry the same cases.
const reply=(name?:string,args:Record<string,unknown>={})=>new Response(JSON.stringify({id:'fixture',object:'chat.completion',model:'fixture',choices:[{index:0,message:{role:'assistant',content:name?null:'Done.',...(name?{tool_calls:[{id:'fixed-call',type:'function',function:{name,arguments:JSON.stringify(args)}}]}:{})},finish_reason:name?'tool_calls':'stop'}],usage:{prompt_tokens:3,completion_tokens:2}}),{headers:{'content-type':'application/json'}})
const toolNames=(body:string)=>((JSON.parse(body).tools??[]) as {function:{name:string}}[]).map(t=>t.function.name).sort()
async function consume(stream:AsyncIterable<AssistantEvent>){const events:AssistantEvent[]=[];for await(const event of stream)events.push(event);return events}

for(const engine of [vercel,deepagents])describe(`${engine.id} a left-out history reader under a decided route (agent#449)`,()=>{
 for(const leaveOutTools of [['read_window'],['history']])for(const tools of [[],['lookup']])it(`is refused, never widening the route: left out ${leaveOutTools} under a route offering [${tools}]`,async()=>{
  const store=new MemoryRunStore(),bodies:string[]=[],route:RouteSelection={route:'direct',tier:'off',skills:[],tools,operations:'all',planning:'withheld'}
  const session:AssistantSession={prompt:'Inspect the evidence.',testPrompt:'',model:{family:'openai-compatible',model:'fixture',call:async(_suffix,request)=>{bodies.push(request.body);return bodies.length===1?reply('read_window',{id:'x'}):reply()}},tools:[],hostTools:[{name:'lookup',description:'Read a value.',inputSchema:{type:'object',properties:{}},effect:'read',taxonomy:{operation:'read',effect:'read'},execute:vi.fn(async()=>({content:[{type:'text',text:'Value.'}]}))}],callTool:vi.fn(),allowConversation:true,interactive:false,critic:'off',signal:new AbortController().signal,route,policy:{version:2,routing:{mode:'rules',tiers:['off','on']}},leaveOutTools,context:{connection:{connectionId:'provider',connectionRevision:'one'},connectionRevisions:{provider:'one'},currentRequest:{message:'Inspect evidence',input:'Fixed.'},runStore:{store,id:'route-left-out-reader'}}} as AssistantSession
  const events=await consume(engine.start(session))
  expect(events.filter(e=>e.type==='error')).toEqual([])
  expect(events.filter(e=>e.type==='route_widened')).toEqual([])
  expect(bodies).toHaveLength(2);expect(toolNames(bodies[1]!)).toEqual(toolNames(bodies[0]!))
  const flow=events.filter(e=>(e.type==='tool_call'||e.type==='tool_result')&&e.name==='read_window'||e.type==='guardrail'&&e.tool==='read_window')
  expect(flow.map(e=>e.type)).toEqual(['tool_call','guardrail','tool_result'])
  expect(flow[1]).toMatchObject({type:'guardrail',tool:'read_window',action:'refused',detail:leftOutRefusal('read_window')})
  expect(flow[2]).toMatchObject({type:'tool_result',name:'read_window',isError:true})
  expect((flow[2] as {text:string}).text).toContain(leftOutRefusal('read_window'))
  const cp=JSON.parse(new TextDecoder().decode((await store.load('route-left-out-reader'))!.checkpoint!))
  expect(cp.turnRoute).toMatchObject({route:'direct',widened:false})
 })
})
