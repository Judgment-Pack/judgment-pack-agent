# Trusted CI evidence at release

A release takes the evidence main CI and the full mutation table already produced at the exact
release commit (for the table, or at an ancestor of it with the affected rows since:
[the ancestor route](#the-ancestor-route-400)), instead of running them again, and refuses when that
evidence is missing, partial, stale, unreadable or different. The gate is the devkit's
[release evidence gate](https://github.com/Judgment-Pack/judgment-pack-devkit/blob/v0.16.1/docs/ci-evidence.md),
vendored unchanged from devkit v0.16.1 as `scripts/dev/release_evidence.py` (line 2 names the kit
file and release), with this repository's configuration in
[`.github/ci-evidence.json`](../.github/ci-evidence.json), schema 2. The kit's document is the
contract; this one records what the agent configures, why, and what changed.

History: agent #213 adopted an early form of the gate as `scripts/dev/ci_evidence.py` (schema 1),
which the agent kept as its own verifier. Agent #239 and #240 move the agent to the shared gate at
v0.13.0, adopting its reported runner identity
([devkit #59](https://github.com/Judgment-Pack/judgment-pack-devkit/issues/59)) and its
pull-request-to-branch reuse ([devkit #60](https://github.com/Judgment-Pack/judgment-pack-devkit/issues/60)).
Devkit v0.14.0 follows: at v0.13.0 every live plan on `main` decided
`fresh: reuse-unavailable: KeyError`, because the kit's pinned API version no longer returns
`merge_commit_sha`, so every check ran. That failed closed. v0.14.0 binds the merge to the pull
request timeline's `merged` event
([devkit #70](https://github.com/Judgment-Pack/judgment-pack-devkit/issues/70)).
`scripts/dev/ci_evidence.py` is removed. Devkit v0.15.0 adds the `release-os` compare mode
([devkit #79](https://github.com/Judgment-Pack/judgment-pack-devkit/issues/79)), which the mutation
table's profile takes since agent #332, and the CI jobs' profiles since #336
([Runner identity](#runner-identity-239)). Devkit v0.16.0 adds the ancestor route and the delta run's
capture, which the mutation table takes since agent #400 ([the ancestor route](#the-ancestor-route-400)).

## Why the shared gate, not a port

The alternative was to port the reported identity and the reuse rules into the agent's own
verifier. That would be a second copy of about six hundred lines of binding logic (the identity
manifest, the actions reader, the merged pull request's binding, the plan, the readmission), to be
reviewed again here and kept in step with every kit release by hand: the duplication #240 is about.
The shared gate is a superset of what the agent's verifier checked, and every guarantee of the
agent's gate is held either by the gate's own contract or by this repository's configuration:

| Guarantee of the agent's gate | Held by |
| --- | --- |
| Exact source: this repository, the release commit, no tree-equivalent commit | the gate's contract (`run-sha`, `evidence-identity`, `input-identity`); inputs are git object ids at the commit |
| Latest attempt, never an older green one | the gate's selection (`run-newer-failed`, `run-unfinished`, `run-race`, `attempt-changed`, `latest-changed`, `final-latest-changed`) |
| Coverage: every job and matrix leg, every check, the PR-only job skipped | `workflows.*.jobs`, `checks`, `setup`, `skipped_jobs` |
| Freshness: 48 hours from the selected attempt's start | `max_age_hours: 48`; the reused pull request run is held to it too |
| Advisory: only `dependency-audit-live` may be skipped, which proves nothing about advisories | `optional_skips`; the live query stays fresh (below) |
| Mutation: every full shard of a dispatch run on main at the commit | the `mutation` workflow's jobs, one per shard, and its `events` |
| Approval, provenance, the paired Go tag | unchanged jobs of `release.yml`, outside the gate; named in `fresh_at_release` |
| The runner and tools, resolved again on the release runner | only in part since #332 (the table's `mutation` profile) and #336 (the CI jobs' `base` and `check`): every profile is `compare: release-os`, with the reported identity; its image name, platform and OS release are resolved again, every tool it records is pinned, and its image version is recorded and not compared |

Where the shared gate differs, it is stricter, with two exceptions named here. Stricter: the
workflow `name:` and the jobs' workflow name are bound; every job's labels and hosted-runner group;
the default branch is read from the API; every run at the commit on main is scanned whatever its
trigger (a newer failed nightly mutation run refuses); every `uses:` must be pinned. The exception
is the selection rule: the agent's verifier selected the run created last, the gate selects the run
whose latest attempt started last. A re-run of an older run is therefore the newest attempt, and an
earlier failed run does not block it; any run whose attempt started after the selected one and did
not succeed still refuses. This is the shared contract's definition of the newest attempt, and it
is what makes its fresh route (re-run all jobs of the main run) work. The second exception is the
maintainer's choice on #332 and #336: the table's shards, and since #336 the CI jobs, are no longer
held to the release runner's image version, and their tools are held to pins instead of being
resolved again on the release runner ([Runner identity](#runner-identity-239)).

The v0.11.0 runner image exception is not carried over: the configuration had already dropped it,
the gate has no such member, and the
[approval record](security/v011-runner-image-exception.md) stays as the history of v0.11.0.

## Runner identity (#239)

The organisation uses standard GitHub-hosted runners (the maintainer's decision on devkit #59).
A label such as `ubuntu-latest` is an address that GitHub moves to newer images; a standard runner
cannot be pinned to an image version. Every job therefore records the image identity its runner
**reports**, and the gate compares those reports. This is a reported image identity, **not a
pinned VM image**: nothing here chooses, holds or attests the machine a job runs on.

- `.github/runner-identity.json` is the kit's manifest, revision 1, vendored unchanged and pinned
  by SHA-256 in the configuration's `identity` member.
- Every profile (`base` for `contract`, `check` for the `check`, `go-race-a`, `go-race-b`, `go-race-c` and `go-race-d` jobs, `mutation` for
  the shards) is variant `linux-x64`,
  pins `ImageOS` `ubuntu26` and records its tools.
- Every profile compares `release-os`: `mutation` since #332
  ([below](#the-tables-shards-compare-release-os-332)), `base` and `check` since #336
  ([below](#the-ci-jobs-compare-release-os-336)). Each job's image name, platform and OS-release
  digest must be what the release runner resolves, and every tool the job records must equal its
  profile's pin; its image version is recorded and compared with nothing. The release's
  `CI at the tag` job resolves each profile's image name, platform and OS-release digest on its own
  runner, and no tool.
- Every `uses:` of `ci.yml`, `mutation.yml` and `release.yml` is pinned to a full commit, and the
  producers and the consumer use the same pin of each action.
- What the identity does not cover, as the kit states: the inner `uses:` of remote composite actions
  and reusable workflows, and container or service images. The agent's workflows use none of the
  latter.

When the hosted image rolls between the CI run and the release, or between the jobs of main CI's
run or of the table, the jobs stand where they report the release runner's OS release and platform
and their pinned tools, whatever image version each drew. A job that reports another OS-release
digest than the release runner, or a tool that is not its pin, refuses (`runtime-identity`), and is
never revalidated: the agent does not opt in to revalidation, because its `check` job does work
outside the check list (the Desk and Gateway checkouts) and its mutation shards are not the check
list. For another OS release the fresh route below applies, or a new release once the label serves
one OS release again. A tool that is not its pin is not an image roll: each job installs its tools
itself, at the releases the workflows name, so a re-run installs the same tool again. Main CI
therefore compares each job's recorded tools with its pins right after the capture ([#338](#main-ci-compares-the-recorded-tools-with-their-pins-338)), and a
tool that differs is fixed on main, in a new version. When `ubuntu-latest` moves to another OS release, capture refuses on the next main run
(`runner-platform`) and the `ImageOS` pin moves in a reviewed change. GitHub patches and retires
hosted images; nothing here freezes one.

### The table's shards compare `release-os` (#332)

The `v0.13.0` tag at `e8436e2` was refused twice at `CI at the tag` with `runtime-identity`. GitHub
was rolling the hosted image out in stages: re-run at the commit, the 28 shards landed on three image
versions (21, 6 and 1 shards), and the shard on the oldest image also reported another Node release.
Under `release-runner` every shard must report the release runner's image version, so while a roll
lasts a 28-shard table almost never passes, and a re-run draws the images again. `pins` does not
help: under the identity policy its jobs must report one image version between them
(`identity-changed`). The maintainer chose the kit's
[`release-os` mode](https://github.com/Judgment-Pack/judgment-pack-devkit/blob/v0.15.0/docs/ci-evidence.md#the-release-os-mode)
for the `mutation` profile alone.

- **What it holds.** Each shard's `node` and `npm` must equal the pins, `v22.23.4` and `10.9.9`.
  The `CI at the tag` job resolves the profile's image name (`ImageOS`), `RUNNER_OS`, `RUNNER_ARCH`
  and the digest of `/etc/os-release` on its own runner before it reads any evidence, and every
  shard must have reported exactly those. A shard of another image name, OS or architecture
  refuses `identity-unexpected`; another OS-release digest, or a `node` or `npm` that is not its
  pin, refuses `runtime-identity`. Neither is revalidated. The shards must also agree among
  themselves (`identity-changed`), a backstop that the per-shard checks reach first.
- **What it records.** Each shard's image version stays in its evidence, and the decision record's
  `linux-x64/mutation` group holds them (`image_versions`) beside what the release runner resolved
  (`release_runner`). The image version is compared with nothing: not with the release runner, and
  not between shards.
- **One exact Node release.** `dev.json` names it (`toolchains.node.version`, `22.23.4`), and every
  workflow that sets up Node reads it from there: `ci.yml`, `mutation.yml`, `release.yml` (the
  `Package` job, and the `CI at the tag` job until #336) and `dependency-audit.yml`. So every shard installs that release,
  and the npm it bundles, whatever Node its image already holds. With `22`, the shard on the oldest
  image reported `v22.23.3`. The pins are what main CI's `check` job (run 41757278975) and 27 of the
  table's 28 shards (run 41757326630, attempt 2) reported at `e8436e2`; the 28th reported the same
  npm. A change of `toolchains.node.version` moves the `node` pin with it, and the `npm` pin to the
  npm that release bundles, in the same change: `tests/test_release_evidence.py` holds `dev.json`,
  every workflow's Node and the `node` pin to one release, and the `npm` pin to its literal value.
- **What it gives up.** The shards may run on different image patch versions of one OS release,
  with different preinstalled software outside the pinned tools: a system package, a library, or
  `git`, which lists the files a shard copies. Only `node` and `npm` are bound, and only to their
  pins; everything else on the image may differ between the shards, and from the release runner.
  The release runner does not run `node` or `npm` for this profile, so nothing shows that it could
  reproduce the shards. The shards are evidence that each row's mutant is caught by the tests, run
  under those tools with the dependencies `package-lock.json` locks, and not evidence of the release
  bytes, which the `Package` job builds again.
- **The check jobs.** #332 left `contract`, `check` and the race jobs on `release-runner`, held to
  the release runner's whole identity, image version included. Since #336 they compare `release-os`
  too ([below](#the-ci-jobs-compare-release-os-336)).

### The CI jobs compare `release-os` (#336)

The `v0.13.1` tag at `1c60cdc` was refused at `CI at the tag` (release run 41859236684) with
`runtime-identity`: `check: differs from this runner in ['ImageVersion', 'python']`. Main CI's
`check` job at the commit (run 41836158895) reported image `20261101.186.1` and Python `3.12.16`;
the release runner, the `contract` job and the race jobs reported `20261026.180.1` and Python
`3.12.15`. The OS-release digest was the same on both images, and the table's shards passed their
part of the check. GitHub was still rolling the image out in stages, and a sample of the
organisation's jobs that day landed about two thirds on the older image and one third on the newer.
Under `release-runner` the five CI jobs and the release runner must all draw one image version,
which seldom happens while a roll lasts, and a re-run draws the images again: #332's cause, under
the CI jobs. `dev.json` asked for Python `3.12`, so the Python patch release followed each image's
tool cache: the second difference. The maintainer chose
([#336](https://github.com/Judgment-Pack/judgment-pack-agent/issues/336)) to move `base` and `check`
to `release-os`, with a pin for every tool they record, and to pin Python to one exact release.

- **What it holds.** As for the shards: each job's image name, platform and OS-release digest must
  be what the release runner resolves, and every tool it records must equal its pin. Another image
  name, OS or architecture refuses `identity-unexpected`; another OS-release digest, or a tool that
  is not its pin, refuses `runtime-identity`. Neither is revalidated. The pins are what main CI's
  jobs reported at `1c60cdc` (run 41836158895): `node`, `npm` and `go` every job, and `python` and
  `python-packages` the `check` job, the one whose image held `3.12.16`.

  | Profile | Tool | Pin |
  | --- | --- | --- |
  | `base` (`contract`) | `python` | `Python 3.12.16` |
  | `check` (`check`, the race jobs) | `node` | `v22.23.4`, `dev.json`'s exact release |
  | | `npm` | `10.9.9`, the npm that Node release bundles |
  | | `go` | `go version go1.26.11 linux/amd64`, `dev.json`'s exact release |
  | | `python` | `Python 3.12.16`, the virtual environment's interpreter |
  | | `python-packages` | the virtual environment: `requirements-dev.txt`'s exact pins and `pip` `25.0.1`, the pip that Python release bundles, as the tool's command prints them |

- **What it records.** Each job's image version stays in its evidence, and the decision record's
  `linux-x64/base` and `linux-x64/check` groups hold them (`image_versions`) beside what the release
  runner resolved (`release_runner`), as the `mutation` group does. The image version is compared
  with nothing.
- **One exact Python release, pinned in the workflows.** The kit takes only a major.minor Python
  version in `dev.json`: its schema's pattern for `toolchains.python.version` is `^3\.[0-9]+$`, and
  `check.sh` and `jpdev` choose the interpreter that makes the virtual environment by it
  (`python3.N`), so `3.12.16` there fails setup. `dev.json` therefore stays at `3.12`, and the exact
  release is pinned in the workflows instead
  ([decision](https://github.com/Judgment-Pack/judgment-pack-agent/issues/336#issuecomment-6635091203)):
  every `actions/setup-python` step asks for `3.12.16` as a literal, in `ci.yml` (`contract`,
  `check` and the race jobs), `release.yml` (`CI at the tag`) and `dependency-audit.yml`. In CI,
  `check.sh` then makes the virtual environment with `python3.12`, which is that release, because
  setup-python puts its directory first on `PATH`. `tests/test_release_evidence.py` holds every
  setup-python step of every workflow to the one release, that release to the `base` and `check`
  `python` pins and to `dev.json`'s minor version, and the `python-packages` pin to
  `requirements-dev.txt` and the bundled pip. A change of the release, of `requirements-dev.txt`, or
  of `dev.json`'s Node or Go release moves the pins in the same change. On the newer image the
  release is in the tool cache; on the older one, which holds `3.12.15`, setup-python downloads it
  from the published builds for the OS release. A local `jpdev` run still makes the environment with
  any `3.12` release: the pin binds CI.
- **The `CI at the tag` job resolves no tool.** With every profile on `release-os`, the release
  runner resolves each profile's image name, platform and OS-release digest, and runs no tool of any
  profile. The job therefore no longer sets up Node or Go or makes the Python environment, which only
  fed the `release-runner` comparison; it runs the gate under the one exact Python release. A profile
  moved back to `release-runner` would need them again.
- **What it gives up.** What #332 gave up for the shards, now for the CI jobs too. They may run on
  different image patch versions of one OS release, with different preinstalled software outside the
  pinned tools: system packages and libraries, `git`, and anything else on the image the checks use.
  Only the five tools are bound, and only to their pins; everything else on the image may differ
  between the jobs, and from the release runner. The release runner runs none of their tools, so
  nothing shows that it could reproduce the jobs, and no image version of `contract`, `check` or the
  race jobs is held to another's.
- **Pull-request-to-main reuse still compares the image version.** The kit holds a pull request
  job's runtime record, image version included, to the main job's own
  ([pull-request-to-branch reuse](https://github.com/Judgment-Pack/judgment-pack-devkit/blob/v0.15.0/docs/ci-evidence.md#pull-request-to-branch-reuse)).
  During a roll, a main job whose merged pull request's job drew another image version plans
  `fresh` (`reuse-runtime`) and runs its whole part of the list instead of reusing. That costs time,
  not a refusal at the release.

### Main CI compares the recorded tools with their pins (#338)

The gate compares a job's recorded tools with its pins only at the release, in `CI at the tag`.
`tests/test_release_evidence.py` derives the `node`, `go` and `python` pins and the requirement
versions from their sources, but not three things: the npm a Node release bundles, the pip a Python
release bundles, and each package name as the `python-packages` command spells it (the
distribution's own metadata name, `typing_extensions`, where `requirements-dev.txt` writes
`typing-extensions`; the test compares names normalised). A stale pin of one of them passed every
test and main CI and refused only after the tag: in a scratch copy, a pin spelled
`typing-extensions` in both the configuration and the test's constant passed the whole module.

- **What it holds.** Each job of `ci.yml` runs `scripts/recorded-tools.py` right after its capture
  step, on the record that capture wrote: `contract` on main, and `check` and the race jobs on main
  and on a pull request into main from this repository. The step fails the job when the record does
  not hold exactly its profile's tools, when a tool is not its pin, or when the record or the
  configuration cannot be read. The upload step comes after it, so a job that fails there keeps no
  evidence. The step reads the record the capture wrote and runs no tool itself.
- **What it does not cover.** The mutation table's shards record `node` and `npm` and are compared
  only at the release; their pins are the `check` profile's (the test holds them equal), which every
  main CI run compares. A fork's pull request records nothing, so nothing is compared there.
- **Not live-tested yet.** The step first runs on the pull request that adds it, at its pull request
  captures, and on main at its merge.

## Removed repetition and pull-request reuse (#240)

The inventory of #240, and what this change does with each item. Timings are job and check
durations reported by the API and by `check.sh`'s summary on main run 41088263343 (CI) and
41088263379 (mutation table), at `86ce27ab82fd05fcacc4252c84f07c88dd599285`, before this change.
No timing after it has been measured.

| Repeated work | Before | After |
| --- | --- | --- |
| `contract`, `local-paths`, `agent-docs`, `diff-check` | run by the `contract` job and again by `check` (under 1 s each in `check`) | `contract` runs them on every event; `check` skips them (`--skip`), and its configured checks no longer list them |
| the rows-applicability check | `dev.json`'s `mutation-rows` in `check` (under 1 s) and the mutation workflow's `every row applies` job (7 s) | `mutation-rows` in `check` only, which also covers the row that names `docs/reference/providers.md`; the `every row applies` job is removed |
| the offline `dependency-audit` test | in `check` and again in the audit workflow | in `check` only; the audit workflow runs the live query alone, fresh |

The status names `contract`, `check` and `dependency-audit` are unchanged. The shards' are
`every row (shard N of 28)` since #322 (`of 10` since #281). Branch protection requires `DCO` and `contract`. Since #292
`go-race-a`, `go-race-b`, `go-race-c` and, since #364, `go-race-d` are statuses as well, in place of the one `go-race` of #254.

**Pull-request-to-branch reuse.** The `check`, `go-race-a`, `go-race-b`, `go-race-c` and `go-race-d` jobs (one job of 45 minutes
on the run above, the race step 1,341 s and `unit-tests` 484 s of it, before #254) may each take from the same job
of the merged pull request's newest run the checks `pull_request_reuse.checks` lists, where that run
passed them. Tree equality alone never qualifies:
the gate binds the run to the one pull request of its head branch, merged into `main` as this
commit with no base change, checked out as a merge commit on this commit's first parent with this
commit's tree, with the same inputs, runtime, identity and bound environment. Every refusal is a
fresh run of that job's whole part of the list. On a pull request into `main` from this repository,
each job records what its scoped selection passed (`Record the pull request's checks`); that
record is never evidence for a release by itself. A fork's pull request records nothing, since the
gate never reuses one. On a push to `main`, `Plan reuse from the merged pull request`
decides before the checks, and the capture records each covered check as `REUSED`. At the release
the gate admits that pull request evidence again, under the same rules and the same 48 hours.

Listed as reusable, because each result depends only on the tree and the recorded inputs:
`record-shapes`, `dependency-audit`, `release-quality`, `mutation-rows`,
`release-quality-engine`, `reference`, `unit-tests`, the three certification suites,
`differential`, `gateway-receipt-process`, `gateway-receipts` (the Gateway checkout is pinned by
commit in `tests/fixtures/gateway-receipts/source.json`), `go-module-path`, `gofmt`, `go-vet`,
`go-generate`, `go-test`, `go-race-a`, `go-race-b`, `go-race-c`, `go-race-d`, `harness-check` and `parity` (the Desk checkout is pinned by
commit in `scripts/parity.sh`).

Not reusable, run on every branch push:

| Check | Why |
| --- | --- |
| `python-tests` | reads the checkout's release tags (`scripts/check-upgrade-guides.py`) |
| `generated-docs` | a generator that reads Go module metadata |
| `build` | its output is read by later checks of the job |
| `packed-smoke` | packs and installs the packages: a packaged-consumer check |
| `dependency-audit-live` | a live advisory query, kept fresh (and optional on main) |
| `advisory-exceptions` | a live vulnerability database query, holding the standing advisory exceptions ([policy](security/dependency-policy.md)) |

The four `contract` steps run in their own job on every event and plan no reuse. The mutation
table plans none: a pull request's affected rows (`mutation-affected.yml`) are not yet release
evidence (#400), and the full shards run by dispatch for a release.

`tests/test_release_evidence.py` holds every check of the two jobs to one of the two lists, so a
new `dev.json` check must be classified before CI passes. It also scans every tracked source under
`scripts/`, `tests/`, `packages/` and `go/`, and `dev.json`'s commands, for the event, the ref, the
commit and the run: the `GITHUB_*` names (`GITHUB_EVENT_NAME`, `GITHUB_REF`, `GITHUB_HEAD_REF`,
`GITHUB_BASE_REF`, `GITHUB_SHA`, `GITHUB_WORKFLOW_REF`, `GITHUB_RUN_ID` and the like) as bare words
in any spelling, `github.event` and the other expression contexts, and reads of the Checks step's
`EVENT`, `BASE_REF` and `COVERED` (`$EVENT`, `${EVENT:-}`, `process.env.X`, `process.env['X']`,
`os.getenv`, `os.environ`, `os.Getenv`, `os.LookupEnv`). Only the gate and the test itself are
exempt. A reusable check must not branch on the event or on which ref or commit it runs at. What a
static scan cannot see (a name assembled at run time, an environment read through a library) is
outside it.

**The bound environment.** `JPDEV_BIND_ENV`, set once for `ci.yml`, must equal
`pull_request_reuse.environment`. The test derives that list: it is every variable the checks'
sources read (the same spellings as above, in every tracked source but the kit's runner scripts and
the Python test modules of the fresh `python-tests` check), plus the toolchain flags `GOFLAGS`,
`GOEXPERIMENT`, `GORACE`, `GODEBUG`, `CGO_ENABLED`, `GOTOOLCHAIN`, `GOPROXY`, `GOSUMDB`,
`NODE_OPTIONS`, `NODE_ENV` and `TZ`, minus named exemptions. Today that binds `CI`, `JPDEV_DESK`,
`JP_AGENT_GATEWAY_SOURCE`, `NODE`, `DIFF_SEED`, `DIFF_CASE`, the `JPACK_DIALECT_*` variables,
`JP_RUNTIME_BINARY`, `JP_RUNTIME_BINARY_SHA256`, `JP_AGENT_GATEWAY_FIXTURE`, `JP_CORPUS_ROOT`,
`JPS_CHAT_CONTEXT_STORE`, `JPS_CHAT_CONTEXT_ID`, `JP_CHECKPOINT_GUARD_ROOT`, `JP_REASONING_GUARD_ROOT`,
`BODY_PARSER_PROBE_ROOT` and `UNDICI_PROBE_ROOT`, with the toolchain flags. The exemptions, each with
its reason in the test: `TMPDIR` and `JPDEV_SCRATCH` (per-run scratch directories), `PATH` (where
the recorded tools are), `GITHUB_STEP_SUMMARY` (the live audit only), `LANGSMITH_API_KEY` (a secret,
never bound), and the variables a script or test sets for its own child process. `check.sh` prints
the SHA-256 of each bound value (`unset` when absent), and of the manifest it read, on its
`environment:` line; the capture records them and the gate compares the pull request's with the
branch's. The workflow sets no bound variable except the two checkout paths, which are the same on
every hosted run (also a test).

**Main-to-release reuse** (#213) is unchanged in kind: the release takes the exact commit's main
evidence, now under the gate's contract.

## The mutation table's shards (#281, #322)

The full table runs in 28 shards, at most 14 at a time. When it ran in four on every push to `main`, two pushes in a
row lost shard 4 of four to its 120-minute limit, so no commit had the evidence the release requires (#281), and
ten became the number. On 2026-11-03 the scheduled run at `f4bbece` lost shard 6 of ten to the same limit, and the
other shards took 51 to 103 minutes; the dispatch run at `07e84c4` took up to 106 (#322). A shard's job limit stays
120 minutes and every row still runs.

What decides a shard's time, over the rows of `2107a63` (209 rows measured, and most others estimated
from a measured row with the same test files):

- **The rows' cost is concentrated, and every-n-th spreads it evenly enough.** A row costs from
  seconds to many minutes: 18 percent of the rows carry 72 percent of the cost. Yet the four old
  shards were within 11 percent of their mean by cost. So the difference between shards on hosted runs
  (shard 2 took 47 to 92 minutes across runs) is mostly runner speed, which no division of the rows can
  balance. A table balanced by measured cost would need a costs file kept up to date for a gain of
  about 10 percent, so the shards stay every n-th row.
- **The total crossed the limit.** The 48 rows of #272 added about 20 minutes to a shard already at
  about 100 on a slow runner. The number of shards is the remedy.

How 28 was chosen (#322), from the seconds each row printed in those two runs, 1,068 rows measured in both:

- **Runner speed still decides more than the rows do.** The same rows took 101 minutes on one runner and
  52 on another (shard 7), and 68 and 102 (shard 6, without the row below). Against the mean of the two
  runs, the twenty runners ran from 0.67 to 1.33 times as long: a factor of two between the fastest and
  the slowest.
- **The rows grow heavier.** A row costs 47 seconds on average, but the last 400 rows 75. The 1,145 rows
  to run at `7875956` cost about 940 minutes on an average runner (the 62 not yet measured counted as the
  last 400). With 150 more like the last 400
  (#316 and #321 add about 100), about 1,130.
- **At 28, with 150 more rows,** a shard averages 45 minutes on an average runner and 61 on the slowest
  seen. The heaviest of the 28 takes about 60 minutes on an average runner, and 80 to 90 if it draws the slowest
  one: under the warning at three quarters of the limit. At 24 that shard takes 90 to 100 minutes on the slowest
  runner. Beyond 28 it hardly shrinks: a few rows take 5 to 10 minutes each, and every-n-th puts a few of
  them in every shard.
- **More shards cost more runner time.** Each shard runs, once, with no mutant, each test file that fails
  under a mutant there (agent#285), so a file asked in ten shards is now asked in more. That is about 150
  run-minutes more at 28 than at 10, and 28 setups of about 20 seconds: about 15 percent more runner time
  for the same rows. The ten shards took 872 and 873 job-minutes on the two runs; 28 take about 1,000 to
  1,100 at today's rows. The repository is public, so hosted minutes are not billed; what the table spends is the
  plan's 20 jobs at a time, for the whole organization. `max-parallel: 14` holds 14 and leaves 6 for
  everything else, so the table runs in two waves, in about the time ten shards took (107 and 122
  minutes from start to end).

**A row's time is bounded by its runs, not capped.** `--timeout` bounds one vitest run: 900 seconds by default,
which the pull request's affected rows keep, and 1500 seconds in the full table's shards. The full table
raised it for v0.13.0: under the table's load, the 93 rows that select the whole of `storage/job.test.ts` took
up to 795 seconds (run 41734248527), and one of them timed out at 900 on a slower shard. Splitting that file,
so that its rows select less, is the follow-up for v0.14.0. A row
its selection catches is one run of its test files and, the first time a file fails in that shard, one run
of that file with no mutant: seconds to 10 minutes. Only a row its selection does not catch goes on to the
whole suite, which takes about 10 minutes on a hosted runner and more than 15 on a slow one, and a failure only the whole suite found is run
twice more. So a row makes at most five runs. Before #319, row P51 took 619 seconds on one runner and came out
`NOT CAUGHT`, and 964 seconds on another, `UNDECIDED`, because the whole suite ran past 900 seconds there.
That row is what stopped shard 6 of ten: 16 of its 118 minutes, on a runner 1.5 times as slow as the one the
same rows had in the dispatch run. In both runs no row was caught by the whole suite: the four rows that
reached it (P51 and `a host write JSON.parse rounded is run`, in each run) all failed. So a row that eats a
shard's time is a row that fails the shard anyway, and the release with it. A cap on the row would only end
that failure sooner, and a cap under one whole-suite run would never let the suite decide, which is what the
fallback is for. The runner has no row cap. The shards leave room for a failing row's whole-suite run
instead, and its `mutation-row` line names it.

The number is this repository's, not the kit's: the gate reads the jobs from `.github/ci-evidence.json`
and `release.yml` does not name them. To change it, change the matrix, the job's name and `--shard` in
`.github/workflows/mutation.yml`, the `full-N` jobs in the configuration and `SHARDS` in
`tests/test_release_evidence.py`, together: a run and its evidence are of one commit, so an older run
at another number is never read for a newer commit. `max-parallel` is in the same job, and the test holds it
under the plan's 20. A shard warns past three quarters of its limit, and
a run prints each row's seconds as it ends (`mutation-row`), so a shard stopped at its limit still says
what it ran.

## The full table nightly and by dispatch (#299)

Ten shards on every push to `main` held most of the plan's runners for about an hour, so pull request
runs and main's CI queued behind them. On 2026-11-02 main's CI waited 30 minutes until two superseded
tables were cancelled by hand. So a push to `main` no longer runs the table. It runs nightly, at whatever
commit `main` names, and by dispatch. A pull request runs every row its change can affect (`mutation-affected.yml`), and every
push still checks that every row applies (`mutation-rows`).

**The trade-off.** A row that stops being caught and that no pull request's selection named is found that
night, not at the merge.

**How a release gets its table.** By a run at the exact commit, a dispatch or a nightly run, or by the
[ancestor route](#the-ancestor-route-400) ([the step](releasing.md#prepare-the-release)). Until #400,
`workflows.mutation.events` was `workflow_dispatch` alone and only a dispatch run was evidence; since,
it is `workflow_dispatch` and `schedule`, and the nightly run records its evidence as a dispatch does. A
schedule runs the default branch's own workflow at its tip and nothing outside the repository starts it,
so it is a trusted-branch event as a dispatch from `main` is. A dispatch cannot name an older commit, so a
candidate left behind by a newer merge cannot get a first table at its commit: that is why the step holds
merges until the run has started. A dispatch that has started keeps its commit, and can be re-run after
`main` moves.

**What a nightly run at a candidate's commit does.** It lands there only if `main` has not moved. It
cannot cancel the candidate's run: each trigger has its own concurrency group. Since #400 it is evidence
like a dispatch, so the newest of them at the commit is the table taken:

| The nightly run, at the candidate's commit | The gate | What to do |
| --- | --- | --- |
| not finished, whenever it started | `run-unfinished`, naming it | wait for it; then re-run the release's failed jobs |
| started before the dispatch, whatever its result | no effect: the dispatch run is newer | none |
| started after the dispatch, and passed | it is the evidence, as the dispatch run would be | none |
| started after the dispatch, and failed or was cancelled | `run-result`: it is the newest run, so the table taken | read it. A real fault is fixed on `main`, in a new version. Otherwise re-run its failed jobs, or re-run all jobs of the dispatch run, which makes that the newest attempt; then re-run the release's failed jobs |

So do not cancel a nightly run that started after the candidate's dispatch: that refuses the release as a
failure would. A hosted schedule starts late, too: the last two runs of this cron's hour and minute started
6 and 8 hours after it, so its hour does not say when it will land.

**What a nightly failure does.** It does not stop anything: no merge waits on it, and it reaches a release
only as the table above says. The `report a failed nightly table` job opens one issue titled
`The nightly mutation table did not pass`, or comments on it if it is open, naming the commit, the run and
the shards. That notifies whoever watches the repository. GitHub also tells the person who last changed
the cron, if their settings allow. A shard stopped at its limit is reported, although the API says
`cancelled` for it: the job tells it from a run cancelled by hand by its time, and a run cancelled by hand
reports nothing. The job is skipped on every other event, and the gate requires that (`skipped_jobs`).

**Other commits.** A nightly or a dispatch at another commit is in another concurrency group and does not
touch a candidate's table. Nothing re-runs a run someone cancelled.

## The ancestor route (#400)

A dispatch of the full table holds 28 runners for about two hours, for a release whose changes since the
last nightly table may touch a few rows or none. So a release may take instead the newest full table in
its commit's history together with the rows every change since that table can affect, run at the
release commit: the gate's ancestor route (`workflows.mutation.ancestor` in the configuration; the kit's
[ancestor route](https://github.com/Judgment-Pack/judgment-pack-devkit/blob/v0.16.1/docs/ci-evidence.md#the-ancestor-route)).

**When it is taken.** Only when the release commit has no dispatch or nightly run of the table at all
(`run-missing` there, kept in the decision record as `release_commit`). A table at the commit is verified
exactly as before, and any other refusal there stands.

**The table.** The `CI at the tag` job checks the commit out with its whole history (`fetch-depth: 0`);
the gate refuses a shallow checkout (`ancestor-history`). It lists the table's runs on `main` created in
the last 30 days (GitHub re-runs a run up to 30 days after it was created) and keeps those at the commit
or on its first-parent line (`git rev-list --first-parent`), the commits `main` itself passed through. A
commit reached only through a merge's other parent does not count. A run at a commit the release does not hold,
such as a nightly after `main` moved on, tests code the release does not have: it is neither evidence nor
a block, and the record lists its commit. None of the rest may be running (`run-unfinished`). The table is
taken at the latest commit of the line that has one, and there the run whose latest attempt started last,
whatever its result (`run-result` if it did not pass): an attempt's time orders runs at one commit only,
so a re-run of an older table cannot pass over a later commit's (devkit v0.16.1). Any run at a later
commit of the line up to the release commit that did not succeed refuses (`run-newer-failed`), whenever
it started; a run at an earlier commit blocks nothing. None at all is `ancestor-missing`. The table's
run is verified at its own commit as a run at the release commit is: every shard, its evidence of that
commit and of the inputs that commit holds, the 48-hour limit counted from when the run was created, so
a re-run does not renew it (`run-age`), the mutation profile's pins and the release
runner's image name, platform and OS release, the identity policy at that commit.

**The planner.** `.github/workflows/mutation-affected.yml` and
`packages/harness/scripts/mutation-check.mjs` decide which rows a change affects. Each must be the same
file at the table's commit and at the release commit, or `ancestor-planner-changed`: the selection is
then the planner the table ran under, which the changes since cannot have weakened. A change to either
needs the full table at the release commit. (A change to the runner script chooses the whole table
anyway.)

**The affected rows.** `mutation-affected.yml`, dispatched on `main` at the release commit with the input
`base`, the table's commit. Its plan job checks that the base is a full commit id and an ancestor of the
checkout, plans once over every change from the base to the commit (so changes merged separately are
planned together), and records the evidence `capture --workflow mutation-affected --job plan`: the base,
which the capture holds to the dispatch event's own input and to the commit's history, the plan file's
SHA-256 and its number of parts. Each part plans again at its own checkout, stops unless its plan is the
plan job's to the byte and its base the dispatched one, runs its rows, and records its part
(`--job part --delta-part <k>/<n>`) with the same base and plan. A pull request's run records nothing.
The gate takes the newest dispatch run of the workflow at the release commit (`delta-missing` when there is
none) and holds it to the range:

- the run, and every job's evidence, is of the release commit and its inputs;
- the plan job's base is the table's commit (`delta-base`);
- its jobs are exactly the plan job, `every affected row` and one `affected rows (part k of n)` per
  part the plan names (`job-coverage`; a plan of no part has the skipped part matrix instead), and every
  one passed;
- each part records the table's commit, the plan job's digest and its own part of the same number
  (`delta-base`, `delta-plan`);
- every job's tools are the mutation profile's pins, on the release runner's image name, platform and
  OS release, within the 48-hour limit.

So evidence of another range or plan cannot be borrowed: a run at another commit, from another base, or
whose parts ran another plan refuses.

### What each refusal of the table asks

The `CI at the tag` job's last step prints what to do; it is the same as here. "While main names the
commit" applies to every dispatch: once `main` has moved on, no dispatch reaches the commit, so release a
new version from `main`. After a dispatch or a re-run has passed, re-run the release run's failed jobs.

| Refusal | What it means | What to do |
| --- | --- | --- |
| `ancestor-missing` | no table at the commit, and none in its history from the last 30 days | dispatch the full table |
| `run-unfinished`, `run-result`, `run-age` for the table in the history | the newest table there is running, did not pass, or is over 48 hours old | wait for a running one; re-run the failed jobs of one that failed for no real fault; or dispatch the full table. A real fault is fixed on `main` |
| `ancestor-planner-changed` | `mutation-affected.yml` or the runner script changed since the table's commit | dispatch the full table |
| `delta-missing` | the table in the history is fine; the commit has no affected-rows run | `gh workflow run mutation-affected.yml --repo Judgment-Pack/judgment-pack-agent --ref main -f base=<the table's commit>`, the commit the release run prints |
| `delta-base`, `delta-plan` | the affected-rows run at the commit was planned from another commit, or a part ran another plan | dispatch it again with the base the release run prints |
| a refusal whose detail starts `the delta run of .github/workflows/mutation-affected.yml` | the affected-rows run did not pass, is running, is over 48 hours old, or its evidence is not the commit's | as for any run: [the fresh route](#the-fresh-route) |
| `ancestor-history` | the release checkout is shallow | a fault of `release.yml`: fix it on `main` |

**What it gives up.** A row that a change weakens through something the planner does not follow (its
rule is in `mutation-check.mjs`) is found by the next nightly table, not before the release; that is the
pull request check's limit too. The plan is made by the dispatch run on `main`, as the table's evidence
is: the gate does not run Node. A newer table at a commit the release does not hold never blocks it.

## The race step on its own runner (#254)

This section is the record of #254, when there was one step and one job; [the next](#the-two-race-jobs-292)
divides them.

The `go-race` step was about half of one job's time: 771 to 2,272 s of a `check` job of 1,553 to
3,883 s, on the main and pull request runs from 2026-10-30 to 2026-11-01. The same work varies by a
factor of about 2.7 between hosted runners. Its time is its largest binary's: a local run on four CPUs
took 1,738 s, and `./adapter` alone 1,691 s of it, with the other packages done by about 700 s. On
2026-11-01 a pull request's run reached the binary's own limit: `go-race` 2,477 s, `./adapter`
stopped by `panic: test timed out after 40m0s` while it was making progress. A longer job could not
have helped, and a longer limit would hide this. A CPU profile of one of the slowest tests shows race
instrumentation and the writer's checkpoint save per event, spread over every run of a real adapter:
no fixture setup repeats that could be shared without giving up the separate runs.

Two changes, neither of which changes a command or a test:

- **The job.** `dev.json`'s `go-race` step runs in a `go-race` job. The job selects by skipping every
  other step, a list it derives from the manifest, because `check.sh` refuses `--changed` with
  `--only`; the `check` job skips `go-race`. Together they run each selected check once. The job uses
  the `check` profile, with its setup steps, and needs neither the Desk nor the Gateway checkout, so
  `JPDEV_DESK` and `JP_AGENT_GATEWAY_SOURCE` are unset in its bound environment on both sides of a
  reuse. No Go test reads either. It needs no build: the scripted server loads the TypeScript through
  Vite's module runner. Its evidence is its own artifact, `ci-evidence-ci-go-race-<attempt>`; its plan,
  its capture and the release's readmission are the job's own, under the same rules.
- **The test binaries.** The heaviest clusters are test packages of their own, so that each has its
  own process and limit and `go test` runs them side by side. `./adapter/...` already selects them:
  `plantests` (the prepared-plan, enrollment and native Plan tests), `capturetests` (live capture,
  usage budgets and the native routes that use their fixtures), `reauthtests` (re-authorization, waits
  and runtime actions), `principaltests` (the delegated runs, and the heaviest re-authorization test),
  `durableapprovaltests`, `durablewritetests` and `durablewiretests` (durable writes), and
  `enrollmenttests` (runs under a host that enrolls its offers, #289; its rows run in parallel), and
  `framingtests` (what a model is shown of a source's text, #302), and `continuationtests` (an approved
  response on the agent wire, #305 and #309). A test
  binary cannot import another's test files, so where a cluster divides a family its helpers are
  copied, and say so.

So that a binary's time is seen before it reaches its limit, the job prints what each binary took,
on a failure too (`check.sh`'s summary keeps one line of the step's output), and warns past three
quarters of the 40-minute limit. That warning is the sign that the next split is due.

A required check does not change: branch protection requires `DCO` and `contract`. The release
required `go-race` by its job name in `.github/ci-evidence.json`, as it required the step inside
`check`. Hosted times per binary are printed by the job, and are in the pull requests of #254.

## The two race jobs (#292)

After #254 each test binary has room on a slow runner, but the step did not. On the hosted run of #291
it took 1,657 s, and the same work on the slowest runner seen comes to 91 to 96 percent of the 3,000 s
limit in `dev.json`, with more tests still to land. Moving a test to another binary does not reduce the
total, and the step takes about a quarter of the total on four CPUs. A stop at that limit fails closed
and no evidence is false, but it costs an hour on a release candidate. So the one step is two, each on a
runner of its own. No limit was raised and no test was dropped: both steps are the same `go test` flags,
under the same 40-minute limit per binary and the same 3,000 s per step.

- **The steps.** `go-race-a` names its packages, `./gate` and `./gatewaybridge` among them, `go-race-c` names `./adapter/jobtests` and `go-race-d`
  `./adapter/jobsendtests`. `go-race-b` asks `go list ./context/... ./adapter/...`
  and takes every package the others do not name, so a new package runs, in `go-race-b`, before anyone
  has placed it. `tests/test_release_evidence.py` runs the three steps' own text with a stand-in `go`, over this
  tree and over this tree with a package added: together they are the packages of the one pattern, each
  once. A package `go-race-a` names that has moved stops that step, and a `go list` that fails part of the
  way stops `go-race-b` rather than letting it test what it got.
- **The division.** By each binary's seconds on the hosted run of #291:

  | `go-race-a` | s | `go-race-b` | s |
  | --- | ---: | --- | ---: |
  | `./adapter/delegate` | 824 | `./adapter/durablewiretests` | 646 |
  | `./adapter/reauthtests` | 579 | `./adapter/eino` | 631 |
  | `./adapter/durableapprovaltests` | 566 | `./adapter/durablewritetests` | 488 |
  | `./adapter/principaltests` | 540 | `./context` | 486 |
  | `./adapter/plantests` | 394 | `./adapter/capturetests` | 371 |
  | `./adapter/agent` | 112 | `./adapter`, `./adapter/wire`, `./adapter/turn` | 96 |
  | total | 3,015 | total | 2,718 |

  Two more went to `go-race-a` after that, as the leg with more room. `./adapter/enrollmenttests` (#298) came out
  of `./adapter/delegate`, whose race run had grown past the binary's 40-minute limit on a slow runner; each of its
  rows is whole runs through the writer, and none was dropped. Under race it takes 186 s on 16 CPUs and 342 s at
  `GOMAXPROCS=4`, the hosted runner's size. `./gate` (2 s, #302) was in neither leg: it is outside the pattern
  `go-race-b` lists, so it is named here and the exclusion does not need it.

  **A third leg (#306).** `go-race-c` runs `./adapter/jobtests` alone, and `go-race-b` excludes it. On the hosted
  run of #306's job core, `go-race-b` printed its step warning at 2,406 s of 3,000 s, with `./adapter/jobtests`
  at 1,467 s of it, and cancellation and the objective add to that binary. Locally, under race and with other work
  beside it, the binary took 1,271 s at #306's head. Expected on a hosted runner: `go-race-c` about 1,600 s (the
  binary and its compile), well under its 2,250 s warning; `go-race-b` about 1,000 to 1,500 s, back to room for
  the packages still to come; `go-race-a` unchanged. The hosted run at #306's reviewed head took `go-race-a`
  2,027 s, `go-race-b` 1,439 s and `go-race-c` 992 s, so `go-race-a` is now the leg nearest its warning, and a
  new binary belongs in `go-race-b` or `go-race-c`. A binary that outgrows its leg moves the same way: name it
  in its step, and in `go-race-b`'s exclusion.

  **A fourth leg (#364).** `./adapter/jobtests` outgrew its binary's limit: on hosted runs of pull requests that
  did not touch it, the one binary took 1,629 s (`go-race-c` 1,669 s) on one runner and stopped at
  `panic: test timed out after 40m0s` (2,400 s) on another. A longer limit would hide this, so the binary is two:
  `./adapter/jobsendtests` holds the 13 tests whose names say what a cancel or an abandon sends through the
  effect host, or that it sent nothing, and `./adapter/jobtests` keeps the other 53. No test was dropped or
  renamed: `go test -list .` names the same 66 before and after. A test binary cannot import another's test
  files, so the fixtures both use are `helpers_test.go`, the same file in both packages but for its package
  clause. Without race on 16 CPUs, the one binary took 242 s at the split's base (the send tests 120 s of it,
  the rest 122 s), and the two binaries 136 s and 132 s run side by side. Neither `go-race-b` (2,003 s on the
  run above) nor `go-race-a` (1,449 s, and a job of 2,075 s on the slower runner) had room for half of it, so
  `./adapter/jobsendtests` is `go-race-d`, a runner of its own. Under race, locally on 16 CPUs with other work
  beside it, `./adapter/jobsendtests` took 1,005 s (the one binary took 1,271 s so at #306's head, and 1,467 s
  on that hosted run). By that ratio, and the slowest runner's 1.5 times more, `go-race-d` is expected at about
  1,150 to 1,700 s on a hosted runner: under the binary's 2,400 s limit, though it may pass the 1,800 s warning
  on the slowest runner. `./adapter/jobtests` was not run under race here; `go-race-c` is expected well below
  what the one binary took. On the pull request's hosted run (run 42850239366), `./adapter/jobsendtests` took
  813 s under race (the `go-race-d` job 877 s) and `./adapter/jobtests` 1,038 s (the `go-race-c` job 1,113 s).
  `go-race-a` and `go-race-b` are unchanged. A new job test belongs in
  the package of its kind; a test that names what a cancel or an abandon sends, in `./adapter/jobsendtests`.

  `go-race-b` is the lighter on purpose: a new package lands there and `./context` is there, so the
  tests still to come add to that side first. To move a binary to `go-race-a`, name it in that step and in
  `go-race-b`'s exclusion; a name in only one of the two fails the test. The job's warning below says when
  that is due.
- **The jobs.** `go-race` in `ci.yml` is one matrix job with four legs, `go-race-a`, `go-race-b`, `go-race-c` and `go-race-d`, as the
  mutation table is one job with 28 shards. In `.github/ci-evidence.json` each leg is a job of its own,
  with one check; each has its own status, its own artifact (`ci-evidence-ci-go-race-a-<attempt>`,
  `ci-evidence-ci-go-race-b-<attempt>`, `ci-evidence-ci-go-race-c-<attempt>`, `ci-evidence-ci-go-race-d-<attempt>`), its own plan,
  capture and readmission, under the same rules as
  #254's one job. None cancels another on a failure. A leg skips every other step of the manifest, the
  other legs' among them, and the `check` job skips all four.
- **What a release requires.** Every leg. The gate holds a candidate's job names to the configuration's, so a
  run without any one leg refuses (`job-coverage`), as does a run with the one old `go-race` job; without
  any leg's artifact, `artifact-coverage`; without any leg's result, `check-coverage` or `check-result`. A leg's
  evidence holding another leg's step refuses too. A merged pull request's run from before the division has
  none of the legs, so on main each step runs fresh (`reuse-job`), and the `check` job's reuse is unaffected.
- **The warning.** As well as the warning for a binary, each job warns when its step passes three quarters
  of the 3,000 s, 2,250 s: the sign that a binary should move to another step, or that another leg is due.

The cost is one more job: its setup, and a second race compile, which the two steps no longer share. The
hosted times of both jobs and the margin they leave are in the pull request of #292.

## The release

The `CI at the tag` job runs `scripts/dev/release_evidence.py verify`, writes the decision record to
its log and keeps it as the run's `release-evidence-<attempt>` artifact, and sets the `decision`
output. The `Package` job, which every publishing job needs, begins by requiring that decision to
be `reuse`. Tag admission, release notes, upgrade guidance, the environment reviewer, the two package
versions and the helper's peer, packing both packages, checksums, attestation, the draft and published identities and the paired
`go/<tag>` tag stay fresh in `release.yml`, as before; the configuration names them in
`fresh_at_release`. So does the live dependency advisory review of `docs/releasing.md`.

## The fresh route

A refusal stops that release run. The operator reads the refusal and chooses; no workflow
dispatches or re-runs anything automatically.

1. Make fresh evidence at the same commit, once: re-run **all** jobs of the main CI run at the
   commit, and of the mutation table's dispatch run when its evidence refused
   (`gh run rerun <run id> --repo Judgment-Pack/judgment-pack-agent`; a failed-jobs-only re-run
   leaves the other jobs' evidence in an earlier attempt and refuses). This works after main moved
   on, and is the route for `runtime-identity` when the OS release differs, and for `run-age`. It is
   not the route for a tool that is not its pin (a `runtime-identity` refusal whose detail ends
   `pinned '<pin>'`): the job's own setup installed that tool, and a re-run installs it again. Fix
   the pin, or the toolchain the job sets up, on main and release a new version; the release run's
   refusal help says so. Nor is it the route for another set of tools than the job's profile names
   (a detail ending `: tool set`, [#348](https://github.com/Judgment-Pack/judgment-pack-agent/issues/348)):
   the job's own steps record the set, and a re-run records the same one, so fix the profile or the
   tools the job records on main; the help says that too. When main still
   names the commit, a dispatch of `ci.yml` or `mutation.yml` on `main` is another. A re-run of a nightly
   run is not: it stays a schedule run. A re-run or a dispatch never reuses a pull request's checks: it
   runs the whole list.
2. When that run has completed, re-run the release run's failed jobs once.
3. If it refuses again, or the evidence cannot be made at that commit, stop: fix the cause on main
   and release a new version from a validated commit under the tag policy.

`run-unfinished` usually means the tag was pushed while main CI, the mutation table or its nightly
run at the commit was still running: wait for it, then step 2. `ancestor-missing` and `delta-missing` mean
the commit has no table, and no affected-rows run from the newest one in its history:
[what each refusal of the table asks](#what-each-refusal-of-the-table-asks).

## Limits

- **Not live-tested.** The pull request capture first runs on the pull request that made this
  change; the main capture of the identity and the bound environment, and the first reuse plan,
  on the next push to `main` after it merges (only a pull request run that recorded evidence with
  this version of `ci.yml` can be reused). The GitHub API reads behind the reuse binding were
  exercised only against fixtures, here and in the kit. The first live reuse decisions should be
  watched.
- **No savings claimed.** The removed repetition was measured above as seconds; the possible saving
  is reuse, and it is measured on this repository's own runs after the change, not inferred.
- **The `go-race-a` and `go-race-b` jobs.** Their evidence first runs on the pull request of #292, and
  their first plan and capture on main on the next push after it merges. The one job's were live on main
  from #254; the two legs' were exercised only against fixtures until then. The division's seconds are one
  hosted run's, and what a step takes on a slow runner is an estimate from the speed of a reference binary
  on other runs, not a run on that runner.
- **The `go-race-c` job.** Its evidence first ran on the pull request of #306, and its first plan and capture
  on main at that merge, where the plan reused the pull request's evidence. The release gate first passed over a
  candidate holding it at the `v0.13.2` tag (release run 41901307254). A fresh run of the leg on main is not
  recorded here.
- **The `go-race-d` job.** Its evidence first ran on the pull request of #364 (run 42850239366), and its first
  plan and capture on main at that merge (run 42856120113), where the plan reused the pull request's evidence.
  Its expected times above are estimates; the one hosted run of the leg is the pull request's, above. A fresh
  run of the leg on main, and the release gate over a candidate holding it, have not happened yet.
- **The nightly table.** `report a failed nightly table` first runs on the first failed nightly after
  #299 merges; its issue writes were exercised only against a stand-in `gh`. How the API reports a shard at
  its limit and a hand cancel is from live runs. How a concurrency group treats a pending run, and GitHub's
  own notice of a failed schedule, are from GitHub's documentation, not tried here. When a nightly starts is
  from two readings of the weekly cron.
- **The ancestor route (#400).** Not live-tested: the gate over it ran only against fixtures, here (the
  agent's own configuration and workflows, real ancestry in a fixture repository) and in the kit. The
  first nightly capture runs on the first nightly after the change merges, and the first plan and part
  captures on the first dispatch of `mutation-affected.yml`; until a nightly has recorded its evidence,
  the route refuses (`artifact-coverage`) and the full table is the route. How the API names the part
  matrix when the plan has no part (a skipped job that was never expanded) is from GitHub's
  documentation, not a run: the gate takes exactly one skipped extra job then.
- **Event names.** A future base-change event whose name contains neither `base_change` nor
  `base_ref` would not be refused (the kit's stated limit).
- **The `release-os` mode.** The mutation profile's comparison ran live at the `v0.13.1` tag's
  `CI at the tag` job (release run 41859236684), over a table under the exact Node release whose
  shards drew three image versions, and passed; the run refused on the `check` profile, then
  still `release-runner` (#336). The `base` and `check` profiles' comparison first ran live at
  the `v0.13.2` tag's `CI at the tag` job (release run 41901307254, over CI run 41882209845), and
  passed: the release runner reported image version `20261101.186.1`, the `base` profile's
  `contract` job `20261026.180.1`, and the `check` profile's four jobs two image versions
  (`go-race-c` `20261101.186.1`, the other three `20261026.180.1`), all with the release runner's
  OS-release digest. setup-python installed `3.12.16` on images whose tool cache holds `3.12.15` (a
  download from the published builds) and on images that hold `3.12.16` (the cache), on the pull
  request of #336 (#337).
- **Fixtures.** `tests/test_release_evidence.py` runs the vendored gate over this repository's own
  configuration and workflow files at a fixture commit, with handwritten Actions API answers. It is
  not evidence that a remote workflow ran. The kit's own suite tests the gate's contract.
