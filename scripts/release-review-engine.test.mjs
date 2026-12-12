// Uses the built real engine with hand-authored, scripted provider answers. No network, no credential, no spend.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync,writeFileSync,mkdtempSync,rmSync,existsSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {digest,loadSlice} from './release-quality.mjs'
import {review,record,reviewTransport,validateBaseline,validateReviewReport,main} from './release-review.mjs'

const root=new URL('..',import.meta.url).pathname
const slicePath=new URL('../quality/release-slice.json',import.meta.url)
const sliceSha256=digest(readFileSync(slicePath))
const key='offline-fixture-key'
const config=(over={})=>({kind:'release-review-config',authorized:true,model:'offline-test-model',effort:'low',credentialEnv:'QUALITY_TEST_KEY',endpoint:'https://example.invalid/v1/chat/completions',priorRef:'v0.18.0',priorCommit:'a'.repeat(40),candidateCommit:'b'.repeat(40),sliceSha256,maxCallsPerCase:4,maxInputTokens:32768,maxOutputTokens:512,maxTotalTokens:266240,timeoutMs:1000,maxResponseBytes:10000,changeThreshold:0.5,...over})
const priorSource={commit:'a'.repeat(40),version:'0.18.0',artifactSha256:'d'.repeat(64)},candidateSource={commit:'b'.repeat(40),version:'0.19.0',artifactSha256:'e'.repeat(64)}
const slice=()=>loadSlice(root,slicePath,sliceSha256)
// Three provider calls make the slice: one answer for the first case, a tool call and an answer for the second.
const turns=(policy='Public policy explanation.',schema='The recorded schema is recorded.')=>[{say:policy},{tool:'get_schema'},{say:schema}]
function scriptedFetch(c,script,{usage={prompt_tokens:12,completion_tokens:4,total_tokens:16},bodies=[]}={}){
 let at=0
 const fetchImpl=async(_url,init)=>{
  const turn=script[at++];assert(turn,'unexpected extra provider call');bodies.push(JSON.parse(init.body))
  const message=turn.tool?{role:'assistant',content:null,tool_calls:[{id:`fixture_${at}`,type:'function',function:{name:turn.tool,arguments:'{}'}}]}:{role:'assistant',content:turn.say}
  return new Response(JSON.stringify({id:`offline_${at}`,object:'chat.completion',created:0,model:c.model,choices:[{index:0,message,finish_reason:turn.tool?'tool_calls':'stop'}],...(usage===null?{}:{usage})}),{headers:{'content-type':'application/json'}})
 }
 return {fetchImpl,sent:()=>at}
}
function scripted(c,script,options){
 const {fetchImpl,sent}=scriptedFetch(c,script,options)
 return {wire:reviewTransport(c,key,{provenance:'offline-test',fetchImpl}),sent}
}
const recorded=async(c,script,options)=>{const {wire}=scripted(c,script,options);return record({c,root,slice:slice(),sliceSha256,source:priorSource,wire,key})}
const reviewed=async(c,baseline,script,options)=>{const {wire,sent}=scripted(c,script,options);const result=await review({c,root,slice:slice(),sliceSha256,baseline,source:candidateSource,wire,key,provenance:'offline-test'});return {...result,sent:sent()}}

test('unchanged answers on the built engine stay below the threshold, with the provider usage as reported and the stated effort on the wire',async()=>{
 const c=config(),bodies=[]
 const baseline=validateBaseline(await recorded(c,turns()))
 assert.deepEqual(baseline.outcomes.map(o=>o.id),['model-policy-refusal','model-recorded-tool-result'])
 assert.deepEqual(baseline.outcomes[1].usage,[{input:12,output:4,cached:0},{input:12,output:4,cached:0}])
 const {report,code,sent}=await reviewed(c,baseline,turns(),{bodies})
 assert.equal(sent,3);assert.equal(code,0);assert.equal(report.status,'within-threshold');assert.equal(report.changed,0);assert.deepEqual(report.forDecision,[])
 assert.deepEqual(report.usage,{calls:3,absentCalls:0,input:36,output:12,cached:0,total:48,complete:true})
 assert.deepEqual(report.replay,{model:'offline-test-model',effort:'low',budget:{maxTotalTokens:266240,maxCallsPerCase:4,maxInputTokens:32768,maxOutputTokens:512}})
 assert.deepEqual(report.identities,{baseline:priorSource,candidate:candidateSource})
 assert.equal(bodies.length,3);assert.ok(bodies.every(b=>b.model==='offline-test-model'&&b.max_completion_tokens===512&&b.stream===false))
 assert.ok(bodies.every(b=>b.reasoning_effort!==undefined),'the stated effort reaches the request')
 // An engine run on another stated effort puts another value on the wire.
 const high=[];await reviewed(config({effort:'high'}),await recorded(config({effort:'high'}),turns()),turns(),{bodies:high})
 assert.notEqual(high[0].reasoning_effort,bodies[0].reasoning_effort)
})
test('a changed answer over the threshold is listed for a decision and the step exits non-zero',async()=>{
 const c=config({changeThreshold:0.25}),baseline=await recorded(c,turns())
 const {report,code}=await reviewed(c,baseline,turns('Public policy explanation.','The recorded schema was changed.'))
 assert.equal(code,2);assert.equal(report.status,'decision-required');assert.deepEqual(report.changedIds,['model-recorded-tool-result']);assert.equal(report.share,0.5)
 assert.deepEqual(report.forDecision,[{id:'model-recorded-tool-result',baseline:['The recorded schema is recorded.'],candidate:['The recorded schema was changed.']}])
 // The same change at a threshold it does not exceed exits zero and lists nothing for decision.
 const loose=config({changeThreshold:0.5}),again=await reviewed(loose,await recorded(loose,turns()),turns('Public policy explanation.','The recorded schema was changed.'))
 assert.equal(again.code,0);assert.equal(again.report.status,'within-threshold');assert.deepEqual(again.report.forDecision,[]);assert.deepEqual(again.report.changedIds,['model-recorded-tool-result'])
})
test('a provider that reports no usage gives absent usage in the report, not zero',async()=>{
 const c=config(),baseline=await recorded(c,turns(),{usage:null})
 assert.deepEqual(baseline.outcomes[0].usage,[{absent:true}])
 const {report,code}=await reviewed(c,baseline,turns(),{usage:null})
 assert.equal(code,0);assert.deepEqual(report.usage,{calls:3,absentCalls:3,input:null,output:null,cached:null,total:null,complete:false})
 assert.deepEqual(report.rows.flatMap(row=>row.candidate.usage),[{absent:true},{absent:true},{absent:true}])
})
test('a missing model, effort or budget refuses the replay before the provider is called',async()=>{
 const base=await recorded(config(),turns())
 for(const name of ['model','effort','maxTotalTokens','maxInputTokens','changeThreshold']){
  const c=config();delete c[name]
  const {wire,sent}=scripted(c,turns())
  await assert.rejects(review({c,root,slice:slice(),sliceSha256,baseline:base,source:candidateSource,wire,key,provenance:'offline-test'}),/must be stated/,name)
  assert.equal(sent(),0,name)
 }
})
test('a baseline from another slice, model or release is refused before the provider is called',async()=>{
 const c=config(),good=await recorded(c,turns())
 const otherSlice=structuredClone(good);otherSlice.slice.sha256='9'.repeat(64)
 const otherCases=structuredClone(good);otherCases.slice.cases=['model-recorded-tool-result','model-policy-refusal'];otherCases.outcomes.reverse()
 const otherModel=structuredClone(good);otherModel.replay.model='another-model'
 const otherRelease=structuredClone(good);otherRelease.source.commit='9'.repeat(40)
 for(const [name,baseline,pattern] of [['slice',otherSlice,/another corpus slice/],['cases',otherCases,/another corpus slice/],['model',otherModel,/another model or effort/],['release',otherRelease,/not the previous release/]]){
  const {wire,sent}=scripted(c,turns())
  await assert.rejects(review({c,root,slice:slice(),sliceSha256,baseline,source:candidateSource,wire,key,provenance:'offline-test'}),pattern,name)
  assert.equal(sent(),0,name)
 }
})
test('the baseline a review writes is the next release\'s baseline',async()=>{
 const first=config({changeThreshold:0.25}),baseline=await recorded(first,turns())
 const run=await reviewed(first,baseline,turns('Public policy explanation.','The recorded schema was changed.'))
 const next=validateBaseline(run.next)
 assert.deepEqual(next.source,candidateSource);assert.deepEqual(next.slice,baseline.slice);assert.deepEqual(next.replay,baseline.replay)
 assert.deepEqual(next.outcomes.map(o=>o.answers.at(-1)),['Public policy explanation.','The recorded schema was changed.'])
 // The following release names the first candidate as its previous release and finds its own answers unchanged.
 const later=config({priorRef:'v0.19.0',priorCommit:candidateSource.commit,candidateCommit:'c'.repeat(40),changeThreshold:0.25})
 const {wire}=scripted(later,turns('Public policy explanation.','The recorded schema was changed.'))
 const second=await review({c:later,root,slice:slice(),sliceSha256,baseline:next,source:{commit:'c'.repeat(40),version:'0.20.0',artifactSha256:'f'.repeat(64)},wire,key,provenance:'offline-test'})
 assert.equal(second.code,0);assert.equal(second.report.changed,0)
})
test('an unfinished provider exchange is no review',async()=>{
 const c=config(),baseline=await recorded(c,turns())
 const wire=reviewTransport(c,key,{fetchImpl:async()=>{throw Error('private endpoint/key')}})
 await assert.rejects(review({c,root,slice:slice(),sliceSha256,baseline,source:candidateSource,wire,key,provenance:'offline-test'}),e=>!/private endpoint/.test(e.message))
 assert.equal(wire.summary().uncertain,true)
})

test('the command writes the report and the next baseline, exits by the threshold, and refuses to overwrite',async()=>{
 const dir=mkdtempSync(join(tmpdir(),'release-review-')),saved=process.env.QUALITY_TEST_KEY
 process.env.QUALITY_TEST_KEY=key
 const inspect=(_root,commit)=>commit===candidateSource.commit?candidateSource:priorSource
 const files=name=>join(dir,name),write=(name,value)=>{writeFileSync(files(name),JSON.stringify(value));return files(name)}
 try{
  const c=config({changeThreshold:0.25}),configPath=write('config.json',c),slicePath_=slicePath.pathname
  // The previous release is recorded once, by the same command.
  const priorOut=files('baseline.json')
  assert.equal(await main(['record',configPath,slicePath_,root,priorOut],{inspect,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),0)
  validateBaseline(JSON.parse(readFileSync(priorOut)))
  assert.equal(await main(['record',configPath,slicePath_,root,priorOut],{inspect,fetchImpl:scriptedFetch(c,turns()).fetchImpl}).catch(()=>1),1,'an existing output is never overwritten')
  // Unchanged: exit 0 and a baseline for the next release.
  const quiet=scriptedFetch(c,turns())
  assert.equal(await main(['run',configPath,slicePath_,root,priorOut,files('report-0.json'),files('next-0.json')],{inspect,fetchImpl:quiet.fetchImpl}),0)
  assert.equal(quiet.sent(),3)
  const clean=JSON.parse(readFileSync(files('report-0.json')));assert.equal(validateReviewReport(c,clean).status,'within-threshold')
  validateBaseline(JSON.parse(readFileSync(files('next-0.json'))))
  // Changed over the threshold: exit 2, and `validate` reads the same report the same way.
  assert.equal(await main(['run',configPath,slicePath_,root,priorOut,files('report-1.json'),files('next-1.json')],{inspect,fetchImpl:scriptedFetch(c,turns('Public policy explanation.','The recorded schema was changed.')).fetchImpl}),2)
  assert.equal(await main(['validate',configPath,files('report-1.json')]),2)
  assert.equal(await main(['validate',configPath,files('report-0.json')]),0)
  // A flag sets the threshold: the same report is within a threshold of 0.5. It is another configuration, so the digest no longer matches.
  await assert.rejects(main(['validate',configPath,files('report-1.json'),'--threshold','0.5']))
  // The refused runs leave no second copy and no partial output behind.
  await assert.rejects(main(['run',configPath,slicePath_,root,priorOut,files('report-0.json'),files('next-2.json')],{inspect,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),/new/)
  assert.equal(existsSync(files('next-2.json')),false)
  const missing=write('no-model.json',{...c,model:undefined})
  await assert.rejects(main(['run',missing,slicePath_,root,priorOut,files('report-3.json'),files('next-3.json')],{inspect,fetchImpl:async()=>assert.fail('the provider must not be called')}),/model must be stated/)
  assert.equal(existsSync(files('report-3.json')),false)
 }finally{
  if(saved===undefined)delete process.env.QUALITY_TEST_KEY;else process.env.QUALITY_TEST_KEY=saved
  rmSync(dir,{recursive:true,force:true})
 }
})
