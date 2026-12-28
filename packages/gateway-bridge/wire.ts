import { readDescriptorJSON } from '@judgment-pack/harness/descriptorSnapshot'
import type { Endpoint } from './endpoint.js'

// The platform's own fetch, taken when the module loads; never one a host supplies (ADR-0034 §2).
const platformFetch: typeof fetch = globalThis.fetch

/** A Node option or variable value that leaves a boolean setting off; any other value turns it on. */
const OFF = new Set(['', '0', 'false'])
const PROXY_FLAG = /^--use[-_]env[-_]proxy(?:=|$)/

/**
 * Whether the process is set to send the platform's `fetch` through a proxy taken from the
 * environment (`NODE_USE_ENV_PROXY`, or `--use-env-proxy` on the command line or in
 * `NODE_OPTIONS`). A proxy would carry every request, and for a plain-http loopback endpoint the
 * bearer in clear. A `fetch` replaced before this module loads, or a proxy set by other means, is
 * not seen here.
 */
export function envProxySet(): boolean {
  const variable = process.env.NODE_USE_ENV_PROXY
  if (variable !== undefined && !OFF.has(variable.trim().toLowerCase())) return true
  const options = process.env.NODE_OPTIONS ?? ''
  return [...process.execArgv, ...options.split(/\s+/)].some(arg => PROXY_FLAG.test(arg.replace(/^["']+/, '')))
}

/**
 * Whether the process tells Node to accept any certificate (`NODE_TLS_REJECT_UNAUTHORIZED` set to
 * `0`, the one value Node reads so). The platform's `fetch` would then send the bearer to whatever
 * answers for the endpoint. Node reads the variable at each connection, so one set after the
 * helper is made is not seen here.
 */
export function tlsChecksOff(): boolean {
  return process.env.NODE_TLS_REJECT_UNAUTHORIZED === '0'
}

export const PROTOCOL_VERSION = '2025-06-18'
/** The front's bound on one message (`mcpMaxMessageBytes`). */
export const MESSAGE_BYTES = 1 << 20
/** An error answer is read to this bound only for its code. */
export const ERROR_BYTES = 64 << 10

/** One answer as the helper sees it: its status, its media type, and its body read within a bound. */
export interface Answer {
  readonly status: number
  readonly json: boolean
  /** The `Mcp-Session-Id` the answer names, or null. */
  readonly session: string | null
  /** The `Retry-After` the answer names, or null. */
  readonly retryAfter: string | null
  /** The body, or `'too-large'` where it passed the bound and was dropped. */
  readonly body: Uint8Array | 'too-large'
}

/** Why a request has no answer: its signal ended before it was sent, the redirect it was, the signal, or the connection. */
export type NoAnswer = 'not-sent' | 'redirected' | 'aborted' | 'connection-failed'

export class Unanswered extends Error {
  constructor(readonly why: NoAnswer) { super(why) }
}

function mediaTypeJSON(value: string | null): boolean {
  return value !== null && value.split(';', 1)[0]!.trim().toLowerCase() === 'application/json'
}

async function readBounded(response: Response, limit: number): Promise<Uint8Array | 'too-large'> {
  const declared = response.headers.get('content-length')
  if (declared !== null && /^[0-9]+$/.test(declared) && Number(declared) > limit) {
    await response.body?.cancel().catch(() => undefined)
    return 'too-large'
  }
  if (response.body === null) return new Uint8Array(0)
  const reader = response.body.getReader()
  const parts: Uint8Array[] = []
  let total = 0
  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    total += value.byteLength
    if (total > limit) {
      await reader.cancel().catch(() => undefined)
      return 'too-large'
    }
    parts.push(value)
  }
  const body = new Uint8Array(total)
  let at = 0
  for (const part of parts) { body.set(part, at); at += part.byteLength }
  return body
}

/**
 * Sends one request to the endpoint, never following a redirect, and reads its answer within
 * `limit` bytes (`ERROR_BYTES` for a status other than 200). A redirect, an opaque redirect or an
 * answer from another URL is `redirected`; nothing of it is read.
 */
export async function exchange(endpoint: Endpoint, method: 'POST' | 'DELETE', headers: Record<string, string>, body: string | undefined, signal: AbortSignal, limit: number): Promise<Answer> {
  if (signal.aborted) throw new Unanswered('not-sent')
  let response: Response
  try {
    response = await platformFetch.call(globalThis, endpoint.text, { method, headers, body, signal, redirect: 'manual' })
  } catch {
    throw new Unanswered(signal.aborted ? 'aborted' : 'connection-failed')
  }
  if (response.type === 'opaqueredirect' || response.redirected || response.status === 0 || response.status >= 300 && response.status < 400 || response.url !== endpoint.href) {
    await response.body?.cancel().catch(() => undefined)
    throw new Unanswered('redirected')
  }
  let read: Uint8Array | 'too-large'
  try {
    read = await readBounded(response, response.status === 200 ? limit : ERROR_BYTES)
  } catch {
    throw new Unanswered(signal.aborted ? 'aborted' : 'connection-failed')
  }
  return { status: response.status, json: mediaTypeJSON(response.headers.get('content-type')), session: response.headers.get('mcp-session-id'), retryAfter: response.headers.get('retry-after'), body: read }
}

const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })

/**
 * The body read with the package's strict JSON reader (strict UTF-8, no lone surrogate, no member
 * named twice, nothing after the value), then as plain values; `undefined` where it is not JSON.
 */
export function strictJSON(body: Uint8Array): unknown {
  let text: string
  try { text = decoder.decode(body) } catch { return undefined }
  try { readDescriptorJSON(text) } catch { return undefined }
  return JSON.parse(text) as unknown
}

export const object = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

/** The front's own `code` member of a JSON error body, or `undefined`. */
export function frontCode(answer: Answer): unknown {
  if (!answer.json || answer.body === 'too-large') return undefined
  const value = strictJSON(answer.body)
  return object(value) ? value.code : undefined
}
