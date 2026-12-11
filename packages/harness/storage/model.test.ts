import {describe,it,expect,vi} from 'vitest'
import fixtures from '../../../contract/fixtures/storage/model-terminals.json'
import refusals from '../../../contract/fixtures/storage/model-refusals.json'
import type {EndpointKind} from '../host'
import {quarantineModelResponse,verifyModelTerminal,DURABLE_MODEL_BYTES} from './model'
import {retryingCall} from '../engines/vercel/retry'
import {MemoryRunStore,type RunStore} from './run'
import {durableSession,durableOwner,scopeFor,ContinuationIdentityChanged,HostOutcomeUnknown,StorageOutcomeUnknown} from './writer'
import {contextualSession} from '../context/session'
import type {AssistantSession} from '../engine'
import {AIFailureError,failure} from '../failures'
const response=(body:string,streamed:boolean)=>new Response(body,{headers:{'content-type':streamed?'text/event-stream':'application/json'}})
for(const row of fixtures.cases)it(`terminal evidence: ${row.name}`,async()=>{
 const verify=()=>verifyModelTerminal(row.family as EndpointKind,row.streamed,row.body)
 if(!row.accepted){expect(verify).toThrow();await expect(quarantineModelResponse(row.family as EndpointKind,response(row.body,row.streamed),new AbortController().signal)).rejects.toThrow()}
 else{expect(verify).not.toThrow();const value=await quarantineModelResponse(row.family as EndpointKind,response(row.body,row.streamed),new AbortController().signal);expect(await value.response.text()).toBe(row.body)}
})
// #455: an answer with an error status is classed by its status whatever its body holds, with its status and the provider's retry time;
// its outcome stays unknown, because an empty or unreadable body proves no refusal. A JSON error object stays the verified refusal it was,
// and an unreadable 2xx answer stays invalid-response with neither. Handwritten cases, read by the Go tests as well.
for(const row of refusals.cases)it(`error status keeps its status and Retry-After: ${row.name}`,async()=>{
 const now=Date.parse(refusals.now),headers=new Headers((row as {headers?:Record<string,string>}).headers),type=(row as {contentType?:string}).contentType
 if(type)headers.set('content-type',type)
 // An empty body is a response with none (null), and again an empty one the answer sent (a stream with no bytes).
 for(const body of row.body===''?[null,'']:[row.body]){
  const answered=new Response(body,{status:row.status,headers}),read=quarantineModelResponse(row.family as EndpointKind,answered,new AbortController().signal,now)
  const want={version:1,source:'model',...row.failure}
  if(row.kind==='refusal'){
   const held=await read
   expect(held.refusal).toBeInstanceOf(AIFailureError);expect((held.refusal as AIFailureError).failure).toEqual(want)
   expect(await held.response.text()).toBe(row.body);expect(held.response.status).toBe(row.status)
  }else{
   const error=await read.then(()=>undefined,(cause:unknown)=>cause)
   expect(error).toBeInstanceOf(AIFailureError);expect((error as AIFailureError).failure.code).toBe(row.failure.code)
   expect({...(error as AIFailureError).failure,detail:undefined}).toEqual({...want,detail:undefined})
  }
 }
})
it('keeps the status of an error answer with no readable body: oversized, not UTF-8, cut short',async()=>{
 const now=Date.parse(refusals.now),headers={'retry-after':'60'}
 const failureOf=async(response:Response)=>quarantineModelResponse('openai-compatible',response,new AbortController().signal,now).then(()=>undefined,(cause:unknown)=>(cause as AIFailureError).failure)
 expect(await failureOf(new Response('x'.repeat(DURABLE_MODEL_BYTES+1),{status:503,headers}))).toEqual({version:1,code:'unavailable',source:'model',outcome:'unknown',status:503,retryAt:'2030-01-01T00:01:00.000Z'})
 expect(await failureOf(new Response(new Uint8Array([0xff,0xfe]),{status:404,headers}))).toEqual({version:1,code:'invalid-request',source:'model',outcome:'unknown',status:404,retryAt:'2030-01-01T00:01:00.000Z'})
 const oversized2xx=await failureOf(new Response('x'.repeat(DURABLE_MODEL_BYTES+1),{status:200,headers}))
 expect(oversized2xx).toMatchObject({code:'invalid-response',outcome:'unknown'});expect(oversized2xx).not.toHaveProperty('status');expect(oversized2xx).not.toHaveProperty('retryAt')
})
// #455: failover is decided by the failure's class alone, so an empty-bodied 429, 408 or 504 in a durable run (rate-limited or timeout,
// its outcome unknown) is offered the switch as a JSON-bodied 503 is. The failed call has closed dispatch, so the second send is refused
// before the second connection is asked: a call the first provider may have processed is never sent again silently.
for(const [name,status,body,code] of [
 ['JSON body, 503',503,'{"error":{"message":"not available"}}','unavailable'],
 ['empty body, 429',429,null,'rate-limited'],
 ['empty body, 408',408,null,'timeout'],
 ['empty body, 504',504,null,'timeout']
] as const)it(`failover after an unknown outcome is guarded: ${name}`,async()=>{
 const first=await opened('failover-'+name),{binding}=first,signal=first.session.session.signal
 const execute=vi.fn(async()=>new Response(body,{status})),offered:string[]=[],switched:unknown[]=[]
 const call=retryingCall((_suffix,_request)=>binding.writer.invokeModel(binding,'source','fixture','{}',execute,response=>quarantineModelResponse('openai-compatible',response,signal),signal),{
  signal,fallback:reason=>{offered.push(reason);return {from:'first',to:'second'}},onSwitch:event=>{switched.push(event)}
 })
 const error=await call('',{method:'POST',headers:{},body:'{}'}).then(()=>undefined,(cause:unknown)=>cause)
 expect(error).toBeDefined()
 expect(offered).toEqual([code]);expect(switched).toEqual([{from:'first',to:'second',reason:code}])
 expect(execute).toHaveBeenCalledOnce();expect(binding.writer.failed).toBe(true)
 expect(binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('unknown');first.session.context.close()
})

// #455: an error answer that is no verified refusal never closes dispatch as one: a 4xx with no readable body leaves its dispatch unknown,
// as a 5xx does, where a JSON error object of the same status is a verified refusal (a result). An answer whose status is no error status
// (1xx, 3xx, 600 and up) has no status to keep and stays invalid-response.
for(const status of [400,401,403,404,409,413,422])it(`an unverified ${status} does not close dispatch as a refusal`,async()=>{
 const first=await opened('unverified-'+status),{binding}=first,signal=first.session.session.signal
 const execute=vi.fn(async()=>new Response(null,{status})),verify=(response:Response)=>quarantineModelResponse('openai-compatible',response,signal)
 const error=await binding.writer.invokeModel(binding,'source','fixture','{}',execute,verify,signal).then(()=>undefined,(cause:unknown)=>cause)
 expect(error).toBeInstanceOf(AIFailureError);expect((error as AIFailureError).failure).toMatchObject({source:'model',outcome:'unknown',status})
 expect(binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('unknown');expect(binding.writer.failed).toBe(true)
 await expect(binding.writer.invokeModel(binding,'source','fixture','{}',execute,verify,signal)).rejects.toBeDefined()
 expect(execute).toHaveBeenCalledOnce();first.session.context.close()
})
it('a verified 4xx refusal keeps its dispatch a result, where the same status with no readable body is unknown',async()=>{
 const first=await opened('verified-4xx'),{binding}=first,signal=first.session.session.signal
 const answer=await binding.writer.invokeModel(binding,'source','fixture','{}',async()=>new Response('{"error":{"code":"rate_limit_exceeded"}}',{status:429}),response=>quarantineModelResponse('openai-compatible',response,signal),signal)
 expect(answer.status).toBe(429);expect(binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('result');expect(binding.writer.failed).toBe(false);first.session.context.close()
})
const withStatus=(response:Response,status:number)=>Object.defineProperty(response,'status',{value:status})
for(const [name,make] of [
 ['100, no body',()=>withStatus(new Response(null,{status:204}),100)],
 ['199, no body',()=>withStatus(new Response(null,{status:204}),199)],
 ['302, no body',()=>new Response(null,{status:304})],
 ['302, HTML body',()=>new Response('<html>moved</html>',{status:302,headers:{location:'/elsewhere'}})],
 ['399, no body',()=>withStatus(new Response(null,{status:204}),399)],
 ['600, no body',()=>withStatus(new Response(null,{status:204}),600)],
 ['999, no body',()=>withStatus(new Response(null,{status:204}),999)]
] as const)it(`an answer whose status is no error status stays invalid-response: ${name}`,async()=>{
 const error=await quarantineModelResponse('openai-compatible',make(),new AbortController().signal).then(()=>undefined,(cause:unknown)=>cause)
 expect(error).toBeInstanceOf(AIFailureError)
 const held=(error as AIFailureError).failure
 expect(held).toMatchObject({code:'invalid-response',source:'model',outcome:'unknown'});expect(held).not.toHaveProperty('status');expect(held).not.toHaveProperty('retryAt')
})
it('bounds oversized bodies and cancels never-ending bodies without completion proof',async()=>{
 await expect(quarantineModelResponse('openai-compatible',response('x'.repeat(DURABLE_MODEL_BYTES+1),true),new AbortController().signal)).rejects.toThrow()
 const aborted=new AbortController(),cancel=vi.fn(()=>new Promise<void>(()=>{}))
 const pending=quarantineModelResponse('openai-compatible',new Response(new ReadableStream({cancel})),aborted.signal)
 aborted.abort()
 await expect(pending).rejects.toThrow();expect(cancel).toHaveBeenCalled()
})
const opened=async(id:string,store:RunStore=new MemoryRunStore(),resume=false,call:AssistantSession['model']['call']=vi.fn())=>{
 const root=new AbortController()
 const raw:AssistantSession={prompt:'Work',testPrompt:'',tools:[],hostTools:[],callTool:vi.fn(),model:{family:'openai-compatible',model:'fixture',call},signal:root.signal,context:{currentRequest:{message:'Work',input:'Work'},runStore:{store,id,resume}}}
 const input=await durableSession(raw),session=await contextualSession(input)
 return {store,session,binding:input.context![durableOwner]!,root}
}
describe('private model completion handles',()=>{
 for(const mode of ['wrong-writer','wrong-scope','forged-copy','duplicate','stale-resume'])it(`refuses ${mode}`,async()=>{
  const first=await opened('handle'),{binding}=first
  const token=await binding.writer.startModel(binding,'source','fixture','{}')
  expect(binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('claimed')
  let target=binding,handle:object=token,other:Awaited<ReturnType<typeof opened>>|undefined
  if(mode==='wrong-writer'){other=await opened('other');target=other.binding}
  if(mode==='wrong-scope')target=scopeFor(binding,'critic')
  if(mode==='forged-copy')handle={...token}
  if(mode==='duplicate')await binding.writer.finishModel(binding,token,{ok:true})
  if(mode==='stale-resume'){other=await opened('handle',first.store,true);target=other.binding}
  // Spread retains symbols, but pointer identity still cannot recreate the capability.
  await expect(target.writer.finishModel(target,handle,{ok:true})).rejects.toBeInstanceOf(ContinuationIdentityChanged)
  expect(target.writer.failed).toBe(true);first.session.context.close();other?.session.context.close()
 })
 it('keeps an unresolved non-read host claim unknown across model cancellation and resume',async()=>{
  const first=await opened('host-barrier'),{binding}=first,calls=vi.fn(async()=>{throw Error('unknown host fixture')})
  await expect(binding.writer.invoke(binding,'host','source','write','{}',false,calls)).rejects.toThrow()
  const handle=await binding.writer.startModel(binding,'source','fixture','{}')
  await binding.writer.finishModel(binding,handle,{ok:false,error:Error('incomplete model fixture')});first.session.context.close()
  const next=await opened('host-barrier',first.store,true)
  await expect(next.binding.writer.invoke(next.binding,'host','source','write','{}',false,calls)).rejects.toBeInstanceOf(HostOutcomeUnknown)
  expect(calls).toHaveBeenCalledOnce();next.session.context.close()
 })
})

for(const mode of ['verified-refusal','pending','unverified-refusal','malformed-refusal'] as const)it(`restore preserves model identity except acknowledged verified refusal: ${mode}`,async()=>{
 const first=await opened('restore-'+mode),{binding}=first,original='{"request":"old"}',later='{"request":"later"}'
 if(mode==='verified-refusal'||mode==='malformed-refusal'){
  const invoke=binding.writer.invokeModel(binding,'source','fixture',original,async()=>new Response(mode==='malformed-refusal'?' {"error":':'{"error":{"code":"rate_limit_exceeded"}}',{status:429}),response=>quarantineModelResponse('openai-compatible',response,first.session.session.signal),first.session.session.signal)
  if(mode==='verified-refusal')expect((await invoke).status).toBe(429);else await expect(invoke).rejects.toThrow()
 }else{
  const handle=await binding.writer.startModel(binding,'source','fixture',original)
  if(mode==='unverified-refusal')await binding.writer.finishModel(binding,handle,{ok:false,error:new AIFailureError({...failure('rate-limited','model','refused'),status:429})})
 }
 first.session.context.close()
 const next=await opened('restore-'+mode,first.store,true),row=next.binding.writer.checkpoint!.durable!.dispatches[0]!
 expect(next.binding.writer.prepared(next.binding,'model','source','fixture',later)).toBe(mode==='verified-refusal'?later:original)
 expect(next.binding.writer.recovering(next.binding,'model')).toBe(mode!=='verified-refusal')
 if(mode==='verified-refusal'){expect(row.state).toBe('result');expect(row.failure?.outcome).toBe('refused')}
 next.session.context.close()
})

it('never replays an unresolved persisted non-read model claim',async()=>{
 const first=await opened('model-nonread'),{binding}=first
 await expect(binding.writer.invoke(binding,'model','source','fixture','{}',false,async()=>{throw Error('unresolved non-read model')})).rejects.toThrow()
 first.session.context.close();const next=await opened('model-nonread',first.store,true),dispatch=vi.fn()
 await expect(next.binding.writer.invokeModel(next.binding,'source','fixture','{}',dispatch,async response=>({response}),next.session.session.signal)).rejects.toBeInstanceOf(HostOutcomeUnknown)
 expect(dispatch).not.toHaveBeenCalled();next.session.context.close()
})

for(const mode of ['missing','stale','wrong','lost'] as const)it(`verified refusal remains quarantined after ${mode} acknowledgement`,async()=>{
 const memory=new MemoryRunStore();let armed=true
 const store:RunStore={durability:'memory',load:memory.load.bind(memory),readEvents:memory.readEvents.bind(memory),commit:async(transaction,signal)=>{
  const receipt=await memory.commit(transaction,signal),saved=JSON.parse(new TextDecoder().decode(transaction.checkpoint!))
  if(armed&&saved.durable.dispatches[0]?.state==='result'){
   armed=false
   if(mode==='lost')throw Error('private acknowledgement detail')
   if(mode==='missing')return undefined as never
   return {...receipt,...(mode==='stale'?{revision:transaction.expectedRevision!}:{commitId:'other-commit'})}
  }
  return receipt
 }}
 const first=await opened('refusal-ack-'+mode,store),{binding}=first,signal=first.session.session.signal
 const execute=vi.fn(async()=>new Response('{"error":{"code":"rate_limit_exceeded"}}',{status:429})),verify=(response:Response)=>quarantineModelResponse('openai-compatible',response,signal)
 await expect(binding.writer.invokeModel(binding,'source','fixture','{}',execute,verify,signal)).rejects.toBeInstanceOf(StorageOutcomeUnknown)
 expect(binding.writer.failed).toBe(true);expect(binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('claimed')
 await expect(binding.writer.invokeModel(binding,'source','fixture','{}',execute,verify,signal)).rejects.toBeInstanceOf(StorageOutcomeUnknown)
 expect(execute).toHaveBeenCalledOnce();first.session.context.close()
})

for(const mode of ['headers','iterator-return'])it(`ordinary ${mode} is not model terminal authority`,async()=>{
 const first=await opened('generic-'+mode),{binding}=first
 const execute=async()=>{if(mode==='headers')return new Response(null);return (async function*(){return 'local return'})().next()}
 await expect(binding.writer.invoke(binding,'model','source','fixture','{}',true,execute)).rejects.toThrow()
 expect(binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('unknown');first.session.context.close()
})

it('forwards root cancellation into the actual provider call before response headers',async()=>{
 let started!:()=>void,forwarded:AbortSignal|undefined
 const reached=new Promise<void>(resolve=>{started=resolve}),independent=new AbortController()
 const call=vi.fn((_suffix:string,request:Parameters<AssistantSession['model']['call']>[1])=>new Promise<Response>((_resolve,reject)=>{forwarded=request.signal;started();request.signal!.addEventListener('abort',()=>reject(request.signal!.reason),{once:true})}))
 const first=await opened('root-before-headers',new MemoryRunStore(),false,call)
 const pending=first.session.session.values.model.call('chat/completions',{method:'POST',body:'{"model":"fixture","messages":[]}',signal:independent.signal})
 try{
  await reached;first.root.abort();expect(forwarded?.aborted).toBe(true);expect(independent.signal.aborted).toBe(false)
  await expect(pending).rejects.toThrow();expect(call).toHaveBeenCalledOnce()
  expect(first.binding.writer.checkpoint!.durable!.dispatches[0]!.state).toBe('claimed')
 }finally{independent.abort();first.root.abort();await pending.catch(()=>undefined);first.session.context.close()}
})
