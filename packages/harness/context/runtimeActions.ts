/** Runtime action approvals use the actual connector and the original durable writer. */
import type {SessionContext} from './session'
import type {EngineSession,McpToolResult,AssistantEvent} from '../engine'
import {canonicalJSON} from './chat'
import {durableOwner,scopeFor,hostSucceeded} from '../storage/writer'
import {prepareRuntimeAttempt,claimRuntimeAttempt,executeRuntimeAttempt,runtimePolicy,runtimeJSON,runtimeRehearsal,type RuntimeAttempt} from '../storage/runtimeActionOwner'
import {REHEARSAL_TOOL} from '../toolGate'
import type {ApprovalRecord} from '../execution/state'
import {sha256} from '../records'
import type {RuntimeAdmission} from '../storage/runtimeActionOwner'
import {admitRuntimeCall,refusalDetail} from '../principal'
import {toolFailureResult} from '../failures'
export interface RuntimeCall {
 readonly args:Record<string,unknown>
 readonly requested?:Extract<AssistantEvent,{type:'approval_requested'}>
 execute(signal:AbortSignal):Promise<McpToolResult>
}
export function installRuntimeActions(context:SessionContext,session:EngineSession,admission:()=>RuntimeAdmission){
 const acting=(name:string)=>session.tools.some(t=>t.name===name&&t._meta?.effect==='act')
 const check=(name:string,args:Record<string,unknown>,callId?:string)=>{
  context.admit(name,'runtime',args,callId)
  if(context.storageRole!=='author'||session.context?.phase==='plan'||session.context?.objective||session.childDefinition)throw context.refuse(name,'This phase admits no Runtime action. Nothing was sent.','approval refused',undefined,callId)
  if(!acting(name))throw context.refuseUnoffered(name,args)
 }
 // ADR-0029: an acting Runtime call is admitted as any act is: refused outside the scope, past expiry and after revocation, before it is asked and again before it runs, and counted only immediately before the physical call.
 const refusals=new WeakSet<object>()
 const delegated=async(name:string,count:boolean,signal:AbortSignal,callId?:string)=>{
  if(!context.principal)return
  const refusal=await admitRuntimeCall(context.principal,name,count,signal,async()=>await context.sources?.principalSkills()??[])
  if(!refusal)return
  const error=context.refuse(name,refusalDetail(name,refusal),'delegation refused',refusal,callId)
  refusals.add(error)
  throw error
 }
 const execute=async(attempt:RuntimeAttempt,callId:string,signal:AbortSignal)=>{
  claimRuntimeAttempt(attempt)
  const {name,args,source,runtime}=attempt.request
  check(name,args,callId);signal.throwIfAborted()
  const binding=session.context?.[durableOwner]
  if(!binding)throw context.refuse(name,'Runtime actions require the original durable run store. Nothing was sent.','approval refused',undefined,callId)
  const request=canonicalJSON({version:1,callId,name,args,source,runtime})
  const invoke=()=>binding.writer.invoke(scopeFor(binding,context.storageRole),'runtime','sha256:'+sha256(canonicalJSON({source,runtime})),name,request,false,async raw=>{
   if(raw!==request)throw context.refuse(name,'The prepared Runtime action changed. Nothing was sent.','approval stale',undefined,callId)
   check(name,args,callId)
   return executeRuntimeAttempt(attempt,admission,signal,async()=>{check(name,args,callId);await session.context?.authorize?.(signal)},()=>delegated(name,true,signal,callId))
  },hostSucceeded,()=>[],signal)
  context.claimTestCall(name)
  const call=()=>context.execution.wrapRead(name,invoke,{},false,{runtime:true,offered:true})(runtimeJSON(args))
  return context.sources?context.sources.runtime(call):call()
 }
 // #344: the acting experimental_evaluate, from the critic's reading or a delegated child (not a declared sub-agent), outside Plan mode and the reformat run, is a rehearsal: no approval is asked and no attempt prepared, and it is kept as a read, never as an effect. The connection owner's rehearsal channel sends it only once its rewrite to an own rehearsal: true is confirmed; without one it is refused. It is admitted under the run's delegation as the act it is served as, counted, immediately before the call. Every other acting call still takes the approved path.
 const rehearsing=(name:string)=>name===REHEARSAL_TOOL&&acting(name)&&session.context?.phase!=='plan'&&(context.storageRole==='critic'||context.storageRole==='author'&&!!session.context?.objective&&!session.childDefinition)
 context.runtimeNeedsApproval=name=>acting(name)&&!rehearsing(name)
 context.runtimeCall=async(name,args)=>{
  if(!rehearsing(name))return session.callTool(name,args)
  const rehearse=runtimeRehearsal(session.callTool)
  if(!rehearse)throw context.refuse(name,'Runtime action requires an exact approved attempt. Nothing was sent.','approval refused')
  await delegated(name,true,session.signal)
  return rehearse(name,args)
 }
 context.prepareRuntimeCall=async(name,args,callId)=>{
  if(!context.runtimeNeedsApproval(name))return
  const release=context.beginApproval(name,callId)
  try {
   check(name,args,callId)
   const binding=session.context?.[durableOwner]
   if(!binding)throw context.refuse(name,'Runtime actions require the original durable run store. Nothing was sent.','approval refused',undefined,callId)
   await delegated(name,false,session.signal,callId)
   const clean=context.output.value(args,'tool argument',true)
   await session.context?.authorize?.(session.signal);session.signal.throwIfAborted()
   const attempt=await prepareRuntimeAttempt(session.callTool,name,clean,admission(),session.signal)
   const answer=runtimePolicy(attempt)
   if(answer==='refuse')throw context.refuse(name,"The host refused this Runtime action. Nothing was sent.",'approval refused',undefined,callId)
   if(answer==='ask'){
    if(context.claimApprovalPause&&!context.claimApprovalPause(callId))throw context.refuse(name,'The invocation did not claim this approval pause. Nothing was sent.','approval pending',undefined,callId)
    const record:ApprovalRecord={...runtimeJSON(attempt.request),callId,state:'asked',marker:context.marker}
    context.execution.mutate({approval:record,version:3,status:'paused'})
    try{await binding.writer.save(binding,context.execution.snapshot('paused'),session.signal)}catch(error){context.execution.mutate({approval:undefined,status:'stopped'});context.unsavedAsk??={cause:error};throw error}
    session.signal.throwIfAborted()
    return {args:runtimeJSON(attempt.request.args),requested:{type:'approval_requested',...runtimeJSON(attempt.request),callId},execute:async()=>{throw context.refuse(name,'The Runtime action waits for the person. Nothing was sent.','approval pending',undefined,callId)}}
   }
   return {args:runtimeJSON(attempt.request.args),execute:signal=>execute(attempt,callId,signal)}
  }finally{release()}
 }
 const record=context.execution.state.approval
 if(context.execution.approvalStep==='execute'&&record?.source.kind==='runtime')context.runApproved=async signal=>{
  if(!record.runtime)throw context.refuse(record.name,'The saved Runtime action has no current execution binding. Nothing was sent.','approval stale',undefined,record.callId)
  check(record.name,record.args,record.callId)
  // As an approved call of a source: a refusal is the call's result, and the run continues with it.
  try{
   await delegated(record.name,false,signal,record.callId)
   const attempt=await prepareRuntimeAttempt(session.callTool,record.name,record.args,admission(),signal,record.runtime)
   if(canonicalJSON(attempt.request.source)!==canonicalJSON(record.source)||canonicalJSON(attempt.request.args)!==canonicalJSON(record.args))throw context.refuse(record.name,'The saved Runtime action changed. Nothing was sent.','approval stale',undefined,record.callId)
   return {result:await execute(attempt,record.callId,signal),ran:true}
  }catch(error){
   if(error instanceof Error&&refusals.has(error))return {result:toolFailureResult(error),ran:false}
   throw error
  }
 }
}
