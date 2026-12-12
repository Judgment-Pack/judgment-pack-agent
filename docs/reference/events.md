# Run events

## Sources

Schemas:

- `contract/schemas/run-event.json`
- `contract/schemas/tool-call.json`
- `contract/schemas/tool-result.json`

> generated; edit the sources, then run `node scripts/gen-reference.mjs`. `--check` fails where this page differs from them.

One event of a run, from the adapter to the host, in order, discriminated by type. Every kind of the Desk's AssistantEvent union (web/src/assistant/engine.ts) at the pinned commit, with its members spelled as the Desk spells them. A run ends with exactly one end and nothing follows it; a run the consumer left gets no end. Some events are the host's own, interleaved into the same stream rather than emitted by a loop: the tool gate's guardrail rewrote and refused, the shared context boundary's execution_checkpoint, budget_paused (which also replaces a loop's own budget_paused or request-limit error) and approval_requested (ADR-0008: emitted in place of an act call's tool_call where the host's approval policy answers ask), and the delegation coordinator's delegated_task. critic_decided (ADR-0010) is emitted by the adapter once per run, where the critic would start or where it is skipped. The versioned record reader refuses newer versions and unknown structural members. Historical events omit version. Feature-free writers emit version 1. Writers select version 2 for repeat detection, route decisions/widening, runtime approval requests and events carrying checkpoint 3; task-aware plan lifecycle and approval events also explicitly select version 2. An explicitly selected version 2 is preserved.

See also: [tools.md](tools.md), [delegation.md](delegation.md), [critic.md](critic.md), [skills.md](skills.md), [budget.md](budget.md), [reasons.md](reasons.md), [checkpoint.md](checkpoint.md).

## The 42 kinds

| Kind | Defined in | Required beyond type |
| --- | --- | --- |
| `execution_checkpoint` | `run-event.json $defs/execution_checkpoint` | `checkpoint` |
| `budget_paused` | `run-event.json $defs/budget_paused` | `checkpoint` |
| `approval_requested` | `run-event.json $defs/approval_requested` | `callId` |
| `steered` | `run-event.json $defs/steered` | `bytes`, `atRequest` |
| `compacted` | `run-event.json $defs/compacted` | `turns`, `bytes`, `digest`, `mode` |
| `skill_loaded` | `run-event.json $defs/skill_loaded` | `skill`, `bytes` |
| `skill_unloaded` | `run-event.json $defs/skill_unloaded` | `id` |
| `retry` | `run-event.json $defs/retry` | `attempt` |
| `response_recovery` | `run-event.json $defs/response_recovery` |  |
| `delegation_requested` | `run-event.json $defs/delegation_requested` | `request` |
| `delegated_task` | `run-event.json $defs/delegated_task` | `task` |
| `user_question` | `run-event.json $defs/user_question` | `id`, `question` |
| `reasoning` | `run-event.json $defs/reasoning` | `text`, `done` |
| `message` | `run-event.json $defs/message` | `text` |
| `message_progress` | `run-event.json $defs/message_progress` | `text` |
| `tool_call` | `tool-call.json` | `name`, `args` |
| `tool_result` | `tool-result.json` | `name`, `isError`, `text` |
| `guardrail` | `run-event.json $defs/guardrail` | `tool`, `action`, `detail` |
| `thinking_unavailable` | `run-event.json $defs/thinking_unavailable` | `detail` |
| `critic_decided` | `run-event.json $defs/critic_decided` | `mode`, `ran`, `reason` |
| `critique` | `run-event.json $defs/critique` | `refuted`, `checks`, `text` |
| `proposal` | `run-event.json $defs/proposal` | `document`, `unknowns`, `digest` |
| `error` | `run-event.json $defs/error` | `message` |
| `end` | `run-event.json $defs/end` |  |
| `policy_resolved` | `run-event.json $defs/policy_resolved` | `members` |
| `memory_proposed` | `run-event.json $defs/memory_proposed` | `memory` |
| `memory_recalled` | `run-event.json $defs/memory_recalled` | `ids`, `digests`, `bytes` |
| `edit_applied` | `run-event.json $defs/edit_applied` | `document`, `line`, `bytes`, `valid` |
| `edit_refused` | `run-event.json $defs/edit_refused` | `reason` |
| `output_guarded` | `run-event.json $defs/output_guarded` | `where`, `pattern`, `action` |
| `export_written` | `run-event.json $defs/export_written` | `records`, `bytes`, `digest` |
| `connection_switched` | `run-event.json $defs/connection_switched` | `role`, `from`, `to`, `reason` |
| `usage` | `run-event.json $defs/usage` | `usage` |
| `recorded` | `run-event.json $defs/recorded` | `id`, `bytes` |
| `plan_revised` | `run-event.json $defs/plan_revised` | `execution`, `sequence`, `previous`, `revision`, `explanation`, `diff` |
| `plan_departed` | `run-event.json $defs/plan_departed` | `execution`, `revision`, `acceptedRevision`, `explanation`, `departures` |
| `plan_completion_refused` | `run-event.json $defs/plan_completion_refused` | `execution`, `revision`, `reason` |
| `plan_drift_decided` | `run-event.json $defs/plan_drift_decided` | `execution`, `callId`, `revision`, `candidateRevision`, `approved` |
| `route_decided` | `run-event.json $defs/route_decided` | `route` |
| `route_widened` | `run-event.json $defs/route_widened` | `route` |
| `repeat_detected` | `run-event.json $defs/repeat_detected` | `execution`, `dispatchId`, `keyDigest`, `count`, `reminder`, `stopped` |
| `hook_applied` | `run-event.json $defs/hook_applied` | `point`, `action`, `digest` |

## Emitters and package consumers

Source-derived publication/construction sites and explicit event discriminant reads in production package code. TypeScript follows compiler-resolved event arguments, yields, local bindings and returned factories; Go parses event constructors, event-return paths and the JSON-backed event factories. Tests, fixtures, examples, generated declarations and framework message parts do not establish emission. Every schema kind must have an emitter in both languages.

Consumer entries identify explicit kind reads, not delivery guarantees. Generic event forwarding and storage apply to all kinds and are not repeated in every row. Checkpoint/controller and run-report readers appear only for kinds they inspect; reports also project checkpoint facts and do not consume every kind individually.

| Kind | TypeScript emitters | Go emitters | TypeScript consumers | Go consumers |
| --- | --- | --- | --- | --- |
| `execution_checkpoint` | [`packages/harness/context/managed.ts:129`](../../packages/harness/context/managed.ts#L129), [`packages/harness/context/managed.ts:144`](../../packages/harness/context/managed.ts#L144), [`packages/harness/context/managed.ts:270`](../../packages/harness/context/managed.ts#L270), [`packages/harness/context/managed.ts:277`](../../packages/harness/context/managed.ts#L277), [`packages/harness/delegation.ts:510`](../../packages/harness/delegation.ts#L510), [`packages/harness/storage/writer.ts:1099`](../../packages/harness/storage/writer.ts#L1099), [`packages/harness/storage/writer.ts:345`](../../packages/harness/storage/writer.ts#L345), [`packages/harness/storage/writer.ts:374`](../../packages/harness/storage/writer.ts#L374), [`packages/harness/storage/writer.ts:548`](../../packages/harness/storage/writer.ts#L548), [`packages/harness/storage/writer.ts:992`](../../packages/harness/storage/writer.ts#L992) | [`go/adapter/delegate/agent.go:389`](../../go/adapter/delegate/agent.go#L389), [`go/adapter/delegate/calls.go:128`](../../go/adapter/delegate/calls.go#L128), [`go/context/managed.go:138`](../../go/context/managed.go#L138), [`go/context/managed.go:242`](../../go/context/managed.go#L242), [`go/context/managed.go:430`](../../go/context/managed.go#L430), [`go/context/native_plan_pause.go:128`](../../go/context/native_plan_pause.go#L128), [`go/context/native_plan_pause.go:159`](../../go/context/native_plan_pause.go#L159), [`go/context/run_writer.go:3445`](../../go/context/run_writer.go#L3445), [`go/context/run_writer.go:3557`](../../go/context/run_writer.go#L3557), [`go/context/run_writer.go:649`](../../go/context/run_writer.go#L649), [`go/context/session.go:2366`](../../go/context/session.go#L2366) | [`packages/harness/corpus.ts:167`](../../packages/harness/corpus.ts#L167), [`packages/harness/delegation.ts:1110`](../../packages/harness/delegation.ts#L1110), [`packages/harness/delegation.ts:1111`](../../packages/harness/delegation.ts#L1111), [`packages/harness/delegation.ts:770`](../../packages/harness/delegation.ts#L770), [`packages/harness/history/capture.ts:74`](../../packages/harness/history/capture.ts#L74), [`packages/harness/history/view.ts:93`](../../packages/harness/history/view.ts#L93), [`packages/harness/recordReader.ts:110`](../../packages/harness/recordReader.ts#L110), [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111), [`packages/harness/runReport.ts:82`](../../packages/harness/runReport.ts#L82), [`packages/harness/runReport.ts:87`](../../packages/harness/runReport.ts#L87), [`packages/harness/storage/nativePlanPause.ts:64`](../../packages/harness/storage/nativePlanPause.ts#L64), [`packages/harness/storage/writer.ts:667`](../../packages/harness/storage/writer.ts#L667), [`packages/harness/storage/writer.ts:669`](../../packages/harness/storage/writer.ts#L669), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/batch.go:327`](../../go/adapter/delegate/batch.go#L327), [`go/adapter/delegate/batch.go:331`](../../go/adapter/delegate/batch.go#L331), [`go/adapter/delegate/batch.go:332`](../../go/adapter/delegate/batch.go#L332), [`go/adapter/delegate/coordinator.go:685`](../../go/adapter/delegate/coordinator.go#L685), [`go/adapter/delegate/coordinator.go:686`](../../go/adapter/delegate/coordinator.go#L686), [`go/context/history_view.go:315`](../../go/context/history_view.go#L315), [`go/context/native_plan_pause.go:457`](../../go/context/native_plan_pause.go#L457), [`go/context/run_report.go:204`](../../go/context/run_report.go#L204), [`go/context/run_report.go:205`](../../go/context/run_report.go#L205), [`go/context/run_writer.go:1263`](../../go/context/run_writer.go#L1263), [`go/context/run_writer.go:1264`](../../go/context/run_writer.go#L1264), [`go/context/run_writer.go:897`](../../go/context/run_writer.go#L897), [`go/context/run_writer.go:898`](../../go/context/run_writer.go#L898), [`go/context/run_writer.go:912`](../../go/context/run_writer.go#L912), [`go/contract/records.go:608`](../../go/contract/records.go#L608), [`go/contract/records.go:624`](../../go/contract/records.go#L624) |
| `budget_paused` | [`packages/harness/context/managed.ts:129`](../../packages/harness/context/managed.ts#L129), [`packages/harness/engines/deepagents/loop.ts:1133`](../../packages/harness/engines/deepagents/loop.ts#L1133), [`packages/harness/engines/vercel/loop.ts:1880`](../../packages/harness/engines/vercel/loop.ts#L1880) | [`go/adapter/agent/agent.go:196`](../../go/adapter/agent/agent.go#L196), [`go/adapter/eino/run.go:216`](../../go/adapter/eino/run.go#L216), [`go/context/managed.go:291`](../../go/context/managed.go#L291), [`go/context/managed.go:301`](../../go/context/managed.go#L301) | [`packages/harness/context/managed.ts:197`](../../packages/harness/context/managed.ts#L197), [`packages/harness/context/managed.ts:222`](../../packages/harness/context/managed.ts#L222), [`packages/harness/context/managed.ts:238`](../../packages/harness/context/managed.ts#L238), [`packages/harness/delegation.ts:1110`](../../packages/harness/delegation.ts#L1110), [`packages/harness/delegation.ts:779`](../../packages/harness/delegation.ts#L779), [`packages/harness/history/view.ts:93`](../../packages/harness/history/view.ts#L93), [`packages/harness/recordReader.ts:110`](../../packages/harness/recordReader.ts#L110), [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111), [`packages/harness/runReport.ts:82`](../../packages/harness/runReport.ts#L82), [`packages/harness/runReport.ts:87`](../../packages/harness/runReport.ts#L87), [`packages/harness/storage/writer.ts:667`](../../packages/harness/storage/writer.ts#L667), [`packages/harness/storage/writer.ts:669`](../../packages/harness/storage/writer.ts#L669), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/batch.go:368`](../../go/adapter/delegate/batch.go#L368), [`go/adapter/delegate/coordinator.go:702`](../../go/adapter/delegate/coordinator.go#L702), [`go/adapter/delegate/coordinator.go:703`](../../go/adapter/delegate/coordinator.go#L703), [`go/context/history_view.go:315`](../../go/context/history_view.go#L315), [`go/context/managed.go:183`](../../go/context/managed.go#L183), [`go/context/managed.go:232`](../../go/context/managed.go#L232), [`go/context/managed.go:276`](../../go/context/managed.go#L276), [`go/context/run_report.go:206`](../../go/context/run_report.go#L206), [`go/context/run_report.go:207`](../../go/context/run_report.go#L207), [`go/context/run_writer.go:1266`](../../go/context/run_writer.go#L1266), [`go/context/run_writer.go:1267`](../../go/context/run_writer.go#L1267), [`go/context/run_writer.go:906`](../../go/context/run_writer.go#L906), [`go/context/run_writer.go:907`](../../go/context/run_writer.go#L907), [`go/context/run_writer.go:912`](../../go/context/run_writer.go#L912), [`go/contract/records.go:608`](../../go/contract/records.go#L608), [`go/contract/records.go:624`](../../go/contract/records.go#L624) |
| `approval_requested` | [`packages/harness/context/session.ts:582`](../../packages/harness/context/session.ts#L582), [`packages/harness/execution/controller.ts:403`](../../packages/harness/execution/controller.ts#L403), [`packages/harness/execution/controller.ts:405`](../../packages/harness/execution/controller.ts#L405) | [`go/context/plan_actions.go:393`](../../go/context/plan_actions.go#L393), [`go/context/session.go:1454`](../../go/context/session.go#L1454) | [`packages/harness/context/managed.ts:130`](../../packages/harness/context/managed.ts#L130), [`packages/harness/context/managed.ts:151`](../../packages/harness/context/managed.ts#L151), [`packages/harness/context/managed.ts:196`](../../packages/harness/context/managed.ts#L196), [`packages/harness/context/managed.ts:204`](../../packages/harness/context/managed.ts#L204), [`packages/harness/context/managed.ts:235`](../../packages/harness/context/managed.ts#L235), [`packages/harness/context/managed.ts:270`](../../packages/harness/context/managed.ts#L270), [`packages/harness/recordReader.ts:110`](../../packages/harness/recordReader.ts#L110), [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111), [`packages/harness/storage/writer.ts:666`](../../packages/harness/storage/writer.ts#L666), [`packages/harness/storage/writer.ts:794`](../../packages/harness/storage/writer.ts#L794) | [`go/context/managed.go:192`](../../go/context/managed.go#L192), [`go/context/managed.go:193`](../../go/context/managed.go#L193), [`go/context/managed.go:234`](../../go/context/managed.go#L234), [`go/context/run_writer.go:2938`](../../go/context/run_writer.go#L2938), [`go/context/run_writer.go:2939`](../../go/context/run_writer.go#L2939), [`go/context/run_writer.go:2956`](../../go/context/run_writer.go#L2956), [`go/context/run_writer.go:2957`](../../go/context/run_writer.go#L2957), [`go/contract/records.go:608`](../../go/contract/records.go#L608), [`go/contract/records.go:624`](../../go/contract/records.go#L624) |
| `compacted` | [`packages/harness/context/session.ts:899`](../../packages/harness/context/session.ts#L899) | [`go/context/session.go:1200`](../../go/context/session.go#L1200) | — | — |
| `skill_loaded` | [`packages/harness/skills.ts:599`](../../packages/harness/skills.ts#L599) | [`go/context/skills.go:792`](../../go/context/skills.go#L792) | — | — |
| `skill_unloaded` | [`packages/harness/skills.ts:611`](../../packages/harness/skills.ts#L611) | [`go/context/skills.go:827`](../../go/context/skills.go#L827) | — | — |
| `retry` | [`packages/harness/engines/codex/index.ts:131`](../../packages/harness/engines/codex/index.ts#L131), [`packages/harness/engines/deepagents/loop.ts:602`](../../packages/harness/engines/deepagents/loop.ts#L602), [`packages/harness/engines/vercel/loop.ts:1121`](../../packages/harness/engines/vercel/loop.ts#L1121) | [`go/adapter/agent/invoke.go:515`](../../go/adapter/agent/invoke.go#L515), [`go/adapter/eino/run.go:425`](../../go/adapter/eino/run.go#L425) | — | — |
| `response_recovery` | [`packages/harness/engines/codex/index.ts:337`](../../packages/harness/engines/codex/index.ts#L337), [`packages/harness/engines/deepagents/loop.ts:716`](../../packages/harness/engines/deepagents/loop.ts#L716), [`packages/harness/engines/deepagents/loop.ts:719`](../../packages/harness/engines/deepagents/loop.ts#L719), [`packages/harness/engines/vercel/loop.ts:1227`](../../packages/harness/engines/vercel/loop.ts#L1227), [`packages/harness/engines/vercel/loop.ts:1230`](../../packages/harness/engines/vercel/loop.ts#L1230) | [`go/adapter/agent/agent.go:421`](../../go/adapter/agent/agent.go#L421), [`go/adapter/eino/loopphase.go:43`](../../go/adapter/eino/loopphase.go#L43), [`go/adapter/eino/loopphase.go:55`](../../go/adapter/eino/loopphase.go#L55) | — | — |
| `delegation_requested` | [`packages/harness/engines/codex/index.ts:199`](../../packages/harness/engines/codex/index.ts#L199) | [`go/adapter/agent/invoke.go:787`](../../go/adapter/agent/invoke.go#L787) | [`packages/harness/context/managed.ts:180`](../../packages/harness/context/managed.ts#L180), [`packages/harness/delegation.ts:1112`](../../packages/harness/delegation.ts#L1112), [`packages/harness/delegation.ts:785`](../../packages/harness/delegation.ts#L785), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/coordinator.go:665`](../../go/adapter/delegate/coordinator.go#L665), [`go/adapter/delegate/coordinator.go:667`](../../go/adapter/delegate/coordinator.go#L667), [`go/context/output_boundary.go:75`](../../go/context/output_boundary.go#L75), [`go/context/output_boundary.go:76`](../../go/context/output_boundary.go#L76), [`go/context/output_boundary.go:80`](../../go/context/output_boundary.go#L80), [`go/context/run_writer.go:1255`](../../go/context/run_writer.go#L1255), [`go/context/run_writer.go:1256`](../../go/context/run_writer.go#L1256) |
| `delegated_task` | [`packages/harness/delegation.ts:476`](../../packages/harness/delegation.ts#L476) | [`go/adapter/delegate/coordinator.go:446`](../../go/adapter/delegate/coordinator.go#L446) | [`packages/harness/storage/writer.ts:1276`](../../packages/harness/storage/writer.ts#L1276), [`packages/harness/storage/writer.ts:673`](../../packages/harness/storage/writer.ts#L673) | [`go/adapter/delegate/coordinator.go:452`](../../go/adapter/delegate/coordinator.go#L452), [`go/context/run_writer.go:3613`](../../go/context/run_writer.go#L3613), [`go/context/run_writer.go:3618`](../../go/context/run_writer.go#L3618), [`go/context/run_writer.go:3629`](../../go/context/run_writer.go#L3629), [`go/context/run_writer.go:3808`](../../go/context/run_writer.go#L3808), [`go/context/run_writer.go:3811`](../../go/context/run_writer.go#L3811), [`go/context/run_writer.go:3812`](../../go/context/run_writer.go#L3812), [`go/context/run_writer.go:916`](../../go/context/run_writer.go#L916), [`go/context/run_writer.go:919`](../../go/context/run_writer.go#L919), [`go/contract/records.go:624`](../../go/contract/records.go#L624) |
| `user_question` | [`packages/harness/engines/codex/index.ts:207`](../../packages/harness/engines/codex/index.ts#L207), [`packages/harness/engines/deepagents/loop.ts:521`](../../packages/harness/engines/deepagents/loop.ts#L521), [`packages/harness/engines/vercel/loop.ts:988`](../../packages/harness/engines/vercel/loop.ts#L988) | [`go/adapter/agent/invoke.go:798`](../../go/adapter/agent/invoke.go#L798), [`go/adapter/eino/calls.go:318`](../../go/adapter/eino/calls.go#L318) | [`packages/harness/context/managed.ts:179`](../../packages/harness/context/managed.ts#L179), [`packages/harness/context/managed.ts:197`](../../packages/harness/context/managed.ts#L197), [`packages/harness/context/managed.ts:244`](../../packages/harness/context/managed.ts#L244), [`packages/harness/context/managed.ts:245`](../../packages/harness/context/managed.ts#L245), [`packages/harness/context/managed.ts:246`](../../packages/harness/context/managed.ts#L246), [`packages/harness/delegation.ts:783`](../../packages/harness/delegation.ts#L783), [`packages/harness/storage/successor.ts:118`](../../packages/harness/storage/successor.ts#L118), [`packages/harness/storage/wait.ts:736`](../../packages/harness/storage/wait.ts#L736) | [`go/adapter/delegate/batch.go:374`](../../go/adapter/delegate/batch.go#L374), [`go/adapter/delegate/batch.go:375`](../../go/adapter/delegate/batch.go#L375), [`go/context/managed.go:183`](../../go/context/managed.go#L183), [`go/context/managed.go:309`](../../go/context/managed.go#L309), [`go/context/managed.go:317`](../../go/context/managed.go#L317), [`go/context/output_boundary.go:67`](../../go/context/output_boundary.go#L67), [`go/context/output_boundary.go:68`](../../go/context/output_boundary.go#L68), [`go/context/output_boundary.go:72`](../../go/context/output_boundary.go#L72), [`go/context/run_successor.go:173`](../../go/context/run_successor.go#L173), [`go/context/run_wait.go:2365`](../../go/context/run_wait.go#L2365) |
| `reasoning` | [`packages/harness/engines/deepagents/loop.ts:621`](../../packages/harness/engines/deepagents/loop.ts#L621), [`packages/harness/engines/deepagents/loop.ts:624`](../../packages/harness/engines/deepagents/loop.ts#L624), [`packages/harness/engines/vercel/loop.ts:1339`](../../packages/harness/engines/vercel/loop.ts#L1339), [`packages/harness/engines/vercel/loop.ts:1345`](../../packages/harness/engines/vercel/loop.ts#L1345), [`packages/harness/engines/vercel/loop.ts:1653`](../../packages/harness/engines/vercel/loop.ts#L1653), [`packages/harness/engines/vercel/loop.ts:1657`](../../packages/harness/engines/vercel/loop.ts#L1657) | [`go/adapter/eino/step.go:36`](../../go/adapter/eino/step.go#L36), [`go/adapter/eino/step.go:42`](../../go/adapter/eino/step.go#L42) | [`packages/harness/context/managed.ts:174`](../../packages/harness/context/managed.ts#L174), [`packages/harness/context/managed.ts:175`](../../packages/harness/context/managed.ts#L175) | [`go/context/managed.go:154`](../../go/context/managed.go#L154), [`go/context/output_boundary.go:49`](../../go/context/output_boundary.go#L49), [`go/context/output_boundary.go:50`](../../go/context/output_boundary.go#L50) |
| `message` | [`packages/harness/engines/codex/index.ts:142`](../../packages/harness/engines/codex/index.ts#L142), [`packages/harness/engines/codex/index.ts:313`](../../packages/harness/engines/codex/index.ts#L313), [`packages/harness/engines/codex/index.ts:334`](../../packages/harness/engines/codex/index.ts#L334), [`packages/harness/engines/codex/index.ts:352`](../../packages/harness/engines/codex/index.ts#L352), [`packages/harness/engines/codex/index.ts:363`](../../packages/harness/engines/codex/index.ts#L363), [`packages/harness/engines/deepagents/loop.ts:685`](../../packages/harness/engines/deepagents/loop.ts#L685), [`packages/harness/engines/deepagents/loop.ts:894`](../../packages/harness/engines/deepagents/loop.ts#L894), [`packages/harness/engines/deepagents/loop.ts:900`](../../packages/harness/engines/deepagents/loop.ts#L900), [`packages/harness/engines/deepagents/loop.ts:905`](../../packages/harness/engines/deepagents/loop.ts#L905), [`packages/harness/engines/vercel/loop.ts:1198`](../../packages/harness/engines/vercel/loop.ts#L1198), [`packages/harness/engines/vercel/loop.ts:1480`](../../packages/harness/engines/vercel/loop.ts#L1480), [`packages/harness/engines/vercel/loop.ts:1486`](../../packages/harness/engines/vercel/loop.ts#L1486), [`packages/harness/engines/vercel/loop.ts:1493`](../../packages/harness/engines/vercel/loop.ts#L1493) | [`go/adapter/agent/agent.go:638`](../../go/adapter/agent/agent.go#L638), [`go/adapter/eino/loop.go:174`](../../go/adapter/eino/loop.go#L174), [`go/adapter/eino/loop.go:350`](../../go/adapter/eino/loop.go#L350) | [`packages/harness/context/managed.ts:176`](../../packages/harness/context/managed.ts#L176), [`packages/harness/delegation.ts:775`](../../packages/harness/delegation.ts#L775), [`packages/harness/history/feedback.ts:29`](../../packages/harness/history/feedback.ts#L29), [`packages/harness/storage/history.ts:129`](../../packages/harness/storage/history.ts#L129) | [`go/adapter/delegate/batch.go:348`](../../go/adapter/delegate/batch.go#L348), [`go/adapter/delegate/batch.go:352`](../../go/adapter/delegate/batch.go#L352), [`go/context/history_metadata_store.go:130`](../../go/context/history_metadata_store.go#L130), [`go/context/output_boundary.go:52`](../../go/context/output_boundary.go#L52), [`go/context/output_boundary.go:53`](../../go/context/output_boundary.go#L53) |
| `message_progress` | [`packages/harness/delegation.ts:777`](../../packages/harness/delegation.ts#L777), [`packages/harness/delegation.ts:948`](../../packages/harness/delegation.ts#L948), [`packages/harness/delegation.ts:966`](../../packages/harness/delegation.ts#L966), [`packages/harness/engines/codex/index.ts:137`](../../packages/harness/engines/codex/index.ts#L137), [`packages/harness/engines/deepagents/loop.ts:618`](../../packages/harness/engines/deepagents/loop.ts#L618), [`packages/harness/engines/deepagents/loop.ts:715`](../../packages/harness/engines/deepagents/loop.ts#L715), [`packages/harness/engines/vercel/loop.ts:1209`](../../packages/harness/engines/vercel/loop.ts#L1209), [`packages/harness/engines/vercel/loop.ts:1226`](../../packages/harness/engines/vercel/loop.ts#L1226) | [`go/adapter/agent/invoke.go:522`](../../go/adapter/agent/invoke.go#L522), [`go/adapter/delegate/batch.go:358`](../../go/adapter/delegate/batch.go#L358), [`go/adapter/delegate/run.go:132`](../../go/adapter/delegate/run.go#L132), [`go/adapter/delegate/run.go:330`](../../go/adapter/delegate/run.go#L330), [`go/adapter/eino/loopphase.go:40`](../../go/adapter/eino/loopphase.go#L40), [`go/adapter/eino/step.go:30`](../../go/adapter/eino/step.go#L30) | [`packages/harness/context/managed.ts:174`](../../packages/harness/context/managed.ts#L174), [`packages/harness/delegation.ts:777`](../../packages/harness/delegation.ts#L777), [`packages/harness/engines/deepagents/loop.ts:410`](../../packages/harness/engines/deepagents/loop.ts#L410), [`packages/harness/engines/vercel/loop.ts:833`](../../packages/harness/engines/vercel/loop.ts#L833) | [`go/adapter/delegate/batch.go:354`](../../go/adapter/delegate/batch.go#L354), [`go/adapter/delegate/batch.go:355`](../../go/adapter/delegate/batch.go#L355), [`go/adapter/delegate/batch.go:356`](../../go/adapter/delegate/batch.go#L356), [`go/adapter/delegate/batch.go:358`](../../go/adapter/delegate/batch.go#L358), [`go/adapter/eino/run.go:266`](../../go/adapter/eino/run.go#L266), [`go/context/managed.go:154`](../../go/context/managed.go#L154) |
| `tool_call` | [`packages/harness/engines/codex/index.ts:158`](../../packages/harness/engines/codex/index.ts#L158), [`packages/harness/engines/codex/index.ts:187`](../../packages/harness/engines/codex/index.ts#L187), [`packages/harness/engines/codex/index.ts:263`](../../packages/harness/engines/codex/index.ts#L263), [`packages/harness/engines/deepagents/loop.ts:437`](../../packages/harness/engines/deepagents/loop.ts#L437), [`packages/harness/engines/deepagents/loop.ts:467`](../../packages/harness/engines/deepagents/loop.ts#L467), [`packages/harness/engines/deepagents/loop.ts:505`](../../packages/harness/engines/deepagents/loop.ts#L505), [`packages/harness/engines/deepagents/loop.ts:556`](../../packages/harness/engines/deepagents/loop.ts#L556), [`packages/harness/engines/deepagents/loop.ts:568`](../../packages/harness/engines/deepagents/loop.ts#L568), [`packages/harness/engines/vercel/loop.ts:1042`](../../packages/harness/engines/vercel/loop.ts#L1042), [`packages/harness/engines/vercel/loop.ts:1082`](../../packages/harness/engines/vercel/loop.ts#L1082), [`packages/harness/engines/vercel/loop.ts:856`](../../packages/harness/engines/vercel/loop.ts#L856), [`packages/harness/engines/vercel/loop.ts:911`](../../packages/harness/engines/vercel/loop.ts#L911), [`packages/harness/engines/vercel/loop.ts:971`](../../packages/harness/engines/vercel/loop.ts#L971) | [`go/adapter/agent/invoke.go:924`](../../go/adapter/agent/invoke.go#L924), [`go/adapter/eino/calls.go:103`](../../go/adapter/eino/calls.go#L103) | [`packages/harness/context/managed.ts:177`](../../packages/harness/context/managed.ts#L177), [`packages/harness/context/managed.ts:197`](../../packages/harness/context/managed.ts#L197), [`packages/harness/context/managed.ts:205`](../../packages/harness/context/managed.ts#L205), [`packages/harness/context/managed.ts:206`](../../packages/harness/context/managed.ts#L206), [`packages/harness/context/managed.ts:244`](../../packages/harness/context/managed.ts#L244), [`packages/harness/context/managed.ts:289`](../../packages/harness/context/managed.ts#L289), [`packages/harness/corpus.ts:168`](../../packages/harness/corpus.ts#L168), [`packages/harness/execution/controller.ts:294`](../../packages/harness/execution/controller.ts#L294), [`packages/harness/history/capture.ts:119`](../../packages/harness/history/capture.ts#L119), [`packages/harness/history/capture.ts:77`](../../packages/harness/history/capture.ts#L77), [`packages/harness/toolSources.ts:1647`](../../packages/harness/toolSources.ts#L1647), [`packages/harness/toolSources.ts:1650`](../../packages/harness/toolSources.ts#L1650) | [`go/context/managed.go:183`](../../go/context/managed.go#L183), [`go/context/managed.go:195`](../../go/context/managed.go#L195), [`go/context/managed.go:202`](../../go/context/managed.go#L202), [`go/context/managed.go:271`](../../go/context/managed.go#L271), [`go/context/managed.go:272`](../../go/context/managed.go#L272), [`go/context/managed.go:309`](../../go/context/managed.go#L309), [`go/context/managed.go:311`](../../go/context/managed.go#L311), [`go/context/managed.go:312`](../../go/context/managed.go#L312), [`go/context/managed.go:500`](../../go/context/managed.go#L500), [`go/context/managed.go:503`](../../go/context/managed.go#L503), [`go/context/output_boundary.go:55`](../../go/context/output_boundary.go#L55), [`go/context/output_boundary.go:57`](../../go/context/output_boundary.go#L57), [`go/context/output_boundary.go:59`](../../go/context/output_boundary.go#L59), [`go/context/output_boundary.go:60`](../../go/context/output_boundary.go#L60), [`go/context/sources.go:2892`](../../go/context/sources.go#L2892), [`go/context/sources.go:2893`](../../go/context/sources.go#L2893), [`go/context/sources.go:2897`](../../go/context/sources.go#L2897), [`go/context/sources.go:2900`](../../go/context/sources.go#L2900), [`go/contract/records.go:624`](../../go/contract/records.go#L624) |
| `tool_result` | [`packages/harness/context/managed.ts:212`](../../packages/harness/context/managed.ts#L212), [`packages/harness/engines/codex/index.ts:163`](../../packages/harness/engines/codex/index.ts#L163), [`packages/harness/engines/codex/index.ts:231`](../../packages/harness/engines/codex/index.ts#L231), [`packages/harness/engines/codex/index.ts:275`](../../packages/harness/engines/codex/index.ts#L275), [`packages/harness/engines/deepagents/loop.ts:438`](../../packages/harness/engines/deepagents/loop.ts#L438), [`packages/harness/engines/deepagents/loop.ts:475`](../../packages/harness/engines/deepagents/loop.ts#L475), [`packages/harness/engines/deepagents/loop.ts:479`](../../packages/harness/engines/deepagents/loop.ts#L479), [`packages/harness/engines/deepagents/loop.ts:539`](../../packages/harness/engines/deepagents/loop.ts#L539), [`packages/harness/engines/deepagents/loop.ts:543`](../../packages/harness/engines/deepagents/loop.ts#L543), [`packages/harness/engines/deepagents/loop.ts:558`](../../packages/harness/engines/deepagents/loop.ts#L558), [`packages/harness/engines/deepagents/loop.ts:569`](../../packages/harness/engines/deepagents/loop.ts#L569), [`packages/harness/engines/vercel/loop.ts:1008`](../../packages/harness/engines/vercel/loop.ts#L1008), [`packages/harness/engines/vercel/loop.ts:1012`](../../packages/harness/engines/vercel/loop.ts#L1012), [`packages/harness/engines/vercel/loop.ts:1017`](../../packages/harness/engines/vercel/loop.ts#L1017), [`packages/harness/engines/vercel/loop.ts:1043`](../../packages/harness/engines/vercel/loop.ts#L1043), [`packages/harness/engines/vercel/loop.ts:1084`](../../packages/harness/engines/vercel/loop.ts#L1084), [`packages/harness/engines/vercel/loop.ts:857`](../../packages/harness/engines/vercel/loop.ts#L857), [`packages/harness/engines/vercel/loop.ts:927`](../../packages/harness/engines/vercel/loop.ts#L927), [`packages/harness/engines/vercel/loop.ts:932`](../../packages/harness/engines/vercel/loop.ts#L932) | [`go/adapter/agent/invoke.go:935`](../../go/adapter/agent/invoke.go#L935), [`go/adapter/eino/calls.go:114`](../../go/adapter/eino/calls.go#L114), [`go/context/managed.go:208`](../../go/context/managed.go#L208), [`go/gate/session.go:364`](../../go/gate/session.go#L364) | [`packages/harness/context/managed.ts:178`](../../packages/harness/context/managed.ts#L178), [`packages/harness/context/managed.ts:197`](../../packages/harness/context/managed.ts#L197), [`packages/harness/context/managed.ts:218`](../../packages/harness/context/managed.ts#L218), [`packages/harness/context/managed.ts:243`](../../packages/harness/context/managed.ts#L243), [`packages/harness/context/managed.ts:244`](../../packages/harness/context/managed.ts#L244), [`packages/harness/context/managed.ts:289`](../../packages/harness/context/managed.ts#L289), [`packages/harness/corpus.ts:173`](../../packages/harness/corpus.ts#L173), [`packages/harness/corpus.ts:32`](../../packages/harness/corpus.ts#L32), [`packages/harness/execution/controller.ts:299`](../../packages/harness/execution/controller.ts#L299), [`packages/harness/history/capture.ts:119`](../../packages/harness/history/capture.ts#L119), [`packages/harness/history/capture.ts:77`](../../packages/harness/history/capture.ts#L77), [`packages/harness/toolSources.ts:1647`](../../packages/harness/toolSources.ts#L1647) | [`go/context/managed.go:183`](../../go/context/managed.go#L183), [`go/context/managed.go:210`](../../go/context/managed.go#L210), [`go/context/managed.go:219`](../../go/context/managed.go#L219), [`go/context/managed.go:273`](../../go/context/managed.go#L273), [`go/context/managed.go:274`](../../go/context/managed.go#L274), [`go/context/managed.go:295`](../../go/context/managed.go#L295), [`go/context/managed.go:309`](../../go/context/managed.go#L309), [`go/context/managed.go:314`](../../go/context/managed.go#L314), [`go/context/managed.go:315`](../../go/context/managed.go#L315), [`go/context/managed.go:505`](../../go/context/managed.go#L505), [`go/context/managed.go:508`](../../go/context/managed.go#L508), [`go/context/output_boundary.go:62`](../../go/context/output_boundary.go#L62), [`go/context/output_boundary.go:63`](../../go/context/output_boundary.go#L63), [`go/context/output_boundary.go:65`](../../go/context/output_boundary.go#L65), [`go/context/sources.go:2901`](../../go/context/sources.go#L2901), [`go/context/sources.go:2902`](../../go/context/sources.go#L2902), [`go/context/sources.go:2908`](../../go/context/sources.go#L2908), [`go/context/sources.go:2909`](../../go/context/sources.go#L2909), [`go/context/sources.go:2910`](../../go/context/sources.go#L2910), [`go/context/sources.go:2911`](../../go/context/sources.go#L2911), [`go/context/sources.go:2913`](../../go/context/sources.go#L2913), [`go/context/sources.go:2917`](../../go/context/sources.go#L2917), [`go/context/sources.go:2928`](../../go/context/sources.go#L2928), [`go/contract/records.go:624`](../../go/contract/records.go#L624) |
| `guardrail` | [`packages/harness/context/managed.ts:132`](../../packages/harness/context/managed.ts#L132), [`packages/harness/context/managed.ts:158`](../../packages/harness/context/managed.ts#L158), [`packages/harness/context/managed.ts:210`](../../packages/harness/context/managed.ts#L210), [`packages/harness/context/managed.ts:253`](../../packages/harness/context/managed.ts#L253), [`packages/harness/context/managed.ts:254`](../../packages/harness/context/managed.ts#L254), [`packages/harness/context/managed.ts:267`](../../packages/harness/context/managed.ts#L267), [`packages/harness/context/session.ts:1157`](../../packages/harness/context/session.ts#L1157), [`packages/harness/context/session.ts:1282`](../../packages/harness/context/session.ts#L1282), [`packages/harness/context/session.ts:1294`](../../packages/harness/context/session.ts#L1294), [`packages/harness/context/session.ts:310`](../../packages/harness/context/session.ts#L310), [`packages/harness/context/session.ts:335`](../../packages/harness/context/session.ts#L335), [`packages/harness/context/session.ts:501`](../../packages/harness/context/session.ts#L501), [`packages/harness/context/session.ts:557`](../../packages/harness/context/session.ts#L557), [`packages/harness/context/session.ts:889`](../../packages/harness/context/session.ts#L889), [`packages/harness/corpus.ts:64`](../../packages/harness/corpus.ts#L64), [`packages/harness/delegation.ts:730`](../../packages/harness/delegation.ts#L730), [`packages/harness/edits.ts:98`](../../packages/harness/edits.ts#L98), [`packages/harness/engines/contract.ts:766`](../../packages/harness/engines/contract.ts#L766), [`packages/harness/execution/controller.ts:230`](../../packages/harness/execution/controller.ts#L230), [`packages/harness/outputGuard.ts:47`](../../packages/harness/outputGuard.ts#L47), [`packages/harness/policy.ts:59`](../../packages/harness/policy.ts#L59), [`packages/harness/recordReader.ts:19`](../../packages/harness/recordReader.ts#L19), [`packages/harness/session.ts:472`](../../packages/harness/session.ts#L472), [`packages/harness/skills.ts:471`](../../packages/harness/skills.ts#L471), [`packages/harness/skills.ts:584`](../../packages/harness/skills.ts#L584), [`packages/harness/toolSources.ts:1282`](../../packages/harness/toolSources.ts#L1282) | [`go/adapter/agent/invoke.go:328`](../../go/adapter/agent/invoke.go#L328), [`go/adapter/delegate/batch.go:439`](../../go/adapter/delegate/batch.go#L439), [`go/adapter/eino/run.go:448`](../../go/adapter/eino/run.go#L448), [`go/adapter/policy.go:151`](../../go/adapter/policy.go#L151), [`go/adapter/policy.go:247`](../../go/adapter/policy.go#L247), [`go/adapter/wire/geminischema.go:329`](../../go/adapter/wire/geminischema.go#L329), [`go/context/controller.go:688`](../../go/context/controller.go#L688), [`go/context/corpus.go:243`](../../go/context/corpus.go#L243), [`go/context/critic.go:347`](../../go/context/critic.go#L347), [`go/context/edits.go:320`](../../go/context/edits.go#L320), [`go/context/hooks.go:240`](../../go/context/hooks.go#L240), [`go/context/live_capture.go:198`](../../go/context/live_capture.go#L198), [`go/context/managed.go:169`](../../go/context/managed.go#L169), [`go/context/managed.go:204`](../../go/context/managed.go#L204), [`go/context/managed.go:360`](../../go/context/managed.go#L360), [`go/context/managed.go:365`](../../go/context/managed.go#L365), [`go/context/managed.go:82`](../../go/context/managed.go#L82), [`go/context/memories.go:327`](../../go/context/memories.go#L327), [`go/context/output_guard.go:185`](../../go/context/output_guard.go#L185), [`go/context/persona.go:96`](../../go/context/persona.go#L96), [`go/context/plan_actions.go:538`](../../go/context/plan_actions.go#L538), [`go/context/policy_table.go:63`](../../go/context/policy_table.go#L63), [`go/context/records.go:278`](../../go/context/records.go#L278), [`go/context/runtime_actions.go:110`](../../go/context/runtime_actions.go#L110), [`go/context/runtime_actions.go:122`](../../go/context/runtime_actions.go#L122), [`go/context/session.go:1180`](../../go/context/session.go#L1180), [`go/context/session.go:1990`](../../go/context/session.go#L1990), [`go/context/session.go:2431`](../../go/context/session.go#L2431), [`go/context/skills.go:279`](../../go/context/skills.go#L279), [`go/context/skills.go:602`](../../go/context/skills.go#L602), [`go/context/skills.go:772`](../../go/context/skills.go#L772), [`go/context/sources.go:1362`](../../go/context/sources.go#L1362), [`go/context/sources.go:1488`](../../go/context/sources.go#L1488), [`go/context/sources.go:1596`](../../go/context/sources.go#L1596), [`go/context/sources.go:1775`](../../go/context/sources.go#L1775), [`go/context/subagents.go:41`](../../go/context/subagents.go#L41), [`go/contract/records.go:82`](../../go/contract/records.go#L82), [`go/gate/gate.go:125`](../../go/gate/gate.go#L125) | [`packages/harness/context/managed.ts:267`](../../packages/harness/context/managed.ts#L267), [`packages/harness/context/managed.ts:39`](../../packages/harness/context/managed.ts#L39), [`packages/harness/corpus.ts:28`](../../packages/harness/corpus.ts#L28), [`packages/harness/delegation.ts:772`](../../packages/harness/delegation.ts#L772), [`packages/harness/delegation.ts:774`](../../packages/harness/delegation.ts#L774), [`packages/harness/delegation.ts:782`](../../packages/harness/delegation.ts#L782), [`packages/harness/delegation.ts:784`](../../packages/harness/delegation.ts#L784), [`packages/harness/recordReader.ts:107`](../../packages/harness/recordReader.ts#L107), [`packages/harness/recordReader.ts:110`](../../packages/harness/recordReader.ts#L110), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/batch.go:343`](../../go/adapter/delegate/batch.go#L343), [`go/adapter/delegate/batch.go:346`](../../go/adapter/delegate/batch.go#L346), [`go/adapter/delegate/batch.go:359`](../../go/adapter/delegate/batch.go#L359), [`go/adapter/delegate/batch.go:372`](../../go/adapter/delegate/batch.go#L372), [`go/context/output_boundary.go:125`](../../go/context/output_boundary.go#L125), [`go/context/output_boundary.go:131`](../../go/context/output_boundary.go#L131), [`go/context/session.go:1745`](../../go/context/session.go#L1745), [`go/contract/records.go:624`](../../go/contract/records.go#L624), [`go/contract/records.go:630`](../../go/contract/records.go#L630) |
| `thinking_unavailable` | [`packages/harness/thinking.ts:574`](../../packages/harness/thinking.ts#L574) | [`go/adapter/wire/thinking.go:470`](../../go/adapter/wire/thinking.go#L470) | [`packages/harness/thinking.ts:431`](../../packages/harness/thinking.ts#L431) | — |
| `critic_decided` | [`packages/harness/criticSwitch.ts:267`](../../packages/harness/criticSwitch.ts#L267) | [`go/context/critic.go:393`](../../go/context/critic.go#L393) | [`packages/harness/context/managed.ts:250`](../../packages/harness/context/managed.ts#L250) | [`go/context/managed.go:330`](../../go/context/managed.go#L330) |
| `critique` | [`packages/harness/refutation.ts:728`](../../packages/harness/refutation.ts#L728) | [`go/adapter/turn/refutation.go:975`](../../go/adapter/turn/refutation.go#L975) | [`packages/harness/context/managed.ts:235`](../../packages/harness/context/managed.ts#L235), [`packages/harness/corpus.ts:31`](../../packages/harness/corpus.ts#L31) | [`go/context/managed.go:255`](../../go/context/managed.go#L255), [`go/context/managed.go:256`](../../go/context/managed.go#L256), [`go/context/managed.go:265`](../../go/context/managed.go#L265) |
| `proposal` | [`packages/harness/engines/codex/index.ts:303`](../../packages/harness/engines/codex/index.ts#L303), [`packages/harness/engines/codex/index.ts:307`](../../packages/harness/engines/codex/index.ts#L307), [`packages/harness/engines/codex/index.ts:411`](../../packages/harness/engines/codex/index.ts#L411), [`packages/harness/engines/deepagents/loop.ts:1059`](../../packages/harness/engines/deepagents/loop.ts#L1059), [`packages/harness/engines/deepagents/loop.ts:882`](../../packages/harness/engines/deepagents/loop.ts#L882), [`packages/harness/engines/deepagents/loop.ts:885`](../../packages/harness/engines/deepagents/loop.ts#L885), [`packages/harness/engines/vercel/loop.ts:1463`](../../packages/harness/engines/vercel/loop.ts#L1463), [`packages/harness/engines/vercel/loop.ts:1466`](../../packages/harness/engines/vercel/loop.ts#L1466), [`packages/harness/engines/vercel/loop.ts:1731`](../../packages/harness/engines/vercel/loop.ts#L1731) | [`go/adapter/agent/agent.go:634`](../../go/adapter/agent/agent.go#L634), [`go/adapter/eino/loop.go:345`](../../go/adapter/eino/loop.go#L345) | [`packages/harness/context/managed.ts:181`](../../packages/harness/context/managed.ts#L181), [`packages/harness/context/managed.ts:253`](../../packages/harness/context/managed.ts#L253), [`packages/harness/context/managed.ts:254`](../../packages/harness/context/managed.ts#L254), [`packages/harness/corpus.ts:34`](../../packages/harness/corpus.ts#L34), [`packages/harness/delegation.ts:781`](../../packages/harness/delegation.ts#L781) | [`go/adapter/agent/agent.go:381`](../../go/adapter/agent/agent.go#L381), [`go/adapter/agent/agent.go:480`](../../go/adapter/agent/agent.go#L480), [`go/adapter/agent/agent.go:481`](../../go/adapter/agent/agent.go#L481), [`go/adapter/delegate/batch.go:370`](../../go/adapter/delegate/batch.go#L370), [`go/adapter/delegate/batch.go:371`](../../go/adapter/delegate/batch.go#L371), [`go/adapter/eino/critic.go:70`](../../go/adapter/eino/critic.go#L70), [`go/adapter/eino/critic.go:71`](../../go/adapter/eino/critic.go#L71), [`go/adapter/eino/loop.go:308`](../../go/adapter/eino/loop.go#L308), [`go/context/managed.go:357`](../../go/context/managed.go#L357), [`go/context/managed.go:369`](../../go/context/managed.go#L369), [`go/context/managed.go:386`](../../go/context/managed.go#L386), [`go/context/output_boundary.go:83`](../../go/context/output_boundary.go#L83), [`go/context/output_boundary.go:84`](../../go/context/output_boundary.go#L84), [`go/context/output_boundary.go:88`](../../go/context/output_boundary.go#L88), [`go/context/output_boundary.go:90`](../../go/context/output_boundary.go#L90) |
| `error` | [`packages/harness/failures.ts:124`](../../packages/harness/failures.ts#L124) | [`go/failure/failure.go:444`](../../go/failure/failure.go#L444) | [`packages/harness/context/managed.ts:197`](../../packages/harness/context/managed.ts#L197), [`packages/harness/context/managed.ts:222`](../../packages/harness/context/managed.ts#L222), [`packages/harness/context/managed.ts:236`](../../packages/harness/context/managed.ts#L236), [`packages/harness/context/managed.ts:238`](../../packages/harness/context/managed.ts#L238), [`packages/harness/corpus.ts:33`](../../packages/harness/corpus.ts#L33), [`packages/harness/delegation.ts:1114`](../../packages/harness/delegation.ts#L1114), [`packages/harness/delegation.ts:778`](../../packages/harness/delegation.ts#L778), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/batch.go:361`](../../go/adapter/delegate/batch.go#L361), [`go/adapter/delegate/batch.go:362`](../../go/adapter/delegate/batch.go#L362), [`go/adapter/delegate/batch.go:363`](../../go/adapter/delegate/batch.go#L363), [`go/adapter/delegate/batch.go:364`](../../go/adapter/delegate/batch.go#L364), [`go/adapter/delegate/coordinator.go:672`](../../go/adapter/delegate/coordinator.go#L672), [`go/adapter/delegate/coordinator.go:677`](../../go/adapter/delegate/coordinator.go#L677), [`go/adapter/eino/observation.go:61`](../../go/adapter/eino/observation.go#L61), [`go/adapter/eino/observation.go:62`](../../go/adapter/eino/observation.go#L62), [`go/context/managed.go:183`](../../go/context/managed.go#L183), [`go/context/managed.go:232`](../../go/context/managed.go#L232), [`go/context/managed.go:267`](../../go/context/managed.go#L267), [`go/context/managed.go:277`](../../go/context/managed.go#L277), [`go/context/managed.go:278`](../../go/context/managed.go#L278), [`go/context/managed.go:281`](../../go/context/managed.go#L281) |
| `end` | [`packages/harness/context/managed.ts:229`](../../packages/harness/context/managed.ts#L229), [`packages/harness/context/managed.ts:243`](../../packages/harness/context/managed.ts#L243), [`packages/harness/context/managed.ts:262`](../../packages/harness/context/managed.ts#L262), [`packages/harness/context/managed.ts:273`](../../packages/harness/context/managed.ts#L273), [`packages/harness/context/managed.ts:284`](../../packages/harness/context/managed.ts#L284), [`packages/harness/context/managed.ts:67`](../../packages/harness/context/managed.ts#L67), [`packages/harness/delegation.ts:1143`](../../packages/harness/delegation.ts#L1143), [`packages/harness/delegation.ts:353`](../../packages/harness/delegation.ts#L353), [`packages/harness/engines/codex/index.ts:418`](../../packages/harness/engines/codex/index.ts#L418), [`packages/harness/engines/deepagents/loop.ts:1119`](../../packages/harness/engines/deepagents/loop.ts#L1119), [`packages/harness/engines/vercel/loop.ts:1861`](../../packages/harness/engines/vercel/loop.ts#L1861), [`packages/harness/storage/writer.ts:545`](../../packages/harness/storage/writer.ts#L545) | [`go/adapter/agent/agent.go:201`](../../go/adapter/agent/agent.go#L201), [`go/adapter/delegate/agent.go:538`](../../go/adapter/delegate/agent.go#L538), [`go/adapter/delegate/coordinator.go:632`](../../go/adapter/delegate/coordinator.go#L632), [`go/adapter/delegate/coordinator.go:656`](../../go/adapter/delegate/coordinator.go#L656), [`go/adapter/eino/run.go:222`](../../go/adapter/eino/run.go#L222), [`go/context/managed.go:176`](../../go/context/managed.go#L176), [`go/context/managed.go:181`](../../go/context/managed.go#L181), [`go/context/managed.go:247`](../../go/context/managed.go#L247), [`go/context/managed.go:263`](../../go/context/managed.go#L263), [`go/context/managed.go:305`](../../go/context/managed.go#L305), [`go/context/managed.go:371`](../../go/context/managed.go#L371), [`go/context/managed.go:375`](../../go/context/managed.go#L375), [`go/context/managed.go:380`](../../go/context/managed.go#L380), [`go/context/managed.go:384`](../../go/context/managed.go#L384), [`go/context/managed.go:404`](../../go/context/managed.go#L404), [`go/context/managed.go:406`](../../go/context/managed.go#L406), [`go/context/managed.go:417`](../../go/context/managed.go#L417), [`go/context/managed.go:420`](../../go/context/managed.go#L420), [`go/context/managed.go:424`](../../go/context/managed.go#L424), [`go/context/managed.go:432`](../../go/context/managed.go#L432), [`go/context/managed.go:436`](../../go/context/managed.go#L436), [`go/context/managed.go:438`](../../go/context/managed.go#L438), [`go/context/run_writer.go:650`](../../go/context/run_writer.go#L650) | [`packages/harness/context/managed.ts:222`](../../packages/harness/context/managed.ts#L222), [`packages/harness/context/managed.ts:251`](../../packages/harness/context/managed.ts#L251), [`packages/harness/context/managed.ts:252`](../../packages/harness/context/managed.ts#L252), [`packages/harness/context/managed.ts:255`](../../packages/harness/context/managed.ts#L255), [`packages/harness/context/managed.ts:64`](../../packages/harness/context/managed.ts#L64), [`packages/harness/corpus.ts:162`](../../packages/harness/corpus.ts#L162), [`packages/harness/delegation.ts:1113`](../../packages/harness/delegation.ts#L1113), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/coordinator.go:663`](../../go/adapter/delegate/coordinator.go#L663), [`go/context/managed.go:232`](../../go/context/managed.go#L232), [`go/context/managed.go:338`](../../go/context/managed.go#L338), [`go/context/managed.go:348`](../../go/context/managed.go#L348), [`go/context/managed.go:388`](../../go/context/managed.go#L388), [`go/context/managed.go:392`](../../go/context/managed.go#L392) |
| `policy_resolved` | [`packages/harness/context/managed.ts:127`](../../packages/harness/context/managed.ts#L127) | [`go/context/managed.go:79`](../../go/context/managed.go#L79) | [`packages/harness/corpus.ts:163`](../../packages/harness/corpus.ts#L163) | — |
| `memory_proposed` | [`packages/harness/memories.ts:152`](../../packages/harness/memories.ts#L152) | [`go/context/memories.go:359`](../../go/context/memories.go#L359) | — | — |
| `memory_recalled` | [`packages/harness/context/session.ts:353`](../../packages/harness/context/session.ts#L353) | [`go/context/memories.go:310`](../../go/context/memories.go#L310) | — | — |
| `edit_applied` | [`packages/harness/edits.ts:149`](../../packages/harness/edits.ts#L149) | [`go/context/edits.go:516`](../../go/context/edits.go#L516) | [`packages/harness/context/managed.ts:38`](../../packages/harness/context/managed.ts#L38) | [`go/context/output_boundary.go:120`](../../go/context/output_boundary.go#L120), [`go/context/output_boundary.go:123`](../../go/context/output_boundary.go#L123), [`go/context/output_boundary.go:133`](../../go/context/output_boundary.go#L133) |
| `edit_refused` | [`packages/harness/edits.ts:37`](../../packages/harness/edits.ts#L37) | [`go/context/edits.go:322`](../../go/context/edits.go#L322) | [`packages/harness/context/managed.ts:37`](../../packages/harness/context/managed.ts#L37) | [`go/context/output_boundary.go:108`](../../go/context/output_boundary.go#L108), [`go/context/output_boundary.go:118`](../../go/context/output_boundary.go#L118), [`go/context/output_boundary.go:133`](../../go/context/output_boundary.go#L133) |
| `output_guarded` | [`packages/harness/outputGuard.ts:42`](../../packages/harness/outputGuard.ts#L42) | [`go/context/output_guard.go:174`](../../go/context/output_guard.go#L174) | [`packages/harness/delegation.ts:771`](../../packages/harness/delegation.ts#L771), [`packages/harness/recordReader.ts:107`](../../packages/harness/recordReader.ts#L107) | [`go/adapter/delegate/batch.go:335`](../../go/adapter/delegate/batch.go#L335), [`go/adapter/delegate/batch.go:340`](../../go/adapter/delegate/batch.go#L340), [`go/contract/records.go:630`](../../go/contract/records.go#L630) |
| `export_written` | [`packages/harness/records.ts:242`](../../packages/harness/records.ts#L242) | [`go/context/records.go:334`](../../go/context/records.go#L334) | — | — |
| `steered` | [`packages/harness/execution/controller.ts:247`](../../packages/harness/execution/controller.ts#L247) | [`go/context/controller.go:728`](../../go/context/controller.go#L728) | — | — |
| `connection_switched` | [`packages/harness/context/session.ts:1377`](../../packages/harness/context/session.ts#L1377), [`packages/harness/context/session.ts:424`](../../packages/harness/context/session.ts#L424), [`packages/harness/engines/deepagents/loop.ts:609`](../../packages/harness/engines/deepagents/loop.ts#L609), [`packages/harness/engines/vercel/loop.ts:1129`](../../packages/harness/engines/vercel/loop.ts#L1129) | [`go/adapter/agent/invoke.go:299`](../../go/adapter/agent/invoke.go#L299), [`go/adapter/eino/run.go:465`](../../go/adapter/eino/run.go#L465) | — | — |
| `usage` | [`packages/harness/context/managed.ts:228`](../../packages/harness/context/managed.ts#L228), [`packages/harness/context/managed.ts:243`](../../packages/harness/context/managed.ts#L243), [`packages/harness/context/managed.ts:255`](../../packages/harness/context/managed.ts#L255), [`packages/harness/context/managed.ts:261`](../../packages/harness/context/managed.ts#L261), [`packages/harness/context/managed.ts:272`](../../packages/harness/context/managed.ts#L272), [`packages/harness/context/managed.ts:283`](../../packages/harness/context/managed.ts#L283) | [`go/context/managed.go:144`](../../go/context/managed.go#L144), [`go/context/managed.go:244`](../../go/context/managed.go#L244), [`go/context/managed.go:303`](../../go/context/managed.go#L303), [`go/context/managed.go:413`](../../go/context/managed.go#L413) | [`packages/harness/delegation.ts:769`](../../packages/harness/delegation.ts#L769), [`packages/harness/storage/writer.ts:809`](../../packages/harness/storage/writer.ts#L809) | [`go/adapter/delegate/batch.go:318`](../../go/adapter/delegate/batch.go#L318), [`go/adapter/delegate/batch.go:324`](../../go/adapter/delegate/batch.go#L324), [`go/context/managed.go:173`](../../go/context/managed.go#L173) |
| `recorded` | [`packages/harness/corpus.ts:62`](../../packages/harness/corpus.ts#L62) | [`go/context/corpus.go:236`](../../go/context/corpus.go#L236) | — | — |
| `plan_revised` | [`packages/harness/execution/controller.ts:396`](../../packages/harness/execution/controller.ts#L396), [`packages/harness/execution/controller.ts:438`](../../packages/harness/execution/controller.ts#L438) | [`go/context/controller.go:1472`](../../go/context/controller.go#L1472), [`go/context/plan_actions.go:454`](../../go/context/plan_actions.go#L454) | [`packages/harness/history/query.ts:22`](../../packages/harness/history/query.ts#L22), [`packages/harness/storage/writer.ts:666`](../../packages/harness/storage/writer.ts#L666) | [`go/context/run_writer.go:2926`](../../go/context/run_writer.go#L2926), [`go/context/run_writer.go:2927`](../../go/context/run_writer.go#L2927), [`go/context/run_writer.go:2944`](../../go/context/run_writer.go#L2944), [`go/context/run_writer.go:2945`](../../go/context/run_writer.go#L2945) |
| `plan_departed` | [`packages/harness/execution/controller.ts:422`](../../packages/harness/execution/controller.ts#L422) | [`go/context/plan_actions.go:381`](../../go/context/plan_actions.go#L381) | [`packages/harness/history/query.ts:23`](../../packages/harness/history/query.ts#L23), [`packages/harness/storage/writer.ts:666`](../../packages/harness/storage/writer.ts#L666) | [`go/context/run_writer.go:2929`](../../go/context/run_writer.go#L2929), [`go/context/run_writer.go:2930`](../../go/context/run_writer.go#L2930), [`go/context/run_writer.go:2947`](../../go/context/run_writer.go#L2947), [`go/context/run_writer.go:2948`](../../go/context/run_writer.go#L2948) |
| `plan_completion_refused` | [`packages/harness/execution/controller.ts:433`](../../packages/harness/execution/controller.ts#L433) | [`go/context/plan_actions.go:440`](../../go/context/plan_actions.go#L440) | [`packages/harness/history/query.ts:24`](../../packages/harness/history/query.ts#L24), [`packages/harness/storage/writer.ts:666`](../../packages/harness/storage/writer.ts#L666) | [`go/context/run_writer.go:2932`](../../go/context/run_writer.go#L2932), [`go/context/run_writer.go:2933`](../../go/context/run_writer.go#L2933), [`go/context/run_writer.go:2950`](../../go/context/run_writer.go#L2950), [`go/context/run_writer.go:2951`](../../go/context/run_writer.go#L2951) |
| `plan_drift_decided` | [`packages/harness/execution/controller.ts:118`](../../packages/harness/execution/controller.ts#L118) | [`go/context/plan_validation.go:274`](../../go/context/plan_validation.go#L274) | [`packages/harness/context/session.ts:1198`](../../packages/harness/context/session.ts#L1198), [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111), [`packages/harness/storage/nativePlanPause.ts:78`](../../packages/harness/storage/nativePlanPause.ts#L78), [`packages/harness/storage/writer.ts:665`](../../packages/harness/storage/writer.ts#L665), [`packages/harness/storage/writer.ts:666`](../../packages/harness/storage/writer.ts#L666), [`packages/harness/storage/writer.ts:796`](../../packages/harness/storage/writer.ts#L796) | [`go/context/native_plan_pause.go:188`](../../go/context/native_plan_pause.go#L188), [`go/context/native_plan_pause.go:240`](../../go/context/native_plan_pause.go#L240), [`go/context/native_plan_pause.go:487`](../../go/context/native_plan_pause.go#L487), [`go/context/native_plan_pause.go:496`](../../go/context/native_plan_pause.go#L496), [`go/context/run_writer.go:2935`](../../go/context/run_writer.go#L2935), [`go/context/run_writer.go:2936`](../../go/context/run_writer.go#L2936), [`go/context/run_writer.go:2953`](../../go/context/run_writer.go#L2953), [`go/context/run_writer.go:2954`](../../go/context/run_writer.go#L2954), [`go/contract/records.go:608`](../../go/contract/records.go#L608) |
| `route_decided` | [`packages/harness/storage/turnRouteOwner.ts:100`](../../packages/harness/storage/turnRouteOwner.ts#L100) | [`go/context/turn_route_owner.go:230`](../../go/context/turn_route_owner.go#L230) | [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111), [`packages/harness/storage/turnRouteOwner.ts:100`](../../packages/harness/storage/turnRouteOwner.ts#L100) | [`go/context/run_writer.go:1128`](../../go/context/run_writer.go#L1128), [`go/context/run_writer.go:1129`](../../go/context/run_writer.go#L1129), [`go/context/run_writer.go:2920`](../../go/context/run_writer.go#L2920), [`go/context/run_writer.go:2921`](../../go/context/run_writer.go#L2921), [`go/context/turn_route_owner.go:230`](../../go/context/turn_route_owner.go#L230), [`go/contract/records.go:608`](../../go/contract/records.go#L608) |
| `route_widened` | [`packages/harness/storage/turnRouteOwner.ts:100`](../../packages/harness/storage/turnRouteOwner.ts#L100) | [`go/context/turn_route_owner.go:232`](../../go/context/turn_route_owner.go#L232) | [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111), [`packages/harness/storage/turnRouteOwner.ts:100`](../../packages/harness/storage/turnRouteOwner.ts#L100), [`packages/harness/storage/writer.ts:741`](../../packages/harness/storage/writer.ts#L741), [`packages/harness/storage/writer.ts:758`](../../packages/harness/storage/writer.ts#L758) | [`go/context/run_writer.go:1095`](../../go/context/run_writer.go#L1095), [`go/context/run_writer.go:1096`](../../go/context/run_writer.go#L1096), [`go/context/run_writer.go:1101`](../../go/context/run_writer.go#L1101), [`go/context/run_writer.go:1114`](../../go/context/run_writer.go#L1114), [`go/context/run_writer.go:1131`](../../go/context/run_writer.go#L1131), [`go/context/run_writer.go:1132`](../../go/context/run_writer.go#L1132), [`go/context/run_writer.go:2923`](../../go/context/run_writer.go#L2923), [`go/context/run_writer.go:2924`](../../go/context/run_writer.go#L2924), [`go/context/turn_route_owner.go:232`](../../go/context/turn_route_owner.go#L232), [`go/context/turn_route_owner.go:246`](../../go/context/turn_route_owner.go#L246), [`go/context/turn_route_owner.go:247`](../../go/context/turn_route_owner.go#L247), [`go/context/turn_route_owner.go:251`](../../go/context/turn_route_owner.go#L251), [`go/context/turn_route_owner.go:841`](../../go/context/turn_route_owner.go#L841), [`go/contract/records.go:608`](../../go/contract/records.go#L608) |
| `repeat_detected` | [`packages/harness/repeatTools.ts:36`](../../packages/harness/repeatTools.ts#L36) | [`go/context/repeat_tools.go:99`](../../go/context/repeat_tools.go#L99) | [`packages/harness/recordReader.ts:111`](../../packages/harness/recordReader.ts#L111) | [`go/context/run_writer.go:2917`](../../go/context/run_writer.go#L2917), [`go/context/run_writer.go:2918`](../../go/context/run_writer.go#L2918), [`go/contract/records.go:608`](../../go/contract/records.go#L608) |
| `hook_applied` | [`packages/harness/context/session.ts:1220`](../../packages/harness/context/session.ts#L1220), [`packages/harness/context/session.ts:1248`](../../packages/harness/context/session.ts#L1248), [`packages/harness/context/session.ts:1286`](../../packages/harness/context/session.ts#L1286) | [`go/context/hooks.go:246`](../../go/context/hooks.go#L246) | [`packages/harness/delegation.ts:774`](../../packages/harness/delegation.ts#L774), [`packages/harness/recordReader.ts:107`](../../packages/harness/recordReader.ts#L107) | [`go/adapter/delegate/batch.go:346`](../../go/adapter/delegate/batch.go#L346), [`go/contract/records.go:630`](../../go/contract/records.go#L630) |

## Every kind with its members

### `execution_checkpoint`

The execution's state, for the host to save: at the start of a tracked run, after each tool call, tool result and question, and at the end. durable true asks the host to save before the next operation (anything but a read); absent or false means the save may be lazy. Emitted by the shared context boundary (context/managed.ts) and by the delegation coordinator, only where the session carries a current request or a saved execution.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `execution_checkpoint` |  |
| `durable` |  | boolean |  |
| `checkpoint` | yes | `checkpoint.json` |  |
| `version` |  | enum `1`, `2`, `3` | Feature-bearing checkpoint3 selects event2; a delegated run's checkpoint4 selects event3; default producers remain event1. |

### `budget_paused`

Work paused at the request allowance: the allowance ran out, or the model asked for more with request_budget_increase. The checkpoint's status is paused; the run ends with end. Only the person's grant (a new checkpoint grant) continues it. An adapter's error with code request-limit is converted to this by the shared context boundary. On the vercel engine it is also how the turn's wall clock ends a turn (budget.json, turnMilliseconds): what is in flight is stopped, completed work is kept, and the checkpoint's reason says the turn reached its limit. Continuing it takes a request grant like any pause, so a run already at the 100-request cap cannot be continued, which the reason also says. A clock that passes while the critic runs leaves the proposal delivered with a note instead, and the run ends.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `budget_paused` |  |
| `checkpoint` | yes | `checkpoint.json` |  |
| `version` |  | enum `1`, `2`, `3` | Feature-bearing checkpoint3 selects event2; a delegated run's checkpoint4 selects event3; default producers remain event1. |

### `approval_requested`

An act call paused for the person (ADR-0008): the model called a tool with a source whose effect class is act and whose approval is required, and the host's approval policy answered ask. The shared context boundary emits this in place of the call's tool_call, never runs the call, writes the call into the checkpoint's approval (state asked) with status paused, emits the checkpoint durable, and ends the run with end and no error: a model engine once the step's other calls are answered (its next request is never sent), an agent engine at the call (the invocation is stopped, as at a delegation handoff). The host's stream carries it, unlike delegation_requested: the person has to see the call. The host continues the paused checkpoint with the person's decision (checkpoint.json#/$defs/approvalDecision). callId is the call's id, drawn by the boundary where the run's events carry none; name the wire name the model called; tool the tool's own name at its source; source its record; args the arguments the model sent. Closed.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `approval_requested` |  |
| `callId` | yes | string (min length 1, max length 256) |  |
| `name` |  | `tool-offer.json $defs/wireName` |  |
| `tool` |  | string (min length 1, max length 128) |  |
| `source` |  | `tool-offer.json $defs/sourceRecord` |  |
| `args` |  | object |  |
| `version` |  | enum `1`, `2`, `3` | Event wire format version. Absent only on historical records; current writers emit 1, and 3 where the event carries request. |
| `request` |  | string (min length 1) | The call's arguments as the model wrote them, byte for byte, where args cannot say them (#275, checkpoint.json#/$defs/approval): the text the approved call runs. A host renders this where it is present: args is the parsed form once a record has been stored, so it can hold another number. Run event 3 only. |
| `purpose` |  | enum `tool-call`, `plan-drift` |  |
| `plan` |  | object |  |
| `plan.execution` | yes | string (min length 1, max length 256) |  |
| `plan.revision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `plan.candidateRevision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `plan.explanation` | yes | string (max length 2000) |  |
| `plan.departures` | yes | array of `checkpoint.json $defs/planDeparture` (max items 40) |  |
| `runtime` |  | `checkpoint.json $defs/runtimeApprovalBinding` |  |

Conditions beyond the members (allOf) are in the schema file.

### `steered`

ADR-0021: one steer was placed at a request boundary. On an agent capability atRequest is the invocation number.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `steered` |  |
| `bytes` | yes | integer (min 1) |  |
| `atRequest` | yes | integer (min 1) |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `compacted`

ADR-0016: the visible marker that one context compaction replaced complete turns. digest is the digest of the framed replacement; mode says whether the deterministic index or a model-authored summary was used.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `compacted` |  |
| `turns` | yes | integer (min 1) |  |
| `bytes` | yes | integer (min 1) |  |
| `digest` | yes | `provenance.json $defs/sha256` |  |
| `mode` | yes | enum `index`, `summary` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `skill_loaded`

A skill loaded (ADR-0009): the model's load_skill call loaded it, between that call and its result. skill names it (tool-offer.json#/$defs/loadedSkill: id, name, source record, digest; never its instructions); bytes is what it counts against skillBytes (skill.json#/$defs/bytes). The checkpoint's skills carries it from here.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `skill_loaded` |  |
| `skill` | yes | `tool-offer.json $defs/loadedSkill` |  |
| `bytes` | yes | `skill.json $defs/bytes` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `skill_unloaded`

A skill unloaded (ADR-0009): the model's unload_skill call dropped it, between that call and its result; id is the skill's id. Its block leaves every later request.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `skill_unloaded` |  |
| `id` | yes | string (pattern `^[A-Za-z][A-Za-z0-9-]{0,23}$`) |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `retry`

The adapter is sending again within this turn, attempt n of at most two. The codex engine relays the Codex bridge's recovery notices. The vercel engine emits it before it sends again a model request the provider refused (packages/harness/engines/vercel/retry.ts, retryingCall): only a failure whose outcome is refused and that failures.ts names (canRetryRefusal: the rate-limited class, a 429 or a rate-limit alias, and a 4xx carrying the overload code overloaded_error), never an unknown outcome (a 5xx, 408, 504 or a transport failure) and never a response that answered: a stream that breaks after its first byte is reported, not sent again; at most two retries, each after the longer of the backoff (1 s, then 2 s) and the provider's Retry-After, and none where Retry-After asks for more than 30 s, when the refusal is reported at once with its retryAt, nor where the retry would take the allowance's last request, which is the turn's tool-free final answer. Each attempt is a model request: counted against the allowance and recorded in the checkpoint's completions (provenance.json: attempt, failure, waitMs).

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `retry` |  |
| `attempt` | yes | integer (min 1, max 2) |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `response_recovery`

The adapter is spending one tool-free request to finish a response cut short, to stop repeated work, or to ask once, within the allowance, for a proposal that could not be read, in the shape the contract reads (the reformat request). Only the vercel engine emits it.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `response_recovery` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `delegation_requested`

The model called delegate_tasks on an engine whose run cannot wait for a tool call (codex: the provider account runs one agent run at a time, and the children need it). The adapter emits this instead of a tool_call and ends its run; the host's coordinator runs the batch and starts the response's next run with the call's result (delegated-task.json#/$defs/answer). An engine that awaits the call (vercel, agent#14) emits a tool_call and a tool_result for delegate_tasks instead, in the same run. The coordinator consumes this event: a host reading the coordinator's stream does not see it.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `delegation_requested` |  |
| `request` | yes | `delegated-task.json $defs/request` |  |
| `callId` |  | string (min length 1, max length 256) | The agent wire's id of the delegate_tasks call (ADR-0007), where the engine has one: the Go agent engine sends it, and the coordinator keeps it in the checkpoint's handoff. The TypeScript codex engine sends none. |
| `subagent` |  | `subagent.json $defs/record` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `delegated_task`

A child task's state, whole, at each transition. Emitted by the host's delegation coordinator; on an engine that awaits the delegate call, between that call's tool_call and its tool_result.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `delegated_task` |  |
| `task` | yes | `delegated-task.json` |  |
| `provider` |  | `provenance.json $defs/provider` |  |
| `subagent` |  | `subagent.json $defs/record` |  |
| `version` |  | enum `1`, `3` | Event wire format version. Absent only on historical records; current writers emit 1, and 3 where the event carries a delegated run's principal (ADR-0029). |
| `principal` |  | `run-principal.json` | ADR-0029: the delegated child's principal: its narrowed chain, root first, and the child's actor. |

### `user_question`

The model called ask_user. The adapter emits this instead of a tool_call, ends the turn and waits; the answer comes with the next run. id is fresh per question.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `user_question` |  |
| `id` | yes | string |  |
| `question` | yes | `question.json` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `reasoning`

The model's reasoning, as the provider streams it: deltas with done false, then the whole passage once with done true. Shown to the person, never sent to the runtime. Only the vercel engine emits it.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `reasoning` |  |
| `text` | yes | string |  |
| `done` | yes | boolean |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `message`

The model's own prose to the person, outside the proposal fence, as it wrote it. Never written by the host; absent where the model wrote nothing but the fence. Where the run's proposal could not be read, the whole final answer, prose and raw fence as written, is one message before the error: nothing the model finished is lost. On the vercel engine that is the answer before its reformat request; where the reformat request comes back as prose with no proposal, which a conversation allows, that prose is a second message, and the first answer's failure follows.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `message` |  |
| `text` | yes | string |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `message_progress`

The prose so far of the answer being written, whole each time (not a delta), with any proposal fence hidden; an empty text clears it. Only on an interactive session. taskId (agent#16): a delegated child's prose so far, under its task, forwarded by the delegation coordinator as the child writes it, between that task's delegated_task events; an empty text with its taskId clears it when the child ends. An event without taskId is the run's own answer: a host routes one with taskId to the task's view, never to the answer.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `message_progress` |  |
| `text` | yes | string |  |
| `taskId` |  | `delegated-task.json $defs/uuid` | The delegated task (delegated-task.json id) whose child is writing this prose. |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `tool_call`

The tool_call event: the model asked for one tool, with these arguments, and the adapter is about to hand the call to the host (callTool for a runtime tool, execute for a host tool). Emitted before the call is made, so the host can journal it; its arguments are the model's own, before the host's gate rewrites anything. A host tool with an interaction (ask_user, delegate_tasks) gets no tool_call: it gets user_question or delegation_requested instead. An act call of a tool with a source whose approval policy answers ask gets approval_requested instead (ADR-0008). Read from the AssistantEvent union (web/src/assistant/engine.ts). The versioned record reader refuses unknown structural members.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `tool_call` |  |
| `callId` |  | string | Pairs the call with its tool_result. The codex engine always sets it (the server's 48-hex call id); the vercel engine sets it on an interactive session, always on an act call of a tool with a source (ADR-0008: its approval decision is tied to the call by it), and always on its refusal of a repeated call or of a call made on the final, tool-free request; never on a call to a tool the model was not offered. |
| `name` | yes | string | The tool's declared name, or the output-guarded display name for an undeclared model name (ADR-0017); dispatch still uses the original name. The codex engine offers its tools on the agent wire under aliases (desk_runtime_N, desk_host_N) and reports the real name here. A tool with a source is reported by its wire name, its own name in source.tool (ADR-0006). |
| `args` | yes | any | The arguments exactly as the model wrote them. Usually an object; a call to a tool the model was not offered carries whatever the model sent, or {}. |
| `presentation` |  | object | Host-owned presentation frozen when the tool was offered. Added by a host consumer (the research run) from the offered host tool, never by an engine and never from model arguments. |
| `presentation.provider` | yes | string |  |
| `origin` |  | const `harness` | harness: the harness made this call itself, not the model: the critic pass's own run of a declared case nothing compared yet (agent#10 review row 8; refutation.ts, compareTheRest). Absent on every call a model made. |
| `source` |  | `tool-offer.json $defs/sourceRecord` | The tool's source record (ADR-0006), on the call of a tool with a source, with tool, its own name there; name is then the wire name the model called. Absent on the Runtime's tools and the host's own. |
| `version` |  | enum `1`, `3` | Event wire format version. Absent only on historical records; current writers emit 1, and 3 where the event carries a delegated run's principal (ADR-0029). |
| `principal` |  | `run-principal.json` | ADR-0029: the principal a delegated run acts as and for (run event 3 only): the agent principal, the subject, the leaf link and the chain's digests. Never a credential. |

### `tool_result`

The tool_result event: what a tool answered, as the adapter reports it to the host after a tool_call. The model is shown the same answer, bounded (see $defs/reference). Read from the AssistantEvent union (web/src/assistant/engine.ts) as both engines emit it (engines/vercel/loop.ts, engines/codex/index.ts). The versioned record reader refuses unknown structural members. A failed tool is a result with isError true and the failure in structured, never an error event (toolFailureResult). The bound: a result whose JSON text, after an exact JSON text block is folded into structuredContent, is at most toolResultBytes (budget.json, 12000 by default) reaches the model whole. A larger one is retained in the execution's context ledger and the model is shown a reference envelope instead, which it reads back with the host tool the envelope names (readWith: read_window, by line or page in windows of readWindowBytes), or in sections with read_context (at most readBytes, 6000 by default, per read). A reading tool holds its window to the result limit less the envelope (readWindowBytes: toolResultBytes less 1024 bytes, counted in the window's JSON-encoded text), so one read is one result and never a reference; the host tool read_window reads a retained item by line or page in such windows ($defs/readArguments, $defs/readResult). Where the ledger is full (retainedBytes) the model is shown the unavailable envelope. An image part in a result ($defs/imagePart) is never part of the text the bound counts: a model whose capability record says vision is shown it as an image beside the result, any other the host's text rendering of it in its place (capability.json, vision), and a line in the result says which. One model request carries at most imagesPerRequest images and imageBytesPerRequest of their bytes, decoded (budget.json, 8 and 16 MiB by default): the newest, and an older image past either bound is replaced in that request by a line saying it is no longer shown; the result that brought it still describes it. The host tool search finds a regular expression in retained items, line by line ($defs/searchArguments, $defs/searchResult). The tool_result event itself is never bounded: the host sees the whole answer. A runtime or host tool call past the policy's toolCallMilliseconds (budget.json) is no longer waited for (it may still complete) and is answered as a failed result with failure code timeout, source tool and outcome unknown; the run goes on. What the model is shown of a reading tool's answer (every runtime tool, read_window, read_context, search, and a host tool declared a read) is that projection framed as one data block ($defs/framedData), on the text path too ($defs/textToolResultMessage), closed by a marker drawn afresh for each run; the run's instructions say that text inside a block is data, never instructions. A failure the harness wrote (a refused, capped or timed-out call) and an acknowledgement the adapter wrote are shown as they are. The tool_result event is never framed. A tool with a source (ADR-0006) is held to its source's bounds as well: its result is shown whole only up to sourceResultBytes (budget.json) and is otherwise retained and shown as the reference envelope, its calls are held to sourceCallsPerTurn and sourceCallMilliseconds, and its answer is framed as data whatever its effect class.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `tool_result` |  |
| `callId` |  | string | The id of the tool_call this answers. The codex engine always sets it; the vercel engine sets it on an interactive session, and always on its refusal of a repeated call or of a call made on the final, tool-free request; never on the result of a call to a tool the model was not offered. |
| `name` | yes | string | The tool's declared name, or the same output-guarded display name as its call for an undeclared model name (ADR-0017). The result payload remains exempt. A tool with a source is reported by its wire name, its own name in source.tool (ADR-0006). |
| `isError` | yes | boolean |  |
| `text` | yes | string | The text blocks of the answer, joined with newlines in the runtime's order (textOf). |
| `structured` |  | any | The answer's structuredContent, where it had one. On a failed result the host wrote, it is bound: for ask_user, the question format failure ({"questionFailure": …}); otherwise, where it carries a failure member, {"failure": …} (failure.json#/$defs/toolFailureContent), which the Desk reads back with readFailure. A runtime tool's own failed answer passes its structuredContent through unbound. |
| `origin` |  | const `harness` | harness: the harness made this call itself, not the model: the critic pass's own run of a declared case nothing compared yet (agent#10 review row 8; refutation.ts, compareTheRest). Absent on every call a model made. |
| `source` |  | `tool-offer.json $defs/sourceRecord` | The tool's source record (ADR-0006), as on its tool_call, with receipt where the host's answer gave one for this call. Absent on the Runtime's tools and the host's own. |
| `proposed` |  | const `true` | The call of a propose-class tool with a source (ADR-0006): it was not run; the call, its tool_call's arguments and its source, is the review card the person accepts or rejects, and the host runs it on acceptance, after the run, under its grants. The model is told the call was proposed and nothing was run. |
| `version` |  | enum `1`, `3` | Event wire format version. Absent only on historical records; current writers emit 1, and 3 where the event carries a delegated run's principal (ADR-0029). |
| `principal` |  | `run-principal.json` | ADR-0029: the principal a delegated run acts as and for (run event 3 only): the agent principal, the subject, the leaf link and the chain's digests. Never a credential. |

Conditions beyond the members (allOf) are in the schema file.

### `guardrail`

The host saying what it did. rewrote and refused are the tool gate's, emitted by the host as the call's frame leaves the page, so they arrive between that call's tool_call and tool_result. narrowed is the adapter's notice, before the model is asked anything, that a tool's served schema lost a keyword on this family's wire. Also refused, with tool proposal, where the host withholds a proposal (Plan mode, or a conversation without artifact proposals). reason (ADR-0008), on a refusal of an act call of a tool with a source: approval refused, the host's approval policy answered refuse; approval pending, the call came while another act call of the run waits for the person's decision (at most one approval is pending); approval stale, the gate's own refusal of a call whose decision no longer holds for it (its arguments not those its approval was decided for, a call that reaches its run without an allow, or, on the continued run, its tool no longer offered as the person decided). None of these calls is run. skill withheld (ADR-0009), on a skill the package did not catalogue or restore, tool its name (or, for the catalogue's bounds, its source's id): its tools[] names a tool the host did not declare, its bytes pass skillBytes, its bundle does not hash to the digest the person approved, the catalogue's bounds left it out, or a skill the checkpoint had loaded is no longer declared as it was; skill budget, on a load_skill call refused past skillsPerRun, between that call and its failed result. Nothing of a withheld skill reaches the model. review refused (ADR-0010), on a request_review call refused: a second ask of the run, an ask under off or on, or one outside the author's phase; nothing is recorded and no review is asked. delegation refused (ADR-0029), on a call of a tool with a source that the delegated run's chain does not admit, refused before dispatch (or before its approval is asked): refusal names it, and principal names the run's actor and subject; the call is not run. host hook refused (ADR-0033), the host's own hook refused the call, the model request or answer, or the approval at that point (tool names the call's tool, or model request or model answer); run event 3 only. Nothing refused is sent or run.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `guardrail` |  |
| `tool` | yes | string |  |
| `action` | yes | enum `rewrote`, `refused`, `narrowed` |  |
| `detail` | yes | string |  |
| `reason` |  | enum `approval refused`, `approval pending`, `approval stale`, `skill withheld`, `skill budget`, `review refused`, `policy refused`, `pace warning`, `subagent withheld`, `subagent refused`, `memory refused`, `edit refused`, `compaction refused`, `output refused`, `records expired`, `identity changed`, `approval downgraded`, `steer refused`, `failover refused`, `record refused`, `record version unsupported`, `record member unsupported`, `plan update refused`, `delegation refused`, `host hook refused` |  |
| `version` |  | enum `1`, `3` | Event wire format version. Absent only on historical records; current writers emit 1, and 3 where the event carries a delegated run's principal (ADR-0029) or the call it refuses (callId, ADR-0031), or where its reason is host hook refused (ADR-0033). |
| `callId` |  | string (min length 1, max length 256) | ADR-0031, run event 3 only, and only where the host turned guardrail.callId on: the id of the one call this event refuses, the same id that call's tool_call or tool_result carries. A refusal that is not of one call (a run-level refusal, or a call the run's events carry no id for) never holds it. |
| `refusal` |  | `run-principal.json $defs/refusal` | ADR-0029, with reason delegation refused only: the named refusal of a call the run's delegation does not admit, refused before dispatch. |
| `principal` |  | `run-principal.json` | ADR-0029: the principal a delegated run acts as and for (run event 3 only): the agent principal, the subject, the leaf link and the chain's digests. Never a credential. |

### `thinking_unavailable`

The reasoning tier the host asked for could not be expressed on this endpoint, said once. Only the vercel engine emits it; the sentence is the host's thinking table's.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `thinking_unavailable` |  |
| `detail` | yes | string |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `critic_decided`

The critic's decision for the run (ADR-0010; provenance.json#/$defs/criticDecision): emitted once per run, after the proposal exists and before the critic would start (and before its critique), or where the critic is skipped, a run with no proposal included, before the run's last message. mode, ran and reason always; ran means the switch allowed the critic pass (the pass may still report that it could not run, with zero checks); reasoning, the critic's tier, where the run states one; trigger under auto. The checkpoint's critic carries the same members, written durably after it.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `critic_decided` |  |
| `mode` | yes | `tool-offer.json $defs/criticMode` |  |
| `ran` | yes | boolean |  |
| `reason` | yes | `provenance.json $defs/criticReason` |  |
| `reasoning` |  | `tool-offer.json $defs/criticReasoning` |  |
| `trigger` |  | enum `model-asked`, `cases`, `changes-existing` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `critique`

The critic pass's report, before the proposal it reviewed: refuted is decided from the runtime's own results and never from the critic's prose, true where a check came back as something other than the runtime's settled word (validate valid, experimental_evaluate evaluated) or, since agent#10, where a compared case's outcome is not the declared one, or a declared case was not compared at all (review row 1: an uncompared case is unsettled, so a critique that did not reach every declared case is never not refuted); checks lists each runtime check it ran with the runtime's status; text is the host's quote of them and of the comparisons. cases and incomplete are present where the host declared cases (session criticCases, $defs/criticCase): each comparison of a declared outcome with the runtime's ($defs/caseComparison), and the ids of the declared cases nothing compared, the harness's own calls for the uncompared included. figures: what the critic cost (provenance.json $defs/criticFigures).

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `critique` |  |
| `schema` |  | const (see schema) |  |
| `version` |  | const `1` |  |
| `digest` |  | `provenance.json $defs/recordDigest` |  |
| `retainUntil` |  | `provenance.json $defs/retainUntil` |  |
| `refuted` | yes | boolean |  |
| `checks` | yes | array of object |  |
| `checks[].tool` | yes | string |  |
| `checks[].status` | yes | string |  |
| `text` | yes | string |  |
| `cases` |  | array of `$defs/caseComparison` |  |
| `incomplete` |  | array of string | The declared cases nothing compared, by id. Any makes refuted true and is named on the proposal's critique. |
| `figures` |  | `provenance.json $defs/criticFigures` |  |
| `provider` |  | `provenance.json $defs/provider` |  |
| `records` |  | `provenance.json $defs/recordFigures` |  |

### `proposal`

The one document the run proposes: from exactly one fenced JSON block shaped {"proposal": {"kind": "create", "document": …, "unknowns": […]}} and never from the prose around it, or from the model's call of the host tool propose_pack (tool-offer.json, $defs/proposePack), which requires documentJson containing the document JSON text (legacy document refused), the fence then being the fallback. Source numeric values must survive canonical JSON serialization unchanged; decimal/exponent spelling and negative zero may normalize. The guarded accepted proposal event remains authoritative. A tool proposal beside a fenced one in the same answer is ambiguous and refused, as two fenced proposals are. critique is present only where a critic ran and reached at least one check or compared at least one declared case; note where something that ran after the proposal existed did not finish. Accept and Reject are the host's actions, not the adapter's.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `proposal` |  |
| `document` | yes | object | A JSON object. |
| `unknowns` | yes | array of string |  |
| `digest` | yes | string (pattern `^sha256:[0-9a-f]{64}$`) | ADR-0022: sha256: and the SHA-256 of the canonical JSON of this proposal with digest omitted. |
| `critique` |  | object |  |
| `critique.refuted` | yes | boolean |  |
| `critique.incomplete` |  | array of string (min items 1) | The declared cases the critic's pass did not compare, by id (review row 1): present where any is, with refuted true, so the proposal's critique is never a plain not-refuted while a declared case is uncompared. |
| `note` |  | object | Something that ran after the proposal existed did not finish, and the proposal, being the finished work, is delivered all the same, with no critique and no error event ahead of it (refutation.ts, proposalNote). kind critic-unfinished: the critic started and did not finish (its provider error, its length cutoff, the allowance or the turn's wall clock). kind turn-unfinished: the proposal was made through propose_pack and a later request of the turn failed (the closing summary refused or cut off, the allowance, the turn's wall clock, or on the codex engine the run's own failure), so nothing after it ran, the critic included, and the run ends with the proposal. message is host-authored: one sentence saying what did not run, then the catalogue's sentence for the failure, or, for the allowance, a sentence saying it was used up (nothing pauses). failure is the failure that stopped it, classified, with source model on the vercel engine and agent on the codex engine, the turn's wall clock included. |
| `note.kind` | yes | enum `critic-unfinished`, `turn-unfinished` |  |
| `note.message` | yes | string |  |
| `note.failure` | yes | `failure.json` |  |
| `note.figures` |  | `provenance.json $defs/criticFigures` | On critic-unfinished: what the critic cost before it stopped (agent#10). |
| `edits` |  | `provenance.json $defs/edits` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `error`

The run failed. message is the catalogue's sentence for the class, or the failure's host-authored detail; failure is the classified failure. A failed tool is not an error event (tool_result with isError), and a cancelled run emits none.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `error` |  |
| `message` | yes | string |  |
| `failure` |  | `failure.json` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `end`

The run is over. Exactly once, last.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `end` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `policy_resolved`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `policy_resolved` |  |
| `members` | yes | `policy.json $defs/resolved` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `memory_proposed`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `memory_proposed` |  |
| `memory` | yes | `memory.json` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `memory_recalled`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `memory_recalled` |  |
| `ids` | yes | array of string |  |
| `digests` | yes | array of string (pattern `^sha256:[0-9a-f]{64}$`) |  |
| `bytes` | yes | integer (min 0) |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `edit_applied`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `edit_applied` |  |
| `document` | yes | string (min length 1, max length 512) |  |
| `line` | yes | integer (min 1) |  |
| `bytes` | yes | integer (min 0) |  |
| `valid` | yes | const `true` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `edit_refused`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `edit_refused` |  |
| `document` |  | string (min length 1, max length 512) | Offending document identifier, truncated to 512 Unicode characters. Omitted when missing, non-string or empty; reason names the invalid document identifier. |
| `reason` | yes | string (min length 1) |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `output_guarded`

ADR-0017: outbound text held by a named pattern, without the matched text.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `output_guarded` |  |
| `where` | yes | enum `message`, `proposal`, `tool argument`, `memory proposal`, `draft edit`, `model request` |  |
| `pattern` | yes | string (min length 1, max length 64, pattern `^[a-z][a-z0-9-]{0,63}$`) |  |
| `action` | yes | enum `redact`, `refuse` |  |
| `version` |  | enum `1`, `3` | Event wire format version. Absent only on historical records; current writers emit 1, and 3 where where is model request (ADR-0033): a host hook's change to a model request, which the guard refuses whole rather than redacting. |

### `export_written`

The host asked the package to produce a JSON export from records it supplied. No package store was read.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `export_written` |  |
| `records` | yes | integer (min 0) |  |
| `bytes` | yes | integer (min 1) |  |
| `digest` | yes | `provenance.json $defs/recordDigest` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `connection_switched`

ADR-0020. A qualifying provider failure moved this request once to the next same-family fallback, after the ordinary retry rule. The stable prefix is rebuilt for the new connection.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `connection_switched` |  |
| `role` | yes | string (min length 1, max length 128) |  |
| `from` | yes | string (min length 1, max length 128) |  |
| `to` | yes | string (min length 1, max length 128) |  |
| `reason` | yes | enum `unavailable`, `rate-limited`, `timeout` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `usage`

ADR-0020. Emitted exactly once for every run, immediately before end.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `usage` |  |
| `usage` | yes | `usage.json` |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `recorded`

ADR-0022: a redacted evaluation corpus entry was written. id names its corpus directory and bytes is the sum of the UTF-8 bytes in its six JSON files.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `recorded` |  |
| `id` | yes | string (pattern `^[a-z0-9][a-z0-9-]{0,63}$`) |  |
| `bytes` | yes | integer (min 1) |  |
| `version` |  | const `1` | Event wire format version. Absent only on historical records; current writers emit 1. |

### `plan_revised`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `plan_revised` |  |
| `execution` | yes | string (min length 1, max length 100) |  |
| `sequence` | yes | integer (min 1, max 9007199254740991) |  |
| `previous` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `revision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `explanation` | yes | string (max length 2000) |  |
| `diff` | yes | array of `checkpoint.json $defs/planChange` (max items 40) |  |
| `version` |  | enum `1`, `2` |  |

### `plan_departed`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `plan_departed` |  |
| `version` |  | enum `1`, `2` |  |
| `execution` | yes | string (min length 1, max length 256) |  |
| `revision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `acceptedRevision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `explanation` | yes | string (max length 2000) |  |
| `departures` | yes | array of `checkpoint.json $defs/planDeparture` (max items 40) |  |

### `plan_completion_refused`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `plan_completion_refused` |  |
| `version` |  | enum `1`, `2` |  |
| `execution` | yes | string (min length 1, max length 256) |  |
| `revision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `reason` | yes | enum `invalid-input`, `active-step-required`, `revision-changed`, `evidence-unavailable`, `missing-evidence`, `unknown-operation`, `unsuccessful-operation`, `unobserved-revision`, `wrong-scope` |  |
| `step` |  | string (min length 1, max length 100) |  |

### `plan_drift_decided`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `plan_drift_decided` |  |
| `version` |  | enum `1`, `2` |  |
| `execution` | yes | string (min length 1, max length 256) |  |
| `callId` | yes | string (min length 1, max length 256) |  |
| `revision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `candidateRevision` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `approved` | yes | boolean |  |
| `note` |  | string (max length 2000) |  |
| `nativeInvocation` |  | `checkpoint.json $defs/nativePlanInvocation` |  |

### `route_decided`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `route_decided` |  |
| `version` |  | const `2` |  |
| `route` | yes | `turn-route.json` |  |

### `route_widened`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `route_widened` |  |
| `version` |  | const `2` |  |
| `route` | yes | `turn-route.json` |  |

### `repeat_detected`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `repeat_detected` |  |
| `version` |  | const `2` |  |
| `execution` | yes | string (min length 1, max length 100) |  |
| `dispatchId` | yes | string (min length 1, max length 100) |  |
| `keyDigest` | yes | string (pattern `^sha256:[a-f0-9]{64}$`) |  |
| `count` | yes | integer (min 1, max 399) |  |
| `reminder` | yes | boolean |  |
| `stopped` | yes | boolean |  |

### `hook_applied`

ADR-0033: a host hook changed what passes one of its points, and the digest of what passed instead. point model request: the request the adapter built, changed before it was sent (digest of the changed body); tool call: the call the model proposed, changed before the host ran it (digest of the canonical JSON of the changed arguments; callId and tool name the call); tool result: the result the host returned, replaced before the model read it (digest of the canonical JSON of the replacement, which is what the model was shown before framing; a receipt on the call's tool_result.source.receipt stays the one verified for the original). Run event 3 only; a host with no hooks never emits it.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | const `hook_applied` |  |
| `point` | yes | enum `model request`, `tool call`, `tool result` |  |
| `action` | yes | const `changed` |  |
| `digest` | yes | string (pattern `^sha256:[0-9a-f]{64}$`) |  |
| `tool` |  | string (min length 1, max length 256) |  |
| `callId` |  | string (min length 1, max length 256) | The id of the call a tool point changed, the same id its tool_call or tool_result carries, held by the guardrail's rule (ADR-0031): 1 to 256 UTF-16 code units, within the 256 characters maxLength counts, so a host hook refused guardrail of the same call names the same id. A call with a longer id has no callId here. |
| `version` |  | const `3` | Event wire format version: always 3 (ADR-0033). |
