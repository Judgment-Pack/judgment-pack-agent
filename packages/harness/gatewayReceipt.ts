/** Gateway v3 acquisition verification. Trust pins are supplied by the host, never the response. */
import {readDescriptorJSON,readDescriptorSnapshot,descriptorApprovalProblem,type DescriptorApproval} from './descriptorSnapshot'
import type {McpToolResult} from './engine'
import {es256Verifies,keyProblem,p256Point} from './principal'
export const GATEWAY_RECEIPT_ENVELOPE_BYTES=(8<<20)+4096
/** The most UTF-8 bytes of the admission statement a host's lookup may return. */
export const GATEWAY_ADMISSION_BYTES=16<<10
/**
 * How far a receipt an admitted key signed may be served from the verifier's clock, either way, in milliseconds. The
 * package verifies a receipt when its call answers, so the receipt's servedAt is the moment just past; the bound keeps a
 * short-lived key that leaked from signing receipts for later calls dated inside its old window.
 */
export const GATEWAY_ADMITTED_RECEIPT_SKEW_MS=5*60_000
/**
 * Omitted adapter pins leave executable identity unverified.
 *
 * `publicKey` is the gateway's key in lowercase hex, of the algorithm `alg` names: without `alg`, an Ed25519 key (32
 * bytes); with `alg: 'ES256'`, a P-256 key as a compressed point (33 bytes), the form the gateway's `/publickey`
 * answers. The algorithm is never inferred from the key's length (the gateway's ADR-0053).
 *
 * `admission`, optional, returns the key-admission statement that admits `keyId` (the gateway's ADR-0068): the text
 * `GET /publickey/admission/{keyId}` answers at the gateway, or undefined where none does. It is called only for a
 * receipt whose `keyId` is not the pinned key's, which a gateway with `receiptKeyWindow` signs with a short-lived key.
 * The statement is verified against the pin on every call; its text is evidence, not trust, so the host may fetch it
 * through the same front and cache it. Without `admission` such a receipt is refused, as before.
 *
 * `descriptors`, optional, pins descriptor provenance (#396; the gateway's SPEC §9): per binding name, the descriptor
 * captures the host approved and the one the run started under. A receipt of a call whose source is approved under a
 * pinned binding verifies only where its acquisition's `descriptorProvenance` is that run capture, all three members; a
 * binding with no entry is refused while the pin holds entries for others. A failing receipt is refused with a
 * `GatewayDescriptorRefusal`, after its signature and key verified. Without `descriptors` no provenance is read, as before.
 */
export interface GatewayReceiptTrust {publicKey:string;alg?:'ES256';authority:string;adapter?:{name:string;version:string;digest:string};descriptors?:Record<string,GatewayDescriptorPin>;admission?:(keyId:string,signal:AbortSignal)=>Promise<string|undefined>}
/**
 * A descriptor capture as a receipt's `acquisition.descriptorProvenance` names it: `snapshot`, the digest of the
 * descriptor snapshot, and `statement`, the digest of the signed capture statement, each `sha256:` and 64 lowercase hex
 * characters; and `binding`, the binding reference the snapshot was captured under, `name@sha256:<64 lowercase hex>`.
 * The gateway's `connect` prints the three.
 */
export interface GatewayDescriptorPair {snapshot:string;statement:string;binding:string}
/**
 * One binding's pin: `approved`, the captures the host approved (1 to GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING, distinct),
 * and `run`, the one the run started under, which must be among them. Every capture's binding reference names the
 * binding the pin is held under. `customer` says the binding's source is a customer binding with a pinned descriptor
 * snapshot (#401): its receipts carry the customer statement, over the call, `approval.binding` and the run capture's
 * snapshot, and only that one verifies; any other binding's verify only with the statement over the call alone.
 */
export interface GatewayDescriptorPin {approved:readonly GatewayDescriptorPair[];run:GatewayDescriptorPair;customer?:boolean}
/** A binding's approved captures are at most this many: typically the current and the previous, held together while the gateway is repinned. */
export const GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING=4
/**
 * The reasons a descriptor pin refuses, the `reason` of a `GatewayDescriptorRefusal`; the Go verifier gives the same:
 * - `descriptor-binding-not-pinned`: the pin holds no entry for the binding the call's source is approved under (the
 *   name of `approval.binding`), though it holds entries for others;
 * - `descriptor-provenance-absent`: the receipt's acquisition carries no `descriptorProvenance`, or one that is not
 *   exactly `{snapshot, statement, binding}` of their forms;
 * - `descriptor-pair-not-approved`: the receipt names a capture the binding's pin does not approve;
 * - `descriptor-pair-not-run`: the receipt names an approved capture that is not the one the run started under;
 * - `descriptor-run-not-approved`: the run's own capture is not among its binding's approved ones. This is the host's
 *   error: `gatewayTrustProblem` gives it, and `verifyGatewayResult` refuses with it after it reads its input and before it
 *   reads the response;
 * - `descriptor-statement-differs`: the binding's pin is marked `customer` and the receipt's statement is not the
 *   customer statement of this call: the call, the approved binding reference and the run capture's snapshot;
 * - `descriptor-statement-customer`: the receipt's statement is the customer statement of this call, and the binding's
 *   pin is not marked `customer`. This is the host's error: the pin must say so before such a receipt verifies.
 */
export type GatewayDescriptorReason='descriptor-binding-not-pinned'|'descriptor-provenance-absent'|'descriptor-pair-not-approved'|'descriptor-pair-not-run'|'descriptor-run-not-approved'|'descriptor-statement-differs'|'descriptor-statement-customer'
/**
 * The checks `verifyGatewayResult` names, in the order it makes them (#403), the `check` of a `GatewayReceiptRefusal`.
 * The Go verifier names the same checks with the same strings (Go's `GatewayCheck` constants), except `scope`, which
 * Go's execution context does not carry; where Go names `cancelled`, this verifier throws the signal's reason.
 * - `input`: the verification input: the limit, the invocation's session and scope, the approval, the tool's name, and
 *   the arguments, an object within its bound of values the gateway's canonical form holds;
 * - `trust`: the receipt trust is not a valid pin (`gatewayTrustProblem`), for any reason but
 *   `descriptor-run-not-approved`, which is that reason's refusal;
 * - `approval`: the descriptor snapshot does not read, or the approval does not admit it or the tool;
 * - `envelope`: the tool result is not exactly one text part of type and text and the structured content, or it says
 *   isError;
 * - `envelope-bound`: the text is over the limit, or the result over the bound it is read within;
 * - `envelope-json`: the text or the structured content is not JSON the gateway's canonical form reads;
 * - `envelope-twins`: the envelope is not exactly session, result, receipt and salts, or the text and the structured
 *   content differ;
 * - `evidence`: the receipt, the salts or the result is not an object, the salts hold another member than args and
 *   statement, or the result carries a receipt member;
 * - `session`: the receipt is not this invocation's: its session, call index or previous signature;
 * - `source`: the receipt is not a version 3 acquisition of the pinned authority and the approved source, or it
 *   carries an action;
 * - `scope`: the receipt is not of the delegated scope (RFC 0030 §2);
 * - `signature`: the signature is not 128 lowercase hex characters, or does not verify;
 * - `algorithm`: the receipt's alg member is neither absent nor "ES256";
 * - `key`: the receipt's keyId is not the pinned key's, and no admission admits it;
 * - `arguments`: the arguments commitment is not the call's, or its salt is not of its form;
 * - `result`: the result digest is not the signed result's;
 * - `acquisition`: the acquisition is not an object of shape "mcp";
 * - `adapter`: the signed adapter identity is not exactly name, version and digest of their forms;
 * - `adapter-pin`: the signed adapter identity is not the trust's pinned one;
 * - `statement`: the statement is not the expected form's, and no descriptor reason names it;
 * - `endpoint`: the endpoint, transport or server is not the approval's, or a stdio approval's receipt carries a
 *   transport or a server;
 * - `artifact`: the signed result's content is not an array or its isError not a boolean.
 */
export type GatewayReceiptCheck='input'|'trust'|'approval'|'envelope'|'envelope-bound'|'envelope-json'|'envelope-twins'|'evidence'|'session'|'source'|'scope'|'signature'|'algorithm'|'key'|'arguments'|'result'|'acquisition'|'adapter'|'adapter-pin'|'statement'|'endpoint'|'artifact'
/**
 * `verifyGatewayResult`'s refusal (#403): `check` names the check that refused, the same name the Go verifier's
 * `GatewayReceiptRefusal.Check` gives for the same input. Its message is the one this check has always thrown, so a host
 * that matches a message reads what it read before. A `GatewayDescriptorRefusal` is one, whose `check` is its `reason`.
 */
export class GatewayReceiptRefusal extends Error {
 readonly check:GatewayReceiptCheck|GatewayDescriptorReason
 constructor(check:GatewayReceiptCheck|GatewayDescriptorReason,message:string){super(message);this.name='GatewayReceiptRefusal';this.check=check}
}
/** `verifyGatewayResult`'s refusal where the trust's descriptor pin refuses; `reason` says which rule, and is its `check`. */
export class GatewayDescriptorRefusal extends GatewayReceiptRefusal {
 readonly reason:GatewayDescriptorReason
 constructor(reason:GatewayDescriptorReason){super(reason,'Gateway receipt verification failed: '+reason);this.name='GatewayDescriptorRefusal';this.reason=reason}
}
/** `run()`, where it throws, as the refusal of `check` with the thrown message. */
function checked<T>(check:GatewayReceiptCheck,run:()=>T):T{
 try{return run()}catch(error){throw error instanceof GatewayReceiptRefusal?error:new GatewayReceiptRefusal(check,error instanceof Error?error.message:String(error))}
}
async function checkedAsync<T>(check:GatewayReceiptCheck,run:()=>Promise<T>):Promise<T>{
 try{return await run()}catch(error){throw error instanceof GatewayReceiptRefusal?error:new GatewayReceiptRefusal(check,error instanceof Error?error.message:String(error))}
}
/**
 * `scope` is the scope identifier of the run's delegation (spec RFC 0030 §2). Under a delegation bound to one, it is that
 * identifier: the executor sends it as the request's scope, and a receipt whose `scope` is not it is withheld. Under a
 * delegation bound to none, it is null: the executor sends no scope, and a receipt that carries one is withheld. Absent in
 * a run with no delegation, whose receipts are not held to a scope.
 */
export interface GatewayExecutionContext {readonly receiptSession:string;readonly scope?:string|null}
const invocations=new WeakMap<AbortSignal,Readonly<GatewayExecutionContext>>()
/** Read-only executor context; absent outside an admitted Gateway invocation. Never model input. */
export function gatewayExecutionContext(signal:AbortSignal):Readonly<GatewayExecutionContext>|undefined{return invocations.get(signal)}
/** @internal Called only on the distinct bounded signal created for this invocation. */
export function beginGatewayInvocation(signal:AbortSignal,scope?:string|null):Readonly<GatewayExecutionContext>{
 if(invocations.has(signal))throw Error('Gateway invocation context already exists')
 const nonce=crypto.getRandomValues(new Uint8Array(32))
 const context:GatewayExecutionContext=Object.freeze(scope===undefined?{receiptSession:'agent-'+hex(nonce)}:{receiptSession:'agent-'+hex(nonce),scope})
 invocations.set(signal,context);return context
}
/** @internal Package-owned deadline wrappers carry the same immutable context. */
export function inheritGatewayInvocation(parent:AbortSignal,child:AbortSignal):void{const context=invocations.get(parent);if(context)invocations.set(child,context)}
const object=(v:unknown):v is Record<string,unknown>=>typeof v==='object'&&v!==null&&!Array.isArray(v)
const hex=(v:Uint8Array)=>Array.from(v,b=>b.toString(16).padStart(2,'0')).join('')
const unhex=(v:unknown,n:number):Uint8Array<ArrayBuffer>=>{if(typeof v!=='string'||!new RegExp(`^[0-9a-f]{${n*2}}$`).test(v))throw Error('invalid hex');return Uint8Array.from(v.match(/../g)!,x=>parseInt(x,16))}
const bytes=(s:string)=>Uint8Array.from(new TextEncoder().encode(s))
const pointOrder=(a:string,b:string)=>{const l=[...a],r=[...b];for(let i=0;i<Math.min(l.length,r.length);i++){const d=l[i]!.codePointAt(0)!-r[i]!.codePointAt(0)!;if(d)return d}return l.length-r.length}
/** Only values round-trippable through the Gateway integer domain are accepted. */
function canonical(v:unknown):string{
 if(Array.isArray(v))return '['+v.map(canonical).join(',')+']'
 if(object(v))return '{'+Object.keys(v).sort(pointOrder).map(k=>JSON.stringify(k)+':'+canonical(v[k])).join(',')+'}'
 if(typeof v==='number'&&(!Number.isSafeInteger(v)||Object.is(v,-0)))throw Error('unsupported numeric value')
 if(v===null||typeof v==='string'||typeof v==='boolean'||typeof v==='number')return JSON.stringify(v)
 throw Error('unsupported value')
}
async function digest(v:Uint8Array):Promise<string>{return 'sha256:'+hex(new Uint8Array(await crypto.subtle.digest('SHA-256',Uint8Array.from(v))))}
async function commitment(salt:unknown,label:string,value:unknown):Promise<string>{const a=unhex(salt,32),b=bytes(label+canonical(value)),joined=new Uint8Array(a.length+b.length);joined.set(a);joined.set(b,a.length);return digest(joined)}
export function gatewayTrustProblem(trust:GatewayReceiptTrust|undefined):string{
 if(!object(trust)||Object.keys(trust).some(k=>!['publicKey','alg','authority','adapter','descriptors','admission'].includes(k))||!pinnedKey(trust)||trust.admission!==undefined&&typeof trust.admission!=='function'||typeof trust.authority!=='string'||trust.authority.length<1||trust.authority.length>256)return 'invalid pinned Gateway receipt trust'
 if(trust.adapter!==undefined&&(!object(trust.adapter)||Object.keys(trust.adapter).length!==3||Object.keys(trust.adapter).some(k=>!['name','version','digest'].includes(k))||typeof trust.adapter.name!=='string'||trust.adapter.name.length<1||trust.adapter.name.length>2048||typeof trust.adapter.version!=='string'||trust.adapter.version.length>256||typeof trust.adapter.digest!=='string'||!/^sha256:[0-9a-f]{64}$/.test(trust.adapter.digest)))return 'invalid pinned Gateway adapter identity'
 return trust.descriptors===undefined?'':descriptorPinProblem(trust.descriptors)
}
// The descriptor pin (#396): which descriptor capture a receipt may name. From gateway v0.45.0 a receipt's acquisition
// carries descriptorProvenance {snapshot, statement, binding} where the platform was captured under a signed statement
// (the gateway's SPEC §9), inside what is signed.
const DIGEST=/^sha256:[0-9a-f]{64}$/
const bindingName=(name:unknown):name is string=>typeof name==='string'&&name!==''&&name!=='.'&&name!=='..'&&!/[/\\@]/.test(name)
/** A binding reference's name, where `ref` is name@sha256:<64 lowercase hex>. */
function bindingRefName(ref:unknown):string|undefined{
 if(typeof ref!=='string')return undefined
 const at=ref.indexOf('@'),name=ref.slice(0,at)
 return at>=0&&bindingName(name)&&DIGEST.test(ref.slice(at+1))?name:undefined
}
/** `v` as a capture: exactly snapshot, statement and binding, each a string of its form. */
function descriptorPair(v:unknown):GatewayDescriptorPair|undefined{
 if(!object(v)||Object.keys(v).length!==3||!['snapshot','statement','binding'].every(k=>Object.hasOwn(v,k)))return undefined
 const {snapshot,statement,binding}=v
 return typeof snapshot==='string'&&DIGEST.test(snapshot)&&typeof statement==='string'&&DIGEST.test(statement)&&bindingRefName(binding)!==undefined?{snapshot,statement,binding:binding as string}:undefined
}
const samePair=(a:GatewayDescriptorPair,b:GatewayDescriptorPair)=>a.snapshot===b.snapshot&&a.statement===b.statement&&a.binding===b.binding
/**
 * Why `pin` is no descriptor pin, or '': a pin that names no binding, a binding name not of its form, a binding with no
 * approved capture, more than GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING or the same one twice, or a capture not of its form or
 * of another binding, is malformed. A pin whose only fault is a run capture its binding does not approve gives
 * `descriptor-run-not-approved`. Every binding is read for form first.
 */
function descriptorPinProblem(pin:unknown):string{
 const malformed='invalid pinned Gateway descriptor provenance'
 if(!object(pin)||Object.keys(pin).length===0)return malformed
 for(const [name,entry] of Object.entries(pin)){
  if(!bindingName(name)||!object(entry)||Object.keys(entry).some(k=>!['approved','run','customer'].includes(k))||!Object.hasOwn(entry,'approved')||!Object.hasOwn(entry,'run')||Object.hasOwn(entry,'customer')&&typeof entry.customer!=='boolean')return malformed
  const run=descriptorPair(entry.run),approved=entry.approved
  if(run===undefined||bindingRefName(run.binding)!==name||!Array.isArray(approved)||approved.length<1||approved.length>GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING)return malformed
  const seen:GatewayDescriptorPair[]=[]
  for(const item of approved){
   const p=descriptorPair(item)
   if(p===undefined||bindingRefName(p.binding)!==name||seen.some(q=>samePair(p,q)))return malformed
   seen.push(p)
  }
 }
 for(const entry of Object.values(pin as Record<string,GatewayDescriptorPin>))if(!entry.approved.some(p=>samePair(p,entry.run)))return 'descriptor-run-not-approved'
 return ''
}
/**
 * The reason `pin` refuses a receipt's acquisition, for a call whose source is approved under the binding reference
 * `approvedBinding`, or undefined where it accepts it. The pin's entry is chosen by the approved binding's name, never by
 * the response. Without a pin nothing is read.
 */
function descriptorRefusal(pin:GatewayReceiptTrust['descriptors'],approvedBinding:string,acquisition:Record<string,unknown>):GatewayDescriptorReason|undefined{
 if(pin===undefined)return undefined
 const name=approvedBinding.slice(0,approvedBinding.indexOf('@'))
 if(!Object.hasOwn(pin,name))return 'descriptor-binding-not-pinned'
 const entry=pin[name]!,p=descriptorPair(acquisition.descriptorProvenance)
 if(p===undefined)return 'descriptor-provenance-absent'
 if(!entry.approved.some(q=>samePair(p,q)))return 'descriptor-pair-not-approved'
 if(!samePair(p,entry.run))return 'descriptor-pair-not-run'
 return undefined
}
// The keys a receipt is verified under (the gateway's ADR-0053, ADR-0068). A receipt names its algorithm in its alg
// member, "ES256", exactly when a P-256 key signed it, inside what is signed; without the member it is Ed25519. It
// verifies only under a key given with its own algorithm: the pin's alg, or the admission's.
type HeldKey={alg:''|'ES256';key:string}
function heldKey(alg:unknown,key:unknown,ed25519Rule:boolean):HeldKey|undefined{
 if(typeof key!=='string')return undefined
 if(alg===undefined||alg==='')return /^[0-9a-f]{64}$/.test(key)&&(!ed25519Rule||keyProblem(key)===undefined)?{alg:'',key}:undefined
 if(alg==='ES256')return /^[0-9a-f]{66}$/.test(key)&&typeof p256Point(key)!=='string'?{alg:'ES256',key}:undefined
 return undefined
}
const pinnedKey=(trust:GatewayReceiptTrust)=>trust.alg!==undefined&&trust.alg!=='ES256'?undefined:heldKey(trust.alg,trust.publicKey,false)
function recordAlg(record:Record<string,unknown>):''|'ES256'|undefined{
 if(!Object.hasOwn(record,'alg'))return ''
 return record.alg==='ES256'?'ES256':undefined
}
const keyId=async(key:HeldKey)=>(await digest(unhex(key.key,key.key.length/2))).slice(7,39)
async function signedBy(alg:''|'ES256',key:HeldKey,signature:string,message:string):Promise<boolean>{
 if(key.alg!==alg)return false
 if(alg==='ES256'){const point=p256Point(key.key);return typeof point!=='string'&&es256Verifies(point,signature,message)}
 try{
  const imported=await crypto.subtle.importKey('raw',unhex(key.key,32),{name:'Ed25519'},false,['verify'])
  return await crypto.subtle.verify('Ed25519',imported,unhex(signature,64),bytes(message))
 }catch{return false}
}
const STAMP=/^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$/
/** A YYYY-MM-DDThh:mm:ssZ stamp the calendar holds, as milliseconds, or undefined. */
function stamp(v:unknown):number|undefined{
 if(typeof v!=='string'||!STAMP.test(v))return undefined
 const t=Date.parse(v)
 return Number.isFinite(t)&&new Date(t).toISOString()===v.slice(0,19)+'.000Z'?t:undefined
}
const ADMISSION_MEMBERS=['admissionVersion','kind','keyId','admittedKey','admittedKeyId','instance','notBefore','notAfter','windowBound','signature']
/**
 * The key an admission statement admits for `keyId` at `servedAt`, where the host's lookup returns one and it loads
 * under the pin (the gateway's ADR-0068 §3): exactly its members; version 1 and kind key-admission; signed by the pinned
 * key, under the pin's algorithm, over its own prefix; admittedKeyId the admitted key's key id and the receipt's keyId;
 * the window at most its bound, the bound at most 3600 seconds; and the window covering servedAt, notBefore ≤ servedAt <
 * notAfter. The lookup's text is evidence, never trusted: a statement that does not load admits nothing. The receipt's
 * servedAt must also be within GATEWAY_ADMITTED_RECEIPT_SKEW_MS of the verifier's clock: the statement's window alone binds
 * the receipt only to the time the short-lived key signed into it.
 */
async function admittedKey(trust:GatewayReceiptTrust,pin:HeldKey,id:unknown,servedAt:unknown,signal:AbortSignal):Promise<HeldKey|undefined>{
 const at=stamp(servedAt)
 if(trust.admission===undefined||typeof id!=='string'||!/^[0-9a-f]{32}$/.test(id)||at===undefined||Math.abs(at-Date.now())>GATEWAY_ADMITTED_RECEIPT_SKEW_MS)return undefined
 let text:unknown
 try{text=await trust.admission(id,signal)}catch{return undefined}
 signal.throwIfAborted()
 if(typeof text!=='string'||text.length===0||bytes(text).length>GATEWAY_ADMISSION_BYTES)return undefined
 let statement:unknown
 try{statement=readDescriptorJSON(text,true)}catch{return undefined}
 if(!object(statement)||Object.keys(statement).some(k=>k!=='alg'&&!ADMISSION_MEMBERS.includes(k))||!ADMISSION_MEMBERS.every(k=>Object.hasOwn(statement as object,k)))return undefined
 if(statement.admissionVersion!=='1'||statement.kind!=='key-admission'||statement.keyId!==await keyId(pin))return undefined
 const alg=recordAlg(statement)
 if(alg===undefined||alg!==pin.alg)return undefined
 const admitted=heldKey(alg,statement.admittedKey,true)
 if(!admitted)return undefined
 const admittedId=statement.admittedKeyId,instance=statement.instance
 if(typeof admittedId!=='string'||!/^[0-9a-f]{32}$/.test(admittedId)||typeof instance!=='string'||!/^[0-9a-f]{32}$/.test(instance)||admittedId!==await keyId(admitted)||admittedId!==id)return undefined
 const notBefore=stamp(statement.notBefore),notAfter=stamp(statement.notAfter),bound=statement.windowBound
 if(notBefore===undefined||notAfter===undefined||notBefore>=notAfter||typeof bound!=='number'||!Number.isSafeInteger(bound)||bound<1||bound>3600||notAfter-notBefore>bound*1000)return undefined
 const signature=statement.signature
 if(typeof signature!=='string'||!/^[0-9a-f]{128}$/.test(signature))return undefined
 const unsigned={...statement};delete unsigned.signature
 if(!await signedBy(alg,pin,signature,'judgment-pack-gateway/key-admission/1:'+canonical(unsigned)))return undefined
 if(at<notBefore||at>=notAfter)return undefined
 return admitted
}

/** A copy of the trust a source declares: its data members cloned, its admission lookup kept as the host gave it. */
export function copyGatewayTrust(trust:GatewayReceiptTrust):GatewayReceiptTrust{
 const {admission,...pins}=trust
 return {...structuredClone(pins),...(admission===undefined?{}:{admission})}
}

/** Verify the actual Gateway MCP envelope, then return only its signed artifact as the tool result.
 * The receipt authenticates its fields, not the independently approved descriptor taxonomy. A refusal is a
 * `GatewayReceiptRefusal` naming its check (#403); a descriptor pin's is a `GatewayDescriptorRefusal`.
 */
export async function verifyGatewayResult(raw:McpToolResult,trust:GatewayReceiptTrust,approval:DescriptorApproval,snapshotBytes:Uint8Array,tool:string,args:Record<string,unknown>,invocation:Readonly<GatewayExecutionContext>,maxBytes:number,signal:AbortSignal):Promise<{result:McpToolResult;receipt:string}>{
 signal.throwIfAborted()
 if(!Number.isSafeInteger(maxBytes)||maxBytes<=0||maxBytes>GATEWAY_RECEIPT_ENVELOPE_BYTES||!object(invocation)||typeof invocation.receiptSession!=='string'||!/^agent-[0-9a-f]{64}$/.test(invocation.receiptSession)||invocation.scope!==undefined&&invocation.scope!==null&&typeof invocation.scope!=='string'||!object(approval)||!object(args)||typeof tool!=='string'||tool.length<1||tool.length>128)throw new GatewayReceiptRefusal('input','invalid Gateway verification input')
 // The arguments are input: bounded, and of values the gateway's canonical form holds, read before the trust, as the Go
 // verifier reads its own (#403).
 checked('input',()=>{boundValue(args,1<<20);canonical(args)})
 // The trust is read once, here, before the first await (#398): the call verifies under its own copy of the pins, so
 // nothing the host does to its trust while a key's admission is looked up changes what this call accepts. The copy is
 // taken first and the copy is what is validated, as Go does (#438): a trust whose members answer differently between
 // reads (an accessor) cannot pass the check on one answer and be verified under another.
 try{trust=copyGatewayTrust(trust)}catch{throw new GatewayReceiptRefusal('trust','invalid Gateway trust')}
 const trustProblem=gatewayTrustProblem(trust)
 if(trustProblem==='descriptor-run-not-approved')throw new GatewayDescriptorRefusal(trustProblem)
 if(trustProblem)throw new GatewayReceiptRefusal('trust','invalid Gateway trust')
 const snapshot=checked('approval',()=>readDescriptorSnapshot(snapshotBytes))
 if(checked('approval',()=>descriptorApprovalProblem(snapshot,approval)||descriptorApprovalProblem(snapshot,approval,tool,approval.toolTaxonomies[tool])))throw new GatewayReceiptRefusal('approval','unapproved Gateway source')
 if(!object(raw)||Object.keys(raw).some(k=>!['content','structuredContent','isError'].includes(k))||!Object.hasOwn(raw,'structuredContent')||raw.isError===true||!Array.isArray(raw.content)||raw.content.length!==1)throw new GatewayReceiptRefusal('envelope','invalid Gateway envelope')
 const part=raw.content[0]
 if(!object(part)||Object.keys(part).some(k=>!['type','text'].includes(k))||part.type!=='text'||typeof part.text!=='string')throw new GatewayReceiptRefusal('envelope','unbounded Gateway envelope')
 if(bytes(part.text).length>maxBytes)throw new GatewayReceiptRefusal('envelope-bound','unbounded Gateway envelope')
 checked('envelope-bound',()=>boundValue(raw,4*maxBytes+1024))
 const complete=JSON.stringify(raw)
 if(bytes(complete).length>4*maxBytes+1024)throw new GatewayReceiptRefusal('envelope-bound','unbounded Gateway wrapper')
 const twin=checked('envelope-json',()=>readDescriptorJSON(JSON.stringify(raw.structuredContent),true))
 const envelope=checked('envelope-json',()=>readDescriptorJSON(part.text as string,true))
 if(!object(envelope)||Object.keys(envelope).some(k=>!['session','result','receipt','salts'].includes(k))||Object.keys(envelope).length!==4||canonical(envelope)!==canonical(twin))throw new GatewayReceiptRefusal('envelope-twins','Gateway envelope representations differ')
 const receipt=envelope.receipt,salts=envelope.salts,artifact=envelope.result
 // The salts are unsigned: only the two the commitments open are admitted (#242: a verified envelope is retained whole, so any other member would be unverified bytes kept as context).
 if(!object(receipt)||!object(salts)||!object(artifact)||Object.hasOwn(artifact,'receipt')||Object.keys(salts).some(k=>k!=='args'&&k!=='statement'))throw new GatewayReceiptRefusal('evidence','missing signed Gateway evidence')
 if(envelope.session!==invocation.receiptSession||receipt.sessionId!==invocation.receiptSession||receipt.callIndex!==0||receipt.prevSignature!==null)throw new GatewayReceiptRefusal('session','receipt is not this invocation')
 if(receipt.receiptVersion!=='3'||receipt.kind!=='acquisition'||Object.hasOwn(receipt,'action')||receipt.authority!==trust.authority||receipt.source!==approval.platform+'/'+approval.operation)throw new GatewayReceiptRefusal('source','wrong Gateway receipt source')
 // RFC 0030 §2: under a delegation, a receipt of another scope identifier than the chain's, of none under a bound chain,
 // or of any under an unbound chain (null), is not this call's answer.
 if(invocation.scope!==undefined&&(invocation.scope===null?Object.hasOwn(receipt,'scope'):receipt.scope!==invocation.scope))throw new GatewayReceiptRefusal('scope','Gateway receipt is not of the delegated scope')
 checked('signature',()=>unhex(receipt.signature,64))
 const alg=recordAlg(receipt),pin=pinnedKey(trust)!
 if(alg===undefined)throw new GatewayReceiptRefusal('algorithm','unknown Gateway receipt algorithm')
 const key=receipt.keyId===await keyId(pin)?pin:await admittedKey(trust,pin,receipt.keyId,receipt.servedAt,signal)
 if(!key)throw new GatewayReceiptRefusal('key','wrong Gateway signing key')
 const unsigned={...receipt};delete unsigned.signature
 if(!await signedBy(alg,key,receipt.signature as string,'judgment-pack-gateway/receipt/3:'+canonical(unsigned)))throw new GatewayReceiptRefusal('signature','invalid Gateway signature')
 if(receipt.argumentsCommitment!==await checkedAsync('arguments',()=>commitment(salts.args,'args:',{tool,arguments:args})))throw new GatewayReceiptRefusal('arguments','Gateway receipt does not bind call/result')
 if(receipt.resultDigest!==await digest(bytes(canonical(artifact))))throw new GatewayReceiptRefusal('result','Gateway receipt does not bind call/result')
 const acquisition=receipt.acquisition
 if(!object(acquisition)||acquisition.shape!=='mcp')throw new GatewayReceiptRefusal('acquisition','not an MCP acquisition')
 const adapter=acquisition.adapter
 if(!object(adapter)||Object.keys(adapter).length!==3||typeof adapter.name!=='string'||adapter.name.length<1||adapter.name.length>2048||typeof adapter.version!=='string'||adapter.version.length>256||typeof adapter.digest!=='string'||!/^sha256:[0-9a-f]{64}$/.test(adapter.digest)||Object.keys(adapter).some(k=>!['name','version','digest'].includes(k)))throw new GatewayReceiptRefusal('adapter','invalid signed adapter identity')
 if(trust.adapter!==undefined&&canonical(adapter)!==canonical(trust.adapter))throw new GatewayReceiptRefusal('adapter-pin','Gateway adapter differs from independent pin')
 // The statement's form is chosen by the trust, never by the receipt: the customer form where the approved binding's
 // pin is marked `customer`, the call alone otherwise. The other form is computed only for a pinned binding and only to
 // name a refusal, never to accept, and that reason is given last, with the pin's others.
 const pinName=approval.binding.slice(0,approval.binding.indexOf('@'))
 const pinEntry=trust.descriptors!==undefined&&Object.hasOwn(trust.descriptors,pinName)?trust.descriptors[pinName]!:undefined
 const plainStatement=await checkedAsync('statement',()=>commitment(salts.statement,'statement:',canonical({tool,arguments:args})))
 let statementReason:GatewayDescriptorReason|undefined
 if(pinEntry===undefined){
  if(acquisition.statement!==plainStatement)throw new GatewayReceiptRefusal('statement','Gateway statement differs from call')
 }else{
  const customerStatement=await checkedAsync('statement',()=>commitment(salts.statement,'statement:',canonical({tool,arguments:args,binding:approval.binding,descriptorSnapshot:pinEntry.run.snapshot})))
  const customer=pinEntry.customer===true
  if(acquisition.statement!==(customer?customerStatement:plainStatement)){
   if(customer)statementReason='descriptor-statement-differs'
   else if(acquisition.statement===customerStatement)statementReason='descriptor-statement-customer'
   else throw new GatewayReceiptRefusal('statement','Gateway statement differs from call')
  }
 }
 if(approval.endpoint!==undefined){
  if(acquisition.transport!=='http'||acquisition.endpoint!==approval.endpoint||canonical(acquisition.server)!==canonical(snapshot.server))throw new GatewayReceiptRefusal('endpoint','Gateway endpoint/server differs from approval')
 }else if(Object.hasOwn(acquisition,'transport')||Object.hasOwn(acquisition,'server'))throw new GatewayReceiptRefusal('endpoint','unexpected remote acquisition')
 if(artifact.content!==undefined&&!Array.isArray(artifact.content)||artifact.isError!==undefined&&typeof artifact.isError!=='boolean')throw new GatewayReceiptRefusal('artifact','invalid signed MCP artifact')
 signal.throwIfAborted()
 // The descriptor pin's reasons are given last of the receipt's checks (#403): a receipt refused for anything else, its
 // signature and key first and its signed artifact's shape last, is never given one.
 const descriptorReason=descriptorRefusal(trust.descriptors,approval.binding,acquisition)
 if(descriptorReason!==undefined)throw new GatewayDescriptorRefusal(descriptorReason)
 if(statementReason!==undefined)throw new GatewayDescriptorRefusal(statementReason)
 return {result:structuredClone(artifact) as unknown as McpToolResult,receipt:receipt.signature as string}
}

/** Bound a caller-supplied tree before serialization and refuse cycles/unsupported values. */
function boundValue(value:unknown,remaining:number):void {
 const visit=(v:unknown,depth:number):void=>{
  if(depth>128||--remaining<0)throw Error('unbounded Gateway value')
  if(typeof v==='string')remaining-=v.length
  else if(Array.isArray(v)){for(const item of v)visit(item,depth+1)}
  else if(object(v)){for(const key of Object.keys(v)){remaining-=key.length+3;visit(v[key],depth+1)}}
  else if(v===null||typeof v==='boolean'||typeof v==='number')remaining-=32
  else throw Error('unsupported Gateway value')
  if(remaining<0)throw Error('unbounded Gateway value')
 };visit(value,0)
}
