// @vitest-environment node
// Receipts in both algorithms, by the pinned key and by an admitted short-lived key (the gateway's ADR-0053, ADR-0068);
// the Go library's go/context/gateway_receipt_keys_test.go holds the same cases.
import {describe,it,expect,beforeEach,afterEach,vi} from 'vitest'
import {createHash,generateKeyPairSync,sign,type KeyObject} from 'node:crypto'
import vector from '../../contract/testdata/taxonomy/gateway-receipt-v3.json'
import keyed from '../../contract/testdata/taxonomy/gateway-receipt-keys.json'
import {verifyGatewayResult,gatewayTrustProblem,gatewayExecutionContext,GATEWAY_RECEIPT_ENVELOPE_BYTES,GATEWAY_ADMISSION_BYTES,GATEWAY_ADMITTED_RECEIPT_SKEW_MS,type GatewayReceiptTrust} from './gatewayReceipt'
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
const approval=():DescriptorApproval=>({platform:'tickets',binding:'tickets@sha256:'+'a'.repeat(64),operation:'live',toolTaxonomies:owners()})
const snapshot=()=>Uint8Array.from(Buffer.from(canon({snapshotVersion:'2',operation:'live',platform:'tickets',binding:approval().binding,capturedAt:'2026-10-25T00:00:00Z',policy:1,server:{name:'fixture',version:'1'},tools:Object.fromEntries(Object.entries(owners()).map(([name,taxonomy])=>[name,{taxonomy}]))})))
/** The synthetic receipt's core (no endpoint), unsigned and without keyId: what the vectors sign. */
function core():Record<string,unknown>{
 const call={tool:vector.tool,arguments:vector.args}
 const acquisition={shape:'mcp',statement:commit('statement:',canon(call)),adapter:vector.adapter,endpoint:null,snapshot:null,peerIdentity:null,schema:null,upstreamToken:null,observedAt:'2026-10-25T00:00:00Z'}
 return {receiptVersion:'3',sessionId:vector.session,callIndex:0,prevSignature:null,kind:'acquisition',authority:vector.authority,source:'tickets/live',argumentsCommitment:commit('args:',call),resultDigest:digest(canon(vector.artifact)),acquisition}
}
const outer=(receipt:Record<string,unknown>):McpToolResult=>{const envelope={session:vector.session,result:structuredClone(vector.artifact),receipt,salts:{args:'0'.repeat(64),statement:'0'.repeat(64)}};return {content:[{type:'text',text:canon(envelope)}],structuredContent:structuredClone(envelope) as McpToolResult['structuredContent']}}
const verifies=async(receipt:Record<string,unknown>,trust:GatewayReceiptTrust,signal=new AbortController().signal)=>{try{await verifyGatewayResult(outer(receipt),trust,approval(),snapshot(),vector.tool,vector.args,{receiptSession:vector.session},GATEWAY_RECEIPT_ENVELOPE_BYTES,signal);return true}catch{return false}}
type Case=(typeof keyed.cases)[number]
const caseTrust=(c:Case,admission?:GatewayReceiptTrust['admission']):GatewayReceiptTrust=>({publicKey:c.trust.publicKey,authority:c.trust.authority,...('alg' in c.trust?{alg:'ES256' as const}:{}),...(admission?{admission}:{})})
const lookupOf=(line:string|null,asked:string[]=[])=>async(keyId:string)=>{asked.push(keyId);return line??undefined}
// The vectors and the rigs are served at 2026-10-25T00:00:10Z: the verifier's clock is set there (Date only).
const SERVED_AT=Date.parse('2026-10-25T00:00:10Z')
beforeEach(()=>{vi.useFakeTimers({toFake:['Date']});vi.setSystemTime(SERVED_AT)})
afterEach(()=>{vi.useRealTimers()})
const N=0xffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632551n

describe('Gateway receipts by key algorithm and admitted key: the gateway-made vectors',()=>{
 it('names four cases signing the synthetic core',()=>{
  expect(keyed.cases.map(c=>c.name)).toEqual(['ed25519-pin','ed25519-admitted','es256-pin','es256-admitted'])
  for(const c of keyed.cases){const r:Record<string,unknown>={...c.receipt};for(const k of ['signature','keyId','alg','servedAt'])delete r[k];expect(canon(r)).toBe(canon(core()))}
 })
 for(const c of keyed.cases){
  const admitted=c.name.endsWith('-admitted'),es256='alg' in c.trust
  it(`${c.name}: verifies, asking for the admission only where the key is admitted`,async()=>{
   const asked:string[]=[]
   expect(gatewayTrustProblem(caseTrust(c))).toBe('')
   expect(await verifies(c.receipt,caseTrust(c,lookupOf(c.admission,asked)))).toBe(true)
   expect(asked).toEqual(admitted?[c.receipt.keyId]:[])
   expect(await verifies(c.receipt,caseTrust(c))).toBe(!admitted)
  })
  it(`${c.name}: refuses changes`,async()=>{
   const trust=caseTrust(c,lookupOf(c.admission))
   const withMember=(name:string,value?:unknown)=>{const r:Record<string,unknown>={...c.receipt};if(value===undefined)delete r[name];else r[name]=value;return r}
   expect(await verifies(withMember('resultDigest','sha256:'+'0'.repeat(64)),trust)).toBe(false)
   expect(await verifies(withMember('alg','EdDSA'),trust)).toBe(false)
   if(es256){
    expect(await verifies(withMember('alg'),trust)).toBe(false)
    const sig=Buffer.from(c.receipt.signature,'hex'),s=N-BigInt('0x'+sig.subarray(32).toString('hex'))
    Buffer.from(s.toString(16).padStart(64,'0'),'hex').copy(sig,32)
    expect(await verifies(withMember('signature',sig.toString('hex')),trust)).toBe(false)
    expect(gatewayTrustProblem({publicKey:c.trust.publicKey,authority:'gateway:test'})).not.toBe('')
   }else{
    expect(await verifies(withMember('alg','ES256'),trust)).toBe(false)
    expect(gatewayTrustProblem({publicKey:c.trust.publicKey,alg:'ES256',authority:'gateway:test'})).not.toBe('')
   }
   if(c.admission!==null){
    expect(await verifies(withMember('servedAt','2026-10-25T01:00:10Z'),trust)).toBe(false)
    expect(await verifies(withMember('servedAt'),trust)).toBe(false)
    const changed=c.admission.replace('"windowBound":300','"windowBound":3600')
    expect(changed).not.toBe(c.admission)
    expect(await verifies(c.receipt,caseTrust(c,lookupOf(changed)))).toBe(false)
    expect(await verifies(c.receipt,caseTrust(c,async()=>{throw Error('unreachable')}))).toBe(false)
   }
  })
 }
})

describe('Gateway receipt trust names its algorithm',()=>{
 const G='036b17d1f2e12c4247f8bce6e563a440f277037d812deb33a0f4a13945d898c296'
 // the first x whose x³ − 3x + b is no square modulo p: no point has it
 const offCurve='02'+'0'.repeat(62)+'04'
 for(const [name,alg,key,ok] of [
  ['ed25519','',  'ab'.repeat(32),true],
  ['es256','ES256',G,true],
  ['es256 uncompressed','ES256','04'+'ab'.repeat(64),false],
  ['es256 off the curve','ES256',offCurve,false],
  ['es256 upper case','ES256',G.toUpperCase(),false],
  ['lower-case alg','es256',G,false],
  ['unknown alg','EdDSA','ab'.repeat(32),false],
  ['empty alg','', 'ab'.repeat(32),false],
 ] as const){
  it(name,()=>{
   const trust={publicKey:key,authority:'gateway:test',...(name==='ed25519'?{}:{alg})} as unknown as GatewayReceiptTrust
   expect(gatewayTrustProblem(trust)==='').toBe(ok)
  })
 }
 it('refuses an admission lookup that is no function',()=>{
  expect(gatewayTrustProblem({publicKey:'ab'.repeat(32),authority:'gateway:test',admission:'https://example.invalid' as never})).not.toBe('')
 })
})

// --- admissions made here, one rule at a time ---------------------------------------------------------------
type Alg=''|'ES256'
interface Signer {alg:Alg;key:KeyObject;pub:string}
function signer(alg:Alg):Signer{
 if(alg==='ES256'){const {privateKey,publicKey}=generateKeyPairSync('ec',{namedCurve:'P-256'});const jwk=publicKey.export({format:'jwk'});const x=Buffer.from(jwk.x!,'base64url'),y=Buffer.from(jwk.y!,'base64url');return {alg,key:privateKey,pub:Buffer.concat([Buffer.from([2|(y[31]!&1)]),x]).toString('hex')}}
 const {privateKey,publicKey}=generateKeyPairSync('ed25519');return {alg,key:privateKey,pub:publicKey.export({format:'der',type:'spki'}).subarray(-32).toString('hex')}
}
const idOf=(pub:string)=>digest(Buffer.from(pub,'hex')).slice(7,39)
/** The gateway's signature: Ed25519, or ES256 as r||s with low S. */
function signWith(s:Signer,message:string):string{
 if(s.alg!=='ES256')return sign(null,Buffer.from(message),s.key).toString('hex')
 const rs=sign('sha256',Buffer.from(message),{key:s.key,dsaEncoding:'ieee-p1363'})
 let v=BigInt('0x'+rs.subarray(32).toString('hex'))
 if(v>(N-1n)/2n)v=N-v
 return rs.subarray(0,32).toString('hex')+v.toString(16).padStart(64,'0')
}
const signRecord=(s:Signer,prefix:string,r:Record<string,unknown>)=>{delete r.signature;r.signature=signWith(s,prefix+canon(r))}
function rig(alg:Alg){
 const pin=signer(alg),admitted=signer(alg)
 const admission:Record<string,unknown>={admissionVersion:'1',kind:'key-admission',keyId:idOf(pin.pub),admittedKey:admitted.pub,admittedKeyId:idOf(admitted.pub),instance:'c'.repeat(32),notBefore:'2026-10-25T00:00:00Z',notAfter:'2026-10-25T00:05:00Z',windowBound:300,...(alg?{alg}:{})}
 const receipt:Record<string,unknown>={...core(),servedAt:'2026-10-25T00:00:10Z',keyId:idOf(admitted.pub),...(alg?{alg}:{})}
 return {pin,admitted,admission,receipt,verify:async(by:{admission?:Signer;receipt?:Signer}={})=>{
  signRecord(by.admission??pin,'judgment-pack-gateway/key-admission/1:',admission)
  signRecord(by.receipt??admitted,'judgment-pack-gateway/receipt/3:',receipt)
  const line=canon(admission)
  return verifies(receipt,{publicKey:pin.pub,authority:'gateway:test',...(alg?{alg}:{}),admission:async keyId=>{expect(keyId).toBe(receipt.keyId);return line}})
 }}
}
type Rig=ReturnType<typeof rig>

describe('Gateway receipt admissions, rule by rule',()=>{
 for(const alg of ['','ES256'] as const){
  const other:Alg=alg?'':'ES256'
  const cases:[string,(r:Rig)=>{admission?:Signer;receipt?:Signer}|void,boolean][]=[
   ['as made',()=>{},true],
   ['servedAt at notBefore',r=>{r.receipt.servedAt='2026-10-25T00:00:00Z'},true],
   ['servedAt a second before notAfter',r=>{r.receipt.servedAt='2026-10-25T00:04:59Z'},true],
   ['servedAt at hour 24, the next day\'s midnight to a lax reader',r=>{r.receipt.servedAt='2026-10-24T24:00:00Z'},false],
   ['servedAt on a calendar day that is not one',r=>{r.receipt.servedAt='2026-02-30T00:00:00Z'},false],
   ['servedAt at notAfter',r=>{r.receipt.servedAt='2026-10-25T00:05:00Z'},false],
   ['servedAt before notBefore',r=>{r.receipt.servedAt='2026-10-24T23:59:59Z'},false],
   ['servedAt not a stamp',r=>{r.receipt.servedAt='2026-10-25T00:00:10.000Z'},false],
   ['window longer than its bound',r=>{r.admission.notAfter='2026-10-25T00:05:01Z'},false],
   ['window of the whole ceiling',r=>{r.admission.notAfter='2026-10-25T01:00:00Z';r.admission.windowBound=3600},true],
   ['bound above the ceiling',r=>{r.admission.windowBound=3601},false],
   ['bound zero',r=>{r.admission.windowBound=0},false],
   ['notAfter before notBefore',r=>{r.admission.notBefore='2026-10-25T00:05:00Z';r.admission.notAfter='2026-10-25T00:00:00Z'},false],
   ['stamp not canonical',r=>{r.admission.notBefore='2026-10-25T00:00:00+00:00'},false],
   ['a calendar day that is not one',r=>{r.admission.notBefore='2026-02-30T00:00:00Z'},false],
   ['signed by another key',()=>({admission:signer(alg)}),false],
   ['keyId not the pin\'s',r=>{r.admission.keyId='d'.repeat(32)},false],
   ['admittedKeyId not the admitted key\'s',r=>{const o=signer(alg);r.admission.admittedKeyId=idOf(o.pub);r.receipt.keyId=idOf(o.pub)},false],
   ['the receipt names another key id',r=>{const o=signer(alg);r.receipt.keyId=idOf(o.pub);return {receipt:o}},false],
   ['the receipt names another key id, signed by the admitted key',r=>{r.receipt.keyId=idOf(signer(alg).pub)},false],
   ['the receipt names an unknown alg, signed by the admitted key',r=>{r.receipt.alg='EdDSA'},false],
   ['the receipt signed by another key',()=>({receipt:signer(alg)}),false],
   ['the admission\'s alg not the pin\'s',r=>{if(other)r.admission.alg=other;else delete r.admission.alg},false],
   ['a receipt of the other algorithm',r=>{const o=signer(other);r.admission.admittedKey=o.pub;r.admission.admittedKeyId=idOf(o.pub);r.receipt.keyId=idOf(o.pub);if(other)r.receipt.alg=other;else delete r.receipt.alg;return {receipt:o}},false],
   ['a member more',r=>{r.admission.note='x'},false],
   ['version 2',r=>{r.admission.admissionVersion='2'},false],
   ['another kind',r=>{r.admission.kind='rotation'},false],
   ['instance not 32 hex',r=>{r.admission.instance='c'},false],
   ['bound a string',r=>{r.admission.windowBound='300'},false],
  ]
  for(const [name,change,ok] of cases){
   it(`${alg||'ed25519'}: ${name}`,async()=>{const r=rig(alg);const by=change(r)??{};expect(await r.verify(by)).toBe(ok)})
  }
 }
 it('refuses a receipt with an unknown alg though the pinned key signed it so',async()=>{
  for(const alg of ['','ES256'] as const)for(const named of [undefined,'EdDSA','es256','']){
   const pin=signer(alg),receipt:Record<string,unknown>={...core(),keyId:idOf(pin.pub),...(alg?{alg}:{})}
   if(named!==undefined)receipt.alg=named
   signRecord(pin,'judgment-pack-gateway/receipt/3:',receipt)
   expect(await verifies(receipt,{publicKey:pin.pub,authority:'gateway:test',...(alg?{alg}:{})})).toBe(named===undefined)
  }
 })
 it('refuses an admission of a weak Ed25519 key, though the forged signature verifies under it',async()=>{
  const r=rig(''),weak='01'+'00'.repeat(31),forged=weak+'00'.repeat(32)
  r.admission.admittedKey=weak;r.admission.admittedKeyId=idOf(weak);r.receipt.keyId=idOf(weak)
  signRecord(r.pin,'judgment-pack-gateway/key-admission/1:',r.admission)
  r.receipt.signature=forged
  const line=canon(r.admission)
  expect(await verifies(r.receipt,{publicKey:r.pin.pub,authority:'gateway:test',admission:async()=>line})).toBe(false)
 })
 it('bounds the admission text and reads one statement',async()=>{
  const r=rig('ES256');expect(await r.verify()).toBe(true)
  const line=canon(r.admission),trust=(text:string):GatewayReceiptTrust=>({publicKey:r.pin.pub,alg:'ES256',authority:'gateway:test',admission:async()=>text})
  for(const text of [line+' '.repeat(GATEWAY_ADMISSION_BYTES),'','{',line+'\n'+line])expect(await verifies(r.receipt,trust(text))).toBe(false)
 })
})

describe('a declared source whose trust carries an admission lookup',()=>{
 it('keeps the lookup through declaration and verifies a receipt under an admitted key at the gate',async()=>{
  for(const alg of ['','ES256'] as const){
   const r=rig(alg)
   signRecord(r.pin,'judgment-pack-gateway/key-admission/1:',r.admission)
   const line=canon(r.admission),asked:string[]=[]
   const trust:GatewayReceiptTrust={publicKey:r.pin.pub,authority:vector.authority,...(alg?{alg}:{}),adapter:structuredClone(vector.adapter),admission:async keyId=>{asked.push(keyId);return line}}
   const execute:HostTool['execute']=async(_args,bounded)=>{
    const session=gatewayExecutionContext(bounded!)!.receiptSession
    const receipt:Record<string,unknown>={...r.receipt,sessionId:session}
    signRecord(r.admitted,'judgment-pack-gateway/receipt/3:',receipt)
    const envelope={session,result:structuredClone(vector.artifact),receipt,salts:{args:'0'.repeat(64),statement:'0'.repeat(64)}}
    return {content:[{type:'text',text:canon(envelope)}],structuredContent:envelope} as McpToolResult
   }
   const t:HostTool={name:vector.tool,taxonomy:owners()[vector.tool as 'query'],description:'approved',inputSchema:{type:'object'},execute,source:{kind:'mcp',id:'tickets',trust:'connected',toolListDigest:digest(snapshot()),descriptorSnapshot:snapshot(),descriptorApproval:approval(),currentDescriptorSnapshot:()=>snapshot(),gatewayReceipt:trust}}
   const admitted=await declareSources([t],[]),rows:SourceFigures[]=[]
   // the declared trust is the package's copy: the host's later edit of its own object changes nothing
   trust.adapter!.digest='sha256:'+'f'.repeat(64)
   const gate=new SourceGate(admitted.entries,admitted.sources,CONTEXT_DEFAULTS,'marker',(name,detail)=>new GateViolation(name,detail),()=>rows)
   const offered=admitted.hostTools[0]!
   const out=await gate.call(offered,structuredClone(vector.args),new AbortController().signal,offered.execute)
   expect((out as McpToolResult).content).toEqual(vector.artifact.content)
   expect(asked).toEqual([r.receipt.keyId])
  }
 })
})

describe('an admitted key\'s receipt is fresh, and the lookup is guarded',()=>{
 it('is served within the skew of the verifier\'s clock; a pinned receipt is held to no clock',async()=>{
  expect(GATEWAY_ADMITTED_RECEIPT_SKEW_MS).toBe(300_000)
  for(const alg of ['','ES256'] as const)for(const [clock,ok] of [[0,true],[300_000,true],[301_000,false],[-300_000,true],[-301_000,false],[40*86_400_000,false]] as const){
   vi.setSystemTime(SERVED_AT+clock)
   expect(await rig(alg).verify(),`${alg} ${clock}`).toBe(ok)
   const pin=signer(alg),receipt:Record<string,unknown>={...core(),keyId:idOf(pin.pub),...(alg?{alg}:{})}
   signRecord(pin,'judgment-pack-gateway/receipt/3:',receipt)
   expect(await verifies(receipt,{publicKey:pin.pub,authority:'gateway:test',...(alg?{alg}:{})})).toBe(true)
  }
 })
 it('asks the lookup only for a key id of 32 lowercase hex characters',async()=>{
  for(const id of ['../../x','A'.repeat(32),'a'.repeat(31),5,null]){
   const r=rig('');signRecord(r.pin,'judgment-pack-gateway/key-admission/1:',r.admission)
   r.receipt.keyId=id;signRecord(r.admitted,'judgment-pack-gateway/receipt/3:',r.receipt)
   let asked=false
   expect(await verifies(r.receipt,{publicKey:r.pin.pub,authority:'gateway:test',admission:async()=>{asked=true;return canon(r.admission)}})).toBe(false)
   expect(asked,String(id)).toBe(false)
  }
 })
 it('admits nothing from an answer given after the call was cancelled',async()=>{
  const r=rig('ES256');signRecord(r.pin,'judgment-pack-gateway/key-admission/1:',r.admission);signRecord(r.admitted,'judgment-pack-gateway/receipt/3:',r.receipt)
  const controller=new AbortController(),line=canon(r.admission)
  expect(await verifies(r.receipt,{publicKey:r.pin.pub,alg:'ES256',authority:'gateway:test',admission:async()=>{controller.abort();return line}},controller.signal)).toBe(false)
 })
})
