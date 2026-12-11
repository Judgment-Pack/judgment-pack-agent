import {it,expect,vi,describe,afterEach} from 'vitest'
import {vercel} from '../engines/vercel'
import {deepagents} from '../engines/deepagents'
import {configureHarness} from '../host'
import {contextualSession} from '../context/session'
import {MemoryRunStore} from './run'
import type {AssistantSession,AssistantEvent} from '../engine'
import type {RouteSelection} from '../turnRoute'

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
  await expect(contextualSession(make(store,'other',true),engine.id as 'vercel')).rejects.toThrow()
  expect(bodies).toHaveLength(1)
 })
 for(const [note,model] of [['no capability record','ghost'],['a record in another family','claude-small']] as const)it(`refuses a model with ${note} before any request`,async()=>{
  const {bodies,events}=await run(`model-refused-${engine.id}-${model}`,model)
  expect(bodies).toHaveLength(0)
  expect(JSON.stringify(events)).toContain('routing.classifier')
 })
})
