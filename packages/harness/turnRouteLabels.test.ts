import {describe,it,expect} from 'vitest'
import decision from '../../contract/fixtures/turn-route/decision.json'
import {readFileSync} from 'node:fs'
import guidance from '../../contract/fixtures/turn-route/classifier-guidance.json'
import {checkRecord} from './recordReader'
import tierBound from '../../contract/fixtures/turn-route/tier-bound.json'
import {decideTurnRoute,routeClassifierGuidance,routeDigest,validRoutingPolicy,validRouteSelection,validTurnRoute,type RoutingPolicy,type RouteCatalogue,type RouteFacts,type RouteClassifierRecord,type RouteLabel} from './turnRoute'

// Read with JSON.parse, which keeps a lone surrogate escape; the bundler's JSON reader refuses one.
const descriptions=JSON.parse(readFileSync('../../contract/fixtures/turn-route/label-description.json','utf8')) as {label:string;accept:{id:string;member:Record<string,unknown>}[];refuse:{id:string;member:Record<string,unknown>;shape?:boolean;lone?:boolean}[]}
const base=decision.cases.find(c=>c.id==='classifier-third')!.input as unknown as {policy:RoutingPolicy;catalogue:RouteCatalogue;facts:RouteFacts;binding:unknown;classifier:RouteClassifierRecord}
const withMember=(member:Record<string,unknown>)=>{const p=structuredClone(base.policy);Object.assign(p.classifier!.labels[descriptions.label]!,member);return p}

describe('route label descriptions (#426)',()=>{
 it('has cases to run',()=>{expect(descriptions.accept.length).toBeGreaterThan(0);expect(descriptions.refuse.length).toBeGreaterThan(0)})
 for(const c of descriptions.accept)it(`accepts ${c.id}`,()=>expect(validRoutingPolicy(withMember(c.member))).toBe(true))
 for(const c of descriptions.refuse)it(`refuses ${c.id}`,()=>expect(validRoutingPolicy(withMember(c.member))).toBe(false))
 for(const [verdict,list] of [['accepts',descriptions.accept],['refuses',descriptions.refuse.filter(c=>'shape' in c)]] as const)for(const c of list)it(`the policy record reader ${verdict} ${c.id}`,()=>{
  const record={version:2,routing:withMember(c.member)}
  if(verdict==='accepts')expect(()=>checkRecord('policy',record)).not.toThrow();else expect(()=>checkRecord('policy',record)).toThrow()
 })
 it('treats an undefined description as absent, as a missing optional tier',()=>expect(validRoutingPolicy(withMember({description:undefined}))).toBe(true))
 for(const c of guidance.cases)it(`words the classifier instructions for ${c.id}`,()=>{
  const labels=Object.fromEntries(Object.entries(c.labels).map(([name,d])=>[name,{...base.policy.classifier!.labels[descriptions.label]!,...(d===null?{}:{description:d})}]))
  expect(routeClassifierGuidance(labels)).toBe(c.expected)
 })
 it('sends v0.17.0\'s exact instruction line when no label has a description',()=>{
  const labels:Record<string,RouteLabel>={a:{...base.policy.classifier!.labels[descriptions.label]!},b:{...base.policy.classifier!.labels[descriptions.label]!}}
  expect(routeClassifierGuidance(labels)).toBe(guidance.instructions)
 })
 it('leaves the route decision to the label alone and moves only the policy binding',()=>{
  const plain=decideTurnRoute(base.policy,base.catalogue,base.facts,base.binding,undefined,base.classifier)
  const described=withMember({description:'Short lookups.'})
  const route=decideTurnRoute(described,base.catalogue,base.facts,base.binding,undefined,base.classifier)
  expect(plain).toMatchObject({decidedBy:'classifier',reason:'small'})
  expect(JSON.stringify(route)).toBe(JSON.stringify(plain))
  expect(JSON.stringify(route)).not.toContain('description')
  expect(validTurnRoute(route)).toBe(true)
  expect(routeDigest({policy:described})).not.toBe(routeDigest({policy:base.policy}))
 })
})

// #433: a route selection's tier is one to 100 UTF-16 code units; the schema's maxLength counts code points, so astral text can pass it and be refused here, as in Go.
describe('route selection tier bound (#433)',()=>{
 it('has cases to run',()=>{expect(tierBound.accept.length).toBeGreaterThan(0);expect(tierBound.refuse.length).toBeGreaterThan(0)})
 tierBound.accept.forEach((s,i)=>it(`accepts case ${i} (${s.tier.length} units)`,()=>expect(validRouteSelection(s)).toBe(true)))
 tierBound.refuse.forEach((s,i)=>it(`refuses case ${i} (${s.tier.length} units)`,()=>expect(validRouteSelection(s)).toBe(false)))
})
