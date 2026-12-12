import {OutputGuard,type RecordMarker} from './outputGuard'
import {canonicalJSON} from './context/chat'
import {checkRecord} from './recordReader'

export const CHECKPOINT_SCHEMA='https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/checkpoint.json'
export const PROVENANCE_SCHEMA='https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/provenance.json'
export const CRITIQUE_SCHEMA='https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/run-event.json#/$defs/critique'
export const EXPORT_SCHEMA='https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/export.json'
export const RECORD_SCHEMAS=[CHECKPOINT_SCHEMA,PROVENANCE_SCHEMA,CRITIQUE_SCHEMA] as const
export type RecordSchema=typeof RECORD_SCHEMAS[number]
export interface RecordsPolicy {retainDays:number;redactOnStore:boolean;exportFormat:'json'}
export interface RecordMembers<S extends RecordSchema=RecordSchema> {schema:S;version:S extends typeof CHECKPOINT_SCHEMA ? 1|2|3|4|5|6|7 : 1;digest:string;retainUntil:string;records?:RecordMarker}
export interface RecordGuard {declaredNames?:ReadonlySet<string>;value<T>(input:T,where:'message',record?:boolean,marker?:RecordMarker):T}
export interface ExportEntry extends RecordMembers {bytes:number}
export interface ExportManifest {
 schema:typeof EXPORT_SCHEMA;version:1;digest:string;retainUntil:string;createdAt:string;packageVersion:string
 policy:RecordsPolicy;records:ExportEntry[]
}
export interface RecordsExport {manifest:ExportManifest;records:Record<string,unknown>[]}
export interface ExportWritten {version?:1;type:'export_written';records:number;bytes:number;digest:string}

export const RECORD_DEFAULTS:RecordsPolicy={retainDays:90,redactOnStore:true,exportFormat:'json'}
const DIGEST=/^sha256:[a-f0-9]{64}$/
const DAY=86_400_000

/** A small synchronous SHA-256 for record snapshots, whose existing checkpoint API is synchronous. */
export function sha256(text:string):string{
 const bytes=new TextEncoder().encode(text),bits=bytes.length*8,padded=new Uint8Array(((bytes.length+9+63)>>6)<<6)
 padded.set(bytes);padded[bytes.length]=0x80
 const view=new DataView(padded.buffer);view.setUint32(padded.length-4,bits>>>0);view.setUint32(padded.length-8,Math.floor(bits/0x1_0000_0000))
 const k=[0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2]
 const h=[0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19],w=new Uint32Array(64),rr=(x:number,n:number)=>(x>>>n)|(x<<(32-n))
 for(let offset=0;offset<padded.length;offset+=64){for(let i=0;i<16;i++)w[i]=view.getUint32(offset+i*4);for(let i=16;i<64;i++){const a=w[i-15]!,b=w[i-2]!,s0=rr(a,7)^rr(a,18)^(a>>>3),s1=rr(b,17)^rr(b,19)^(b>>>10);w[i]=(w[i-16]!+s0+w[i-7]!+s1)>>>0}let [a,b,c,d,e,f,g,z]=h;for(let i=0;i<64;i++){const s1=rr(e!,6)^rr(e!,11)^rr(e!,25),ch=(e!&f!)^(~e!&g!),t1=(z!+s1+ch+k[i]!+w[i]!)>>>0,s0=rr(a!,2)^rr(a!,13)^rr(a!,22),maj=(a!&b!)^(a!&c!)^(b!&c!),t2=(s0+maj)>>>0;z=g;g=f;f=e;e=(d!+t1)>>>0;d=c;c=b;b=a;a=(t1+t2)>>>0}for(let i=0;i<8;i++)h[i]=(h[i]!+[a,b,c,d,e,f,g,z][i]!)>>>0}
 return h.map(n=>n.toString(16).padStart(8,'0')).join('')
}

const withoutDigest=(record:object)=>Object.fromEntries(Object.entries(record).filter(([name])=>name!=='digest'))
export const recordDigest=(record:object)=>`sha256:${sha256(canonicalJSON(withoutDigest(record)))}`
export function retainUntil(policy:RecordsPolicy,now=new Date()):string{return new Date(now.getTime()+policy.retainDays*DAY).toISOString()}
export function recordsPolicy(members:Record<string,{value?:unknown}>):RecordsPolicy{
 const retainDays=members['records.retainDays']?.value??RECORD_DEFAULTS.retainDays
 const redactOnStore=members['records.redactOnStore']?.value??RECORD_DEFAULTS.redactOnStore
 const exportFormat=members['records.exportFormat']?.value??RECORD_DEFAULTS.exportFormat
 if(!Number.isSafeInteger(retainDays)||Number(retainDays)<1||Number(retainDays)>36500||typeof redactOnStore!=='boolean'||exportFormat!=='json')throw Error('Invalid records policy.')
 return {retainDays:Number(retainDays),redactOnStore,exportFormat}
}

// Only model-derived members enter the store guard. Each selected member has its own budget.
const RECORD_TEXT_PATHS=[
 'durable.dispatches.*.repeatResultJson','durable.dispatches.*.request','durable.dispatches.*.result','durable.dispatches.*.hookResult.result','durable.children.*.checkpoint','handoff.answer','handoff.continuation',
 'text','explanation','reason','plan.*.step','plan.*.detail',
 'operations.*.name','operations.*.args','approval.name','approval.tool','approval.args','approval.request',
 'memories.proposed.*.text','compaction.summaries.*.summary',
 'context.entries.*.value.@assistant.content.@text.text',
 'context.entries.*.value.@assistant.content.@call.toolName','context.entries.*.value.@assistant.content.@call.input',
 'context.entries.*.value.@assistant.@answer','context.entries.@draft.value.text','context.entries.@draft.value.unknowns',
] as const
/** The storage pass over one selected member (ADR-0018): the guard's marked call, its redactions counted in figures. Every caller that must agree with what the pass leaves in a record calls this. */
const guardRecordMember=<T>(guard:RecordGuard,value:T,figures:RecordMarker):T=>guard.value(value,'message',true,figures)
function guardRecord(record:Record<string,unknown>,guard:RecordGuard,figures:RecordMarker,cache?:RecordGuardCache):void{
 const member=<T>(value:T):T=>cache?cache.member(guard,value,figures):guardRecordMember(guard,value,figures)
 const scan=(node:unknown,path:readonly string[])=>{
  if(!node||typeof node!=='object')return
  const [key,...rest]=path
  if(key==='*'){if(Array.isArray(node))for(const item of node)scan(item,rest);return}
  if(key?.startsWith('@')&&key!=='@answer'){
   if(Array.isArray(node))for(const item of node){
    const matches=key==='@draft'?typeof item?.label==='string'&&item.label.startsWith('draft:'):key==='@assistant'?item?.role==='assistant':key==='@text'?item?.type==='text':item?.type==='tool-call'
    if(matches)scan(item,rest)
   }
   return
  }
  const object=node as Record<string,unknown>
  if(key==='@answer'){if(typeof object.content==='string')object.content=member(object.content);return}
  if(key===undefined||!Object.hasOwn(object,key))return
  if(rest.length){scan(object[key],rest);return}
  if((key==='name'||key==='tool'||key==='toolName')&&typeof object[key]==='string'&&guard.declaredNames?.has(object[key] as string))return
  object[key]=member(object[key])
 }
 for(const path of RECORD_TEXT_PATHS)scan(record,path.split('.'))
}

/*
 * #415: a run writes its checkpoint record again on every save, and the record carries the run's growing transcript, so a
 * storage pass over the whole record makes each save cost in proportion to the whole run.
 *
 * The storage pass scans each selected member on its own: the guard's marked call on that member, with a work budget of its
 * own. Members are not matched across one another. What one member's call depends on beyond its own value is the guard: its
 * mode and patterns, and the labels it has emitted, because the marked call keeps a label it emitted whole and scans one it
 * did not like any other text. The guard only ever adds to that set, and a member's own redactions add to it while the member
 * is scanned, so the set at the start of the member's call is what decides.
 *
 * RecordGuardCache holds, for one writer, what the pass left of each member already scanned. It serves that again only for a
 * member whose JSON text is identical, under the same guard (the same instance, mode and patterns) and the same records
 * policy, and only while none of the labels the member held, unemitted when it was scanned, has been emitted since. Any
 * change of guard or policy drops every entry. A refusal is never held. Only this package's OutputGuard is cached, since only
 * its state is known here, and only a member that is plain JSON, whose JSON text is all the guard reads of it.
 */
const RECORD_GUARD_LABEL=/\[redacted: [a-z][a-z0-9-]{0,63}\]|Output refused: [a-z][a-z0-9-]{0,63}\./g
// The cache is bounded: a member that does not fit is scanned on every pass, as before.
const RECORD_GUARD_CACHE_ENTRIES=1<<16, RECORD_GUARD_CACHE_CHARS=16<<20
interface RecordGuardEntry {clean?:string;figures:Record<string,number>;pending:string[];size:number}
/** The member's JSON text where the member is plain JSON (no toJSON, undefined, non-finite or negative zero number, sparse array, class instance or symbol key), so that its text is all the guard reads of it. */
function plainJSON(value:unknown):string|undefined{
 let plain=true
 try{
  const text=JSON.stringify(value,function(this:Record<string,unknown>,key:string,held:unknown){
   if(this[key]!==held||held===undefined||typeof held==='function'||typeof held==='symbol'||typeof held==='bigint'||typeof held==='number'&&(!Number.isFinite(held)||Object.is(held,-0)))plain=false
   else if(held&&typeof held==='object'){const proto=Object.getPrototypeOf(held);if((Array.isArray(held)?proto!==Array.prototype:proto!==Object.prototype&&proto!==null)||Object.getOwnPropertySymbols(held).length)plain=false}
   return held
  })
  return plain&&typeof text==='string'?text:undefined
 }catch{return undefined}
}
const guardIdentity=(guard:OutputGuard)=>JSON.stringify([guard.mode,guard['patterns'].map(p=>[p.name,p.compiled.source,p.compiled.ignoreCase])])
const policyIdentity=(policy:RecordsPolicy)=>JSON.stringify([policy.retainDays,policy.redactOnStore,policy.exportFormat])
const addFigures=(figures:RecordMarker,add:Record<string,number>)=>{for(const [name,n] of Object.entries(add))figures.redactions[name]=(Object.hasOwn(figures.redactions,name)?figures.redactions[name]!:0)+n}
export class RecordGuardCache {
 private guard?:OutputGuard
 private identity=''
 private policy=''
 private entries=new Map<string,RecordGuardEntry>()
 private held=0
 private used?:Set<string>
 /** The member JSON characters this cache's passes handed the guard to scan (#415 tests read it). */
 scanned=0
 /** Opens one pass; false, and the pass scans every member, where redaction on store is off, the guard is not this package's output guard or a pass is open. A guard or policy other than the entries' drops them all. */
 begin(guard:RecordGuard,policy:RecordsPolicy):boolean{
  if(!policy.redactOnStore||!(guard instanceof OutputGuard)||this.used)return false
  const identity=guardIdentity(guard),held=policyIdentity(policy)
  if(this.guard!==guard||this.identity!==identity||this.policy!==held){this.guard=guard;this.identity=identity;this.policy=held;this.entries=new Map();this.held=0}
  this.used=new Set()
  return true
 }
 /** Closes the pass; a complete pass drops the entries it did not use, so the cache holds no more than the latest record's members. */
 end(complete:boolean):void{
  if(complete)for(const [key,entry] of this.entries)if(!this.used!.has(key)){this.held-=entry.size;this.entries.delete(key)}
  this.used=undefined
 }
 /** The storage pass over one selected member, served from the cache where the entry for its JSON text still holds. */
 member<T>(guard:RecordGuard,value:T,figures:RecordMarker):T{
  const key=plainJSON(value),emitted=this.guard!['emittedLabels']
  if(key===undefined)return guardRecordMember(guard,value,figures)
  const entry=this.entries.get(key)
  if(entry){
   if(entry.pending.every(label=>!emitted.has(label))){
    // Redundant defence: a member whose scan emitted a label held it unemitted when it was scanned, so the label is already in the set when no pending label has been emitted since (the guard's set only grows). Kept so that the cache never leaves the guard's set short of what a full scan leaves.
    for(const name of Object.keys(entry.figures))emitted.add(`[redacted: ${name}]`)
    this.used!.add(key);addFigures(figures,entry.figures)
    return entry.clean===undefined?value:JSON.parse(entry.clean) as T
   }
   this.held-=entry.size;this.entries.delete(key)
  }
  // Read before the member's call: a label emitted during it is listed, and the next pass scans the member again.
  const found=new Set<string>(),walk=(v:unknown):void=>{
   if(typeof v==='string'){for(const match of v.matchAll(RECORD_GUARD_LABEL))found.add(match[0]);return}
   if(Array.isArray(v)){for(const item of v)walk(item);return}
   if(v&&typeof v==='object')for(const [k,item] of Object.entries(v)){walk(k);walk(item)}
  }
  walk(value)
  const pending=[...found].filter(label=>!emitted.has(label)),marker:RecordMarker={redactions:{}}
  this.scanned+=key.length
  const clean=guardRecordMember(guard,value,marker)
  addFigures(figures,marker.redactions)
  const cleanText=JSON.stringify(clean),made:RecordGuardEntry={figures:marker.redactions,pending,size:key.length+64+pending.reduce((n,label)=>n+label.length,0)}
  if(cleanText!==key){made.clean=cleanText;made.size+=cleanText.length}
  if(this.entries.size<RECORD_GUARD_CACHE_ENTRIES&&this.held+made.size<=RECORD_GUARD_CACHE_CHARS){this.entries.set(key,made);this.held+=made.size;this.used!.add(key)}
  return clean
 }
}

/**
 * What the storage pass leaves of one member's value, its figures discarded (#343): value itself where redaction on store
 * is off, there is no guard or nothing matched. The pass reads the value's JSON form, as the record holds it, so a value
 * JSON writes otherwise (a Date) is not taken for a change. A guard refusal (refuse mode, work-bound) is thrown, never value.
 */
export function recordedForm<T>(value:T,policy:RecordsPolicy|undefined,guard:RecordGuard|undefined):T{
 if(!policy?.redactOnStore||!guard)return value
 const text=JSON.stringify(value)
 if(typeof text!=='string')return value
 const clean=guardRecordMember(guard,JSON.parse(text) as T,{redactions:{}})
 return JSON.stringify(clean)===text?value:clean
}

/** Select the current graph for detached task candidates before their writer-owned schedule exists. */
function taskRecordFields(value:Record<string,unknown>):boolean{
 const configured=(step:unknown)=>!!step&&typeof step==='object'&&['dependsOn','budget','delegation'].some(key=>Object.hasOwn(step,key))
 const plan=value.plan, state=value.planState as {taskSchedule?:unknown;taskEnvelope?:unknown;taskCoordinator?:unknown;pending?:{candidate?:{plan?:unknown}};history?:{diff?:{before?:unknown;after?:unknown}[]}[]}|undefined
 return Array.isArray(plan)&&plan.some(configured)||Array.isArray(state?.pending?.candidate?.plan)&&state.pending.candidate.plan.some(configured)||state?.taskSchedule!==undefined||state?.taskEnvelope!==undefined||state?.taskCoordinator!==undefined||state?.history?.some(row=>row.diff?.some(change=>configured(change.before)||configured(change.after)))===true
}
// ADR-0033: a durable row holding a host hook's replacement is checkpoint 7, where the checkpoint carries neither a principal
// nor a kept approval text (4 to 6 name the member already). A run with no such row writes the version it wrote before; one
// whose last such row goes returns to 3.
function hookResultRecordFields(value:Record<string,unknown>):boolean {
 const dispatches=(value.durable as {dispatches?:unknown}|undefined)?.dispatches
 return Array.isArray(dispatches)&&dispatches.some(row=>!!row&&typeof row==='object'&&'hookResult'in row)
}
function nativePlanRecordFields(value:Record<string,unknown>):boolean {
 const book=value.durable as {dispatches?:{planPause?:unknown}[]}|undefined,state=value.planState as {decisions?:{nativeInvocation?:unknown}[]}|undefined
 return book?.dispatches?.some(row=>row.planPause!==undefined)===true||state?.decisions?.some(row=>row.nativeInvocation!==undefined)===true
}
export function writeRecord<S extends RecordSchema,T extends Record<string,unknown>>(schema:S,value:T,policy:RecordsPolicy,guard?:RecordGuard,now=new Date(),keepRetainUntil?:string):T&RecordMembers<S>{
 return writeCachedRecord(undefined,schema,value,policy,guard,now,keepRetainUntil)
}
/** writeRecord for a writer that saves the same record again and again (#415): the storage pass takes what cache holds of members it scanned before. */
export function writeCachedRecord<S extends RecordSchema,T extends Record<string,unknown>>(cache:RecordGuardCache|undefined,schema:S,value:T,policy:RecordsPolicy,guard?:RecordGuard,now=new Date(),keepRetainUntil?:string):T&RecordMembers<S>{
 let record={...structuredClone(value),schema,version:(schema===CHECKPOINT_SCHEMA?((value as {principal?:unknown}).principal!==undefined?((value as {approval?:{request?:unknown}}).approval?.request!==undefined?6:4):(value as {approval?:{request?:unknown}}).approval?.request!==undefined?5:hookResultRecordFields(value)?7:((value as {version?:number}).version===3||(value as {version?:number}).version===7||(value as {repeatTools?:unknown}).repeatTools!==undefined||(value as {usageBudget?:unknown;turnRoute?:unknown}).usageBudget!==undefined||(value as {turnRoute?:unknown}).turnRoute!==undefined||(value as {approval?:{runtime?:unknown}}).approval?.runtime!==undefined||taskRecordFields(value)||nativePlanRecordFields(value))?3:2):1),retainUntil:keepRetainUntil??retainUntil(policy,now)} as T&Omit<RecordMembers<S>,'digest'>
 const figures:RecordMarker={redactions:{}}
 if(policy.redactOnStore&&guard){
  const pass=cache?.begin(guard,policy)?cache:undefined
  let complete=false
  try{guardRecord(record,guard,figures,pass);complete=true}finally{pass?.end(complete)}
 }
 Object.assign(record,{records:figures})
 return {...record,digest:recordDigest(record)}
}
export function validRecord(value:unknown):value is Record<string,unknown>&RecordMembers{
 if(!value||typeof value!=='object'||Array.isArray(value))return false
 const record=value as Record<string,unknown>
 return RECORD_SCHEMAS.includes(record.schema as RecordSchema)&&(record.schema===CHECKPOINT_SCHEMA?[1,2,3,4,5,6,7].includes(Number(record.version)):record.version===1)&&typeof record.digest==='string'&&DIGEST.test(record.digest)&&record.digest===recordDigest(record)&&typeof record.retainUntil==='string'&&record.retainUntil.length<=40&&Number.isFinite(Date.parse(record.retainUntil))
}
export function validRecordHeader(value:unknown,schema:RecordSchema):value is Record<string,unknown>&RecordMembers{
 if(!value||typeof value!=='object'||Array.isArray(value))return false
 const record=value as Record<string,unknown>,until=record.retainUntil
 return record.schema===schema&&(schema===CHECKPOINT_SCHEMA?[1,2,3,4,5,6,7].includes(Number(record.version)):record.version===1)&&typeof record.digest==='string'&&DIGEST.test(record.digest)&&typeof until==='string'&&until.length<=40&&Number.isFinite(Date.parse(until))
}
export class RecordsExpired extends Error{
 constructor(){super('records expired')}
 event(){return {version:1 as const,type:'guardrail' as const,tool:'resume',action:'refused' as const,reason:'records expired' as const,detail:'records expired'} }
}
export function refuseExpired(record:{retainUntil:string},now=new Date()):void{if(Date.parse(record.retainUntil)<=now.getTime())throw new RecordsExpired()}

export function exportRecords(records:unknown[],policy:RecordsPolicy,packageVersion:string,now=new Date()):{value:RecordsExport;text:string;event:ExportWritten}{
 if(!Array.isArray(records)||records.length>10000)throw Error('The host supplied an invalid record for export.')
 for(const record of records)if(record&&typeof record==='object'&&!Array.isArray(record)&&(record as Record<string,unknown>).schema===CHECKPOINT_SCHEMA)checkRecord('checkpoint',record)
 if(!Array.isArray(records)||records.length>10000||records.some(record=>!validRecord(record)))throw Error('The host supplied an invalid record for export.')
 const copies=structuredClone(records) as (Record<string,unknown>&RecordMembers)[]
 const entries=copies.map(record=>({schema:record.schema,version:record.version,digest:record.digest,retainUntil:record.retainUntil,bytes:new TextEncoder().encode(canonicalJSON(record)).length}))
 const body={schema:EXPORT_SCHEMA as typeof EXPORT_SCHEMA,version:1 as const,retainUntil:retainUntil(policy,now),createdAt:now.toISOString(),packageVersion,policy:structuredClone(policy),records:entries}
 const manifest={...body,digest:recordDigest(body)}
 const value={manifest,records:copies},text=canonicalJSON(value),digest=`sha256:${sha256(text)}`
 return {value,text,event:{version:1,type:'export_written',records:copies.length,bytes:new TextEncoder().encode(text).length,digest}}
}
