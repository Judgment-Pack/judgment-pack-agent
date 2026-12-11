# Tools

## Sources

Schemas:

- `contract/schemas/tool-offer.json`
- `contract/schemas/tool-taxonomy.json`
- `contract/schemas/provenance.json`

Package files (`packages/harness`), with the symbols read:

- `host.ts`: `ASSISTANT_TOOLS`
- `toolGate.ts`: `REFUSED_RUNTIME_TOOLS`, `TEST_TOOL`, `REHEARSAL_TOOL`, `REHEARSAL_MEMBER`, `TEST_ARGUMENTS`
- `toolSources.ts`: `HELD_NAMES`, `LOAD_TOOL`, `DECLARED_SOURCE_KINDS`, `TRUST_CLASSES`, `EFFECT_CLASSES`, `APPROVAL_DEFAULT`, `SOURCE_ID`, `NAME_BYTES`
- `descriptorSnapshot.ts`: `DESCRIPTOR_SNAPSHOT_BYTES`
- `engines/contract.ts`: `PROPOSE_PACK_TOOL`
- `delegationContract.ts`: `DELEGATE_TOOL`, `TASK_PROFILES`
- `context/reader.ts`: `READ_TOOL`
- `context/search.ts`: `SEARCH_TOOL`
- `skills.ts`: `LOAD_SKILL`, `UNLOAD_SKILL`
- `refutation.ts`: `CRITIC_TOOLS`, `CRITIC_READERS`
- `planning/policy.ts`: `PLAN_RUNTIME_READS`

> generated; edit the sources, then run `node scripts/gen-reference.mjs`. `--check` fails where this page differs from them.

The Runtime tools a run may be offered, per profile; the names the harness reserves; a host tool’s declaration; effect classes, approval and tool sources.

See also: [skills.md](skills.md), [delegation.md](delegation.md), [critic.md](critic.md), [budget.md](budget.md), [reasons.md](reasons.md).

## Owner taxonomy

### Mandatory declaration

ADR-0027 owner-declared operation and effect. In-process taxonomy is separate from legacy HostTool.effect. Runtime publishes these members in MCP _meta; no metadata or trust label grants authority.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `operation` | yes | enum `discover`, `read`, `answer`, `check`, `transform`, `evaluate`, `propose`, `act`, `run`, `own-state`, `ask` |  |
| `effect` | yes | enum `pure`, `read`, `read-external`, `propose`, `act` |  |
| `checkKind` |  | enum `validate`, `check`, `verify`, `test`, `analyze`, `advise`, `rehearse` |  |
| `experimental` |  | boolean |  |

Conditions beyond the members (allOf) are in the schema file.

Host tools carry taxonomy; Runtime publishes its operation/effect/checkKind/experimental directly in MCP _meta. Missing or contradictory metadata is refused. Legacy effect remains execution bookkeeping and effectClass is a checked projection. Review admits discover/read/check, work adds propose/act, and both retain a pure ask. Runtime act metadata is refused until canonical Runtime approval is supported; existing rehearsal rewriting never relabels owner capability. See ADR-0027.

The check subkind `rehearse` (ADR-0027 amendment, #241) is a non-binding dry evaluation of an artifact the host declares: effect pure or read only, never read-external or act; host admission requires its declared description to begin with the words "Rehearsal, non-binding"; it writes no audit, resource or run state and grants no evaluation authority.

External reads require a host verifier over immutable canonical source/descriptor identity, source tool, arguments captured before execution, result and receipt. The host verifies signatures and binding; Agent requires true before publishing success and does not infer verification from source/trust labels.

### Gateway receipt keys

The package's own gateway receipt verifier (`verifyGatewayResult` in TypeScript, `VerifyGatewayResult` in Go) checks a receipt against the gateway key the host pins in its receipt trust (`GatewayReceiptTrust`), never a key the response carries (#392):

- **Algorithm.** A trust without `alg` pins an Ed25519 key (64 lowercase hex characters), as before; in TypeScript an `alg` that is present must be `"ES256"` (an empty string is refused), while Go's empty `Alg` is its zero value and means Ed25519. A trust with `alg: "ES256"` pins a P-256 key as a compressed point (66 lowercase hex characters, starting `02` or `03`), the form the gateway's `GET /publickey` answers for a P-256 signer (gateway ADR-0053). The algorithm is never inferred from the key's length. A receipt verifies only where its own `alg` member (absent for Ed25519, exactly `"ES256"` for P-256, inside what is signed) names the algorithm of the key it is checked under; any other `alg` value is refused. An ES256 signature is `r||s`, 64 bytes, with low S.
- **Short-lived keys.** A gateway with `receiptKeyWindow` set signs receipts with short-lived keys its pinned key admits (gateway ADR-0068); such a receipt's `keyId` is not the pinned key's. The host supplies `admission` (TypeScript: `(keyId, signal) => Promise<string | undefined>`; Go: `Admission func(ctx, keyID) ([]byte, error)`), returning the statement `GET /publickey/admission/{keyId}` answers at the gateway. The package calls it only for such a receipt and verifies the statement against the pin on every call: exactly its members, version `1`, kind `key-admission`, signed by the pinned key under the pin's algorithm, `admittedKeyId` both the admitted key's and the receipt's key id, an admitted Ed25519 key held to the gateway's key rule, and a window of at most its `windowBound` (itself at most 3600 seconds) covering the receipt's `servedAt` (`notBefore` ≤ `servedAt` < `notAfter`). The receipt's `servedAt` must also be within 5 minutes of the verifier's clock, either way (`GATEWAY_ADMITTED_RECEIPT_SKEW_MS`, `GatewayAdmittedReceiptSkew`): the package verifies a receipt when its call answers, and the bound keeps a short-lived key that leaked from signing receipts for later calls dated inside its old window. A receipt the pinned key signs is held to no clock. The statement is evidence, not trust: the host may fetch and cache it through any path, and one that does not load admits nothing. Without `admission` such a receipt is refused, as before.

The vectors in `contract/testdata/taxonomy/gateway-receipt-keys.json` were made by the reference gateway's own signing code, one case per algorithm and key kind; `scripts/vectors/gateway-receipt-keys.go.txt` is their generator.

### Gateway receipt refusals

Every refusal of the verifier names the check that refused it (#403). Go returns a `*GatewayReceiptRefusal` whose `Check` is the check's name (the `GatewayCheck` constants); TypeScript throws a `GatewayReceiptRefusal` whose `check` is the name (`GatewayReceiptCheck`). The message stays as it was, Go's one sentence `Gateway receipt verification failed` and TypeScript's sentence for each check, so a host that matches a message reads what it read before. A `GatewayDescriptorRefusal` is one as well, whose check is its reason: in TypeScript it extends `GatewayReceiptRefusal`, and in Go it unwraps to one, so `errors.As` with a `*GatewayReceiptRefusal` reads the check of every refusal. Both verifiers make the checks in the order below, cancellation first, and name the same check for the same input. Each case in `contract/testdata/taxonomy/gateway-receipt-v3.json` names the check its refusal gives, and both languages' tests assert it.

| Check | When |
| --- | --- |
| `cancelled` | Go only: the context was done. Checked first of all, before the input is read, and checked again after a key's admission is looked up and once more after the signed artifact's shape, before the descriptor pin's reasons are given. Where Go names it, TypeScript throws the signal's reason, as any cancelled call does, before it reads the input and after it looks up a key's admission. |
| `input` | The verification input: the context, the limit, the invocation's session (and, in TypeScript, its scope's form), the approval, the tool's name, and the arguments, a JSON object within its bound of values the gateway's canonical form holds. |
| `trust` | The receipt trust is not a valid pin, for any reason but `descriptor-run-not-approved`, which is that reason's refusal. |
| `approval` | The descriptor snapshot does not read, or the approval does not admit it or the tool. |
| `envelope` | The tool result is not exactly one text part of `type` and `text` and the structured content, or it says `isError`. |
| `envelope-bound` | The text is over the limit, or the result is over the bound it is read within. |
| `envelope-json` | The text or the structured content is not JSON the gateway's canonical form reads: a duplicate member, a number outside its integers, a lone surrogate. |
| `envelope-twins` | The envelope is not exactly `session`, `result`, `receipt` and `salts`, or the text and the structured content differ. |
| `evidence` | The receipt, the salts or the result is not an object, the salts hold a member other than `args` and `statement`, or the result carries a `receipt` member. |
| `session` | The receipt is not this invocation's: its session, call index or previous signature. |
| `source` | The receipt is not a version 3 acquisition of the pinned authority and the approved source, or it carries an action. |
| `scope` | TypeScript only: the receipt is not of the delegated scope (RFC 0030 §2). Go's execution context carries no scope. |
| `signature` | The signature is not 128 lowercase hex characters, or it does not verify under the key. |
| `algorithm` | The receipt's `alg` member is neither absent nor `"ES256"`. |
| `key` | The receipt's `keyId` is not the pinned key's, and no admission admits it. |
| `arguments` | The arguments commitment is not the call's, or its salt is not of its form. |
| `result` | The result digest is not the signed result's. |
| `acquisition` | The acquisition is not an object of shape `mcp`. |
| `adapter` | The signed adapter identity is not exactly `name`, `version` and `digest` of their forms. |
| `adapter-pin` | The signed adapter identity is not the one the trust pins. |
| `statement` | The statement is not the expected form's, and no descriptor reason names it. |
| `endpoint` | The endpoint, transport or server is not the approval's, or a stdio approval's receipt carries a transport or a server. |
| `artifact` | The signed result's `content` is not an array or its `isError` is not a boolean. |

The descriptor pin's reasons, below, are given after every check in this table, so a receipt refused for any of them, its signed artifact's shape included, is never given one (#403).

### Gateway descriptor pin

From gateway v0.45.0 a receipt's `acquisition` carries `descriptorProvenance`, `{snapshot, statement, binding}`, where the platform was captured under a signed statement (gateway SPEC §9): the digest of the descriptor snapshot and the digest of the signed capture statement, each `sha256:` and 64 lowercase hex characters, and the binding reference the snapshot was captured under, `name@sha256:<64 lowercase hex>`. The receipt's signature covers it. The receipt trust may pin it (#396): `descriptors` (Go: `Descriptors`) maps a binding name to `{approved, run}` (Go: `GatewayDescriptorPin{Approved, Run}`). `approved` holds 1 to 4 distinct captures (`GATEWAY_DESCRIPTOR_PAIRS_PER_BINDING`, `GatewayDescriptorPairsPerBinding`), and `run` is the capture the run started under. Every capture's `binding` carries the name it is held under.

- **Building the pin.** Take the three values from the gateway, never from a receipt: `connect` prints them, and from gateway v0.46.0 the MCP front's `tools/list` names them in its `_meta` and `gateway verify-capture --json` prints them. Declare the pin for the life of a run. The package keeps its own copy of the declared trust, so a later edit of the host's object changes nothing for a run already declared, and a direct verification reads the trust once, before it looks up a key's admission, so an edit made during the lookup changes nothing for that call (#398).
- **During a repin.** While the gateway's descriptors are repinned, approve the previous capture and the current one, and give each run the capture it started under as `run`. A run that started under the previous capture is refused a receipt of the current one, and a run that started under the current one is refused a receipt of the previous. Drop the previous capture from `approved` once no run that started under it remains.
- **Which entry.** The entry is chosen by the name of the binding the call's source is approved under (`descriptorApproval.binding`), never by the receipt. A binding with no entry is refused while the pin holds entries for others: an unlisted binding is not left unchecked. Without `descriptors` no provenance is read, as before.
- **Refusals.** A refused receipt is a `GatewayDescriptorRefusal`, thrown in TypeScript and returned as the error in Go, whose `reason` (Go: `Reason`) is one of the strings below in both languages. The pin is read after every other check of the receipt, its signature and key first and its signed artifact's shape last, so a receipt that fails one of those is never given one of these reasons.

| Reason | When |
| --- | --- |
| `descriptor-provenance-absent` | The receipt's acquisition carries no `descriptorProvenance`, or one that is not exactly `{snapshot, statement, binding}` of their forms. |
| `descriptor-pair-not-approved` | Its capture is not among the binding's `approved`: its snapshot, statement or binding differs from every one. |
| `descriptor-pair-not-run` | Its capture is approved but is not the run's. |
| `descriptor-run-not-approved` | The run's own capture is not among its binding's `approved`. This is the host's error: `gatewayTrustProblem` (`GatewayTrustProblem`) returns this string, a source declared with the trust is refused, and a direct verification is refused with it after its input is read and before the response is, in both languages (#398). |
| `descriptor-binding-not-pinned` | The pin holds no entry for the binding the call's source is approved under, though it holds entries for others. |
| `descriptor-statement-differs` | The binding's entry is marked `customer` and the receipt's statement is not the customer statement of this call: the call, the approved binding reference and the run capture's snapshot. |
| `descriptor-statement-customer` | The receipt's statement is the customer statement of this call and the binding's entry is not marked `customer`. This is the host's error: mark the entry. |

- **A customer binding.** For a customer binding with a pinned descriptor snapshot, the gateway's MCP adapter states a call as `{tool, arguments, binding, descriptorSnapshot}`, not as `{tool, arguments}`, and the receipt commits to that statement. Mark that binding's entry `customer: true` (Go: `Customer: true`). Its receipts then verify only where the statement is the one over the call, the approved binding reference (`descriptorApproval.binding`) and the run capture's snapshot; every other binding's verify only where it is the one over the call alone. The form is the entry's choice, never the receipt's, and a receipt is never accepted under the other form. A customer binding's receipt therefore verifies only under a trust with `descriptors`. The two statement reasons are given after the others.

A pin is malformed, and `gatewayTrustProblem` refuses the trust, where it names no binding, a binding name is not of the gateway's form, an entry has no approved capture or more than four, or the same one twice, a capture is not of its form or names another binding, or `run` is missing, or `customer` is not a boolean (`null` included) or the entry holds another member. TypeScript's `gatewayTrustProblem` refuses such an entry; Go, whose struct cannot hold one, refuses it when the pin is read from JSON, with the same text (`GatewayDescriptorPin.UnmarshalJSON`, #403), so `"customer": null` is never read as false. In Go a nil `Descriptors` is no pin and an empty non-nil one is malformed.

## Runtime tools

### The ceiling

The runtime tools any session may be allowed (ASSISTANT_TOOLS in packages/harness/host.ts). A session's allow-list is a subset; the gate refuses a call outside it on the wire. The Desk's five (runtimeToolCeiling in contract/desk/inventory.json) and, from the harness (agent#7), experimental_test_cases, which takes pack text and a matrix and reads no project file; it leaves the page only with the arguments tool-call.json $defs/testCasesArguments states, and one turn may call it at most testCallsPerTurn times (budget.json). The Runtime's other test and project tools stay off it: test_conformance (its suite argument is a local path the runtime reads), experimental_test_packs and experimental_test_graphs (they test the saved tree, not the draft, outside the rehearsal rule), get_pack and list_packs (they read the saved tree); toolGate.ts, REFUSED_RUNTIME_TOOLS.

| Runtime tool | Gate rule named in the package |
| --- | --- |
| `get_schema` |  |
| `list_examples` |  |
| `get_example` |  |
| `validate` |  |
| `experimental_evaluate` | held to the rehearsal (`rehearsal` member) |
| `experimental_test_cases` | arguments limited to `pack`, `matrix` |

The Runtime tools that stay off the ceiling, with the reason the gate’s source states for each:

| Runtime tool | Why it stays off the ceiling |
| --- | --- |
| `test_conformance` | its suite argument is "a local suite directory or manifest.json", a path the runtime reads on the machine that serves it: admitting it would give the model a file read, and the gate checks names, not paths |
| `experimental_test_packs` | it tests the saved project tree, not the draft the model is proposing, and saved suites are not held by the rehearsal rule that holds experimental_evaluate |
| `experimental_test_graphs` | it tests the saved graphs, not the draft, under the same rule as experimental_test_packs |
| `get_pack` | it reads the saved project tree; the draft travels in the arguments of the tools that test it |
| `list_packs` | it lists the saved project tree, for the same reason as get_pack |

### Runtime tools per profile

| Profile | Rule | Runtime tools offered |
| --- | --- | --- |
| session | a subset of the ceiling, the host’s allow-list | `get_schema`, `list_examples`, `get_example`, `validate`, `experimental_evaluate`, `experimental_test_cases` |
| plan mode | the ceiling without `experimental_evaluate`, `experimental_test_cases` | `get_schema`, `list_examples`, `get_example`, `validate` |
| critic | its own allow-list | `validate`, `experimental_evaluate`, `get_schema`, `experimental_test_cases` |
| delegated child: analyze | the profile’s runtimeTools | none |
| delegated child: review | the profile’s runtimeTools | none |
| delegated child: research | the profile’s runtimeTools | none |
| delegated child: author-test | the profile’s runtimeTools | `get_schema`, `list_examples`, `get_example`, `validate`, `experimental_evaluate`, `experimental_test_cases` |

### `tool-offer.json $defs/propose_edit`

ADR-0015: change only the package draft. Author only. Anchors must occur exactly once; every candidate, including undo, is validated before replacement.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `document` | yes | string (min length 1, max length 512) |  |
| `old_text` | yes | string (min length 1) |  |
| `new_text` | yes | string |  |

### `tool-offer.json $defs/propose_delete`

ADR-0015: change only the package draft. Author only. Anchors must occur exactly once; every candidate, including undo, is validated before replacement.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `document` | yes | string (min length 1, max length 512) |  |
| `old_text` | yes | string (min length 1) |  |

### `tool-offer.json $defs/propose_insert`

ADR-0015: change only the package draft. Author only. Anchors must occur exactly once; every candidate, including undo, is validated before replacement.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `document` | yes | string (min length 1, max length 512) |  |
| `after_anchor` | yes | string (min length 1) |  |
| `text` | yes | string |  |

### `tool-offer.json $defs/undo_edit`

ADR-0015: change only the package draft. Author only. Anchors must occur exactly once; every candidate, including undo, is validated before replacement.

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `document` | yes | string (min length 1, max length 512) |  |

### `tool-offer.json $defs/draftId`

The current package-owned document in the search/read_window id space; the suffix is its document id, never a file path.

Type: string (pattern `^draft:.+$`)

### `provenance.json $defs/edit`

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `type` | yes | enum `propose_edit`, `propose_delete`, `propose_insert`, `undo_edit` |  |
| `document` | yes | string (min length 1, max length 512) |  |
| `line` | yes | integer (min 1) |  |
| `bytes` | yes | integer (min 0) |  |
| `valid` | yes | const `true` |  |

### `provenance.json $defs/edits`

Ordered provenance of successful draft changes, including undo; the person and critic review the whole proposal.

Type: array of `$defs/edit`

## Reserved names and harness tools

### Context tool names

Names the host keeps for its own context tools; an offered tool that takes one ends the session (context/session.ts, contextualSession). read_window (agent#1) and search (agent#5) are the harness's own readers. load_tool (ADR-0006) is the harness's catalogue loader, offered only where the schema budget trips. load_skill and unload_skill (ADR-0009) are the harness's skill loaders, offered only where the run catalogues a skill. request_review (ADR-0010) is the harness's ask for a review, offered only under auto in the author's phase.

The package also holds a wider set, `HELD_NAMES`, that a tool with a source may not bear: the ceiling, the Runtime tools that stay off it, the context names above and `propose_pack`.

| Held name | Origin |
| --- | --- |
| `get_schema` | Runtime tool on the ceiling |
| `list_examples` | Runtime tool on the ceiling |
| `get_example` | Runtime tool on the ceiling |
| `validate` | Runtime tool on the ceiling |
| `experimental_evaluate` | Runtime tool on the ceiling |
| `experimental_test_cases` | Runtime tool on the ceiling |
| `test_conformance` | Runtime tool off the ceiling |
| `experimental_test_packs` | Runtime tool off the ceiling |
| `experimental_test_graphs` | Runtime tool off the ceiling |
| `get_pack` | Runtime tool off the ceiling |
| `list_packs` | Runtime tool off the ceiling |
| `list_context` | context tool name |
| `read_context` | context tool name |
| `read_window` | context tool name |
| `search` | context tool name |
| `update_plan` | context tool name |
| `complete_plan_step` | context tool name |
| `request_budget_increase` | context tool name |
| `load_tool` | context tool name |
| `remember` | context tool name |
| `propose_edit` | context tool name |
| `propose_delete` | context tool name |
| `propose_insert` | context tool name |
| `undo_edit` | context tool name |
| `load_skill` | context tool name |
| `unload_skill` | context tool name |
| `request_review` | context tool name |
| `propose_pack` | harness host tool |

The tools the harness itself serves:

| Tool | Constant | File | Schema |
| --- | --- | --- | --- |
| `propose_pack` | `PROPOSE_PACK_TOOL` | `engines/contract.ts` | `tool-offer.json $defs/proposePack` |
| `load_tool` | `LOAD_TOOL` | `toolSources.ts` | `tool-offer.json $defs/loadTool` |
| `load_skill` | `LOAD_SKILL` | `skills.ts` | `tool-offer.json $defs/loadSkill` |
| `unload_skill` | `UNLOAD_SKILL` | `skills.ts` | `tool-offer.json $defs/unloadSkill` |
| `delegate_tasks` | `DELEGATE_TOOL` | `delegationContract.ts` | `delegated-task.json $defs/request` |
| `read_window` | `READ_TOOL` | `context/reader.ts` | `tool-result.json $defs/readArguments` |
| `search` | `SEARCH_TOOL` | `context/search.ts` | `tool-result.json $defs/searchArguments` |

## Host tools

### A host tool’s declaration

A host tool's declaration (HostTool, without its execute function, which never crosses). Its schema is the host's, written in the subset every family's wire carries.

Open: a member the schema does not name is accepted.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `name` | yes | string |  |
| `description` | yes | string |  |
| `inputSchema` | yes | any |  |
| `effect` |  | enum `read`, `proposal`, `workflow`, `memory`, `plan` | Host-declared effect, never supplied by model arguments. |
| `interaction` |  | enum `question`, `delegation` | A tool the adapter handles itself. question (ask_user): the adapter emits user_question, pauses, and returns no answer of its own. delegation (delegate_tasks): the host's coordinator runs the batch; an engine that awaits a tool call (vercel) executes it in the run's step with no tool-call deadline and reports a tool_call and a tool_result, the children's findings its result (agent#14); an engine whose run cannot wait for one (codex) emits delegation_requested and ends its run. |
| `delegation` |  | enum `read`, `research` | The read-only capability this tool offers to a delegated child; absent means parent-only. |
| `contextPolicy` |  | object | Host-declared context retention (ContextToolPolicy), independent of topic, provider and action permission. immutable: the same arguments return the same value, so a read may be served from the read cache: the run's own, or a chat-scoped context's across the chat's runs (agent#8, tool-result.json#/$defs/readCacheKey); declare it only for a value that does not change for the same arguments while the chat lasts. reference: prefer this material in the bounded working summary. runtime: the result depends on the Runtime that serves it (its identity and version), so a chat's read cache keys it by the Runtime the host names for the run; every runtime tool is. chatRetain: false keeps this tool's results out of a chat-scoped context's ledger (agent#448): the result is retained in its own run's ledger and read there as before, but a later run of the chat has no index row for it, no read_window, read_context, list_context or search that reaches it, and no read-cache entry that serves it; absent or true, kept. A runtime tool's policy never carries it. A reader that does not know the member keeps the result. |
| `contextPolicy.immutable` |  | boolean |  |
| `contextPolicy.reference` |  | boolean |  |
| `contextPolicy.runtime` |  | boolean |  |
| `contextPolicy.chatRetain` |  | boolean |  |
| `presentation` |  | object | Host-owned presentation, frozen when the tool is offered. |
| `presentation.provider` | yes | string |  |
| `source` |  | `$defs/sourceRecord` | Where the tool comes from (ADR-0006), on a tool a source outside the host serves; absent on the host's own tools. On the offer it carries tool, the tool's own name at its source. |
| `effectClass` |  | `$defs/effectClass` |  |
| `approval` |  | enum `none`, `required` | Whether a call needs the person's approval before the host runs it (ADR-0006, ADR-0008): the host's approval policy (HostTool.approve, Go ApprovalPolicy) answers each call at once, $defs/approvalPolicy: allow runs it, refuse refuses it (the model reads a refused result and a guardrail says why), ask pauses the run (run-event.json#/$defs/approval_requested) until the person decides. A required tool without a policy answers ask. none: the call runs without asking, the host's declared decision. Default by effect class: none for read and propose (a proposal's approval is its review card), required for act. Read on a tool with a source; the host's own tools keep their own rules. ADR-0027 forbids lowering act approval to none; taxonomy determines the default. |
| `taxonomy` | yes | `tool-taxonomy.json` |  |
| `taxonomyLimit` |  | object |  |
| `taxonomyLimit.operations` |  | array of enum `discover`, `read`, `answer`, `check`, `transform`, `evaluate`, `propose`, `act`, `run`, `own-state`, `ask` |  |
| `taxonomyLimit.effects` |  | array of enum `pure`, `read`, `read-external`, `propose`, `act` |  |
| `annotations` |  | object |  |
| `annotations.readOnlyHint` | yes | boolean |  |
| `annotations.destructiveHint` | yes | boolean |  |
| `annotations.idempotentHint` | yes | boolean |  |
| `annotations.openWorldHint` | yes | boolean |  |

## Effect classes and approval

### Effect class of a tool with a source

Legacy execution compatibility projection read/propose/act; if supplied it must agree with mandatory owner taxonomy. Never a fallback or authority.

| Effect class | Default approval |
| --- | --- |
| `read` | `none` |
| `propose` | `none` |
| `act` | `required` |

### The approval policy’s answers

What the host's approval policy answers for one act call (ADR-0008; HostTool.approve, Go ApprovalPolicy), asked with the call (the wire name, the tool's own name, its source record, a copy of the arguments) and answered at once, never waiting for the person: allow, the call runs under its bounds; refuse, it is refused with a guardrail (reason approval refused) and never run; ask, the run pauses (approval_requested). An answer that is none of the three, or a policy that fails, is refuse.

## Tool sources

Kinds a host declares: `gateway`, `mcp`, `custom`; the record also carries `runtime` (the Runtime's own row) and `exchange` (a skill from a Judgment Exchange entry, see [skills.md](skills.md)). Trust classes: `first-party`, `connected`, `public`, `person`. A source's id matches `^[A-Za-z][A-Za-z0-9-]{0,23}$`; a wire name is at most 64 characters.

### The source record

Where a host tool comes from (ADR-0006). Declared by the host on each host tool a source outside the host serves; the package adds tool (the tool's own name at its source) on the offer, carries the record on the tool's tool_call and tool_result events (with receipt on a result where the host's answer gave one), and counts the source in the run report (provenance.json#/$defs/sourceFigures). gateway: a gateway connection the person configured (Databricks, Azure DevOps, Drive), which may give a receipt for each call; mcp: a public MCP server the host connected, whose approved descriptor snapshot (or explicit legacy tool list) is pinned by digest at connection time; custom: a tool the person created; exchange (ADR-0009): a skill whose bytes the host fetched from a Judgment Exchange entry, the entry's id and version the record's id and version, which a host tool may not declare. runtime is the Runtime's own row in the run report: its tools come through tools/list behind the gate, carry no declaration, and a host tool declared with kind runtime is refused. Either version or toolListDigest is present; mcp carries toolListDigest. Closed: the package refuses another member before any request (configuration).

Closed: a member the schema does not name is refused.

| Member | Required | Type | Description |
| --- | --- | --- | --- |
| `kind` | yes | enum `runtime`, `gateway`, `mcp`, `custom`, `exchange` |  |
| `id` | yes | string (pattern `^[A-Za-z][A-Za-z0-9-]{0,23}$`) | The source's name as the host names it (a connection, a server, the person's own tools): a letter, then letters, digits and hyphens, at most 24 characters. Every wire name of the source's tools begins with it. |
| `version` |  | string (min length 1, max length 64) | The source's version as the host knows it: a connection's revision, a server's version, a custom tool's revision. |
| `toolListDigest` |  | `$defs/toolListDigest` |  |
| `trust` | yes | enum `first-party`, `connected`, `public`, `person` | The trust class the host gives the source: first-party (the Runtime, and a source the host itself runs), connected (a connection the person configured with their own grants), public (a public server), person (a tool the person wrote). Reported, never a grant: whatever the class, the source's descriptions are untrusted text and its results data, and its tools are held to their effect class. |
| `identity` |  | `$defs/identity` |  |
| `identityDigest` |  | string (pattern `^sha256:[0-9a-f]{64}$`) | The package's pin of identity: sha256: then the SHA-256 of the canonical JSON of identity. It is set with the source's tool-list pin and compared with the identity the host reports before a call; a change withholds the source until the person re-approves it. |
| `tool` |  | string (min length 1, max length 128) | The tool's own name at its source, set by the package on the offer and the events from the declaration's name (the wire name is the offered tool's name). A declaration leaves it out. |
| `receipt` |  | string (min length 1, max length 128) | On a tool_result only: the receipt id the host's answer gave for this call (HostToolResult.receipt; a gateway connection's), at most 128 characters. |

Conditions beyond the members (if, anyOf) are in the schema file.

### Taxonomy migration and descriptor snapshots

All new source registrations require an approved taxonomy-bound toolListDigest, including gateway/custom declarations formerly admitted by version alone. The list pin binds name, description, inputSchema and taxonomy. Historical descriptor snapshots remain readable by the public descriptor helpers, bounded at 327680 bytes, but cannot be admitted because their captured descriptors omit owner taxonomy. Published Gateway v0.22.0-alpha.1 supplies producer taxonomy metadata; final Agent integrated verification and artifact pairing remain release gates. Local host strings never stand in for captured owner metadata. Historical record bytes and reader inventories remain unchanged.
