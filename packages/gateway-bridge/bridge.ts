import { GATEWAY_RECEIPT_ENVELOPE_BYTES, copyGatewayTrust, gatewayExecutionContext, gatewayTrustProblem, type GatewayDescriptorPair, type GatewayReceiptTrust } from '@judgment-pack/harness/gatewayReceipt'
import { descriptorApprovalProblem, descriptorSnapshotDigest, readDescriptorSnapshot, type DescriptorApproval, type DescriptorSnapshot } from '@judgment-pack/harness/descriptorSnapshot'
import type { HostTool, McpToolResult } from '@judgment-pack/harness/engine'
import type { ToolSource } from '@judgment-pack/harness/toolSources'
import type { ToolTaxonomy } from '@judgment-pack/harness/toolTaxonomy'
import { credentialHeaders, type CredentialRequest, type GatewayCredentialsCallback } from './credentials.js'
import { readEndpoint, type Endpoint } from './endpoint.js'
import { GatewayBridgeRefusal, refusal, type GatewayBridgeOutcome } from './refusal.js'
import { ERROR_BYTES, MESSAGE_BYTES, PROTOCOL_VERSION, Unanswered, envProxySet, exchange, frontCode, object, strictJSON, tlsChecksOff, type Answer } from './wire.js'

/** The helper's version, the one its package releases at, in lockstep with the harness. */
export const GATEWAY_BRIDGE_VERSION = '0.20.0'
export const CLIENT_NAME = 'judgment-pack-gateway-bridge'

/** A call's answer: four receipt envelopes' bound, the bound the package's verifier reads within, plus the JSON-RPC wrapper. */
export const CALL_ANSWER_BYTES = 4 * GATEWAY_RECEIPT_ENVELOPE_BYTES + (4 << 10)
/** A listing's answer: the front's listing bound plus the wrapper. */
export const LIST_ANSWER_BYTES = (8 << 20) + (64 << 10)
export const INITIALIZE_ANSWER_BYTES = 64 << 10
export const OBSERVATION_MILLISECONDS = 10_000
export const OBSERVATION_MILLISECONDS_MAX = 30_000

const SESSION_META = 'io.judgment-pack/session'
const SNAPSHOT_META = 'io.judgment-pack/descriptorSnapshot'
const STATEMENT_META = 'io.judgment-pack/descriptorStatement'
/** The front's codes for an overload where it forwarded nothing (ADR-0034 §6), read as `busy` at the transport only under its own 503. */
const BUSY = new Set(['front_full', 'admission_closed', 'sessions_full', 'front_identity_unavailable', 'front_dial_refused'])
/** The front's own overload tool errors: no status, and outcome `overload` (the gateway's `go/mcp.go`, `overload`). */
const OVERLOAD = new Set(['front_full', 'admission_closed'])
/** The front's tool errors for a forward it did not send: its own status 503 (the gateway's `go/mcp.go`, `forward`). */
const UNSENT = new Set(['front_identity_unavailable', 'front_dial_refused'])
const EXPIRED = 'transport_session_unknown'
const NOT_SERVED = 'descriptor-snapshot-not-served'
const SESSION_ID = /^[!-~]{1,256}$/
/** The longest wait a front's `Retry-After` is honoured for between an observation's two listings. */
const RETRY_WAIT_MILLISECONDS = 1_000
/**
 * The front's answers an observation lists once more after (`401`, `429`, `503`), each with the wait the answer named,
 * as milliseconds within the cap. Kept beside the refusal, never on it: nothing of it reaches the host.
 */
const PASSING = new WeakMap<GatewayBridgeRefusal, number>()

/** What the person approved, as the host gives it to the helper. */
export interface GatewayBridgePin {
  /** The snapshot's canonical bytes. */
  readonly snapshot: Uint8Array
  /** Their approved digest. */
  readonly digest: string
  /** The independently approved context. */
  readonly approval: DescriptorApproval
  /** The receipt trust, with a descriptor pin for the approved binding (`descriptors`). */
  readonly trust: GatewayReceiptTrust
  /** The tools the host authorizes, a subset of the snapshot's, each named as the snapshot names it. */
  readonly tools: readonly string[]
}

/** The members of the source record the host names; the helper adds the rest. */
export interface GatewayBridgeSource {
  readonly id: string
  readonly trust: ToolSource['trust']
  readonly version?: string
  readonly identity?: ToolSource['identity']
  readonly gatewayScope?: ToolSource['gatewayScope']
}

export interface GatewayBridgeOptions {
  /** The front's endpoint: `https`, or `http` to a literal loopback address. Kept as written. */
  readonly endpoint: string
  /** Asked once for every HTTP request. */
  readonly credentials: GatewayCredentialsCallback
  readonly source: GatewayBridgeSource
  readonly pin: GatewayBridgePin
  /** The bound of one observation and of an `initialize`: 10 seconds by default, at most 30. */
  readonly observationMilliseconds?: number
}

export interface GatewayBridge {
  /** The source the host declares on each tool: kind `gateway`, the approved snapshot, its observer and the trust. */
  readonly source: ToolSource
  /**
   * One host tool for each authorized tool, named, described and classed as the approved snapshot holds it, each
   * declared on `source`, which carries `gatewayReceipt`. These declarations are the only way to run a call: the helper
   * has no executor of its own for a host to declare elsewhere (ADR-0034 §5).
   */
  readonly tools: readonly HostTool[]
  /** Lists the front's tools and returns the approved bytes, or throws when the listing differs from the pin. */
  currentDescriptorSnapshot(): Promise<Uint8Array>
  /** Ends the transport session. Every later call and observation is refused. */
  close(): Promise<void>
}

interface Pinned {
  readonly bytes: Uint8Array
  readonly digest: string
  readonly snapshot: DescriptorSnapshot
  readonly approval: DescriptorApproval
  readonly trust: GatewayReceiptTrust
  readonly run: GatewayDescriptorPair
  readonly tools: ReadonlyMap<string, ToolTaxonomy>
}

type Purpose = CredentialRequest['purpose']
/** One JSON-RPC request: its method and its params as JSON text. The id is drawn when it is sent. */
interface Message { readonly method: string; readonly params: string }
/** The widest id the helper draws, so a message checked once is within the bound whatever id it is sent under. */
const WIDEST_ID = Number.MAX_SAFE_INTEGER
const frame = (id: number, method: string, params: string) => `{"jsonrpc":"2.0","id":${id},"method":${JSON.stringify(method)},"params":${params}}`
interface Call { readonly tool: string; readonly callId?: string; readonly delegated: boolean }

const plain = <T>(value: T): T => structuredClone(value)

/** The make-time checks of the pin (ADR-0034 §4, 1): any failure refuses before a session starts. */
async function readPin(pin: GatewayBridgePin): Promise<Pinned> {
  if (!object(pin)) throw refusal('pin-mismatch', 'not-started')
  const given = pin.trust as unknown
  if (!object(given)) throw refusal('descriptor-pin-missing', 'not-started')
  let trust: GatewayReceiptTrust, approval: DescriptorApproval, bytes: Uint8Array, snapshot: DescriptorSnapshot, digest: string
  try {
    trust = copyGatewayTrust(given as unknown as GatewayReceiptTrust)
    approval = plain(pin.approval)
    if (!(pin.snapshot instanceof Uint8Array)) throw new Error('bytes')
    bytes = Uint8Array.from(pin.snapshot)
    snapshot = readDescriptorSnapshot(bytes)
    digest = await descriptorSnapshotDigest(bytes)
  } catch {
    throw refusal('pin-mismatch', 'not-started')
  }
  if (!object(approval) || typeof approval.binding !== 'string') throw refusal('pin-mismatch', 'not-started')
  const binding = approval.binding.slice(0, Math.max(0, approval.binding.indexOf('@')))
  const pins = trust.descriptors as unknown
  const entry = binding !== '' && object(pins) && Object.hasOwn(pins, binding) ? pins[binding] : undefined
  if (!object(entry)) throw refusal('descriptor-pin-missing', 'not-started')
  const run = entry.run as GatewayDescriptorPair
  // The listing names the pinned digest and the receipt the run capture's: one snapshot, or no call could pass both.
  if (gatewayTrustProblem(trust) !== '' || digest !== pin.digest || descriptorApprovalProblem(snapshot, approval) !== '' || !object(run) || run.snapshot !== digest) throw refusal('pin-mismatch', 'not-started')
  const names = pin.tools as unknown
  if (!Array.isArray(names) || names.length === 0) throw refusal('tool-not-pinned', 'not-started')
  const tools = new Map<string, ToolTaxonomy>()
  for (const name of names as unknown[]) {
    if (typeof name !== 'string' || tools.has(name) || !Object.hasOwn(snapshot.tools, name) || !Object.hasOwn(approval.toolTaxonomies, name)) throw refusal('tool-not-pinned', 'not-started')
    const taxonomy = approval.toolTaxonomies[name]!
    if (taxonomy.effect !== 'read-external') throw refusal('tool-not-pinned', 'not-started')
    if (descriptorApprovalProblem(snapshot, approval, name, taxonomy) !== '') throw refusal('pin-mismatch', 'not-started')
    tools.set(name, plain(taxonomy))
  }
  return { bytes, digest, snapshot, approval, trust, run: plain(run), tools }
}

/** The input schema the snapshot holds for a tool, as plain values, or an open object. */
function inputSchema(snapshot: DescriptorSnapshot, tool: string): Record<string, unknown> {
  const text = snapshot.tools[tool]!.inputSchemaText
  if (text === undefined) return { type: 'object' }
  const schema = strictJSON(new TextEncoder().encode(text))
  if (!object(schema)) throw refusal('pin-mismatch', 'not-started')
  return schema
}

/** The wait an answer names in `Retry-After`, as whole seconds, within the cap; a date or any other form names none. */
function namedWait(answer: Answer): number {
  const named = answer.retryAfter
  if (named === null || !/^[0-9]{1,9}$/.test(named)) return 0
  return Math.min(Number(named) * 1000, RETRY_WAIT_MILLISECONDS)
}

/** Whether an answer is the front's answer to an unknown transport session, the one answer a request is sent again for. */
function expired(answer: Answer, sentSession: string | undefined): boolean {
  return sentSession !== undefined && answer.status === 404 && answer.json && frontCode(answer) === EXPIRED
}

function race<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) return Promise.reject(refusal('timeout', 'not-started'))
  return new Promise<T>((resolve, reject) => {
    const stop = () => reject(refusal('timeout', 'not-started'))
    signal.addEventListener('abort', stop, { once: true })
    work.then(resolve, reject).finally(() => signal.removeEventListener('abort', stop))
  })
}

/** A refusal met before a call's own message was sent: the call did not run, whatever the earlier request's outcome. */
function before(error: unknown): unknown {
  return error instanceof GatewayBridgeRefusal && error.outcome !== 'not-started' ? refusal(error.code, 'not-started', error.frontCode) : error
}

class Bridge {
  private session: string | undefined
  private opening: Promise<string> | undefined
  private closed = false
  private ended: Promise<void> | undefined
  private readonly closing = new AbortController()
  private id = 0

  constructor(
    private readonly endpoint: Endpoint,
    private readonly credentials: GatewayCredentialsCallback,
    private readonly pin: Pinned,
    private readonly milliseconds: number
  ) {}

  private bound(): AbortSignal {
    return AbortSignal.any([AbortSignal.timeout(this.milliseconds), this.closing.signal])
  }

  /** A request checked against the front's bound before anything is sent. */
  private message(method: string, params: Record<string, unknown>): Message {
    let text: unknown
    try { text = JSON.stringify(params) } catch { throw refusal('request-too-large', 'not-started') }
    if (typeof text !== 'string' || Buffer.byteLength(frame(WIDEST_ID, method, text), 'utf8') > MESSAGE_BYTES) throw refusal('request-too-large', 'not-started')
    return { method, params: text }
  }

  /** One POST of a request under a new id, or of a notification: the callback asked for it, its answer read within `limit`. */
  private async post(purpose: Purpose, session: string | undefined, message: Message | string, signal: AbortSignal, limit: number, call?: Call): Promise<{ answer: Answer; id: number }> {
    const request: CredentialRequest = { purpose, url: this.endpoint.text, method: 'POST', ...(call === undefined ? {} : { tool: call.tool, ...(call.callId === undefined ? {} : { callId: call.callId }) }) }
    const headers = await credentialHeaders(this.credentials, request, signal, call?.delegated)
    headers['content-type'] = 'application/json'
    headers.accept = 'application/json'
    headers['mcp-protocol-version'] = PROTOCOL_VERSION
    if (session !== undefined) headers['mcp-session-id'] = session
    const id = typeof message === 'string' ? Number.NaN : ++this.id
    const body = typeof message === 'string' ? message : frame(id, message.method, message.params)
    try {
      return { answer: await exchange(this.endpoint, 'POST', headers, body, signal, limit), id }
    } catch (error) {
      if (!(error instanceof Unanswered)) throw refusal('connection-failed', 'unknown')
      switch (error.why) {
        case 'not-sent': throw refusal('timeout', 'not-started')
        case 'redirected': throw refusal('redirected', 'not-started')
        case 'aborted': throw refusal('timeout', 'unknown')
        default: throw refusal('connection-failed', 'unknown')
      }
    }
  }

  /** The answer's JSON-RPC result, or the refusal its status, framing or error names. */
  private result(purpose: Purpose, answer: Answer, id: number): Record<string, unknown> {
    const { status } = answer
    if (status !== 200) {
      const failed = this.refused(purpose, answer)
      if (status === 401 || status === 429 || status === 503) PASSING.set(failed, namedWait(answer))
      throw failed
    }
    if (!answer.json) throw refusal('malformed-answer', 'unknown')
    if (answer.body === 'too-large') throw refusal('answer-too-large', 'unknown')
    const value = strictJSON(answer.body)
    if (!object(value) || value.jsonrpc !== '2.0' || value.id !== id) throw refusal('malformed-answer', 'unknown')
    const members = Object.keys(value)
    const hasResult = Object.hasOwn(value, 'result'), hasError = Object.hasOwn(value, 'error')
    if (members.length !== 3 || hasResult === hasError) throw refusal('malformed-answer', 'unknown')
    if (hasError) {
      const error = value.error
      if (!object(error) || !Number.isInteger(error.code) || typeof error.message !== 'string') throw refusal('malformed-answer', 'unknown')
      throw refusal('rpc-error', 'not-started')
    }
    if (!object(value.result)) throw refusal('malformed-answer', 'unknown')
    return value.result
  }

  /** The refusal an answer's status other than 200 gives. */
  private refused(purpose: Purpose, answer: Answer): GatewayBridgeRefusal {
    const { status } = answer
    const code = frontCode(answer)
    if (status === 401) return refusal('unauthenticated', purpose === 'call' ? 'refused' : 'not-started', code)
    if (status === 403) return refusal('forbidden', 'not-started', code)
    if (status >= 400 && status < 500) return refusal('refused-by-front', 'not-started', code)
    if (status === 503 && typeof code === 'string' && BUSY.has(code)) return refusal('busy', 'not-started', code)
    return refusal('malformed-answer', 'unknown')
  }

  /**
   * `initialize` and its `notifications/initialized`, under the helper's own bound; one at a time, shared by every waiter.
   * None is begun once the helper is closed.
   */
  private open(): Promise<string> {
    if (this.closed) return Promise.reject(refusal('not-admitted', 'not-started'))
    this.opening ??= this.initialize().finally(() => { this.opening = undefined })
    return this.opening
  }

  /**
   * Under the helper's own bound only, never ended by `close`: `close` waits for it and ends the session the front
   * opened (ADR-0034 §2). Once the helper is closed the notice is not sent, and the session is left for `close` to end.
   */
  private async initialize(): Promise<string> {
    const signal = AbortSignal.timeout(this.milliseconds)
    const message = this.message('initialize', { protocolVersion: PROTOCOL_VERSION, capabilities: {}, clientInfo: { name: CLIENT_NAME, version: GATEWAY_BRIDGE_VERSION } })
    const { answer, id } = await this.post('initialize', undefined, message, signal, INITIALIZE_ANSWER_BYTES)
    const result = this.result('initialize', answer, id)
    const capabilities = result.capabilities, server = result.serverInfo
    if (result.protocolVersion !== PROTOCOL_VERSION || !object(capabilities) || !object(capabilities.tools) || !object(server) || server.name !== this.pin.trust.authority) throw refusal('protocol-mismatch', 'not-started')
    const session = answer.session
    if (session === null || !SESSION_ID.test(session)) throw refusal('protocol-mismatch', 'not-started')
    try {
      if (!this.closed) {
        const note = JSON.stringify({ jsonrpc: '2.0', method: 'notifications/initialized' })
        const noted = (await this.post('initialized', session, note, signal, ERROR_BYTES)).answer
        if (noted.status !== 202) this.result('initialized', noted, Number.NaN)
      }
    } catch (error) {
      if (!this.closed) throw error
    }
    // Kept even when the helper was closed meanwhile: `close` reads it after this initialize ends and ends it.
    this.session = session
    if (this.closed) throw refusal('not-admitted', 'not-started')
    return session
  }

  private current(signal: AbortSignal): Promise<string> {
    return this.session !== undefined ? Promise.resolve(this.session) : race(this.open(), signal)
  }

  /** The session after `expiredSession` met the front's unknown-session answer: a new one, opened once for every request that met it. */
  private renew(expiredSession: string, signal: AbortSignal): Promise<string> {
    this.forget(expiredSession)
    return this.current(signal)
  }

  private forget(expiredSession: string): void {
    if (this.session === expiredSession) this.session = undefined
  }

  /**
   * A listing or a call: sent in the current session and, only after the front's answer to an
   * unknown session, sent once more in a new one, with the callback asked again.
   */
  private async send(purpose: 'list' | 'call', message: Message, signal: AbortSignal, limit: number, call?: Call): Promise<Record<string, unknown>> {
    let session: string
    try { session = await this.current(signal) } catch (error) { throw purpose === 'call' ? before(error) : error }
    let sent = await this.post(purpose, session, message, signal, limit, call)
    if (expired(sent.answer, session)) {
      try { session = await this.renew(session, signal) } catch (error) { throw purpose === 'call' ? before(error) : error }
      sent = await this.post(purpose, session, message, signal, limit, call)
      if (expired(sent.answer, session)) throw refusal('transport-session-expired', 'not-started')
    }
    return this.result(purpose, sent.answer, sent.id)
  }

  /**
   * One observation: a listing, and once more after a passing failure (ADR-0034, note of 2026-12-28). The two share
   * the observation's bound: the first has at most half of it, the second what is left. The answer that ends the
   * observation is compared with the pin, whichever listing it answered.
   */
  async observe(): Promise<Uint8Array> {
    if (this.closed) throw refusal('not-admitted', 'not-started')
    const whole = this.bound()
    const deadline = performance.now() + this.milliseconds
    const message = this.message('tools/list', {})
    let signal = AbortSignal.any([whole, AbortSignal.timeout(Math.ceil(this.milliseconds / 2))])
    let result: Record<string, unknown> | undefined
    for (let last = false; result === undefined; last = true) {
      try {
        result = await this.listOnce(message, signal, last)
      } catch (error) {
        if (last) throw error
        const wait = this.passing(error, signal, whole)
        if (wait === undefined || !await this.pause(wait, deadline, whole)) throw error
      }
      signal = whole
    }
    this.compare(result)
    return Uint8Array.from(this.pin.bytes)
  }

  /**
   * One listing in the current session. The front's answer to an unknown session forgets that session and answers
   * `undefined`, for the observation's second listing to open a new one; on the second listing it is refused.
   */
  private async listOnce(message: Message, signal: AbortSignal, last: boolean): Promise<Record<string, unknown> | undefined> {
    const session = await this.current(signal)
    const sent = await this.post('list', session, message, signal, LIST_ANSWER_BYTES)
    if (expired(sent.answer, session)) {
      if (last) throw refusal('transport-session-expired', 'not-started')
      this.forget(session)
      return undefined
    }
    return this.result('list', sent.answer, sent.id)
  }

  /**
   * Whether a first listing's failure is a passing one, and the wait before the second: its own share of the bound
   * ran out, the connection failed, or the front answered `401`, `429` or `503` (with the wait it named). Never once
   * the helper is closed or the observation's bound has passed.
   */
  private passing(error: unknown, signal: AbortSignal, whole: AbortSignal): number | undefined {
    if (this.closed || whole.aborted) return undefined
    if (signal.aborted) return 0
    if (!(error instanceof GatewayBridgeRefusal)) return undefined
    if (error.code === 'connection-failed') return 0
    return PASSING.get(error)
  }

  /** Waits before the second listing, within the observation's bound; false where no time would be left, or on close. */
  private pause(wait: number, deadline: number, whole: AbortSignal): Promise<boolean> {
    if (this.closed || whole.aborted || wait >= deadline - performance.now()) return Promise.resolve(false)
    if (wait === 0) return Promise.resolve(true)
    return new Promise<boolean>(resolve => {
      const done = (waited: boolean) => { clearTimeout(timer); whole.removeEventListener('abort', stop); resolve(waited && !this.closed && !whole.aborted) }
      const stop = () => done(false)
      const timer = setTimeout(() => done(true), wait)
      whole.addEventListener('abort', stop, { once: true })
    })
  }

  /** The observation's checks (ADR-0034 §4, 2), each authorized tool against the pin. */
  private compare(result: Record<string, unknown>): void {
    const listed = result.tools
    if (!Array.isArray(listed) || Object.hasOwn(result, 'nextCursor')) throw refusal('list-malformed', 'not-started')
    const byName = new Map<string, Record<string, unknown>>()
    for (const entry of listed as unknown[]) {
      if (!object(entry) || typeof entry.name !== 'string' || byName.has(entry.name)) throw refusal('list-malformed', 'not-started')
      byName.set(entry.name, entry)
    }
    const platform = this.pin.approval.platform
    for (const [tool, approved] of this.pin.tools) {
      const entry = byName.get(`${platform}.${tool}`)
      if (entry === undefined) throw refusal('tool-unlisted', 'not-started')
      const meta = entry._meta
      if (meta === undefined) throw refusal('snapshot-unnamed', 'not-started')
      if (!object(meta)) throw refusal('list-malformed', 'not-started')
      if (!Object.hasOwn(meta, SNAPSHOT_META)) throw refusal('snapshot-unnamed', 'not-started')
      if (meta[SNAPSHOT_META] !== this.pin.digest) throw refusal('snapshot-changed', 'not-started')
      if (meta[STATEMENT_META] !== this.pin.run.statement) throw refusal('statement-changed', 'not-started')
      const experimental = meta.experimental
      if (experimental !== undefined && typeof experimental !== 'boolean') throw refusal('list-malformed', 'not-started')
      if (meta.operation !== approved.operation || meta.effect !== approved.effect || meta.checkKind !== approved.checkKind || (experimental ?? false) !== (approved.experimental ?? false)) throw refusal('taxonomy-changed', 'not-started')
      const pinned = this.pin.snapshot.tools[tool]!.descriptorDigest
      if (meta.descriptorDigest !== undefined && pinned !== undefined && meta.descriptorDigest !== pinned) throw refusal('snapshot-changed', 'not-started')
    }
  }

  executor(tool: string): HostTool['execute'] {
    return async (args, signal, callId) => {
      if (!this.pin.tools.has(tool)) throw refusal('tool-not-pinned', 'not-started')
      const context = this.closed || !(signal instanceof AbortSignal) ? undefined : gatewayExecutionContext(signal)
      if (context === undefined) throw refusal('not-admitted', 'not-started')
      if (signal!.aborted) throw refusal('timeout', 'not-started')
      const message = this.message('tools/call', { name: `${this.pin.approval.platform}.${tool}`, arguments: args, _meta: { [SESSION_META]: context.receiptSession, [SNAPSHOT_META]: this.pin.digest } })
      const call: Call = { tool, ...(typeof callId === 'string' ? { callId } : {}), delegated: context.scope !== undefined }
      const result = await this.send('call', message, signal!, CALL_ANSWER_BYTES, call)
      if (result.isError === true) throw toolError(result.structuredContent)
      // The front's result exactly as it sent it: the package verifies it, and the helper adds nothing.
      return result as McpToolResult
    }
  }

  /** Ends the observations in flight, waits for an initialize in flight, and ends the session the front opened; a second close waits for the first. */
  close(): Promise<void> {
    this.ended ??= this.end()
    return this.ended
  }

  private async end(): Promise<void> {
    this.closed = true
    this.closing.abort()
    await this.opening?.catch(() => undefined)
    const session = this.session
    this.session = undefined
    if (session === undefined) return
    const signal = AbortSignal.timeout(this.milliseconds)
    try {
      const headers = await credentialHeaders(this.credentials, { purpose: 'end', url: this.endpoint.text, method: 'DELETE' }, signal, undefined)
      await exchange(this.endpoint, 'DELETE', { ...headers, accept: 'application/json', 'mcp-protocol-version': PROTOCOL_VERSION, 'mcp-session-id': session }, undefined, signal, ERROR_BYTES)
    } catch {
      // The session ends at the front's idle bound otherwise; nothing of the failure is kept or shown.
    }
  }
}

/**
 * Whether a tool error is the front's own overload, in the form the front sends it. The front relays a signer's
 * refusal with the signer's status and code, so a listed code alone does not say the front forwarded nothing.
 */
function frontBusy(content: Record<string, unknown>, code: unknown): boolean {
  if (typeof code !== 'string') return false
  if (OVERLOAD.has(code)) return !Object.hasOwn(content, 'status') && content.outcome === 'overload'
  if (UNSENT.has(code)) return content.status === 503
  return false
}

/** A tool error of the front, read by its code and the form the front sends it in (ADR-0034 §6). */
function toolError(content: unknown): GatewayBridgeRefusal {
  if (!object(content)) return refusal('gateway-refused', 'unknown')
  const code = content.code
  if (code === NOT_SERVED) return refusal('snapshot-not-served', 'not-started', code)
  if (frontBusy(content, code)) return refusal('busy', 'not-started', code)
  if (content.outcome === 'unknown') return refusal('outcome-unknown', 'unknown', code)
  const status = content.status
  const outcome: GatewayBridgeOutcome = Number.isInteger(status) && (status as number) >= 400 && (status as number) <= 499 && status !== 408 ? 'refused' : 'unknown'
  return refusal('gateway-refused', outcome, code)
}

/**
 * Makes the helper for one run, or one principal. Nothing is sent: the endpoint, the pin and the
 * tools are checked here, and the first request goes out at the first observation or call.
 */
export async function createGatewayBridge(options: GatewayBridgeOptions): Promise<GatewayBridge> {
  if (!object(options)) throw refusal('transport-refused', 'not-started')
  // The platform's fetch set to take a proxy from the environment would carry every request there (ADR-0034 §3).
  if (envProxySet()) throw refusal('transport-refused', 'not-started')
  // A process set to accept any certificate would send the bearer to an unverified peer (ADR-0034 §3), the
  // weakening Go refuses in a transport.
  if (tlsChecksOff()) throw refusal('transport-refused', 'not-started')
  const endpoint = readEndpoint(options.endpoint)
  const pin = await readPin(options.pin)
  if (typeof options.credentials !== 'function') throw refusal('credentials-unavailable', 'not-started')
  const milliseconds = options.observationMilliseconds ?? OBSERVATION_MILLISECONDS
  if (!Number.isInteger(milliseconds) || milliseconds < 1 || milliseconds > OBSERVATION_MILLISECONDS_MAX) throw refusal('transport-refused', 'not-started')
  const given = options.source
  if (!object(given)) throw refusal('transport-refused', 'not-started')
  const bridge = new Bridge(endpoint, options.credentials, pin, milliseconds)
  const observe = () => bridge.observe()
  const source: ToolSource = Object.freeze({
    kind: 'gateway',
    id: given.id,
    trust: given.trust,
    ...(given.version === undefined ? {} : { version: given.version }),
    ...(given.identity === undefined ? {} : { identity: plain(given.identity) }),
    ...(given.gatewayScope === undefined ? {} : { gatewayScope: plain(given.gatewayScope) }),
    toolListDigest: pin.digest,
    descriptorSnapshot: Uint8Array.from(pin.bytes),
    descriptorApproval: plain(pin.approval),
    gatewayReceipt: copyGatewayTrust(pin.trust),
    currentDescriptorSnapshot: observe
  })
  const tools: HostTool[] = []
  for (const [name, taxonomy] of pin.tools) {
    tools.push({ name, description: pin.snapshot.tools[name]!.description ?? '', inputSchema: inputSchema(pin.snapshot, name), taxonomy: plain(taxonomy), source, execute: bridge.executor(name) })
  }
  return Object.freeze({
    source,
    tools: Object.freeze(tools),
    currentDescriptorSnapshot: observe,
    close: () => bridge.close()
  })
}
