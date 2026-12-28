# Hosting the gateway bridge helper

The gateway bridge helper is optional. It is a client of one gateway's MCP front, and it hands the
harness one tool source whose tools call that front. It comes in two languages: the TypeScript
package `@judgment-pack/gateway-bridge` and the Go package `go/gatewaybridge`. The design is
[ADR-0034](../adr/0034-gateway-mcp-bridge.md).

The harness stays the judge. The helper returns the front's answer as it came. The harness verifies
the gateway receipt, binds it to the call and records its signature. The helper never signs,
verifies or changes a receipt.

This page shows a host using the helper. The code on it is compiled: the TypeScript is
`packages/gateway-bridge/examples/host.ts` and the Go is `go/gatewaybridge/example_test.go`, and
`tests/test_gateway_bridge_guide.py` holds this page to both files.

## Install

**TypeScript.** Each release carries two archives at one version:
`judgment-pack-harness-<version>.tgz` and `judgment-pack-gateway-bridge-<version>.tgz`, with their
checksums and one build-provenance attestation over both ([releasing.md](../releasing.md)). Nothing
is published to a package registry. Before installing, check each archive and `checksums.txt`
against the attestation, and each archive against `checksums.txt`, as
[Verifying a release by hand](../releasing.md#verifying-a-release-by-hand) shows. Then install both
archives into the host's project. The helper has one peer, the harness at exactly its own version,
and no other dependency.

Install the harness once. The helper reads each call's receipt session from the copy of the harness
it resolves. A second copy, such as one nested under the helper, holds no session, so every call is
refused (`not-admitted`) and nothing is sent. `npm ls @judgment-pack/harness` should show one copy.

**Go.** The helper is a package of the module that holds `go/context`, at the same `go/<tag>`.
There is nothing more to install.

**The gateway.** The front must run at engine version 58 or later. Below 58 the gateway signs a
receipt for another session than the one the call named, and the harness withholds every result.

## Make one helper for each run and principal

Make the helper from the declaration the person approved, add its tools to the session beside the
host's own, and close it when the run ends. Making it sends nothing. The first request goes out at
the first observation or call.

<!-- example: packages/gateway-bridge/examples/host.ts imports -->
```ts
import type { AssistantSession } from '@judgment-pack/harness/engine'
import { createGatewayBridge, GatewayBridgeRefusal, type GatewayBridge, type GatewayBridgePin, type GatewayCredentialsCallback } from '@judgment-pack/gateway-bridge'
```

<!-- example: packages/gateway-bridge/examples/host.ts make -->
```ts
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
```

The same in Go:

<!-- example: go/gatewaybridge/example_test.go imports -->
```go
import (
	"context"
	"errors"
	"log"
	"net/http"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gatewaybridge"
)
```

<!-- example: go/gatewaybridge/example_test.go make -->
```go
// OpenGatewayTools makes one helper for one run and one principal, from the declaration the person
// approved. A nil transport leaves the helper its own.
func OpenGatewayTools(run RunCredentials, pin gatewaybridge.Pin, transport *http.Transport) (*gatewaybridge.Bridge, error) {
	options := gatewaybridge.Options{
		Endpoint:    "https://gateway.example/mcp",
		Credentials: run.Credentials,
		Source:      gatewaybridge.Source{ID: "tickets", Trust: "connected"},
		Pin:         pin,
	}
	// Set Transport only to a transport that is there: a nil *http.Transport in it is refused.
	if transport != nil {
		options.Transport = transport
	}
	bridge, err := gatewaybridge.New(options)
	var refusal *gatewaybridge.Refusal
	if errors.As(err, &refusal) {
		// A refusal here is the configuration's: the pin, the endpoint or the transport. Nothing was sent.
		log.Printf("gateway tools not offered: %s", refusal.Code)
	}
	return bridge, err
}

// WithGatewayTools runs body with the helper's tools beside the host's own, and ends the front
// session after it.
func WithGatewayTools(session runcontext.Session, run RunCredentials, pin gatewaybridge.Pin, body func(runcontext.Session) error) error {
	bridge, err := OpenGatewayTools(run, pin, nil)
	if err != nil {
		return err
	}
	defer func() { _ = bridge.Close() }()
	// Declare the tools as the helper built them: each is declared on bridge.Source().
	session.HostTools = append(append([]runcontext.HostTool(nil), session.HostTools...), bridge.Tools()...)
	return body(session)
}
```

Rules for the host:

- **One helper for each run and principal.** It holds one front session and one pin for its life.
  A new principal, a new pin or a new run is a new helper.
- **Declare the tools as the helper built them.** Each tool is declared on the helper's source,
  which carries `gatewayReceipt`, so the harness verifies every result before it keeps any of it.
  Do not call a tool's `execute` yourself, and do not put it on another source. Put on a source
  without `gatewayReceipt`, its call is refused with nothing sent, in a delegated run or not, in
  both languages: the harness hands such a call no gateway context (`not-admitted`), and under a
  delegation bound to a scope identifier it refuses the source before the call.
- **Close the helper when the run ends.** Closing ends the front session. Every later call and
  observation is refused (`not-admitted`). Closing while the session's `initialize` is in flight
  waits for it, within the helper's observation bound, sends no `notifications/initialized` after
  it, and ends the session the front opened. A second close answers when the first has ended the
  session. Never close the helper from the credentials callback, in either language: close waits
  for the request the callback is serving.
- **Name the source as the gateway serves it.** `id` and `trust` are the host's. Where the front
  serves a scope, declare it as the source's `gatewayScope`: the helper sends no scope, and the
  harness refuses a receipt of another scope.

## The credentials callback

The helper asks the host's callback before every request it sends: the session's `initialize`, the
`initialized` notice, each listing, each call and the `DELETE` that ends the session. It keeps
nothing the callback answers past that request, and it writes no credential to a message, an error
or a log line.

<!-- example: packages/gateway-bridge/examples/host.ts credentials -->
```ts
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
```

<!-- example: go/gatewaybridge/example_test.go credentials -->
```go
// RunCredentials is what the host holds for one run and one principal.
type RunCredentials struct {
	// Token answers the principal's bearer token for the gateway, current for this request.
	Token func(ctx context.Context) (string, error)
	// Delegation is set only for a delegated run: the delegation made for this request's URL and method.
	Delegation func(ctx context.Context, url, method string) (gatewaybridge.Delegation, error)
}

// Credentials is the callback the helper asks before every request it sends.
func (run RunCredentials) Credentials(ctx context.Context, request gatewaybridge.CredentialRequest) (gatewaybridge.Credentials, error) {
	bearer, err := run.Token(ctx)
	if err != nil {
		return gatewaybridge.Credentials{}, err
	}
	// A delegation goes with every call of a delegated run, and with nothing else.
	if request.Purpose != gatewaybridge.PurposeCall || run.Delegation == nil {
		return gatewaybridge.Credentials{Bearer: bearer}, nil
	}
	delegation, err := run.Delegation(ctx, request.URL, request.Method)
	if err != nil {
		return gatewaybridge.Credentials{}, err
	}
	return gatewaybridge.Credentials{Bearer: bearer, Delegation: &delegation}, nil
}
```

- **Answer under the request's signal.** The callback gets the request's signal (Go: its
  context). A callback that throws, answers after the signal ends or answers another shape refuses
  the request (`credentials-unavailable`), and nothing is sent.
- **The bearer.** Not empty, at most 8 KiB, visible ASCII only. The next request asks again. A
  token refreshed after a call's `401` is used on the next request. After a `401` on a listing the
  helper lists once more and asks the callback again; a second `401` ends the source for the run
  ("Refusals", below). So keep the token current before each request rather than relying on that
  one retry.
- **The delegation.** In a delegated run every call needs one (`delegation-missing`). In a run with
  no delegation a delegation is refused (`delegation-unexpected`). Listings, `initialize` and the
  end of the session carry the bearer only. The authorization value is at most 256 bytes, the proof
  at most 8,192 bytes, and the chain at most 32 KiB once encoded.
- **The proof.** Make a DPoP proof for the request's `url` and `method` exactly as handed over. The
  `url` is the endpoint text as configured, byte for byte, which is the URL the front checks a
  proof against. The helper never makes, changes or reuses a proof.

## The descriptor pin

The pin is what the person approved, and the host holds it apart from the front:

- `snapshot`: the descriptor snapshot's canonical bytes, and `digest`: their approved digest;
- `approval`: the independently approved context (platform, binding, operation `live` and each
  tool's taxonomy);
- `trust`: the gateway receipt trust (the signer's public key and authority), with a descriptor pin
  for the binding in `trust.descriptors`: the approved captures and the run's capture, each a
  snapshot digest, a statement digest and a binding;
- `tools`: the tools the run may call, each named as the snapshot names it and each declared
  `read-external`.

The helper checks the pin four times. When it is made, the pin must hold together, and a trust
without a descriptor pin for the binding is refused (`descriptor-pin-missing`). At every
observation it lists the front's tools and compares each listed tool with the pin. At every call
it names the pinned snapshot, so the front refuses the call once it no longer serves it. After every
call the harness holds the receipt's descriptor provenance to the pin.

When the front serves something other than the pin, the observation is refused and the harness
refuses every tool of the source for the rest of the run. Nothing re-pins. A changed declaration
needs a new approval, a new helper and a new run.

## The endpoint

- `https://` to any host, or `http://` only to a literal loopback address: `127.x.y.z` or
  `[::1]`. `http://localhost` is refused, since the helper cannot hold a name lookup to loopback.
- No user name, password, query or fragment. Go also refuses a host name with a percent sign.
- The endpoint text is kept as given and every request goes to it. The helper takes no address
  from an answer, and it refuses a redirect (`redirected`) instead of following it.

## Transport and proxy

**TypeScript.** The helper uses the platform's own `fetch` and takes no transport setting from the
host. It refuses to be made (`transport-refused`) in a process where Node sends `fetch` through a
proxy from the environment: `NODE_USE_ENV_PROXY` set to a value other than empty, `0` or `false`,
or `--use-env-proxy` on the command line or in `NODE_OPTIONS`. Run the host without them. It
refuses the same way in a process that tells Node to accept any certificate,
`NODE_TLS_REJECT_UNAUTHORIZED` set to `0`: the bearer would go to whatever answers for the
endpoint. Give Node the gateway's certificate authority (`NODE_EXTRA_CA_CERTS`) instead.

**Go.** Leave `Options.Transport` nil for the helper's own transport: Go's default settings, with no
proxy from the environment. Or give an `*http.Transport`; the helper copies it when it is made, so a
later change to it has no effect. The helper refuses (`transport-refused`):

- any other `http.RoundTripper`, and a nil `*http.Transport`;
- a transport whose TLS configuration skips certificate checks;
- a transport that dials TLS itself (`DialTLS` or `DialTLSContext`);
- a transport whose proxy is `http.ProxyFromEnvironment`;
- for an `http` endpoint, a transport with any proxy, since the proxy would see the bearer in clear.

For an `https` endpoint, a proxy the host names in its transport is the host's choice.

## Refusals

Every refusal is a `GatewayBridgeRefusal` in TypeScript and a `*gatewaybridge.Refusal` in Go, with a
fixed `code` and an outcome. In both languages it is a tool failure of class `tool-failed`, so the
harness records it as the call's failure.

- `not-started`: the request did not reach the gateway's tool. A call refused so may be sent
  again. A listing refused so ends the source for the run (below the table).
- `refused`: the front or the signer refused it.
- `unknown`: it may have run. Find out from the gateway's records before sending it again.

The helper sends a call once more only when the front answers that the session it named is
unknown, and only once. A refusal never falls back to a call without the pin, the bearer or the
delegation.

| Code | When | Outcome | What the host does |
|---|---|---|---|
| `endpoint-refused` | at make: the endpoint breaks the endpoint rule | not-started | Fix the endpoint. |
| `transport-refused` | at make: a proxy from the environment, or a Go transport the rule refuses | not-started | Start the process without the proxy switch, or give a transport the rule takes. |
| `descriptor-pin-missing` | at make: the trust has no descriptor pin for the binding | not-started | Add `trust.descriptors` for the binding from the approved declaration. |
| `pin-mismatch` | at make: the bytes, the digest and the approval do not hold together | not-started | Take the approved declaration again; do not edit the pin by hand. |
| `tool-not-pinned` | a tool the snapshot does not hold as `read-external` | not-started | Name only tools the approved snapshot holds. |
| `not-admitted` | no gateway context on the call, a second copy of the harness, or a closed helper | not-started | Install the harness once, declare the tools as built, and stop calling after `close`. |
| `credentials-unavailable` | the callback threw, answered late or answered another shape | not-started | Fix the token source; the call may be tried again. |
| `credentials-missing` | an empty bearer or authorization value | not-started | Answer a token. |
| `credentials-malformed` | a value over its bound, or one a header cannot carry | not-started | Answer the value as the gateway issued it. |
| `delegation-missing` | a call in a delegated run without a delegation | not-started | Answer the delegation for every call of the run. |
| `delegation-unexpected` | a delegation in a run with no delegation | not-started | Answer the bearer only. |
| `request-too-large` | a message over 1 MiB, the front's bound | not-started | The call's arguments are too large for the front. |
| `protocol-mismatch` | `initialize` names another protocol version, no tools, or another server name than the trust's authority | not-started | Check that the endpoint is this gateway's front and the trust its authority. |
| `unauthenticated` | the front answered `401` | not-started, or refused on a call | Refresh the token; the next request asks the callback again. |
| `forbidden` | the front answered `403` | not-started | The principal may not use the front; ask the gateway's operator. |
| `transport-session-expired` | the session was unknown again after the one resend | not-started | Try again later. |
| `busy` | the front is full or closed for maintenance, and forwarded nothing | not-started | Try again after a pause. |
| `refused-by-front` | any other `4xx` from the front | not-started | Check the endpoint and the front's configuration. |
| `redirected` | the front answered a redirect | not-started | Configure the endpoint the front answers itself. |
| `rpc-error` | a JSON-RPC error: an unknown tool or invalid arguments | not-started | The front does not serve the call as sent; check the declaration. |
| `snapshot-not-served` | the front no longer serves the pinned snapshot | not-started | Take a new approval; a new helper in a new run. |
| `gateway-refused` | a tool error from the signer or the front | refused for a `4xx` other than `408`, otherwise unknown | Read the outcome: refused is final; unknown may have run. |
| `outcome-unknown` | the front says the outcome is unknown | unknown | Find out from the gateway's records before any retry. |
| `timeout` | the call's deadline or abort came after sending | unknown | Find out before any retry; raise the source's call bound if reads are slow. |
| `connection-failed` | the connection failed or dropped | unknown | Find out before any retry. |
| `answer-too-large` | an answer past its bound | unknown | Find out before any retry; check the endpoint. |
| `malformed-answer` | an answer that is not one JSON-RPC response to the request | unknown | Find out before any retry; check that the endpoint is the front. |
| `snapshot-changed` | the listing names another snapshot than the pin, or a listed tool's descriptor digest differs from it | not-started | The source is refused for the run. Take a new approval. |
| `statement-changed` | the listing names another statement than the pin | not-started | The source is refused for the run. Take a new approval. |
| `tool-unlisted` | an authorized tool is not listed | not-started | The source is refused for the run. Check the gateway's declaration. |
| `taxonomy-changed` | a listed tool's taxonomy differs from the pin | not-started | The source is refused for the run. Take a new approval. |
| `snapshot-unnamed` | the listing names no snapshot | not-started | The source is refused for the run. The gateway must pin a snapshot for the platform. |
| `list-malformed` | the listing is not as the front sends one | not-started | The source is refused for the run. Check the endpoint. |

The last six are the observation's alone. The harness then refuses every tool of the source for the
rest of the run, before any call.

**Any refusal at an observation ends the source for the run**, not only those six. The harness
asks the helper for the snapshot it observes before each call, the helper lists the front's tools,
and the harness reads a listing that failed as a listing that changed. One failure for a passing
reason no longer does that: the helper lists once more before it gives up, within the same
observation bound (10 seconds by default), and the second answer is checked as a first one is. The
passing reasons are a timeout, a failed or dropped connection, and a front that answered `503`,
`429` or `401`, at the listing or at the `initialize` that opens its session. Between the two the
helper waits only for a `Retry-After` the front names in seconds, and for at most one second. An
expired session already had its one resend, and that resend is the second listing.

Two failures do end the source: if the second listing fails too, or the first failed for any other
reason (a `403`, another `4xx`, a redirect, an answer that fails a check), that call and every later
call of the source in the run are refused, with nothing sent for them. The host then sees the
harness's violation, which says the tool list is no longer the approved one, and not the helper's
code. "Try again" in the table holds for a call's own request. After a refused listing, try again
in a new run with a new helper. An expired token usually shows at a listing first: answer a current
token from the callback every time.

Each listing now has at most half the observation bound before the helper ends it and lists once
more. A front that takes longer than that for every listing fails the observation where it used to
answer; raise the bound (at most 30 seconds) for such a front.

A call runs under the source's call bound, 30 seconds by default. The front waits up to 45 seconds
for the gateway, so a slow read can end `timeout` with an unknown outcome under the default. A host
that needs more raises the bound in its policy. An observation is bounded by the helper itself:
10 seconds by default, at most 30.

## What the helper does not establish

- **One helper for each run and principal** is a rule for the host. The helper does not enforce it:
  a call names no run or principal it could check. A helper shared between runs or principals
  shares one front session and its rate window, so one caller's calls can be refused for the
  other's, and one caller's close ends the other's tools. No result or receipt crosses between them.
- **A context the host makes (TypeScript).** The package's internal `beginGatewayInvocation` can be
  imported. A host that makes a gateway context with it and calls a tool's `execute` itself gets
  the front's result, unverified, in its own code. Call tools only through the harness.
- **A replaced `fetch` or another proxy (TypeScript).** A `fetch` replaced before the helper's module
  loads, or a proxy set by any means other than Node's environment switch, is not noticed.
- **Certificate checks turned off later (TypeScript).** Node reads `NODE_TLS_REJECT_UNAUTHORIZED`
  at each connection. The helper reads it when it is made, so a process that sets it to `0`
  afterwards is not noticed.
- **The front's listing is not signed.** An observation compares the listing with the pin; the
  signed proof is the receipt, which the harness verifies.
- **Out of scope.** Tokens and DPoP proofs are the host's to obtain, refresh and make. The helper
  speaks to a gateway's MCP front only, over streamable HTTP: no other MCP server, no stdio, no
  paging of a listing, no seal tool, no key-admission lookups, no passthrough headers, and live
  `read-external` reads only.
