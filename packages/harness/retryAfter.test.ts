import {describe,it,expect} from 'vitest'
import retryAfter from '../../contract/fixtures/failures/retry-after.json'
import {normalizeFailure} from './failures'

// agent#455: the Retry-After a failure carries is read by one rule in Go and TypeScript, from handwritten cases both read
// (contract/fixtures/failures/retry-after.json): seconds, never more than a day, or an HTTP date in the three forms Go's
// http.ParseTime reads, as GMT; anything else gives no retryAt.
describe('Retry-After',()=>{
 for(const row of retryAfter.cases)it(row.name,()=>{
  const headers=new Headers();if('retryAfter' in row)headers.set('retry-after',String(row.retryAfter))
  const value=normalizeFailure({statusCode:429,responseHeaders:headers},'model',Date.parse(retryAfter.now))
  if(row.retryAt===null)expect(value.retryAt).toBeUndefined();else expect(value.retryAt).toBe(row.retryAt)
 })
})
