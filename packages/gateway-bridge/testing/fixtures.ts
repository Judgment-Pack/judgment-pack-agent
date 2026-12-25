// Synthetic fixtures for the helper's tests. Every key, digest, token and name here is made up: the binding
// is tickets@sha256:aa…, the run capture's statement digest is one repeated hex pair, and the signing key
// is generated per test run.
import { createHash, generateKeyPairSync, sign, type KeyObject } from 'node:crypto'
import { descriptorSnapshotDigest, type DescriptorApproval } from '@judgment-pack/harness/descriptorSnapshot'
import type { GatewayReceiptTrust } from '@judgment-pack/harness/gatewayReceipt'
import type { HostTool } from '@judgment-pack/harness/engine'
import type { GatewayBridge, GatewayBridgePin } from '../bridge.js'

export const canon = (v: unknown): string => Array.isArray(v) ? '[' + v.map(canon).join(',') + ']' : typeof v === 'object' && v !== null ? '{' + Object.keys(v).sort().map(k => JSON.stringify(k) + ':' + canon((v as Record<string, unknown>)[k])).join(',') + '}' : JSON.stringify(v)
export const digest = (v: string | Uint8Array) => 'sha256:' + createHash('sha256').update(v).digest('hex')
const commit = (label: string, v: unknown) => digest(Buffer.concat([Buffer.alloc(32), Buffer.from(label + canon(v))]))

/** The executor of the helper's own declaration of `tool`: the one way a call is run. */
export function execute(bridge: GatewayBridge, tool: string): HostTool['execute'] {
  const declared = bridge.tools.find(t => t.name === tool)
  if (declared === undefined) throw new Error(`no declaration of ${tool}`)
  return declared.execute
}

export const PLATFORM = 'tickets'
export const BINDING = 'tickets@sha256:' + 'a'.repeat(64)
export const AUTHORITY = 'gateway:test'
export const STATEMENT = 'sha256:' + 'b2'.repeat(32)
export const QUERY_DESCRIPTOR = 'sha256:' + 'd1'.repeat(32)
export const SIBLING_DESCRIPTOR = 'sha256:' + 'd2'.repeat(32)
export const UPDATE_DESCRIPTOR = 'sha256:' + 'd3'.repeat(32)
export const QUERY_SCHEMA = { type: 'object', properties: { id: { type: 'integer' } }, required: ['id'] }

export const taxonomies = (): DescriptorApproval['toolTaxonomies'] => ({
  query: { operation: 'read', effect: 'read-external' },
  sibling: { operation: 'read', effect: 'read-external', experimental: true },
  update: { operation: 'propose', effect: 'propose' }
} as DescriptorApproval['toolTaxonomies'])

export const approval = (): DescriptorApproval => ({ platform: PLATFORM, binding: BINDING, operation: 'live', toolTaxonomies: taxonomies() })

export function snapshotBytes(): Uint8Array {
  const t = taxonomies()
  return Uint8Array.from(Buffer.from(canon({
    snapshotVersion: '3', operation: 'live', platform: PLATFORM, binding: BINDING, capturedAt: '2026-10-25T00:00:00Z', policy: 1,
    server: { name: 'fixture', version: '1' },
    tools: {
      query: { taxonomy: t.query, descriptorDigest: QUERY_DESCRIPTOR, description: 'Reads one ticket.', inputSchemaText: JSON.stringify(QUERY_SCHEMA) },
      sibling: { taxonomy: t.sibling, descriptorDigest: SIBLING_DESCRIPTOR },
      update: { taxonomy: t.update, descriptorDigest: UPDATE_DESCRIPTOR }
    }
  })))
}

export interface Signer { key: KeyObject; pub: string; id: string }
export function signer(): Signer {
  const { privateKey, publicKey } = generateKeyPairSync('ed25519')
  const pub = publicKey.export({ format: 'der', type: 'spki' }).subarray(-32).toString('hex')
  return { key: privateKey, pub, id: digest(Buffer.from(pub, 'hex')).slice(7, 39) }
}

export interface Fixture {
  signer: Signer
  bytes: Uint8Array
  snapshot: string
  trust: GatewayReceiptTrust
  pin: (tools?: string[]) => GatewayBridgePin
}

export async function fixture(): Promise<Fixture> {
  const key = signer()
  const bytes = snapshotBytes()
  const snapshot = await descriptorSnapshotDigest(bytes)
  const run = { snapshot, statement: STATEMENT, binding: BINDING }
  const trust: GatewayReceiptTrust = { publicKey: key.pub, authority: AUTHORITY, descriptors: { tickets: { approved: [run], run } } }
  return { signer: key, bytes, snapshot, trust, pin: (tools = ['query']) => ({ snapshot: Uint8Array.from(bytes), digest: snapshot, approval: approval(), trust: structuredClone(trust), tools }) }
}

export const ARTIFACT = { content: [{ type: 'text', text: 'ticket seven' }], structuredContent: { id: 7 } }

/** The front's signed envelope for one call, in the session the call named, as the front's success answer carries it. */
export function envelope(f: Fixture, tool: string, args: unknown, session: string, artifact: unknown = ARTIFACT): Record<string, unknown> {
  const call = { tool, arguments: args }
  const receipt: Record<string, unknown> = {
    receiptVersion: '3', sessionId: session, callIndex: 0, prevSignature: null, kind: 'acquisition', authority: AUTHORITY, source: `${PLATFORM}/live`,
    argumentsCommitment: commit('args:', call), resultDigest: digest(canon(artifact)),
    acquisition: { shape: 'mcp', statement: commit('statement:', canon(call)), adapter: { name: 'adapter-mcp', version: '0', digest: 'sha256:' + '1'.repeat(64) }, endpoint: null, snapshot: null, peerIdentity: null, schema: null, upstreamToken: null, observedAt: '2026-10-25T00:00:00Z', descriptorProvenance: { snapshot: f.snapshot, statement: STATEMENT, binding: BINDING } },
    keyId: f.signer.id
  }
  receipt.signature = sign(null, Buffer.from('judgment-pack-gateway/receipt/3:' + canon(receipt)), f.signer.key).toString('hex')
  return { session, result: structuredClone(artifact), receipt, salts: { args: '0'.repeat(64), statement: '0'.repeat(64) } }
}

/** The MCP result the front answers a call with: the envelope as one text part and as structured content. */
export const callResult = (body: Record<string, unknown>) => ({ content: [{ type: 'text', text: canon(body) }], structuredContent: body })

/** The listing entry the front serves for one approved tool (gateway descriptor_start.go). */
export function listed(f: Fixture, tool: string, change: (meta: Record<string, unknown>) => void = () => undefined): Record<string, unknown> {
  const t = taxonomies()[tool]!
  const descriptor = { query: QUERY_DESCRIPTOR, sibling: SIBLING_DESCRIPTOR, update: UPDATE_DESCRIPTOR }[tool]!
  const meta: Record<string, unknown> = { operation: t.operation, effect: t.effect, ...(t.experimental ? { experimental: true } : {}), descriptorDigest: descriptor, 'io.judgment-pack/descriptorSnapshot': f.snapshot, 'io.judgment-pack/descriptorStatement': STATEMENT }
  change(meta)
  return { name: `${PLATFORM}.${tool}`, description: 'served', inputSchema: { type: 'object' }, _meta: meta }
}
