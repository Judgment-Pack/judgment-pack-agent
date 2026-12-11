# ADR-0031: A guardrail names the call it refuses

Status: accepted. 0031 is a placeholder, assigned at merge. Builds on
[ADR-0024](0024-versioned-record-readers.md) and [ADR-0029](0029-agent-principals.md). Issue #391.

## Context
A `guardrail` event that refuses one proposed call says which tool it refused, but not which call.
A reader that holds several calls to one tool, in one response or across a resume, cannot join the
refusal to its `tool_call` and `tool_result` by anything but position. The id is already known at
every site that refuses a call.

## Decision
A host turns it on with the policy member `guardrail.callId` (boolean, no default; policy layer
format 2, which is the layer that may carry a member the first layer did not). Only then does a
`guardrail` event that refuses one call carry `callId`: the id the call's `tool_call` and
`tool_result` carry, 1 to 256 characters. Such an event is stamped event version 3, as ADR-0029
stamps one that carries a `principal`; an earlier reader refuses it by version rather than reading
past a member it does not know.

Without the member, nothing changes: every record is byte-identical to the earlier release, the
resolved policy and the checkpoint's `policy` map hold no `guardrail.callId` entry, and the
checkpoint keeps its version. The setting is in the checkpoint's `policy` map when it is set, which
needs no new checkpoint version (ADR-0024: map-valued resolved entries do not change the enclosing
structural version).

A guardrail about the run, not a call, never carries `callId`: the proposal and policy refusals,
steering, the output guard, pace, compaction, failover, expired records, and the notices that
withhold a skill or a declaration. The set of sites that carry it is derived from the code: delegation
refused, approval refused, pending, stale, downgraded and identity changed, skill budget, skill
delegation refused, review refused, edit refused, plan update refused, memory refused (both engines) and a
runtime action's refusals. A refusal whose site holds no call id (the sub-agent task link a delegation
batch refuses, a rehearsal's Runtime call, which is not announced as a call, and the other refusals of a restored run's saved call) carries none.

A delegated child, a profile's and a declared sub-agent's alike, runs under the parent's setting: every
resolved member that is not a model role is inherited, and a child cannot set the option for itself.

## Resume
A run continues under the setting it began with. A resume under another is refused as a
`stale-state` failure naming `guardrail-call-id-changed`, before anything is sent, the way a changed
principal is refused (`principal-changed`).

## Consequences
Both engines read the member from the resolved policy and stamp at the same sites; the vectors in
`contract/vectors/guardrail-call-id/` hold the stamped events, and the earlier vectors are the
off-case, byte for byte.
