// The packed smoke test of the gateway bridge helper counts the harness copies an install holds. These
// tests hold that count to what Node would load: a copy nested under the helper is found, and a directory
// at the same path that holds another package is not a copy.
import assert from 'node:assert/strict'
import {mkdirSync,mkdtempSync,rmSync,writeFileSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {dirname,join} from 'node:path'
import test from 'node:test'
import {checkBridgeManifest,installedCopies,resolvedFrom} from './gateway-bridge-packed-smoke.mjs'

function project(files){
 const root=mkdtempSync(join(tmpdir(),'gateway-bridge-smoke-'))
 for(const [path,text] of Object.entries(files)){
  mkdirSync(dirname(join(root,path)),{recursive:true})
  writeFileSync(join(root,path),text)
 }
 return root
}

const manifest=name=>JSON.stringify({name,version:'9.8.7',type:'module',exports:{'./gatewayReceipt':'./gatewayReceipt.js'}})

test('one install of the harness is one copy, and the helper resolves it',t=>{
 const root=project({
  'node_modules/@judgment-pack/harness/package.json':manifest('@judgment-pack/harness'),
  'node_modules/@judgment-pack/harness/gatewayReceipt.js':'',
  'node_modules/@judgment-pack/gateway-bridge/package.json':manifest('@judgment-pack/gateway-bridge'),
  'node_modules/@judgment-pack/gateway-bridge/dist/index.js':''
 })
 t.after(()=>rmSync(root,{recursive:true,force:true}))
 const host=join(root,'node_modules','@judgment-pack','harness')
 assert.deepEqual(installedCopies(root,'@judgment-pack/harness'),[host])
 assert.equal(resolvedFrom(join(root,'node_modules/@judgment-pack/gateway-bridge/dist/index.js'),'@judgment-pack/harness/gatewayReceipt'),
  resolvedFrom(join(root,'consumer.mjs'),'@judgment-pack/harness/gatewayReceipt'))
})

test('a copy nested under the helper is a second copy, and the helper resolves it instead',t=>{
 const root=project({
  'node_modules/@judgment-pack/harness/package.json':manifest('@judgment-pack/harness'),
  'node_modules/@judgment-pack/harness/gatewayReceipt.js':'',
  'node_modules/@judgment-pack/gateway-bridge/package.json':manifest('@judgment-pack/gateway-bridge'),
  'node_modules/@judgment-pack/gateway-bridge/dist/index.js':'',
  'node_modules/@judgment-pack/gateway-bridge/node_modules/@judgment-pack/harness/package.json':manifest('@judgment-pack/harness'),
  'node_modules/@judgment-pack/gateway-bridge/node_modules/@judgment-pack/harness/gatewayReceipt.js':''
 })
 t.after(()=>rmSync(root,{recursive:true,force:true}))
 assert.equal(installedCopies(root,'@judgment-pack/harness').length,2)
 assert.notEqual(resolvedFrom(join(root,'node_modules/@judgment-pack/gateway-bridge/dist/index.js'),'@judgment-pack/harness/gatewayReceipt'),
  resolvedFrom(join(root,'consumer.mjs'),'@judgment-pack/harness/gatewayReceipt'))
})

test('a directory at the harness path that holds another package is not a copy',t=>{
 const root=project({
  'node_modules/@judgment-pack/harness/package.json':manifest('@judgment-pack/harness'),
  'node_modules/tool/package.json':manifest('tool'),
  'node_modules/tool/node_modules/@judgment-pack/harness/package.json':manifest('@judgment-pack/other')
 })
 t.after(()=>rmSync(root,{recursive:true,force:true}))
 assert.deepEqual(installedCopies(root,'@judgment-pack/harness'),[join(root,'node_modules','@judgment-pack','harness')])
})

test('the helper\'s manifest names the harness as its one required peer and lists no dependency',()=>{
 const held={name:'@judgment-pack/gateway-bridge',version:'9.8.7',peerDependencies:{'@judgment-pack/harness':'9.8.7'}}
 checkBridgeManifest(held,'9.8.7')
 // A peer marked optional would let an install hold no harness, or the host's other copy, and still pass.
 for(const meta of [{'@judgment-pack/harness':{optional:true}},{'@judgment-pack/harness':{optional:false}},{}])
  assert.throws(()=>checkBridgeManifest({...held,peerDependenciesMeta:meta},'9.8.7'),/peerDependenciesMeta/)
 assert.throws(()=>checkBridgeManifest({...held,dependencies:{'@judgment-pack/harness':'9.8.7'}},'9.8.7'),/dependencies/)
 assert.throws(()=>checkBridgeManifest({...held,peerDependencies:{'@judgment-pack/harness':'^9.8.7'}},'9.8.7'))
 assert.throws(()=>checkBridgeManifest(held,'9.8.8'))
})
