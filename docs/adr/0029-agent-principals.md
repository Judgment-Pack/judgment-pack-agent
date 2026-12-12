# ADR-0029: Agent principals and delegated authority

Status: accepted for v0.13.0. Issue #260. Builds on [ADR-0006](0006-tool-sources.md),
[ADR-0008](0008-the-approval-pause.md), [ADR-0013](0013-sub-agents.md),
[ADR-0019](0019-identity-per-tool-call.md), [ADR-0024](0024-versioned-record-readers.md),
[ADR-0025](0025-unattended-runs.md) and [ADR-0027](0027-tool-taxonomy.md). It is the agent
harness's row of spec RFC 0030 (agent principals and delegated authority), which is a Draft:
where this decision builds against it, it builds against a Draft, and the text may change.

## Context

ADR-0019's identity labels whose credential a call runs under; it grants nothing and names no
party using the credential. An agent reaching a source with a person's credential is
indistinguishable from the person, its reach is the credential's whole reach, a delegated
child receives its parent's whole reach, and nothing records on whose behalf it acted. RFC 0030
proposes a registered agent principal acting under a signed, bounded delegation chain from an
issuing host. The reference gateway enforces it for gateway sources (its `SPEC.md` §11). For a
host source the agent harness is the enforcing host.

## Decision

**The run carries its delegation.** A host opts a run in with `ContextInput.principal` (Go
`Input.Principal`): the chain's JSON text as the issuing host issued it, the issuing hosts'
pinned Ed25519 keys, the software the host states the run runs, the agent-host name it declares
for its host sources, an admission port, and the host's clock. The package verifies the chain
before anything is offered or asked: RFC 0030's steps 1 to 7 exactly as the gateway's §11.1
reads them (`canon` with code-point order, keys held to the gateway's §8.4 key rule,
Ed25519 over `judgment-pack/delegation/1:`, the narrowing clauses 0 to 8 including
`mayDelegate`, a lifetime of at most 24 hours, at most five links), and the leaf's software
against the run's (`software-mismatch`). A refused chain ends the run before any request
(`configuration`). The model never sees, chooses or changes the chain.

**Every call of a tool with a source is admitted immediately before dispatch.** At the host's
time the package applies step 8 (`not-yet-valid`, `expired`; equal time is expired) and its own
part of step 11 (`out-of-scope` with reason `source`, `tool`, `effect` or `limit-unknown`, the
first failing reason root first), then hands the host's admission port the gateway's admission
read body: the issuing host, the audience, the chain's digests, the call and the time. The port
answers from the issuing host's state, read afresh: inventory, issuance, revocation, the `calls`
counters and the subject's standing. Nothing is cached in the package. An answer of another form,
a throw, or none within five seconds refuses the call (`admission-unknown`). The port's refusals
of steps 8 to 10 are reported before the package's own, and the package's own before the port's
step 11 or 12. A source of kind `gateway` is checked against the entry of the gateway authority
and source name its declaration maps it to (`ToolSource.gatewayScope`), without counting, since
the gateway counts its own dispatches; a `gateway` source with no mapping is refused (`source`).
Any other source is this host's own, under its agent-host audience and its source id, and its
dispatch is counted. The effect is the owner's ADR-0027 declaration, never a model argument.

**The count is made at the dispatch.** RFC 0030 §2's rule: counting happens after the action-key
lookup, an answer from retained evidence counts nothing, and of the admissions made for one call only
the final one counts. So the gate admits every call with counting unset, which refuses a read the
caches could answer after a revocation too, and the admission that counts is the last await before
the host's execute, below the read caches and the durable writer's lookup. A dispatched call makes at
least two reads, and a served one makes one, uncounted. A counted read that does not admit the call
refuses it there, and nothing is dispatched.

**An acting Runtime call is admitted like any other act.** A Runtime tool the Runtime serves with
effect `act` is read under the agent-host audience as source `runtime`, the name its source record
carries, effect `act`: refused outside the scope, past expiry and after revocation. It is checked with
counting unset before it is asked and before an approved call prepares, and counted immediately before
the physical call. A refused approved call answers with its refusal, as an approved call of a source
does, and the run continues.

**A host tool with no source is held to a delegation that stands.** A scope names sources, so it does
not match such a tool, whose reach is local by its declaration (`act` and `read-external` need a
source). Validity at the host's time and the port's answer still apply, under a read of `source: local`
that is never counted. A question or a delegation (`interaction`) is the package's own interaction with
the person or its children, not the host's dispatch; a delegation is held at the child's start and by
the child's calls.

**Approval carries no authority past the delegation.** Before an act call's approval is asked,
the call is checked with counting unset; one the delegation does not admit is never put to the
person. An approved call is admitted again, counted, immediately before it runs. A revocation
landing between a check and a dispatch therefore refuses the call at its re-check. A call already
dispatched is not undone by a later revocation: its outcome follows the existing uncertain-action
rules, and the next admission refuses.

**Refusals are named and recorded.** A refused call earns a guardrail with reason
`delegation refused`, its `refusal` (`run-principal.json#/$defs/refusal`) and the run's
`principal`; the model is told the refusal by name and that nothing was changed.

**Records carry actor and subject under new versions.** A delegated run's `tool_call`,
`tool_result` and delegation refusals carry `principal` (`run-principal.json`: the leaf's
agent, issuing host and software as the actor, the root link's agent, the chain's subject, the
leaf by id and digest, and every link's digest) and are event 3; its checkpoint carries `principal` and is version 4,
whatever a feature writer stamps; its run report is version 3. ADR-0019's identity keeps its form
and meaning beside it. The record never carries a credential, a token, statement bytes or a
label. A run with no delegation writes the earlier versions and members byte for byte. Readers
accept checkpoint 4 and event 3 against the current schemas; checkpoint 3 and event 2 are read
against their inventory frozen at v0.12.0 (`contract/records/published-v012-shapes.json`, pinned
by digest), so neither can carry a principal, and readers that predate these versions refuse
them by ADR-0024 before reading the body. Version 6 is a delegated run's checkpoint that also keeps an approval text
(#275, ADR-0024), and holds its principal under the same rule.

**A resume keeps its principals.** A delegated checkpoint resumes only with a delegation of the
same subject, root actor and issuing host; a chain re-issued or narrowed for them replaces the record.
Another of the three, a delegated run resumed without its delegation, and an undelegated run resumed
with one are refused with failure code `stale-state`, naming `principal-changed`. In both languages
this holds on a durable store too: TypeScript's durable root makes the comparison before anything of
the run is bound, as its opening of the chain is before the store is touched.

**A re-authorization wait does not stand in for the delegation.** A credential refusal is the effect
host's, not a delegation refusal: it records no `delegation refused`, and because the host refuses at its
admission boundary, before anything is performed, the admission that counts (inside what it performs) is
never made. So a refused attempt counts nothing, and its re-send, once the credentials are refreshed, is
admitted again like any call and counted once at its physical dispatch: RFC 0030 §2's "a freed attempt
counts once per dispatch". A delegation that was revoked or expired meanwhile refuses the re-send by name,
whatever the refresh said. A re-authorization wait of a delegated run pins the principals like any
other wait, and its proof keeps the version 2 fence it was parked under: evidence of other principals is
`principal-changed`, before the action is read, so a replaced credential under the same principals stays
#226's `identity-changed`. The claim's lease and fence hold them, and a continuation under others sends
nothing, though the claim was held. While the run is parked it cannot be leased, so no child starts; after
the resume a child starts from a delegation that stands, under its own link.

**A child's read of a source does not reach the effect host; its other calls can.** `delegation` on a tool
with a source requires a read, and a read has no credential check. A child's calls of the package's own tools
that the durable record classes as effects (`list_context`, `update_plan`, `complete_plan_step`,
`request_budget_increase`) do reach it, as a parent's do, and so does a tool with no source, `delegation` and a
non-read effect. Refused for its credentials there, the whole run stops with the child's proof on its view, which
names `source: host` and that tool. The task's state depends on the engine: `interrupted` on TypeScript's `vercel`
and `deepagents` with no task steps, `failed` with task steps there and in Go, and on TypeScript's `codex` `running`
at the stop and `interrupted` at the resume. The host can park on the proof when the refused row is the head's last
dispatch; with a sibling's row after it, the park refuses `unbound` and the run stays stopped with its lease held. It
fails closed: nothing is dispatched or counted, no delegation refusal is recorded, and nobody takes the grant,
because the writer's fingerprint holds the row's scope and the child is not run again. After the resume the child's
row stays `unknown` with the typed failure (`authentication`, `not-started`) for good, and the parent's own call of
that tool is a new row. Whether the package's own tools
belong at the effect host is an earlier classification this decision leaves alone, since changing it moves a byte
of a run with no delegation.

**A run resumed at its handoff opens its parent first.** A restored batch runs its children before the
next provider invocation, so a delegated run, or one restored from a delegated checkpoint, opens its
parent context first, with or without task steps: the resume check runs, and the children start under
the opened principal. On every path a child's start refuses when its run holds a delegation it has not
opened, so a child never runs with no admission (`RequireOpenedPrincipal`). In TypeScript this hold's
call site is unreachable once the parent opens; its helper is pinned, and Go pins the call too.

**A delegated child gets the narrowed link the issuing host signs, never its parent's reach.**
Under a delegation a child starts only with its own chain, and only from a delegation that stands: the
coordinator first reads the parent's standing (`source: local`, tool `delegate_tasks`), so a revoked or
expired parent starts no child and is told why, on a resumed batch as on a first. It then asks the host's child port
(`RunPrincipal.child`, Go `RunPrincipal.Child`) for it at the child's start, naming the host, the
parent's chain digests, the task, the profile and the tools the child is offered, once per task. The
chain answered must be the parent's chain plus exactly one link, verified to the same rules
as any chain, so a link wider than its parent is refused `widened` at the child's start, whatever the
host answered; a chain of another root or with other links above it is `chain-broken`. A parent whose
link sets `mayDelegate` false, or a host with no child port, has no child: `delegation-not-permitted`,
without asking. The host may refuse by name (`delegation-not-permitted`, `not-parent-actor`); a port
that fails, answers another form or answers past its five seconds refuses `admission-unknown`. A
refused child starts nothing: the run records the guardrail, its refusal and the parent's `principal`,
and the task fails `permission` with outcome `not-started`, stating the refusal to the parent. A child
that starts carries its own chain: its calls are admitted under that chain, and `delegated_task` carries
its `principal` as event 3. ADR-0013's rule holds: a child never delegates, so the harness asks for one
level; a chain of more links reaches the child only through its parent's chain.

**A lease holds the principals it hosts.** `run-lease.json` version 2 is a lease and fence with
`principal` `{sub, rootActor, host}` (`$defs/binding` of `run-principal.json`, the form of the
gateway's reservation scope). A delegated run's first lease binds it; a later acquisition by the same
principals is a new epoch as ever, and any other, or a version 1 lease taken over for a delegated run,
or a version 2 row taken without principals, refuses `principal-changed` before the epoch moves, also
after a release, since the row is kept. A fence checks against the row (`principal-changed`), so the
reference effect host refuses a dispatch under other principals and performs nothing, and a session
opening on a fenced store refuses a fence that does not hold the run's principals, in both directions,
before anything is committed. A store kind must keep and return the member: it declares it with the
property `leasePrincipals = true` (Go, the method of `LeasePrincipalStore`), `fencedRunStore` refuses a delegated fence on one that
does not, and the store conformance kit proves it (`lease.principal.*`, including the history and snapshot commits, on any store that has them), and names a store holding the member in another form. The idempotency key names
neither the principals nor the epoch, so it is unchanged. A wait's pins hold the binding, its claim
lease holds it, and a resume's evidence names it: missing evidence for a delegated wait is
`evidence-missing` and another binding is `principal-changed`, never a refresh an admission could
accept. The wait conformance kit's `wait.principal.*` and `wait.restart.principal*` hold it across a
restart.

## Departures from RFC 0030

- **Signing and admission are the host's, not a credential.** The harness binds no credential
  (RFC §2, *The credential*): for a host source it is the enforcing host, and step 0 is met by
  holding only the chain the host supplied at start. Revocation, inventory, issuance, standing and
  counters are the host's admission port's answers; the package keeps none of them.
- **Steps 9 and 12 locally.** The harness compares only the leaf's software with the run's.
  ADR-0019's `person` identity names a label, not an issuer and subject, so `subject-mismatch`
  is the issuing host's answer.
- **Source-declared limits.** The harness declares no `x-` limit: one is `limit-unknown`, as at the
  reference gateway.
- **Which records carry `principal`.** `tool_call`, `tool_result`, delegation refusals, the
  checkpoint and the report; other run events do not, since the checkpoint names the run's
  principal once.
- **The mapping is the declaration's.** A gateway source's audience and source name are on the
  host's `ToolSource` declaration, not on the ADR-0006 source record, so undelegated source records
  are unchanged.
- **The read-only Runtime tools** are not admitted against the scope. A tool is admitted when the
  Runtime serves it with effect `act`. The others on the ceiling are `get_schema`, `list_examples`,
  `get_example`, `validate` and `experimental_test_cases`: they read the Runtime's own published schemas
  and examples, or check the arguments they are given, reach no source of the subject's and change
  nothing, and they carry no source record a scope could name.
  `experimental_evaluate` is admitted as the Runtime serves it, `act`; served `pure` or `read`, which its
  taxonomy permits, it is not.
- **A host tool with no source is not matched against the scope**, though validity and the port's
  answer always apply (above). The read's `source: local` is the harness's: a port that applies scope
  itself must not refuse it. A host source may itself be named `local` or `runtime`, and its reads then
  carry that name, after the package's own scope check. The package's own tools (retained context, the plan, the budget request,
  memory and draft proposals, skills) reach no source and are not admitted; a child's are the same.
- **A mapping is a gateway source's.** `gatewayScope` is refused at declaration on any other kind,
  since the host dispatches those itself and must count them, and when it names another authority than
  the receipts the source pins.
- **The record adds `rootActor`** beside the RFC's members: the checkpoint needs it to hold a resume
  to RFC §7 rule 2's subject and root actor, which the chain's digests do not name.
- **Expiry or revocation while a run holds its lease refuses the call** and the run continues with
  the refusal. ADR-0025 decision 4's re-authorization wait (#226) is for a connection's credentials: a
  delegation's expiry or revocation never parks a run.
- **The lease's binding adds the issuing `host`** beside RFC §7 rule 2's subject and root actor: it is
  the form of the gateway's reservation scope, and two hosts' root actors are different principals.
- **The issuing host signs the child's link, not the harness.** The harness holds no signing key, so
  RFC §3's narrowing is the host's act; the harness refuses by name any chain that does not satisfy it.
  With no child port there is no child under a delegation: a delegated run never falls back to running
  a child under its parent's chain.
- **`delegated_task` carries `principal`** as event 3, beside the RFC's tool events: it is the record
  of the chain a child ran under, and the only event that names the link before the child's first call.

## Not built here

Key rotation for an issuing host, revocation statements and the offline `delegation-unresolved`
check are the RFC's open questions and are not built. The certification scenarios do not yet run a
delegated child on every engine; the coordinator's cases are package tests in both languages.

## Evidence

Both languages read the reference gateway's 39 statement vectors (cited by repository, commit and
digest in `contract/testdata/principal/`, copied unchanged) to the gateway's expectations, and the
handwritten agent vectors in `contract/vectors/principal/`: agent-host chains signed by an
independent signer, 33 admission cases with the exact admission read each makes, the record
member, every refusal, the port's answer forms, event 3 records and a report 3. Gate and session
tests in both languages cover a call out of scope, an expired and a revoked delegation, a
revocation between the check and the dispatch, an approval's continuation, an effect in flight, the
undelegated run unchanged, startup refusal and resume. The child cases (`contract/vectors/principal/child.json`)
drive the same narrowing in both languages, and through the real coordinator a narrowed child runs and
is recorded, a widened one and one with no port or permission start nothing, and an undelegated parent
delegates as before. The lease vectors hold version 2 and `principal-changed`; the store and wait
conformance kits hold the binding across takeover, effect admission, claim and restart. Mutation rows
`principal P1` onward hold the safeguards, each with its Go twin.

## Amendment: ES256 statements and the scope binding (spec RFC 0030's amendment, agent #373)

**ES256 statements.** A link that holds `alg: "ES256"` is verified by ECDSA over P-256 with
SHA-256, as RFC 0030 §2 (*Signing with a P-256 key*) restates the gateway's §1.5: a signature is
`r||s` (128 lowercase hexadecimal characters; a DER signature is `malformed`), with
1 ≤ r ≤ n − 1 and 1 ≤ s ≤ (n − 1)/2, so a high-S signature is `signature-mismatch` although plain
ECDSA accepts it. A link that holds no `alg` is Ed25519 and is verified byte for byte as before;
an `alg` other than the string `"ES256"` is `malformed`. A chain may mix the two, link by link.

**Keys are pinned with their algorithm.** `ContextInput.principal.keys` takes, by host, the
gateway's pin forms: an Ed25519 key as its 64 lowercase hexadecimal characters, as before, and a
P-256 key as `{"alg": "ES256", "key": <66 lowercase hexadecimal characters>}`, its compressed point.
The package picks the algorithm from the pin and from the link's `alg`, never from a key's length
or form. A P-256 pin is refused unless its first byte is `02` or `03`, x < p and x³ − 3x + b is a
square modulo p; the package decompresses the point itself, since WebCrypto imports no compressed
point. Its key identifier is the first 32 hexadecimal characters of SHA-256 over the 33 bytes. A
link whose `keyId` names only a pinned key of the other algorithm is `key-mismatch`.

**A chain bound to one scope identifier.** A root may hold `scope.scopeId`, a scope identifier in
the gateway's §1.2a form, never `"unscoped"`; any other value is `malformed`. Every link repeats
the root's binding (clause 9): a child bound to another identifier, an unbound child under a bound
link and a bound child under an unbound one are each `widened`. Under a bound chain:
- every call to a gateway source is sent with that scope identifier: the executor reads it as
  `gatewayExecutionContext(signal).scope`;
- a gateway source the host's `gatewayScope` mapping fixes to another scope identifier, or to none
  (`gatewayScope.scope` absent), is refused `scope-id-mismatch` before the host's time is read,
  before any admission read and before the call leaves the harness; nothing is counted;
- a host source is unaffected and carries no scope;
- a gateway receipt the package verifies whose `scope` is not the binding withholds the result,
  as an unverified receipt does;
- a gateway source whose receipts the package does not verify (no pinned `gatewayReceipt`, a host
  `verifyReceipt` alone) is refused when the principal is bound to the gate, before any call, with a
  `delegation refused` guardrail naming `scope-id-mismatch`, since the scope of its answers could not
  be checked; a source fixed to another scope identifier, or to none, is refused there too.

Under an unbound chain the same request check holds the call to no scope identifier: a gateway source
the host's mapping fixes to a scope identifier is refused `scope-id-mismatch` at binding, with the
same guardrail, and at each call before any read; the executor's context holds `scope: null`, so it
sends none; and a receipt the package verifies that carries a scope is withheld. A gateway source
fixed to none, including one whose receipts only the host verifies, is admitted as before. A run
with no delegation behaves as before.

Both readers carry this amendment. The Go reader (`go/context/run_principal.go`, agent #379) takes
a P-256 key in `RunPrincipal.Pins`, `{Alg: "ES256", Key}`, beside the unchanged Ed25519 strings of
`RunPrincipal.Keys`; a host's keys are those of both, 1 to 16 in all. It decompresses the point by
the same rules (`PrincipalP256Point`) and verifies an ES256 signature by the low-S rule its gateway
receipts are held to. The mapping's scope identifier is `GatewayScope.Scope` (`""` for none); a call
to a gateway source is admitted with `PrincipalCall.Gateway` and `ScopeID`, and the request check is
`PrincipalScopeIDRefusal`, made first in `AdmitPrincipalCall`. The executor reads the scope as
`GatewayInvocation(ctx)`: `Delegated` and `Scope` (`""` under an unbound chain, so it sends none),
and a receipt the package verifies that is not of it is withheld (`GatewayCheckScope`). Both readers
read the specification's frozen cases, the scope-binding statement cases among them, and the
library's scope-binding vectors.
