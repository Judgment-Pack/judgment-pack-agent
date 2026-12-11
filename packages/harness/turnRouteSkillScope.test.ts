import {describe,it,expect,vi} from 'vitest'
import {contextualSession} from './context/session'
import {MemoryRunStore} from './storage/run'
import {catalogueSkills,declareSkills,skillDigest,skillOutsideRouteText,type SkillDeclaration} from './skills'
import {CONTEXT_DEFAULTS} from './context/policy'
import {scopedRouteSkills,validRoutingPolicy,SKILL_OUTSIDE_ROUTE,type RoutingPolicy,type RouteSkill,type TurnRoute} from './turnRoute'
import {toolFailureResult} from './failures'
import {checkRecord} from './recordReader'
import declarations from '../../contract/vectors/skills/declarations.json'
import fixture from '../../contract/fixtures/turn-route/skill-scope.json'
import type {AgentAssistantSession} from './engine'
import type {AgentRun} from './agent'

// #447: handwritten rows, read by the Go reader too (go/context/turn_route_skill_scope_test.go).
const TAXONOMIES=new Map<string,import('./toolTaxonomy').ToolTaxonomy>([['ask_user',{operation:'ask',effect:'pure'}],['propose_pack',{operation:'propose',effect:'propose'}],['rates__lookup_rate',{operation:'read',effect:'read'}],['tracker__create_issue',{operation:'act',effect:'act'}]])
const HOST_TOOLS=['ask_user','propose_pack','rates__lookup_rate','tracker__create_issue']
const base:Pick<RoutingPolicy,'mode'|'tiers'>={mode:'rules',tiers:['low']}

describe('the shared skill scope rows',()=>{
 it('list the skills, the catalogue text, the loaders and the loads outside the route',async()=>{
  const admitted=(await declareSkills(declarations.items as unknown as SkillDeclaration[],HOST_TOOLS,CONTEXT_DEFAULTS,[],TAXONOMIES)).skills
  const idOf=new Map(admitted.map(s=>[s.name,s.id]))
  expect(skillOutsideRouteText(fixture.refusal.asked)).toBe(fixture.refusal.text)
  for(const row of fixture.cases){
   const policy:RoutingPolicy={...base,...row.policy as {skillScope?:'run'|'route'}}
   expect(validRoutingPolicy(policy),row.id).toBe(true)
   const {ids,scoped}=scopedRouteSkills(policy,row.route as Pick<TurnRoute,'decidedBy'|'skills'|'widened'>,row.skills as RouteSkill[],row.askUser)
   expect({scoped,ids},row.id).toEqual({scoped:row.expect.scoped,ids:row.expect.ids})
   expect(!scoped||ids.length>0,row.id).toBe(row.expect.loaders)
   for(const [name,want] of Object.entries((row.expect as {outside?:Record<string,boolean>}).outside??{}))expect(scoped&&!ids.includes(idOf.get(name)!),`${row.id} ${name}`).toBe(want)
   const section=(row.expect as {section?:string}).section
   if(section!==undefined)expect(catalogueSkills(admitted.filter(s=>ids.includes(s.id)),CONTEXT_DEFAULTS,fixture.marker).section,row.id).toBe(section)
  }
 })
 it('accepts skillScope run and route only',()=>{
  for(const [value,ok] of [['run',true],['route',true],['',false],['Route',false],['routes',false],[1,false],[null,false]] as const)expect(validRoutingPolicy({...base,skillScope:value}),String(value)).toBe(ok)
  expect(validRoutingPolicy(base)).toBe(true)
 })
})

describe('the policy record shape',()=>{
 it('carries routing.skillScope as a string and refuses another type',()=>{
  const record=(skillScope:unknown)=>({version:2,routing:{mode:'rules',tiers:['low'],skillScope}})
  for(const value of ['run','route'])expect(()=>checkRecord('policy',record(value)),String(value)).not.toThrow()
  for(const value of [1,true,null,['route'],{}])expect(()=>checkRecord('policy',record(value)),JSON.stringify(value)).toThrow()
 })
})

const selection={route:'agent' as const,tier:'low',tools:'all' as const,operations:'all' as const,planning:'withheld' as const}
async function declared():Promise<[SkillDeclaration,SkillDeclaration]>{
 const listed=declarations.items[1] as unknown as SkillDeclaration
 const other:SkillDeclaration={id:'other-style',name:'other_style',description:'Write release notes.',instructions:'Lead with what changed.',source:{kind:'custom',id:'policies',trust:'person',version:'1'}} as SkillDeclaration
 other.pinnedDigest=await skillDigest(other,TAXONOMIES)
 return [listed,other]
}
async function open(id:string,scope:string|undefined,skills:string[]|undefined,store=new MemoryRunStore(),resume=false){
 const [listed,other]=await declared(),run=vi.fn<AgentRun>()
 const session:AgentAssistantSession={prompt:'Answer this request.',testPrompt:'',tools:[],hostTools:[],callTool:vi.fn(),allowConversation:true,interactive:false,critic:'off',signal:new AbortController().signal,policy:{version:2,routing:{mode:'rules',tiers:['low'],...(scope===undefined?{}:{skillScope:scope})}} as never,...(skills?{route:{...selection,skills}}:{}),skills:[listed,other],agent:{model:'native',run},context:{connection:{connectionId:'provider',connectionRevision:'one'},connectionRevisions:{provider:'one'},currentRequest:{message:'Question',input:'Fixed'},runStore:{store,id,...(resume?{resume:true}:{})}}}
 return {ready:await contextualSession(session,'codex'),listed,other}
}
const fail=async(call:()=>Promise<unknown>)=>{try{await call();return undefined}catch(error){return (toolFailureResult(error).content[0] as {text:string}).text}}

describe('a route-scoped skill catalogue in a run',()=>{
 it('lists the route\'s skills, answers an off-route load as a tool error and keeps the route',async()=>{
  const {ready,listed}=await open('scoped','route',['issue-style'])
  try{
   const context=ready.context,owner=context.turnRoute!,system=context.system('guidance')
   expect(system).toContain('- issue_style (');expect(system).not.toContain('other_style');expect(system).toContain('END SKILLS')
   expect(owner.offers('load_skill')).toBe(true);expect(owner.offers('unload_skill')).toBe(true)
   expect(context.skillCatalogue).toContain('other_style')
   const before=structuredClone(context.execution.state.skills)
   expect(()=>owner.require('load_skill',{name:'other_style'})).not.toThrow();expect(owner.pending).toBe(false)
   expect(await fail(()=>context.skills!.loadTool().execute({name:'other_style'},new AbortController().signal))).toContain(skillOutsideRouteText('other_style'))
   expect(owner.route).toMatchObject({widened:false,decidedBy:'host'});expect(owner.pending).toBe(false);expect(context.execution.state.skills).toEqual(before)
   expect(()=>owner.require('load_skill',{name:listed.name})).not.toThrow()
   expect(await fail(()=>context.skills!.loadTool().execute({name:listed.name},new AbortController().signal))).toBeUndefined()
   const unknown=await fail(()=>context.skills!.loadTool().execute({name:'undeclared'},new AbortController().signal));expect(unknown).toBeDefined();expect(unknown).not.toContain(SKILL_OUTSIDE_ROUTE)
  }finally{ready.context.close()}
 })
 it('refuses an off-route load to the author alone: the critic and the reformat run keep the whole catalogue (#452)',async()=>{
  const {ready,other}=await open('outside','route',['issue-style'])
  try{
   const context=ready.context,owner=context.turnRoute!,off={id:other.id}
   expect(owner.skillOutside(off)).toBe(true)
   context.beginCriticPhase();expect(owner.skillOutside(off)).toBe(false);context.endCriticPhase()
   context.beginReformatPhase();expect(owner.skillOutside(off)).toBe(false);context.endReformatPhase()
   expect(owner.skillOutside(off)).toBe(true)
  }finally{ready.context.close()}
 })
 it('offers no loaders and no catalogue to a route with no skills',async()=>{
  const {ready}=await open('none','route',[])
  try{
   const context=ready.context,owner=context.turnRoute!
   expect(owner.offers('load_skill')).toBe(false);expect(owner.offers('unload_skill')).toBe(false);expect(context.system('guidance')).not.toContain('SKILLS (catalogued')
   expect(()=>owner.require('load_skill',{name:'issue_style'})).not.toThrow();expect(owner.pending).toBe(false)
   expect(await fail(()=>context.skills!.loadTool().execute({name:'issue_style'},new AbortController().signal))).toContain(SKILL_OUTSIDE_ROUTE)
  }finally{ready.context.close()}
 })
 it('keeps today\'s behaviour for a default-decided turn',async()=>{
  const {ready}=await open('default','route',undefined)
  try{
   const context=ready.context,owner=context.turnRoute!
   expect(owner.route?.decidedBy).toBe('default');expect(context.system('guidance')).toContain('other_style');expect(owner.offers('load_skill')).toBe(true)
   expect(()=>owner.require('load_skill',{name:'other_style'})).not.toThrow();expect(owner.pending).toBe(false)
   expect(await fail(()=>context.skills!.loadTool().execute({name:'other_style'},new AbortController().signal))).toBeUndefined()
  }finally{ready.context.close()}
 })
 it('lists every skill and widens as before under skillScope run and with the member absent',async()=>{
  for(const scope of ['run',undefined]){
   const {ready}=await open('unscoped',scope,['issue-style'])
   try{
    const context=ready.context,owner=context.turnRoute!
    expect(context.system('guidance')).toContain('other_style');expect(owner.offers('load_skill')).toBe(true)
    expect(()=>owner.require('load_skill',{name:'other_style'})).toThrow();expect(owner.pending).toBe(true)
   }finally{ready.context.close()}
  }
 })
 it('binds the setting into the route: a run continued under another setting is refused',async()=>{
  for(const started of [undefined,'run','route'])for(const continued of [undefined,'run','route']){
   const store=new MemoryRunStore(),first=await open('continued',started,['issue-style'],store);first.ready.context.close()
   const again=open('continued',continued,['issue-style'],store,true)
   if(started===continued){const held=await again;held.ready.context.close()}else await expect(again).rejects.toThrow()
  }
 })
})
