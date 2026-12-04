import assert from 'node:assert/strict'
import {resolve} from 'node:path'
import test from 'node:test'
import {fileURLToPath} from 'node:url'
import {inventoryUndici,requireFixedUndici,undiciBehaviorTests} from '../packages/harness/scripts/undici-controls.mjs'

const root=process.env.UNDICI_PROBE_ROOT??fileURLToPath(new URL('..',import.meta.url))
const inventory=inventoryUndici(resolve(root))
for(const copy of inventory.copies)undiciBehaviorTests(test,copy)

test('Undici graph: all installed runtime and dev copies have compatible fixed resolutions',()=>requireFixedUndici(inventory))
test('Undici graph: a fixed root cannot hide an affected nested copy',()=>{
 assert.throws(()=>requireFixedUndici({copies:[{location:'root',version:'8.14.1'},{location:'nested',version:'7.29.0'}],owners:[]}),/unverified Undici copy/)
})
test('Undici graph: a fixed incompatible major cannot satisfy an owner',()=>{
 assert.throws(()=>requireFixedUndici({copies:[{location:'root',version:'8.14.1'}],owners:[{owner:'fixture-provider',range:'^7.29.0',undiciVersion:'8.14.1'}]}),/incompatible Undici owner/)
})
test('Undici graph: the superseded 7.30.1, 7.30.2, 8.12.2 and 8.12.4 releases are refused',()=>{
 for(const version of ['7.30.1','7.30.2','8.12.2','8.12.4']){
  assert.throws(()=>requireFixedUndici({copies:[{location:'root',version}],owners:[]}),{message:`unverified Undici copy: root@${version}`})
  assert.throws(()=>requireFixedUndici({copies:[{location:'root',version:'7.30.5'}],owners:[{owner:'fixture-provider',range:'^7.29.0',undiciVersion:version}]}),
   {message:`affected owner resolution: fixture-provider@${version}`})
 }
})
test('Undici graph: the patched 7.30.5 and 8.14.1 releases are accepted for compatible owners',()=>{
 requireFixedUndici({copies:[{location:'nested',version:'7.30.5'},{location:'root',version:'8.14.1'}],
  owners:[{owner:'fixture-provider',range:'^7.29.0',undiciVersion:'7.30.5'},{owner:'fixture-dom',range:'^8.10.2',undiciVersion:'8.14.1'}]})
})
