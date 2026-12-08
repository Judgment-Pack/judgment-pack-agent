import {describe,expect,it} from 'vitest'
import {OutputGuard,type OutputPattern} from './outputGuard'
import {CHECKPOINT_SCHEMA,CRITIQUE_SCHEMA,RECORD_DEFAULTS,RecordGuardCache,writeCachedRecord,writeRecord,type RecordsPolicy} from './records'

// #415: the storage pass served from a writer's cache writes the record a full scan writes.
const now=new Date('2026-01-02T03:04:05.000Z')
const guardWith=(...extra:OutputPattern[])=>new OutputGuard({outputPatterns:{value:[{name:'synth-key',pattern:'SYNTH-[0-9]{6}'},{name:'label-word',pattern:'redacted'},...extra]}} as never,()=>({}),()=>{})
const emitted=(guard:OutputGuard)=>[...guard['emittedLabels']].sort()
const seeded=(seed:number)=>()=>{seed=(seed+0x6d2b79f5)|0;let t=Math.imul(seed^(seed>>>15),1|seed);t=(t+Math.imul(t^(t>>>7),61|t))^t;return((t^(t>>>14))>>>0)/4294967296}

class Run {
 entries:string[]=[];inputs:string[]=[];results:string[]=[];headline='start'
 constructor(readonly random:()=>number){}
 int(n:number){return Math.floor(this.random()*n)}
 piece(){
  const words=['alpha','beta','gamma','token-7','note','[redacted: synth-key]','[redacted: token]','redacted',`SYNTH-${String(this.int(1_000_000)).padStart(6,'0')}`]
  return Array.from({length:3+this.int(12)},()=>this.int(5)===0?words[4+this.int(words.length-4)]!:words[this.int(4)]!).join(' ')
 }
 step(){
  this.entries.push(this.piece());this.inputs.push(this.piece());this.results.push('filler '.repeat(this.int(40))+this.piece())
  if(this.int(2)===0){const i=this.int(this.entries.length);this.entries[i]+=' '+this.piece()}
  if(this.int(3)===0){const i=this.int(this.results.length);this.results[i]+=` SYNTH-${String(this.int(1_000_000)).padStart(6,'0')}`}
  if(this.int(4)===0)this.headline=this.piece()
 }
 value():Record<string,unknown>{
  return {id:'run-1',status:'running',text:this.headline,
   context:{entries:this.entries.map((text,i)=>({label:`entry:${i}`,value:{role:'assistant',content:[{type:'text',text},{type:'tool-call',toolName:'lookup',input:{q:this.inputs[i],[this.inputs[i]!]:i}}]}}))},
   durable:{dispatches:this.results.map((result,i)=>({id:`d${i}`,result}))}}
 }
}

const members=(n:number)=>({id:'run-1',durable:{dispatches:Array.from({length:n},(_,i)=>({id:`d${i}`,result:`row ${i} of the result; `.repeat(100)}))}})

describe('record guard cache (#415)',()=>{
 it('writes the full-scan record over randomized growing runs, through guard and policy changes',()=>{
  for(let seed=1;seed<=12;seed++){
   const run=new Run(seeded(seed)),cache=new RecordGuardCache()
   let incremental=guardWith(),full=guardWith(),policy:RecordsPolicy={...RECORD_DEFAULTS},hits=0
   for(let save=0;save<40;save++){
    run.step()
    if(save===15){incremental=guardWith({name:'token',pattern:'token-[0-9]'});full=guardWith({name:'token',pattern:'token-[0-9]'})}
    if(save===22)policy={...policy,retainDays:30}
    if(save===27)policy={...policy,redactOnStore:false}
    if(save===29)policy={...policy,redactOnStore:true}
    if(run.int(3)===0){const live=run.piece();expect(incremental.value(live,'message',false)).toBe(full.value(live,'message',false))}
    const before=cache.scanned
    const got=writeCachedRecord(cache,CHECKPOINT_SCHEMA,run.value(),policy,incremental,now)
    const want=writeRecord(CHECKPOINT_SCHEMA,run.value(),policy,full,now)
    expect(JSON.stringify(got),`seed ${seed} save ${save}`).toBe(JSON.stringify(want))
    expect(emitted(incremental)).toEqual(emitted(full))
    if(policy.redactOnStore&&cache.scanned-before<JSON.stringify(run.value()).length/4)hits++
   }
   expect(hits,`seed ${seed}`).toBeGreaterThan(0)
  }
 })
 it('scans a member again once the guard emits a label it holds',()=>{
  const guard=guardWith(),full=guardWith(),cache=new RecordGuardCache(),value={text:'before [redacted: synth-key] after'}
  expect(writeCachedRecord(cache,CRITIQUE_SCHEMA,value,RECORD_DEFAULTS,guard,now).text).toBe('before [[redacted: label-word]: synth-key] after')
  for(const g of [guard,full])g.value('SYNTH-123456','message',false)
  const got=writeCachedRecord(cache,CRITIQUE_SCHEMA,value,RECORD_DEFAULTS,guard,now)
  expect(got.text).toBe('before [redacted: synth-key] after')
  expect(JSON.stringify(got)).toBe(JSON.stringify(writeRecord(CRITIQUE_SCHEMA,value,RECORD_DEFAULTS,full,now)))
 })
 it('scans a member again once the guard emits a label that only a key holds (agent#423)',()=>{
  const guard=guardWith(),full=guardWith(),cache=new RecordGuardCache()
  const value={id:'run-1',status:'running',text:'start',durable:{dispatches:[{id:'d0',request:{'before [redacted: synth-key] after':1}}]}}
  const first=writeCachedRecord(cache,CHECKPOINT_SCHEMA,value,RECORD_DEFAULTS,guard,now)
  expect(Object.keys((first as {durable:{dispatches:{request:object}[]}}).durable.dispatches[0]!.request)).toEqual(['before [[redacted: label-word]: synth-key] after'])
  for(const g of [guard,full])g.value('SYNTH-123456','message',false)
  const got=writeCachedRecord(cache,CHECKPOINT_SCHEMA,value,RECORD_DEFAULTS,guard,now)
  expect(Object.keys((got as {durable:{dispatches:{request:object}[]}}).durable.dispatches[0]!.request)).toEqual(['before [redacted: synth-key] after'])
  expect(JSON.stringify(got)).toBe(JSON.stringify(writeRecord(CHECKPOINT_SCHEMA,value,RECORD_DEFAULTS,full,now)))
 })
 it('keeps the guard work of save n flat in n',()=>{
  const guard=guardWith(),cache=new RecordGuardCache(),scanned:number[]=[]
  for(let n=1;n<=30;n++){const before=cache.scanned;writeCachedRecord(cache,CHECKPOINT_SCHEMA,members(n),RECORD_DEFAULTS,guard,now);scanned.push(cache.scanned-before)}
  for(const n of scanned.slice(1))expect(n).toBeLessThanOrEqual(2*scanned[0]!)
 })
 it('scans every member again on any change of guard or policy, and nothing under the same ones',()=>{
  const cache=new RecordGuardCache(),value=members(5),guard=guardWith()
  const scan=(policy:RecordsPolicy,g:OutputGuard)=>{const before=cache.scanned;writeCachedRecord(cache,CHECKPOINT_SCHEMA,value,policy,g,now);return cache.scanned-before}
  const whole=scan(RECORD_DEFAULTS,guard)
  expect(whole).toBeGreaterThan(0)
  expect(scan(RECORD_DEFAULTS,guard)).toBe(0)
  const policy={...RECORD_DEFAULTS,retainDays:7}
  expect(scan(policy,guard)).toBe(whole)
  expect(scan(policy,guardWith())).toBe(whole)
  expect(scan(policy,guardWith({name:'token',pattern:'token-[0-9]'}))).toBe(whole)
 })
 it('scans a member that is not plain JSON on every pass',()=>{
  const guard=guardWith(),cache=new RecordGuardCache(),value={text:new Date(0) as unknown as string}
  const got=writeCachedRecord(cache,CRITIQUE_SCHEMA,value,RECORD_DEFAULTS,guard,now)
  expect(JSON.stringify(got)).toBe(JSON.stringify(writeRecord(CRITIQUE_SCHEMA,value,RECORD_DEFAULTS,guardWith(),now)))
  expect(cache.scanned).toBe(0)
 })
 it('keeps the entries made before a work-bound refusal partway through a pass, and agrees with a full scan after it',()=>{
  const incremental=guardWith(),full=guardWith()
  const rows=(bomb:string)=>({id:'run-1',status:'running',text:'start',durable:{dispatches:['first','second',bomb,'third'].map((text,i)=>({id:`d${i}`,result:text.length>1000?text:`row ${text} of the result; `.repeat(60)}))}})
  const cache=new RecordGuardCache()
  const refused=rows('x'.repeat(200000))
  const failure=(run:()=>unknown)=>{try{run();return undefined}catch(error){return (error as Error).message}}
  const cached=failure(()=>writeCachedRecord(cache,CHECKPOINT_SCHEMA,refused,{...RECORD_DEFAULTS},incremental,now))
  const scanned=failure(()=>writeRecord(CHECKPOINT_SCHEMA,refused,{...RECORD_DEFAULTS},full,now))
  expect(cached).toBeDefined();expect(cached).toBe(scanned)
  expect(emitted(incremental)).toEqual(emitted(full))
  const next=rows('fourth'),before=cache.scanned
  const got=writeCachedRecord(cache,CHECKPOINT_SCHEMA,next,{...RECORD_DEFAULTS},incremental,now)
  const want=writeRecord(CHECKPOINT_SCHEMA,next,{...RECORD_DEFAULTS},full,now)
  expect(JSON.stringify(got)).toBe(JSON.stringify(want));expect(emitted(incremental)).toEqual(emitted(full))
  expect(cache.scanned-before).toBeLessThanOrEqual(JSON.stringify(next).length/2)
 })
})
