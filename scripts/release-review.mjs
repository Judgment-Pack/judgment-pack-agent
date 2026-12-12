#!/usr/bin/env node
// The release-review step (#169): replay the fixed corpus slice on a release candidate, compare its final
// answers with the previous release's recorded outcomes, and report. Built on release-quality.mjs's bounded
// transport and replay; the provider seam is the one that replay already has (a function from request to
// response), so tests pass a scripted model and a live run passes the bounded transport.
import {readFileSync,existsSync,closeSync,openSync,writeFileSync} from 'node:fs'
import {resolve} from 'node:path'
import {digest,transport,replayRelease,loadSlice,inspectRelease} from './release-quality.mjs'

const fail=message=>{throw Error(message)}
const integer=(n,min=0)=>Number.isSafeInteger(n)&&n>=min
const read=path=>JSON.parse(readFileSync(path,'utf8'))
const same=(a,b)=>JSON.stringify(a)===JSON.stringify(b)
const object=v=>v!==null&&typeof v==='object'&&!Array.isArray(v)
const closed=(value,members,where)=>{if(!object(value)||!same(Object.keys(value).sort(),[...members].sort()))fail(`${where} must have exactly the members ${members.join(', ')}`)}
const text=v=>typeof v==='string'&&v.trim()!==''
const hex=(v,n)=>typeof v==='string'&&new RegExp(`^[0-9a-f]{${n}}$`).test(v)
const commit=v=>typeof v==='string'&&/^[0-9a-f]{40}([0-9a-f]{24})?$/.test(v)
export const EFFORTS=['off','low','medium','high','ultra']
export const BASELINE_KIND='release-review-baseline'
export const REPORT_KIND='release-review-report'
// One side's calls at the bounds below: 4 calls per case, two cases, each reserving its input and output allowance.
export const CEILING_TOKENS=2*4*(32768+512)

export function validateReviewConfig(c){
 if(c?.kind!=='release-review-config'||c.authorized!==true)fail('explicit concrete live configuration authorization required')
 if(!text(c.model)||c.model.includes('SET_'))fail('the replay model must be stated explicitly')
 if(!EFFORTS.includes(c.effort))fail(`the replay effort must be stated explicitly, one of ${EFFORTS.join(', ')}`)
 if(!integer(c.maxTotalTokens,1)||!integer(c.maxCallsPerCase,1)||!integer(c.maxInputTokens,1)||!integer(c.maxOutputTokens,1))fail('the replay budget must be stated explicitly: positive integers for maxTotalTokens, maxCallsPerCase, maxInputTokens and maxOutputTokens')
 if(c.maxTotalTokens>CEILING_TOKENS||c.maxCallsPerCase>4||c.maxInputTokens>32768||c.maxOutputTokens>512)fail('fixed replay ceiling exceeded')
 if(typeof c.changeThreshold!=='number'||!Number.isFinite(c.changeThreshold)||c.changeThreshold<0||c.changeThreshold>1)fail('the change threshold must be stated, a number from 0 to 1')
 if(!text(c.credentialEnv)||!/^[A-Z][A-Z0-9_]*$/.test(c.credentialEnv))fail('invalid credential environment name')
 let url;try{url=new URL(c.endpoint)}catch{fail('explicit HTTPS chat completions endpoint required')}
 if(url.protocol!=='https:'||url.username||url.password||url.search||url.hash||!url.pathname.endsWith('/chat/completions'))fail('explicit HTTPS chat completions endpoint required')
 if(!integer(c.timeoutMs,1)||!integer(c.maxResponseBytes,1)||c.timeoutMs>120000||c.maxResponseBytes>1048576)fail('bounded replay limits required')
 if(!/^v\d+\.\d+\.\d+$/.test(c.priorRef)||!commit(c.priorCommit)||!commit(c.candidateCommit)||c.priorCommit===c.candidateCommit||!hex(c.sliceSha256,64)||!hex(c.priorArtifactSha256,64))fail('exact identities of a distinct previous release and candidate, the previous release\'s built artifact digest, and the slice digest, required')
 return c
}
/** The maintainer's threshold may come from a flag; the flag wins over the file. */
export const withThreshold=(c,flag)=>flag===undefined?c:{...c,changeThreshold:flag.trim()===''?NaN:Number(flag)}
/** The transport's second ceiling counts one unit per token, so it never disagrees with the token budget; no money figure exists. */
export const meterConfig=c=>({...c,inputNanoUsdPerToken:1,cachedInputNanoUsdPerToken:1,outputNanoUsdPerToken:1,maxNanoUsd:c.maxTotalTokens})
/** The provider seam: the bounded transport, with a provider's missing usage kept as absent. Tests give it a scripted `fetchImpl`. */
export const reviewTransport=(c,key,options={})=>transport(meterConfig(c),key,{...options,absentUsage:true})

const usageRow=u=>u.absent===true?{absent:true}:{input:u.input,output:u.output,cached:u.cached}
function usageProblem(u){
 if(object(u)&&u.absent===true){closed(u,['absent'],'usage row');return}
 closed(u,['input','output','cached'],'usage row')
 if(!integer(u.input,1)||!integer(u.output,1)||!integer(u.cached)||u.cached>u.input)fail('invalid usage row')
}
const answersProblem=a=>{if(!Array.isArray(a)||!a.length||a.some(x=>!text(x)))fail('partial answer evidence')}
/** The same JSON with every object's members in sorted order, so a digest does not depend on how a file was written out. */
const canonical=v=>Array.isArray(v)?v.map(canonical):object(v)?Object.fromEntries(Object.keys(v).sort().map(k=>[k,canonical(v[k])])):v
/** The digest a baseline records over everything it says but the digest itself: its slice, replay, source and outcomes. */
export const baselineDigest=b=>digest(canonical({slice:b.slice,replay:b.replay,source:b.source,outcomes:b.outcomes}))
const sourceProblem=s=>{closed(s,['commit','version','artifactSha256'],'source');if(!commit(s.commit)||!/^\d+\.\d+\.\d+$/.test(s.version)||!hex(s.artifactSha256,64))fail('source and build identity required')}

export function validateBaseline(b){
 closed(b,['kind','version','slice','replay','source','outcomes','bodySha256'],'baseline')
 if(b.kind!==BASELINE_KIND||b.version!==1)fail('not a release-review baseline of version 1')
 closed(b.slice,['sha256','cases'],'baseline slice')
 if(!hex(b.slice.sha256,64)||!Array.isArray(b.slice.cases)||!b.slice.cases.length||b.slice.cases.some(id=>!text(id)))fail('baseline slice identity required')
 closed(b.replay,['model','effort'],'baseline replay')
 if(!text(b.replay.model)||!EFFORTS.includes(b.replay.effort))fail('baseline replay model and effort required')
 sourceProblem(b.source)
 if(!Array.isArray(b.outcomes)||!same(b.outcomes.map(o=>o?.id),b.slice.cases))fail('baseline outcomes differ from its slice')
 for(const o of b.outcomes){closed(o,['id','answers','usage'],'baseline outcome');answersProblem(o.answers);if(!Array.isArray(o.usage)||!o.usage.length)fail('baseline usage rows required');o.usage.forEach(usageProblem)}
 if(!hex(b.bodySha256,64)||b.bodySha256!==baselineDigest(b))fail('baseline digest differs from its outcomes')
 return b
}
/**
 * The baseline must be this release's previous release, on this slice, under this model and effort; otherwise nothing is spent.
 * The previous release is named three ways, and all three must be the one release: its commit, its tag (the package version
 * the baseline records) and the digest of its built artifact, which the maintainer states in the configuration.
 */
export function checkBaseline(c,slice,sliceSha256,b,candidate){
 validateBaseline(b)
 if(b.slice.sha256!==sliceSha256||!same(b.slice.cases,slice.cases.map(row=>row.id)))fail('baseline records another corpus slice')
 if(b.replay.model!==c.model||b.replay.effort!==c.effort)fail('baseline was recorded under another model or effort')
 if(b.source.commit!==c.priorCommit||b.source.commit===candidate.commit)fail('baseline is not the previous release')
 if(`v${b.source.version}`!==c.priorRef)fail('baseline is not the previous release')
 if(b.source.artifactSha256!==c.priorArtifactSha256)fail('baseline records another build of the previous release')
 return b
}
export function makeBaseline(c,slice,sliceSha256,source,cases){
 const body={slice:{sha256:sliceSha256,cases:slice.cases.map(row=>row.id)},replay:{model:c.model,effort:c.effort},source,outcomes:cases.map(({id,answers,usage})=>({id,answers,usage}))}
 return {kind:BASELINE_KIND,version:1,...body,bodySha256:baselineDigest(body)}
}
/** One side's replay: the answers, and the provider's own usage per call (absent where the provider sent none). */
export async function replaySide(root,c,slice,wire,key){
 const cases=await replayRelease(root,meterConfig(c),slice,wire,key)
 return cases.map(({id,answers,usage})=>({id,answers,usage:usage.map(usageRow)}))
}

function usageOf(rows){
 const calls=rows.flatMap(row=>row.candidate.usage),reported=calls.filter(u=>!u.absent)
 const sum=k=>reported.length?reported.reduce((n,u)=>n+u[k],0):null
 return {calls:calls.length,absentCalls:calls.length-reported.length,input:sum('input'),output:sum('output'),cached:sum('cached'),total:reported.length?reported.reduce((n,u)=>n+u.input+u.output,0):null,complete:calls.length>0&&reported.length===calls.length}
}
function assemble(c,provenance,slice,identities,rows){
 const changedRows=rows.filter(row=>row.changed),share=changedRows.length/rows.length
 const status=share>c.changeThreshold?'decision-required':'within-threshold'
 return {kind:REPORT_KIND,version:1,provenance,configSha256:digest(c),
  replay:{model:c.model,effort:c.effort,budget:{maxTotalTokens:c.maxTotalTokens,maxCallsPerCase:c.maxCallsPerCase,maxInputTokens:c.maxInputTokens,maxOutputTokens:c.maxOutputTokens}},
  threshold:c.changeThreshold,slice,identities,rows,changed:changedRows.length,share,changedIds:changedRows.map(row=>row.id),usage:usageOf(rows),status,
  forDecision:status==='decision-required'?changedRows.map(row=>({id:row.id,baseline:row.baseline.answers,candidate:row.candidate.answers})):[]}
}
export function reviewReport(c,provenance,baseline,candidate){
 const rows=baseline.outcomes.map((was,i)=>{
  const now=candidate.outcomes[i]
  if(now?.id!==was.id)fail('case identity differs')
  return {id:was.id,changed:!same(was.answers,now.answers),baseline:{answers:was.answers},candidate:{answers:now.answers,usage:now.usage}}
 })
 return assemble(c,provenance,{sha256:baseline.slice.sha256,cases:baseline.slice.cases},{baseline:baseline.source,candidate:candidate.source},rows)
}
/** Only a live report whose derived members still follow from its rows and the exact configuration is accepted. */
export function validateReviewReport(c,r){
 validateReviewConfig(c)
 if(r?.kind!==REPORT_KIND||r.provenance!=='live'||r.configSha256!==digest(c))fail('live evidence with exact configuration required')
 sourceProblem(r.identities?.baseline);sourceProblem(r.identities?.candidate)
 if(r.identities.baseline.commit!==c.priorCommit||r.identities.candidate.commit!==c.candidateCommit||r.identities.baseline.artifactSha256!==c.priorArtifactSha256)fail('report release identities differ')
 if(!Array.isArray(r.rows)||!r.rows.length)fail('partial comparison')
 if(r.slice?.sha256!==c.sliceSha256||!same(r.slice.cases,r.rows.map(row=>row.id)))fail('report records another corpus slice')
 for(const row of r.rows){
  answersProblem(row.baseline?.answers);answersProblem(row.candidate?.answers)
  if(!Array.isArray(row.candidate.usage)||!row.candidate.usage.length||row.candidate.usage.length>c.maxCallsPerCase)fail('partial usage evidence')
  row.candidate.usage.forEach(usageProblem)
 }
 if((usageOf(r.rows).total??0)>c.maxTotalTokens)fail('report exceeds the stated budget')
 if(!same(r,assemble(c,'live',r.slice,r.identities,r.rows)))fail('report members differ from its rows')
 return r
}

/** The whole comparison. Config, baseline and scope are refused before the first provider call. */
export async function review({c,root,slice,sliceSha256,baseline,source,wire,key,provenance='live'}){
 validateReviewConfig(c)
 checkBaseline(c,slice,sliceSha256,baseline,source)
 const cases=await replaySide(root,c,slice,wire,key)
 if(wire.summary().uncertain)fail('incomplete provider usage')
 const next=makeBaseline(c,slice,sliceSha256,source,cases)
 const report=reviewReport(c,provenance,baseline,next)
 return {report,next,code:report.status==='decision-required'?2:0}
}
/** Replay a checkout and keep its outcomes as a baseline for a later release's review. */
export async function record({c,root,slice,sliceSha256,source,wire,key}){
 validateReviewConfig(c)
 // The checkout recorded is the previous release the configuration names, down to its built artifact.
 if(source.commit!==c.priorCommit||`v${source.version}`!==c.priorRef||source.artifactSha256!==c.priorArtifactSha256)fail('the checkout is not the previous release the configuration names')
 const cases=await replaySide(root,c,slice,wire,key)
 if(wire.summary().uncertain)fail('incomplete provider usage')
 return makeBaseline(c,slice,sliceSha256,source,cases)
}

const json=value=>JSON.stringify(value,null,2)+'\n'
function parseArgs(args){
 const positional=[],flags={}
 for(let i=0;i<args.length;i++){
  if(args[i]==='--threshold'){if(args[i+1]===undefined)fail('--threshold needs a value');flags.threshold=args[++i]}
  else if(args[i].startsWith('--'))fail(`unknown flag ${args[i]}`)
  else positional.push(args[i])
 }
 return {positional,flags}
}
// What an incomplete run is known to have used: no money figure, and no token total where no call reported one.
const progress=wire=>{const s=wire.summary();return {calls:s.calls,absentCalls:s.absentCalls,uncertain:s.uncertain,reportedTokens:wire.rows.some(row=>!row.absent)?s.totalTokens:null}}
const summary=r=>`release review: ${r.status}; ${r.changed}/${r.rows.length} changed; ${r.usage.total===null?'usage absent':`${r.usage.total} tokens reported`}${r.usage.absentCalls?` (${r.usage.absentCalls} calls without usage)`:''}`
/** `inspect` and `fetchImpl` are the two seams a test replaces: the checkout's identity and the provider's answers. */
export async function main(args,{inspect=inspectRelease,fetchImpl,env=process.env}={}){
 const {positional,flags}=parseArgs(args),[command,configPath,...rest]=positional
 if(command==='validate'){
  if(rest.length!==1)fail('usage: validate CONFIG REPORT')
  const c=validateReviewConfig(withThreshold(read(configPath),flags.threshold)),r=validateReviewReport(c,read(rest[0]))
  console.log(summary(r));return r.status==='decision-required'?2:0
 }
 if(command!=='run'&&command!=='record')fail('usage: run|record|validate')
 if(rest.length!==(command==='run'?5:3))fail(command==='run'?'usage: run CONFIG SLICE CANDIDATE_CHECKOUT BASELINE REPORT NEXT_BASELINE':'usage: record CONFIG SLICE CHECKOUT OUT')
 const c=validateReviewConfig(withThreshold(read(configPath),flags.threshold))
 const [slicePath,root,...files]=rest.map(p=>resolve(p))
 const outputs=command==='run'?files.slice(1):files
 if(command==='run'&&outputs[0]===outputs[1])fail('REPORT and NEXT_BASELINE must be different paths')
 const source=command==='run'?inspect(root,c.candidateCommit):inspect(root,c.priorCommit,c.priorRef)
 const slice=loadSlice(root,slicePath,c.sliceSha256),sliceSha256=c.sliceSha256
 if(outputs.some(existsSync))fail('output paths must be new')
 // A baseline that is not the previous release on this slice is refused before the credential is read, a file is made or a token is spent; review() checks it again.
 const baseline=command==='run'?read(files[0]):undefined
 if(baseline!==undefined)checkBaseline(c,slice,sliceSha256,baseline,source)
 const key=env[c.credentialEnv]
 if(!key||key.length<8)fail('configured provider credential is absent')
 const wire=reviewTransport(c,key,fetchImpl===undefined?{}:{fetchImpl})
 if(command==='record'){
  const recorded=validateBaseline(await record({c,root,slice,sliceSha256,source,wire,key}))
  writeFileSync(files[0],json(recorded),{flag:'wx',mode:0o600})
  console.log(`release review: recorded ${recorded.outcomes.length} outcomes of ${source.version}`);return 0
 }
 const [reportPath,nextPath]=outputs
 closeSync(openSync(reportPath,'wx',0o600))
 const marker=(status,more={})=>json({kind:'release-review-incomplete',provenance:'live',configSha256:digest(c),status,...more})
 writeFileSync(reportPath,marker('started'))
 // From the first send on, any failure leaves the incomplete report with the usage already spent, never the bare `started` marker.
 try{
  const result=await review({c,root,slice,sliceSha256,baseline,source,wire,key})
  if(!same(source,inspect(root,c.candidateCommit)))fail('release changed during replay')
  validateReviewReport(c,result.report)
  writeFileSync(reportPath,json(result.report))
  writeFileSync(nextPath,json(validateBaseline(result.next)),{flag:'wx',mode:0o600})
  console.log(summary(result.report));return result.code
 }catch{
  // A report written before a later write failed is replaced too: a report without the next baseline is no evidence.
  try{writeFileSync(reportPath,marker('incomplete',{usage:wire.rows.map(usageRow),progress:progress(wire)}))}catch{}
  fail('live replay incomplete; retained known usage; no release evidence accepted')
 }
}
if(process.argv[1]&&resolve(process.argv[1])===resolve(new URL(import.meta.url).pathname))main(process.argv.slice(2)).then(code=>{process.exitCode=code}).catch(()=>{console.error('release review refused: invalid configuration, scope, baseline, budget, provider or evidence; no raw provider details emitted');process.exitCode=1})
