// The host guide's TypeScript example (docs/design/gateway-bridge-host.md). The package's typecheck
// compiles it; it is neither built nor packed. tests/test_gateway_bridge_guide.py holds each region the
// guide shows to the guide's text, with this file's import of '../index.js' read as the package name.
// guide:imports
import type { AssistantSession } from '@judgment-pack/harness/engine'
import { createGatewayBridge, GatewayBridgeRefusal, type GatewayBridge, type GatewayBridgePin, type GatewayCredentialsCallback } from '../index.js'
// end

// guide:credentials
/** What the host holds for one run and one principal. */
export interface RunCredentials {
  /** The principal's bearer token for the gateway, current for this request. */
  token(signal: AbortSignal): Promise<string>
  /** Set only for a delegated run: the delegation made for this request's URL and method. */
  delegation?: (url: string, method: 'POST' | 'DELETE', signal: AbortSignal) => Promise<{ authorization: string, proof?: string }>
}

/** The callback the helper asks before every request it sends. */
export function credentialsFor(run: RunCredentials): GatewayCredentialsCallback {
  return async (request, signal) => {
    const bearer = await run.token(signal)
    // A delegation goes with every call of a delegated run, and with nothing else.
    if (request.purpose !== 'call' || run.delegation === undefined) return { bearer }
    return { bearer, delegation: await run.delegation(request.url, request.method, signal) }
  }
}
// end

// guide:make
/** One helper for one run and one principal, made from the declaration the person approved. */
export async function openGatewayTools(run: RunCredentials, pin: GatewayBridgePin): Promise<GatewayBridge> {
  try {
    return await createGatewayBridge({
      endpoint: 'https://gateway.example/mcp',
      credentials: credentialsFor(run),
      source: { id: 'tickets', trust: 'connected' },
      pin
    })
  } catch (error) {
    // A refusal here is the configuration's: the pin, the endpoint or the process. Nothing was sent.
    if (error instanceof GatewayBridgeRefusal) console.error(`gateway tools not offered: ${error.code}`)
    throw error
  }
}

/** Runs `body` with the helper's tools beside the host's own, and ends the front session after it. */
export async function withGatewayTools(session: AssistantSession, run: RunCredentials, pin: GatewayBridgePin, body: (session: AssistantSession) => Promise<void>): Promise<void> {
  const bridge = await openGatewayTools(run, pin)
  try {
    // Declare the tools as the helper built them: each is declared on bridge.source.
    await body({ ...session, hostTools: [...session.hostTools, ...bridge.tools] })
  } finally {
    await bridge.close()
  }
}
// end
