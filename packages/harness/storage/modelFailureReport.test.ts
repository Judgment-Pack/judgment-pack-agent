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

const input=(store:RunStore,id:string,call:AssistantSession['model']['call'],signal:AbortSignal):AssistantSession=>({
 prompt:'Say hello.',testPrompt:'',tools:[],hostTools:[],callTool:vi.fn(),
 model:{family:'openai-compatible',model:'fixture',call},signal,allowConversation:true,interactive:false,critic:'off',context:{currentRequest:{message:'Hello.',input:'Hello.'},runStore:{store,id}}
})
const consume=async(iterator:AsyncIterator<AssistantEvent>)=>{const events:AssistantEvent[]=[];for(;;){const next=await iterator.next();if(next.done)return events;events.push(next.value)}}
const answered=(status:number,type:string,body:string)=>async()=>new Response(body,{status,headers:{'content-type':type}})
const said='{"error":{"message":"not available"}}'

for(const engine of [vercel,deepagents])for(const [name,call,source,code] of [
 ['refused (a body that is no JSON object)',answered(403,'text/plain','forbidden'),'model','invalid-response'],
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
