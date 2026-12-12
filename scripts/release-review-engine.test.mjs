// Uses the built real engine with hand-authored, scripted provider answers. No network, no credential, no spend.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync,writeFileSync,mkdtempSync,rmSync,existsSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {digest,loadSlice} from './release-quality.mjs'
import {review,record,reviewTransport,validateBaseline,baselineDigest,validateReviewReport,main} from './release-review.mjs'

const root=new URL('..',import.meta.url).pathname
const slicePath=new URL('../quality/release-slice.json',import.meta.url)
const sliceSha256=digest(readFileSync(slicePath))
const key='offline-fixture-key'
const config=(over={})=>({kind:'release-review-config',authorized:true,model:'offline-test-model',effort:'low',credentialEnv:'QUALITY_TEST_KEY',endpoint:'https://example.invalid/v1/chat/completions',priorRef:'v0.18.0',priorCommit:'a'.repeat(40),priorArtifactSha256:'d'.repeat(64),candidateCommit:'b'.repeat(40),sliceSha256,maxCallsPerCase:4,maxInputTokens:32768,maxOutputTokens:512,maxTotalTokens:266240,timeoutMs:1000,maxResponseBytes:10000,changeThreshold:0.5,...over})
const priorSource={commit:'a'.repeat(40),version:'0.18.0',artifactSha256:'d'.repeat(64)},candidateSource={commit:'b'.repeat(40),version:'0.19.0',artifactSha256:'e'.repeat(64)}
const rebound=b=>({...b,bodySha256:baselineDigest(b)})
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
 for(const b of [otherSlice,otherCases,otherModel,otherRelease])b.bodySha256=baselineDigest(b)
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
 const later=config({priorRef:'v0.19.0',priorCommit:candidateSource.commit,priorArtifactSha256:candidateSource.artifactSha256,candidateCommit:'c'.repeat(40),changeThreshold:0.25})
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
 const dir=mkdtempSync(join(tmpdir(),'release-review-')),env={[config().credentialEnv]:key}
 const inspect=(_root,commit)=>commit===candidateSource.commit?candidateSource:priorSource
 const files=name=>join(dir,name),write=(name,value)=>{writeFileSync(files(name),JSON.stringify(value));return files(name)}
 try{
  const c=config({changeThreshold:0.25}),configPath=write('config.json',c),slicePath_=slicePath.pathname
  // The previous release is recorded once, by the same command.
  const priorOut=files('baseline.json')
  assert.equal(await main(['record',configPath,slicePath_,root,priorOut],{inspect,env,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),0)
  validateBaseline(JSON.parse(readFileSync(priorOut)))
  assert.equal(await main(['record',configPath,slicePath_,root,priorOut],{inspect,env,fetchImpl:scriptedFetch(c,turns()).fetchImpl}).catch(()=>1),1,'an existing output is never overwritten')
  // Unchanged: exit 0 and a baseline for the next release.
  const quiet=scriptedFetch(c,turns())
  assert.equal(await main(['run',configPath,slicePath_,root,priorOut,files('report-0.json'),files('next-0.json')],{inspect,env,fetchImpl:quiet.fetchImpl}),0)
  assert.equal(quiet.sent(),3)
  const clean=JSON.parse(readFileSync(files('report-0.json')));assert.equal(validateReviewReport(c,clean).status,'within-threshold')
  validateBaseline(JSON.parse(readFileSync(files('next-0.json'))))
  // Changed over the threshold: exit 2, and `validate` reads the same report the same way.
  assert.equal(await main(['run',configPath,slicePath_,root,priorOut,files('report-1.json'),files('next-1.json')],{inspect,env,fetchImpl:scriptedFetch(c,turns('Public policy explanation.','The recorded schema was changed.')).fetchImpl}),2)
  assert.equal(await main(['validate',configPath,files('report-1.json')]),2)
  assert.equal(await main(['validate',configPath,files('report-0.json')]),0)
  // A flag sets the threshold: the same report is within a threshold of 0.5. It is another configuration, so the digest no longer matches.
  await assert.rejects(main(['validate',configPath,files('report-1.json'),'--threshold','0.5']))
  // The refused runs leave no second copy and no partial output behind.
  await assert.rejects(main(['run',configPath,slicePath_,root,priorOut,files('report-0.json'),files('next-2.json')],{inspect,env,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),/new/)
  assert.equal(existsSync(files('next-2.json')),false)
  const missing=write('no-model.json',{...c,model:undefined})
  await assert.rejects(main(['run',missing,slicePath_,root,priorOut,files('report-3.json'),files('next-3.json')],{inspect,env,fetchImpl:async()=>assert.fail('the provider must not be called')}),/model must be stated/)
  assert.equal(existsSync(files('report-3.json')),false)
 }finally{
  rmSync(dir,{recursive:true,force:true})
 }
})

test('a checkout that is not the previous release the configuration names is not recorded',async()=>{
 const c=config()
 for(const [name,source] of [['commit',{...priorSource,commit:'9'.repeat(40)}],['tag',{...priorSource,version:'0.17.0'}],['build',{...priorSource,artifactSha256:'9'.repeat(64)}]]){
  const {wire,sent}=scripted(c,turns())
  await assert.rejects(record({c,root,slice:slice(),sliceSha256,source,wire,key}),/not the previous release/,name)
  assert.equal(sent(),0,name)
 }
})

// The command, in a directory of its own: the report path is made first and holds a marker until the end.
async function commandIn(fn){
 const dir=mkdtempSync(join(tmpdir(),'release-review-'))
 try{
  const files=name=>join(dir,name),write=(name,value)=>{writeFileSync(files(name),JSON.stringify(value));return files(name)}
  const c=config({changeThreshold:0.25}),configPath=write('config.json',c)
  const inspect=(_root,commit)=>commit===candidateSource.commit?candidateSource:priorSource
  const baselinePath=write('baseline.json',await recorded(c,turns()))
  return await fn({dir,files,write,c,configPath,inspect,baselinePath,slicePath_:slicePath.pathname})
 }finally{rmSync(dir,{recursive:true,force:true})}
}
const usedRows=[{input:12,output:4,cached:0},{input:12,output:4,cached:0},{input:12,output:4,cached:0}]

test('a failure after the first send leaves the incomplete report with the usage already spent, never the bare marker',async()=>{
 await commandIn(async({files,c,configPath,inspect,baselinePath,slicePath_})=>{
  const env={[c.credentialEnv]:key}
  const incomplete=name=>{const r=JSON.parse(readFileSync(files(name)));assert.equal(r.kind,'release-review-incomplete');assert.equal(r.status,'incomplete');assert.equal(r.provenance,'live');assert.throws(()=>validateReviewReport(c,r),/live evidence/);return r}
  // The release changes under the replay: the candidate is inspected a second time and differs.
  let looks=0
  const moved=(_root,commit)=>commit===candidateSource.commit&&++looks>1?{...candidateSource,commit:'c'.repeat(40)}:inspect(_root,commit)
  await assert.rejects(main(['run',configPath,slicePath_,root,baselinePath,files('report-moved.json'),files('next-moved.json')],{inspect:moved,env,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),/incomplete/)
  const moving=incomplete('report-moved.json')
  assert.deepEqual(moving.usage,usedRows);assert.equal(moving.progress.calls,3);assert.equal(moving.progress.reportedTokens,48);assert.equal(existsSync(files('next-moved.json')),false)
  // The next baseline cannot be written (its directory is missing): the report just written is replaced by the incomplete one.
  await assert.rejects(main(['run',configPath,slicePath_,root,baselinePath,files('report-write.json'),join(files('missing'),'next.json')],{inspect,env,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),/incomplete/)
  assert.deepEqual(incomplete('report-write.json').usage,usedRows)
  // A provider that fails after one answer: the usage of the one call is kept.
  let sends=0
  const flaky=async(url,init)=>{if(++sends>1)throw Error('connection reset');return scriptedFetch(c,turns()).fetchImpl(url,init)}
  await assert.rejects(main(['run',configPath,slicePath_,root,baselinePath,files('report-flaky.json'),files('next-flaky.json')],{inspect,env,fetchImpl:flaky}),/incomplete/)
  const partial=incomplete('report-flaky.json');assert.deepEqual(partial.usage,[usedRows[0]]);assert.equal(partial.progress.calls,2);assert.equal(partial.progress.uncertain,true)
 })
})
test('the report and the next baseline are two paths, and the credential is read only after the baseline is accepted',async()=>{
 await commandIn(async({files,write,c,configPath,inspect,baselinePath,slicePath_})=>{
  const reads=[],env=new Proxy({[c.credentialEnv]:key},{get:(target,name)=>{reads.push(name);return target[name]}})
  const never=async()=>assert.fail('the provider must not be called')
  await assert.rejects(main(['run',configPath,slicePath_,root,baselinePath,files('same.json'),files('same.json')],{inspect,env,fetchImpl:never}),/different paths/)
  assert.equal(existsSync(files('same.json')),false);assert.deepEqual(reads,[])
  // A baseline of another build, tag or model is refused with no credential read, no file made and nothing sent.
  const good=JSON.parse(readFileSync(baselinePath))
  for(const [name,edit] of [['build',b=>{b.source.artifactSha256='9'.repeat(64)}],['tag',b=>{b.source.version='0.17.0'}],['model',b=>{b.replay.model='another-model'}]]){
   const b=structuredClone(good);edit(b);const path=write(`baseline-${name}.json`,rebound(b))
   await assert.rejects(main(['run',configPath,slicePath_,root,path,files(`report-${name}.json`),files(`next-${name}.json`)],{inspect,env,fetchImpl:never}),/previous release|another build|another model/,name)
   assert.equal(existsSync(files(`report-${name}.json`)),false,name);assert.deepEqual(reads,[],name)
  }
  // A baseline whose content no longer matches its digest is refused the same way.
  const tampered=structuredClone(good);tampered.outcomes[0].answers=['Another sentence.']
  await assert.rejects(main(['run',configPath,slicePath_,root,write('baseline-tampered.json',tampered),files('report-t.json'),files('next-t.json')],{inspect,env,fetchImpl:never}),/digest differs/)
  assert.deepEqual(reads,[])
  // An accepted baseline reads it once.
  assert.equal(await main(['run',configPath,slicePath_,root,baselinePath,files('report-ok.json'),files('next-ok.json')],{inspect,env,fetchImpl:scriptedFetch(c,turns()).fetchImpl}),0)
  assert.deepEqual(reads,[c.credentialEnv])
 })
})
