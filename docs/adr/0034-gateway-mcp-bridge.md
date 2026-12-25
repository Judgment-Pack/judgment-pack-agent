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
  call that names a snapshot in its own `_meta` is held to it, or refused `409` (gateway ADR-0073).
  The listing names the snapshot by digest; it never carries the snapshot's bytes.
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

Which languages ship in this line is an open choice (below). The design is the same in both.

### 2. Its own minimal client, over streamable HTTP only

The helper speaks the front's profile and no more: `initialize`, `notifications/initialized`,
`tools/list` and `tools/call`, as one JSON-RPC message per `POST`, `Accept: application/json`,
`MCP-Protocol-Version: 2025-06-18`, and `DELETE` to end the transport session when the host closes
the helper. It keeps the `Mcp-Session-Id` the front gives, one transport session per helper.

It does not use the MCP SDK the harness pins for the Runtime. The front's profile is small and
fixed. The SDK is a general client: it negotiates among protocol versions, can run an authorization
flow, can open a stream and checks answers against its own schemas. Each is behaviour the helper
would have to turn off and keep off across SDK upgrades, and the receipt verifier needs the front's
result exactly as sent. The Go module has no MCP client at all, and one design in both languages
reads one set of vectors.

So no third-party dependency is added in either language. The TypeScript helper uses the platform's
`fetch`; the Go helper uses `net/http`. The dependency inventory (`docs/dependencies.md`, generated
and checked) changes only by the new workspace's own link record, which the generator excludes as
first-party. Every third-party pin stays exact and unchanged. A later front that serves more of the
protocol is a new decision, not an SDK upgrade.

Stdio is not served. The front takes its token once, from the environment, at start, and carries no
delegation there. That contradicts §3.

### 3. Credentials come from the host on every request

The host gives one callback. The helper calls it once for each HTTP request it sends: an
`initialize`, a listing or a call. It hands the callback what the request is (its purpose, the
endpoint URL, the method `POST`, and for a call the tool and the call id) and the request's signal.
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
  next request asks the callback again, so a host that refreshed its token is served on its next
  call. A delegated call's `401` arrives as a tool error from the signer, and is refused as one
  (`gateway-refused`), never as a refused bearer.
- **On `403`.** Refused (`forbidden`), with no retry. The helper sets no `Origin` header.
- **On a redirect.** Any `3xx`, an opaque redirect, or an answer whose final URL is not the
  endpoint is refused (`redirected`). Nothing is followed, to another origin or the same one: the
  front answers every request itself, so a redirect is never the front's. The TypeScript helper
  sends `redirect: 'manual'` and also refuses an answer a host's `fetch` marks as redirected; the
  Go helper sets its own `CheckRedirect` on whatever client it uses.
- **The endpoint.** Fixed when the helper is made: `https`, or `http` to a loopback address only;
  no user information, query or fragment. Every request goes to it. No address is ever taken from
  an answer. Go's client takes no proxy from the environment; a host that needs one gives its own
  transport.

### 4. The descriptor snapshot pin

**What is pinned.** The host gives what the person approved: the snapshot's canonical bytes and the
approved digest, the independently approved context (`descriptorApproval`), the receipt trust
(`gatewayReceipt`) and the names of the tools it authorizes, a subset of the snapshot's. Where the
trust pins descriptor provenance for the binding (#396), its run capture's statement digest is pinned
as well.

**When it is checked.**

1. When the helper is made. The bytes read as a snapshot, their digest is the approved one, the
   approval admits the snapshot and each authorized tool, each tool is in the snapshot, and each is
   declared `read-external`: the front serves live operations only, and the package verifies
   gateway receipts on `read-external` reads only. Any failure refuses to make the helper (`tool-not-pinned`,
   `pin-mismatch`), before a session starts.
2. At every observation. The helper's `currentDescriptorSnapshot()` lists the front's tools under
   the host's bearer. Each authorized tool must be listed as `<platform>.<tool>`; its `_meta` must
   name the pinned snapshot digest, and the pinned statement digest where one is pinned; its `_meta`
   operation, effect, check kind and experimental flag must be the approved taxonomy's; and where
   both the listing and the snapshot name the tool's descriptor digest, they must be equal. Then the
   observer returns the approved bytes. What it observed is their digest, which names those bytes.
   It never returns bytes the host did not give it.
3. At every call. The call's `_meta` names the pinned snapshot digest, so the front holds the call
   to that snapshot and refuses it once it no longer serves it.
4. After every call. The package's verifier holds the receipt's descriptor provenance to the
   host's pin, where the host pinned one. That check is the package's.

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
`gatewayReceipt`, so no result of its calls is ever kept unverified.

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
of status 400 to 499 other than 408; `unknown` otherwise. A refusal never falls back to an unpinned,
unauthenticated or undelegated call. A `tools/call` is never sent twice, except as the open choice
on an expired transport session allows.

| Case | Code | Outcome |
|---|---|---|
| no gateway context on the call's signal | `not-admitted` | not-started |
| the callback throws, overruns the deadline or answers another shape | `credentials-unavailable` | not-started |
| empty bearer; value over its bound or not header-safe | `credentials-missing`, `credentials-malformed` | not-started |
| delegated run without a delegation, or the reverse | `delegation-missing`, `delegation-unexpected` | not-started |
| a message over 1 MiB, the front's bound | `request-too-large` | not-started |
| a name the pin does not hold | `tool-not-pinned` | not-started |
| `initialize` names another protocol version, no tools capability, or a server name other than the trust's authority | `protocol-mismatch` | not-started |
| `401`, `403` | `unauthenticated`, `forbidden` | not-started |
| `404` for the transport session | `transport-session-expired` | not-started |
| `503`, or the front's overload | `busy` | not-started |
| any other transport `4xx` | `refused-by-front` | not-started |
| a redirect | `redirected` | not-started |
| a JSON-RPC error (an unknown tool, invalid parameters) | `rpc-error` | not-started |
| `409` for a snapshot the front no longer serves | `snapshot-not-served` | not-started |
| a tool error from the signer, or the front's own | `gateway-refused` | by its kind, as above |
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
  listing itself: 10 seconds by default, at most 30.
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

1. Shared handwritten vectors under `contract/vectors/gateway-bridge/`, read by both languages:
   the requests the helper must send (method, headers with placeholder credentials, body bytes and
   `_meta`), and each front answer with the refusal code and outcome it must give.
2. A scripted front for unit tests, holding the front's profile from the gateway's design: the
   `initialize` and listing answers with snapshot `_meta`; a signed envelope; the three refusal
   shapes; `401` with a challenge, `403`, `404`, `406`, `413`, `503`; `3xx` to the same origin and to
   another; JSON-RPC errors; slow, oversized and malformed answers.
3. A run through a session: a call's result verified by the package, its signature on
   `tool_result.source.receipt`, the model shown the signed artifact; and a result with an added
   `receipt` member withheld, which shows why the helper sets none.
4. Credentials: the callback asked once for each request; two calls carry two different tokens;
   a throwing callback refused without its text; a canary token found in no error, event, record or
   output; a canary in the environment never sent; a redirected request whose second server sees
   nothing.
5. Delegation: the three headers byte for byte, the chain's encoding, each bound; none on
   `initialize` or a listing; a delegated run without a delegation, and the reverse, refused with
   nothing sent.
6. The pin: a changed snapshot digest, a changed statement digest, a changed taxonomy, a missing
   tool and a listing that names no snapshot, each latching the source for the run; the next call
   refused before the callback is asked; the pinned digest in every call's `_meta`; the front's
   `409` refused and never followed by a re-pin.
7. Failures: a message over 1 MiB with nothing sent; an answer past each bound; a timeout and an
   abort after sending, each `unknown` with no second request; the session in `_meta` equal to the
   package's receipt session.
8. The direction test and its four mutants, in a scratch copy.
9. A packed smoke test that installs the two packages from their packed archives and finds one copy
   of the harness.
10. The cross-repository receipt proof (`scripts/gateway-receipt-check.mjs`) gains one leg through a
    real front over streamable HTTP, signed by a real gateway: no synthetic receipt.

## Slices

1. The TypeScript package: client, credentials, pin observer, `execute`, refusals, vectors 1 to 8,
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
- Under the recommended observation, each call costs one extra listing request.
- The helper needs a front at engine configuration version 58 or later. Below it, each call's
  result is withheld by the package after the acquisition ran.
- The helper's minimum is the front's present profile. When the front changes its protocol version
  or transport, the helper refuses (`protocol-mismatch`) until it is changed.

## Open choices

1. **Which languages ship in this line.**
   - (a) Both: TypeScript first, then Go, one set of vectors. Scenario: a Go host on the agent
     capability reads a gateway's live tools. It gets the reviewed bridge, not its own credential
     handling, the riskiest part.
   - (b) TypeScript only; Go when a Go host asks. Scenario: no Go host calls a front this release.
     The second slice would spend a build and a review on code nobody runs.
   - Recommendation: (a). The slices are ordered so (b) is where the line stops if the maintainer
     says so.
2. **How often the observer lists.**
   - (a) On every observation: before each call, approval decision and approved continuation.
     Scenario: an operator repins a platform between two calls. The next observation sees the new
     digest and the package refuses the source before the call leaves the host.
   - (b) Once per transport session, then again only after a refusal, relying on each call naming
     its snapshot and the front's `409`. Scenario: the same repin. The next call goes out, the front
     runs it under the pinned snapshot during its overlap (300 seconds by default) or refuses it
     after, and the package learns of the change only from that refusal. A turn of eight calls
     saves eight requests.
   - Recommendation: (a). ADR-0006 asks the host to observe the server's current descriptors at
     each of those points, and (b) would answer from memory.
3. **A call that meets an expired transport session (`404`).** A listing or `initialize` that
   meets one opens a new transport session and is sent once more; that is decided, since neither
   acquires anything.
   - (a) Refuse the call (`transport-session-expired`); the next call opens a new session.
     Scenario: a host idle past the front's idle bound (1,800 seconds by default) loses its first
     call after each idle period, and the model reads a failed tool.
   - (b) Open a new transport session and send the call once more, asking the callback again, so
     the second request carries a fresh proof. Scenario: the same host; its call runs once. The
     front answers `404` before it handles the message, so the first request forwarded nothing.
   - Recommendation: (b), held to exactly one more send and only on that `404`. Under choice 2 (a)
     the listing before the call usually meets the expired session first, so this case is rare.
