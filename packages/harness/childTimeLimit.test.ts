// ADR-0032: what a delegated child's time limit does in a task-steps run, on a clock a test moves by hand (no test waits on
// a wall clock). The Go twin is go/adapter/delegate/child_time_limit_test.go; the two run the same scenarios.
import {describe,it,expect,vi} from 'vitest'
import {vercel} from './engines/vercel'
import {withDelegation} from './delegation'
import {MemoryRunStore,type RunStore} from './storage/run'
import {LimitClock,TIME_LIMIT,childTimeLimitStopsRun,type DelegationClock} from './childTimeLimit'
import nativeDeclaration from '../../contract/testdata/task-steps/native-subagent.json'
import type {AssistantEvent,AssistantSession} from './engine'
import {subagentDigest,type SubagentDeclaration} from './subagents'
import {contextualSession} from './context/session'

/** The declared child's time limit in these tests (its bounds.milliseconds). */
const LIMIT=nativeDeclaration.bounds.milliseconds
const ID='task-steps-183'

class FakeClock implements DelegationClock {
 at=Date.UTC(2026,11,1)
 private timers:{at:number;run:()=>void;stopped:boolean;fired:boolean}[]=[]
 now(){return this.at}
 after(ms:number,run:()=>void){const timer={at:this.at+ms,run,stopped:false,fired:false};this.timers.push(timer);return()=>{timer.stopped=true}}
 advance(ms:number){
  this.at+=ms
  for(const timer of this.timers)if(!timer.stopped&&!timer.fired&&timer.at<=this.at){timer.fired=true;timer.run()}
 }
}
/** A store whose every commit takes a long time on the fake clock: the store a child's provider time must not be spent on. */
const slowStore=(inner:MemoryRunStore,clock:FakeClock,each:number):RunStore=>({durability:'memory',load:inner.load.bind(inner),readEvents:inner.readEvents.bind(inner),commit:async(value,signal)=>{clock.advance(each);return inner.commit(value,signal)}})

const wire=(name?:string,args?:unknown):Response=>{
 const delta=name?{tool_calls:[{index:0,id:crypto.randomUUID(),type:'function',function:{name,arguments:JSON.stringify(args)}}]}:{content:'Evidence checked.'}
 return new Response('data: '+JSON.stringify({id:'fixture',object:'chat.completion.chunk',model:'fixture',choices:[{index:0,delta,finish_reason:name?'tool_calls':'stop'}],usage:{prompt_tokens:2,completion_tokens:1}})+'\n\ndata: [DONE]\n\n',{headers:{'content-type':'text/event-stream'}})
}
const lookup={name:'lookup',effect:'read' as const,taxonomy:{operation:'read' as const,effect:'read' as const},description:'Read supplied evidence.',inputSchema:{type:'object'},execute:async()=>({content:[{type:'text' as const,text:'Evidence.'}]})}
/** The declared child with a one-millisecond bound: real time alone passes it, and no time passes on the fake clock. */
const quick:SubagentDeclaration={...(nativeDeclaration as SubagentDeclaration),bounds:{...nativeDeclaration.bounds,milliseconds:1}}
quick.pinnedDigest=await subagentDigest(quick)

/** One task-steps run of #304: a parent that plans one step and delegates it, and a child whose provider either answers at once or spends its whole time limit. */
class LimitRun {
 clock=new FakeClock()
 memory=new MemoryRunStore()
 store:RunStore=this.memory
 parent=0
 child=0
 events:AssistantEvent[]=[]
 bodies:string[]=[]
 /** Real time a child's request takes before it answers. */
 sleep=0
 /** A provider that does not notice its request was aborted: the limit is spent while the request is in flight, but no request is cut short. */
 unhurried=false
 constructor(public member:''|'task-fails'|'run-stops',private spends:(call:number)=>boolean=()=>false,private declared:SubagentDeclaration=nativeDeclaration as SubagentDeclaration){}
 private policy(member=this.member){return {version:2 as const,concurrency:{children:1,requests:1},...(member===''?{}:{delegation:{childTimeLimit:member}})}}
 async saved(){return JSON.parse(new TextDecoder().decode((await this.memory.load(ID))!.checkpoint!))}
 private session(resume:boolean,member=this.member):AssistantSession{
  const call:AssistantSession['model']['call']=async(_suffix,request)=>{
   if(!String(request.body).includes('"name":"delegate_plan_steps"')){
    const call=++this.child
    if(this.sleep)await new Promise(resolve=>setTimeout(resolve,this.sleep))
    if(this.spends(call)){
     this.clock.advance(LIMIT)
     if(request.signal?.aborted&&!this.unhurried)throw request.signal.reason??new DOMException('The operation was aborted','AbortError')
    }
    return wire()
   }
   const stage=++this.parent
   this.bodies.push(String(request.body))
   if(resume)return wire()
   if(stage===1)return wire('update_plan',{explanation:'Inspect source.',plan:[{step:'Inspect source',status:'pending',budget:{requests:2},delegation:{id:this.declared.id,digest:this.declared.pinnedDigest,source:this.declared.source}}]})
   if(stage===2)return wire('delegate_plan_steps',{planRevision:(await this.saved()).planState.revision,steps:['step-1']})
   return wire()
  }
  return {prompt:'Work',testPrompt:'',allowConversation:true,interactive:true,critic:'off',tools:[],hostTools:[lookup],callTool:vi.fn(),model:{family:'openai-compatible',model:'fixture',call},signal:new AbortController().signal,
   subagents:[this.declared],policy:this.policy(member),
   context:{taskSteps:true,requestCap:8,currentRequest:{message:'Work',input:'Work'},runStore:{store:this.store,id:ID,...(resume?{resume:true}:{})}}}
 }
 async run(resume=false,member=this.member){
  this.events=[]
  for await(const event of withDelegation(vercel,{clock:this.clock}).start(this.session(resume,member)))this.events.push(event)
 }
 errors(){return this.events.filter((event):event is Extract<AssistantEvent,{type:'error'}>=>event.type==='error')}
 /** The last delegated_task event of the child. */
 task(){return this.events.filter((event):event is Extract<AssistantEvent,{type:'delegated_task'}>=>event.type==='delegated_task').at(-1)?.task}
 async status():Promise<string>{return (await this.saved()).status}
}
/** Fails where a time limit is reported as a person's stop. */
const noPersonsStop=(events:AssistantEvent[])=>{for(const event of events){const raw=JSON.stringify(event);expect(raw,'a time limit was reported as a person\'s stop').not.toMatch(/"cancelled"|The response was stopped/)}}

describe('#304 a delegated child\'s time limit in a task-steps run',()=>{
 for(const member of ['','task-fails'] as const)it(`member=${member||'unset'}: fails the task, the parent carries on, a finished run is not asked again`,async()=>{
  const l=new LimitRun(member,call=>call===1)
  await l.run()
  expect(l.errors(),JSON.stringify(l.events.filter(e=>e.type!=='message_progress'))).toEqual([])
  noPersonsStop(l.events)
  const task=l.task()!
  expect({state:task.state,problem:task.problem,code:task.failure?.code,outcome:task.failure?.outcome}).toEqual({state:'failed',problem:TIME_LIMIT,code:'timeout',outcome:'unknown'})
  expect(task.result).toBeUndefined()
  expect([l.parent,l.child,await l.status()]).toEqual([3,1,'complete'])
  // What the parent is told of the task is the same time-limit failure.
  expect(l.bodies.at(-1)).toContain('reached its time limit')
  // A finished run is not asked again (#304 item 5; #328): a resume sends nothing.
  await l.run(true)
  expect(l.parent).toBe(3)
  expect(l.errors().map(e=>e.message)).toEqual([expect.stringContaining('RunComplete')])
 })
 it('a sub-agent\'s time bound is the provider-time limit, not the engine\'s turn clock: a child with a one-millisecond bound answered after real time passed completes',async()=>{
  const l=new LimitRun('task-fails',()=>false,quick)
  l.sleep=80
  await l.run()
  expect(l.errors(),JSON.stringify(l.errors())).toEqual([])
  expect({state:l.task()?.state,failure:l.task()?.failure}).toEqual({state:'complete',failure:undefined})
  expect([l.parent,l.child,await l.status()]).toEqual([3,1,'complete'])
 })
 it('run-stops: one time-limit error, never a person\'s stop, and the head is not complete',async()=>{
  const l=new LimitRun('run-stops',call=>call===1)
  await l.run()
  const errors=l.errors()
  expect(errors.map(e=>e.failure?.code),JSON.stringify(errors)).toEqual(['timeout'])
  expect(errors[0]!.message).toBe(TIME_LIMIT)
  noPersonsStop(l.events)
  // The task's record is out before the run's one error, and the run ends after it.
  expect(l.events.filter(e=>e.type!=='policy_resolved'&&e.type!=='execution_checkpoint'&&e.type!=='message_progress'&&e.type!=='usage').slice(-3).map(e=>e.type==='delegated_task'?e.task.state:e.type)).toEqual(['failed','error','end'])
  expect([l.parent,l.child]).toEqual([2,1])
  // A time-limit stop is not a person's stop: the head is as a stopped run leaves it, not complete and not stopped by a person.
  expect(await l.status()).toBe('running')
 })
 it('run-stops: a limit spent with no request cut short stops the run with the one time-limit error, as a request aborted does',async()=>{
  // The request ran to its end past the limit: the limit was reached between requests as far as the run can tell, and the run stops however it was reached.
  const l=new LimitRun('run-stops',call=>call===1)
  l.unhurried=true
  await l.run()
  const errors=l.errors()
  expect(errors.map(e=>e.failure?.code),JSON.stringify(errors)).toEqual(['timeout'])
  expect(errors[0]!.message).toBe(TIME_LIMIT)
  noPersonsStop(l.events)
  expect(l.events.filter(e=>e.type!=='policy_resolved'&&e.type!=='execution_checkpoint'&&e.type!=='message_progress'&&e.type!=='usage').slice(-3).map(e=>e.type==='delegated_task'?e.task.state:e.type)).toEqual(['failed','error','end'])
  expect({code:l.task()?.failure?.code,problem:l.task()?.problem}).toEqual({code:'timeout',problem:TIME_LIMIT})
  expect([l.parent,l.child]).toEqual([2,1])
  expect(await l.status()).toBe('running')
 })
 for(const member of ['task-fails','run-stops'] as const)it(`${member}: a resume after the outcome does not re-run the child, tells the parent, and a second resume asks nothing`,async()=>{
  const l=new LimitRun(member,call=>call===1)
  await l.run()
  if(await l.status()==='complete')return // task-fails: the run finished, and a resume is refused (the test above)
  const [parent,child]=[l.parent,l.child]
  await l.run(true)
  expect(l.errors(),JSON.stringify(l.errors())).toEqual([])
  noPersonsStop(l.events)
  expect([l.parent,l.child,await l.status()]).toEqual([parent+1,child,'complete'])
  expect(l.bodies.at(-1)).toContain('reached its time limit')
  await l.run(true)
  expect(l.parent).toBe(parent+1)
 })
 for(const member of ['task-fails','run-stops'] as const)it(`${member}: a slow store does not spend provider time`,async()=>{
  const l=new LimitRun(member)
  // Every commit takes ten times the child's limit.
  l.store=slowStore(l.memory,l.clock,10*LIMIT)
  await l.run()
  expect(l.errors(),JSON.stringify(l.errors())).toEqual([])
  expect({state:l.task()?.state,failure:l.task()?.failure}).toEqual({state:'complete',failure:undefined})
  expect([l.parent,l.child,await l.status()]).toEqual([3,1,'complete'])
 })
 for(const [was,now] of [['run-stops','task-fails'],['run-stops',''],['task-fails','run-stops'],['','run-stops'],['task-fails','']] as const)it(`a resume under another delegation.childTimeLimit (${was||'unset'} -> ${now||'unset'}) is refused as any other policy change is`,async()=>{
  // The run is saved by its first admission, resumed under the other setting: the policy is compared member by member.
  const store=new MemoryRunStore(),make=(member:string,resume:boolean):AssistantSession=>({prompt:'Work',testPrompt:'',allowConversation:true,interactive:true,critic:'off',tools:[],hostTools:[],callTool:vi.fn(),model:{family:'openai-compatible',model:'fixture',call:async()=>wire()},signal:new AbortController().signal,
   policy:{version:2,...(member===''?{}:{delegation:{childTimeLimit:member as 'task-fails'}})},context:{taskSteps:true,requestCap:8,currentRequest:{message:'Work',input:'Work'},runStore:{store,id:ID,...(resume?{resume:true}:{})}}})
  const first=await contextualSession(make(was,false),'vercel');first.context.close()
  expect(JSON.parse(new TextDecoder().decode((await store.load(ID))!.checkpoint!)).policy['delegation.childTimeLimit']?.value).toBe(was===''?undefined:was)
  const same=await contextualSession(make(was,true),'vercel');same.context.close()
  await expect(contextualSession(make(now,true),'vercel')).rejects.toThrow('The policy differs from the saved run.')
 })
 it('the member is read from the resolved policy: only run-stops stops the run',()=>{
  expect(childTimeLimitStopsRun(undefined)).toBe(false)
  expect(childTimeLimitStopsRun({})).toBe(false)
  expect(childTimeLimitStopsRun({'delegation.childTimeLimit':{value:'task-fails'}})).toBe(false)
  expect(childTimeLimitStopsRun({'delegation.childTimeLimit':{value:'run-stops'}})).toBe(true)
 })
})

describe('#304 the provider-time clock',()=>{
 it('counts a call from its begin to its end, not the time between calls or inside a suspension',()=>{
  const clock=new FakeClock(),limit=new LimitClock(clock,1000,false)
  const end=limit.begin();clock.advance(400);end()
  clock.advance(5000)
  expect(limit.exhausted()).toBe(false)
  const again=limit.begin();clock.advance(300)
  const resume=limit.suspend();clock.advance(5000);resume()
  expect(limit.exhausted()).toBe(false)
  clock.advance(300)
  expect(limit.exhausted()).toBe(true)
  again()
 })
 it('aborts the call in flight only where the limit preempts, and nothing is aborted by a wall clock that does not run', ()=>{
  for(const preempt of [false,true]){
   const clock=new FakeClock(),limit=new LimitClock(clock,1000,preempt);let aborted=0
   const end=limit.begin(()=>{aborted++});clock.advance(1000)
   expect({aborted,exhausted:limit.exhausted(),spent:limit.spent}).toEqual({aborted:preempt?1:0,exhausted:true,spent:preempt})
   end()
  }
 })
 it('overlapping suspensions resume the clock only when the last one ends: time that passes during the second counts nothing',()=>{
  const clock=new FakeClock(),limit=new LimitClock(clock,1000,false)
  const end=limit.begin()
  const first=limit.suspend();clock.advance(100)
  const second=limit.suspend()
  first() // the first callback ends while the second is still doing host work
  clock.advance(5000)
  expect(limit.exhausted()).toBe(false)
  second()
  clock.advance(200)
  expect(limit.exhausted()).toBe(false)
  clock.advance(800)
  expect(limit.exhausted()).toBe(true)
  end()
 })
})
