// The shared handwritten vectors (ADR-0034, tests 1 and 2): the requests the helper sends, byte for byte, and
// each front answer with the refusal it gives. The Go helper reads the same files.
import { readFileSync } from 'node:fs'
import type { ServerResponse } from 'node:http'
import { afterEach, describe, expect, it } from 'vitest'
import { beginGatewayInvocation } from '@judgment-pack/harness/gatewayReceipt'
import { createGatewayBridge, GatewayBridgeRefusal, type CredentialRequest, type GatewayCredentials } from './index.js'
import { AUTHORITY, STATEMENT, execute, fixture } from './testing/fixtures.js'
import { Front, type Seen } from './testing/front.js'

const read = (name: string) => JSON.parse(readFileSync(new URL(`../../contract/testdata/gateway-bridge/${name}`, import.meta.url), 'utf8'))
const requests = read('requests.json')
const answers = read('answers.json')

interface Sent { name: string; purpose: string; method: string; headers: Record<string, string>; body: string }
interface Case { name: string; request: 'initialize' | 'list' | 'call'; status: number; contentType?: string; headers?: Record<string, string>; tools?: string[]; body?: string; bodyParts?: (string | { base64: string })[]; code: string | null; outcome?: string; frontCode?: string; sent?: number }

const fronts: Front[] = []
afterEach(async () => { await Promise.all(fronts.splice(0).map(f => f.close())) })
async function start(tools?: string[]): Promise<Front> {
  const front = await Front.start(await fixture(), tools)
  fronts.push(front)
  return front
}

const admitted = (scope?: string | null) => {
  const controller = new AbortController()
  return { signal: controller.signal, context: beginGatewayInvocation(controller.signal, scope) }
}

function substitute(text: string, values: Record<string, string>): string {
  return text.replace(/\{[a-zA-Z]+\}/g, key => Object.hasOwn(values, key) ? values[key]! : key)
}

function headersOf(seen: Seen): Record<string, string> {
  const out: Record<string, string> = {}
  for (let at = 0; at < seen.raw.length; at += 2) {
    const name = seen.raw[at]!.toLowerCase()
    expect(Object.hasOwn(out, name), `${name} sent once`).toBe(false)
    out[name] = seen.raw[at + 1]!
  }
  return out
}

function compare(seen: Seen, want: Sent | { method: string; headers: Record<string, string>; body: string }, values: Record<string, string>): void {
  expect(seen.method).toBe(want.method)
  expect(seen.path).toBe('/mcp')
  expect(seen.body).toBe(substitute(want.body, values))
  const sent = headersOf(seen)
  for (const [name, value] of Object.entries(want.headers)) expect(sent[name], name).toBe(substitute(value, values))
  const allowed = new Set([...Object.keys(want.headers), ...requests.platformHeaders as string[]])
  expect(Object.keys(sent).filter(name => !allowed.has(name))).toEqual([])
  for (const name of requests.neverSent as string[]) expect(sent[name]).toBeUndefined()
}

describe('the requests the helper sends', () => {
  it('sends the sequence byte for byte: initialize, its notification, a listing, a call and the end', async () => {
    const front = await start()
    const asked: CredentialRequest[] = []
    const bearers: string[] = []
    const bridge = await createGatewayBridge({ endpoint: front.url, source: { id: 'tickets', trust: 'connected' }, pin: front.fixture.pin(requests.pin.tools), credentials: request => { asked.push(request); const bearer = `synthetic-bearer-${asked.length}`; bearers.push(bearer); return { bearer } } })
    await bridge.currentDescriptorSnapshot()
    const { signal, context } = admitted()
    const call = requests.sequence.find((s: Sent) => s.name === 'call')
    await execute(bridge, 'query')(structuredClone(call.arguments), signal, 'call-1')
    await bridge.close()
    expect(front.seen).toHaveLength(requests.sequence.length)
    expect(asked.map(r => r.purpose)).toEqual(requests.sequence.map((s: Sent) => s.purpose))
    requests.sequence.forEach((want: Sent, at: number) => {
      compare(front.seen[at]!, want, { '{bearer}': bearers[at]!, '{session}': 'session-0001', '{receiptSession}': context.receiptSession, '{snapshot}': front.fixture.snapshot })
      expect(asked[at]).toEqual({ purpose: want.purpose, url: front.url, method: want.method, ...(want.purpose === 'call' ? { tool: 'query', callId: 'call-1' } : {}) })
    })
  })

  it('sends a delegated call\'s three headers byte for byte, and none on initialize or the listing', async () => {
    const front = await start()
    const delegated = requests.delegated
    const bearers: string[] = []
    // The callback answers the delegation for every request; only the call carries it.
    const credentials = (): GatewayCredentials => { const bearer = `synthetic-bearer-${bearers.length + 1}`; bearers.push(bearer); return { bearer, delegation: { ...delegated.credentials } } }
    const bridge = await createGatewayBridge({ endpoint: front.url, source: { id: 'tickets', trust: 'connected' }, pin: front.fixture.pin(requests.pin.tools), credentials })
    await bridge.currentDescriptorSnapshot()
    const { signal, context } = admitted('scope-a')
    await execute(bridge, 'query')(structuredClone(delegated.arguments), signal)
    expect(front.methods()).toEqual(['initialize', 'notifications/initialized', 'tools/list', 'tools/call'])
    for (const seen of front.seen.slice(0, 3)) {
      for (const name of ['delegation-authorization', 'dpop', 'delegation-chain']) expect(seen.headers[name]).toBeUndefined()
    }
    compare(front.seen[3]!, { method: 'POST', headers: delegated.headers, body: delegated.body }, { '{bearer}': bearers[3]!, '{session}': 'session-0001', '{receiptSession}': context.receiptSession, '{snapshot}': front.fixture.snapshot })
    expect(Buffer.from(front.seen[3]!.headers['delegation-chain'] as string, 'base64url').toString('utf8')).toBe(delegated.credentials.chain)
  })
})

function serve(c: Case, seen: Seen, response: ServerResponse, front: Front): void {
  const values = { '{id}': String(seen.json?.id), '{snapshot}': front.fixture.snapshot, '{statement}': STATEMENT, '{authority}': AUTHORITY, '{session}': String(seen.json?.params?._meta?.['io.judgment-pack/session']) }
  const body = c.bodyParts === undefined ? Buffer.from(substitute(c.body!, values), 'utf8') : Buffer.concat(c.bodyParts.map(part => typeof part === 'string' ? Buffer.from(substitute(part, values), 'utf8') : Buffer.from(part.base64, 'base64')))
  const headers: Record<string, string> = { ...(c.contentType === undefined ? {} : { 'content-type': c.contentType }), ...c.headers }
  if (c.request === 'initialize' && c.status === 200 && c.headers?.['mcp-session-id'] !== undefined) front.sessions.add(c.headers['mcp-session-id'])
  response.writeHead(c.status, headers)
  response.end(body)
}

describe('each front answer and the refusal it gives', () => {
  expect(answers.cases.length).toBeGreaterThan(80)
  for (const c of answers.cases as Case[]) {
    it(`${c.request}: ${c.name}`, async () => {
      const front = await start(c.tools)
      front.on(c.request, (seen, response) => serve(c, seen, response, front))
      const bridge = await createGatewayBridge({ endpoint: front.url, source: { id: 'tickets', trust: 'connected' }, pin: front.fixture.pin(c.tools), credentials: () => ({ bearer: 'synthetic-bearer' }) })
      const run = c.request === 'call' ? execute(bridge, c.tools?.[0] ?? 'query')({ id: 7 }, admitted().signal) : bridge.currentDescriptorSnapshot()
      if (c.code === null) {
        await expect(run).resolves.toBeDefined()
      } else {
        const error = await run.then(() => undefined, (e: unknown) => e)
        expect(error).toBeInstanceOf(GatewayBridgeRefusal)
        const refusal = error as GatewayBridgeRefusal
        expect({ code: refusal.code, outcome: refusal.outcome, frontCode: refusal.frontCode }).toEqual({ code: c.code, outcome: c.outcome, frontCode: c.frontCode })
        expect(refusal.failure.outcome).toBe(c.outcome)
      }
      // An answer is followed by the request sent again only where the vector says so: an observation's second
      // listing after a passing failure.
      const method = { initialize: 'initialize', list: 'tools/list', call: 'tools/call' }[c.request]
      expect(front.methods().filter(m => m === method)).toHaveLength(c.sent ?? 1)
    })
  }
})
