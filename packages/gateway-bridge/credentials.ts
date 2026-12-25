import { refusal } from './refusal.js'

/** What one HTTP request is, as the helper hands it to the host's callback. */
export interface CredentialRequest {
  /** `initialize`, its `notifications/initialized`, a `tools/list`, a `tools/call`, or the `DELETE` that ends the session. */
  readonly purpose: 'initialize' | 'initialized' | 'list' | 'call' | 'end'
  /** The endpoint text exactly as configured, byte for byte: the URL a DPoP proof is made for. */
  readonly url: string
  readonly method: 'POST' | 'DELETE'
  /** For a call: the approved tool's name, as the snapshot names it. */
  readonly tool?: string
  /** For a call: the package's call id, where it gave one. */
  readonly callId?: string
}

/** A delegated call's credentials, each sent as the header the front reads, byte for byte. */
export interface GatewayDelegation {
  /** The `Delegation-Authorization` value: its scheme and credential, at most 256 bytes. */
  readonly authorization: string
  /** The `DPoP` proof the host made for the request's URL and method, at most 8,192 bytes. */
  readonly proof?: string
  /** The delegation chain's JSON text; the helper sends it as unpadded base64url, at most 32 KiB encoded. */
  readonly chain?: string
}

/** What the callback answers: a bearer, and for a call in a delegated run, the delegation. */
export interface GatewayCredentials {
  readonly bearer: string
  readonly delegation?: GatewayDelegation
}

/**
 * The host's callback, asked once for every HTTP request the helper sends. The helper keeps nothing
 * it answers past that request.
 */
export type GatewayCredentialsCallback = (request: CredentialRequest, signal: AbortSignal) => GatewayCredentials | Promise<GatewayCredentials>

export const BEARER_BYTES = 8 << 10
export const DELEGATION_AUTHORIZATION_BYTES = 256
export const PROOF_BYTES = 8192
export const CHAIN_ENCODED_BYTES = 32 << 10

const VISIBLE = /^[!-~]+$/
// A header value the platform would not change: visible ASCII, spaces inside only.
const SPACED = /^[!-~](?:[ !-~]*[!-~])?$/

const object = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)

function wellFormed(text: string): boolean {
  for (let at = 0; at < text.length; at++) {
    const c = text.charCodeAt(at)
    if (c >= 0xd800 && c <= 0xdbff) {
      const next = text.charCodeAt(at + 1)
      if (!(next >= 0xdc00 && next <= 0xdfff)) return false
      at++
    } else if (c >= 0xdc00 && c <= 0xdfff) return false
  }
  return true
}

/** The headers of one request, made from one answer of the callback and then dropped with it. */
export type CredentialHeaders = Record<string, string>

/**
 * Asks the callback for one request, under the request's signal, and checks what it answers before
 * anything is sent. Every failure is a fixed refusal: the callback's own error and the values are
 * never kept, shown or copied.
 */
export async function credentialHeaders(callback: GatewayCredentialsCallback, request: CredentialRequest, signal: AbortSignal, delegated: boolean | undefined): Promise<CredentialHeaders> {
  let answer: unknown
  try {
    answer = await new Promise<unknown>((resolve, reject) => {
      if (signal.aborted) { reject(new Error('aborted')); return }
      const stop = () => reject(new Error('aborted'))
      signal.addEventListener('abort', stop, { once: true })
      Promise.resolve()
        .then(() => callback(Object.freeze({ ...request }), signal))
        .then(resolve, reject)
        .finally(() => signal.removeEventListener('abort', stop))
    })
  } catch {
    throw refusal('credentials-unavailable', 'not-started')
  }
  // Each member is read once, here: an accessor that throws is the callback failing, and its text is dropped.
  let bearer: unknown, delegation: unknown, authorization: unknown, proof: unknown, chain: unknown
  try {
    if (!object(answer)) throw new Error('shape')
    bearer = answer.bearer
    delegation = answer.delegation
    if (object(delegation)) ({ authorization, proof, chain } = delegation)
  } catch {
    throw refusal('credentials-unavailable', 'not-started')
  }
  if (typeof bearer !== 'string') throw refusal('credentials-unavailable', 'not-started')
  if (bearer === '') throw refusal('credentials-missing', 'not-started')
  if (bearer.length > BEARER_BYTES || !VISIBLE.test(bearer)) throw refusal('credentials-malformed', 'not-started')
  const headers: CredentialHeaders = { authorization: `Bearer ${bearer}` }
  // Listings, initialize and the end of a session carry the bearer only, as the front reads them.
  if (delegated === undefined) return headers
  if (delegation === undefined) {
    if (delegated) throw refusal('delegation-missing', 'not-started')
    return headers
  }
  if (!delegated) throw refusal('delegation-unexpected', 'not-started')
  if (!object(delegation) || typeof authorization !== 'string' || proof !== undefined && typeof proof !== 'string' || chain !== undefined && typeof chain !== 'string') throw refusal('credentials-unavailable', 'not-started')
  if (authorization === '') throw refusal('credentials-missing', 'not-started')
  if (authorization.length > DELEGATION_AUTHORIZATION_BYTES || !SPACED.test(authorization)) throw refusal('credentials-malformed', 'not-started')
  headers['delegation-authorization'] = authorization
  if (proof !== undefined) {
    if (proof === '' || proof.length > PROOF_BYTES || !VISIBLE.test(proof)) throw refusal('credentials-malformed', 'not-started')
    headers.dpop = proof
  }
  if (chain !== undefined) {
    if (chain === '' || !wellFormed(chain) || Math.ceil(Buffer.byteLength(chain, 'utf8') * 4 / 3) > CHAIN_ENCODED_BYTES) throw refusal('credentials-malformed', 'not-started')
    headers['delegation-chain'] = Buffer.from(chain, 'utf8').toString('base64url')
  }
  return headers
}
