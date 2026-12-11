import {describe,expect,it} from 'vitest'
import vector from '../../contract/testdata/routing/classifier-model.json'
import {resolvePolicy,PolicyRefusal,type PolicyLayer,type ProviderFamily} from './policy'
import {validRoutingPolicy,validRouteModel,type RouteSelection} from './turnRoute'

// agent#456: routing.classifier.model's admission, read from the vector Go reads (go/context).
type Item={note:string;classifier:Record<string,unknown>;authorFamily:ProviderFamily;records:Record<string,ProviderFamily>;own?:string;agent:boolean;admitted:boolean;member?:string;refusedLayer?:string;detail?:string}
const items=vector.items as unknown as Item[]
const selection:RouteSelection={route:'agent',tier:'low',skills:[],tools:[],operations:'all',planning:'withheld'}
const classifier=(extra:Record<string,unknown>)=>({labels:{report:selection},maxOutputTokens:32,timeoutMilliseconds:1000,...extra})

describe('routing.classifier.model admission',()=>{
 for(const item of items)it(item.note,()=>{
  let asked=0
  const host={connections:['current'],families:{current:item.authorFamily},agent:item.agent,requests:16,classifierModel:(connection:string,model:string)=>{
   asked++;expect(connection).toBe('current')
   return model===item.own?item.authorFamily:item.records[model]
  }}
  const table:PolicyLayer={models:{author:{model:'current',reasoning:item.agent?'none':'off'}}}
  const run={version:2,routing:{mode:'auto',tiers:[item.agent?'none':'off'],classifier:classifier(item.classifier)}} as PolicyLayer
  if(!item.admitted){
   const refusal=(()=>{try{resolvePolicy(run,{},table,host)}catch(error){return error}})()
   expect(refusal).toBeInstanceOf(PolicyRefusal)
   expect(refusal).toMatchObject({member:item.member,layer:item.refusedLayer})
   expect((refusal as PolicyRefusal).message).toContain(item.detail!)
   return
  }
  const members=resolvePolicy(run,{},table,host).members
  expect(asked).toBe(item.classifier.model===undefined?0:1)
  expect((members['routing.classifier']!.value as {model?:string}).model).toBe(item.classifier.model)
 })
 it('asks nothing of the host with routing off',()=>{
  const host={connections:['current'],agent:false,requests:16,classifierModel:()=>{throw new Error('asked')}}
  expect(()=>resolvePolicy({version:2,routing:{mode:'off'}} as PolicyLayer,{},{models:{author:{model:'current',reasoning:'off'}}},host)).not.toThrow()
 })
 it('refuses a model the host has no way to answer for',()=>{
  const host={connections:['current'],agent:false,requests:16}
  expect(()=>resolvePolicy({version:2,routing:{mode:'auto',tiers:['off'],classifier:classifier({model:'small'})}} as PolicyLayer,{},{models:{author:{model:'current',reasoning:'off'}}},host)).toThrow(PolicyRefusal)
 })
 it('reads the member closed',()=>{
  const policy=(model:unknown)=>({mode:'auto',tiers:['off'],classifier:classifier({model})})
  expect(validRoutingPolicy(policy('small'))).toBe(true)
  for(const bad of ['',7,null,'line\nbreak','x'.repeat(129),'\ud800'])expect(validRoutingPolicy(policy(bad))).toBe(false)
  expect(validRouteModel('x'.repeat(128))).toBe(true)
 })
})
