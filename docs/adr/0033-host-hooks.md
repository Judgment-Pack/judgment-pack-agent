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

**A replaced tool result keeps its receipt.** A gateway receipt is verified on the host's original
result, and `tool_result.source.receipt` carries it as verified for that original. The replacement
then passes the same framing, data blocks and output guard as any result; `hook_applied` with point
`tool result` records the digest of the canonical JSON the model read.

**An approval hook never grants.** It sees the policy's answer and the person's allow; anything it
answers but a pass refuses the call, so a held or refused approval cannot become a granted one.

**A hook is the host's code in the host's process.** The package runs no tool and holds no
credential for it. A hook that throws, panics, or answers with something its point does not take
refuses the call with "the hook failed" or "the hook answered with nothing a hook at this point may
answer"; it never passes silently and never crashes the run. Its error text is not recorded.

**Records.** A change is `hook_applied` (`point`, `action: changed`, `digest`, and for a tool,
`tool` and `callId`). A refusal is a `guardrail` with reason `host hook refused`; the output
guard's refusal of what a hook added is `output_guarded` with `where: model request`. Each is
stamped event version 3, the version of members added after event 1 (ADR-0029, ADR-0031). A
reader older than this change refuses it: by version where it knows only event 1, and otherwise by
the kind or value its closed schema does not name, never by reading past it.
With no hooks, or hooks that pass, every request, record, digest and event is byte-identical to the
earlier release. Vectors: `contract/vectors/hooks/records.json`.

**Scope.** Model hooks see the model capability's requests (TypeScript `model.call`, Go eino's
physical call), not model listings and not the agent capability's own requests. Tool hooks see the
host's declared tools, not the package's own tools.

## Resume
- The durable writer records the host's original tool result. A replay of a completed call runs
  the after-tool hook again, so a hook should be deterministic, and emits `hook_applied` again.
- An approved call's continuation does not run the before-tool hook again: the approval holds the
  arguments as they were when it was asked, after any change. The after-tool hook runs on its
  result, and the approval hook sees the person's allow.
- A resumed call the writer has not yet claimed runs the before-tool hook again.

## Consequences
A host can shape what the model reads without leaving the package's checks. The digest says that
something was changed and what passed, not what the original was; the original stays with the host
and, for a receipted result, with the receipt's issuer.
