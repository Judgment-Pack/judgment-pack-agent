import { AIFailureError } from '@judgment-pack/harness/failures'

/** The closed list of refusal codes (ADR-0034 §4 and §6). */
export const GATEWAY_BRIDGE_CODES = [
  'endpoint-refused',
  'transport-refused',
  'descriptor-pin-missing',
  'pin-mismatch',
  'tool-not-pinned',
  'not-admitted',
  'credentials-unavailable',
  'credentials-missing',
  'credentials-malformed',
  'delegation-missing',
  'delegation-unexpected',
  'request-too-large',
  'protocol-mismatch',
  'unauthenticated',
  'forbidden',
  'transport-session-expired',
  'busy',
  'refused-by-front',
  'redirected',
  'rpc-error',
  'snapshot-not-served',
  'gateway-refused',
  'outcome-unknown',
  'timeout',
  'connection-failed',
  'answer-too-large',
  'malformed-answer',
  'snapshot-changed',
  'statement-changed',
  'tool-unlisted',
  'taxonomy-changed',
  'snapshot-unnamed',
  'list-malformed'
] as const

export type GatewayBridgeCode = (typeof GATEWAY_BRIDGE_CODES)[number]
export type GatewayBridgeOutcome = 'not-started' | 'refused' | 'unknown'

/** One fixed sentence per code. Nothing the host, the callback or the front wrote is ever added. */
const SENTENCES: Record<GatewayBridgeCode, string> = {
  'endpoint-refused': 'The gateway endpoint is not https, or http to a literal loopback address, with no user information, query or fragment.',
  'transport-refused': 'The helper setting given is not one it takes, or the process sends fetch through a proxy from the environment.',
  'descriptor-pin-missing': 'The receipt trust holds no descriptor pin for the approved binding.',
  'pin-mismatch': 'The approved snapshot, its digest, its approval and the receipt trust do not agree.',
  'tool-not-pinned': 'The tool is not one the approved snapshot and approval hold for this helper.',
  'not-admitted': 'The call is outside an admitted gateway invocation, or the helper is closed.',
  'credentials-unavailable': 'The credentials callback failed, overran the deadline or answered another shape.',
  'credentials-missing': 'The credentials callback answered an empty credential.',
  'credentials-malformed': 'The credentials callback answered a value over its bound or one a header cannot carry.',
  'delegation-missing': 'The run is delegated and the credentials callback answered no delegation.',
  'delegation-unexpected': 'The run is not delegated and the credentials callback answered a delegation.',
  'request-too-large': 'The message is over the front\'s 1 MiB bound, or cannot be written as JSON.',
  'protocol-mismatch': 'The front answered another protocol version, no tools capability, or another server name than the trust\'s authority.',
  'unauthenticated': 'The front refused the bearer.',
  'forbidden': 'The front refused the request as forbidden.',
  'transport-session-expired': 'The front did not know the transport session again after one new session.',
  'busy': 'The front is busy and forwarded nothing.',
  'refused-by-front': 'The front refused the request.',
  'redirected': 'The front answered with a redirect, which the helper never follows.',
  'rpc-error': 'The front answered a JSON-RPC error.',
  'snapshot-not-served': 'The front no longer serves the approved descriptor snapshot.',
  'gateway-refused': 'The gateway refused the call.',
  'outcome-unknown': 'The front does not know whether the call ran.',
  'timeout': 'The deadline passed or the call was aborted.',
  'connection-failed': 'The connection to the front failed.',
  'answer-too-large': 'The front\'s answer is over its bound.',
  'malformed-answer': 'The front\'s answer is not one JSON-RPC response to this request.',
  'snapshot-changed': 'The front lists the tool under another descriptor snapshot.',
  'statement-changed': 'The front lists the tool under another descriptor statement.',
  'tool-unlisted': 'The front does not list an approved tool.',
  'taxonomy-changed': 'The front lists the tool with another taxonomy than the approved one.',
  'snapshot-unnamed': 'The front lists the tool with no descriptor snapshot.',
  'list-malformed': 'The front\'s tool list is malformed.'
}

const FRONT_CODE = /^[a-z0-9_-]{1,64}$/
const OUTCOME: Record<GatewayBridgeOutcome, string> = {
  'not-started': ' The call did not run.',
  refused: ' The call was refused.',
  unknown: ' Whether the call ran is unknown.'
}

/**
 * Every failure of the helper. It is a tool failure in the package's catalogue, so a host tool can
 * throw it as it is; `code` is the helper's, `outcome` the catalogue's, and `frontCode` the front's
 * own code where it has the safe form. It carries no cause and no text from anyone else.
 */
export class GatewayBridgeRefusal extends AIFailureError {
  readonly code: GatewayBridgeCode
  readonly outcome: GatewayBridgeOutcome
  readonly frontCode?: string

  constructor(code: GatewayBridgeCode, outcome: GatewayBridgeOutcome, frontCode?: unknown) {
    const front = typeof frontCode === 'string' && FRONT_CODE.test(frontCode) ? frontCode : undefined
    const sentence = SENTENCES[code] + (front === undefined ? '' : ` The front's code is ${front}.`) + OUTCOME[outcome]
    super({ version: 1, code: 'tool-failed', source: 'tool', outcome, detail: `GatewayBridgeRefusal ${code}: ${sentence}` })
    this.name = 'GatewayBridgeRefusal'
    this.code = code
    this.outcome = outcome
    if (front !== undefined) this.frontCode = front
  }
}

export const refusal = (code: GatewayBridgeCode, outcome: GatewayBridgeOutcome, frontCode?: unknown) => new GatewayBridgeRefusal(code, outcome, frontCode)
