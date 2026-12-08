// @vitest-environment node
// The descriptor pin (#396); the Go library's go/context/gateway_receipt_descriptors_test.go holds the same cases. Every
// digest and name is made up: the synthetic approval's binding is tickets@sha256:aa…, and a capture here is three
// digests of one repeated hex pair.
import {describe,it,expect,beforeEach,afterEach,vi} from 'vitest'
import {createHash,generateKeyPairSync,sign,type KeyObject} from 'node:crypto'
import vector from '../../contract/testdata/taxonomy/gateway-receipt-v3.json'
import {verifyGatewayResult,gatewayTrustProblem,gatewayExecutionContext,GatewayDescriptorRefusal,GatewayReceiptRefusal,GATEWAY_RECEIPT_ENVELOPE_BYTES,GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING,type GatewayReceiptTrust,type GatewayDescriptorPair,type GatewayDescriptorPin} from './gatewayReceipt'
import type {DescriptorApproval} from './descriptorSnapshot'
import type {HostTool,McpToolResult} from './engine'
import {declareSources,SourceGate} from './toolSources'
import {CONTEXT_DEFAULTS} from './context/policy'
import {GateViolation} from './toolGate'
import type {SourceFigures} from './execution/state'

const canon=(v:unknown):string=>Array.isArray(v)?'['+v.map(canon).join(',')+']':typeof v==='object'&&v!==null?'{'+Object.keys(v).sort().map(k=>JSON.stringify(k)+':'+canon((v as Record<string,unknown>)[k])).join(',')+'}':JSON.stringify(v)
const digest=(v:string|Uint8Array)=>'sha256:'+createHash('sha256').update(v).digest('hex')
const commit=(label:string,v:unknown)=>digest(Buffer.concat([Buffer.alloc(32),Buffer.from(label+canon(v))]))
const owners=()=>({query:{operation:'read',effect:'read-external'},sibling:{operation:'read',effect:'read-external'}} as DescriptorApproval['toolTaxonomies'])
const TICKETS='tickets@sha256:'+'a'.repeat(64)
const approval=(binding=TICKETS):DescriptorApproval=>({platform:'tickets',binding,operation:'live',toolTaxonomies:owners()})
const snapshot=(binding=TICKETS)=>Uint8Array.from(Buffer.from(canon({snapshotVersion:'2',operation:'live',platform:'tickets',binding,capturedAt:'2026-10-25T00:00:00Z',policy:1,server:{name:'fixture',version:'1'},tools:Object.fromEntries(Object.entries(owners()).map(([name,taxonomy])=>[name,{taxonomy}]))})))
function core():Record<string,unknown>{
 const call={tool:vector.tool,arguments:vector.args}
 const acquisition={shape:'mcp',statement:commit('statement:',canon(call)),adapter:vector.adapter,endpoint:null,snapshot:null,peerIdentity:null,schema:null,upstreamToken:null,observedAt:'2026-10-25T00:00:00Z'}
 return {receiptVersion:'3',sessionId:vector.session,callIndex:0,prevSignature:null,kind:'acquisition',authority:vector.authority,source:'tickets/live',argumentsCommitment:commit('args:',call),resultDigest:digest(canon(vector.artifact)),acquisition}
}
const envelopeOf=(receipt:Record<string,unknown>,session=vector.session)=>({session,result:structuredClone(vector.artifact),receipt,salts:{args:'0'.repeat(64),statement:'0'.repeat(64)}})
const outer=(receipt:Record<string,unknown>):McpToolResult=>{const envelope=envelopeOf(receipt);return {content:[{type:'text',text:canon(envelope)}],structuredContent:structuredClone(envelope) as McpToolResult['structuredContent']}}
/** '' where the receipt verified, the reason of a descriptor refusal, or 'refused' for any other refusal. */
const verdict=async(receipt:Record<string,unknown>,trust:GatewayReceiptTrust,binding=TICKETS):Promise<string>=>{
 try{await verifyGatewayResult(outer(receipt),trust,approval(binding),snapshot(binding),vector.tool,vector.args,{receiptSession:vector.session},GATEWAY_RECEIPT_ENVELOPE_BYTES,new AbortController().signal);return ''}
 catch(error){return error instanceof GatewayDescriptorRefusal?error.reason:'refused'}
}
const SERVED_AT=Date.parse('2026-10-25T00:00:10Z')
beforeEach(()=>{vi.useFakeTimers({toFake:['Date']});vi.setSystemTime(SERVED_AT)})
afterEach(()=>{vi.useRealTimers()})
const N=0xffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551n
type Alg=''|'ES256'
interface Signer {alg:Alg;key:KeyObject;pub:string}
function signer(alg:Alg):Signer{
 if(alg==='ES256'){const {privateKey,publicKey}=generateKeyPairSync('ec',{namedCurve:'P-256'});const jwk=publicKey.export({format:'jwk'});const x=Buffer.from(jwk.x!,'base64url'),y=Buffer.from(jwk.y!,'base64url');return {alg,key:privateKey,pub:Buffer.concat([Buffer.from([2|(y[31]!&1)]),x]).toString('hex')}}
 const {privateKey,publicKey}=generateKeyPairSync('ed25519');return {alg,key:privateKey,pub:publicKey.export({format:'der',type:'spki'}).subarray(-32).toString('hex')}
}
const idOf=(pub:string)=>digest(Buffer.from(pub,'hex')).slice(7,39)
function signWith(s:Signer,message:string):string{
 if(s.alg!=='ES256')return sign(null,Buffer.from(message),s.key).toString('hex')
 const rs=sign('sha256',Buffer.from(message),{key:s.key,dsaEncoding:'ieee-p1363'})
 let v=BigInt('0x'+rs.subarray(32).toString('hex'))
 if(v>(N-1n)/2n)v=N-v
 return rs.subarray(0,32).toString('hex')+v.toString(16).padStart(64,'0')
}
const signRecord=(s:Signer,prefix:string,r:Record<string,unknown>)=>{delete r.signature;r.signature=signWith(s,prefix+canon(r))}

const capture=(c:string):GatewayDescriptorPair=>({snapshot:'sha256:'+(c+'1').repeat(32),statement:'sha256:'+(c+'2').repeat(32),binding:'tickets@sha256:'+(c+'3').repeat(32)})
const previous=capture('a'),current=capture('b')
const ticketsPin=(run:GatewayDescriptorPair,...approved:GatewayDescriptorPair[]):Record<string,GatewayDescriptorPin>=>({tickets:{approved,run}})
const notes={...current,binding:'notes@sha256:'+'b3'.repeat(32)}
/** A way a receipt is signed: by the pinned key, or by a short-lived key the pinned key admits, in either algorithm. */
const paths=[['ed25519 pinned','',false],['es256 pinned','ES256',false],['ed25519 admitted','',true],['es256 admitted','ES256',true]] as const
/** The synthetic receipt carrying provenance (none where undefined), signed along the path, and its trust without a pin. */
function signedWith(alg:Alg,admitted:boolean,provenance?:unknown,statement?:unknown):{receipt:Record<string,unknown>;trust:GatewayReceiptTrust}{
 const pin=signer(alg),receipt=core()
 if(provenance!==undefined)(receipt.acquisition as Record<string,unknown>).descriptorProvenance=provenance
 if(statement!==undefined)(receipt.acquisition as Record<string,unknown>).statement=statement
 if(alg)receipt.alg=alg
 const trust:GatewayReceiptTrust={publicKey:pin.pub,authority:'gateway:test',...(alg?{alg}:{})}
 if(!admitted){receipt.keyId=idOf(pin.pub);signRecord(pin,'judgment-pack-gateway/receipt/3:',receipt);return {receipt,trust}}
 const key=signer(alg)
 const admission:Record<string,unknown>={admissionVersion:'1',kind:'key-admission',keyId:idOf(pin.pub),admittedKey:key.pub,admittedKeyId:idOf(key.pub),instance:'c'.repeat(32),notBefore:'2026-10-25T00:00:00Z',notAfter:'2026-10-25T00:05:00Z',windowBound:300,...(alg?{alg}:{})}
 signRecord(pin,'judgment-pack-gateway/key-admission/1:',admission)
 receipt.servedAt='2026-10-25T00:00:10Z';receipt.keyId=idOf(key.pub)
 signRecord(key,'judgment-pack-gateway/receipt/3:',receipt)
 const line=canon(admission)
 return {receipt,trust:{...trust,admission:async()=>line}}
}

describe('a descriptor pin, on every signing path',()=>{
 const cases:[string,unknown,Record<string,GatewayDescriptorPin>|undefined,string][]=[
  ['the run\'s capture',current,ticketsPin(current,previous,current),''],
  ['the run\'s capture, the only one approved',current,ticketsPin(current,current),''],
  ['no provenance',undefined,ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance null',null,ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance a string',current.snapshot,ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance a member short',{snapshot:current.snapshot,statement:current.statement},ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance a member more',{...current,note:'x'},ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance in upper case',{...current,snapshot:current.snapshot.toUpperCase()},ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance a binding without its digest',{...current,binding:'tickets'},ticketsPin(current,current),'descriptor-provenance-absent'],
  ['provenance a number',{...current,snapshot:1},ticketsPin(current,current),'descriptor-provenance-absent'],
  ['another snapshot',{...current,snapshot:'sha256:'+'c1'.repeat(32)},ticketsPin(current,previous,current),'descriptor-pair-not-approved'],
  ['another statement',{...current,statement:'sha256:'+'c2'.repeat(32)},ticketsPin(current,previous,current),'descriptor-pair-not-approved'],
  ['another binding digest',{...current,binding:'tickets@sha256:'+'c3'.repeat(32)},ticketsPin(current,previous,current),'descriptor-pair-not-approved'],
  ['another binding name',notes,ticketsPin(current,previous,current),'descriptor-pair-not-approved'],
  ['the previous capture, approved, under a run on the current',previous,ticketsPin(current,previous,current),'descriptor-pair-not-run'],
  ['the previous capture under a run on it',previous,ticketsPin(previous,previous,current),''],
  ['the current capture under a run on the previous',current,ticketsPin(previous,previous,current),'descriptor-pair-not-run'],
  ['a binding the pin holds no entry for',current,{notes:{approved:[notes],run:notes}},'descriptor-binding-not-pinned'],
  ['the run\'s capture not approved',current,ticketsPin(previous,current),'descriptor-run-not-approved'],
  ['no pin: the capture is ignored',current,undefined,''],
  ['no pin: no provenance',undefined,undefined,''],
  ['no pin: provenance of no form','x',undefined,''],
  ['no pin: an unapproved capture',capture('c'),undefined,''],
 ]
 for(const [path,alg,admitted] of paths)for(const [name,provenance,pin,want] of cases){
  it(`${path}: ${name}`,async()=>{
   const {receipt,trust}=signedWith(alg,admitted,provenance)
   expect(await verdict(receipt,pin===undefined?trust:{...trust,descriptors:pin})).toBe(want)
  })
 }
 it('finds no entry in what the pin inherits',async()=>{
  const {receipt,trust}=signedWith('',false,current)
  for(const name of ['__proto__','constructor','toString'])expect(await verdict(receipt,{...trust,descriptors:{notes:{approved:[notes],run:notes}}},name+'@sha256:'+'a'.repeat(64)),name).toBe('descriptor-binding-not-pinned')
 })
})

describe('a descriptor pin is read after the signature, and its run capture before the response',()=>{
 for(const [path,alg,admitted] of paths){
  it(path,async()=>{
   const {receipt,trust}=signedWith(alg,admitted,current),pinned={...trust,descriptors:ticketsPin(previous,previous,current)}
   expect(await verdict(receipt,pinned)).toBe('descriptor-pair-not-run')
   const changed={...receipt,acquisition:{...(receipt.acquisition as Record<string,unknown>),descriptorProvenance:capture('c')}}
   expect(await verdict(changed,pinned)).toBe('refused')
   const dropped={...receipt,acquisition:{...(receipt.acquisition as Record<string,unknown>)}};delete (dropped.acquisition as Record<string,unknown>).descriptorProvenance
   expect(await verdict(dropped,pinned)).toBe('refused')
   expect(await verdict(receipt,{...pinned,publicKey:signer(alg).pub})).toBe('refused')
   // the run's capture not approved: refused so, though the response is not even a receipt
   const unapproved={...trust,descriptors:ticketsPin(previous,current)}
   expect(await verdict({},unapproved)).toBe('descriptor-run-not-approved')
   expect(gatewayTrustProblem(unapproved)).toBe('descriptor-run-not-approved')
  })
 }
})

// The verification input is read before the pin's run capture (#398), as the Go verifier reads it; and the call verifies
// under its own copy of the pin, taken before its first await: a host that moves its run while a key's admission is
// looked up changes nothing this call accepts.
describe('a descriptor pin is read once, after the verification input',()=>{
 it('refuses a malformed session as the input, though the run capture is not approved',async()=>{
  const trust:GatewayReceiptTrust={publicKey:'ab'.repeat(32),authority:vector.authority,descriptors:ticketsPin(previous,current)}
  for(const session of ['','agent-','unbound'])await expect(verifyGatewayResult(outer(core()),trust,approval(),snapshot(),vector.tool,vector.args,{receiptSession:session},GATEWAY_RECEIPT_ENVELOPE_BYTES,new AbortController().signal)).rejects.not.toBeInstanceOf(GatewayDescriptorRefusal)
 })
 // The trust is copied first and the copy is validated (#438), as Go does: a trust whose `descriptors` answers a pin the
 // first time it is read and nothing the second would otherwise pass the check on the pin and verify without one.
 it('validates the copy of a trust whose members answer differently between reads',async()=>{
  const {receipt,trust}=signedWith('',false,previous)
  let reads=0
  const flipping:GatewayReceiptTrust={publicKey:trust.publicKey,authority:trust.authority,get descriptors(){return reads++===0?ticketsPin(current,previous,current):undefined}}
  // the receipt names the previous capture, approved but not the run's: only a verification that holds the pin refuses it
  expect(await verdict(receipt,flipping)).toBe('descriptor-pair-not-run')
  expect(reads).toBe(1)
 })
 it('refuses a trust that cannot be copied as a trust refusal',async()=>{
  const {receipt}=signedWith('',false,current)
  for(const bad of [null,undefined,{publicKey:'ab'.repeat(32),authority:vector.authority,descriptors:()=>1}])expect(await verdict(receipt,bad as never)).toBe('refused')
  await expect(verifyGatewayResult(outer(receipt),null as never,approval(),snapshot(),vector.tool,vector.args,{receiptSession:vector.session},GATEWAY_RECEIPT_ENVELOPE_BYTES,new AbortController().signal)).rejects.toMatchObject({check:'trust'})
 })
 for(const [path,alg] of paths.filter(([,,admitted])=>admitted)){
  it(path,async()=>{
   const {receipt,trust}=signedWith(alg,true,previous),descriptors=ticketsPin(current,previous,current),lookup=trust.admission!
   const moving:GatewayReceiptTrust={...trust,descriptors,admission:async(id,signal)=>{(descriptors.tickets as {run:GatewayDescriptorPair}).run=previous;return lookup(id,signal)}}
   expect(await verdict(receipt,moving)).toBe('descriptor-pair-not-run')
   expect(await verdict(receipt,moving)).toBe('')
  })
 }
})

describe('a descriptor pin\'s form',()=>{
 const malformed='invalid pinned Gateway descriptor provenance'
 const four=['a','b','c','d'].map(capture)
 const entry=(change:(e:{approved:unknown;run:unknown})=>void)=>{const e:{approved:unknown;run:unknown}={approved:[previous,current],run:current};change(e);return {tickets:e}}
 const rename=(name:string)=>({[name]:{approved:[previous,current],run:current}})
 for(const [name,pin,want] of [
  ['as made',ticketsPin(current,previous,current),''],
  ['empty',{},malformed],
  ['null',null,malformed],
  ['an array',[],malformed],
  ['four approved',entry(e=>{e.approved=four}),''],
  ['five approved',entry(e=>{e.approved=[...four,capture('e')]}),malformed],
  ['none approved',entry(e=>{e.approved=[]}),malformed],
  ['approved not an array',entry(e=>{e.approved={0:current}}),malformed],
  ['one approved twice',entry(e=>{e.approved=[current,{...current}]}),malformed],
  ['no run',{tickets:{approved:[current]}},malformed],
  ['a member more',{tickets:{approved:[current],run:current,note:'x'}},malformed],
  ['a run with a member more',entry(e=>{e.run={...current,note:'x'}}),malformed],
  ['a run of another binding',entry(e=>{e.run=notes}),malformed],
  ['an approved capture of another binding',entry(e=>{e.approved=[notes,current]}),malformed],
  ['a capture with a member more',entry(e=>{e.approved=[{...previous,note:'x'},current]}),malformed],
  ['a snapshot in upper case',entry(e=>{e.approved=[{...previous,snapshot:previous.snapshot.toUpperCase()},current]}),malformed],
  ['a statement without its prefix',entry(e=>{e.approved=[{...previous,statement:previous.statement.slice(7)},current]}),malformed],
  ['a binding without its digest',entry(e=>{e.approved=[{...previous,binding:'tickets'},current]}),malformed],
  ['a run statement short',entry(e=>{e.run={...current,statement:current.statement.slice(0,70)}}),malformed],
  ['a binding name empty',rename(''),malformed],
  ['a binding name of a dot',rename('.'),malformed],
  ['a binding name with a slash',rename('a/b'),malformed],
  ['a binding name with an at',rename('tickets@x'),malformed],
  ['a binding name not its captures\'',rename('notes'),malformed],
  ['the run not approved',entry(e=>{e.run=capture('c')}),'descriptor-run-not-approved'],
  ['the run not approved in one binding, malformed in another',{tickets:{approved:[current],run:previous},notes:{approved:[notes],run:{}}},malformed],
 ] as const){
  it(name,()=>{expect(gatewayTrustProblem({publicKey:'ab'.repeat(32),authority:'gateway:test',descriptors:pin as never})).toBe(want)})
 }
 it('bounds a binding\'s approved captures at four',()=>{expect(GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING).toBe(4)})
})

describe('a declared source whose trust carries a descriptor pin',()=>{
 it('verifies under the package\'s copy of the pin, whatever the host does to its own',async()=>{
  const pin=signer(''),descriptors=ticketsPin(current,previous,current)
  const trust:GatewayReceiptTrust={publicKey:pin.pub,authority:vector.authority,descriptors}
  let served=current
  const execute:HostTool['execute']=async(_args,bounded)=>{
   const session=gatewayExecutionContext(bounded!)!.receiptSession
   const receipt=core();receipt.sessionId=session;receipt.keyId=idOf(pin.pub);(receipt.acquisition as Record<string,unknown>).descriptorProvenance=served
   signRecord(pin,'judgment-pack-gateway/receipt/3:',receipt)
   const envelope=envelopeOf(receipt,session)
   return {content:[{type:'text',text:canon(envelope)}],structuredContent:envelope} as McpToolResult
  }
  const t:HostTool={name:vector.tool,taxonomy:owners()[vector.tool as 'query'],description:'approved',inputSchema:{type:'object'},execute,source:{kind:'mcp',id:'tickets',trust:'connected',toolListDigest:digest(snapshot()),descriptorSnapshot:snapshot(),descriptorApproval:approval(),currentDescriptorSnapshot:()=>snapshot(),gatewayReceipt:trust}}
  const admitted=await declareSources([t],[]),rows:SourceFigures[]=[]
  // the host moves its own run to the previous capture and replaces a capture in place
  descriptors.tickets!.run=previous;(descriptors.tickets!.approved as GatewayDescriptorPair[])[1]=capture('c')
  const gate=new SourceGate(admitted.entries,admitted.sources,CONTEXT_DEFAULTS,'marker',(name,detail)=>new GateViolation(name,detail),()=>rows)
  const offered=admitted.hostTools[0]!
  const out=await gate.call(offered,structuredClone(vector.args),new AbortController().signal,offered.execute)
  expect((out as McpToolResult).content).toEqual(vector.artifact.content)
  served=previous
  await expect(gate.call(offered,structuredClone(vector.args),new AbortController().signal,offered.execute)).rejects.toThrow()
 })
 it('refuses a declaration whose pin is malformed or whose run capture it does not approve',async()=>{
  for(const descriptors of [{},ticketsPin(previous,current)]){
   const t:HostTool={name:vector.tool,taxonomy:owners()[vector.tool as 'query'],description:'approved',inputSchema:{type:'object'},execute:async()=>({content:[]}),source:{kind:'mcp',id:'tickets',trust:'connected',toolListDigest:digest(snapshot()),descriptorSnapshot:snapshot(),descriptorApproval:approval(),currentDescriptorSnapshot:()=>snapshot(),gatewayReceipt:{publicKey:'ab'.repeat(32),authority:vector.authority,descriptors}}}
   await expect(declareSources([t],[])).rejects.toThrow('Gateway receipt trust requires valid pins')
  }
 })
})

// The customer statement (#401). The form is the pin's choice: a binding marked `customer` verifies only with the
// statement over the call, the approved binding reference and the run capture's snapshot; any other only with the
// statement over the call alone. Neither is accepted in the other's place.
describe('the customer statement, on every signing path',()=>{
 const customerStatement=(binding:string,snapshot:string)=>commit('statement:',canon({tool:vector.tool,arguments:vector.args,binding,descriptorSnapshot:snapshot}))
 const customerPin=(run:GatewayDescriptorPair,...approved:GatewayDescriptorPair[]):Record<string,GatewayDescriptorPin>=>({tickets:{approved,run,customer:true}})
 const onRun=customerStatement(TICKETS,current.snapshot)
 const cases:[string,unknown,unknown,Record<string,GatewayDescriptorPin>|undefined,string][]=[
  ['customer pin, the customer statement',onRun,current,customerPin(current,previous,current),''],
  ['customer pin, the statement over the call alone',undefined,current,customerPin(current,current),'descriptor-statement-differs'],
  ['customer pin, another snapshot stated',customerStatement(TICKETS,previous.snapshot),current,customerPin(current,previous,current),'descriptor-statement-differs'],
  ['customer pin, another binding digest stated',customerStatement(current.binding,current.snapshot),current,customerPin(current,current),'descriptor-statement-differs'],
  ['customer pin, another binding name stated',customerStatement('notes@sha256:'+'a'.repeat(64),current.snapshot),current,customerPin(current,current),'descriptor-statement-differs'],
  ['customer pin, a statement of no form','x',current,customerPin(current,current),'descriptor-statement-differs'],
  ['customer pin, the customer statement, no provenance: the pin\'s reason first',onRun,undefined,customerPin(current,current),'descriptor-provenance-absent'],
  ['customer pin, the earlier capture\'s receipt: the pin\'s reason first',customerStatement(TICKETS,previous.snapshot),previous,customerPin(current,previous,current),'descriptor-pair-not-run'],
  ['customer pin, a run on the earlier capture',customerStatement(TICKETS,previous.snapshot),previous,customerPin(previous,previous,current),''],
  ['plain pin, the customer statement',onRun,current,ticketsPin(current,current),'descriptor-statement-customer'],
  ['plain pin, customer false, the customer statement',onRun,current,{tickets:{approved:[current],run:current,customer:false}},'descriptor-statement-customer'],
  ['plain pin, a customer statement over another snapshot',customerStatement(TICKETS,previous.snapshot),current,ticketsPin(current,previous,current),'refused'],
  ['plain pin, a statement of no form','x',current,ticketsPin(current,current),'refused'],
  ['plain pin, the statement over the call alone',undefined,current,ticketsPin(current,current),''],
  ['no pin, the customer statement',onRun,current,undefined,'refused'],
  ['no pin, the statement over the call alone',undefined,undefined,undefined,''],
  ['a pin for another binding marked customer, the customer statement',onRun,current,{notes:{approved:[notes],run:notes,customer:true}},'refused'],
 ]
 for(const [path,alg,admitted] of paths)for(const [name,statement,provenance,pin,want] of cases){
  it(`${path}: ${name}`,async()=>{
   const {receipt,trust}=signedWith(alg,admitted,provenance,statement)
   expect(await verdict(receipt,pin===undefined?trust:{...trust,descriptors:pin})).toBe(want)
  })
 }
 it('gives the statement\'s reason last: a receipt whose endpoint differs is never given it',async()=>{
  const {receipt,trust}=signedWith('',false,current)
  const endpoint='https://example.invalid/mcp'
  await expect(verifyGatewayResult(outer(receipt),{...trust,descriptors:customerPin(current,current)},{...approval(),endpoint},snapshot(),vector.tool,vector.args,{receiptSession:vector.session},GATEWAY_RECEIPT_ENVELOPE_BYTES,new AbortController().signal)).rejects.not.toBeInstanceOf(GatewayDescriptorRefusal)
 })
 it('refuses a pin whose customer mark is not a boolean, or that holds another member',()=>{
  const trust=signedWith('',false).trust
  for(const entry of [{approved:[current],run:current,customer:'yes'},{approved:[current],run:current,customer:1},{approved:[current],run:current,customer:null},{approved:[current],run:current,note:true},{approved:[current],run:current,Customer:true}])expect(gatewayTrustProblem({...trust,descriptors:{tickets:entry as unknown as GatewayDescriptorPin}})).toBe('invalid pinned Gateway descriptor provenance')
  expect(gatewayTrustProblem({...trust,descriptors:{tickets:{approved:[current],run:current,customer:true}}})).toBe('')
 })
})

// #403: a receipt's other checks come before the pin's reasons, its signed artifact's shape and a cancellation among
// them; a descriptor refusal is a GatewayReceiptRefusal whose check is its reason.
describe('the pin\'s reasons are the last of a receipt\'s',()=>{
 const signedArtifact=(artifact:Record<string,unknown>)=>{
  const s=signer(''),receipt=core()
  ;(receipt.acquisition as Record<string,unknown>).descriptorProvenance=previous
  receipt.keyId=idOf(s.pub);receipt.resultDigest=digest(canon(artifact));signRecord(s,'judgment-pack-gateway/receipt/3:',receipt)
  const envelope={...envelopeOf(receipt),result:artifact}
  return {raw:{content:[{type:'text',text:canon(envelope)}],structuredContent:structuredClone(envelope)} as McpToolResult,trust:{publicKey:s.pub,authority:'gateway:test',descriptors:ticketsPin(current,previous,current)} as GatewayReceiptTrust}
 }
 const refusal=({raw,trust}:{raw:McpToolResult;trust:GatewayReceiptTrust},signal=new AbortController().signal)=>verifyGatewayResult(raw,trust,approval(),snapshot(),vector.tool,vector.args,{receiptSession:vector.session},GATEWAY_RECEIPT_ENVELOPE_BYTES,signal).then(()=>undefined,(error:unknown)=>error)
 it('gives a signed artifact of no form its own check, never the pin\'s reason',async()=>{
  const well=await refusal(signedArtifact(structuredClone(vector.artifact)))
  expect(well).toBeInstanceOf(GatewayDescriptorRefusal);expect(well).toBeInstanceOf(GatewayReceiptRefusal)
  expect((well as GatewayDescriptorRefusal).check).toBe('descriptor-pair-not-run')
  for(const artifact of [{content:'seven'},{content:[],isError:'yes'}]){
   const error=await refusal(signedArtifact(artifact))
   expect(error).not.toBeInstanceOf(GatewayDescriptorRefusal);expect((error as GatewayReceiptRefusal).check).toBe('artifact')
  }
 })
 it('throws the signal\'s reason when cancelled while a key\'s admission is looked up, never the pin\'s reason',async()=>{
  const {receipt,trust}=signedWith('',true,previous),lookup=trust.admission!,controller=new AbortController(),reason=Error('stopped')
  const cancelling:GatewayReceiptTrust={...trust,descriptors:ticketsPin(current,previous,current),admission:async(id,signal)=>{controller.abort(reason);return lookup(id,signal)}}
  expect(await refusal({raw:outer(receipt),trust:cancelling},controller.signal)).toBe(reason)
 })
})

describe('a declared source whose pin is marked customer',()=>{
 it('keeps the mark in the package\'s copy, whatever the host does to its own, and verifies its customer receipts',async()=>{
  const pin=signer(''),descriptors:Record<string,GatewayDescriptorPin>={tickets:{approved:[current],run:current,customer:true}}
  const statement=commit('statement:',canon({tool:vector.tool,arguments:vector.args,binding:TICKETS,descriptorSnapshot:current.snapshot}))
  const execute:HostTool['execute']=async(_args,bounded)=>{
   const session=gatewayExecutionContext(bounded!)!.receiptSession
   const receipt=core();receipt.sessionId=session;receipt.keyId=idOf(pin.pub)
   Object.assign(receipt.acquisition as Record<string,unknown>,{descriptorProvenance:current,statement})
   signRecord(pin,'judgment-pack-gateway/receipt/3:',receipt)
   const envelope=envelopeOf(receipt,session)
   return {content:[{type:'text',text:canon(envelope)}],structuredContent:envelope} as McpToolResult
  }
  const t:HostTool={name:vector.tool,taxonomy:owners()[vector.tool as 'query'],description:'approved',inputSchema:{type:'object'},execute,source:{kind:'mcp',id:'tickets',trust:'connected',toolListDigest:digest(snapshot()),descriptorSnapshot:snapshot(),descriptorApproval:approval(),currentDescriptorSnapshot:()=>snapshot(),gatewayReceipt:{publicKey:pin.pub,authority:vector.authority,descriptors}}}
  const admitted=await declareSources([t],[]),rows:SourceFigures[]=[]
  ;(descriptors.tickets as {customer?:boolean}).customer=false
  expect([...admitted.entries.values()][0]!.declared.source!.gatewayReceipt!.descriptors!.tickets!.customer).toBe(true)
  const gate=new SourceGate(admitted.entries,admitted.sources,CONTEXT_DEFAULTS,'marker',(name,detail)=>new GateViolation(name,detail),()=>rows)
  const offered=admitted.hostTools[0]!
  const out=await gate.call(offered,structuredClone(vector.args),new AbortController().signal,offered.execute)
  expect((out as McpToolResult).content).toEqual(vector.artifact.content)
 })
})
