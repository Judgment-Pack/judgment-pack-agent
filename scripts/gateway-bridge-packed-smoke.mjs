#!/usr/bin/env node
// The packed smoke test of the gateway bridge helper (ADR-0034, test 11). Both packages are packed as the
// release packs them and installed from their archives into a fresh directory outside the checkout. The
// install resolves one copy of the harness, the helper resolves that same copy, and a call through the
// helper names the receipt session the host's harness drew for it. A second copy of the harness under the
// helper makes the helper refuse the call (not-admitted) with nothing sent. It lives outside both packages:
// the harness never names the helper (tests/test_gateway_bridge_direction.py).
import assert from 'node:assert/strict'
import {execFileSync} from 'node:child_process'
import {cpSync,existsSync,readdirSync,readFileSync,realpathSync,rmSync,writeFileSync} from 'node:fs'
import {createRequire} from 'node:module'
import {basename,join,sep} from 'node:path'
import {fileURLToPath} from 'node:url'
import {consumerDirectory,inspectEmittedModules,validateRuntimeDependencies} from '../packages/harness/scripts/packed-smoke.mjs'

const root=fileURLToPath(new URL('..',import.meta.url))
const npm=process.platform==='win32'?'npm.cmd':'npm'
const HARNESS='@judgment-pack/harness',BRIDGE='@judgment-pack/gateway-bridge'

/** Every installed copy of the package `name` in a project, by its directory, walking node_modules as Node resolves through it. */
export function installedCopies(projectRoot,name){
 const found=[],suffix=sep+name.split('/').join(sep)
 const visit=modules=>{
  if(!existsSync(modules))return
  for(const entry of readdirSync(modules,{withFileTypes:true})){
   if(!entry.isDirectory()||entry.name.startsWith('.'))continue
   const directories=entry.name.startsWith('@')
    ?readdirSync(join(modules,entry.name),{withFileTypes:true}).filter(child=>child.isDirectory()).map(child=>join(modules,entry.name,child.name))
    :[join(modules,entry.name)]
   for(const directory of directories){
    if(directory.endsWith(suffix)&&JSON.parse(readFileSync(join(directory,'package.json'),'utf8')).name===name)found.push(directory)
    visit(join(directory,'node_modules'))
   }
  }
 }
 visit(join(projectRoot,'node_modules'))
 return found.sort()
}

/**
 * Holds the installed helper's manifest to the release's rule (ADR-0034, section 1): at `version`, the harness its one
 * peer at exactly that version, required (no peerDependenciesMeta), and no dependency of any kind.
 */
export function checkBridgeManifest(manifest,version){
 assert.equal(manifest.version,version)
 assert.deepEqual(manifest.peerDependencies,{[HARNESS]:version})
 for(const field of ['dependencies','optionalDependencies','bundleDependencies','bundledDependencies','peerDependenciesMeta'])assert.equal(manifest[field],undefined,field)
}

/** The file a module at `from` loads for `specifier`, by Node's lookup through node_modules. */
export const resolvedFrom=(from,specifier)=>realpathSync(createRequire(from).resolve(specifier))

/**
 * The consumer, run in the installed project: a loopback front that answers as the gateway's front does,
 * the helper made with a synthetic pin, and one call begun in the host's harness. It prints what happened.
 */
export const CONSUMER=`import {createServer} from 'node:http'
import {generateKeyPairSync} from 'node:crypto'
import {createGatewayBridge,GatewayBridgeRefusal} from '${BRIDGE}'
import {beginGatewayInvocation} from '${HARNESS}/gatewayReceipt'
import {descriptorSnapshotDigest} from '${HARNESS}/descriptorSnapshot'

const canon=v=>Array.isArray(v)?'['+v.map(canon).join(',')+']':typeof v==='object'&&v!==null?'{'+Object.keys(v).sort().map(k=>JSON.stringify(k)+':'+canon(v[k])).join(',')+'}':JSON.stringify(v)
// Synthetic throughout: the binding, the statement digest, the authority, the bearer and the key are made up.
const binding='tickets@sha256:'+'a'.repeat(64),statement='sha256:'+'b2'.repeat(32),authority='gateway:packed-smoke'
const taxonomy={operation:'read',effect:'read-external'}
const snapshot=new TextEncoder().encode(canon({snapshotVersion:'3',operation:'live',platform:'tickets',binding,capturedAt:'2026-10-25T00:00:00Z',policy:1,server:{name:'fixture',version:'1'},
 tools:{query:{taxonomy,descriptorDigest:'sha256:'+'d1'.repeat(32),description:'Reads one ticket.',inputSchemaText:JSON.stringify({type:'object',properties:{id:{type:'integer'}},required:['id']})}}}))
const digest=await descriptorSnapshotDigest(snapshot)
const publicKey=generateKeyPairSync('ed25519').publicKey.export({format:'der',type:'spki'}).subarray(-32).toString('hex')
const run={snapshot:digest,statement,binding}
const pin={snapshot,digest,approval:{platform:'tickets',binding,operation:'live',toolTaxonomies:{query:taxonomy}},trust:{publicKey,authority,descriptors:{tickets:{approved:[run],run}}},tools:['query']}

const sent=[],named=[]
const front=createServer((request,response)=>{
 let body=''
 request.setEncoding('utf8')
 request.on('data',chunk=>{body+=chunk})
 request.on('end',()=>{
  const message=body===''?undefined:JSON.parse(body)
  sent.push(request.method==='DELETE'?'DELETE':message?.method)
  const json=(status,value,headers={})=>{response.writeHead(status,{'content-type':'application/json',...headers});response.end(value===undefined?'':JSON.stringify(value))}
  if(request.method==='DELETE')return json(200,{ended:request.headers['mcp-session-id']})
  if(message?.method==='initialize')return json(200,{jsonrpc:'2.0',id:message.id,result:{protocolVersion:'2025-06-18',capabilities:{tools:{}},serverInfo:{name:authority,version:'0.58.0'}}},{'mcp-session-id':'transport-packed-smoke'})
  if(message?.method==='notifications/initialized'){response.writeHead(202).end();return}
  if(message?.method==='tools/call'){named.push(message.params?._meta?.['io.judgment-pack/session']);return json(200,{jsonrpc:'2.0',id:message.id,result:{content:[{type:'text',text:'ticket seven'}],structuredContent:{id:7}}})}
  json(400,{code:'unexpected'})
 })
})
await new Promise(resolve=>front.listen(0,'127.0.0.1',resolve))
const bridge=await createGatewayBridge({endpoint:'http://127.0.0.1:'+front.address().port+'/mcp',credentials:()=>({bearer:'synthetic-packed-smoke-bearer'}),source:{id:'tickets',trust:'connected'},pin})
const controller=new AbortController()
const drawn=beginGatewayInvocation(controller.signal).receiptSession
let outcome
try{
 const result=await bridge.tools[0].execute({id:7},controller.signal,'call-1')
 outcome={outcome:'called',drawn,named:[...named],sent:[...sent],result:result.structuredContent}
}catch(error){
 if(!(error instanceof GatewayBridgeRefusal))throw error
 outcome={outcome:'refused',code:error.code,refusal:error.outcome,sent:[...sent]}
}
await bridge.close()
front.closeAllConnections()
front.close()
console.log(JSON.stringify(outcome))
`

function consume(project){
 const out=execFileSync(process.execPath,[join(project,'consumer.mjs')],{cwd:project,encoding:'utf8',stdio:['ignore','pipe','pipe'],timeout:60000})
 return JSON.parse(out.trim().split('\n').at(-1))
}

export function bridgePackedSmoke(){
 const version=JSON.parse(readFileSync(join(root,'packages/harness/package.json'),'utf8')).version
 const temporary=consumerDirectory()
 try{
  const pack=directory=>{
   const packed=JSON.parse(execFileSync(npm,['pack','--json','--pack-destination',temporary],{cwd:directory,encoding:'utf8'}))
   assert.equal(packed.length,1)
   return join(temporary,packed[0].filename)
  }
  // The archives the release names, at one version.
  const harness=pack(join(root,'packages/harness')),bridge=pack(join(root,'packages/gateway-bridge'))
  assert.deepEqual([basename(harness),basename(bridge)],[`judgment-pack-harness-${version}.tgz`,`judgment-pack-gateway-bridge-${version}.tgz`])
  writeFileSync(join(temporary,'package.json'),'{"private":true,"type":"module"}\n')
  execFileSync(npm,['install','--ignore-scripts','--no-audit','--no-fund',harness,bridge],{cwd:temporary,stdio:'inherit'})
  const bridgeRoot=join(temporary,'node_modules','@judgment-pack','gateway-bridge')
  checkBridgeManifest(JSON.parse(readFileSync(join(bridgeRoot,'package.json'),'utf8')),version)
  // The helper's emitted modules import only Node's own modules and its one peer.
  inspectEmittedModules(bridgeRoot)
  validateRuntimeDependencies(bridgeRoot)

  // One copy: the install holds the harness once, and the helper resolves the host's copy.
  const host=join(temporary,'node_modules','@judgment-pack','harness')
  assert.deepEqual(installedCopies(temporary,HARNESS),[host])
  const consumer=join(temporary,'consumer.mjs')
  writeFileSync(consumer,CONSUMER)
  const fromHost=resolvedFrom(consumer,`${HARNESS}/gatewayReceipt`),fromBridge=()=>resolvedFrom(join(bridgeRoot,'dist','index.js'),`${HARNESS}/gatewayReceipt`)
  assert.equal(fromBridge(),fromHost)
  const one=consume(temporary)
  assert.equal(one.outcome,'called',JSON.stringify(one))
  assert.deepEqual(one.named,[one.drawn],'the call named another session than the one the host\'s harness drew')
  assert.match(one.drawn,/^agent-[0-9a-f]{64}$/)
  assert.deepEqual(one.sent,['initialize','notifications/initialized','tools/call'])
  assert.deepEqual(one.result,{id:7})

  // A second copy: the harness under the helper as its own, beside the host's. The helper reads the session
  // from its own copy's state, which holds none, and refuses before anything is sent.
  const nested=join(bridgeRoot,'node_modules','@judgment-pack','harness')
  cpSync(host,nested,{recursive:true})
  assert.deepEqual(installedCopies(temporary,HARNESS),[nested,host].sort())
  assert.notEqual(fromBridge(),fromHost)
  const two=consume(temporary)
  assert.deepEqual(two,{outcome:'refused',code:'not-admitted',refusal:'not-started',sent:[]})
  console.log(`packed gateway bridge: ${basename(harness)} and ${basename(bridge)}, installed from their archives, resolve one copy of the harness, and the call named the session the host's harness drew; with a second copy under the helper the call was refused not-admitted, with nothing sent`)
 }finally{
  rmSync(temporary,{recursive:true,force:true})
 }
}

if(process.argv[1]&&realpathSync(process.argv[1])===realpathSync(fileURLToPath(import.meta.url)))bridgePackedSmoke()
