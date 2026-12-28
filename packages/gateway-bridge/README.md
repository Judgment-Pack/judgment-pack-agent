# @judgment-pack/gateway-bridge

An optional helper for hosts of `@judgment-pack/harness`. It is a client of one gateway's MCP front
over streamable HTTP, and it hands the harness one tool source whose tools call that front. The
design is [ADR-0034](../../docs/adr/0034-gateway-mcp-bridge.md).

The harness stays the judge. The helper returns the front's result untouched; the harness verifies
the gateway receipt, binds it to the call and records its signature. The helper never signs,
verifies or rewrites a receipt.

## Use

```ts
import { createGatewayBridge } from '@judgment-pack/gateway-bridge'

const bridge = await createGatewayBridge({
  endpoint: 'https://gateway.example/mcp',
  credentials: async (request, signal) => ({ bearer: await host.tokenFor(request, signal) }),
  source: { id: 'tickets', trust: 'connected' },
  pin: { snapshot, digest, approval, trust, tools: ['query'] }
})
// Declare bridge.source and bridge.tools to the harness as any other source and its tools.
// ...the run...
await bridge.close()
```

Make one helper for each run and principal. It holds one front session and one pin.

Declare the tools as the helper builds them. Each is declared on `bridge.source`, which carries
`gatewayReceipt`, so the harness verifies every result before anything of it is kept. The helper
has no executor apart from these declarations. A tool's `execute` is for its own declaration only.
Put on a source declared without `gatewayReceipt`, its call is refused with nothing sent, in a
delegated run or not: the harness hands such a call no gateway context, so the helper refuses it
(`not-admitted`), and under a delegation bound to a scope identifier the harness refuses the source
before the call. Put on another source that carries `gatewayReceipt`, the call runs, and the harness
holds its result to that source's receipt verification.

## Credentials

The host's `credentials(request, signal)` callback is asked before every request: the session's
`initialize`, the `initialized` notice, each listing, each call and the closing `DELETE`. The
request names its `purpose`, the endpoint text as given, the method and, for a call, the tool and
the harness's call id. It answers `{ bearer }`, and for a call in a delegated run also
`{ delegation: { authorization, proof?, chain? } }`. The helper keeps no credential between
requests and writes none to a message, an error or a log line. A callback that throws, answers late
or answers a malformed value refuses the request before anything is sent.

## The pin

`pin` is the approved descriptor snapshot: its canonical bytes, their digest, the approval record,
the gateway receipt trust (with a `descriptors` pin for the snapshot's binding) and the tools the
run may call. The helper refuses at make a trust with no descriptor pin, a pin that does not hold
together, and a tool the snapshot does not hold as `read-external`. Before each call the harness
asks the helper for the snapshot it observes; the helper lists the front's tools and refuses a
listing that names another snapshot, another statement or another taxonomy. It never re-pins.

## The endpoint

`https://` to any host, or `http://` only to a literal loopback address (`127.x.y.z` or `[::1]`).
No user name, password, query or fragment. A redirect is refused, never followed.

The helper uses the platform's own `fetch` and takes no proxy. It refuses to be made
(`transport-refused`) in a process where Node is set to send `fetch` through a proxy from the
environment: `NODE_USE_ENV_PROXY` set to a value other than empty, `0` or `false`, or
`--use-env-proxy` on the command line or in `NODE_OPTIONS`. A proxy would see every request, and
for a plain-http loopback endpoint the bearer in clear. It refuses the same way in a process
that tells Node to accept any certificate (`NODE_TLS_REJECT_UNAUTHORIZED` set to `0`). What the
helper cannot see is not covered: a `fetch` replaced before the helper's module loads, a proxy
set some other way, or certificate checks turned off after the helper is made.

## Refusals

Every refusal is a `GatewayBridgeRefusal`, an `AIFailureError` of class `tool-failed`, with a fixed
`code` from `GATEWAY_BRIDGE_CODES` and an `outcome`: `not-started` (the call did not reach the
gateway's tool), `refused` (the front refused it) or `unknown` (it may have run). The helper sends a
request once more only when the front answers that the session it named is unknown, and only once.
