import {it,expect,vi,describe} from 'vitest'
import {deepagents} from '../engines/deepagents'
import {MemoryRunStore} from './run'
import type {AssistantSession,AssistantEvent} from '../engine'
import type {RouteSelection} from '../turnRoute'

// #452: the classifier's setup (normalize, openThinking, encodeRequest) runs inside the try, as Go's Generate holds it, so a family
// that throws on the classifier's reasoning value leaves the turn on its default route instead of failing the run. The probe makes the
// setup throw for the classifier's own reasoning value only ('ultra'), for each family.
vi.mock('../thinking',async importOriginal=>{
 const original=await importOriginal<typeof import('../thinking')>()
 return {...original,normalize:(tier:Parameters<typeof original.normalize>[0],family:Parameters<typeof original.normalize>[1])=>{if(tier==='ultra')throw new Error('the family cannot spell this reasoning value');return original.normalize(tier,family)}}
})
const selection:RouteSelection={route:'agent',tier:'off',skills:[],tools:[],operations:'all',planning:'withheld'}
const answers:Record<string,unknown>={
 'openai-compatible':{id:'one',object:'chat.completion',model:'fixture',choices:[{index:0,message:{role:'assistant',content:'Done.'},finish_reason:'stop'}],usage:{prompt_tokens:3,completion_tokens:2}},
 anthropic:{id:'one',type:'message',role:'assistant',model:'fixture',content:[{type:'text',text:'Done.'}],stop_reason:'end_turn',usage:{input_tokens:3,output_tokens:2}},
 gemini:{candidates:[{content:{role:'model',parts:[{text:'Done.'}]},finishReason:'STOP'}],usageMetadata:{promptTokenCount:3,candidatesTokenCount:2}}
}
const consume=async(stream:AsyncIterable<AssistantEvent>)=>{const events=[];for await(const e of stream)events.push(e);return events}
describe('the classifier setup is inside the try',()=>{
 for(const family of ['openai-compatible','anthropic','gemini'] as const)it(`leaves the turn on its default route when the ${family} setup throws`,async()=>{
  const store=new MemoryRunStore(),bodies:string[]=[]
  const session:AssistantSession={prompt:'Answer this request.',testPrompt:'',model:{family,model:'fixture',call:async(_suffix,r)=>{bodies.push(r.body);return new Response(JSON.stringify(answers[family]),{headers:{'content-type':'application/json'}})}},tools:[],hostTools:[],callTool:vi.fn(),allowConversation:true,interactive:false,critic:'off',signal:new AbortController().signal,policy:{version:2,routing:{mode:'auto',tiers:['off','on'],classifier:{labels:{cheap:selection},maxOutputTokens:32,timeoutMilliseconds:1000,reasoning:'ultra'}}},context:{connection:{connectionId:'provider',connectionRevision:'one'},connectionRevisions:{provider:'one'},currentRequest:{message:'Question',input:'Fixed'},runStore:{store,id:`setup-${family}`}}}
  const events=await consume(deepagents.start(session))
  expect(events.filter(e=>e.type==='error')).toEqual([])
  expect(bodies).toHaveLength(1);expect(bodies[0]).not.toContain('choose_turn_route')
  const cp=JSON.parse(new TextDecoder().decode((await store.load(`setup-${family}`))!.checkpoint!))
  expect(cp.turnRoute).toMatchObject({decidedBy:'default'});expect(cp.turnRoute.classifier.status).toBe('unsupported')
 })
})
