import {it,expect,vi,describe,afterEach} from 'vitest'
import {vercel} from '../engines/vercel'
import {deepagents} from '../engines/deepagents'
import {configureHarness} from '../host'
import {contextualSession} from '../context/session'
import {MemoryRunStore} from './run'
import type {AssistantSession,AssistantEvent} from '../engine'
import type {RouteSelection} from '../turnRoute'
import {classifierTarget} from './turnRouteOwner'
import vector from '../../../contract/testdata/routing/classifier-model-connections.json'
import type {ModelCapabilities} from '../capabilities'

// agent#456: routing.classifier.model runs the route classifier on a named model of the author's connection. The classifier request names
// it and is built from its own capability record; the author's request keeps the run's model; the route's bindingDigest and the
// classifier's binding differ from the same policy without it; a model the host holds no record for, or whose record is in another
// family, is refused when the policy is admitted, before any request.
const selection:RouteSelection={route:'agent',tier:'off',skills:[],tools:[],operations:'all',planning:'withheld'}
const records:Record<string,Record<string,unknown>>={small:{tiers:{low:'small-low',medium:'small-medium',high:'small-high'}},other:{tiers:{low:'other-low',medium:'other-medium',high:'other-high'}},'claude-small':{family:'anthropic'}}
const host=()=>configureHarness({endpointCapabilities:({model})=>records[model]??{}})
afterEach(()=>configureHarness({endpointCapabilities:()=>({})}))
const response=(text:string)=>new Response(JSON.stringify({id:'one',object:'chat.completion',model:'fixture',choices:[{index:0,message:{role:'assistant',content:text},finish_reason:'stop'}],usage:{prompt_tokens:3,completion_tokens:2}}),{headers:{'content-type':'application/json'}})
const consume=async(stream:AsyncIterable<AssistantEvent>)=>{const events=[];for await(const e of stream)events.push(e);return events}
const saved=async(store:MemoryRunStore,id:string)=>JSON.parse(new TextDecoder().decode((await store.load(id))!.checkpoint!))
const body=(raw:string,name:string)=>JSON.parse(raw)[name] as string|undefined

for(const engine of [vercel,deepagents])describe(`${engine.id} routing.classifier.model`,()=>{
 const run=async(id:string,model?:string,again?:{store:MemoryRunStore;resume:boolean})=>{
  host()
  const store=again?.store??new MemoryRunStore(),bodies:string[]=[]
  const session:AssistantSession={prompt:'Answer this request.',testPrompt:'',model:{family:'openai-compatible',model:'fixture',call:async(_suffix,r)=>{bodies.push(r.body);return response(bodies.length===1?JSON.stringify({label:'cheap'}):'Done.')}},tools:[],hostTools:[],callTool:vi.fn(),allowConversation:true,interactive:false,critic:'off',signal:new AbortController().signal,policy:{version:2,routing:{mode:'auto',tiers:['off','on'],classifier:{labels:{cheap:selection,general:selection},maxOutputTokens:32,timeoutMilliseconds:1000,reasoning:'on',...(model===undefined?{}:{model})}}},context:{connection:{connectionId:'provider',connectionRevision:'one'},connectionRevisions:{provider:'one'},currentRequest:{message:'Question',input:'Fixed'},runStore:{store,id}}}
  if(again?.resume)session.context!.runStore!.resume=true
  const events=await consume(engine.start(session))
  return {bodies,events,route:bodies.length?(await saved(store,id)).turnRoute:undefined,store}
 }
 it('sends the classifier to that model with its own record, and binds the model into the route',async()=>{
  const without=await run(`model-none-${engine.id}`),withModel=await run(`model-small-${engine.id}`,'small')
  expect(without.events.filter(e=>e.type==='error')).toEqual([]);expect(withModel.events.filter(e=>e.type==='error')).toEqual([])
  expect(without.bodies).toHaveLength(2);expect(withModel.bodies).toHaveLength(2)
  expect(body(without.bodies[0]!,'model')).toBe('fixture');expect(body(withModel.bodies[0]!,'model')).toBe('small')
  expect(body(withModel.bodies[1]!,'model')).toBe('fixture');expect(withModel.bodies[1]).toBe(without.bodies[1])
  expect(body(withModel.bodies[0]!,'reasoning_effort')).toBe('small-medium');expect(body(without.bodies[0]!,'reasoning_effort')).not.toBe('small-medium')
  expect(withModel.route.bindingDigest).not.toBe(without.route.bindingDigest)
  expect(withModel.route.classifier.binding).not.toBe(without.route.classifier.binding)
  expect(withModel.route).toMatchObject({decidedBy:'classifier',reason:'cheap'});expect(withModel.route.classifier.status).toBe('label')
 })
 it('binds the model: a resume under another classifier model is refused, under the same one is not',async()=>{
  host()
  const bodies:string[]=[]
  const make=(store:MemoryRunStore,model:string,resume:boolean):AssistantSession=>{
   const session:AssistantSession={prompt:'Answer this request.',testPrompt:'',model:{family:'openai-compatible',model:'fixture',call:async(_suffix,r)=>{bodies.push(r.body);return response(JSON.stringify({label:'cheap'}))}},tools:[],hostTools:[],callTool:vi.fn(),allowConversation:true,interactive:false,critic:'off',signal:new AbortController().signal,policy:{version:2,routing:{mode:'auto',tiers:['off','on'],classifier:{labels:{cheap:selection,general:selection},maxOutputTokens:32,timeoutMilliseconds:1000,model}}},context:{connection:{connectionId:'provider',connectionRevision:'one'},connectionRevisions:{provider:'one'},currentRequest:{message:'Question',input:'Fixed'},runStore:{store,id:`resume-${engine.id}`}}}
   if(resume)session.context!.runStore!.resume=true
   return session
  }
  const store=new MemoryRunStore()
  const first=await contextualSession(make(store,'small',false),engine.id as 'vercel');first.context.close()
  expect(bodies).toHaveLength(1);expect(body(bodies[0]!,'model')).toBe('small')
  const retained=await saved(store,`resume-${engine.id}`)
  const same=await contextualSession(make(store,'small',true),engine.id as 'vercel')
  expect(same.context.execution.state.turnRoute).toEqual(retained.turnRoute);expect(bodies).toHaveLength(1);same.context.close()
  await expect(contextualSession(make(store,'other',true),engine.id as 'vercel')).rejects.toThrow('The policy differs from the saved run.')
  expect(bodies).toHaveLength(1)
 })
 for(const [note,model] of [['no capability record','ghost'],['a record in another family','claude-small']] as const)it(`refuses a model with ${note} before any request`,async()=>{
  const {bodies,events}=await run(`model-refused-${engine.id}-${model}`,model)
  expect(bodies).toHaveLength(0)
  expect(JSON.stringify(events)).toContain('routing.classifier')
 })
 it('names the connection\'s own model as the member unset: the same requests and the same classifier binding',async()=>{
  const without=await run(`model-own-none-${engine.id}`),named=await run(`model-own-named-${engine.id}`,'fixture')
  expect(named.bodies).toEqual(without.bodies)
  expect(named.route.classifier.binding).toBe(without.route.classifier.binding);expect(named.route.classifier.status).toBe('label')
 })
 for(const item of vector.items)it(`on the author connection, not the run's: ${item.note}`,async()=>{
  configureHarness({endpointCapabilities:({model})=>item.records[model as keyof typeof item.records]?{tiers:{low:item.records[model as keyof typeof item.records].low,medium:item.records[model as keyof typeof item.records].medium,high:item.records[model as keyof typeof item.records].high}}:{}})
  const primary:string[]=[],author:string[]=[]
  const store=new MemoryRunStore(),id=`model-connection-${engine.id}`
  const session:AssistantSession={prompt:'Answer this request.',testPrompt:'',model:{family:'openai-compatible',model:'fixture',call:async(_suffix,r)=>{primary.push(r.body);return response(JSON.stringify({label:'cheap'}))}},tools:[],hostTools:[],callTool:vi.fn(),allowConversation:true,interactive:false,critic:'off',signal:new AbortController().signal,policy:{version:2,models:{author:{provider:item.authorConnection}},routing:{mode:'auto',tiers:['off','on'],classifier:{labels:{cheap:selection,general:selection},maxOutputTokens:32,timeoutMilliseconds:1000,reasoning:'on',model:item.classifier}}},policyConnections:{[item.authorConnection]:{model:{family:'openai-compatible',model:item.authorModel,call:async(_suffix,r)=>{author.push(r.body);return response(author.length===1?JSON.stringify({label:'cheap'}):'Done.')}}}},context:{connection:{connectionId:'provider',connectionRevision:'one'},connectionRevisions:{provider:'one'},currentRequest:{message:'Question',input:'Fixed'},runStore:{store,id}}}
  const events=await consume(engine.start(session))
  expect(events.filter(e=>e.type==='error')).toEqual([])
  expect(primary).toHaveLength(0);expect(author).toHaveLength(2)
  expect(body(author[0]!,'model')).toBe(item.expect.classifierModel);expect(body(author[0]!,'reasoning_effort')).toBe(item.expect.classifierEffort);expect(body(author[1]!,'model')).toBe(item.authorModel)
  expect((await saved(store,id)).turnRoute.classifier.status).toBe('label')
 })
})
describe('routing.classifier.model dispatch target',()=>{
 const record={family:'openai'} as unknown as ModelCapabilities
 const context=(connection:string,admitted:{model:string;capabilities:ModelCapabilities}|undefined)=>({classifierRecord:admitted,provider:()=>({connection,family:'openai'}),resolvedPolicy:{'models.author.provider':{value:'alt',layer:'run'}}}) as unknown as Parameters<typeof classifierTarget>[0]
 it('sends another model on the admitted connection, with the record admitted for it',()=>{
  expect(classifierTarget(context('alt',{model:'small',capabilities:record}),'small','alt-model')).toEqual({usable:true,model:'small',capabilities:record})
 })
 it('sends nothing to another model after the author failed over: the classifier is unsupported',()=>{
  expect(classifierTarget(context('backup',{model:'small',capabilities:record}),'small','alt-model')).toEqual({usable:false})
  expect(classifierTarget(context('alt',undefined),'small','alt-model')).toEqual({usable:false})
 })
 it('keeps the connection\'s own model as the member unset, failover or not',()=>{
  expect(classifierTarget(context('backup',undefined),'alt-model','alt-model')).toEqual({usable:true})
  expect(classifierTarget(context('backup',undefined),undefined,'alt-model')).toEqual({usable:true})
 })
})
