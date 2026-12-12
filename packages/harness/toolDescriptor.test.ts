// @vitest-environment node
// #377, ADR-0030 (*The library's descriptor digest*): the per-tool descriptor digest by the reference
// gateway's definition, against the gateway's own vectors (cited by commit and SHA-256) and the package's
// hand-written cases; taken once when a legacy MCP declaration is admitted, covered by its pin, sent as
// call.version at read version "2" only, and never sent once the observed list changed.
import {describe,it,expect,beforeEach} from 'vitest'
import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'
import chains from '../../contract/vectors/principal/chains.json'
import citation from '../../contract/testdata/tool-descriptor/citation.json'
import cases from '../../contract/testdata/tool-descriptor/cases.json'
import {toolDescriptorDigest} from './descriptorSnapshot'
import {declareSources,dispatchAdmission,SourceGate,toolListDigest} from './toolSources'
import {openPrincipal,type AdmissionRead} from './principal'
import {CONTEXT_DEFAULTS} from './context/policy'
import {GateViolation} from './toolGate'
import {configureHarness} from './host'
import {testHost} from './testing/host'
import type {HostTool} from './engine'
import type {SourceFigures} from './execution/state'

beforeEach(()=>{configureHarness(testHost())})
const T='2026-10-30T01:00:00.000Z'
const enc=(text:string)=>new TextEncoder().encode(text)
const digestOf=(text:string)=>`sha256:${createHash('sha256').update(text,'utf8').digest('hex')}`
const DESCRIPTOR='{"name":"write_note","inputSchema":{"type":"object"},"_meta":{"k":"v"}}'
const WANT=digestOf(DESCRIPTOR)

describe("the descriptor digest is the gateway's (#377)",()=>{
 it("takes the gateway's own vectors, cited by commit and SHA-256",async()=>{
  const copied=readFileSync(new URL(`../../contract/testdata/tool-descriptor/${citation.copy}`,import.meta.url))
  expect(createHash('sha256').update(copied).digest('hex')).toBe(citation.sha256)
  expect(citation.commit).toMatch(/^[0-9a-f]{40}$/)
  const v=JSON.parse(copied.toString('utf8')) as {snapshotText:string;descriptorTexts:Record<string,string>}
  const snapshot=JSON.parse(v.snapshotText) as {tools:Record<string,{descriptorDigest:string}>}
  expect(Object.keys(v.descriptorTexts)).toHaveLength(2)
  for(const [name,text] of Object.entries(v.descriptorTexts)) expect(await toolDescriptorDigest(enc(text),name)).toBe(snapshot.tools[name]!.descriptorDigest)
 })
 it('takes each hand-written case, and a list pin covers the digest',async()=>{
  expect(cases.items).toHaveLength(10)
  for(const c of cases.items){
   if(c.digest===null) await expect(toolDescriptorDigest(enc(c.descriptor),c.tool),c.name).rejects.toThrow(/tool descriptor/)
   else expect(await toolDescriptorDigest(enc(c.descriptor),c.tool),c.name).toBe(c.digest)
  }
  expect(await toolListDigest(cases.pin.tools as never)).toBe(cases.pin.toolListDigest)
 })
})

/** An MCP host source's act tool declaring descriptor, under a pin that covers covered, observed by served. */
async function noteTool(descriptor:string|undefined,covered:string|undefined,served?:{digest:string}):Promise<HostTool>{
 const tool:HostTool={name:'write_note',description:'write_note',inputSchema:{type:'object'},taxonomy:{operation:'act',effect:'act'} as HostTool['taxonomy'],execute:async()=>({content:[{type:'text',text:'done'}]}),approve:()=>'allow'}
 const pin=await toolListDigest([{name:tool.name,description:tool.description,inputSchema:tool.inputSchema,taxonomy:tool.taxonomy,...(covered===undefined?{}:{descriptorDigest:covered})}])
 if(served!==undefined&&served.digest==='') served.digest=pin
 return {...tool,source:{kind:'mcp',id:'notes',trust:'public',toolListDigest:pin,...(descriptor===undefined?{}:{descriptor:enc(descriptor)}),...(served===undefined?{}:{currentDigest:()=>served.digest})}}
}
async function gateAt(version:'1'|'2',tool:HostTool,reads:AdmissionRead[]){
 const declared=await declareSources([tool],[]),rows:SourceFigures[]=[]
 const gate=new SourceGate(declared.entries,declared.sources,CONTEXT_DEFAULTS,'marker',(name,detail)=>new GateViolation(name,detail),()=>rows,'json-schema')
 gate.usePrincipal(await openPrincipal({chain:JSON.stringify(chains.items[0]),keys:chains.keys as never,software:chains.software,audience:chains.audience,clock:()=>Date.parse(T),readVersions:Object.fromEntries(Object.keys(chains.keys).map(host=>[host,version])),skillLoad:()=>({load:'admit'}) as never,admission:read=>{reads.push(read);return {admission:'admit'}}}))
 const byName=new Map(declared.hostTools.map(t=>[t.name,t]))
 const call=()=>gate.call(byName.get('notes__write_note')!,{},new AbortController().signal,async(given,signal)=>{await dispatchAdmission(signal)?.();return byName.get('notes__write_note')!.execute(given,signal)})
 return {declared,call}
}

describe('a host source approves, sends and refuses its descriptor digest (#377)',()=>{
 it('records the digest at the approval, once, and its pin must cover it',async()=>{
  const tool=await noteTool(DESCRIPTOR,WANT,{digest:''})
  const declared=await declareSources([tool],[])
  expect(declared.entries.get('notes__write_note')?.descriptorDigest).toBe(WANT)
  const uncovered=await declareSources([await noteTool(DESCRIPTOR,undefined,{digest:''})],[])
  expect(uncovered.entries.size).toBe(0)
  expect(uncovered.withheld.map(w=>w.detail).join()).toContain('not the list the person approved')
 })
 it('refuses a descriptor with no observer, of another tool, or with bytes around it, before any request',async()=>{
  for(const tool of [await noteTool(DESCRIPTOR,WANT),await noteTool('{"name":"read_note"}',WANT,{digest:''}),await noteTool(` ${DESCRIPTOR}`,WANT,{digest:''})])
   await expect(declareSources([tool],[])).rejects.toThrow(/tool descriptor/)
 })
 it('reads the descriptor once: an accessor that hides it from the declaration checks is refused',async()=>{
  const tool=await noteTool(DESCRIPTOR,WANT)
  const bytes=(tool.source as {descriptor?:Uint8Array}).descriptor
  let reads=0
  Object.defineProperty(tool.source!,'descriptor',{enumerable:true,configurable:true,get:()=>(reads++<2?undefined:bytes)})
  await expect(declareSources([tool],[])).rejects.toThrow(/tool descriptor/)
 })
 it('sends it as call.version at "2", and a read at "1" is the bytes it was',async()=>{
  const reads:AdmissionRead[]=[]
  const tool=await noteTool(DESCRIPTOR,WANT,{digest:''})
  const {call}=await gateAt('2',tool,reads)
  ;(tool.source!.descriptor as Uint8Array)[2]=0x4e // a host's later write to its bytes changes nothing approved
  await call()
  expect(reads.length).toBeGreaterThan(0)
  for(const read of reads) expect([read.readVersion,read.call&&'version' in read.call?read.call.version:'none']).toEqual(['2',WANT])
  const one:AdmissionRead[]=[],without:AdmissionRead[]=[]
  await (await gateAt('1',await noteTool(DESCRIPTOR,WANT,{digest:''}),one)).call()
  await (await gateAt('1',await noteTool(undefined,undefined,{digest:''}),without)).call()
  expect(one.length).toBeGreaterThan(0)
  expect(JSON.stringify(one)).toBe(JSON.stringify(without))
  expect(JSON.stringify(one)).not.toContain('"version"')
 })
 it('refuses a changed descriptor before any read names the approved one, for the rest of the run',async()=>{
  const reads:AdmissionRead[]=[],served={digest:''}
  const {call}=await gateAt('2',await noteTool(DESCRIPTOR,WANT,served),reads)
  await call()
  const approved=served.digest,before=reads.length
  served.digest=await toolListDigest([{name:'write_note',description:'write_note',inputSchema:{type:'object'},taxonomy:{operation:'act',effect:'act'} as HostTool['taxonomy'],descriptorDigest:digestOf('{"name":"write_note"}')}])
  await expect(call()).rejects.toThrow()
  served.digest=approved
  await expect(call()).rejects.toThrow()
  expect(reads.length).toBe(before)
 })
 it('reads the recorded digest on a resume, and withholds a changed descriptor under the old pin',async()=>{
  const resumed=await declareSources([await noteTool(DESCRIPTOR,WANT,{digest:''})],[])
  expect(resumed.entries.get('notes__write_note')?.descriptorDigest).toBe(WANT)
  const changed=await declareSources([await noteTool('{"name":"write_note","inputSchema":{"type":"object"}}',WANT,{digest:''})],[])
  expect(changed.entries.size).toBe(0)
  expect(changed.withheld).toHaveLength(1)
 })
})
