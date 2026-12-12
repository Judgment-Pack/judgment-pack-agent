# ADR-0032: What a delegated child's time limit does in a task-steps run

Status: accepted (v0.19.0, #304)

## Context

A delegated child has a time limit (its task budget's `milliseconds`, a declared sub-agent's `bounds.milliseconds`). The limit was a deadline on the child's context. In a task-steps run the child's durable commits run under that context, so a deadline that expired inside a commit made the commit's outcome unknown, and an unknown outcome closes the run's dispatch (ADR-0025, storage design). A child that was slow to the limit ended the whole run, and the run said "The response was stopped.", the words for a person's stop. A slow store counted against the child's own time as well.

## Decision

1. A task-steps child's limit counts the child's provider time only: the time a model request is in flight, or a subagent invocation, less the host work the invocation waits on (a durable commit, a tool call). Host work that overlaps (two callbacks, a commit under a body read) is one suspension: the clock starts again when the last of them ends. The child's context has no deadline, and the engine's turn wall clock is not set from a sub-agent's bound in a task-steps run, so the limit never cuts a durable write. Time is read from an injectable clock (`Clock` in Go, `clock` in TypeScript).
2. A new member, `delegation.childTimeLimit` (a format-2 layer only, like `guardrail.callId`, ADR-0031), selects what a spent limit does:
   - `task-fails` (the default, and what an unset member means): once the limit is spent no further request is sent. The child's task fails with the time-limit reason (`timeout`, "The task reached its time limit. No automatic retry was made."), and the parent carries on with that failed task, in the run and after a resume. A request already in flight is read to its end, because abandoning it is an unknown outcome and an unknown outcome closes the run.
   - `run-stops`: the limit also cancels the request in flight, and the run stops however the limit was reached, a request in flight cancelled or the next request refused before dispatch, with exactly one error that names the time limit (`timeout`), never a person's stop (`cancelled`, "The response was stopped."). The task's own record, failed with the time-limit reason, is out before that error.
3. The member has no schema default: it is absent from the resolved policy and every record where no layer sets it, so a v0.18.0 reader refuses a policy that holds it as an unknown member, as with ADR-0031. A policy layer is the child's too: a delegated child inherits the member as every member that is not a model role.
4. A resume keeps the run's setting: the member is part of the resolved policy the checkpoint carries, which a resume compares member by member, so a resume under another `delegation.childTimeLimit` (or under none where the run had one, or the reverse) is refused as any policy change is (`stale-state`, "The policy differs from the saved run."), before anything is asked. A resume of a `complete` head is refused `RunComplete` before any request (ADR-0025, #328), in both engines.
5. Names: `delegation` is the new section (the setting is about delegated children); `childTimeLimit` says whose limit; the values name the consequence (`task-fails`, `run-stops`).

## Consequences

- Unset used to stop the run (the old behaviour); now it fails the child's task and the parent carries on. A host that relied on the stop sets `run-stops`.
- A child that spent its limit no longer returns partial text in a task-steps run: its task fails.
- Under `task-fails` the limit is checked between requests: a request in flight is not abandoned, so a provider that never answers is bound by the turn's own wall clock (`budget.turnMilliseconds`), not by the child's limit.
- The batch has no wall deadline of its own in a task-steps run: the batch is its children's limits.
