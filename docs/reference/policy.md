# The policy table

## Sources

Schemas:

- `contract/schemas/policy.json`

> generated; edit the sources, then run `node scripts/gen-reference.mjs`. `--check` fails where this page differs from them.

See also: [budget.md](budget.md), [critic.md](critic.md), [events.md](events.md), [checkpoint.md](checkpoint.md).

Current policy layers use version 2 for feature members. Published policy 1 and historical unversioned layers remain readable under their frozen member graphs; absence does not enable a feature. Repeat policy and routing narrow the existing admitted execution and do not grant authority.

A label under `routing.classifier.labels` may carry a `description`: host text, one to 200 UTF-16 code units (a character outside the Basic Multilingual Plane counts as two) on one line, shown to the classifier. A line holds no control character (U+0000 to U+001F, U+007F to U+009F), no U+2028 or U+2029, no lone surrogate and no U+FFFD (a decoder that replaces a lone surrogate with U+FFFD leaves a host that read the policy to values first no way to tell the two apart, so both readers refuse both); the schema's `maxLength` counts code points, so a text of astral characters can pass it and still be refused here. When any label has one, the classifier's instructions end with a list of every label in sorted order, `- label: description`, a label without a description by name only; when none has one, the classifier's request is the same as without the member. A description never selects a route and never changes what a route allows. It is part of the policy, so changing it changes the policy binding and the classifier's prompt digest.

A route selection's `tier`, and each entry of `routing.tiers`, is one to 100 UTF-16 code units with no control character (a character outside the Basic Multilingual Plane counts as two); the schema's `maxLength` counts code points, so a text of astral characters can pass it and still be refused by both readers.

Under `routing.skillScope: "route"` a turn whose route was decided by the host, a rule or the classifier, and has not been widened, lists only the skills its route names in the system text, offers `load_skill` and `unload_skill` only when that list is not empty, and answers a `load_skill` of a declared skill outside it with the tool error `skill_outside_route`: the route is kept, nothing is loaded and nothing widens. The selected asking-well method stays listed and loadable while an ask/pure/question tool is retained. `"run"`, the default, and a policy that leaves the member out list every skill and widen on an off-route load as before; a turn decided by default, a turn after a widening and the critic list every skill under either value. The setting is bound into the route's `bindingDigest`, so a saved run cannot be continued under another value. A v0.18.0 reader refuses a policy that holds the member.

The classifier runs at the routing policy's first tier, with an output ceiling of 1 to 256 tokens (`maxOutputTokens`) and a deadline of 1 to 30000 milliseconds (`timeoutMilliseconds`). On the openai-compatible wire the tier `off` sends no reasoning effort, so an endpoint that thinks by default may then think; to keep the classifier from thinking, make the first tier one whose capability `tiers` override sends the endpoint's lowest effort (see [The lowest effort on the openai-compatible wire](providers.md#the-lowest-effort-on-the-openai-compatible-wire)). A classifier call that times out has an unknown outcome, so the run fails rather than routing by default; this is by design.

## The policy table

ADR-0011. Closed partial host layers: run > project > table, resolved per member. Models default to the connected author; an omitted reasoning preference stays absent unless authenticated discovery supplies the selected model's default. Critic and dynamic roles inherit the author unless explicitly set. Other unset required members without a table or host-derived default are refused at admission. Model-visible text never supplies a layer.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `compaction` |  | enum `index`, `summary` | ADR-0016: index keeps the deterministic completed-step index; summary asks the compactor named by models.compactor and frames its answer as data. Default: `"index"`. |
| `records` |  | object | ADR records (#101). The host stores and deletes; the package stamps, optionally redacts, exports, and refuses an expired resume. |
| `records.retainDays` |  | integer (min 1, max 36500) | Default: `90`. |
| `records.redactOnStore` |  | boolean | Default: `true`. |
| `records.exportFormat` |  | enum `json` | Default: `"json"`. |
| `budget` |  | object |  |
| `budget.version` |  | const `1` | Default: `1`. |
| `budget.maxInputBytes` |  | integer (min 1) | Fixed transport ceiling on one request's input, whatever the window. Default: `180000`. |
| `budget.contextWindowTokens` |  | integer (min 4096, max 2000000) | The model's context window, in tokens, for the byte estimate (three bytes a token). Default: `65536`. |
| `budget.outputTokens` |  | integer (min 1024) | The output reserve. A request's own max_tokens, max_completion_tokens or maxOutputTokens raises it up to half the window; above half, the request is refused. Default: `8192`. |
| `budget.toolResultBytes` |  | integer (min 1) | The largest tool result, as JSON text, the model is shown whole (tool-result.json). Default: `12000`. |
| `budget.readBytes` |  | integer (min 128) | The largest read_context window. Default: `6000`. |
| `budget.retainedBytes` |  | integer (min 1) | What one execution's context ledger may retain in all. Default: `8388608`. |
| `budget.recentMessages` |  | integer (min 0) | ADR-0016: the newest messages retained verbatim when summary compaction replaces older complete turns. Default: `8`. |
| `budget.summaryBytes` |  | integer (min 1) | ADR-0016: the most UTF-8 bytes of model-authored summary text retained by one context compaction. Default: `4000`. |
| `budget.historyBytes` |  | integer (min 0) | Declared in the table; read by the server's research worker, not by the assistant loop. Default: `32000`. |
| `budget.briefBytes` |  | integer (min 0) | The most UTF-8 bytes of the project brief the host's brief() may answer (ADR-0005; before it, the most the server added behind the adapter). A longer answer is refused before the run's first request (configuration) and nothing is sent. Default: `8000`. |
| `budget.memoryBytes` |  | integer (min 0) | ADR-0014: most UTF-8 bytes of accepted, unexpired records recalled by memoryFor: sum of canonical JSON bytes before framing. The v0.8.0 bare-text alias uses text bytes. A larger answer fails configuration before any request. No reserve is taken; memory is counted where it sits. context.memory false disables recall. Default: `4000`. |
| `budget.turnMilliseconds` |  | integer (min 1) | One turn's wall clock, from the run's start, on the vercel engine: when it passes, what is in flight is stopped and the run pauses as budget_paused does, with its checkpoint and a reason; a proposal already made is delivered, with a note, and the run ends. Continuing the pause takes a request grant, so at the 100-request cap it cannot be continued; the reason says so. The codex engine has none of its own (the Codex bridge bounds a run at ten minutes). Not in the Desk's table; the harness's default is 900000 (fifteen minutes). Default: `900000`. |
| `budget.toolCallMilliseconds` |  | integer (min 1) | One runtime or host tool call's deadline, on both engines: a call past it is no longer waited for (it may still complete; a host tool is also handed the deadline's abort signal) and is answered to the model as a failed result (failure code timeout, source tool, outcome unknown), and the run goes on. propose_pack, which the adapter reads itself, and a tool that pauses the run for the person or the coordinator have none. Not in the Desk's table; the harness's default is 120000 (two minutes). Default: `120000`. |
| `budget.imagesPerRequest` |  | integer (min 0) | The most images one model request carries, on the vercel engine (agent#5): the newest; an older image past it is replaced in that request by a line saying it is no longer shown, and the result that brought it still describes it. The codex engine's agent wire carries text and shows none. Not in the Desk's table; the harness's default is 8. Default: `8`. |
| `budget.imageBytesPerRequest` |  | integer (min 0) | The most bytes, decoded, of the images one model request carries, counted from the newest with imagesPerRequest; an older image that would pass it is replaced by the same line. Not in the Desk's table; the harness's default is 16777216 (16 MiB, one image at its own bound). Default: `16777216`. |
| `budget.testCallsPerTurn` |  | integer (min 0) | How many experimental_test_cases calls one turn may make, on both engines (context/session.ts, claimTestCall). Each call re-sends the whole pack, so a test, fix and retest loop is held to a few rounds rather than to the request allowance. A call past it is not made: the model reads a failed result (failure code tool-failed, source tool, outcome not-started) naming the limit, and the run goes on. Counted per turn: the count is the checkpoint's testCalls (checkpoint.json), carried as used is through a Retry, a budget continuation and a delegation's parent continuation, and the delegation coordinator counts the parent and its continuation together; a new turn starts at nought. Not in the Desk's table; the harness's default is 3. Default: `3`. |
| `budget.testPackBytes` |  | integer (min 1) | The most UTF-8 bytes experimental_test_cases' pack text may be; the tool gate refuses a larger call on the wire (tool-call.json $defs/testCasesArguments). Not in the Desk's table; the harness's default is 65536. Default: `65536`. |
| `budget.testMatrixBytes` |  | integer (min 1) | The most UTF-8 bytes experimental_test_cases' matrix text may be; the tool gate refuses a larger call on the wire. Not in the Desk's table; the harness's default is 65536. Default: `65536`. |
| `budget.turnIndexEntries` |  | integer (min 0) | How many earlier results the index a chat-scoped run's first message carries lists, the newest; older ones are counted in its omitted member (tool-result.json#/$defs/turnIndex, agent#8). Not in the Desk's table; the harness's default is 20. Default: `20`. |
| `budget.turnIndexBytes` |  | integer (min 0) | The most UTF-8 bytes that index may be, its line and data block together (agent#8). It is also cut to the room the run's first message leaves in the prompt's allowance, and to at most a quarter of that allowance (INDEX_SHARE): rows go, oldest first, until it fits, an index with no room is not sent, and the request is never previewed and a run never fails because of it. Not in the Desk's table; the harness's default is 8000. Default: `8000`. |
| `budget.projectInstructionsBytes` |  | integer (min 0) | The most UTF-8 bytes of the project's own instructions the host's projectInstructions() may answer (ADR-0005): instructions at the lowest rank, placed after the package's guidance and the brief. A longer answer is refused before the run's first request (configuration) and nothing is sent. Not in the Desk's table; the harness's default is 4000. Default: `4000`. |
| `budget.toolDescriptionBytes` |  | integer (min 1) | The most UTF-8 bytes of a tool's description the model is shown, for a tool with a source (ADR-0006, SOURCE_DEFAULTS), and of each description inside its input schema: a longer one is cut there, and it is framed as retrieved text, never instructions. Not in the Desk's table; the harness's default is 1024. Default: `1024`. |
| `budget.offeredSchemas` |  | integer (min 0) | The most tools with a source one run offers with their schemas (ADR-0006): past it, or past offeredSchemaBytes, sources are made catalogues, the largest first, until the rest fit (tool-offer.json#/$defs/catalogueEntry), and load_tool is offered beside them. The Runtime's tools and the host's own are not counted. Not in the Desk's table; the harness's default is 16. Default: `16`. |
| `budget.offeredSchemaBytes` |  | integer (min 0) | The most UTF-8 bytes of the tools with a source one run offers with their schemas, each counted as the JSON text of its name, its framed description and its schema (ADR-0006); also the most bytes of the schemas load_tool may load in one run. Not in the Desk's table; the harness's default is 24000. Default: `24000`. |
| `budget.cataloguedTools` |  | integer (min 0) | The most tools a catalogue holds (ADR-0006): the tools of the sources made catalogues, in the order declared, are offered as catalogue entries up to this many and catalogueBytes bytes in all; the rest are withheld, out of the offer and out of load_tool, and one guardrail event for each source says how many. Not in the Desk's table; the harness's default is 64. Default: `64`. |
| `budget.catalogueBytes` |  | integer (min 0) | The most UTF-8 bytes the catalogue's entries take in all, each counted as the JSON text of its name, its description and its open schema (ADR-0006); the tools past it, or past cataloguedTools, are withheld. Not in the Desk's table; the harness's default is 24000. Default: `24000`. |
| `budget.sourceResultBytes` |  | integer (min 1) | The largest result of a tool with a source, as JSON text, the model is shown whole (ADR-0006): a larger one is retained in the context ledger and shown as the reference envelope (tool-result.json#/$defs/reference), at the lower of this and toolResultBytes. Not in the Desk's table; the harness's default is 8000. Default: `8000`. |
| `budget.sourceCallsPerTurn` |  | integer (min 0) | How many calls of one source's tools one run may make (ADR-0006), counted in the run report (provenance.json#/$defs/sourceFigures). A call past it is not made: the model reads a failed result (tool-failed, source tool, outcome not-started) naming the limit. Not in the Desk's table; the harness's default is 8. Default: `8`. |
| `budget.sourceCallMilliseconds` |  | integer (min 1) | One call's deadline for a tool with a source (ADR-0006), at the lower of this and toolCallMilliseconds: past it the host's execute is handed the abort and the call is answered as a failed result (timeout, source tool, outcome unknown). Not in the Desk's table; the harness's default is 30000. Default: `30000`. |
| `budget.skillBytes` |  | integer (min 0) | The most UTF-8 bytes one skill may take (ADR-0009): its instructions and each resource's name and text together (skill.json#/$defs/bytes). A declared skill past it is withheld at declaration with a guardrail (skill withheld). Not in the Desk's table; the harness's default is 8000. Default: `8000`. |
| `budget.skillsPerRun` |  | integer (min 0) | The most skill loads one response may make (ADR-0009): each load_skill that loads counts, a load after an unload counts again, and the count is carried through a resume in the run report's rows. A load past it is refused (tool-failed, not-started) with a guardrail (skill budget). Not in the Desk's table; the harness's default is 4. Default: `4`. |
| `budget.skillsCatalogueBytes` |  | integer (min 0) | The most UTF-8 bytes the skills catalogue's entries take in all (ADR-0009), each counted as the JSON text of its name and its line (the frame's constant lines not counted); the skills past it, or past cataloguedSkills, are withheld, one guardrail for each source. Not in the Desk's table; the harness's default is 8000. Default: `8000`. |
| `budget.cataloguedSkills` |  | integer (min 0) | The most skills the catalogue lists (ADR-0009), in the order declared; the rest are withheld, out of the catalogue and out of load_skill, one guardrail for each source saying how many. Not in the Desk's table; the harness's default is 32. Default: `32`. |
| `budget.cataloguedSubagents` |  | integer (min 0) | Default: `16`. |
| `budget.subagentCatalogueBytes` |  | integer (min 0) | Default: `4000`. |
| `budget.memoryProposalBytes` |  | integer (min 0) | Most UTF-8 bytes of one remember proposal text (ADR-0014). Default: `1000`. |
| `budget.memoryProposalsPerRun` |  | integer (min 0, max 256) | Most remember proposals per run, carried through resume (ADR-0014). Default: `4`. |
| `budget.steerBytes` |  | integer (min 0) | ADR-0021: most UTF-8 bytes in one in-flight steer from the person. Default: `2000`. |
| `budget.steersPerRun` |  | integer (min 0, max 256) | ADR-0021: most steers accepted in one run, carried through resume. Default: `4`. |
| `budget.editsPerTurn` |  | integer (min 0, max 4194304) | Successful edits and undos per response, carried across resume. Default: `24`. |
| `budget.editBytes` |  | integer (min 0, max 4194304) | UTF-8 bytes of one edit’s new text. Default: `8000`. |
| `budget.proposalBytes` |  | integer (min 1, max 4194304) | UTF-8 bytes of the current draft pack, bounded as the existing test pack. Default: `65536`. |
| `budget.toolCallsPerResponse` |  | integer (min 1, max 20) | The most tool calls one response may make, the parent's and its delegated children's together (the coordinator's MAX_TOOLS, 20; the context tools are not counted). A host may lower it for a narrow route or an unattended job; the call past it is not made and the model reads the refusal it reads at 20, with the lowered number in it, and the execution state's toolCalls states the lowered limit. Absent is 20, today's behaviour: the member has no table default, so a run that does not state it resolves, checkpoints and reports exactly as before. Refused at configuration below 1 and above 20. A policy layer that sets it is a version 2 layer (the published version 1 graph is frozen); a v0.18.0 reader refuses a layer that holds it, its budget member list being closed. |
| `critic` |  | object |  |
| `critic.default` |  | enum `off`, `auto`, `on` | Default: `"auto"`. |
| `critic.reasoningFloor` |  | const `author` | Default: `"author"`. |
| `models` |  | object |  |
| `models.author` |  | `$defs/role` |  |
| `models.critic` |  | `$defs/role` |  |
| `models.compactor` |  | `$defs/role` |  |
| `models.taskClasses` |  | object |  |
| `models.taskClasses.routine` |  | enum `off`, `on`, `ultra`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` |  |
| `models.taskClasses.material` |  | enum `off`, `on`, `ultra`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` |  |
| `models.taskClasses.boundary` |  | enum `off`, `on`, `ultra`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` |  |
| `concurrency` |  | object |  |
| `concurrency.children` |  | integer (min 1, max 16) | Fixed at one on the agent capability. Default: `1`. |
| `concurrency.requests` |  | integer (min 1, max 16) | Cannot exceed the host connection capacity. Default: `1`. |
| `pace` |  | object |  |
| `pace.requestsPerDay` |  | integer or null (min 0) | Host project period allowance; null means no period ceiling. Default: `null`. |
| `pace.invocationsPerDay` |  | integer or null (min 0) | Host project period allowance; null means no period ceiling. Default: `null`. |
| `pace.bytesPerDay` |  | integer or null (min 0) | Host project period allowance; null means no period ceiling. Default: `null`. |
| `pace.warnAt` |  | number (min 0, max 1) | Default: `0.8`. |
| `taskClass` |  | enum `routine`, `material`, `boundary` | Default: `"routine"`. |
| `outputGuard` |  | enum `off`, `redact`, `refuse` | Default: `"redact"`. |
| `outputPatterns` |  | array of `$defs/outputPattern` (max items 32) | Default: `[]`. |
| `outputAllow` |  | array of string (min length 1, max length 64, pattern `^[a-z][a-z0-9-]{0,63}$`) (max items 64) | Default: `[]`. |
| `failover` |  | object | ADR-0020. Provider failures that may move one request to the next same-family fallback after the ordinary retry rule. The package never switches for any other class. |
| `failover.classes` |  | array of enum `unavailable`, `rate-limited`, `timeout` | Default: `["unavailable","rate-limited","timeout"]`. |
| `version` |  | const `2` | Current policy layer format is 2; published policy1 is frozen. Metadata is excluded from precedence. |
| `routing` |  | object |  |
| `routing.mode` |  | enum `off`, `rules`, `auto` |  |
| `routing.tiers` |  | array of string (min length 1, max length 100, pattern `^[^\u0000-\u001f]+$`) (min items 1, max items 128) |  |
| `routing.rules` |  | array of object (max items 64) |  |
| `routing.rules[].id` | yes | string (min length 1, max length 100, pattern `^[^\u0000-\u001f]+$`) |  |
| `routing.rules[].when` | yes | object |  |
| `routing.rules[].route` | yes | `$defs/routeSelection` |  |
| `routing.classifier` |  | object |  |
| `routing.classifier.labels` | yes | object (max members 32) |  |
| `routing.classifier.maxOutputTokens` | yes | integer (min 1, max 256) |  |
| `routing.classifier.timeoutMilliseconds` | yes | integer (min 1, max 30000) |  |
| `routing.classifier.reasoning` |  | enum `off`, `on`, `ultra`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` | routing.classifier.reasoning: the reasoning setting the route classifier's request alone is sent with, the same values as a model binding's reasoning (off and none are the provider's own off forms, where it has one). Absent is today's behaviour: the classifier is sent at the first explicit tier. It is part of the routing policy the route's bindingDigest binds, so a policy that states it routes under another binding than one that does not; the author's request never carries it. Where the provider cannot send the setting the classifier records unsupported and the turn takes the default route; no other setting is sent in its place. |
| `routing.classifier.model` |  | string (min length 1, max length 128) | routing.classifier.model: the model the route classifier's request names, on the author's connection (its credentials and endpoint stay the author's; only the model differs). Absent is today's behaviour: the classifier calls the run's own model, and the request is the one the earlier release built, byte for byte. The classifier's reasoning wire and capabilities come from that model's capability record, as a run's model's do, and routing.classifier.reasoning is resolved against it. The model is refused when the policy is admitted, before any request, if the host holds no capability record for it, if its record's family is not the connection's family, or if the run is on an agent capability (which has no model record). It is part of the routing policy the route's bindingDigest binds, so a resume with another classifier model is refused as a changed binding; maxOutputTokens stays the classifier's output budget. A v0.18.0 reader refuses a policy that holds the member. |
| `routing.skillScope` |  | enum `run`, `route` | Which skills a turn's catalogue lists. "run" (the default, and the same as leaving the member out) lists every skill the run declares, as before. "route" lists only the skills of a route decided by the host, a rule or the classifier, offers load_skill and unload_skill only when that list is not empty, and answers a load of a skill outside it with the tool error skill_outside_route, the route kept; a turn decided by default, and a turn after a widening, list every skill. A v0.18.0 reader refuses a policy that holds the member. |
| `guardrail` |  | object | ADR-0031. Events the tool gate and the boundary write about one call. Absent, and with callId absent or false, every guardrail event is byte for byte what the earlier release wrote. |
| `guardrail.callId` |  | boolean | True: a guardrail event that refuses one call holds the id of that call (run event 3, `callId`), the id its tool_call or tool_result carries. A run resumes only with the setting it began with. No default: an unset member is absent from the resolved policy and from every record. |
| `delegation` |  | object | ADR-0032. What a delegated child's time limit does in a task-steps run. Absent, and with childTimeLimit absent, the child's task fails with a time-limit reason and the parent carries on. |
| `delegation.childTimeLimit` |  | enum `task-fails`, `run-stops` | What a delegated child's time limit does in a task-steps run. "task-fails" (the default, and the same as leaving the member out): the child's task fails with a time-limit reason and the parent carries on. "run-stops": the whole run stops, with one error that names the time limit. Either way the limit counts the child's provider time only, a durable commit never counts against it, and the run never reports a person's stop. Absent from the resolved policy and from every record when unset. A v0.18.0 reader refuses a policy that holds the member. |
| `repeatTools` |  | object |  |
| `repeatTools.mode` |  | enum `off`, `on` | Default: `"off"`. |
| `repeatTools.remindAt` |  | integer (min 1, max 400) | Default: `1`. |
| `repeatTools.stopAt` |  | integer (min 1, max 400) | Default: `5`. |

### `policy.json $defs/discovered`

Authenticated host-supplied capabilities for the selected model, read before policy admission.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `reasoning` | yes | object |  |
| `reasoning.default` |  | `$defs/reasoningValue` |  |
| `reasoning.supported` | yes | array of `$defs/reasoningValue` (max items 10) |  |

### `policy.json $defs/member`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `value` |  | any |  |
| `layer` | yes | enum `run`, `project`, `table` |  |
| `source` |  | enum `layer`, `model-default`, `discovered` | layer for an explicit policy value, model-default when reasoning stays absent, or discovered when authenticated model discovery supplied the default. |

### `policy.json $defs/outputPattern`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `name` | yes | string (min length 1, max length 64, pattern `^[a-z][a-z0-9-]{0,63}$`) |  |
| `pattern` | yes | string (min length 1, max length 256) |  |

### `policy.json $defs/paceUsed`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `requestsPerDay` |  | integer (min 0) |  |
| `invocationsPerDay` |  | integer (min 0) |  |
| `bytesPerDay` |  | integer (min 0) |  |

### `policy.json $defs/reasoningValue`

Type: enum `off`, `on`, `ultra`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`

### `policy.json $defs/resolved`

Open: a member the schema does not name is accepted.

Type: object of `$defs/member`

### `policy.json $defs/role`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `model` |  | string (min length 1, max length 128) |  |
| `reasoning` |  | enum `off`, `on`, `ultra`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` | An explicit preference. Omission uses discovery's advertised default when present and otherwise leaves the provider request's effort member absent. |
| `discovered` |  | `$defs/discovered` |  |
| `provider` |  | string (min length 1, max length 128) | same selects the author's connection; other selects a host connection of another family; otherwise a connected ID. Run > project > table. Default: `"same"`. |
| `fallback` |  | array of string (min length 1, max length 128) (max items 16) | ADR-0020. Ordered host connection IDs tried after this role's selected connection. Every entry must be connected and in the selected connection's family. Default: `[]`. |

### `policy.json $defs/routeLabel`

A classifier label's route selection with an optional description shown to the classifier.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `route` | yes | `$defs/routeSelection/properties/route` |  |
| `tier` |  | `$defs/routeSelection/properties/tier` |  |
| `skills` | yes | `$defs/routeSelection/properties/skills` |  |
| `tools` | yes | `$defs/routeSelection/properties/tools` |  |
| `operations` | yes | `$defs/routeSelection/properties/operations` |  |
| `planning` | yes | `$defs/routeSelection/properties/planning` |  |
| `description` |  | string (min length 1, max length 200, pattern `^[^\u0000-\u001f\u007f-\u009f\u2028\u2029]+$`) | Host text shown to the classifier with the label's name; never part of a route decision. One line of 1 to 200 UTF-16 code units (maxLength counts code points, so a text of astral characters can pass it and be refused by the readers, which count UTF-16 units): no control character (U+0000 to U+001F, U+007F to U+009F), no U+2028 or U+2029, no lone surrogate and no U+FFFD (a pattern cannot say the first; both readers refuse both, since a policy decoded before it is read holds a lone surrogate as U+FFFD). |

### `policy.json $defs/routeSelection`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `route` | yes | enum `direct`, `agent` |  |
| `tier` |  | string (min length 1, max length 100, pattern `^[^\u0000-\u001f]+$`) | A tier of the routing policy's tiers: one to 100 UTF-16 code units, no control character. maxLength counts code points, so a text of astral characters (two UTF-16 code units each) can pass it and still be refused by the readers, which count UTF-16 units. |
| `skills` | yes | array of string (min length 1, max length 100, pattern `^[^\u0000-\u001f]+$`) (max items 128) |  |
| `tools` | yes | one of: const `all` / array of string (min length 1, max length 100, pattern `^[^\u0000-\u001f]+$`) (max items 128) |  |
| `operations` | yes | one of: const `all` / array of enum `discover`, `read`, `answer`, `check`, `transform`, `evaluate`, `propose`, `act`, `run`, `own-state`, `ask` (max items 128) |  |
| `planning` | yes | enum `offered`, `withheld` |  |
