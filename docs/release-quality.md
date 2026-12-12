# Live release answer comparison

## v0.10.0 scope decision

For v0.10.0 only, the maintainer deferred the live comparison on 2026-10-24 to
an application-level comparison in the Desk lane. [Issue #169](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169)
remains open for the handoff and outstanding evidence; Desk acceptance and scheduling
are pending. Further Codex CLI replay work in this Agent release is paused.

The v0.10.0 release review and notes must state that **live answer quality was not
evaluated**. No completed live baseline/candidate comparison or attributable replay
cost is available. Offline tests and CLI feasibility diagnostics do not satisfy the
live comparison. All deterministic checks, dependency dispositions, independent
reviews and protected release requirements remain in force. This decision does not
waive the live prerequisite for later Agent releases.

A future Desk comparison must exercise the actual baseline and candidate application
harnesses with identical fixed inputs, explicitly selected model and effort, recorded
source/build identities, enforceable limits, final answers, provider-reported usage
and a maintainer answer-change decision. If it uses supported Codex CLI sign-in,
Codex manages authentication; session credentials must not be extracted or repurposed.
Subscription monetary cost is unavailable without attributable billing evidence.
The API runner described below retains its existing validation requirements; it does
not implement a Codex CLI transport or accept missing API cost evidence.

## v0.11.0 scope decision

For Agent v0.11.0 only, the maintainer [deferred the live comparison on 2026-10-26](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6421140155).
Issue #169 remains open without a milestone as an outstanding follow-up, not a blocking
Agent v0.11.0 release gate. Desk has [accepted the application-level comparison for its
v0.14.0 release](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6392626743),
tracked by [Desk #599](https://github.com/Judgment-Pack/judgment-pack-desk/issues/599);
its accepted requirements are unchanged.

This also defers the dependent live routed/unrouted comparison report in #172 from the
Agent v0.11.0 gate. Routing remains off by default, with no evidence-based recommendation
to enable auto routing. Release review and notes must disclose the maintainer's deferral:
no live comparison has passed, and no answer-quality, token-saving or monetary-cost result
is claimed.

All other implementation, privacy/security, regression, cross-language parity,
safeguard-removal, required CI, independent review and artifact-verification gates remain.
In particular, #207's actual capture/export correctness remains required. This decision
does not waive requirements for future Agent releases or change Desk's release gates.

## v0.12.0 scope decision

For Agent v0.12.0 only, the maintainer [deferred the live comparison on 2026-10-30](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6506875748),
as for v0.10.0 and v0.11.0. Issue #169 remains open without a milestone as an outstanding
follow-up, not a blocking Agent v0.12.0 release gate.

The reason: v0.12.0 changes boundaries and contracts, not prompts, routing or model
selection (receipt quarantine #242; run leases and effect-host fencing #223 and #253;
dialect inventory paging #243 and #252; the rehearse check sub-kind #241). The Desk's
application-level comparison for its v0.14.0 release, tracked by
[Desk #599](https://github.com/Judgment-Pack/judgment-pack-desk/issues/599), remains the
route.

Release review and notes must disclose the deferral: no live comparison has passed, and
no answer-quality, token-saving or monetary-cost result is claimed. Routing remains off
by default.

All other implementation, privacy/security, regression, cross-language parity,
safeguard-removal, required CI, independent review and artifact-verification gates
remain. This decision does not waive the live comparison for later Agent releases.

## v0.13.2 scope decision

For Agent v0.13.0 only, the maintainer [deferred the live comparison again on 2026-11-03](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6614430639),
as for v0.10.0, v0.11.0 and v0.12.0. The v0.13.0 tag was refused by the release evidence gate
([#332](https://github.com/Judgment-Pack/judgment-pack-agent/issues/332)) and never published, and
its content was to ship as v0.13.1. On 2026-11-04 the maintainer
[carried the deferral over to Agent v0.13.1 instead](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6629717633), with the same reasoning and the
corrections below. The v0.13.1 tag was refused too
([#336](https://github.com/Judgment-Pack/judgment-pack-agent/issues/336)) and never published, and
the same day the maintainer
[carried the deferral over to Agent v0.13.2 instead](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6636653965),
on unchanged terms; releases after v0.13.2 are not covered. So the deferral is for Agent v0.13.2
only. Issue #169 stays open on milestone v0.14.0, and is not a blocking Agent v0.13.2 release
gate.

The reason: v0.13.0 changes model-visible text only for hosts that use its new features
(run-owned jobs, cancel and abandon, goal commands, and the framing of `list_context` and
enrollment). Apart from the changes the upgrade guide states for every host (each section names its own), among them chat snapshot 2 with its one cold cache (#271), #328's refusal to resume a `complete` head, and, in Go, checkpoint 5 and event 3 (report 3 at its end) for a call held for approval whose arguments cannot say the model's text (#275), a host using none of them sees v0.12.0's behaviour. The decision's
reason said the pre-release review confirmed v0.12.0's bytes for such a host without these exceptions: its
comparison used no stored chat and no held call whose arguments the parsed form cannot say. The maintainer's
[correction of 2026-11-03](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6615531794)
states the exception, a [further correction](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6616419212)
adds the Go approval records, and a [last correction](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-6617403657) says the list is not exhaustive: each
section of the upgrade guide names the changes it makes for every host. All three leave the decision
unchanged. The earlier reason ("not prompts") no longer holds for feature
users, so it is not reused. The Desk's application-level comparison for its v0.14.0 release,
tracked by [Desk #599](https://github.com/Judgment-Pack/judgment-pack-desk/issues/599), remains
the route.

Release review and notes must disclose that no live comparison has passed and no
answer-quality, token-saving or monetary-cost result is claimed, that the release changes
model-visible text for feature users, and that routing remains off by default.

All other implementation, privacy and security, regression, cross-language parity,
safeguard-removal, required CI, review and artifact-verification gates remain. This decision
does not waive the comparison for later Agent releases.

## v0.15.0 scope decision

No v0.14.0 was tagged: its milestone was folded into v0.15.0, which is the first release after v0.13.2.
The v0.13.2 deferral covers Agent v0.13.2 only; releases after it are not covered. On 2026-11-23 the
release owner [decided](https://github.com/Judgment-Pack/judgment-pack-agent/issues/169#issuecomment-7108103495)
that v0.15.0 ships without the evaluation corpus replay as a release gate, under its standing
authority for routine release decisions. The maintainer was told and can reverse it before the tag.
Issue #169 is open and moves to milestone v0.16.0.

v0.15.0 changes model-visible text in the features below. Successor runs and question-wait
continuations are new in this release; the other changes reach every host that uses those features.
Each section of the [upgrade guide](upgrade/v0.15.0.md) names its own changes:

- **The approved result on the durable agent wire** (#309, #317). The request after the person's
  decision carries the approved call's result in the continuation's data block, which now ends with
  `decidedAt`; before, the recorded request was sent again. A recovered invocation that does not
  carry the response's newest continuation gets a fresh request instead of a re-send.
- **Source schemas** (#308). A source past the bounds on the words its schemas keep as written is
  offered as catalogue entries, and its schemas reach the model only in `load_tool`'s answer, framed
  as data. An `enum` or `const` holding a lone surrogate is dropped with a guardrail, as is a
  `description`, a `required` entry or a map of names holding one (#357), and the
  refusal of a call missing a `required` member names the entry by its place, not its text.
- **Redacted forms** (#343, #352, #367). Under redaction on store, a durable run gives the model the
  form the record guard leaves of a host or Runtime call's result, a Runtime read, a chat entry read
  by id, a search's matches, a handoff's answer and continuation, and a call's failure detail.
- **Rehearsed evaluations** (#344). The critic and an author-test child read the Runtime's
  evaluation where they used to read the refusal.
- **Question answers** (#340, #341). A claimed question wait's continuation and a successor run's
  first request carry one fixed line, which begins "QUESTION ANSWERED:", and one data block with
  the answer.
- **Delegated runs and admission reads** (#373, ADR-0030). A host reaches these only by pinning an
  ES256 key, binding a chain to a scope identifier or naming admission read version "2"; at version
  "1", the default, the reads are unchanged byte for byte.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default. The release notes say so.

## v0.15.1 scope decision

v0.15.1 is a patch release of one change, the gateway receipt verifier (#392, PR #393). It changes
no prompt, data block, guardrail line or other model-visible text, and no record a model reads: a
receipt that verifies yields the same result as before, and one that does not is withheld as before.
The evaluation corpus replay therefore compares nothing this release changed, and v0.15.1 ships
without it as a release gate, under the release owner's standing authority for routine release
decisions. The maintainer can reverse this before the tag. Issue #169 stays on milestone v0.16.0.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## v0.16.0 scope decision

v0.16.0 is a release of one change, the descriptor provenance pin in the gateway receipt verifier
(#396, PR #397). It changes no prompt, data block, guardrail line or other model-visible text, and
no record a model reads: with no pin a receipt is read as in v0.15.1, and with one a receipt that
does not name the run's approved pair is withheld as any receipt that fails to verify is. The
evaluation corpus replay therefore compares nothing this release changed, and v0.16.0 ships
without it as a release gate, under the release owner's standing authority for routine release
decisions. The maintainer can reverse this before the tag. Issue #169 and the other open issues
of the milestone move to milestone v0.17.0.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## API runner and general release requirement

Issue #169 adds a release-review tool separate from ADR-0022's deterministic offline
replay. It compares public final answer text from two real release builds through the
Vercel engine, using the same explicitly named OpenAI-compatible model and a fixed
slice of two model corpus entries. The agent-capability corpus entry is outside this
slice. The corpus's original request bodies are empty placeholders: the reviewed
`quality/release-slice.json` supplies public prompts and pins every corpus file by digest.
This is a small answer-change signal, not a semantic quality score or full adapter suite.

`quality/release-config.proposed.json` is an **unapproved proposal**. It deliberately
fails validation. “Use our policy” supplies no numeric budget or change threshold.
A maintainer must authorize a concrete local configuration with the exact model,
HTTPS provider endpoint, provider API-key environment variable name, confirmed rates,
previous release tag/commit and final candidate commit. Never use Codex session
credentials or infer provider access from a subscription. The previous release's
package version must match its tag. Both checkouts must be clean at their exact commits.
The runner configures the public harness host with fixed English instructions, no project
brief or memory, an in-memory corpus runtime and a synthetic relay session. That session
is never a provider credential; only the separately bounded provider transport receives
the explicitly configured API key. File, image and external runtime capabilities refuse.
Build each with its own lockfile before running; the report identifies the complete
built `dist` tree by digest. This records local build identity, not an attestation that
an untrusted build is authentic.

The proposed limits are four calls per case per version, 32,768 input tokens and 512
output tokens per call, 532,480 tokens across both versions (16 calls maximum), USD 1
maximum, and changed-answer share threshold zero. Input bounds use complete serialized
text/tool request UTF-8 bytes plus 1,024 framing tokens, deliberately conservative for
byte-based text tokenizers. Use only a provider/model whose text tokenizer and billing
accept this upper bound; no image/audio/file inputs are accepted. Models with a different
bound require a reviewed change before use. Each send reserves the full per-call token
and USD allowance from the remaining **global** budget. A lower authorized budget may
stop the replay incomplete before the maximum number of calls; no partial pass is possible.
No automatic retries occur. Responses have byte and time limits. Unexpected model,
non-success/non-tool finish, missing/invalid usage, out-of-scope tools, missing fixture
reads or engine errors refuse evidence. Provider errors expose no raw response or credentials.

Rates are integer nanodollars per token: a published price of USD 1 per million tokens
is 1,000 nanodollars per token. Record separate input, cached input and output rates,
including all billable completion/reasoning tokens in the provider's completion total.
Only cached input and reasoning output detail counts are supported; all detail counts
must be nonnegative safe integers, with cached input at most prompt tokens and reasoning
at most completion tokens. Explicit audio and prediction detail counts must be zero.
Unknown detail names and malformed detail objects are refused, including unknown
zero-valued classes. Cost is exact rate-derived USD for provider
reported tokens; invoice credits, discounts, taxes and unrelated provider charges are
outside this figure. The report states each call's usage and cost, total tokens, total USD,
model, bounds and threshold. A failed request may have incurred unknown
charges: its incomplete artifact preserves known usage and marks uncertain attempts. An abruptly
terminated process can leave only the initial incomplete marker; recover billing from the
provider before any rerun.
Never describe it as a complete run or zero-cost evidence.

From the repository root, with Node 22 and explicit credentials in the configured
variable, run:

```sh
node scripts/release-quality.mjs run CONFIG SLICE PRIOR_CHECKOUT CANDIDATE_CHECKOUT REPORT
node scripts/release-quality.mjs validate CONFIG REPORT
```

The report path must be new. Both commands return 0 for a complete comparison within the
threshold, 2 when a complete comparison requires a maintainer decision, and 1 for invalid
or incomplete evidence. Validation needs the intended concrete configuration; it recomputes
scope, changes, token totals and cost, and rejects offline fixtures. It does not independently
attest that a provider was contacted; retain the trusted runner's original artifact.

Above the threshold, review every recorded prior/candidate answer pair and record the
maintainer's decision in the release review. Exact text changes include harmless wording
variation. The report retains only final host-visible messages after the engine's output
guard, never raw provider responses, credentials, private reasoning or tool transcripts.
The fixed inputs/tool fixtures are public and synthetic; never substitute private prompts.
Review the report for publication before attaching it.

Attach the validated live report and configuration, exact release identities, and the
threshold decision to the release review. State its **actual** total USD and tokens in the
release notes, with the model, slice digest and rate assumptions. Tooling tests and
`provenance: offline-test` reports do not meet this release prerequisite. If provider
configuration/spend approval is absent, record the missing prerequisite and leave #169
acceptance incomplete. No per-run live cost has been established by the proposal itself.

## v0.16.1 scope decision

v0.16.1 is a release of one fix, the customer statement in the gateway receipt verifier (#401).
It changes no prompt, data block, guardrail line or other model-visible text, and no record a
model reads: a receipt that verified under v0.16.0 verifies the same way, and a customer
binding's receipt, which never verified, verifies under a pin marked for it. The evaluation corpus
replay therefore compares nothing this release changed, and v0.16.1 ships without it as a release
gate, under the release owner's standing authority for routine release decisions. The maintainer
can reverse this before the tag. Issue #169 stays on milestone v0.17.0.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## v0.16.2 scope decision

v0.16.2 is a release of one fix: a failed model call is reported as the run's own failure, not as
a storage failure (#407). It changes no prompt, data block, guardrail line or other model-visible
text, and no record a model reads. The checkpoint is written as before; only the failure event a
host receives after a model call fails with its outcome unknown changes, from
`{source: "storage", code: "cancelled"}` to the model's own failure. The evaluation corpus replay
therefore compares nothing this release changed, and v0.16.2 ships without it as a release gate,
under the release owner's standing authority for routine release decisions. The maintainer can
reverse this before the tag. Issue #169 stays on milestone v0.17.0.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## v0.17.0 scope decision

v0.17.0 adds two opt-in run options, a neutral persona (#412) and leaving out built-in tool
families (#413), and makes the record guard scan only what changed (#415). With neither option set,
a run sends the same system text and the same tool offer as v0.16.2, byte for byte; tests in both
languages hold the default text to v0.16.2's. The record guard change alters no stored record. The
evaluation corpus replay therefore compares nothing this release changed for a host on the
defaults, and v0.17.0 ships without it as a release gate, under the release owner's standing
authority for routine release decisions. A host that sets the options changes its own prompt and
owns that comparison. The maintainer can reverse this before the tag. Issue #169 moves to milestone
v0.18.0.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## v0.18.0 scope decision

v0.18.0 adds one opt-in family to `LeaveOutTools` (`history`, #430) and optional route label
descriptions (#426), raises the route classifier's caps (#425), and otherwise makes the two
languages agree and fixes review findings. With no new option set, no label description and no
source schema holding a lone surrogate, a run sends the same system text and the same tool offer as
v0.17.0, byte for byte, and a classifier without descriptions sends v0.17.0's request; contract
vectors in both languages hold that request. The evaluation corpus replay therefore compares
nothing this release changed for a host on the defaults, and v0.18.0 ships without it as a release
gate, under the release owner's standing authority for routine release decisions. A host that sets
the new options or descriptions changes its own prompt and owns that comparison. The maintainer can
reverse this before the tag. Issue #169 is on milestone v0.19.0.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## v0.19.0 scope decision

v0.19.0 ships the release-review corpus comparison tooling (#169, `scripts/release-review.mjs`), but
no live corpus comparison ran for this release. The maintainer decided to build the tooling and
defer the live run until a model and a budget are named. The step is built and tested offline on
scripted models, and v0.19.0 ships without a live comparison as a release gate. The maintainer can
reverse this before the tag. Issue #169 stays open for the live run.

What v0.19.0 adds is opt-in: host hooks (#375), the `guardrail.callId` policy member (#391),
`delegation.childTimeLimit` (#304), `budget.toolCallsPerResponse` (#445), the route classifier's
`reasoning` (#446) and `model` (#456), `routing.skillScope` (#447), `ToolContextPolicy.ChatRetain`
(#448), reader names in `LeaveOutTools` (#449), the optional `ToolSource.descriptor` (#377), and Go's
reading of ES256 principals and scope-bound chains (#379). With none of them set, a run sends the
same requests and writes the same records as v0.18.0.

Some defaults did change. An error answer with an empty or non-JSON body under a run store keeps its
status class (#455). A tool-call number that overflows a double is refused on every engine, and a
Gemini call through the `vercel` engine that held one is refused instead of run with `null`
(#461, #286, #469). A stopped writer returns the cancelled failure in TypeScript (#437). Go refuses a
route member name that is not written exactly (#444). A spent child time limit now fails the child's
task and not the run (#304), and a left-out history reader no longer widens a decided route (#449).
The Vercel relay reads multi-line SSE events as the specification does (#468). A host on the defaults
meets these changes; the [upgrade guide](upgrade/v0.19.0.md) lists them.

No live comparison has passed for this release, and no answer-quality, token-saving or
monetary-cost result is claimed. Routing remains off by default.

## The release-review step (#169, from v0.19.0)

`scripts/release-review.mjs` is the step a release review runs on a release candidate. It replays the
fixed slice (`quality/release-slice.json`, the two model corpus entries, each pinned by digest) on the
candidate through the Vercel engine, compares the candidate's final answers with the **recorded
outcomes** of the previous release, and writes a report. Only the candidate is replayed live: the
previous release is a file (the baseline), which the previous review wrote. It reuses the bounded
transport, replay and identity checks of `scripts/release-quality.mjs`, whose two-checkout comparison
above stays as it was. The one driver is Node, because the replay it calls (`runOnModelEngine`, the
model engine's scripted seam) is TypeScript; the Go replay (`harness-check corpus`) is the
deterministic ADR-0022 replay and has no seam for a live model, so a Go driver would have called
nothing. It changes nothing under `packages/harness` or `go/`. Like the tool above, it never reads
Codex session credentials and never infers provider access from a subscription.

### Run it

```sh
node scripts/release-review.mjs run CONFIG SLICE CANDIDATE_CHECKOUT BASELINE REPORT NEXT_BASELINE [--threshold N]
node scripts/release-review.mjs record CONFIG SLICE CHECKOUT BASELINE_OUT
node scripts/release-review.mjs validate CONFIG REPORT [--threshold N]
```

- `run` replays the candidate and writes `REPORT` and, from the candidate's own answers,
  `NEXT_BASELINE`, which the following release's review takes as its `BASELINE`. Both paths must be new
  and must be two different paths.
- `record` replays one checkout (the previous release, at `priorCommit` and `priorRef`) and writes its
  baseline. It is needed only once, for a release whose predecessor wrote no baseline.
- `validate` rebuilds a report's derived members from its rows and the exact configuration and refuses
  any report that is not a live one.
- `--threshold N` sets the change threshold over the file's `changeThreshold`. A threshold is a share
  from 0 to 1 and must come from one of the two.

`CONFIG` is a closed `release-review-config` (`quality/release-review.proposed.json` is an
**unapproved template**; it fails validation on purpose). Besides the endpoint, the credential's
environment variable name, the previous release's tag and commit, `priorArtifactSha256` (the digest of
the previous release's built `dist` tree, as that release's own baseline or report records it), the
candidate's commit and the slice digest, it states:

- `model` and `effort` (`off`, `low`, `medium`, `high` or `ultra`): the replay's model and thinking
  effort, put on every request and recorded in the baseline and the report;
- the budget: `maxTotalTokens` for the whole run (at most 266,240, the ceiling of eight calls), and per
  call `maxCallsPerCase` (at most 4), `maxInputTokens` (at most 32,768) and `maxOutputTokens` (at most 512);
- `changeThreshold`.

With the model, the effort, the budget or the threshold missing, the step refuses to run: it reads no
credential and sends nothing. So it does with a baseline recorded for another slice (a different slice
digest or case list), under another model or effort, from a release other than `priorCommit`, whose
package version is not `priorRef`'s, whose built artifact is not `priorArtifactSha256`, or whose content
does not match its digest (below); and with a checkout that is not clean at the stated commit. The
baseline is checked **before** the credential is read, so a refused baseline reads none. Each send reserves its full per-call allowance
from `maxTotalTokens` first. There are no retries. Any failure from the first send on (a provider exchange that failed, a release
that changed during the replay, a report that does not validate, a file that could not be written) leaves
`REPORT` as a `release-review-incomplete` record with the usage known so far (one row per call sent, and
the calls, the calls without usage and the reported tokens), never the bare `started` marker, and no
release evidence. A report written before a later file failed is replaced by that record.

### Exit codes and the threshold

`run` and `validate` exit 0 when the share of changed answers is **at or below** the threshold, 2 when
it is **above** it, and 1 when the configuration, the baseline, the evidence or the provider exchange is
refused. A case changed when its final host-visible messages differ at all, so wording variation counts;
the threshold is the maintainer's to set for that reason. Above it, the report's `forDecision` lists
each changed case by id with the baseline's and the candidate's answers, and the maintainer's decision
on them goes in the release review.

### The baseline

`quality/release-baseline.schema.json` is the closed schema of a `release-review-baseline`, version 1:

- `slice`: the SHA-256 of the slice file and its case ids in order;
- `replay`: the `model` and `effort` the answers were obtained under;
- `source`: the release's `commit`, package `version` and `artifactSha256`, the digest of its built `dist` tree;
- `outcomes`: per case its `id`, its `answers` (every final host-visible message, after the output
  guard) and its `usage`, one row per provider call;
- `bodySha256`: the SHA-256 over the canonical JSON (members sorted, no whitespace) of `slice`, `replay`,
  `source` and `outcomes`. The reader recomputes it and refuses a baseline that differs, so an answer, a
  usage row or an identity cannot be changed, and outcomes cannot be taken from another release, without
  the digest changing. It is a check on the file, not a signature: whoever can write the file can write
  its digest, which is why the review also holds the baseline to the configuration (its commit, its tag
  and its built-artifact digest are the previous release's).

A baseline written before this member existed has none and is refused. v0.19.0 is the first release to
write baselines, and the repository holds none, so there is nothing to migrate; record one again with
`record`.

A usage row is `{input, output, cached}` as the provider reported it, or `{absent: true}` where the
provider sent no usage. It is never estimated and never a zero. Unlike the older comparison, which
refuses a response without usage, this step keeps the call, counts its whole allowance against the
budget, and reports the usage as absent; a usage object that is present but malformed is still refused.
This schema sits beside the slice, not under `contract/schemas/`, because it describes release tooling,
not a record that crosses between a host and an adapter, as the older comparison's report does.

### The report

A `release-review-report`, version 1, holds:

- `provenance` (only `live` is evidence), `configSha256`, and the `replay` model, effort and budget as stated;
- `threshold`, `slice`, and `identities` of the `baseline` and the `candidate`, each the source commit, version and build digest;
- `rows`: per case `id`, `changed`, the baseline's `answers` and the candidate's `answers` with its `usage` rows;
- `changed`, `share`, `changedIds`, `status` (`within-threshold` or `decision-required`) and `forDecision`;
- `usage`: calls, `absentCalls`, and the input, output, cached and total tokens **the provider reported**
  for this run, each `null` where no call reported usage. With any call absent, `complete` is false and
  the totals are a lower bound. The baseline's own usage stays in the baseline.

The report is a record of public synthetic fixtures; review it for publication before attaching it.

### Cost per run

A run's tokens are the number of provider calls times the average request plus the average answer
tokens of a call:

> calls × (average request tokens + average answer tokens)

For the default slice, the corpus fixtures record three model calls (one for `model-policy-refusal`, two
for `model-recorded-tool-result`), each with `prompt_tokens` 1 and `completion_tokens` 1. That gives
3 × (1 + 1) = **6 tokens** for one replay: the candidate's, and the same again for a `record` of a
previous release. This is an estimate from recorded token counts, not a measured live cost, and it is
a floor. The fixtures' counts are the placeholders of scripted responses, and a live request carries the
engine's system text and tool offer, so a live run uses more. What bounds a run is the budget the
maintainer states: at the largest bounds, 2 cases × 4 calls × (32,768 + 512) = 266,240 tokens. The step
states no monetary cost: the report carries tokens as the provider reported them, and money needs the
provider's rates and billing evidence.

### v0.19.0

The step is built and tested offline on scripted models; **v0.19.0 did not run it live**. The live run
waits until the maintainer names a model and a budget. v0.19.0's release review and notes say that no
live comparison ran, and no answer-quality, token-saving or cost result is claimed. Issue #169 stays
open for that run.
