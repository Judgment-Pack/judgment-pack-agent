# Actual Gateway receipt consumer proof

The required `gateway-receipts` check in `dev.json` runs
`scripts/gateway-receipt-check.mjs`. Set `JP_AGENT_GATEWAY_SOURCE` to the explicit
Gateway checkout. The check requires a clean checkout at the exact commit in
`source.json`, the one place that names it; its `status` says what that commit is.
A missing pin, another commit or a dirty checkout fails closed. The CI check job reads this pin, checks out that exact Gateway commit with
credential persistence disabled, and supplies its path in `JP_AGENT_GATEWAY_SOURCE`.
The evidence input inventory includes the pin, runner, process helper and producer
fixture; both receipt checks require passing evidence and cannot be skipped.

The runner compiles the actual Gateway producer through a Go overlay, the Agent
consumer tests and the adapter dependencies, then builds both packages, which
typechecks them, before starting a fresh fixture. It exercises the persisted V2 connect/capture, actual adapter,
signer and public MCP frontend, followed by both Agent SourceGate consumers.
Remote HTTP and stdio-backed acquisitions verify signature, call/result binding
and independently pinned identity; replay, missing session mapping, swaps,
cancellation, accounting and approval/snapshot guards remain covered.

The producer runs at engine version 58 with session labels on. From version 39 the
session a call names is a label, mapped to an id the Gateway mints; from 58 a label
of exactly `agent-` and 64 lowercase hexadecimal characters, the value the Agent
draws for each call, is its own session id. `connect` captures at the version it
writes; the overlay raises that one member to 58 and loads the file as `serve` does,
and builds the signer as `serve` builds it, over the store, registry and authority
`connect` wrote the capture under, with the labels, refusal codes and descriptor
snapshots the version gives it. The fixture states the version it ran at, and the
consumers refuse a producer that did not run at 58. The sandbox wrapper (from
version 13) confines the adapter process, is no part of the receipt contract, and is
not run here; as the platform user switch is dropped, the adapters run unwrapped as
the test's user.

The consumers prove the library's session binding against what the Gateway signs:
the envelope's `session`, the receipt's `sessionId` and the library's own per-call
value must be one value, at call 0.

- At 58 a receipt from the front names the library's own `agent-` value as its
  session and verifies, in the Go and TypeScript consumers, remote and stdio.
- At 57, labels on and no nonce form, the Gateway mints an id for the same label:
  the receipt is signed by the pinned key and whole, its envelope names the
  caller's value and its receipt the minted id, and both consumers refuse it at the
  session check. This is the regression the earlier producer, at engine version 1,
  could not see. The fixture carries a remote flow at 57 beside the two at 58.
- A second call naming an `agent-` value already used is answered at call 1 of that
  session, or refused by the Gateway as `session_refused`; both consumers refuse it
  either way, remote and stdio. The
upstream servers/container runtime are handwritten stand-ins; no external
service, Docker installation or credentials are required. The stdio proof is
real adapter-to-server pipes, not a synthetic signed receipt.

The gateway bridge helper is the third consumer (ADR-0034, test 12). Its Go
tests (`TestGatewayLive` in `go/gatewaybridge`) and `packages/gateway-bridge/gatewayLive.test.ts`
make the helper as a host does, against the same fronts, with the pin the
producer writes: the approved snapshot, the approval, the signer's trust and the
descriptor provenance (`descriptors`) the signer puts in each live receipt. The
overlay writes `descriptors` only where the capture holds a statement, and the
helper's consumers fail where it is missing. At 58 the remote and stdio calls go
through the package's source gate, and the package verifies the real signer's
receipt. At 57 the package withholds the result. A pin with another statement is
refused at the first observation, before any call is sent.

The fixture retains its ten-minute hard lifetime. The foreground runner's live
phase is bounded to four minutes and always requests the explicit stop handshake
in `finally`. An independent work cutoff reserves time for consumer cleanup,
stop acknowledgement, complete output delivery and producer teardown inside that
budget. Consumers use one cancellable command capability; closing it refuses late
starts and joins every admitted child cleanup, including unawaited commands. A
stalled async callback cannot extend that capability. JavaScript that blocks the
event loop is outside this bound. It runs only receipt and V2 tests while the
fixture is alive.

The Linux helper records the detached leader's PID, start identity and session ID.
Gateway's anchor/adapter groups remain in that dedicated session even when they
leave the leader's group; cleanup enumerates the session and rechecks each exact
PID/start/group/session before an individual signal. Process events, observed
identities and final outcomes are retained in the producer log. This accounts for
the inspected fixture topology, not arbitrary descendants that create another
session (`setsid`). Inaccessible process evidence refuses cleanup verification.
Child exit alone never establishes complete output: bounded pipe closure is
required, and truncated handshake or source identity output is refused. Scratch and TMPDIR must
be configured, and heavy invocations must be serialized by the repository lock.

For explicitly authorized local development integration, an explicit
`--development-manifest FILE` verifies the frozen manifest's HEAD, every changed
file digest, exact changed-file boundary and tracked diff. This mode is refused
in CI and is labelled development evidence. It does not satisfy the final
immutable source pin. Tests run alone can skip live cases without the fixture;
those skips are never evidence of producer coverage. The required runner starts
and supplies the fixture rather than relying on an external live service.
