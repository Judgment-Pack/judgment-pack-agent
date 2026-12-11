import {it,expect,vi} from 'vitest'
import {vercel} from '../engines/vercel'
import {deepagents} from '../engines/deepagents'
import type {AssistantSession,AssistantEvent} from '../engine'
import {MemoryRunStore,type RunStore} from './run'
import {AIFailureError} from '../failures'

// #407: a model call that fails with its outcome unknown closes dispatch, and the run ends with that model failure, as
// its dispatch row records it, and then end: never a storage failure for the commit the closed writer refused. The
// TypeScript hands a closed writer's events on as they are (persistedExecute), so this holds here and is pinned, as
// go/adapter/modelfailuretests holds the Go adapters to the same report.

const input=(store:RunStore,id:string,call:AssistantSession['model']['call'],signal:AbortSignal,family:AssistantSession['model']['family']='openai-compatible'):AssistantSession=>({
 prompt:'Say hello.',testPrompt:'',tools:[],hostTools:[],callTool:vi.fn(),
 model:{family,model:'fixture',call},signal,allowConversation:true,interactive:false,critic:'off',context:{currentRequest:{message:'Hello.',input:'Hello.'},runStore:{store,id}}
})
const consume=async(iterator:AsyncIterator<AssistantEvent>)=>{const events:AssistantEvent[]=[];for(;;){const next=await iterator.next();if(next.done)return events;events.push(next.value)}}
const answered=(status:number,type:string,body:string)=>async()=>new Response(body,{status,headers:{'content-type':type}})
const said='{"error":{"message":"not available"}}'

for(const engine of [vercel,deepagents])for(const [name,call,source,code] of [
 ['refused (a body that is no JSON object keeps the class its status says, #455)',answered(403,'text/plain','forbidden'),'model','permission'],
 ['an answer that is no JSON, though its status is a success',answered(200,'text/plain','forbidden'),'model','invalid-response'],
 ['unreachable (bad gateway)',answered(502,'application/json',said),'model','unavailable'],
 ['token failed (unavailable)',answered(503,'application/json',said),'model','unavailable'],
 ['unreachable (no answer)',async()=>{throw new AIFailureError({version:1,code:'connection-lost',source:'model',outcome:'unknown'})},'model','connection-lost'],
 ['token failed (rejected by the relay)',async()=>{throw new AIFailureError({version:1,code:'authentication',source:'desk',outcome:'not-started'})},'desk','authentication'],
] as const)it(`${engine.id}: a failed model call is the run's failure, not a storage failure (${name})`,async()=>{
 const memory=new MemoryRunStore(),abort=new AbortController(),model=vi.fn(call)
 const events=await consume(engine.start(input(memory,'failed-'+engine.id+name,model,abort.signal))[Symbol.asyncIterator]())
 const errors=events.filter((e):e is Extract<AssistantEvent,{type:'error'}>=>e.type==='error')
 expect(errors,JSON.stringify(events.map(e=>e.type))).toHaveLength(1)
 expect(errors[0]!.failure?.source).toBe(source);expect(errors[0]!.failure?.code).toBe(code)
 expect(events.filter(e=>e.type==='end')).toHaveLength(1);expect(events.at(-1)!.type).toBe('end')
 expect(model).toHaveBeenCalledOnce()
 const saved=JSON.parse(new TextDecoder().decode((await memory.load('failed-'+engine.id+name))!.checkpoint!)),row=saved.durable.dispatches[0]
 expect(saved.durable.dispatches).toHaveLength(1);expect(row.state).toBe('unknown');expect(row.failure).toEqual(errors[0]!.failure)
})

// #455: an answer with an error status and an empty or non-JSON body keeps its status, its class and the provider's Retry-After, on every
// family, whatever its content type says, and its outcome stays unknown, so dispatch closes as it does for any answer that proves no refusal.
const family3=['openai-compatible','anthropic','gemini'] as const
for(const engine of [vercel,deepagents])for(const family of family3)for(const [name,make,status,code,retry] of [
 ['empty body, 429, Retry-After in seconds',()=>new Response(null,{status:429,headers:{'retry-after':'120'}}),429,'rate-limited','seconds'],
 ['HTML body, 503, Retry-After as a date',()=>new Response('<html>down</html>',{status:503,headers:{'content-type':'text/html','retry-after':new Date(Date.now()+90_000).toUTCString()}}),503,'unavailable','date'],
 ['streamed content type, empty body, 429',()=>new Response(null,{status:429,headers:{'content-type':'text/event-stream','retry-after':'30'}}),429,'rate-limited','seconds'],
 ['empty body, 500, no Retry-After',()=>new Response(null,{status:500}),500,'unavailable',''],
] as const)it(`${engine.id}: ${family}: an error status with an unreadable body keeps its status and Retry-After (${name})`,async()=>{
 const id=`status-${engine.id}-${family}-${name}`,memory=new MemoryRunStore(),model=vi.fn(async()=>make())
 const events=await consume(engine.start(input(memory,id,model,new AbortController().signal,family))[Symbol.asyncIterator]())
 const errors=events.filter((e):e is Extract<AssistantEvent,{type:'error'}>=>e.type==='error')
 expect(errors,JSON.stringify(events.map(e=>e.type))).toHaveLength(1)
 const failure=errors[0]!.failure!
 expect(failure).toMatchObject({source:'model',code,outcome:'unknown',status})
 if(retry==='')expect(failure.retryAt).toBeUndefined()
 else{const wait=Date.parse(failure.retryAt!)-Date.now();expect(wait).toBeGreaterThan(20_000);expect(wait).toBeLessThan(130_000)}
 expect(events.filter(e=>e.type==='end')).toHaveLength(1);expect(model).toHaveBeenCalledOnce()
 const row=JSON.parse(new TextDecoder().decode((await memory.load(id))!.checkpoint!)).durable.dispatches[0]
 expect(row.state).toBe('unknown');expect(row.failure).toEqual(failure)
})
