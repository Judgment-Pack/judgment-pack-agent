# ADR-0034: A host-side bridge to a gateway's MCP front

Status: proposed. 0034 is a placeholder, assigned at merge. Builds on
[ADR-0006](0006-tool-sources.md), [ADR-0027](0027-tool-taxonomy.md) and
[ADR-0029](0029-agent-principals.md). Issue #376. It changes nothing in ADR-0006: the adapter still
holds no MCP client for a tool source and executes no tool.

## Context

A host that offers a gateway's live tools to a run reaches them through the gateway's MCP front
(`gateway mcp`, the gateway's `docs/design/mcp-server.md`). Under ADR-0006 that client is the host's.
Every such host writes the same code: it sends the caller's token and, in a delegated run, the
delegation's credential, proof and chain on each call; it observes the descriptor snapshot the person
approved (agent#168); and it hands each answer back as the tool's result.

Part of this is already the package's, and the helper must not do it again:

- **Receipts.** For a source declared with `gatewayReceipt`, the package verifies the front's raw
  answer itself (`verifyGatewayResult`, TypeScript and Go), before anything of it is kept. It keeps
  the signed artifact as the result and the receipt's signature as `tool_result.source.receipt`. The
  verifier refuses a result with any member besides `content`, `structuredContent` and `isError`, so
  a host that sets `McpToolResult.receipt` itself makes its own receipt fail.
- **The pin.** In snapshot mode the package holds the approved snapshot bytes, asks the host's
  `currentDescriptorSnapshot()` before each call, approval decision and approved continuation, and
  refuses the source for the rest of the run when the answer differs or fails.
- **The receipt session and the scope.** The package draws a receipt session (`agent-` and 64 hex
  characters) for each gateway call and puts it, with a delegated run's scope, on the call's signal
  (`gatewayExecutionContext`, Go `GatewayInvocation`). Its verifier holds the receipt to that
  session, call index 0, and that scope.

The package does hold one MCP client: the Runtime's, from the pinned SDK, behind the tool gate
(`packages/harness/session.ts`). ADR-0006's rule is about tool sources, and it stays.

What the front serves, from the gateway's design:

- Two transports. Streamable HTTP: one endpoint, `POST` with JSON answers only, protocol
  `2025-06-18` only, no stream (`GET` is `405`). Stdio: one token for the life of the process,
  given at start in the environment, and no delegation.
- A caller's bearer in `Authorization`, checked on every request. A delegated call adds
  `Delegation-Authorization`, `DPoP` and `Delegation-Chain` (gateway ADR-0069), read from that
  request alone and relayed to that call's one acquisition.
- A call names its receipt session in `params._meta["io.judgment-pack/session"]`. From engine
  configuration version 58 a label of the package's `agent-` form is its own session id, so the
  receipt names the session the package drew.
- From engine version 55, each listed tool names its platform's snapshot and statement digests in
  `_meta` (`io.judgment-pack/descriptorSnapshot`, `io.judgment-pack/descriptorStatement`), and a
  call that names a snapshot in its own `_meta` is held to it (gateway ADR-0073). A call held to a
  snapshot the front no longer serves is refused with a tool error, code
  `descriptor-snapshot-not-served`, not with an HTTP `409`. The listing names the snapshot by
  digest; it never carries the snapshot's bytes. A tool's `_meta` names `experimental` only when it
  is true.
- From engine version 56, each refusal the front answers itself carries its code, from one closed
  table: at the transport (an HTTP status, with `code` in the JSON body) or inside a tool error.
- The front counts a transport session's calls in one rate window (`mcp.callsPerMinute`).
- A successful call answers one text part and `structuredContent`, both `{session, result, receipt,
  salts}`. A refusal carries `isError` and one of three shapes: the signer's refusal, an outcome the
  front does not know, or the front's own refusal.
- The front never follows a redirect on its own forward, and answers every request itself.

## Decision

Ship an optional helper package for hosts. It is the host's code, running in the host's process,
called from the host tools it declares. It is a client of one gateway's MCP front and nothing else.

### 1. Where it lives, and how it is released

- **TypeScript:** a second workspace, `packages/gateway-bridge`, published as
  `@judgment-pack/gateway-bridge`. It declares `@judgment-pack/harness` as a peer dependency at the
  exact same version, so a host has one copy of the harness. That matters: the receipt session is
  found by the call's signal in the harness's own module state, and a second copy would find none,
  which the helper refuses (below).
- **Go:** a package of the existing module, `go/gatewaybridge`
  (`github.com/Judgment-Pack/judgment-pack-agent/go/gatewaybridge`). It adds no module and no
  dependency.
- **Versions.** Lockstep with the harness. The same release tag builds both packages at one
  version, and Go's `go/<tag>` covers the Go package. The helper builds against the harness's
  published entry points only, never a relative path into `packages/harness`, so it builds against
  what hosts get.
- **The direction.** The helper may import the harness. The harness and the Go adapter packages may
  never import the helper. A test under `tests/`, run by the existing Python step with nothing to
  install, fails when any file under `packages/harness` names `@judgment-pack/gateway-bridge` or a
  path into `packages/gateway-bridge`; when `packages/harness/package.json` lists the helper in any
  dependency field; when any Go file outside `go/gatewaybridge` imports the helper's path; or when
  the helper reaches into `packages/harness` by a relative path. Each of the four rules is
  mutation-checked once.

Both languages ship in this line, TypeScript first (choices settled, below). The design is the same
in both, except where the Go package differs:

- A percent-encoded host in the endpoint is refused (`endpoint-refused`). The TypeScript package
  takes it as the platform's URL parser decodes it.
- Arguments that are not valid UTF-8 are refused before anything is sent, under the code the build
  uses for arguments no JSON text carries (`request-too-large`).
- A transport that takes its proxy from the environment is refused (`transport-refused`), where the
  TypeScript package refuses a process set to send `fetch` through one (§3).

In both languages the credentials callback must not call close. Close waits for the request the
callback is serving, so it would wait on itself. In Go, `Close` waits for every request in flight:
a callback that ignores its context holds that request, and `Close` with it, until it returns. In
TypeScript, `close()` waits for an `initialize` in flight: a callback that waits for `close()` while
serving it holds the `initialize`, and `close()` with it, until the `initialize`'s own bound ends.

### 2. Its own minimal client, over streamable HTTP only

The helper speaks the front's profile and no more: `initialize`, `notifications/initialized`,
`tools/list` and `tools/call`, as one JSON-RPC message per `POST`, `Accept: application/json`,
`MCP-Protocol-Version: 2025-06-18`, and `DELETE` to end the transport session when the host closes
the helper. It keeps the `Mcp-Session-Id` the front gives, one transport session per helper.

**One helper per run, or per principal.** A transport session shares the front's rate window, so
callers that shared a helper would share that window, and one caller's calls could refuse
another's. A helper is made for one run, or for one principal, and is not shared between callers.

It does not use the MCP SDK the harness pins for the Runtime. The front's profile is small and
fixed. The SDK is a general client: it negotiates among protocol versions, can run an authorization
flow, can open a stream and checks answers against its own schemas. Each is behaviour the helper
would have to turn off and keep off across SDK upgrades, and the receipt verifier needs the front's
result exactly as sent. The Go module has no MCP client at all, and one design in both languages
reads one set of vectors.

So no third-party dependency is added in either language. The TypeScript helper uses the platform's
own `fetch`, never one a host supplies; the Go helper uses `net/http`. The dependency inventory (`docs/dependencies.md`, generated
and checked) changes only by the new workspace's own link record, which the generator excludes as
first-party. Every third-party pin stays exact and unchanged. A later front that serves more of the
protocol is a new decision, not an SDK upgrade.

Stdio is not served. The front takes its token once, from the environment, at start, and carries no
delegation there. That contradicts §3.

### 3. Credentials come from the host on every request

The host gives one callback. The helper calls it once for each HTTP request it sends: an
`initialize`, a listing or a call. It hands the callback what the request is (its purpose, the
endpoint URL, the method `POST`, and for a call the tool and the call id) and the request's signal.
The URL it hands over is the helper's fixed endpoint text, byte for byte as configured, never a
normalized URL: the front accepts a proof only for its public URL exactly as written (the gateway's
`docs/design/mcp-server.md`).
The callback answers a bearer and, for a call in a delegated run, the delegation: the credential's
`Authorization` value, its DPoP proof, and the chain's JSON text. The host makes the proof for the
URL and method it was handed. The helper never makes, changes, re-signs or reuses a proof.

- **Held for one request.** The answer is used for that one request and then dropped. Nothing is
  kept on the helper, the transport session, a closure or a map, and the next request asks again.
  The helper reads no credential, and nothing else, from the environment or a file. In Go,
  `gatewaybridge.Credentials` prints as redacted under every formatting verb.
- **Never shown.** No credential, header value, request body or callback error appears in an
  error, a log line, a URL or a record. The helper writes no log. Its refusals carry fixed text
  and no cause.
- **Checked before sending.** An empty bearer, a value over its bound (the bearer 8 KiB, the
  helper's own bound; the credential 256 bytes, the proof 8,192 bytes, the encoded chain 32 KiB, the
  front's bounds) or a value a header cannot carry (a control character or a byte outside visible
  ASCII) refuses the request; nothing is sent. The helper encodes the chain as unpadded base64url of
  its bytes, the form the front reads.
- **Delegation follows the run.** In a delegated run (the call's gateway context carries a scope:
  TypeScript `scope !== undefined`, Go `Delegated`), a call without a delegation is refused
  (`delegation-missing`): sent under the bearer alone it would run with the bearer's whole reach.
  A delegation offered in a run with no delegation is refused too (`delegation-unexpected`), so the
  run's records and the receipt never disagree about it. Listings and `initialize` carry the bearer
  only, as the front reads them.
- **The scope is the front's.** The front takes no scope from a client. The helper sends none. The
  host declares the front's scope as the source's `gatewayScope`, and the package refuses a mismatch
  before the call leaves the host and withholds a receipt of another scope (ADR-0029).
- **On `401`.** The helper refuses the request (`unauthenticated`). It does not retry, does not
  read the challenge's metadata address, fetches no document and starts no authorization flow. The
  next request asks the callback again, so a token refreshed after a call's `401` is used on the
  next request. A `401` on a listing is different: the package reads an observation that fails as
  one that changed ("The pin", above) and refuses the source for the rest of the run. So the
  observation lists once more after a `401`, with the callback asked again, as it does after the
  other passing failures (note of 2026-12-28, below); a second refusal ends the source for the run.
  Within a run, "try again" holds otherwise for a call's own request only. On `initialize` or a
  listing the outcome is `not-started`. On a `tools/call` it is
  `refused`: the front may have forwarded the call, and the `401` may be the signer refusing the
  bearer. A delegated call's `401` arrives as a tool error from the signer, and is refused as one
  (`gateway-refused`), never as a refused bearer.
- **On `403`.** Refused (`forbidden`), with no retry. The helper sets no `Origin` header.
- **On a redirect.** Any `3xx`, an opaque redirect, or an answer whose final URL is not the
  endpoint is refused (`redirected`). Nothing is followed, to another origin or the same one: the
  front answers every request itself, so a redirect is never the front's. Redirects are refused at
  the request itself. The TypeScript helper calls the platform's own `fetch` with
  `redirect: 'manual'`, and never takes a `fetch` from the host: a followed redirect to another
  origin drops only `Authorization`, and would carry the delegation headers there. The Go helper
  sets `CheckRedirect` on its own copy of a client, never on a client the host gave.
- **The endpoint.** Fixed when the helper is made, and kept as the text given: `https`, or `http`
  to a literal loopback IP address only (`127.0.0.0/8`, or `[::1]`). The build takes no name as
  loopback: `http://localhost` is refused, since the platform resolves a name and the helper cannot
  hold that lookup to loopback. Nothing else is treated as loopback. No user information, query or
  fragment. Any other endpoint refuses to make the helper (`endpoint-refused`). Every request goes
  to it. No address is ever taken from an answer. Go's client takes
  no proxy from the environment; a host that needs one gives its own transport. For an `https`
  endpoint a proxy the host names in that transport is the host's choice. For an `http` endpoint
  any proxy is refused (`transport-refused`), even one the host names: it would receive the bearer
  and the delegation headers in clear.
- **No proxy from the environment.** Node's `fetch` sends through a proxy from the environment
  when the process is started so (`NODE_USE_ENV_PROXY`, or `--use-env-proxy`), which would carry
  every request there, and for a plain-http loopback endpoint the bearer in clear. The TypeScript
  helper refuses to be made (`transport-refused`) when `NODE_USE_ENV_PROXY` holds a value other
  than empty, `0` or `false`, or when `--use-env-proxy` is in `process.execArgv` or
  `NODE_OPTIONS`, the code Go gives a transport it does not take. Not
  established: a `fetch` replaced before the helper's module loads, which it takes as the
  platform's, or a proxy set by any other means.
- **TLS.** The helper never turns certificate verification off, in either language. A setting the
  host supplies may not lower certificate checks: the helper refuses to be made with a Go transport
  whose TLS configuration skips verification (`transport-refused`). In Go the host gives a
  `*http.Transport` or nothing. Any other round tripper is refused with the same code, since the
  helper cannot read what it does with certificates. The TypeScript helper takes no transport
  setting from the host, and refuses to be made (`transport-refused`) in a process that tells Node
  to accept any certificate, `NODE_TLS_REJECT_UNAUTHORIZED` set to `0` (found in the v0.20.0
  release review). Not established: the variable set after the helper is made, which Node reads at
  each connection.

### 4. The descriptor snapshot pin

**What is pinned.** The host gives what the person approved: the snapshot's canonical bytes and the
approved digest, the independently approved context (`descriptorApproval`), the receipt trust
(`gatewayReceipt`) and the names of the tools it authorizes, a subset of the snapshot's. The trust
must pin descriptor provenance for the binding (`trust.descriptors`, #396), and its run capture's
statement digest is pinned as well. Without that pin the helper refuses to be made
(`descriptor-pin-missing`): the package's verifier would read no provenance from the receipt, and
the hold would rest on the front's unsigned listing data alone (choices settled, below).

**When it is checked.**

1. When the helper is made. The bytes read as a snapshot, their digest is the approved one, the
   approval admits the snapshot and each authorized tool, each tool is in the snapshot, and each is
   declared `read-external`: the front serves live operations only, and the package verifies
   gateway receipts on `read-external` reads only. The trust holds a descriptor pin for the
   binding. Any failure refuses to make the helper (`tool-not-pinned`, `pin-mismatch`,
   `descriptor-pin-missing`), before a session starts.
2. At every observation. The helper's `currentDescriptorSnapshot()` lists the front's tools under
   the host's bearer. Each authorized tool must be listed as `<platform>.<tool>`; its `_meta` must
   name the pinned snapshot digest and the pinned statement digest; its `_meta` operation, effect,
   check kind and experimental flag must be the approved taxonomy's, where a `_meta` with no
   `experimental` member reads as false, in both languages; and where
   both the listing and the snapshot name the tool's descriptor digest, they must be equal. Then the
   observer returns the approved bytes. What it observed is their digest, which names those bytes.
   It never returns bytes the host did not give it.
3. At every call. The call's `_meta` names the pinned snapshot digest, so the front holds the call
   to that snapshot and refuses it once it no longer serves it.
4. After every call. The package's verifier holds the receipt's descriptor provenance to the
   host's pin. That check is the package's.

**When the front differs.** The observer throws a refusal (`snapshot-changed`,
`statement-changed`, `tool-unlisted`, `taxonomy-changed`, `snapshot-unnamed`, `list-malformed`).
The package then refuses every tool of the source for the rest of the run, before any call
(ADR-0006). Nothing re-pins: the helper keeps no listing, offers no way to adopt one, and holds one
pin for its life. A new pin is a new helper, made from a newly approved declaration, in a new run.
A front that names no snapshot (below engine version 55, or a platform that pins none) is refused,
never served unpinned.

### 5. Receipts and `callRef`

**The helper carries; the package verifies.** It returns the front's `tools/call` result exactly as
the front sent it. It adds nothing, removes nothing, reorders nothing and sets no `receipt` member.
The package verifies it in both languages before anything is kept, with refusals named by check
(#403). A second verifier in the helper would be a second reading of one rule, able to disagree
with the one whose records a reader trusts. The helper refuses to run for a source declared without
`gatewayReceipt`, so no result of its calls is ever kept unverified. The TypeScript build holds this
by its surface: a call runs only through the tool declarations the helper builds, each on the
source it builds with `gatewayReceipt`, and the helper offers no executor of its own for a host to
declare elsewhere. A call's gateway context names its receipt session and, in a delegated run, its
scope; it does not name the declaration. Both languages hold an executor lifted onto a source
without `gatewayReceipt` (note of 2026-12-28): the call gets no gateway context and is refused
(`not-admitted`) with nothing sent, or, under a delegation bound to a scope identifier, the package
refuses the source before the call. The Go harness begins a gateway invocation only for a source
that carries `gatewayReceipt`, under an unexported key. Lifted onto another source that carries
`gatewayReceipt`, the call runs, and the package holds its result to that source's receipt
verification.

**The session.** Each call names, as its receipt session, the session the package drew for it. A
call outside an admitted gateway invocation (no context on its signal, or a second copy of the
harness) is refused (`not-admitted`) and nothing is sent. Because the call names its session, the
front never sends it again in a new one. A front below engine version 58 mints another session id,
and the package withholds the result; the build's host guide states the minimum version.

**`callRef`.** The front does not send it to its client. It is the reference the gateway sends its
own binding in that binding's `tools/call` `_meta` (`judgment-pack/callRef`, beside
`judgment-pack/sessionId`), signed into the receipt where the operator opted the platform in
(gateway ADR-0060). The helper sends none and reads none. Where a receipt carries one, it is under
the signature the package verifies, and travels with the receipt the package keeps. Recording it
as a member of its own is a contract change, not decided here.

### 6. Failures

Every failure is a `GatewayBridgeRefusal` (Go `*gatewaybridge.Refusal`) with a `code` from a closed
list and an outcome in the failure catalogue's terms: `not-started` only where the helper sent
nothing, or the gateway's design says the front forwarded nothing; `refused` for a signer refusal
of status 400 to 499 other than 408; `unknown` otherwise. A signer's `5xx`, relayed inside a tool
error, is `unknown`. A refusal never falls back to an unpinned, unauthenticated or undelegated
call. A `tools/call` is never sent twice, except once more after an expired transport session
(choices settled, below).

**The front's refusals are read by their code, in the form the front sends them.** `busy` is read
from the front's own codes for an overload, where nothing was forwarded: `front_full`,
`admission_closed`, `sessions_full`, `front_identity_unavailable` and `front_dial_refused`. A code
alone is not enough: after a forward the front relays a signer's refusal inside a tool error with
the signer's status and code. So each code is read as `busy` only in the form the front itself
sends it (the gateway's `go/mcp_http.go` and `go/mcp.go`):

- at the transport, under the front's own HTTP `503`: `sessions_full`, when every transport
  session is open, on `initialize`. Any other status with a listed code is not read as `busy`;
- in a tool error with no `status` member and `outcome` `overload`: `front_full` (no queue place or
  forward slot) and `admission_closed` (closed for maintenance). These are sent with no status;
- in a tool error with `status` `503`: `front_identity_unavailable` and `front_dial_refused`, the
  forward the front did not send.

Anything else that carries a listed code falls to the refusal it would be without it: a tool error
is `gateway-refused`, by its status as above, and a transport `5xx` is `malformed-answer`.

The front's rate window (`mcp.callsPerMinute`) refuses a call with a tool error of outcome
`overload`, no status and `retryAfterSeconds`; from engine version 56 it carries the code
`call_rate_reached`, below it none. It is not one of the codes above, and is reported as
`gateway-refused` with an unknown outcome, under either engine version.
`snapshot-not-served` is the tool error with code `descriptor-snapshot-not-served`. A transport
`5xx` that carries none of these codes is not the front's, and is not read as `busy`: it is not a
JSON-RPC response, so it is `malformed-answer`, with an unknown outcome.

**The expired session.** The front answers an unknown, expired or ended transport session with
`404` before it handles the message, so nothing was forwarded. A `404` is read as that answer only
when all of these hold: the request carried `Mcp-Session-Id`; the status is `404`; the content type
is `application/json`; and the body's `code` is exactly `transport_session_unknown`, which the
front sends from engine version 56. Any other `404` is a refusal by the front
(`refused-by-front`), and is not sent again.

| Case | Code | Outcome |
|---|---|---|
| an endpoint not `https`, or `http` to a host other than a literal loopback IP; a host transport that skips certificate checks; a process set to send `fetch` through a proxy from the environment; a Go transport with any proxy for an `http` endpoint | `endpoint-refused`, `transport-refused` | not-started |
| the trust holds no descriptor pin (`trust.descriptors`) for the binding | `descriptor-pin-missing` | not-started |
| no gateway context on the call's signal; a call or an observation after the host closed the helper | `not-admitted` | not-started |
| the callback throws, overruns the deadline or answers another shape | `credentials-unavailable` | not-started |
| empty bearer; value over its bound or not header-safe | `credentials-missing`, `credentials-malformed` | not-started |
| delegated run without a delegation, or the reverse | `delegation-missing`, `delegation-unexpected` | not-started |
| a message over 1 MiB, the front's bound | `request-too-large` | not-started |
| a name the pin does not hold | `tool-not-pinned` | not-started |
| `initialize` names another protocol version, no tools capability, or a server name other than the trust's authority | `protocol-mismatch` | not-started |
| `401` on `initialize` or a listing | `unauthenticated` | not-started |
| `401` on a `tools/call` | `unauthenticated` | refused |
| `403` | `forbidden` | not-started |
| `404` with `code` `transport_session_unknown`, again after the one resend | `transport-session-expired` | not-started |
| the front's code `front_full`, `admission_closed`, `sessions_full`, `front_identity_unavailable` or `front_dial_refused`, in the form the front sends it (above) | `busy` | not-started |
| any other transport `4xx`, any other `404` among them | `refused-by-front` | not-started |
| a redirect | `redirected` | not-started |
| a JSON-RPC error (an unknown tool, invalid parameters) | `rpc-error` | not-started |
| the tool error with code `descriptor-snapshot-not-served` | `snapshot-not-served` | not-started |
| a tool error from the signer, or the front's own | `gateway-refused` | by its kind, as above; a signer's `5xx` is unknown |
| the front's `outcome: "unknown"` | `outcome-unknown` | unknown |
| the call's deadline or abort after sending | `timeout` | unknown |
| the connection fails or drops | `connection-failed` | unknown |
| an answer past its bound | `answer-too-large` | unknown |
| an answer that is not one JSON-RPC response to this request | `malformed-answer` | unknown |

The observer's codes in §4 are thrown to the package, which latches the source.

- **Timeouts.** A call runs under the signal the package hands `execute`: the source's call bound
  (`sourceCallMilliseconds`, 30,000 by default, at most `toolCallMilliseconds`). The helper adds
  no longer deadline. The front's own forward deadline is 45 seconds, so under the default bound a
  slow acquisition ends `timeout` with an unknown outcome; a host that needs it raises the policy's
  bound. An observation has no signal from the package, so the helper bounds its `initialize` and
  listing itself: 10 seconds by default, at most 30. An observation's two listings, where it sends
  a second, share that one bound (note of 2026-12-28, below).
- **Bounds.** A call's answer is read to at most four times `GATEWAY_RECEIPT_ENVELOPE_BYTES` plus
  4 KiB, the bound the package's verifier reads within plus the JSON-RPC wrapper. A listing is read
  to 8 MiB plus 64 KiB, the front's listing bound plus the wrapper. An `initialize` answer is read
  to 64 KiB. Reading stops at the bound and the body is dropped.
- **Malformed.** Every answer body is read with the package's strict JSON reader: strict UTF-8, no
  lone surrogate, no member named twice, nothing after the value. It must be one JSON-RPC 2.0
  response with the request's id and exactly one of `result` (an object) and `error`, under
  `Content-Type: application/json`. A listing has a `tools` list and no cursor. Past the framing,
  a call's result is the package's to judge.
- **Messages.** Each code has one fixed sentence. A front's code is copied into the refusal only
  when it is 1 to 64 lowercase letters, digits, hyphens and underscores; the front's error text is
  never copied.

### 7. Out of scope

- Any other MCP server. A public MCP server, or a gateway reached without its front, stays the
  host's, as ADR-0006 says.
- Stdio, streams, other protocol versions, and paging a listing.
- The seal tool and sealing receipt sessions; key-admission lookups (`GatewayReceiptTrust.admission`);
  a source's `currentIdentity`; passthrough headers (gateway ADR-0070). A tool whose binding refuses
  a call without its passthrough header cannot be called through the helper.
- Proposals, acts and approved continuations of acts: the front serves live operations only, and
  the package verifies gateway receipts on `read-external` reads only.
- Obtaining or refreshing a token, and making a DPoP proof. Both stay the host's.
- Any change to the adapter's contract. No schema, event, checkpoint, record, vector or exported
  type of `packages/harness` or of the Go adapter packages changes. A host that does not use the
  helper sees no byte change.

## Tests and vectors the build needs

1. Shared handwritten vectors under `contract/testdata/gateway-bridge/`, read by both languages:
   the requests the helper must send (method, headers with placeholder credentials, body bytes and
   `_meta`), and each front answer with the refusal code and outcome it must give. They are not
   under `contract/vectors/`, where every file must name a contract schema: these name none.
2. A scripted front for unit tests, holding the front's profile from the gateway's design: the
   `initialize` and listing answers with snapshot `_meta`; a signed envelope; the three refusal
   shapes; `401` with a challenge, `403`, `404`, `406`, `413`, `503`; `3xx` to the same origin and to
   another; JSON-RPC errors; slow, oversized and malformed answers; the front's refusal codes as
   tool errors.
3. A run through a session: a call's result verified by the package, its signature on
   `tool_result.source.receipt`, the model shown the signed artifact; and a result with an added
   `receipt` member withheld, which shows why the helper sets none.
4. Credentials: the callback asked once for each request; two calls carry two different tokens;
   a throwing callback refused without its text; a canary token found in no error, event, record or
   output; a canary in the environment never sent; a redirected request whose second server sees
   nothing; the URL handed to the callback equal, byte for byte, to the configured endpoint text.
5. Delegation: the three headers byte for byte, the chain's encoding, each bound; none on
   `initialize` or a listing; a delegated run without a delegation, and the reverse, refused with
   nothing sent.
6. The pin: a changed snapshot digest, a changed statement digest, a changed taxonomy, a missing
   tool and a listing that names no snapshot, each latching the source for the run; the next call
   refused before the callback is asked; the pinned digest in every call's `_meta`; the front's
   `descriptor-snapshot-not-served` tool error refused and never followed by a re-pin; a listing
   with no `experimental` member read as false; a trust with no descriptor pin for the binding
   refused at make (`descriptor-pin-missing`) with nothing sent.
7. Failures: a message over 1 MiB with nothing sent; an answer past each bound; a timeout and an
   abort after sending, each `unknown` with no second request; the session in `_meta` equal to the
   package's receipt session; `401` on a `tools/call` `refused` and on a listing `not-started`;
   each of the front's busy codes `busy` in the form the front sends it, and in any other form, or
   a `5xx` without one, not `busy`; a signer's `5xx` in a tool error `unknown`.
8. The one resend: a call sent once more only on a `404` with `Mcp-Session-Id` sent,
   `application/json` and `code` `transport_session_unknown`; a `404` lacking any one of these
   refused `refused-by-front` with no second request; concurrent calls that meet it sharing one
   re-initialize and each sent once more; the same in both languages.
9. The endpoint and TLS: `http` to a literal loopback IP accepted; `http://localhost` and any other
   `http` host refused (`endpoint-refused`); a Go transport that skips certificate checks, and a Go
   round tripper that is not a `*http.Transport`, refused (`transport-refused`); a Go transport with
   any proxy refused the same way for an `http` endpoint, and one the host names accepted for `https`.
10. The direction test and its four mutants, in a scratch copy.
11. A packed smoke test that installs the two packages from their packed archives and finds one copy
    of the harness.
12. The cross-repository receipt proof (`scripts/gateway-receipt-check.mjs`) gains one leg through a
    real front over streamable HTTP, signed by a real gateway: no synthetic receipt.

## Slices

1. The TypeScript package: client, credentials, pin observer, `execute`, refusals, vectors 1 to 10,
   and the new paths mapped in `jpdev.json` and `dev.json`.
2. The Go package, reading the same vectors, with the direction test covering Go imports.
3. Release and proof: the release builds both archives in lockstep, the packed smoke test and the
   cross-repository leg, the dependency inventory regenerated with no third-party change, a host
   guide and the release notes.

## Consequences

- A host writes a callback for its credentials, gives the approved pin, and gets the declarations'
  sources and executors. It no longer writes credential handling, the observer or the envelope
  pass-through itself.
- The adapter keeps ADR-0006's rule, and a test holds the direction.
- Each call costs one extra listing request, since the observer lists on every observation.
- The helper needs a front at engine configuration version 58 or later. Below it, each call's
  result is withheld by the package after the acquisition ran.
- The helper's minimum is the front's present profile. When the front changes its protocol version
  or transport, the helper refuses (`protocol-mismatch`) until it is changed.

## Choices settled

The maintainer settled four choices before the build.

1. **Both languages ship in this line.** TypeScript first, then Go, over one set of vectors. A Go
   host on the agent capability gets the same bridge and does not write its own credential
   handling, the riskiest part. Considered: TypeScript only, with Go when a Go host asks.
2. **The observer lists on every observation:** before each call, each approval decision and each
   approved continuation. When an operator repins a platform between two calls, the next
   observation sees the new digest and the package refuses the source before the call leaves the
   host. Considered: listing once per transport session and relying on the front's snapshot
   refusal (the `descriptor-snapshot-not-served` tool error). That
   saves one request per call, but a call may then run under the earlier snapshot during the
   front's overlap (300 seconds by default) before the change is noticed.
3. **A call that meets an expired transport session (`404`) is sent once more.** Only when all
   hold: the request carried `Mcp-Session-Id`, the status is `404`, the content type is
   `application/json`, and the body's `code` is exactly `transport_session_unknown` (§6). The
   helper opens a new transport session, asks the callback again so the second request carries
   fresh credentials, and sends the call exactly one more time. The front answers that `404`
   before it handles the message, so the first request forwarded nothing. Any other `404` is a
   refusal by the front, and is not sent again. Calls in flight that meet that `404` together
   share one re-initialize, made under a lock; a call that meets it after the session was already
   replaced uses the new one. Then each call is sent once more. Both languages do the same.
   Considered: refusing the call, which loses a host's first call after each idle period (1,800
   seconds by default). A listing that meets an expired session is likewise sent once more; it
   acquires nothing. That resend is the observation's second listing (note of 2026-12-28, below). An `initialize` carries no `Mcp-Session-Id`, so it never meets that `404`.
4. **The helper refuses to be made without a descriptor pin.** The host's trust must pin
   descriptor provenance for the binding (`trust.descriptors`), or the helper refuses
   (`descriptor-pin-missing`). With the pin, the package's verifier holds each signed receipt to
   the approved descriptors. Considered: allowing it, and documenting the weaker property. The
   hold on the descriptors would then rest on the front's unsigned listing data alone.

## Note, 2026-12-28

Issue #479. Moved out of "not established":

- **An executor lifted onto a source without `gatewayReceipt`, in TypeScript.** It holds, and held
  at v0.20.0: §5 said otherwise. The TypeScript package begins a gateway invocation for such a
  source only in a run whose delegation is bound to a scope identifier, and under such a delegation
  it refuses a gateway source without `gatewayReceipt` at binding and at every call, before the
  invocation would begin (RFC 0030 §2). In every other run the call gets no gateway context, and
  the helper refuses it (`not-admitted`) with nothing sent. A test holds the four postures: no
  delegation on a gateway source and on another source, an unbound delegation, a bound one.
- **Closing during an `initialize`.** In both languages, close cancelled an `initialize` in flight,
  and a session the front had already opened lasted until the front's idle limit. The Go helper did
  too; its test set the closed flag instead of calling close. Close now waits for the `initialize`,
  within the observation bound, sends no `notifications/initialized` once it has begun, and ends
  the session the front opened with a `DELETE`. Close can therefore take up to that bound (at most
  30 seconds). No `initialize` begins after close.
- **The release checks.** The release and the packed smoke refuse a harness peer marked in
  `peerDependenciesMeta`. The receipt proof (test 12) refuses a consumer whose live tests were
  skipped, matched nothing, or did not pass by name.

Still not established:

- **One helper for each run and principal.** It stays a rule for the host. The helper cannot tell
  runs or principals apart: a call's gateway context names a receipt session and a scope, and no
  run or principal, and the bearer may change between any two requests. Two callers on one helper
  share the front's rate window, so one caller's calls can be refused (`gateway-refused`) for the
  other's; one caller's close ends the other's tools (`not-admitted`); and the credentials callback
  cannot tell which caller a listing or an `initialize` serves. No result or receipt crosses: each call
  names its own receipt session, and the front holds each request to its own bearer. Enforcing the
  rule needs the package's gateway context to name the run, a change to the harness's contract.
- **A context made by the host (TypeScript).** The package's `beginGatewayInvocation` is internal
  but reachable as a module of the package. A host that makes a context with it and calls a tool's
  `execute` itself runs the call, and the result reaches only the host's own code, unverified. The
  Go key is unexported.
- **A replaced `fetch`, another proxy, a certificate setting changed later, and the unsigned
  listing** (§3, §4): unchanged.
- **A listing that fails for a passing reason:** decided, in the note below.

## Note, 2026-12-28: one more listing after a passing failure

Issue #479. Decided by the maintainer: the package keeps reading a failed observation as a changed
one and refusing the source for the rest of the run, and the helper lists once more before it gives
up, when the first listing failed for a passing reason. If the second listing fails too, the
observation fails as before and the source ends for the run. The harness's contract does not
change. Both languages do the same, and the shared vectors name how many times each answer is sent.

**What is passing.** A first listing's failure is passing when:

- its share of the observation's bound ran out (`timeout`), waiting for the session's `initialize`,
  for the callback or for the front;
- the connection failed or dropped (`connection-failed`);
- the front answered `503` (`busy` where it names one of its overload codes, `malformed-answer`
  otherwise), `429` (`refused-by-front`) or `401` (`unauthenticated`).

These hold on the listing and on the `initialize` the observation opens a session with: after a
passing failure of the `initialize`, the second try opens the session again. Every request of the
second try asks the callback again, as every request does, so a token refreshed after a `401` is
used. The expired session keeps its one resend (choices settled, 3): a new session and the listing
sent once more, which is the observation's second listing. No third listing is sent.

**What is not.** An answer that failed a check: a malformed answer or one past its bound, a
JSON-RPC error, and every check of §4 (`snapshot-changed`, `statement-changed`, `tool-unlisted`,
`taxonomy-changed`, `snapshot-unnamed`, `list-malformed`). A redirect; `403`; any `4xx` other than
`401` and `429`; any `5xx` other than `503`; a refusal of the callback's answer; `protocol-mismatch`;
the helper closed; in Go, the caller's context ended. The second answer is the observation's and is
compared with the pin as a first is: a changed listing is refused on either listing, never hidden by
the second.

**The bound.** The two listings share the observation's one bound (10 seconds by default, at most
30); the helper does not lengthen it. The first has at most half of it (in Go, half of what the
caller's context leaves, where that is shorter), and the second has what is left. Between the two
the helper waits only where the front names a wait in `Retry-After` as whole seconds, and for at most
one second. Where that wait would leave the second listing no time, the first failure is the
observation's at once. A `Retry-After` given as a date is not read. Close during the wait ends it at
once, and nothing is sent after close.

**What changes for a host.** One passing failure at a listing no longer ends the source; two do. A
front that answers a listing in more than half the bound now has its first listing ended and sent
once more, and fails the observation where each listing takes that long. A host whose front is that
slow raises the bound. A first listing ended by its share leaves an `initialize` it waited for
running under that `initialize`'s own bound; the second listing waits for the same one.

From the review of #485, folded in here:

- **The credentials callback and close.** The rule that the callback must not call close holds for
  both languages (§1).
- **A second `close()` (TypeScript).** It returns the first close's promise, so it ends when the
  first has ended the session, as Go's `Close` does.
