import {describe,expect,it} from 'vitest'
import vector from '../../contract/testdata/budget/tool-call-limit.json'
import {MAX_TOOLS,toolCallsRefusal,toolLimit} from './delegationContract'
import {resolvePolicy,PolicyRefusal,type PolicyLayer} from './policy'

// agent#445: budget.toolCallsPerResponse, read from the vector Go reads (go/context and go/adapter/delegate).
type Item={note:string;layer:PolicyLayer;admitted:boolean;recorded?:boolean;limit?:number;parent?:string;child?:string;member?:string;refusedLayer?:string}
const items=vector.items as unknown as Item[]
const table:PolicyLayer={models:{author:{model:'current',reasoning:'off'}}}
const host={connections:['current'],agent:false,requests:16}

describe('budget.toolCallsPerResponse',()=>{
 for(const item of items)it(item.note,()=>{
  if(!item.admitted){
   const refusal=(()=>{try{resolvePolicy(item.layer,{},table,host)}catch(error){return error}})()
   expect(refusal).toBeInstanceOf(PolicyRefusal)
   expect(refusal).toMatchObject({member:item.member,layer:item.refusedLayer})
   return
  }
  const members=resolvePolicy(item.layer,{},table,host).members
  const member=members['budget.toolCallsPerResponse']
  expect(member!==undefined).toBe(item.recorded)
  if(member)expect(member).toEqual({value:item.limit,layer:'run',source:'layer'})
  const limit=toolLimit(member?.value)
  expect(limit).toBe(item.limit)
  expect(toolCallsRefusal(limit,false)).toBe(item.parent)
  expect(toolCallsRefusal(limit,true)).toBe(item.child)
 })
 it('never raises the limit past 20',()=>{
  for(const value of [21,0,-1,1.5,'5',null,undefined,Number.NaN])expect(toolLimit(value)).toBe(MAX_TOOLS)
 })
})
