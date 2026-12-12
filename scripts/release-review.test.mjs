// Offline tests of the release-review step: hand-authored baselines, reports and provider answers. No network, no credential.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync,mkdtempSync,writeFileSync,existsSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {execFileSync} from 'node:child_process'
import {validateReviewConfig,withThreshold,validateBaseline,baselineDigest,checkBaseline,reviewReport,validateReviewReport,reviewTransport,EFFORTS} from './release-review.mjs'
import {transport} from './release-quality.mjs'

const ids=['model-policy-refusal','model-recorded-tool-result']
const slice={cases:ids.map(id=>({id}))},sliceSha='c'.repeat(64)
const config=()=>({kind:'release-review-config',authorized:true,model:'offline-test-model',effort:'low',credentialEnv:'QUALITY_TEST_KEY',endpoint:'https://example.invalid/v1/chat/completions',priorRef:'v0.18.0',priorCommit:'a'.repeat(40),priorArtifactSha256:'d'.repeat(64),candidateCommit:'b'.repeat(40),sliceSha256:sliceSha,maxCallsPerCase:4,maxInputTokens:32768,maxOutputTokens:512,maxTotalTokens:266240,timeoutMs:1000,maxResponseBytes:10000,changeThreshold:0.5})
const priorSource={commit:'a'.repeat(40),version:'0.18.0',artifactSha256:'d'.repeat(64)},candidateSource={commit:'b'.repeat(40),version:'0.19.0',artifactSha256:'e'.repeat(64)}
const call={input:12,output:4,cached:0}
const answersOf=(second='The recorded schema is recorded.')=>[['Public policy explanation.'],[second]]
const outcomes=(answers,usage)=>ids.map((id,i)=>({id,answers:answers[i],usage:usage[i]}))
const reported=()=>[[{...call}],[{...call},{...call}]]
// A baseline as the tool writes it: the digest over its content last. `rebound` is a mutated copy with its digest made again, so a test of one rule is not caught by the digest first.
const rebound=b=>({...b,bodySha256:baselineDigest(b)})
const baseline=()=>rebound({kind:'release-review-baseline',version:1,slice:{sha256:sliceSha,cases:[...ids]},replay:{model:'offline-test-model',effort:'low'},source:{...priorSource},outcomes:outcomes(answersOf(),reported())})
const candidate=(answers=answersOf(),usage=reported())=>({source:{...candidateSource},outcomes:outcomes(answers,usage)})
const report=(c,cand,provenance='live')=>reviewReport(c,provenance,baseline(),cand)
const key='offline-fixture-key'
const response=body=>new Response(JSON.stringify(body),{headers:{'content-type':'application/json'}})
const completion=usage=>({model:'offline-test-model',choices:[{finish_reason:'stop',message:{role:'assistant',content:'Public fixture answer.'}}],...(usage===undefined?{}:{usage})})
const request=()=>({suffix:'chat/completions',body:{model:'offline-test-model',messages:[{role:'user',content:'Public test fixture.'}]}})

test('the model, the effort, the budget and the threshold must each be stated, or nothing runs',()=>{
 const c=config();assert.equal(validateReviewConfig(c),c)
 const without=name=>{const x=config();delete x[name];return x}
 assert.throws(()=>validateReviewConfig(without('model')),/model must be stated/)
 assert.throws(()=>validateReviewConfig({...c,model:'SET_EXACT_MODEL'}),/model must be stated/)
 assert.throws(()=>validateReviewConfig({...c,model:'  '}),/model must be stated/)
 assert.throws(()=>validateReviewConfig(without('effort')),/effort must be stated/)
 assert.throws(()=>validateReviewConfig({...c,effort:'extreme'}),/effort must be stated/)
 for(const member of ['maxTotalTokens','maxCallsPerCase','maxInputTokens','maxOutputTokens'])assert.throws(()=>validateReviewConfig(without(member)),/budget must be stated/,member)
 for(const bad of [0,-1,1.5,NaN,'1000'])assert.throws(()=>validateReviewConfig({...c,maxTotalTokens:bad}),/budget must be stated/,String(bad))
 assert.throws(()=>validateReviewConfig(without('changeThreshold')),/threshold must be stated/)
 for(const bad of [-0.1,1.1,NaN,Infinity,'0.5'])assert.throws(()=>validateReviewConfig({...c,changeThreshold:bad}),/threshold/,String(bad))
 for(const change of [{authorized:false},{maxTotalTokens:266241},{maxCallsPerCase:5},{maxInputTokens:32769},{maxOutputTokens:513},{endpoint:'http://example.invalid/v1/chat/completions'},{endpoint:'https://u:p@example.invalid/v1/chat/completions'},{credentialEnv:'lower'},{candidateCommit:'a'.repeat(40)},{priorRef:'0.18.0'},{priorArtifactSha256:'short'},{priorArtifactSha256:undefined},{sliceSha256:'short'}])assert.throws(()=>validateReviewConfig({...c,...change}),undefined,JSON.stringify(change))
 assert.deepEqual(EFFORTS,['off','low','medium','high','ultra'])
 // The shipped proposal is a template, not an authorization.
 assert.throws(()=>validateReviewConfig(JSON.parse(readFileSync(new URL('../quality/release-review.proposed.json',import.meta.url)))))
})
test('a flag sets the threshold over the file, and an empty or non-numeric flag is refused',()=>{
 assert.equal(withThreshold(config(),'0.25').changeThreshold,0.25)
 assert.equal(withThreshold(config(),undefined).changeThreshold,0.5)
 for(const flag of ['','  ','x','2'])assert.throws(()=>validateReviewConfig(withThreshold(config(),flag)),/threshold/,flag)
})
test('the command refuses to run live without a model or without a budget, before it reads a credential or sends anything',()=>{
 const dir=mkdtempSync(join(tmpdir(),'release-review-'))
 try{
  const script=new URL('./release-review.mjs',import.meta.url).pathname
  for(const member of ['model','maxTotalTokens']){
   const c=config();delete c[member];writeFileSync(join(dir,'config.json'),JSON.stringify(c))
   const out=join(dir,`report-${member}.json`)
   let status
   try{execFileSync(process.execPath,[script,'run',join(dir,'config.json'),'slice.json',dir,'baseline.json',out,join(dir,'next.json')],{env:{...process.env,QUALITY_TEST_KEY:key},stdio:'pipe'});status=0}catch(error){status=error.status}
   assert.equal(status,1,member);assert.equal(existsSync(out),false,member)
  }
 }finally{rmSync(dir,{recursive:true,force:true})}
})

test('a baseline holds exactly the members of its schema and nothing else',()=>{
 assert.equal(validateBaseline(baseline()).version,1)
 const mutations={
  extra:b=>{b.extra=1},kind:b=>{b.kind='release-quality-report'},version:b=>{b.version=2},noSource:b=>{delete b.source},
  sliceDigest:b=>{b.slice.sha256='XYZ'},sliceEmpty:b=>{b.slice.cases=[]},replayEffort:b=>{b.replay.effort='max'},replayExtra:b=>{b.replay.budget=1},
  sourceCommit:b=>{b.source.commit='abc'},sourceVersion:b=>{b.source.version='v0.18.0'},sourceBuild:b=>{b.source.artifactSha256='f'},
  order:b=>{b.outcomes.reverse()},missingOutcome:b=>{b.outcomes.pop()},noAnswers:b=>{b.outcomes[0].answers=[]},blankAnswer:b=>{b.outcomes[0].answers=[' ']},
  noUsage:b=>{b.outcomes[0].usage=[]},zeroUsage:b=>{b.outcomes[0].usage=[{input:0,output:0,cached:0}]},cachedOver:b=>{b.outcomes[0].usage=[{input:2,output:1,cached:3}]},
  digestMissing:b=>{delete b.bodySha256},digestShort:b=>{b.bodySha256='abc'},digestOther:b=>{b.bodySha256='0'.repeat(64)},
  mixedRow:b=>{b.outcomes[0].usage=[{absent:true,input:1}]},falseAbsent:b=>{b.outcomes[0].usage=[{absent:false}]},outcomeExtra:b=>{b.outcomes[0].cost=0}
 }
 for(const [name,mutate] of Object.entries(mutations)){const b=baseline();mutate(b);assert.throws(()=>validateBaseline(b),undefined,name)}
 const absent=baseline();absent.outcomes[0].usage=[{absent:true}];assert.doesNotThrow(()=>validateBaseline(rebound(absent)))
})
test('the schema file names the same members the reader accepts',()=>{
 const schema=JSON.parse(readFileSync(new URL('../quality/release-baseline.schema.json',import.meta.url)))
 const members=node=>{assert.equal(node.additionalProperties,false);assert.deepEqual([...node.required].sort(),Object.keys(node.properties).sort());return [...node.required].sort()}
 const b=baseline()
 assert.deepEqual(members(schema),Object.keys(b).sort())
 assert.deepEqual(members(schema.properties.slice),Object.keys(b.slice).sort())
 assert.deepEqual(members(schema.properties.replay),Object.keys(b.replay).sort())
 assert.deepEqual(members(schema.properties.source),Object.keys(b.source).sort())
 assert.deepEqual(members(schema.properties.outcomes.items),Object.keys(b.outcomes[0]).sort())
 assert.deepEqual(members(schema.$defs.reported),Object.keys(call).sort())
 assert.deepEqual(members(schema.$defs.absent),['absent'])
 assert.deepEqual(schema.properties.replay.properties.effort.enum,EFFORTS)
 assert.equal(schema.properties.kind.const,b.kind);assert.equal(schema.properties.version.const,b.version)
})

test('answers that did not change stay below the threshold and list nothing',()=>{
 const r=report(config(),candidate())
 assert.equal(r.changed,0);assert.equal(r.share,0);assert.deepEqual(r.changedIds,[]);assert.deepEqual(r.forDecision,[]);assert.equal(r.status,'within-threshold')
 assert.deepEqual(r.identities,{baseline:priorSource,candidate:candidateSource})
 assert.deepEqual(r.replay,{model:'offline-test-model',effort:'low',budget:{maxTotalTokens:266240,maxCallsPerCase:4,maxInputTokens:32768,maxOutputTokens:512}})
 assert.equal(r.threshold,0.5)
})
test('changed answers over the threshold are listed by id with both answers for the maintainer',()=>{
 const r=report({...config(),changeThreshold:0.25},candidate(answersOf('A different schema sentence.')))
 assert.equal(r.status,'decision-required');assert.equal(r.share,0.5);assert.deepEqual(r.changedIds,[ids[1]])
 assert.deepEqual(r.forDecision,[{id:ids[1],baseline:['The recorded schema is recorded.'],candidate:['A different schema sentence.']}])
 assert.deepEqual(r.rows.map(row=>row.changed),[false,true])
 const both=report({...config(),changeThreshold:0.25},candidate([['Another policy sentence.'],['A different schema sentence.']]))
 assert.deepEqual(both.changedIds,ids);assert.equal(both.share,1)
})
test('a share equal to the threshold is within it; only a share above it needs a decision',()=>{
 const changed=answersOf('A different schema sentence.')
 assert.equal(report({...config(),changeThreshold:0.5},candidate(changed)).status,'within-threshold')
 assert.equal(report({...config(),changeThreshold:0.49},candidate(changed)).status,'decision-required')
 assert.equal(report({...config(),changeThreshold:0},candidate(changed)).status,'decision-required')
 assert.equal(report({...config(),changeThreshold:0},candidate()).status,'within-threshold')
 assert.equal(report({...config(),changeThreshold:1},candidate([['x'],['y']])).status,'within-threshold')
})
test('usage a provider did not report is absent in the report, never zero',()=>{
 const allAbsent=report(config(),candidate(answersOf(),[[{absent:true}],[{absent:true},{absent:true}]]))
 assert.deepEqual(allAbsent.usage,{calls:3,absentCalls:3,input:null,output:null,cached:null,total:null,complete:false})
 assert.deepEqual(allAbsent.rows[1].candidate.usage,[{absent:true},{absent:true}])
 const some=report(config(),candidate(answersOf(),[[{...call}],[{absent:true},{...call}]]))
 assert.deepEqual(some.usage,{calls:3,absentCalls:1,input:24,output:8,cached:0,total:32,complete:false})
 const full=report(config(),candidate())
 assert.deepEqual(full.usage,{calls:3,absentCalls:0,input:36,output:12,cached:0,total:48,complete:true})
})
test('a baseline of another slice, model, effort or release is refused before anything is spent',()=>{
 const c=config(),check=(b,s=slice,cc=c,sha=sliceSha)=>checkBaseline(cc,s,sha,b,candidateSource)
 assert.doesNotThrow(()=>check(baseline()))
 const other=rebound({...baseline(),slice:{...baseline().slice,sha256:'9'.repeat(64)}});assert.throws(()=>check(other),/another corpus slice/)
 assert.throws(()=>check(baseline(),slice,c,'9'.repeat(64)),/another corpus slice/)
 assert.throws(()=>check(baseline(),{cases:[{id:ids[0]}]}),/another corpus slice/)
 assert.throws(()=>check(baseline(),{cases:[{id:ids[1]},{id:ids[0]}]}),/another corpus slice/)
 const model=rebound({...baseline(),replay:{model:'another-model',effort:'low'}});assert.throws(()=>check(model),/another model or effort/)
 const effort=rebound({...baseline(),replay:{model:'offline-test-model',effort:'high'}});assert.throws(()=>check(effort),/another model or effort/)
 assert.throws(()=>check(baseline(),slice,{...c,priorCommit:'9'.repeat(40)}),/not the previous release/)
 const self=rebound({...baseline(),source:{...priorSource,commit:candidateSource.commit}});assert.throws(()=>checkBaseline({...c,priorCommit:candidateSource.commit},slice,sliceSha,self,candidateSource),/not the previous release/)
})
test('only a live report that still follows from its rows is accepted',()=>{
 const c=config(),live=report(c,candidate(answersOf('A different schema sentence.')))
 assert.throws(()=>validateReviewReport(c,{...live,provenance:'offline-test'}),/live evidence/)
 assert.equal(validateReviewReport(c,structuredClone(live)).status,'within-threshold')
 const strict={...c,changeThreshold:0.25},decision=report(strict,candidate(answersOf('A different schema sentence.')))
 assert.equal(validateReviewReport(strict,structuredClone(decision)).status,'decision-required')
 assert.throws(()=>validateReviewReport({...c,changeThreshold:0.1},structuredClone(live)),/live evidence/)
 const tamper={
  status:r=>{r.status='within-threshold'},share:r=>{r.share=0},changedIds:r=>{r.changedIds=[]},forDecision:r=>{r.forDecision=[]},changed:r=>{r.rows[1].changed=false},
  answers:r=>{r.rows[1].candidate.answers=['x']},usage:r=>{r.rows[0].candidate.usage=[{absent:true}]},total:r=>{r.usage.total=0},model:r=>{r.replay.model='other'},
  baselineCommit:r=>{r.identities.baseline.commit='f'.repeat(40)},candidateBuild:r=>{delete r.identities.candidate.artifactSha256},slice:r=>{r.slice.sha256='f'.repeat(64)},sliceCases:r=>{r.slice.cases=[ids[0],'extra']},rows:r=>{r.rows.pop()},extra:r=>{r.note='x'}
 }
 for(const [name,mutate] of Object.entries(tamper)){const r=structuredClone(decision);mutate(r);assert.throws(()=>validateReviewReport(strict,r),undefined,name)}
})

test('a provider that sends no usage is kept as an absent row that still holds its whole reservation against the budget',async()=>{
 const c={...config(),maxTotalTokens:2*(32768+512)-1}
 let sends=0
 const wire=reviewTransport(c,key,{provenance:'offline-test',fetchImpl:async()=>{sends++;return response(completion())}})
 await wire.call(request())
 assert.deepEqual(wire.rows.map(({absent,provenance})=>({absent,provenance})),[{absent:true,provenance:'offline-test'}])
 assert.equal(wire.summary().absentCalls,1)
 // One unreported call may have used its whole allowance, so a second does not fit in a budget of one and a half.
 await assert.rejects(wire.call(request()),/budget/);assert.equal(sends,1)
 // The same budget fits the second call when the provider reports a small usage.
 let reportedSends=0
 const small=reviewTransport(c,key,{fetchImpl:async()=>{reportedSends++;return response(completion({prompt_tokens:12,completion_tokens:4,total_tokens:16}))}})
 await small.call(request());await small.call(request());assert.equal(reportedSends,2)
 assert.deepEqual(small.rows.map(({input,output,cached})=>({input,output,cached})),[{input:12,output:4,cached:0},{input:12,output:4,cached:0}])
})
test('only a missing usage member is absent; a usage that is present is read as strictly as before',async()=>{
 for(const usage of [{prompt_tokens:12},{prompt_tokens:12,completion_tokens:4,total_tokens:17},{prompt_tokens:0,completion_tokens:0,total_tokens:0},{prompt_tokens:12,completion_tokens:4,total_tokens:16,prompt_tokens_details:{cached_tokens:13}},'none',[]]){
  const wire=reviewTransport(config(),key,{fetchImpl:async()=>response(completion(usage))})
  await assert.rejects(wire.call(request()),/usage may be incomplete/,JSON.stringify(usage))
  assert.equal(wire.summary().uncertain,true);assert.deepEqual(wire.rows,[])
 }
 const nullUsage=reviewTransport(config(),key,{fetchImpl:async()=>response({...completion(),usage:null})})
 await nullUsage.call(request());assert.deepEqual(nullUsage.rows.map(r=>r.absent),[true])
 // The older comparison keeps its refusal: the option is the review's alone.
 const strict=transport({...config(),inputNanoUsdPerToken:1,cachedInputNanoUsdPerToken:1,outputNanoUsdPerToken:1,maxNanoUsd:266240},key,{fetchImpl:async()=>response(completion())})
 await assert.rejects(strict.call(request()),/usage may be incomplete/)
})

test('a baseline carries a digest over its content, and a reader refuses one whose content differs from it',()=>{
 // Written out by hand and hashed with sha256sum, with the members in sorted order and no whitespace.
 const body='{"outcomes":[{"answers":["x"],"id":"a","usage":[{"absent":true}]}],"replay":{"effort":"low","model":"m"},"slice":{"cases":["a"],"sha256":"'+'1'.repeat(64)+'"},"source":{"artifactSha256":"'+'2'.repeat(64)+'","commit":"'+'3'.repeat(40)+'","version":"0.18.0"}}'
 const known='680c0f890fd6d7687dac6f6f2161ca5f6f74b83bba5ab8f8a8de2cf1ec56b043'
 assert.equal(baselineDigest(JSON.parse(body)),known)
 // The digest does not depend on the order the members were written in, nor on the digest's own place.
 const parsed=JSON.parse(body),shuffled={source:parsed.source,outcomes:parsed.outcomes,bodySha256:'x',slice:parsed.slice,replay:{model:'m',effort:'low'}}
 assert.equal(baselineDigest(shuffled),known)
 // An answer, a usage row, an identity or a case changed after the digest was made is refused, whatever else holds.
 const edits={
  answer:b=>{b.outcomes[1].answers=['Another sentence.']},usage:b=>{b.outcomes[0].usage=[{input:13,output:4,cached:0}]},
  commit:b=>{b.source.commit='9'.repeat(40)},version:b=>{b.source.version='0.17.0'},build:b=>{b.source.artifactSha256='9'.repeat(64)},
  model:b=>{b.replay.model='another-model'},sliceDigest:b=>{b.slice.sha256='9'.repeat(64)}
 }
 for(const [name,edit] of Object.entries(edits)){const b=baseline();edit(b);assert.throws(()=>validateBaseline(b),/digest differs/,name);assert.doesNotThrow(()=>validateBaseline(rebound(b)),name)}
 // A baseline whose outcomes came from another release carries that release's digest and does not pass as this one's.
 const spliced=baseline();spliced.outcomes=outcomes(answersOf('The schema of another release.'),reported());assert.throws(()=>validateBaseline(spliced),/digest differs/)
})
test('a baseline is the previous release by its commit, its tag and its built artifact, or nothing is spent',()=>{
 const c=config(),check=(b,cc=c)=>checkBaseline(cc,slice,sliceSha,b,candidateSource)
 assert.doesNotThrow(()=>check(baseline()))
 // The tag the configuration names must be the version the baseline records.
 assert.throws(()=>check(baseline(),{...c,priorRef:'v0.17.0'}),/not the previous release/)
 assert.throws(()=>check(rebound({...baseline(),source:{...priorSource,version:'0.18.1'}})),/not the previous release/)
 // And the artifact the maintainer states for the previous release must be the one the baseline names.
 assert.throws(()=>check(baseline(),{...c,priorArtifactSha256:'9'.repeat(64)}),/another build/)
 assert.throws(()=>check(rebound({...baseline(),source:{...priorSource,artifactSha256:'9'.repeat(64)}})),/another build/)
 // A report names the baseline's build as the configuration does.
 const live=report(c,candidate())
 assert.equal(validateReviewReport(c,structuredClone(live)).identities.baseline.artifactSha256,'d'.repeat(64))
 assert.throws(()=>validateReviewReport({...c,priorArtifactSha256:'9'.repeat(64)},structuredClone(live)),/live evidence/)
})
test('the older comparison\'s incomplete report keeps its shape: absentCalls belongs to the release review alone',()=>{
 const older=transport({...config(),inputNanoUsdPerToken:1,cachedInputNanoUsdPerToken:1,outputNanoUsdPerToken:1,maxNanoUsd:266240},key,{fetchImpl:async()=>response(completion({prompt_tokens:12,completion_tokens:4,total_tokens:16}))})
 assert.deepEqual(Object.keys(older.summary()),['calls','totalTokens','nanoUsd','costUsd','uncertain'])
 const review=reviewTransport(config(),key,{fetchImpl:async()=>response(completion())})
 assert.deepEqual(Object.keys(review.summary()),['calls','totalTokens','nanoUsd','costUsd','uncertain','absentCalls'])
})
