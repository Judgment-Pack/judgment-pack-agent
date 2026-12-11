import {it,expect} from 'vitest'
import {vercel} from './vercel'
import {deepagents} from './deepagents'
import {normalize} from '../thinking'
import type {AssistantEvent,AssistantSession} from '../engine'

// agent#455: an answer with an error status and an empty or non-JSON body keeps its status, its class and its Retry-After on every
// family and on both model engines, in a whole read and in a read whose content type says a stream. The outcome is the one the status
// says here (a run with no durable store); storage/modelFailureReport.test.ts holds the same answers to a durable run, where the
// outcome stays unknown because no body proves the refusal, and go/adapter/modelfailuretests holds the Go adapter to both.
const families=['openai-compatible','anthropic','gemini'] as const
const answers=[
 {name:'empty body, 429, Retry-After in seconds',make:()=>new Response(null,{status:429,headers:{'Retry-After':'120'}}),code:'rate-limited',outcome:'refused',status:429,retry:true},
 {name:'HTML body, 429, Retry-After as an HTTP date',make:()=>new Response('<html>slow down</html>',{status:429,headers:{'Content-Type':'text/html','Retry-After':new Date(Date.now()+90_000).toUTCString()}}),code:'rate-limited',outcome:'refused',status:429,retry:true},
 {name:'streamed content type, empty body, 503',make:()=>new Response(null,{status:503,headers:{'Content-Type':'text/event-stream','Retry-After':'30'}}),code:'unavailable',outcome:'unknown',status:503,retry:true},
 {name:'empty body, 500, no Retry-After',make:()=>new Response(null,{status:500}),code:'unavailable',outcome:'unknown',status:500,retry:false}
] as const
for(const engine of [vercel,deepagents])for(const family of families)for(const answer of answers)it(`${engine.id}: ${family}: ${answer.name}`,async()=>{
 const session:AssistantSession={prompt:'Explain this',context:{currentRequest:{message:'Explain this',input:'Supplied facts'}},testPrompt:'',tools:[],hostTools:[],callTool:async()=>({}),allowConversation:true,interactive:true,model:{family,model:'fixture',call:async()=>answer.make()},thinking:normalize('off',family),signal:new AbortController().signal}
 const events:AssistantEvent[]=[];for await(const e of engine.start(session))events.push(e)
 expect(events.filter(e=>e.type==='error')).toHaveLength(1);expect(events.filter(e=>e.type==='end')).toHaveLength(1)
 const failure=events.find(e=>e.type==='error')?.failure
 expect(failure).toMatchObject({code:answer.code,source:'model',outcome:answer.outcome,status:answer.status})
 if(answer.retry){const wait=Date.parse(failure!.retryAt!)-Date.now();expect(wait).toBeGreaterThan(20_000);expect(wait).toBeLessThan(130_000)}
 else expect(failure?.retryAt).toBeUndefined()
})
