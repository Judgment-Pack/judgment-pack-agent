// The cross-repository leg (ADR-0034, test 12): the helper as a host uses it, against the MCP front of a
// real gateway at the pinned commit, with receipts signed by that gateway's own signer. The package verifies
// each receipt; nothing here signs one. scripts/gateway-receipt-check.mjs starts the producer and names its
// fixture in JP_AGENT_GATEWAY_FIXTURE. Without it these tests are skipped.
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { CONTEXT_DEFAULTS } from '@judgment-pack/harness/context/policy'
import type { DescriptorApproval } from '@judgment-pack/harness/descriptorSnapshot'
import type { HostTool, McpToolResult } from '@judgment-pack/harness/engine'
import type { SourceFigures } from '@judgment-pack/harness/execution/state'
import type { GatewayDescriptorPair, GatewayReceiptTrust } from '@judgment-pack/harness/gatewayReceipt'
import { GateViolation } from '@judgment-pack/harness/toolGate'
import { declareSources, SourceGate } from '@judgment-pack/harness/toolSources'
import { createGatewayBridge, GatewayBridgeRefusal, type CredentialRequest, type GatewayBridgePin } from './index.js'

/** One flow of the producer's fixture: a front, its signer's trust, the approved declaration and its provenance. */
interface LiveFront {
  engineVersion: string
  url: string
  snapshotText: string
  snapshotDigest: string
  tool: string
  trust: GatewayReceiptTrust
  approval: DescriptorApproval
  descriptors?: GatewayDescriptorPair
  stdio?: LiveFront
  engine57?: LiveFront
}

const fixturePath = process.env.JP_AGENT_GATEWAY_FIXTURE
const fronts = (): LiveFront => {
  const f = JSON.parse(readFileSync(fixturePath!, 'utf8')) as LiveFront
  if (f.stdio === undefined || f.engine57 === undefined) throw new Error('the producer\'s fixture lacks a flow')
  return f
}

/** The pin a host gives for the flow's approved declaration, with a descriptor pin for its binding. */
function pinOf(f: LiveFront, statement?: string): GatewayBridgePin {
  if (f.descriptors === undefined) throw new Error('the producer wrote no descriptor provenance for the live operation')
  const run = { ...f.descriptors, ...(statement === undefined ? {} : { statement }) }
  const name = f.approval.binding.slice(0, f.approval.binding.indexOf('@'))
  return { snapshot: new TextEncoder().encode(f.snapshotText), digest: f.snapshotDigest, approval: f.approval, trust: { ...f.trust, descriptors: { [name]: { approved: [run], run } } }, tools: [f.tool] }
}

async function make(f: LiveFront, pin: GatewayBridgePin) {
  const asked: CredentialRequest['purpose'][] = []
  const bridge = await createGatewayBridge({
    endpoint: f.url,
    credentials: request => { asked.push(request.purpose); return { bearer: 'synthetic-bridge-bearer' } },
    source: { id: 'tickets', trust: 'connected' },
    pin
  })
  return { bridge, asked }
}

async function gateFor(tool: HostTool) {
  const admitted = await declareSources([tool], [])
  expect(admitted.withheld).toEqual([])
  const rows: SourceFigures[] = []
  const gate = new SourceGate(admitted.entries, admitted.sources, CONTEXT_DEFAULTS, 'marker', (name, detail) => new GateViolation(name, detail), () => rows)
  return { gate, offered: admitted.hostTools[0]!, rows }
}

describe.skipIf(!fixturePath)('through a real gateway front (test 12)', () => {
  it('at engine version 58 the front holds the pin, and the package verifies the real signer\'s receipt', async () => {
    const all = fronts()
    for (const f of [all, all.stdio!]) {
      expect(f.engineVersion).toBe('58')
      const { bridge, asked } = await make(f, pinOf(f))
      try {
        expect(await bridge.currentDescriptorSnapshot()).toEqual(new TextEncoder().encode(f.snapshotText))
        const { gate, offered, rows } = await gateFor(bridge.tools[0]!)
        const out = await gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-1') as McpToolResult
        expect(out.isError).not.toBe(true)
        const event = gate.decorate({ type: 'tool_result', callId: 'call-1', name: offered.name, isError: false, text: '' })
        expect(event.type === 'tool_result' ? event.source?.receipt : undefined).toMatch(/^[0-9a-f]{64,}$/)
        expect(rows.find(row => row.source === 'tickets')).toMatchObject({ calls: 1, refused: 0 })
        expect(asked[0]).toBe('initialize')
        expect(asked.at(-1)).toBe('call')
      } finally {
        await bridge.close()
      }
    }
  })

  it('one version below, the signer mints another session than the call named, and the package withholds the result', async () => {
    const f = fronts().engine57!
    const { bridge } = await make(f, pinOf(f))
    try {
      const { gate, offered } = await gateFor(bridge.tools[0]!)
      await expect(gate.call(offered, { id: 7 }, new AbortController().signal, offered.execute, 'call-1')).rejects.toThrow('receipt verification failed')
    } finally {
      await bridge.close()
    }
  })

  it('refuses at the first observation a pin whose run capture names another statement, and sends no call', async () => {
    const f = fronts()
    const { bridge, asked } = await make(f, pinOf(f, 'sha256:' + 'e7'.repeat(32)))
    try {
      const error = await bridge.currentDescriptorSnapshot().then(() => undefined, (e: unknown) => e)
      expect(error).toBeInstanceOf(GatewayBridgeRefusal)
      expect(error).toMatchObject({ code: 'statement-changed', outcome: 'not-started' })
      expect(asked).not.toContain('call')
    } finally {
      await bridge.close()
    }
  })
})
