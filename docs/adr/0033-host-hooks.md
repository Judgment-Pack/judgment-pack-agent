# ADR-0033: Host hooks

Status: accepted. 0033 is a placeholder, assigned at merge. Builds on
[ADR-0008](0008-the-approval-pause.md), [ADR-0017](0017-the-output-boundary.md), [ADR-0024](0024-versioned-record-readers.md)
and [ADR-0031](0031-guardrail-call-id.md). Issue #375.

## Context
A host wants to see, and sometimes change or stop, what passes between the package, the model and
its own tools: pseudonymise a request, keep a field out of a tool's arguments, reduce a tool's
answer before the model reads it, or veto an approval by its own rules. Without a hook a host has
to wrap its transport and its tools, where it can bypass the package's budget, output guard and
receipt checks without anyone seeing.

## Decision
A session takes `hooks` (TypeScript `AssistantSession.hooks`, Go `Session.Hooks`), five optional
functions. Each gets a copy of what it may judge and answers with nothing (pass), a change where
the point allows one, or a refusal with a reason.

| Point | Sees | May change | May refuse |
|---|---|---|---|
| before a model call | the request body as the adapter built it, its role and path | the body | yes |
| after a model call | the answer's status and body | no | yes |
| before a tool call | a host tool's name, call id and arguments as the model proposed them | the arguments | yes |
| after a tool call | the name, call id, arguments and result, without its receipt | the result | yes |
| approval | the policy's answer, and later the person's allow | no | yes |

**A change is checked again.** A changed model request is held to the input budget first and then
to the output guard, which reads only the strings the hook added and refuses them whole, under
`redact` too, because model input is never rewritten. The request cap, the usage budget and the
durable writer then count and record the changed request, as if the adapter had built it. A hook
cannot use a change to pass either check.

**After a model call a hook observes or refuses, never changes.** A changed answer would be an
answer the model did not write, recorded and shown as the model's. An answer with a change in it is
refused as unreadable.

**A change to a tool call that needs approval is refused**, so an approval stays bound to the call
the person was shown.

**So is a change to a write the durable writer records** (a host tool's call that is not a read,
under a run store), with "a hook may not change a write the run records", before anything is
claimed. The writer knows a write by its arguments: a repeat, or the same call made again on a resume
after a crash or an approval pause, is answered from its row and never run twice. Its row holds the
arguments that ran, and a hook that adds a value of its own to each call (a nonce, a trace id, a
time) would give the resumed call arguments no row holds, so the write would run again; nothing on
the row names the arguments the model proposed, and holding them there would put a digest of the
original in the record. A hook may still refuse such a write, or pass it, or answer with the same
arguments. A read, which a resume runs again, and a write with no run store keep the change.

**A replaced tool result keeps its receipt.** A gateway receipt is verified on the host's original
result, and `tool_result.source.receipt` carries it as verified for that original. The replacement
then passes the record guard (#343) as any result does, so a secret-shaped replacement is redacted or
refused as the guard's mode says, and the model reads the form the record holds; then the same
framing, data blocks and output guard as any result. `hook_applied` with point `tool result`
records the digest of the canonical JSON the model read.

**A changed request is shaped as the adapter's own.** The before-model hook sees the request as the
adapter built it, before any of the adapter's request shaping. After it, in order: a switched
connection's fallback conversion (which strips reasoning members the connection does not take), the
output ceiling (the run's, or the route classifier's), the physical request check, the durable
writer, the usage budget and the request cap. A hook cannot raise the output limit or restore a
stripped reasoning block.

**An approval hook never grants.** It sees the policy's answer and the person's allow; anything it
answers but a pass refuses the call, so a held or refused approval cannot become a granted one.

**A hook is the host's code in the host's process.** The package runs no tool and holds no
credential for it. A hook that throws, panics, or answers with something its point does not take
refuses the call with "the hook failed" or "the hook answered with nothing a hook at this point may
answer"; it never passes silently and never crashes the run. Its error text is not recorded.

**Records.** A change is `hook_applied` (`point`, `action: changed`, `digest`, and for a tool,
`tool` and `callId`, held by the guardrail's rule of ADR-0031, 1 to 256 UTF-16 code units, so the
two records of one call join). A refusal is a `guardrail` with reason `host hook refused`; the output
guard's refusal of what a hook added is `output_guarded` with `where: model request`. Each is
stamped event version 3, the version of members added after event 1 (ADR-0029, ADR-0031). A
reader older than this change refuses it: by version where it knows only event 1, and otherwise by
the kind or value its closed schema does not name, never by reading past it.
With no hooks, or hooks that pass, every request, record, digest and event is byte-identical to the
earlier release. Vectors: `contract/vectors/hooks/records.json`.

**Scope.** Model hooks see the model capability's requests (TypeScript `model.call`, Go eino's
physical call), not model listings and not the agent capability's own requests: the Go agent route
refuses a run that sets a model hook (configuration, nothing sent) rather than run it unhooked. Tool hooks see the
host's declared tools, not the package's own tools.

*2026-12-28 (#470).* The delegation coordinator adds its own tools to the host's before the run's
context opens: `delegate_tasks`, and `delegate_plan_steps` in a task-steps run. Until v0.20.0 both
languages hooked them as the host's, so a before-tool hook that changed every call's arguments
broke a delegation. They now carry the package's mark (Go `runcontext.PackageTool`, with a mark only
the package's internal code holds; TypeScript the tool's identity, kept in a module no export
reaches, and carried to the copies the package makes), and neither tool hook is called for them.
The package's other tools (the edit tools, `remember`, the context readers, `load_tool`,
`load_skill`, `unload_skill`, `request_review`, `update_plan`, `complete_plan_step` and
`request_budget_increase`) were never hooked. A host's tool is hooked as before: what a hook
receives, the order and the refusals are unchanged, and it is held by the tool, not its name. A
host cannot declare a tool under a name the package reserves ("Context tool names are reserved by
Desk."), nor `delegate_tasks` where the coordinator offers it ("Delegation profiles and tool names
must be unique."); a host tool named `delegate_tasks` in a run without the coordinator is the host's, and
hooked.

So a host cannot police delegation through tool hooks. What it has: whether delegation is offered
at all (`withDelegation`, `delegate.With`, and in Go a run's `Children`); the profiles it gives the
coordinator, which bound each child's tools, budget and time limit; under a delegation (ADR-0029),
`delegate_tasks` admitted against the delegation that stands and each child's link issued or
refused by the host's child port, a refusal recorded as `delegation refused`; and each child's own
calls of host tools, which run under the parent's hooks. The after-model hook sees the answer that
holds a `delegate_tasks` call and may refuse it, but only whole, which ends the run. Not
established: that the agent capability's handoff (Go's `delegate_tasks` there is never executed
through the boundary) and `delegate_plan_steps` are exercised by a test in both languages; the
marked `delegate_tasks` is, in both, and the Go boundary is tested for a registered
`delegate_plan_steps`.

## Resume
- **A replaced result is recorded beside the original.** Under a run store the durable writer runs
  the after-tool hook once the call's receipt has verified, outside its lock. The row's `result`
  stays the host's original, the one its receipt was verified for; `hookResult` holds the
  replacement in the form the record guard leaves of it, and the sha256 of its canonical JSON (the
  call's `hook_applied` digest). A hook's refusal is the call's failure, and the row holds an
  unknown outcome.
- **A replay shows the stored replacement.** A call the writer answers from its row, on a resume
  or a repeat of the same write, gives the model the row's `hookResult`, checked against its digest;
  the after-tool hook does not run again and no second `hook_applied` is made, so a hook that
  answers differently each time cannot change what the model was shown. A read is never answered
  from a row: it runs again, and its hook with it, as a new call.
- **Checkpoint 7.** `hookResult` is a member only the current schemas name. A checkpoint whose rows
  hold one is version 7, checkpoint 3 plus later members with neither a principal nor a kept
  approval text, read against the current schemas; 4 to 6 carry the member as they are. A run with
  no such row writes the version and bytes it wrote before. A v0.18.0 reader refuses version 7 by
  its version, and the member on 4 to 6 by its closed schema. Vectors:
  `contract/vectors/hooks/checkpoint.json`.
- **A resent stored request runs no hook.** A model request the durable writer stored is sent
  again on a resume as it was stored, the hook's change included; the before-model hook is not run
  for it and nothing new is recorded.
- An approved call's continuation does not run the before-tool hook again: the approval holds the
  arguments as they were when it was asked, after any change. The after-tool hook runs on its
  result, and the approval hook sees the person's allow.
- A resumed call runs the before-tool hook again. A write the writer records was not changed by it
  (a change to one is refused), so the call reaches its row with the arguments the row holds and is
  answered from it, never run again; a read runs again, and its hook's change with it.
- A delegated child runs under the parent's hooks, and its `hook_applied` events and `host hook
  refused` guardrails reach the parent's events, in the order the child made them.

## Consequences
A host can shape what the model reads without leaving the package's checks. The digest says that
something was changed and what passed, not what the original was; the original stays with the host
and, for a receipted result, with the receipt's issuer.
