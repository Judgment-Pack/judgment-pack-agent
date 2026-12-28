// The helper against a scripted front on a loopback port (ADR-0034, tests 3 to 9). No installed program is
// launched and nothing leaves the loopback interface. Every credential is a synthetic canary.
import { readFileSync } from 'node:fs'
import type { ServerResponse } from 'node:http'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { beginGatewayInvocation } from '@judgment-pack/harness/gatewayReceipt'
import { declareSources, dispatchAdmission, SourceGate, toolListDigest } from '@judgment-pack/harness/toolSources'
import { openPrincipal } from '@judgment-pack/harness/principal'
import { CONTEXT_DEFAULTS } from '@judgment-pack/harness/context/policy'
import { GateViolation } from '@judgment-pack/harness/toolGate'
import type { HostTool, McpToolResult } from '@judgment-pack/harness/engine'
import type { SourceFigures } from '@judgment-pack/harness/execution/state'
import {
  BEARER_BYTES, CALL_ANSWER_BYTES, CHAIN_ENCODED_BYTES, DELEGATION_AUTHORIZATION_BYTES, GATEWAY_BRIDGE_VERSION, INITIALIZE_ANSWER_BYTES, LIST_ANSWER_BYTES, MESSAGE_BYTES, PROOF_BYTES,
  createGatewayBridge, GatewayBridgeRefusal, type CredentialRequest, type GatewayBridgeOptions, type GatewayCredentials, type GatewayCredentialsCallback
} from './index.js'
import { ARTIFACT, BINDING, STATEMENT, callResult, envelope, execute, fixture, listed, type Fixture } from './testing/fixtures.js'
import { Front, answer, rpc, type Seen } from './testing/front.js'

const CANARY = 'canary-bearer-5f1e0c'
const fronts: Front[] = []
afterEach(async () => { await Promise.all(fronts.splice(0).map(f => f.close())) })
async function start(tools?: string[], f?: Fixture, host?: string): Promise<Front> {
  const front = await Front.start(f ?? await fixture(), tools, host)
  fronts.push(front)
  return front
}

interface Made { bridge: Awaited<ReturnType<typeof createGatewayBridge>>; asked: CredentialRequest[] }
async function make(front: Front, options: Partial<GatewayBridgeOptions> = {}): Promise<Made> {
  const asked: CredentialRequest[] = []
  const given = options.credentials
  const credentials: GatewayCredentialsCallback = (request, signal) => { asked.push(request); return given ? given(request, signal) : { bearer: `synthetic-bearer-${asked.length}` } }
  const bridge = await createGatewayBridge({ endpoint: front.url, source: { id: 'tickets', trust: 'connected' }, pin: front.fixture.pin(front.tools), ...options, credentials })
  return { bridge, asked }
}

const admitted = (scope?: string | null) => {
  const controller = new AbortController()
  return { signal: controller.signal, controller, context: beginGatewayInvocation(controller.signal, scope) }
}

async function refused(work: Promise<unknown> | (() => unknown)): Promise<GatewayBridgeRefusal> {
  let error: unknown
  try { await (typeof work === 'function' ? work() : work) } catch (e) { error = e }
  expect(error).toBeInstanceOf(GatewayBridgeRefusal)
  return error as GatewayBridgeRefusal
}

const calls = (front: Front) => front.seen.filter(s => s.json?.method === 'tools/call')

function gateFor(tool: HostTool) {
  return declareSources([tool], []).then(admittedSources => {
    const rows: SourceFigures[] = []
    const gate = new SourceGate(admittedSources.entries, admittedSources.sources, CONTEXT_DEFAULTS, 'marker', (name, detail) => new GateViolation(name, detail), () => rows)
    return { gate, offered: admittedSources.hostTools[0]!, rows, withheld: admittedSources.withheld }
  })
}

describe('a run through a session (test 3)', () => {
  it('returns the front\'s result, which the package verifies, and records the receipt\'s signature', async () => {
    const front = await start()
    const { bridge } = await make(front)
    const { gate, offered } = await gateFor(bridge.tools[0]!)
    const out = await gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-1') as McpToolResult
    // The model is shown the signed artifact, not the envelope.
    expect(out.content).toEqual(ARTIFACT.content)
    const event = gate.decorate({ type: 'tool_result', callId: 'call-1', name: offered.name, isError: false, text: '' })
    expect(event.type === 'tool_result' && event.source?.receipt).toBe(front.envelopes[0]!.receipt.signature)
    // The call named, as its receipt session, the session the package drew; the receipt was signed in it.
    expect(calls(front)[0]!.json!.params._meta['io.judgment-pack/session']).toBe(front.envelopes[0]!.session)
  })

  it('carries a result with an added receipt member untouched, and the package withholds it', async () => {
    const front = await start()
    front.on('call', (seen, response) => {
      const signed = envelope(front.fixture, 'query', seen.json!.params.arguments, seen.json!.params._meta['io.judgment-pack/session'])
      answer(response, 200, rpc(seen, { ...callResult(signed), receipt: (signed.receipt as { signature: string }).signature }))
    })
    const { bridge } = await make(front)
    const { signal } = admitted()
    const direct = await execute(bridge, 'query')({ id: 7 }, signal) as Record<string, unknown>
    expect(typeof direct.receipt).toBe('string')
    const { gate, offered } = await gateFor(bridge.tools[0]!)
    await expect(gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-2')).rejects.toThrow()
  })

  it('declares each authorized tool as the approved snapshot holds it', async () => {
    const front = await start(['query', 'sibling'])
    const { bridge, asked } = await make(front)
    expect(bridge.tools.map(t => [t.name, t.description, t.taxonomy])).toEqual([['query', 'Reads one ticket.', { operation: 'read', effect: 'read-external' }], ['sibling', '', { operation: 'read', effect: 'read-external', experimental: true }]])
    expect(bridge.tools[0]!.inputSchema).toEqual({ type: 'object', properties: { id: { type: 'integer' } }, required: ['id'] })
    expect(bridge.source.kind).toBe('gateway')
    expect(bridge.source.toolListDigest).toBe(front.fixture.snapshot)
    expect(asked).toEqual([])
    expect(front.seen).toEqual([])
  })

  it('runs a call only through its own declarations, each on the source that carries gatewayReceipt', async () => {
    const front = await start(['query', 'sibling'])
    const { bridge } = await make(front)
    // No executor apart from the declarations: nothing a host could declare on a source without gatewayReceipt.
    expect(Object.isFrozen(bridge)).toBe(true)
    expect(Reflect.ownKeys(bridge).sort()).toEqual(['close', 'currentDescriptorSnapshot', 'source', 'tools'])
    expect('execute' in bridge).toBe(false)
    expect(Object.isFrozen(bridge.tools)).toBe(true)
    expect(Object.isFrozen(bridge.source)).toBe(true)
    expect(bridge.source.gatewayReceipt).toBeDefined()
    for (const tool of bridge.tools) expect([tool.name, tool.source]).toEqual([tool.name, bridge.source])
    for (const value of [bridge.close, bridge.currentDescriptorSnapshot]) expect(value.length).toBe(0)
    expect(front.seen).toEqual([])
  })

  // A host that copies a declaration's execute onto a source of its own without gatewayReceipt gets no gateway context
  // for the call, delegated or not, so the helper sends nothing and no result of it reaches the run unverified. Under a
  // chain bound to a scope identifier the package refuses the source before the call; otherwise the helper refuses it.
  const scopeVectors = JSON.parse(readFileSync(new URL('../../contract/vectors/principal/scope-binding.json', import.meta.url), 'utf8'))
  for (const [chain, kind, fixed] of [['none', 'gateway', undefined], ['none', 'custom', undefined], ['unbound-root', 'gateway', undefined], ['bound-root', 'gateway', 'scope-a']] as const) {
    it(`gives no call of an executor lifted onto a ${kind} source without gatewayReceipt a gateway context (delegation: ${chain})`, async () => {
      const front = await start()
      const { bridge, asked } = await make(front, { credentials: request => ({ bearer: 'synthetic-bearer', ...(request.purpose === 'call' && chain !== 'none' ? { delegation: { authorization: 'DPoP synthetic-credential', chain: '{"links":[]}' } } : {}) }) })
      const own = bridge.tools[0]!
      const described = { name: own.name, description: own.description, inputSchema: own.inputSchema, taxonomy: own.taxonomy }
      const source = { kind, id: 'mine', trust: 'connected', verifyReceipt: () => true, toolListDigest: await toolListDigest([described] as never), ...(kind === 'gateway' ? { gatewayScope: { authority: 'gateway:test', source: 'tickets/live', ...(fixed === undefined ? {} : { scope: fixed }) } } : {}) }
      const lifted: HostTool = { ...described, execute: own.execute, source: source as HostTool['source'] }
      const declared = await declareSources([lifted], [])
      const rows: SourceFigures[] = []
      const gate = new SourceGate(declared.entries, declared.sources, CONTEXT_DEFAULTS, 'marker', (name, detail) => new GateViolation(name, detail), () => rows)
      if (chain !== 'none') {
        const statement = scopeVectors.statements.find((s: { name: string }) => s.name === chain).chain
        gate.usePrincipal(await openPrincipal({ chain: JSON.stringify(statement), keys: scopeVectors.keys, software: scopeVectors.software, audience: scopeVectors.audience, clock: () => Date.parse('2026-10-30T01:00:00.000Z'), admission: () => ({ admission: 'admit' }) } as never))
      }
      const offered = declared.hostTools[0]!
      const outcome = await gate.call(offered, { id: 7 }, new AbortController().signal, async (args, signal) => { await dispatchAdmission(signal)?.(); return offered.execute(args, signal) }).then(() => undefined, (error: unknown) => error)
      if (chain === 'bound-root') expect(outcome).toBeInstanceOf(GateViolation)
      else expect([(outcome as GatewayBridgeRefusal).code, (outcome as GatewayBridgeRefusal).outcome]).toEqual(['not-admitted', 'not-started'])
      expect([front.seen, asked]).toEqual([[], []])
    })
  }
})

describe('credentials (test 4)', () => {
  it('asks the callback once for each request, and two calls carry two tokens', async () => {
    const front = await start()
    const { bridge, asked } = await make(front)
    const { signal } = admitted()
    await execute(bridge, 'query')({ id: 1 }, signal)
    await execute(bridge, 'query')({ id: 2 }, signal)
    expect(asked.map(r => r.purpose)).toEqual(['initialize', 'initialized', 'call', 'call'])
    expect(front.seen.map(s => s.headers.authorization)).toEqual(['Bearer synthetic-bearer-1', 'Bearer synthetic-bearer-2', 'Bearer synthetic-bearer-3', 'Bearer synthetic-bearer-4'])
  })

  it('hands the callback the endpoint text byte for byte, never a normalized URL', async () => {
    const front = await start()
    const text = front.url.replace('/mcp', '/x/../mcp')
    const { bridge, asked } = await make(front, { endpoint: text })
    await bridge.currentDescriptorSnapshot()
    expect(asked.map(r => r.url)).toEqual([text, text, text])
    expect(front.seen.map(s => s.path)).toEqual(['/mcp', '/mcp', '/mcp'])
  })

  it('refuses a throwing callback without its text, and sends nothing', async () => {
    const front = await start()
    const { bridge } = await make(front, { credentials: () => { throw new Error(`no token: ${CANARY}`) } })
    const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted().signal))
    expect([refusal.code, refusal.outcome]).toEqual(['credentials-unavailable', 'not-started'])
    expect(JSON.stringify([refusal.message, refusal.failure, refusal.stack, String(refusal)])).not.toContain(CANARY)
    expect(refusal.cause).toBeUndefined()
    expect(front.seen).toEqual([])
  })

  it('refuses a callback that overruns the call\'s deadline, and sends nothing of the call', async () => {
    const front = await start()
    let ask = 0
    const { bridge } = await make(front, { credentials: request => request.purpose === 'call' ? new Promise<GatewayCredentials>(() => undefined) : { bearer: `synthetic-bearer-${++ask}` } })
    const { signal, controller } = admitted()
    setTimeout(() => controller.abort(), 50)
    const refusal = await refused(execute(bridge, 'query')({ id: 7 }, signal))
    expect([refusal.code, refusal.outcome]).toEqual(['credentials-unavailable', 'not-started'])
    expect(calls(front)).toEqual([])
  })

  it('shows no canary token in any error, event, record, log line or output', async () => {
    const written: string[] = []
    const spies = [
      ...(['log', 'info', 'warn', 'error', 'debug', 'trace'] as const).map(name => vi.spyOn(console, name)),
      vi.spyOn(process.stdout, 'write').mockImplementation((chunk: unknown) => { written.push(String(chunk)); return true }),
      vi.spyOn(process.stderr, 'write').mockImplementation((chunk: unknown) => { written.push(String(chunk)); return true })
    ]
    try {
      const seen: unknown[] = []
      const answers: ((seen: any, response: any) => void)[] = [
        (_s, r) => answer(r, 401, { error: 'unauthenticated', code: 'unauthenticated' }),
        (_s, r) => answer(r, 200, 'not json'),
        (_s, r) => { r.writeHead(307, { location: 'https://elsewhere.example/mcp' }); r.end() },
        (s, r) => answer(r, 200, { jsonrpc: '2.0', id: s.json.id, error: { code: -32602, message: `bad ${CANARY}` } }),
        (s, r) => answer(r, 200, rpc(s, { isError: true, content: [{ type: 'text', text: CANARY }], structuredContent: { status: 401, error: CANARY, code: 'signer_refused' } })),
        (_s, r) => answer(r, 404, { error: CANARY, code: 'no_route' })
      ]
      for (const respond of answers) {
        const front = await start()
        front.on('call', respond)
        const delegation = { authorization: `DPoP ${CANARY}`, proof: CANARY, chain: JSON.stringify({ token: CANARY }) }
        const { bridge } = await make(front, { credentials: () => ({ bearer: CANARY }) })
        const delegated = await make(front, { credentials: request => ({ bearer: CANARY, ...(request.purpose === 'call' ? { delegation } : {}) }) })
        const { gate, offered, rows } = await gateFor(bridge.tools[0]!)
        const events: unknown[] = []
        try { await gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-1') } catch (error) { seen.push(error, String(error), (error as Error).stack, (error as { failure?: unknown }).failure) }
        try { await execute(delegated.bridge, 'query')({ id: 7 }, admitted('scope-a').signal) } catch (error) { seen.push(error, String(error), (error as Error).stack, (error as { failure?: unknown }).failure) }
        events.push(gate.decorate({ type: 'tool_result', callId: 'call-1', name: offered.name, isError: true, text: '' }))
        seen.push(events, rows, bridge.source)
        // Each answer reached the front once from each helper, and was refused there.
        expect(calls(front)).toHaveLength(2)
      }
      const failing = await start()
      const { bridge } = await make(failing, { credentials: () => { throw new Error(CANARY) } })
      try { await bridge.currentDescriptorSnapshot() } catch (error) { seen.push(error, String(error), (error as Error).stack) }
      const text = seen.map(value => value instanceof Error ? JSON.stringify({ message: value.message, stack: value.stack, own: { ...value } }) : JSON.stringify(value) ?? String(value)).join('\n')
      expect(text).not.toContain(CANARY)
      expect(written.join('')).not.toContain(CANARY)
      for (const spy of spies.slice(0, 6)) expect(spy).not.toHaveBeenCalled()
    } finally {
      for (const spy of spies) spy.mockRestore()
    }
  })

  it('sends no token it finds in the environment', async () => {
    const names = ['GATEWAY_TOKEN', 'MCP_TOKEN', 'JP_GATEWAY_BEARER', 'AUTHORIZATION', 'BEARER_TOKEN']
    const earlier = names.map(name => process.env[name])
    for (const name of names) process.env[name] = `env-${CANARY}`
    try {
      const front = await start()
      const { bridge } = await make(front)
      await bridge.currentDescriptorSnapshot()
      await execute(bridge, 'query')({ id: 7 }, admitted().signal)
      await bridge.close()
      expect(front.seen.length).toBe(5)
      expect(JSON.stringify(front.seen.map(s => [s.raw, s.body, s.path]))).not.toContain(CANARY)
    } finally {
      names.forEach((name, at) => { if (earlier[at] === undefined) delete process.env[name]; else process.env[name] = earlier[at] })
    }
  })

  it('follows no redirect: the server it names sees nothing', async () => {
    const elsewhere = await start()
    for (const kind of ['initialize', 'call'] as const) {
      for (const status of [301, 302, 303, 307, 308]) {
        const front = await start()
        front.on(kind, (_seen, response) => { response.writeHead(status, { location: elsewhere.url }); response.end() })
        const { bridge } = await make(front, { credentials: request => ({ bearer: CANARY, ...(request.purpose === 'call' ? { delegation: { authorization: `DPoP ${CANARY}`, chain: '{}' } } : {}) }) })
        const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted('scope-a').signal))
        expect([kind, status, refusal.code, refusal.outcome]).toEqual([kind, status, 'redirected', 'not-started'])
      }
    }
    expect(elsewhere.seen).toEqual([])
  })

  it('refuses a 300, a 304 and a 3xx with no Location, with no credential in what it throws', async () => {
    const elsewhere = await start()
    const delegation = { authorization: `DPoP ${CANARY}`, proof: CANARY, chain: JSON.stringify({ token: CANARY }) }
    const answers: [string, number, Record<string, string>][] = [
      ['300 with a Location', 300, { location: elsewhere.url }],
      ['300 with no Location', 300, {}],
      ['304', 304, {}],
      ['302 with no Location', 302, {}],
      ['307 with no Location', 307, {}],
      ['399 with no Location', 399, {}]
    ]
    for (const kind of ['initialize', 'call'] as const) {
      for (const [name, status, headers] of answers) {
        const front = await start()
        front.on(kind, (_seen, response) => { response.writeHead(status, headers); response.end() })
        const { bridge } = await make(front, { credentials: request => ({ bearer: CANARY, ...(request.purpose === 'call' ? { delegation } : {}) }) })
        const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted('scope-a').signal))
        expect([kind, name, refusal.code, refusal.outcome]).toEqual([kind, name, 'redirected', 'not-started'])
        const thrown = JSON.stringify({ message: refusal.message, stack: refusal.stack, text: String(refusal), own: { ...refusal }, failure: refusal.failure, cause: refusal.cause })
        expect([kind, name, thrown.includes(CANARY)]).toEqual([kind, name, false])
        // Nothing of the answer is followed: the request it answered was sent once.
        expect(front.methods().filter(m => m === (kind === 'call' ? 'tools/call' : 'initialize'))).toHaveLength(1)
      }
    }
    expect(elsewhere.seen).toEqual([])
  })
})

describe('delegation (test 5)', () => {
  const delegation = (over: Partial<{ authorization: string; proof: string; chain: string }> = {}) => ({ authorization: 'DPoP synthetic-credential', proof: 'synthetic.proof.value', chain: '{"links":[]}', ...over })
  async function delegatedCall(given: unknown, scope: string | null | 'undelegated' = 'scope-a') {
    const front = await start()
    const { bridge } = await make(front, { credentials: request => (request.purpose === 'call' ? given : { bearer: 'synthetic-bearer' }) as GatewayCredentials })
    await bridge.currentDescriptorSnapshot()
    const result = await execute(bridge, 'query')({ id: 7 }, admitted(scope === 'undelegated' ? undefined : scope).signal).then(() => undefined, (e: unknown) => e)
    return { front, result: result as GatewayBridgeRefusal | undefined }
  }

  it('takes each value up to its bound and refuses one past it, sending nothing', async () => {
    const atBound = (bytes: number) => 'x'.repeat(bytes)
    const chainAt = (encoded: number) => 'y'.repeat(encoded * 3 / 4)
    const cases: [string, unknown, string | undefined][] = [
      ['bearer at its bound', { bearer: atBound(BEARER_BYTES), delegation: delegation() }, undefined],
      ['bearer past its bound', { bearer: atBound(BEARER_BYTES + 1), delegation: delegation() }, 'credentials-malformed'],
      ['credential at its bound', { bearer: 'b', delegation: delegation({ authorization: 'DPoP ' + atBound(DELEGATION_AUTHORIZATION_BYTES - 5) }) }, undefined],
      ['credential past its bound', { bearer: 'b', delegation: delegation({ authorization: 'DPoP ' + atBound(DELEGATION_AUTHORIZATION_BYTES - 4) }) }, 'credentials-malformed'],
      ['proof at its bound', { bearer: 'b', delegation: delegation({ proof: atBound(PROOF_BYTES) }) }, undefined],
      ['proof past its bound', { bearer: 'b', delegation: delegation({ proof: atBound(PROOF_BYTES + 1) }) }, 'credentials-malformed'],
      ['chain at its encoded bound', { bearer: 'b', delegation: delegation({ chain: chainAt(CHAIN_ENCODED_BYTES) }) }, undefined],
      ['chain past its encoded bound', { bearer: 'b', delegation: delegation({ chain: chainAt(CHAIN_ENCODED_BYTES) + 'y' }) }, 'credentials-malformed'],
      ['an empty bearer', { bearer: '', delegation: delegation() }, 'credentials-missing'],
      ['an empty credential', { bearer: 'b', delegation: delegation({ authorization: '' }) }, 'credentials-missing'],
      ['a bearer with a space', { bearer: 'a b', delegation: delegation() }, 'credentials-malformed'],
      ['a bearer with a control character', { bearer: 'a\u0001', delegation: delegation() }, 'credentials-malformed'],
      ['a bearer outside ASCII', { bearer: 'café', delegation: delegation() }, 'credentials-malformed'],
      ['a credential with a line break', { bearer: 'b', delegation: delegation({ authorization: 'DPoP a\r\nb' }) }, 'credentials-malformed'],
      ['a credential with a leading space', { bearer: 'b', delegation: delegation({ authorization: ' DPoP a' }) }, 'credentials-malformed'],
      ['a proof with a space', { bearer: 'b', delegation: delegation({ proof: 'a b' }) }, 'credentials-malformed'],
      ['an empty proof', { bearer: 'b', delegation: delegation({ proof: '' }) }, 'credentials-malformed'],
      ['an empty chain', { bearer: 'b', delegation: delegation({ chain: '' }) }, 'credentials-malformed'],
      ['a chain with a lone surrogate', { bearer: 'b', delegation: delegation({ chain: '{"a":"\ud800"}' }) }, 'credentials-malformed'],
      ['a bearer that is not text', { bearer: 7, delegation: delegation() }, 'credentials-unavailable'],
      ['an answer that is not an object', 'token', 'credentials-unavailable'],
      ['a delegation that is not an object', { bearer: 'b', delegation: 'DPoP x' }, 'credentials-unavailable'],
      ['a proof that is not text', { bearer: 'b', delegation: { authorization: 'DPoP x', proof: 1 } }, 'credentials-unavailable'],
      ['an accessor that throws', { bearer: 'b', get delegation() { throw new Error(CANARY) } }, 'credentials-unavailable']
    ]
    for (const [name, given, code] of cases) {
      const { front, result } = await delegatedCall(given)
      expect([name, result?.code, result?.outcome]).toEqual([name, code, code === undefined ? undefined : 'not-started'])
      expect([name, calls(front).length]).toEqual([name, code === undefined ? 1 : 0])
      if (result !== undefined) expect(result.message).not.toContain(CANARY)
    }
  })

  it('sends a proof and a chain only where the callback answered them', async () => {
    const { front } = await delegatedCall({ bearer: 'b', delegation: { authorization: 'Bearer synthetic-credential' } })
    const sent = calls(front)[0]!.headers
    expect([sent['delegation-authorization'], sent.dpop, sent['delegation-chain']]).toEqual(['Bearer synthetic-credential', undefined, undefined])
  })

  it('refuses a delegated run without a delegation, and the reverse, sending nothing', async () => {
    for (const scope of ['scope-a', null] as const) {
      const { front, result } = await delegatedCall({ bearer: 'b' }, scope)
      expect([scope, result?.code, result?.outcome, calls(front).length]).toEqual([scope, 'delegation-missing', 'not-started', 0])
    }
    const { front, result } = await delegatedCall({ bearer: 'b', delegation: delegation() }, 'undelegated')
    expect([result?.code, result?.outcome, calls(front).length]).toEqual(['delegation-unexpected', 'not-started', 0])
  })
})

describe('the pin (test 6)', () => {
  const changes: [string, (f: Fixture) => Record<string, unknown>[]][] = [
    ['a changed snapshot digest', f => [listed(f, 'query', m => { m['io.judgment-pack/descriptorSnapshot'] = 'sha256:' + 'c1'.repeat(32) })]],
    ['a changed statement digest', f => [listed(f, 'query', m => { m['io.judgment-pack/descriptorStatement'] = 'sha256:' + 'c2'.repeat(32) })]],
    ['a changed taxonomy', f => [listed(f, 'query', m => { m.effect = 'act' })]],
    ['a missing tool', () => []],
    ['a listing that names no snapshot', f => [listed(f, 'query', m => { delete m['io.judgment-pack/descriptorSnapshot'] })]]
  ]
  for (const [name, tools] of changes) {
    it(`${name} latches the source for the run, and the next call is refused before the callback is asked`, async () => {
      const front = await start()
      const { bridge, asked } = await make(front)
      const { gate, offered } = await gateFor(bridge.tools[0]!)
      await gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-1')
      front.on('list', (seen, response) => answer(response, 200, rpc(seen, { tools: tools(front.fixture) })))
      await expect(gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-2')).rejects.toThrow()
      const asked1 = asked.filter(r => r.purpose === 'call').length
      // The front serves the approved listing again; the source stays refused, and no call is asked for.
      delete front.handlers.list
      await expect(gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-3')).rejects.toThrow()
      expect(asked.filter(r => r.purpose === 'call').length).toBe(asked1)
      expect(asked1).toBe(1)
      expect(calls(front)).toHaveLength(1)
    })
  }

  it('names the pinned digest in every call', async () => {
    const front = await start()
    const { bridge } = await make(front)
    for (const id of [1, 2, 3]) await execute(bridge, 'query')({ id }, admitted().signal)
    expect(calls(front).map(s => s.json!.params._meta['io.judgment-pack/descriptorSnapshot'])).toEqual([front.fixture.snapshot, front.fixture.snapshot, front.fixture.snapshot])
  })

  it('refuses the front\'s snapshot-not-served tool error and never re-pins', async () => {
    const front = await start()
    front.on('call', (seen, response) => answer(response, 200, rpc(seen, { isError: true, content: [{ type: 'text', text: 'x' }], structuredContent: { session: 's', status: 409, error: 'gone', code: 'descriptor-snapshot-not-served' } })))
    const { bridge } = await make(front)
    const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted().signal))
    expect([refusal.code, refusal.outcome]).toEqual(['snapshot-not-served', 'not-started'])
    expect(front.methods()).toEqual(['initialize', 'notifications/initialized', 'tools/call'])
    // A front now serving a new capture is refused at the next observation: the pin is the one the helper was made with.
    front.on('list', (seen, response) => answer(response, 200, rpc(seen, { tools: [listed(front.fixture, 'query', m => { m['io.judgment-pack/descriptorSnapshot'] = 'sha256:' + 'e1'.repeat(32); m['io.judgment-pack/descriptorStatement'] = 'sha256:' + 'e2'.repeat(32) })] })))
    expect((await refused(bridge.currentDescriptorSnapshot())).code).toBe('snapshot-changed')
    expect(Object.keys(bridge).sort()).toEqual(['close', 'currentDescriptorSnapshot', 'source', 'tools'])
  })

  it('returns the approved bytes, never bytes the front sent', async () => {
    const front = await start()
    const { bridge } = await make(front)
    const bytes = await bridge.currentDescriptorSnapshot()
    expect(Buffer.from(bytes).equals(Buffer.from(front.fixture.bytes))).toBe(true)
    bytes[0] = 0
    expect((await bridge.currentDescriptorSnapshot())[0]).toBe(front.fixture.bytes[0])
  })

  it('refuses at make, with nothing sent, a trust with no descriptor pin for the binding', async () => {
    const front = await start()
    const f = front.fixture
    const trusts = [
      { publicKey: f.trust.publicKey, authority: f.trust.authority },
      { ...f.trust, descriptors: { notes: { approved: [{ ...f.trust.descriptors!.tickets!.run, binding: 'notes@sha256:' + 'a'.repeat(64) }], run: { ...f.trust.descriptors!.tickets!.run, binding: 'notes@sha256:' + 'a'.repeat(64) } } } },
      undefined
    ]
    for (const trust of trusts) {
      const refusal = await refused(make(front, { pin: { ...f.pin(), trust: trust as never } }))
      expect([refusal.code, refusal.outcome]).toEqual(['descriptor-pin-missing', 'not-started'])
    }
    expect(front.seen).toEqual([])
  })

  it('refuses at make a pin that does not hold together, or a tool it does not hold', async () => {
    const front = await start()
    const f = front.fixture
    const run = f.trust.descriptors!.tickets!.run
    const cases: [string, Partial<ReturnType<Fixture['pin']>>, string][] = [
      ['another digest', { digest: 'sha256:' + 'f'.repeat(64) }, 'pin-mismatch'],
      ['bytes not canonical', { snapshot: Uint8Array.from(Buffer.from(' ' + Buffer.from(f.bytes).toString())) }, 'pin-mismatch'],
      ['bytes not bytes', { snapshot: 'x' as never }, 'pin-mismatch'],
      ['an approval of another platform', { approval: { ...f.pin().approval, platform: 'notes' } }, 'pin-mismatch'],
      ['a run capture of another snapshot', { trust: { ...f.trust, descriptors: { tickets: { approved: [{ ...run, snapshot: 'sha256:' + 'c1'.repeat(32) }], run: { ...run, snapshot: 'sha256:' + 'c1'.repeat(32) } } } } }, 'pin-mismatch'],
      ['a trust with no key', { trust: { ...f.trust, publicKey: 'x' } }, 'pin-mismatch'],
      ['a tool the snapshot does not hold', { tools: ['missing'] }, 'tool-not-pinned'],
      ['a tool not read-external', { tools: ['update'] }, 'tool-not-pinned'],
      ['no tools', { tools: [] }, 'tool-not-pinned'],
      ['a tool named twice', { tools: ['query', 'query'] }, 'tool-not-pinned']
    ]
    for (const [name, change, code] of cases) {
      const refusal = await refused(make(front, { pin: { ...f.pin(), ...change } }))
      expect([name, refusal.code, refusal.outcome]).toEqual([name, code, 'not-started'])
    }
    expect(front.seen).toEqual([])
    expect(BINDING.startsWith('tickets@')).toBe(true)
  })

  it('holds its own copy of the pin, whatever the host does to the one it gave', async () => {
    const front = await start()
    const pin = front.fixture.pin()
    const { bridge } = await make(front, { pin })
    pin.trust.descriptors!.tickets!.run.statement = 'sha256:' + 'c2'.repeat(32)
    pin.snapshot[0] = 0
    await bridge.currentDescriptorSnapshot()
    expect(STATEMENT).not.toBe(pin.trust.descriptors!.tickets!.run.statement)
  })
})

describe('failures (test 7)', () => {
  it('refuses a message over 1 MiB with nothing sent, and sends one at the bound', async () => {
    const front = await start()
    const { bridge, asked } = await make(front)
    const { signal, context } = admitted()
    const empty = `{"jsonrpc":"2.0","id":${Number.MAX_SAFE_INTEGER},"method":"tools/call","params":{"name":"tickets.query","arguments":{"pad":""},"_meta":{"io.judgment-pack/session":"${context.receiptSession}","io.judgment-pack/descriptorSnapshot":"${front.fixture.snapshot}"}}}`
    const pad = 'p'.repeat(MESSAGE_BYTES - Buffer.byteLength(empty))
    const refusal = await refused(execute(bridge, 'query')({ pad: pad + 'p' }, signal))
    expect([refusal.code, refusal.outcome]).toEqual(['request-too-large', 'not-started'])
    expect([front.seen.length, asked.length]).toEqual([0, 0])
    await execute(bridge, 'query')({ pad }, signal)
    expect(calls(front)).toHaveLength(1)
    expect((await refused(execute(bridge, 'query')({ big: 1n } as never, signal))).code).toBe('request-too-large')
  })

  const oversized = (bytes: number, streamed: boolean) => (seen: any, response: any) => {
    const head = `{"jsonrpc":"2.0","id":${seen.json.id},"result":{"pad":"`
    const tail = '"}}'
    const body = head + 'p'.repeat(bytes - head.length - tail.length) + tail
    if (!streamed) { answer(response, 200, body, kindHeaders(seen)); return }
    response.writeHead(200, { 'content-type': 'application/json', ...kindHeaders(seen) })
    for (let at = 0; at < body.length; at += 1 << 20) response.write(body.slice(at, at + (1 << 20)))
    response.end()
  }
  const kindHeaders = (seen: any): Record<string, string> => seen.json.method === 'initialize' ? { 'mcp-session-id': 'session-big' } : {}

  for (const streamed of [false, true]) {
    it(`reads each answer to its bound and refuses one past it (${streamed ? 'streamed' : 'with a length'})`, async () => {
      // At the bound the framing is read; past it the answer is dropped unread.
      for (const [kind, bound] of [['initialize', INITIALIZE_ANSWER_BYTES], ['list', LIST_ANSWER_BYTES], ['call', CALL_ANSWER_BYTES]] as const) {
        for (const extra of [0, 1]) {
          if (kind === 'call' && extra === 0) continue
          const front = await start()
          front.on(kind, oversized(bound + extra, streamed))
          if (kind === 'initialize') front.sessions.add('session-big')
          const { bridge } = await make(front)
          const run = kind === 'call' ? execute(bridge, 'query')({ id: 7 }, admitted().signal) : bridge.currentDescriptorSnapshot()
          const refusal = await refused(run)
          const want = extra === 1 ? 'answer-too-large' : kind === 'initialize' ? 'protocol-mismatch' : 'list-malformed'
          expect([kind, extra, refusal.code]).toEqual([kind, extra, want])
          await front.close()
        }
      }
    }, 120_000)
  }

  it('takes a call answer at its bound', async () => {
    const front = await start()
    front.on('call', oversized(CALL_ANSWER_BYTES, false))
    const { bridge } = await make(front)
    const result = await execute(bridge, 'query')({ id: 7 }, admitted().signal) as Record<string, unknown>
    expect(typeof result.pad).toBe('string')
  }, 60_000)

  it('ends a timeout and an abort after sending unknown, with no second request', async () => {
    for (const how of ['timeout', 'abort'] as const) {
      const front = await start()
      front.on('call', () => undefined)
      const { bridge } = await make(front)
      const controller = new AbortController()
      beginGatewayInvocation(controller.signal)
      const sent = new Promise<void>(resolve => { front.on('call', () => resolve()) })
      const run = execute(bridge, 'query')({ id: 7 }, controller.signal)
      await sent
      controller.abort(how === 'timeout' ? new DOMException('deadline', 'TimeoutError') : undefined)
      const refusal = await refused(run)
      expect([how, refusal.code, refusal.outcome]).toEqual([how, 'timeout', 'unknown'])
      expect(calls(front)).toHaveLength(1)
    }
  })

  it('refuses a call outside an admitted invocation, or after close, with nothing sent', async () => {
    const front = await start()
    const { bridge, asked } = await make(front)
    for (const signal of [new AbortController().signal, undefined]) {
      const refusal = await refused(execute(bridge, 'query')({ id: 7 }, signal as never))
      expect([refusal.code, refusal.outcome]).toEqual(['not-admitted', 'not-started'])
    }
    expect([front.seen.length, asked.length]).toEqual([0, 0])
    await bridge.currentDescriptorSnapshot()
    await bridge.close()
    expect(front.methods().at(-1)).toBe('DELETE')
    const count = front.seen.length
    expect((await refused(execute(bridge, 'query')({ id: 7 }, admitted().signal))).code).toBe('not-admitted')
    expect((await refused(bridge.currentDescriptorSnapshot())).code).toBe('not-admitted')
    expect(front.seen.length).toBe(count)
  })

  it('answers a second close with the first one\'s promise, which ends with the session', async () => {
    const front = await start()
    const { bridge, asked } = await make(front)
    await bridge.currentDescriptorSnapshot()
    let release!: () => void
    const held = new Promise<void>(resolve => { release = resolve })
    front.on('end', async (seen, response, self) => { await held; self.profile('end', seen, response) })
    const first = bridge.close()
    const second = bridge.close()
    expect(second).toBe(first)
    release()
    await second
    expect([...front.sessions]).toEqual([])
    expect(front.methods().filter(m => m === 'DELETE')).toHaveLength(1)
    expect(asked.filter(r => r.purpose === 'end')).toHaveLength(1)
  })

  it('ends the session the front opened when close runs during its initialize, and sends no notice after close', async () => {
    // Close runs while the front holds the initialize, or the notice after it; the front then answers as it would, or
    // refuses the notice: the session it opened is ended either way.
    for (const [held, refuse] of [['initialize', false], ['initialized', false], ['initialized', true]] as const) {
      const front = await start()
      let arrived!: () => void, release!: () => void
      const there = new Promise<void>(resolve => { arrived = resolve })
      const answered = new Promise<void>(resolve => { release = resolve })
      front.on(held, async (seen, response, self) => {
        arrived(); await answered
        if (refuse) answer(response, 500, { error: 'synthetic failure' }); else self.profile(held, seen, response)
      })
      const { bridge, asked } = await make(front)
      const observing = bridge.currentDescriptorSnapshot().then(() => undefined, (error: unknown) => error)
      await there
      const closing = bridge.close()
      release()
      await closing
      expect(await observing).toBeInstanceOf(GatewayBridgeRefusal)
      const want = held === 'initialize' ? ['initialize', 'DELETE'] : ['initialize', 'notifications/initialized', 'DELETE']
      expect([held, refuse, front.methods()]).toEqual([held, refuse, want])
      expect([held, refuse, front.seen.at(-1)!.headers['mcp-session-id']]).toEqual([held, refuse, 'session-0001'])
      expect([held, refuse, [...front.sessions]]).toEqual([held, refuse, []])
      expect([held, refuse, asked.map(r => r.purpose)]).toEqual([held, refuse, want.map(m => m === 'DELETE' ? 'end' : m === 'initialize' ? 'initialize' : 'initialized')])
      await front.close()
    }
  })

  it('opens no session after close for a call that meets the unknown-session answer', async () => {
    const front = await start()
    const { bridge } = await make(front)
    await bridge.currentDescriptorSnapshot()
    let arrived!: () => void, release!: () => void
    const there = new Promise<void>(resolve => { arrived = resolve })
    const answered = new Promise<void>(resolve => { release = resolve })
    front.on('call', async (_seen, response) => { arrived(); await answered; answer(response, 404, { error: 'no such session', code: 'transport_session_unknown' }) })
    const calling = execute(bridge, 'query')({ id: 7 }, admitted().signal).then(() => undefined, (error: unknown) => error)
    await there
    await bridge.close()
    release()
    const refusal = await calling as GatewayBridgeRefusal
    expect([refusal.code, refusal.outcome]).toEqual(['not-admitted', 'not-started'])
    expect(front.methods()).toEqual(['initialize', 'notifications/initialized', 'tools/list', 'tools/call', 'DELETE'])
  })

  it('refuses a connection that fails, unknown', async () => {
    const front = await start()
    const { bridge } = await make(front)
    await front.close()
    const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted().signal))
    // The call's own message never left: the connection failed on the session's initialize.
    expect([refusal.code, refusal.outcome]).toEqual(['connection-failed', 'not-started'])
    const second = await start()
    const made = await make(second)
    await made.bridge.currentDescriptorSnapshot()
    second.on('call', (_seen, response) => { response.socket?.destroy() })
    const dropped = await refused(execute(made.bridge, 'query')({ id: 7 }, admitted().signal))
    expect([dropped.code, dropped.outcome]).toEqual(['connection-failed', 'unknown'])
  })

  it('bounds an observation by its own deadline', async () => {
    const front = await start()
    front.on('list', () => undefined)
    const { bridge } = await make(front, { observationMilliseconds: 100 })
    const refusal = await refused(bridge.currentDescriptorSnapshot())
    expect(refusal.code).toBe('timeout')
    for (const milliseconds of [0, 30_001, 1.5]) expect((await refused(make(front, { observationMilliseconds: milliseconds }))).code).toBe('transport-refused')
  })
})

describe('the one resend (test 8)', () => {
  it('sends a call once more in a new session after the front\'s unknown-session answer, with the callback asked again', async () => {
    const front = await start()
    const { bridge, asked } = await make(front)
    await bridge.currentDescriptorSnapshot()
    front.expire()
    const result = await execute(bridge, 'query')({ id: 7 }, admitted().signal) as McpToolResult
    expect(result.structuredContent).toBeDefined()
    expect(front.methods().slice(3)).toEqual(['tools/call', 'initialize', 'notifications/initialized', 'tools/call'])
    const [first, second] = calls(front)
    expect([first!.headers['mcp-session-id'], second!.headers['mcp-session-id']]).toEqual(['session-0001', 'session-0002'])
    expect(first!.headers.authorization).not.toBe(second!.headers.authorization)
    expect(asked.filter(r => r.purpose === 'call')).toHaveLength(2)
    expect(first!.body).toContain('"name":"tickets.query"')
  })

  it('refuses after the one resend, and sends no third', async () => {
    const front = await start()
    front.on('call', (_seen, response) => answer(response, 404, { error: 'no such session', code: 'transport_session_unknown' }))
    const { bridge } = await make(front)
    const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted().signal))
    expect([refusal.code, refusal.outcome]).toEqual(['transport-session-expired', 'not-started'])
    expect(calls(front)).toHaveLength(2)
    expect(front.methods().filter(m => m === 'initialize')).toHaveLength(2)
  })

  it('sends nothing again on a 404 that lacks any part of the front\'s answer', async () => {
    const parts: [string, number, Record<string, string>, unknown][] = [
      ['another status', 410, { 'content-type': 'application/json' }, { code: 'transport_session_unknown' }],
      ['another media type', 404, { 'content-type': 'text/plain' }, { code: 'transport_session_unknown' }],
      ['no media type', 404, {}, { code: 'transport_session_unknown' }],
      ['another code', 404, { 'content-type': 'application/json' }, { code: 'transport_session_required' }],
      ['no code', 404, { 'content-type': 'application/json' }, { error: 'no such session' }],
      ['a code that is not text', 404, { 'content-type': 'application/json' }, { code: 404 }]
    ]
    for (const [name, status, headers, body] of parts) {
      const front = await start()
      front.on('call', (_seen, response) => { response.writeHead(status, headers); response.end(JSON.stringify(body)) })
      const { bridge } = await make(front)
      const refusal = await refused(execute(bridge, 'query')({ id: 7 }, admitted().signal))
      expect([name, refusal.code, refusal.outcome, calls(front).length]).toEqual([name, 'refused-by-front', 'not-started', 1])
    }
    // The request that named no session: initialize, which never meets the answer.
    const front = await start()
    front.on('initialize', (_seen, response) => answer(response, 404, { code: 'transport_session_unknown' }))
    const { bridge } = await make(front)
    expect((await refused(bridge.currentDescriptorSnapshot())).code).toBe('refused-by-front')
    expect(front.methods()).toEqual(['initialize'])
  })

  it('shares one new session among concurrent calls that meet the answer, each sent once more', async () => {
    const front = await start()
    const { bridge } = await make(front)
    await bridge.currentDescriptorSnapshot()
    front.expire()
    const held: (() => void)[] = []
    front.on('initialize', (seen, response) => { held.push(() => { delete front.handlers.initialize; front.profile('initialize', seen, response) }) })
    const runs = [1, 2, 3].map(id => execute(bridge, 'query')({ id }, admitted().signal))
    await vi.waitFor(() => expect(calls(front)).toHaveLength(3))
    await vi.waitFor(() => expect(held).toHaveLength(1))
    held[0]!()
    await Promise.all(runs)
    expect(front.methods().filter(m => m === 'initialize')).toHaveLength(2)
    expect(calls(front)).toHaveLength(6)
    expect(calls(front).slice(3).map(s => s.headers['mcp-session-id'])).toEqual(['session-0002', 'session-0002', 'session-0002'])
    expect(calls(front).slice(3).map(s => s.json!.params.arguments.id).sort()).toEqual([1, 2, 3])
  })

  it('sends a listing once more in a new session', async () => {
    const front = await start()
    const { bridge } = await make(front)
    await bridge.currentDescriptorSnapshot()
    front.expire()
    await bridge.currentDescriptorSnapshot()
    expect(front.methods()).toEqual(['initialize', 'notifications/initialized', 'tools/list', 'tools/list', 'initialize', 'notifications/initialized', 'tools/list'])
  })
})

describe('a listing that fails for a passing reason (note of 2026-12-28)', () => {
  const lists = (front: Front) => front.seen.filter(s => s.json?.method === 'tools/list')
  type Fail = (seen: Seen, response: ServerResponse, front: Front) => void
  // Each passing failure of a first listing, with the refusal it gives when the second fails the same way.
  const passing: [string, Fail, string, string][] = [
    ['a 503 that names the busy front', (_s, r) => answer(r, 503, { error: 'full', code: 'front_full' }), 'busy', 'not-started'],
    ['a 503 with no code', (_s, r) => answer(r, 503, { error: 'unavailable' }), 'malformed-answer', 'unknown'],
    ['a 429', (_s, r) => answer(r, 429, { error: 'slow down' }), 'refused-by-front', 'not-started'],
    ['a 401', (_s, r) => answer(r, 401, { error: 'unauthenticated', code: 'unauthenticated' }), 'unauthenticated', 'not-started'],
    ['a dropped connection', (_s, r) => { r.socket?.destroy() }, 'connection-failed', 'unknown']
  ]
  const once = (front: Front, fail: Fail) => {
    let first = true
    front.on('list', (seen, response, self) => { if (first) { first = false; fail(seen, response, self) } else self.profile('list', seen, response) })
  }

  const firsts: [string, Fail][] = [...passing.map(([name, fail]): [string, Fail] => [name, fail]), ['a listing that does not answer within its share of the bound', () => undefined]]
  for (const [name, fail] of firsts) {
    it(`lists once more after ${name}, with the callback asked again, and takes the second answer`, async () => {
      const front = await start()
      once(front, fail)
      const { bridge, asked } = await make(front, { observationMilliseconds: 1_000 })
      expect(await bridge.currentDescriptorSnapshot()).toEqual(Uint8Array.from(front.fixture.bytes))
      expect(lists(front)).toHaveLength(2)
      expect(asked.filter(r => r.purpose === 'list')).toHaveLength(2)
      const [one, two] = lists(front)
      expect(one!.headers.authorization).not.toBe(two!.headers.authorization)
      expect(two!.headers.authorization).toBe(`Bearer synthetic-bearer-${asked.length}`)
    })
  }

  it('opens the session once more after a passing failure of its initialize', async () => {
    const front = await start()
    let first = true
    front.on('initialize', (seen, response, self) => { if (first) { first = false; answer(response, 503, { error: 'full', code: 'sessions_full' }) } else self.profile('initialize', seen, response) })
    const { bridge, asked } = await make(front)
    await bridge.currentDescriptorSnapshot()
    expect(front.methods()).toEqual(['initialize', 'initialize', 'notifications/initialized', 'tools/list'])
    expect(asked.filter(r => r.purpose === 'initialize')).toHaveLength(2)
  })

  for (const [name, fail, code, outcome] of passing) {
    it(`refuses as before when the second listing meets ${name} too, and sends no third`, async () => {
      const front = await start()
      front.on('list', fail)
      const { bridge } = await make(front)
      const refusal = await refused(bridge.currentDescriptorSnapshot())
      expect([refusal.code, refusal.outcome]).toEqual([code, outcome])
      expect(lists(front)).toHaveLength(2)
    })
  }

  const final: [string, Fail, string][] = [
    ['a 403', (_s, r) => answer(r, 403, { error: 'forbidden', code: 'forbidden' }), 'forbidden'],
    ['another 4xx', (_s, r) => answer(r, 400, { error: 'bad request' }), 'refused-by-front'],
    ['a 404 that is not the unknown-session answer', (_s, r) => answer(r, 404, { error: 'not found', code: 'not_found' }), 'refused-by-front'],
    ['a 500', (_s, r) => answer(r, 500, { error: 'failed' }), 'malformed-answer'],
    ['a redirect to the same endpoint', (_s, r) => { r.writeHead(307, { location: '/mcp' }); r.end() }, 'redirected'],
    ['a listing that is not JSON', (_s, r) => { r.writeHead(200, { 'content-type': 'text/plain' }); r.end('tools') }, 'malformed-answer'],
    ['a JSON-RPC error', (s, r) => answer(r, 200, { jsonrpc: '2.0', id: s.json?.id, error: { code: -32602, message: 'invalid' } }), 'rpc-error'],
    ['a listing that names another snapshot', (s, r, self) => answer(r, 200, rpc(s, { tools: [listed(self.fixture, 'query', m => { m['io.judgment-pack/descriptorSnapshot'] = 'sha256:' + 'c1'.repeat(32) })] })), 'snapshot-changed']
  ]
  for (const [name, fail, code] of final) {
    it(`sends no second listing after ${name}`, async () => {
      const front = await start()
      front.on('list', fail)
      const { bridge } = await make(front)
      expect((await refused(bridge.currentDescriptorSnapshot())).code).toBe(code)
      expect(lists(front)).toHaveLength(1)
    })
  }

  it('compares the second answer as it would a first: a changed listing is refused', async () => {
    const front = await start()
    front.on('list', (seen, response) => lists(front).length === 1 ? answer(response, 503, { error: 'unavailable' }) : answer(response, 200, rpc(seen, { tools: [listed(front.fixture, 'query', m => { m.effect = 'act' })] })))
    const { bridge } = await make(front)
    expect((await refused(bridge.currentDescriptorSnapshot())).code).toBe('taxonomy-changed')
    expect(lists(front)).toHaveLength(2)
  })

  it('counts the one resend after an unknown session as the second listing', async () => {
    // The unknown session first, then a passing failure: no third listing.
    const front = await start()
    const { bridge } = await make(front)
    await bridge.currentDescriptorSnapshot()
    front.expire()
    front.on('list', (seen, response, self) => lists(front).length === 2 ? self.profile('list', seen, response) : answer(response, 503, { error: 'unavailable' }))
    expect((await refused(bridge.currentDescriptorSnapshot())).code).toBe('malformed-answer')
    expect(lists(front)).toHaveLength(3)
    // A passing failure first, then the unknown session: refused as after the one resend.
    const second = await start()
    const made = await make(second)
    await made.bridge.currentDescriptorSnapshot()
    second.on('list', (seen, response, self) => { if (lists(second).length === 2) { second.expire(); answer(response, 503, { error: 'unavailable' }) } else self.profile('list', seen, response) })
    const refusal = await refused(made.bridge.currentDescriptorSnapshot())
    expect([refusal.code, refusal.outcome]).toEqual(['transport-session-expired', 'not-started'])
    expect(lists(second)).toHaveLength(3)
  })

  it('holds the two listings within the observation\'s one bound', async () => {
    const front = await start()
    front.on('list', () => undefined)
    const { bridge } = await make(front, { observationMilliseconds: 1_000 })
    const started = performance.now()
    const refusal = await refused(bridge.currentDescriptorSnapshot())
    const took = performance.now() - started
    expect([refusal.code, refusal.outcome]).toEqual(['timeout', 'unknown'])
    expect(lists(front)).toHaveLength(2)
    // The first listing has half the bound and the second what is left: the two end with the bound.
    expect(took).toBeGreaterThanOrEqual(950)
    expect(took).toBeLessThan(1_400)
  })

  it('waits the time the front names, up to the cap, and gives up at once where no time would be left', async () => {
    const front = await start()
    const at: number[] = []
    front.on('list', (seen, response, self) => { at.push(performance.now()); if (at.length === 1) answer(response, 503, { error: 'unavailable' }, { 'retry-after': '3600' }); else self.profile('list', seen, response) })
    const { bridge } = await make(front, { observationMilliseconds: 5_000 })
    await bridge.currentDescriptorSnapshot()
    expect(at[1]! - at[0]!).toBeGreaterThanOrEqual(950)
    expect(at[1]! - at[0]!).toBeLessThan(2_500)
    // A wait that would leave the second listing no time: the first failure, at once.
    const short = await start()
    short.on('list', (_s, response) => answer(response, 503, { error: 'unavailable' }, { 'retry-after': '1' }))
    const made = await make(short, { observationMilliseconds: 900 })
    const started = performance.now()
    const refusal = await refused(made.bridge.currentDescriptorSnapshot())
    expect([refusal.code, refusal.outcome]).toEqual(['malformed-answer', 'unknown'])
    expect(performance.now() - started).toBeLessThan(800)
    expect(lists(short)).toHaveLength(1)
  })

  it('ends the wait at once on close, and sends nothing after it', async () => {
    const front = await start()
    front.on('list', (_s, response) => answer(response, 503, { error: 'unavailable' }, { 'retry-after': '1' }))
    const { bridge, asked } = await make(front)
    // The helper's wait is the one timer of 1,000 ms set from this process's own code.
    let waiting!: () => void
    const paused = new Promise<void>(resolve => { waiting = resolve })
    const real = globalThis.setTimeout
    const spy = vi.spyOn(globalThis, 'setTimeout').mockImplementation(((handler: () => void, milliseconds?: number) => {
      if (milliseconds === 1_000) waiting()
      return real(handler, milliseconds)
    }) as typeof setTimeout)
    try {
      const started = performance.now()
      const observing = refused(bridge.currentDescriptorSnapshot())
      await paused
      await bridge.close()
      const refusal = await observing
      expect(performance.now() - started).toBeLessThan(900)
      expect([refusal.code, refusal.outcome]).toEqual(['malformed-answer', 'unknown'])
      expect(lists(front)).toHaveLength(1)
      expect(asked.filter(r => r.purpose === 'list')).toHaveLength(1)
      expect(front.methods().at(-1)).toBe('DELETE')
    } finally {
      spy.mockRestore()
    }
  })

  it('keeps the source through one passing failure of a listing, and ends it for the run after two', async () => {
    const front = await start()
    const { bridge } = await make(front)
    const { gate, offered } = await gateFor(bridge.tools[0]!)
    let failures = 1
    front.on('list', (seen, response, self) => { if (failures-- > 0) answer(response, 503, { error: 'unavailable' }); else self.profile('list', seen, response) })
    await gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-1')
    expect(calls(front)).toHaveLength(1)
    failures = 2
    await expect(gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-2')).rejects.toThrow()
    expect(lists(front)).toHaveLength(4)
    // The front lists as served again; the source stays refused for the run, and no call is sent.
    delete front.handlers.list
    await expect(gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-3')).rejects.toThrow()
    expect(calls(front)).toHaveLength(1)
  })
})

describe('the endpoint (test 9)', () => {
  const f = fixture()
  const accepted = ['http://127.0.0.1:8080/mcp', 'http://127.255.0.9/mcp', 'http://[::1]:8080/mcp', 'https://gateway.example/mcp', 'https://gateway.example:8443/a/mcp', 'https://[2001:db8::1]/mcp']
  const refusedEndpoints = [
    'http://localhost:8080/mcp', 'http://LOCALHOST/mcp', 'http://gateway.example/mcp', 'http://10.0.0.1/mcp', 'http://128.0.0.1/mcp',
    'http://127.1/mcp', 'http://0x7f.0.0.1/mcp', 'http://2130706433/mcp', 'http://127.0.0.01/mcp', 'http://127.256.0.1/mcp', 'http://127.0.0.1./mcp',
    'http://[::ffff:127.0.0.1]/mcp', 'http://[0:0:0:0:0:0:0:1]/mcp', 'http://[::1%251]/mcp', 'http://0.0.0.0/mcp', 'http://127.0.0.1:99999/mcp', 'http://127.0.0.1:/mcp',
    'HTTPS://gateway.example/mcp', 'ftp://gateway.example/mcp', 'ws://127.0.0.1/mcp', 'https:gateway.example/mcp', 'https:///mcp',
    'https://user@gateway.example/mcp', 'https://user:pw@gateway.example/mcp', 'https://@gateway.example/mcp',
    'https://gateway.example/mcp?x=1', 'https://gateway.example/mcp?', 'https://gateway.example/mcp#f', 'https://gateway.example/mcp#',
    'https://gateway.example/ mcp', 'https://gateway.example/mcp\n', '\thttps://gateway.example/mcp', 'https://gateway.example\\mcp', 'https://gateway.exaémple/mcp', '', 7, undefined
  ]
  for (const endpoint of accepted) {
    it(`takes ${endpoint}`, async () => {
      const made = await createGatewayBridge({ endpoint, credentials: () => ({ bearer: 'b' }), source: { id: 'tickets', trust: 'connected' }, pin: (await f).pin() })
      expect(made.tools).toHaveLength(1)
    })
  }
  it('refuses every other endpoint at make', async () => {
    for (const endpoint of refusedEndpoints) {
      const refusal = await refused(createGatewayBridge({ endpoint: endpoint as string, credentials: () => ({ bearer: 'b' }), source: { id: 'tickets', trust: 'connected' }, pin: (await f).pin() }))
      expect([endpoint, refusal.code, refusal.outcome]).toEqual([endpoint, 'endpoint-refused', 'not-started'])
    }
  })
  it('refuses at make, with nothing sent, a process set to accept any certificate', async () => {
    const front = await start()
    const earlier = process.env.NODE_TLS_REJECT_UNAUTHORIZED
    try {
      for (const [value, refusedHere] of [['0', true], ['1', false], ['', false], ['false', false], [undefined, false]] as const) {
        if (value === undefined) delete process.env.NODE_TLS_REJECT_UNAUTHORIZED; else process.env.NODE_TLS_REJECT_UNAUTHORIZED = value
        const made = await make(front).then(() => undefined, (e: unknown) => e)
        if (refusedHere) {
          expect(made).toBeInstanceOf(GatewayBridgeRefusal)
          expect([value, (made as GatewayBridgeRefusal).code, (made as GatewayBridgeRefusal).outcome]).toEqual([value, 'transport-refused', 'not-started'])
        } else {
          expect([value, made]).toEqual([value, undefined])
        }
      }
    } finally {
      if (earlier === undefined) delete process.env.NODE_TLS_REJECT_UNAUTHORIZED; else process.env.NODE_TLS_REJECT_UNAUTHORIZED = earlier
    }
    expect(front.seen).toEqual([])
  })
  it('refuses at make, with nothing sent, a process that sends fetch through a proxy from the environment', async () => {
    const front = await start()
    const earlier = { variable: process.env.NODE_USE_ENV_PROXY, options: process.env.NODE_OPTIONS }
    const argv = [...process.execArgv]
    const restore = () => {
      for (const [name, value] of [['NODE_USE_ENV_PROXY', earlier.variable], ['NODE_OPTIONS', earlier.options]] as const) { if (value === undefined) delete process.env[name]; else process.env[name] = value }
      process.execArgv.splice(0, process.execArgv.length, ...argv)
    }
    const settings: [string, () => void, boolean][] = [
      ['NODE_USE_ENV_PROXY=1', () => { process.env.NODE_USE_ENV_PROXY = '1' }, true],
      ['NODE_USE_ENV_PROXY=true', () => { process.env.NODE_USE_ENV_PROXY = 'true' }, true],
      ['NODE_USE_ENV_PROXY=yes', () => { process.env.NODE_USE_ENV_PROXY = 'yes' }, true],
      ['NODE_USE_ENV_PROXY=0', () => { process.env.NODE_USE_ENV_PROXY = '0' }, false],
      ['NODE_USE_ENV_PROXY empty', () => { process.env.NODE_USE_ENV_PROXY = '' }, false],
      ['NODE_OPTIONS with --use-env-proxy', () => { process.env.NODE_OPTIONS = `${earlier.options ?? ''} --use-env-proxy` }, true],
      ['NODE_OPTIONS with --use_env_proxy', () => { process.env.NODE_OPTIONS = '--use_env_proxy' }, true],
      ['NODE_OPTIONS with another flag', () => { process.env.NODE_OPTIONS = '--use-env-proxy-not' }, false],
      ['--use-env-proxy on the command line', () => { process.execArgv.push('--use-env-proxy') }, true]
    ]
    try {
      for (const [name, set, refusedHere] of settings) {
        restore()
        delete process.env.NODE_USE_ENV_PROXY
        set()
        const made = await make(front).then(() => undefined, (e: unknown) => e)
        if (refusedHere) {
          expect(made).toBeInstanceOf(GatewayBridgeRefusal)
          expect([name, (made as GatewayBridgeRefusal).code, (made as GatewayBridgeRefusal).outcome]).toEqual([name, 'transport-refused', 'not-started'])
        } else {
          expect([name, made]).toEqual([name, undefined])
        }
      }
    } finally {
      restore()
    }
    expect(front.seen).toEqual([])
  })

  it('reaches a front on the IPv6 loopback', async (context) => {
    let front: Front
    try { front = await start(undefined, undefined, '::1') } catch { context.skip(); return }
    const { bridge } = await make(front)
    await bridge.currentDescriptorSnapshot()
    expect(front.url.startsWith('http://[::1]:')).toBe(true)
  })
})

describe('the package', () => {
  it('names its own version, the harness\'s, as its client version and its exact peer', () => {
    const own = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf8'))
    // The harness's version as the workspace's lockfile records it: the helper reads nothing of the harness by a path.
    const locked = JSON.parse(readFileSync(new URL('../../package-lock.json', import.meta.url), 'utf8')).packages
    expect([own.version, own.peerDependencies['@judgment-pack/harness'], locked['packages/harness'].version, locked['packages/gateway-bridge'].version]).toEqual([GATEWAY_BRIDGE_VERSION, GATEWAY_BRIDGE_VERSION, GATEWAY_BRIDGE_VERSION, GATEWAY_BRIDGE_VERSION])
    expect(own.dependencies).toBeUndefined()
  })
})

beforeEach(() => { vi.useRealTimers() })
