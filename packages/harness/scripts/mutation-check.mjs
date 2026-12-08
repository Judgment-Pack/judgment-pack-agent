#!/usr/bin/env node
/**
 * Break each safeguard on purpose, and say which test notices (agent#37).
 *
 *   npm run mutation --workspace @judgment-pack/harness -- [options]
 *
 * A passing test is not evidence that it tests anything. This applies one row of
 * `scripts/mutation-rows.json` at a time to a **scratch copy** of the package (the
 * working tree is never edited), runs the tests the row names, and records whether one
 * failed. A row that no test fails on is the interesting result: it names a safeguard
 * nothing holds in place, and it is reported as such and fails the run.
 *
 * Options:
 *
 *   --list               print the table (name, file, status, tests) and stop
 *   --check              only check that every row's `find` text occurs exactly once in its
 *                        file, which is what a row needs to apply, and that the file still parses
 *                        with the row applied, as vitest's loader parses it; no test is run
 *   --row <text>         only the rows whose name contains the text (repeatable)
 *   --changed <git-ref>  only the rows whose file under the package differs from the ref (`git diff
 *                        --name-only`); kept as it was, the pull request check uses --affected
 *   --affected <git-ref> only the rows a change from the ref can affect, by the rule below (agent#400)
 *   --sample <n>         of the rows chosen, n of them, picked by --seed (default 0); the
 *                        same seed picks the same rows
 *   --shard <k>/<n>     every n-th row from the k-th (the full table's shards)
 *   --part <k>/<n>       the k-th of n parts of the rows chosen, balanced by each row's measured seconds
 *                        (`scripts/mutation-costs.json`); the parts of any n together are the rows chosen,
 *                        each once. The pull request check runs its rows in parts; --plan names n
 *   --plan               print why each row is chosen, the rows, their estimated time, how many parts may
 *                        run at a time (`parallel=<n>`) and the number of parts (`parts=<n>`, the last line):
 *                        parts of about ten minutes, 14 at a time, or, when the whole table is chosen, the
 *                        full table's 28 shards, 6 at a time; and stop
 *   --record-costs <log> take each row's seconds from the `mutation-row` lines of a run's log into
 *                        `scripts/mutation-costs.json` (rows the log does not time keep theirs), and stop
 *   --names              print the names of the rows chosen, one a line, and stop
 *   --no-mutant          run the whole suite in the scratch copy with no mutant, name what fails, and stop
 *   --whole              run the whole suite for every row instead of the row's tests
 *   --timeout <seconds>  the bound on one run (default 900)
 *   --verbose            name every test that failed, not the first
 *
 * **A row runs the tests that can notice it, and the whole suite decides what they
 * cannot.** The `tests` of a row are the test files that import the mutated file, or
 * import a module that does, and those that name the file in a string. Only a failing
 * test decides on that selection's word. A run in which nothing failed, one that timed
 * out, and one in which the mutated file did not load are each run again against the
 * whole suite, and that run decides. So the selection can only make a row faster, never
 * weaker: the table's `tests` are a starting point, not a claim.
 *
 * **A failure counts only if the mutant caused it (agent#285).** The scratch copy holds the
 * repository's files, so the suite passes there as it does in the checkout. Whatever still
 * fails with no mutant counts for nothing: a test file that fails under a mutant is run once
 * with no mutant, and what fails then is taken away. A failure the whole suite alone found
 * must also fail again in a run of its own file under the mutant, so that load on the whole
 * suite cannot catch a row. The generated reference's check stays out of the whole suite's run,
 * so only a row that names it can be caught by it: its pages name source lines, so it fails for
 * any mutant that moves a line, whether or not anything holds the safeguard.
 *
 * **A mutant that stops a test file from loading is BROKEN, not NOT CAUGHT (agent#320).** A test
 * file that does not load runs no test, so nothing in it can fail: a row whose replacement no longer
 * fits its `find` (a stray parenthesis) would read as a safeguard nothing holds. Where no test
 * failed because of the mutant and a test file did not load under it, did load with no mutant, and
 * does not load again in a run of its own under the mutant, the row is BROKEN and names the load
 * error. A failure the mutant caused still makes the row caught.
 *
 * **What --affected chooses (agent#400).** The change is every tracked file that differs between the ref
 * and the working tree, anywhere in the repository (a new file counts once it is added to the index); a
 * renamed file counts as both of its paths, a deleted one as its old path. It chooses, with no cap and
 * no sample:
 *
 * - every row whose `file` changed;
 * - every row added to `scripts/mutation-rows.json`, or changed in it (a row is known by its name);
 * - every row that names, in `tests`, a test file that **reaches** a changed file. A test file reaches
 *   itself, every file it imports, and every file or directory it names in a string, directly or through
 *   other files it reaches, that the build does not ship (`tsconfig.build.json`'s `include` less its
 *   `exclude`; a file outside the package is never shipped): the shared helpers under `testing/`, the
 *   scenario servers and fixtures, the JSON vectors and test data it imports, and those it reads at run time
 *   (`readFileSync`, `readdirSync`, `existsSync`, `new URL(path, import.meta.url)`). A string names a path
 *   when it resolves to an existing file or directory of the repository, or a file the change deleted,
 *   against the file's own directory (`import.meta.url`, `import.meta.dirname`) or the package directory
 *   (vitest's working directory, which a bare relative path is read from). The strings are each quoted
 *   literal; each run of literals separated by commas, joined with `/` (`join(here, '..', 'scripts',
 *   'x.mjs')`); and the directory part of a literal followed by `+`, or of a template literal before its
 *   first `${`, which name a directory the test finishes the path in at run time. A named directory
 *   reaches every file under it that the build does not ship. A string that resolves to nothing names
 *   nothing; a path computed with no literal (an environment variable, `process.cwd()` alone) is not seen.
 *   A changed helper or vector is a change to each test file that reaches it, so it chooses the rows of
 *   those files, as a changed test file chooses its own. The graph stops at a shipped module, and the
 *   strings of a shipped module are not read: a change to one is a change to its own rows, not to every
 *   test that imports or reads it.
 *
 * and the **whole table** when one of these changed, because it can change any row's verdict without
 * being the row's file or a test file the row names:
 *
 * - `scripts/mutation-check.mjs`, which applies every row and decides every verdict;
 * - `scripts/mutation-rows.json` in anything but whole rows added, removed or changed (its other keys,
 *   or a file that does not parse at the ref);
 * - `vitest.config.ts`, the configuration of every run, and `tsconfig.json`, which the build and the
 *   test transform read for every file; `tsconfig.build.json`, which also decides what is shipped above;
 * - each file the vitest configuration's `setupFiles` or `globalSetup` names, and every file it reaches,
 *   here through shipped modules too, by the imports that load at run time (not `import type`, `export
 *   type` or an `import('…')` used as a type, which the test transform erases): `testing/setup.ts`
 *   configures every test's host from `host.ts`, and `testing/host.ts` loads `images.ts`. It loads before
 *   every test file, so what it reaches is every test's environment;
 * - `package-lock.json` where an entry the test toolchain resolves to changed: `vitest`, `typescript`
 *   (the build of `dist/`, which some tests read), the environment the vitest configuration names
 *   (`jsdom`), and everything they depend on. A package.json change that changes the toolchain changes
 *   these entries; a version, script or other dependency change does not choose the table;
 * - `dev.json`'s Node release (`toolchains.node`), which every job installs.
 *
 * What it does not choose: a row weakened through a shipped module that is not its file, a dependency
 * outside the toolchain, a file a test reads through a path no literal of it names, or a test file the row
 * does not name (the whole suite's fallback can catch a row with one) is found by the nightly table,
 * not by the pull request. The maintainers accepted that trade with agent#400.
 *
 * Exit 0 when every row chosen is caught (retired rows are listed, not run); 1 on a row
 * nothing caught, one that is broken, one that did not apply, or one that could not be decided.
 */
import { spawn, spawnSync } from 'node:child_process'
import { cpSync, existsSync, mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = dirname(fileURLToPath(import.meta.url))
const PACKAGE = resolve(HERE, '..')
const REPOSITORY = resolve(PACKAGE, '..', '..')
const TABLE = join(HERE, 'mutation-rows.json')
const COSTS = join(HERE, 'mutation-costs.json')
/** A part's share of the estimated row time: about ten minutes, so that no part of a pull request's rows runs much longer. */
const PART_SECONDS = 600
/** The most parts a plan names: a GitHub Actions matrix makes at most 256 jobs. */
const MAX_PARTS = 256
/** How many parts of the affected rows run at a time: as the full table's shards, under the organization's 20 jobs. */
const PARALLEL = 14
/**
 * A whole-table plan's parts, and how many run at a time: the full table's 28 shards, 6 at a time. Each part pays
 * an install and a build, and parts of ten minutes would make about 160 of them, which at 14 at a time hold the
 * organization's 20 jobs for hours, beside the release's table and other repositories' CI.
 */
const WHOLE_PARTS = 28
const WHOLE_PARALLEL = 6

function usage(message) {
  if (message) console.error(message)
  console.error('usage: mutation-check.mjs [--list] [--check] [--names] [--plan] [--no-mutant] [--row <text>]... [--changed <git-ref>] [--affected <git-ref>] [--sample <n>] [--seed <k>] [--shard <k>/<n> | --part <k>/<n>] [--record-costs <log>] [--whole] [--timeout <seconds>] [--verbose]')
  process.exit(2)
}

const options = { verbose: false, list: false, check: false, names: false, plan: false, noMutant: false, rows: [], changed: null, affected: null, sample: null, seed: 0, shard: [1, 1], sharded: false, part: null, recordCosts: null, whole: false, timeout: 900 }
const argv = process.argv.slice(2)
for (let at = 0; at < argv.length; at++) {
  const flag = argv[at]
  const value = () => {
    const taken = argv[++at]
    if (taken === undefined) usage(`${flag} needs a value`)
    return taken
  }
  if (flag === '--list') options.list = true
  else if (flag === '--check') options.check = true
  else if (flag === '--names') options.names = true
  else if (flag === '--no-mutant') options.noMutant = true
  else if (flag === '--whole') options.whole = true
  else if (flag === '--verbose') options.verbose = true
  else if (flag === '--row') options.rows.push(value())
  else if (flag === '--plan') options.plan = true
  else if (flag === '--changed') options.changed = value()
  else if (flag === '--affected') options.affected = value()
  else if (flag === '--record-costs') options.recordCosts = value()
  else if (flag === '--sample') options.sample = Number(value())
  else if (flag === '--seed') options.seed = Number(value())
  else if (flag === '--timeout') options.timeout = Number(value())
  else if (flag === '--shard' || flag === '--part') {
    const [k, n, ...rest] = value().split('/').map(Number)
    if (rest.length > 0 || !Number.isInteger(k) || !Number.isInteger(n) || k < 1 || k > n) usage(`${flag} takes k/n with 1 <= k <= n`)
    if (flag === '--shard') {
      options.shard = [k, n]
      options.sharded = true
    } else options.part = [k, n]
  } else usage(`unknown option ${flag}`)
}
if (options.sample !== null && !(Number.isInteger(options.sample) && options.sample > 0)) usage('--sample takes a positive integer')
if (!Number.isInteger(options.seed) || !(options.timeout > 0)) usage('--seed and --timeout take numbers')
if (options.sharded && options.part !== null) usage('--shard and --part are two ways to split the rows: give one')
if (options.changed !== null && options.affected !== null) usage('--changed and --affected are two selections: give one')
if (options.affected !== null && options.affected.startsWith('-')) usage('--affected takes a git ref')

const table = JSON.parse(readFileSync(TABLE, 'utf8'))
/** @type {{ name: string, file: string, find: string, replace: string, tests: string[], status: 'caught' | 'retired', reason?: string, origin: string, note?: string }[]} */
const all = table.rows
const names = new Set()
for (const row of all) {
  if (names.has(row.name)) usage(`the table names "${row.name}" twice`)
  names.add(row.name)
  if (row.status === 'retired' && !row.reason) usage(`the retired row "${row.name}" has no reason`)
  if (row.status !== 'retired' && row.status !== 'caught') usage(`the row "${row.name}" has the status ${row.status}`)
}

if (options.list) {
  for (const row of all) console.log(`${row.status.padEnd(7)} ${row.file}\t${row.name}${row.status === 'retired' ? `\t(${row.reason})` : `\t${row.tests.length} test files`}`)
  console.log(`${all.length} rows: ${all.filter((row) => row.status === 'caught').length} caught, ${all.filter((row) => row.status === 'retired').length} retired`)
  process.exit(0)
}

/** A small deterministic generator, so a sample's seed names its rows. */
function generator(seed) {
  let state = (seed + 0x9e3779b9) >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = state
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** Each row's seconds as a full table measured them, by name; {} where the file is absent (every row then costs the default). */
function readCosts() {
  if (!existsSync(COSTS)) return {}
  const seconds = JSON.parse(readFileSync(COSTS, 'utf8')).seconds
  if (seconds === null || typeof seconds !== 'object' || Object.values(seconds).some((value) => !(typeof value === 'number' && value >= 0))) {
    usage(`${COSTS} holds no { seconds: { <row name>: <number> } }`)
  }
  return seconds
}

if (options.recordCosts !== null) {
  const measured = new Map()
  for (const line of readFileSync(options.recordCosts, 'utf8').split('\n')) {
    const found = line.match(/mutation-row (\d+(?:\.\d+)?) \S+ (.+?)\s*$/)
    if (found && names.has(found[2])) measured.set(found[2], Math.max(1, Math.round(Number(found[1]))))
  }
  const before = readCosts()
  const seconds = {}
  for (const row of all) {
    const value = measured.get(row.name) ?? before[row.name]
    if (value !== undefined) seconds[row.name] = value
  }
  const description =
    "Each row's seconds in a full table run, from its `mutation-row` lines (mutation-check.mjs --record-costs <log>). " +
    'Only the pull request parts read it, to balance them: a row it does not name costs the mean of its file\'s rows, or of all. ' +
    'It never decides which rows run.'
  writeFileSync(COSTS, `${JSON.stringify({ description, seconds }, null, 1)}\n`)
  console.log(`${measured.size} rows timed by the log; ${Object.keys(seconds).length} of ${all.length} rows have a cost`)
  process.exit(0)
}

/** A path as the table names files: relative to the package, with forward slashes. */
const inPackage = (repositoryPath) => relative(PACKAGE, join(REPOSITORY, repositoryPath)).split(sep).join('/')
const inRepository = (packagePath) => relative(REPOSITORY, join(PACKAGE, packagePath)).split(sep).join('/')

function git(args, what) {
  const done = spawnSync('git', args, { cwd: REPOSITORY, encoding: 'utf8', maxBuffer: 256 * 1024 * 1024 })
  if (done.status !== 0) usage(`${what} failed: ${done.stderr}`)
  return done.stdout
}

/** The file's text at the ref, or null where the ref has no such file. */
function atRef(ref, packagePath) {
  const done = spawnSync('git', ['show', `${ref}:${inRepository(packagePath)}`], { cwd: REPOSITORY, encoding: 'utf8', maxBuffer: 256 * 1024 * 1024 })
  return done.status === 0 ? done.stdout : null
}

const parsedOrNull = (text) => {
  try {
    return text === null ? null : JSON.parse(text)
  } catch {
    return null
  }
}

/** A tsconfig `include` or `exclude` pattern as TypeScript reads it: a name with no wildcard also covers everything under it. */
function patternOf(glob) {
  const body = glob
    .replace(/^\.\//, '')
    .split(/(\*\*\/|\*|\?)/)
    .map((part) => (part === '**/' ? '(?:[^/]+/)*' : part === '*' ? '[^/]*' : part === '?' ? '[^/]' : part.replace(/[.+^${}()|[\]\\]/g, '\\$&')))
    .join('')
  return new RegExp(`^${body}(?:/.*)?$`)
}

/** Whether the build ships the file: inside the package, under an `include` of tsconfig.build.json and no `exclude`. */
function shipping() {
  const text = existsSync(join(PACKAGE, 'tsconfig.build.json')) ? readFileSync(join(PACKAGE, 'tsconfig.build.json'), 'utf8') : null
  const config = parsedOrNull(text)
  if (config === null) usage('tsconfig.build.json does not parse as JSON, so what the build ships is not known')
  const include = (config.include ?? ['**/*']).map(patternOf)
  const exclude = (config.exclude ?? []).map(patternOf)
  return (file) => !file.startsWith('../') && include.some((pattern) => pattern.test(file)) && !exclude.some((pattern) => pattern.test(file))
}

/** The files a vitest configuration loads before every test file (`setupFiles`, `globalSetup`) and the environment it names. */
function vitestConfiguration() {
  const path = join(PACKAGE, 'vitest.config.ts')
  const text = existsSync(path) ? readFileSync(path, 'utf8') : ''
  const setup = []
  for (const key of ['setupFiles', 'globalSetup']) {
    if (!new RegExp(`\\b${key}\\b`).test(text)) continue
    const value = text.match(new RegExp(`\\b${key}\\s*:\\s*(\\[[^\\]]*\\]|'[^']*'|"[^"]*")`))
    const named = value ? [...value[1].matchAll(/'([^']*)'|"([^"]*)"/g)].map((found) => found[1] ?? found[2]) : []
    // Refused rather than read as none: a setup file this cannot name would leave every row's change unchosen.
    if (named.length === 0) usage(`vitest.config.ts names ${key}, but not as string literals this script can read`)
    setup.push(...named.map((file) => file.replace(/^\.\//, '')))
  }
  const environment = text.match(/\benvironment\s*:\s*['"]([^'"]+)['"]/)?.[1]
  return { setup, environment: environment === undefined || environment === 'node' ? null : environment }
}

/** The relative modules a file imports or re-exports, statically or dynamically, as written. */
function importsOf(text) {
  const found = []
  for (const pattern of [/\bfrom\s*['"](\.{1,2}\/[^'"]+)['"]/g, /\bimport\s*\(\s*['"](\.{1,2}\/[^'"]+)['"]\s*\)/g, /\bimport\s+['"](\.{1,2}\/[^'"]+)['"]/g]) {
    for (const match of text.matchAll(pattern)) found.push(match[1])
  }
  return found
}

/** A file whose text runs: its imports are followed, and, where the build does not ship it, the paths it names. */
const CODE = /\.[cm]?[jt]sx?$/

/**
 * A script's string literals, and its text with them and its comments blanked out: a small lexer of comments,
 * quoted and template literals and regular expression literals, so that a quote or a backtick in a comment or
 * a pattern does not pair with a real one. Each literal is { value, start, end, template }, where `template`
 * marks a template literal's text before its first `${`; the text after a substitution is not kept.
 */
function lex(text) {
  const literals = []
  const out = text.split('')
  const mask = (from, to) => {
    for (let at = from; at < to; at++) if (out[at] !== '\n') out[at] = ' '
  }
  /** Where a `/` starts a regular expression rather than a division: after an operator, an opening, or a keyword. */
  const startsPattern = (at) => {
    let back = at - 1
    while (back >= 0 && /\s/.test(out[back])) back--
    if (back < 0) return true
    if (/[\w$]/.test(out[back])) {
      const word = out.slice(Math.max(0, back - 12), back + 1).join('').match(/[\w$]+$/)[0]
      return ['return', 'typeof', 'case', 'in', 'of', 'void', 'throw', 'delete', 'new', 'else', 'do', 'yield', 'await'].includes(word)
    }
    return !/[)\]]/.test(out[back])
  }
  /** The text of a quoted or template literal from `from`, up to a closing character `close` (and `${` in a template). */
  const read = (from, close, template) => {
    let at = from
    let value = ''
    while (at < text.length && text[at] !== close && !(template && text[at] === '$' && text[at + 1] === '{') && (template || text[at] !== '\n')) {
      if (text[at] === '\\') {
        value += text[at + 1] ?? ''
        at += 2
      } else value += text[at++]
    }
    return { value, at }
  }
  const substitutions = []
  let braces = 0
  for (let at = 0; at < text.length; ) {
    const char = text[at]
    const next = text[at + 1]
    if (char === '/' && next === '/') {
      const end = text.indexOf('\n', at)
      const stop = end < 0 ? text.length : end
      mask(at, stop)
      at = stop
    } else if (char === '/' && next === '*') {
      const end = text.indexOf('*/', at + 2)
      const stop = end < 0 ? text.length : end + 2
      mask(at, stop)
      at = stop
    } else if (char === "'" || char === '"') {
      const { value, at: close } = read(at + 1, char, false)
      const end = Math.min(close + 1, text.length)
      literals.push({ value, start: at, end, template: false })
      mask(at, end)
      at = end
    } else if (char === '`' || (char === '}' && substitutions.length > 0 && substitutions[substitutions.length - 1] === braces)) {
      const head = char === '`'
      if (!head) substitutions.pop()
      const { value, at: close } = read(at + 1, '`', true)
      const opens = text[close] === '$'
      const end = Math.min(close + (opens ? 2 : 1), text.length)
      if (head) literals.push({ value, start: at, end, template: opens })
      mask(at, end)
      if (opens) substitutions.push(braces)
      at = end
    } else if (char === '/' && startsPattern(at)) {
      let close = at + 1
      for (let inClass = false; close < text.length && text[close] !== '\n'; close++) {
        if (text[close] === '\\') close++
        else if (text[close] === '[') inClass = true
        else if (text[close] === ']') inClass = false
        else if (text[close] === '/' && !inClass) break
      }
      let end = Math.min(close + 1, text.length)
      while (end < text.length && /[a-z]/.test(text[end])) end++
      mask(at, end)
      at = end
    } else {
      if (char === '{') braces++
      else if (char === '}') braces--
      at++
    }
  }
  return { literals, code: out.join('') }
}

/** The calls whose arguments are paths: a bare word (no `/` or `.`) names a path only as one of their arguments. */
const PATH_CALLS = new Set(['join', 'resolve', 'URL', 'readFileSync', 'readFile', 'readdirSync', 'readdir', 'existsSync', 'statSync', 'stat', 'lstatSync', 'opendirSync', 'createReadStream'])

/**
 * The strings a script may name a path with, as written: each literal that holds a `/` or a `.` and is not
 * an import's specifier (importsOf follows those); a bare word only as an argument of a path call
 * (PATH_CALLS), since bare words are mostly names (a tool, an event) that a directory of the package happens
 * to share; each run of literals separated by commas, joined with `/` (`join(here, '..', 'scripts', 'x.mjs')`
 * names `../scripts/x.mjs`); and, as a `prefix`, a literal followed by `+` or a template literal's text before
 * its first `${` (a path the test finishes at run time, of which only the directory is known).
 */
function pathsOf(text) {
  const { literals, code } = lex(text)
  /** The name of the call whose argument list holds the position, or null: the innermost open parenthesis of the statement. */
  const callAround = (at) => {
    let depth = 0
    for (let back = at - 1; back >= 0 && at - back < 2000; back--) {
      const char = code[back]
      if (char === ')' || char === ']') depth++
      else if (char === '(' || char === '[') {
        if (depth === 0) return char === '(' ? code.slice(Math.max(0, back - 80), back).match(/([A-Za-z_$][\w$]*)\s*$/)?.[1] ?? null : null
        depth--
      } else if (depth === 0 && (char === ';' || char === '{' || char === '}')) return null
    }
    return null
  }
  const found = []
  let run = []
  const closeRun = () => {
    if (run.length > 1) found.push({ value: run.map((one) => one.value).join('/'), prefix: false })
    run = []
  }
  for (const [at, one] of literals.entries()) {
    const specifier = /\b(?:from|import)\s*\(?\s*$/.test(code.slice(Math.max(0, one.start - 40), one.start))
    const prefix = one.template || /^\s*\+/.test(code.slice(one.end, one.end + 8))
    if (!specifier && (/[/.]/.test(one.value) || PATH_CALLS.has(callAround(one.start)))) found.push({ value: one.value, prefix })
    const previous = literals[at - 1]
    if (previous && run.length > 0 && !one.template && !previous.template && /^\s*,\s*$/.test(code.slice(previous.end, one.start))) run.push(one)
    else {
      closeRun()
      if (!one.template) run = [one]
    }
  }
  closeRun()
  return found
}

/**
 * The relative modules a file loads at run time: importsOf less the imports the test transform erases (`import
 * type … from`, `export type … from`, and `import('…')` as a type: after `typeof`, or followed by a member other
 * than `then`, `catch` or `finally` without an `await`). A setup file's reach through shipped modules follows
 * only these, since a type-only import loads nothing into a test's environment.
 */
function runtimeImportsOf(text) {
  const found = []
  const clause = String.raw`(?:[\w$]+\s*,\s*)?(?:\{[^}]*\}|\*(?:\s+as\s+[\w$]+)?|[\w$]+)`
  for (const match of text.matchAll(new RegExp(String.raw`(?:^|[\n;])\s*(?:import|export)(\s+type)?\s+${clause}\s*from\s*['"](\.{1,2}\/[^'"]+)['"]`, 'g'))) {
    if (!match[1]) found.push(match[2])
  }
  for (const match of text.matchAll(/\bimport\s+['"](\.{1,2}\/[^'"]+)['"]/g)) found.push(match[1])
  for (const match of text.matchAll(/(\btypeof\s+|\bawait\s+)?\bimport\s*\(\s*['"](\.{1,2}\/[^'"]+)['"]\s*\)(\s*\.\s*([\w$]+))?/g)) {
    const asType = match[1]?.startsWith('typeof') || (!match[1] && match[4] !== undefined && !['then', 'catch', 'finally'].includes(match[4]))
    if (!asType) found.push(match[2])
  }
  return found
}

/**
 * For each start (a test file or a setup file), what it reaches: `files`, itself and each file it imports or
 * names, and `directories`, each directory it names, as package paths ending in `/`. A start in `throughShipped`
 * (the vitest setup files) follows the imports that load at run time through every file; any other follows
 * every import and stops at a file the build ships. `gone`
 * holds the package paths of files the change deleted, which still resolve.
 */
function reach(starts, shipped, gone, throughShipped = new Set()) {
  const inRepositoryTree = (file) => !relative(REPOSITORY, join(PACKAGE, file)).startsWith('..')
  const kinds = new Map()
  /** 'file', 'directory' or null, asked of the file system once a path. */
  const kind = (path) => {
    if (!kinds.has(path)) {
      let found = null
      if (inRepositoryTree(path)) {
        try {
          const stat = statSync(join(PACKAGE, path))
          found = stat.isFile() ? 'file' : stat.isDirectory() ? 'directory' : null
        } catch {
          /* nothing there */
        }
      }
      kinds.set(path, found)
    }
    return kinds.get(path)
  }
  const isFile = (file) => gone.has(file) || kind(file) === 'file'
  const isDirectory = (directory) => kind(directory) === 'directory' || [...gone].some((file) => file.startsWith(`${directory}/`))
  /** A path as the table names files, from a package path that may hold `..` and `.` segments. */
  const normal = (path) => inPackage(relative(REPOSITORY, join(PACKAGE, path)))
  const resolveFrom = (from, specifier) => {
    const base = join(dirname(from), specifier).split(sep).join('/')
    const candidates = [base, ...['.ts', '.tsx', '.mts', '.cts', '.js', '.mjs', '.cjs', '.json'].map((extension) => base + extension), `${base}/index.ts`, `${base}/index.js`]
    if (/\.[cm]?js$/.test(base)) candidates.unshift(base.replace(/js$/, 'ts'))
    return candidates.find(isFile)
  }
  /**
   * What a path the file names reaches: resolved against the file's directory (`new URL(path, import.meta.url)`,
   * `join(import.meta.dirname, path)`) and against the package directory (vitest's working directory, which a
   * bare `readFileSync(path)` reads from). A file, a directory, or nothing; a prefix reaches its directory.
   */
  const named = (from, { value, prefix }) => {
    let path = value
    if (prefix) path = path.slice(0, path.lastIndexOf('/') + 1)
    // Not a path: one with nothing but dots and slashes would name the file's own directory or the package, a
    // URL or a module name (`node:fs`) names no file here, and an absolute path is outside the repository.
    if (!/[A-Za-z0-9_]/.test(path) || /[\s:\\]/.test(path) || path.startsWith('/') || path.length > 400) return []
    const hits = []
    for (const base of [dirname(from), '.']) {
      const candidate = normal(join(base, path).split(sep).join('/'))
      if (!prefix && isFile(candidate)) hits.push({ file: candidate })
      else if (isDirectory(candidate)) hits.push({ directory: `${candidate}/` })
    }
    return hits
  }
  const edges = new Map()
  const edgesFrom = (file) => {
    if (!edges.has(file)) {
      let text = ''
      try {
        text = readFileSync(join(PACKAGE, file), 'utf8')
      } catch {
        /* a deleted file imports and names nothing now */
      }
      const resolved = (specifiers) => [...new Set(specifiers.map((specifier) => resolveFrom(file, specifier)).filter(Boolean))]
      const files = new Set()
      const directories = new Set()
      if (CODE.test(file) && !shipped(file)) {
        for (const path of pathsOf(text)) {
          for (const hit of named(file, path)) {
            if (hit.file !== undefined) files.add(hit.file)
            else directories.add(hit.directory)
          }
        }
      }
      edges.set(file, { imports: resolved(importsOf(text)), loads: resolved(runtimeImportsOf(text)), files: [...files], directories: [...directories] })
    }
    return edges.get(file)
  }
  const reached = new Map()
  for (const start of starts) {
    const through = throughShipped.has(start)
    const files = new Set([start])
    const directories = new Set()
    const pending = [start]
    while (pending.length > 0) {
      const { imports, loads, files: namedFiles, directories: namedDirectories } = edgesFrom(pending.pop())
      for (const directory of namedDirectories) directories.add(directory)
      for (const next of namedFiles) {
        if (files.has(next) || shipped(next)) continue
        files.add(next)
        pending.push(next)
      }
      for (const next of through ? loads : imports) {
        if (files.has(next) || (!through && shipped(next))) continue
        files.add(next)
        pending.push(next)
      }
    }
    reached.set(start, { files, directories, through })
  }
  return reached
}

/** The changed files a start reaches: the files it reaches, and those under a directory it names that the build does not ship (any, for a setup file). */
function reachedChanges(reachedFrom, changed, shipped) {
  const { files, directories, through } = reachedFrom
  const hits = [...files].filter((file) => changed.has(file))
  const under = [...directories]
  for (const file of changed) {
    if (files.has(file) || (!through && shipped(file))) continue
    if (under.some((directory) => file.startsWith(directory))) hits.push(file)
  }
  return hits
}

/**
 * The lockfile entries the test toolchain resolves to, as `path version integrity` lines: the roots and
 * everything they depend on (`dependencies`, `optionalDependencies`), by npm's nested lookup. Null when the
 * text is not a lockfile with `packages`.
 */
function toolchainEntries(text, roots) {
  const lock = parsedOrNull(text)
  if (lock === null || typeof lock.packages !== 'object' || lock.packages === null) return null
  const packages = lock.packages
  const find = (from, name) => {
    for (let at = from; ; ) {
      const candidate = `${at === '' ? '' : `${at}/`}node_modules/${name}`
      if (packages[candidate]) return packages[candidate].link ? packages[candidate].resolved : candidate
      if (at === '') return null
      const parent = at.lastIndexOf('/node_modules/')
      at = parent >= 0 ? at.slice(0, parent) : ''
    }
  }
  const seen = new Set()
  const pending = roots.map((name) => find(inRepository('.'), name)).filter((path) => path !== null)
  if (pending.length === 0) return null
  while (pending.length > 0) {
    const path = pending.pop()
    if (seen.has(path)) continue
    seen.add(path)
    const entry = packages[path] ?? {}
    for (const name of Object.keys({ ...entry.dependencies, ...entry.optionalDependencies })) {
      const found = find(path, name)
      if (found !== null && !seen.has(found)) pending.push(found)
    }
  }
  return [...seen].sort().map((path) => `${path} ${packages[path]?.version} ${packages[path]?.integrity ?? packages[path]?.resolved}`)
}

/**
 * The --affected selection: { whole: [reasons], why: Map(row name -> reason) }. A row is chosen when `whole`
 * is not empty or `why` has it.
 */
function affected(ref) {
  git(['rev-parse', '--verify', '--quiet', `${ref}^{commit}`], `resolving ${ref}`)
  // Tracked files only: a file the build or an install leaves untracked must not make a part's rows differ from the plan's.
  const listed = git(['diff', '--name-only', '--no-renames', ref, '--'], `git diff against ${ref}`)
  const changed = new Set(listed.split('\n').filter(Boolean).map(inPackage))
  const gone = new Set([...changed].filter((file) => !existsSync(join(PACKAGE, file))))
  const whole = []
  const why = new Map()
  const choose = (row, reason) => {
    if (!why.has(row.name)) why.set(row.name, reason)
  }

  for (const [file, what] of [
    ['scripts/mutation-check.mjs', 'the runner, which applies every row and decides every verdict'],
    ['vitest.config.ts', 'the configuration of every run'],
    ['tsconfig.json', 'read by the build and by the test transform for every file'],
    ['tsconfig.build.json', 'what the build ships, which decides what a test file reaches'],
  ]) {
    if (changed.has(file)) whole.push(`${file} changed: ${what}`)
  }

  if (changed.has('scripts/mutation-rows.json')) {
    const before = parsedOrNull(atRef(ref, 'scripts/mutation-rows.json'))
    const { rows: _now, ...nowRest } = table
    if (before === null || !Array.isArray(before.rows)) whole.push('scripts/mutation-rows.json changed, and does not parse as a table at the ref')
    else {
      const { rows: _then, ...thenRest } = before
      if (JSON.stringify(nowRest) !== JSON.stringify(thenRest)) whole.push('scripts/mutation-rows.json changed in more than its rows')
      const then = new Map(before.rows.map((row) => [row.name, JSON.stringify(row)]))
      for (const row of all) {
        if (!then.has(row.name)) choose(row, 'added to the table')
        else if (then.get(row.name) !== JSON.stringify(row)) choose(row, 'changed in the table')
      }
    }
  }

  /** A file at the repository's root, as the change names it. */
  const repositoryFile = (path) => inPackage(path)
  if (changed.has(repositoryFile('dev.json'))) {
    const node = (text) => JSON.stringify(parsedOrNull(text)?.toolchains?.node ?? null)
    const now = node(existsSync(join(REPOSITORY, 'dev.json')) ? readFileSync(join(REPOSITORY, 'dev.json'), 'utf8') : null)
    const then = node(atRef(ref, repositoryFile('dev.json')))
    if (now === 'null' || now !== then) whole.push("dev.json changed the Node release every job installs (toolchains.node)")
  }

  const vitest = vitestConfiguration()
  if (changed.has(repositoryFile('package-lock.json'))) {
    const roots = ['vitest', 'typescript', ...(vitest.environment ? [vitest.environment] : [])]
    const now = toolchainEntries(existsSync(join(REPOSITORY, 'package-lock.json')) ? readFileSync(join(REPOSITORY, 'package-lock.json'), 'utf8') : null, roots)
    const then = toolchainEntries(atRef(ref, repositoryFile('package-lock.json')), roots)
    if (now === null || then === null || now.join('\n') !== then.join('\n')) whole.push(`package-lock.json changed the test toolchain (${roots.join(', ')} or what they depend on)`)
  }

  const shipped = shipping()
  const tests = [...new Set(all.flatMap((row) => row.tests))]
  const reached = reach([...vitest.setup, ...tests], shipped, gone, new Set(vitest.setup))
  for (const setup of vitest.setup) {
    const hit = reachedChanges(reached.get(setup), changed, shipped)
    if (hit.length > 0) whole.push(`${hit.join(', ')} changed: loaded before every test file (vitest setup ${setup})`)
  }

  const reaching = new Map()
  for (const test of tests) {
    const hit = reachedChanges(reached.get(test), changed, shipped)
    if (hit.length > 0) reaching.set(test, hit)
  }
  for (const row of all) {
    if (changed.has(row.file)) choose(row, `its file ${row.file} changed`)
    for (const test of row.tests) {
      const hit = reaching.get(test)
      if (hit) choose(row, hit[0] === test ? `its test ${test} changed` : `its test ${test} reaches ${hit.join(', ')}, which changed`)
    }
  }
  return { whole, why }
}

let chosen = all.filter((row) => options.rows.length === 0 || options.rows.some((text) => row.name.includes(text)))
if (options.changed !== null) {
  const diff = spawnSync('git', ['diff', '--name-only', options.changed, '--', 'packages/harness'], { cwd: REPOSITORY, encoding: 'utf8' })
  if (diff.status !== 0) usage(`git diff against ${options.changed} failed: ${diff.stderr}`)
  const changed = new Set(diff.stdout.split('\n').filter(Boolean).map((path) => path.replace(/^packages\/harness\//, '')))
  chosen = chosen.filter((row) => changed.has(row.file))
}
let selection = null
if (options.affected !== null) {
  selection = affected(options.affected)
  if (selection.whole.length === 0) chosen = chosen.filter((row) => selection.why.has(row.name))
}
if (options.sample !== null && chosen.length > options.sample) {
  const next = generator(options.seed)
  const keyed = chosen.map((row) => ({ row, key: next() }))
  keyed.sort((a, b) => a.key - b.key)
  const kept = new Set(keyed.slice(0, options.sample).map((entry) => entry.row.name))
  chosen = chosen.filter((row) => kept.has(row.name))
}
chosen = chosen.filter((_, at) => at % options.shard[1] === options.shard[0] - 1)

/** Each chosen row's estimated seconds: its measured cost, else the mean of its file's measured rows, else of all. Retired rows cost nothing. */
function estimates(rows) {
  const costs = readCosts()
  const measured = all.filter((row) => costs[row.name] !== undefined)
  const mean = (list) => list.reduce((sum, row) => sum + costs[row.name], 0) / list.length
  const overall = measured.length > 0 ? mean(measured) : 60
  const byFile = new Map()
  for (const row of measured) byFile.set(row.file, [...(byFile.get(row.file) ?? []), row])
  return new Map(rows.map((row) => [row.name, row.status === 'retired' ? 0 : costs[row.name] ?? (byFile.has(row.file) ? mean(byFile.get(row.file)) : overall)]))
}

/**
 * The rows in n parts: the costliest first, each to the part with the least estimated time so far (the lowest
 * number on a tie), each part's rows then in the table's order. The same rows and costs make the same parts.
 */
function partition(rows, n) {
  const cost = estimates(rows)
  const order = rows.map((row, at) => ({ row, at })).sort((a, b) => cost.get(b.row.name) - cost.get(a.row.name) || a.at - b.at)
  const loads = Array.from({ length: n }, () => 0)
  const parts = Array.from({ length: n }, () => [])
  for (const { row, at } of order) {
    let least = 0
    for (let part = 1; part < n; part++) if (loads[part] < loads[least]) least = part
    loads[least] += cost.get(row.name)
    parts[least].push({ row, at })
  }
  return parts.map((part) => part.sort((a, b) => a.at - b.at).map((entry) => entry.row))
}

/**
 * How many parts of about PART_SECONDS the rows take: none for no row to run, at most one a row and MAX_PARTS.
 * A whole-table plan takes WHOLE_PARTS, whatever the rows cost.
 */
function partsFor(rows, whole) {
  const runnable = rows.filter((row) => row.status === 'caught')
  if (runnable.length === 0) return 0
  if (whole) return WHOLE_PARTS
  const total = [...estimates(runnable).values()].reduce((sum, seconds) => sum + seconds, 0)
  return Math.min(MAX_PARTS, runnable.length, Math.max(1, Math.ceil(total / PART_SECONDS)))
}

if (options.plan) {
  if (selection !== null) {
    for (const reason of selection.whole) console.log(`whole table: ${reason}`)
    if (selection.whole.length === 0) {
      const counts = new Map()
      for (const row of chosen) counts.set(selection.why.get(row.name), (counts.get(selection.why.get(row.name)) ?? 0) + 1)
      for (const [reason, count] of counts) console.log(`chosen: ${count} row${count === 1 ? '' : 's'}, ${reason}`)
    }
  }
  for (const row of chosen) console.log(`row: ${row.name}${row.status === 'retired' ? ' (retired: listed, not run)' : ''}`)
  const runnable = chosen.filter((row) => row.status === 'caught')
  const seconds = [...estimates(runnable).values()].reduce((sum, value) => sum + value, 0)
  const whole = selection !== null && selection.whole.length > 0
  const parts = partsFor(chosen, whole)
  const cost = estimates(runnable)
  const longest = parts === 0 ? 0 : Math.max(...partition(runnable, parts).map((part) => part.reduce((sum, row) => sum + cost.get(row.name), 0)))
  console.log(`${chosen.length} rows chosen: ${runnable.length} to run, ${chosen.length - runnable.length} retired; about ${Math.round(seconds / 60)} minutes of rows in ${parts} part${parts === 1 ? '' : 's'}, the longest about ${Math.round(longest / 60)}`)
  console.log(`parallel=${whole ? WHOLE_PARALLEL : PARALLEL}`)
  console.log(`parts=${parts}`)
  process.exit(0)
}

if (options.part !== null) {
  const [k, n] = options.part
  const runnable = chosen.filter((row) => row.status === 'caught')
  const mine = new Set(partition(runnable, n)[k - 1].map((row) => row.name))
  // A retired row runs in no part; the first lists it.
  chosen = chosen.filter((row) => mine.has(row.name) || (row.status === 'retired' && k === 1))
}

if (options.names) {
  for (const row of chosen) console.log(row.name)
  process.exit(0)
}

const retired = chosen.filter((row) => row.status === 'retired')
const runnable = chosen.filter((row) => row.status === 'caught')

/** How many times the row's find text occurs in the file as it stands. */
function occurrences(text, find) {
  if (find === '') return 0
  let count = 0
  for (let at = text.indexOf(find); at >= 0; at = text.indexOf(find, at + find.length)) count++
  return count
}

/**
 * Where a parse error is, from the error's own fields: `file:line:column` from its `loc` (the column
 * one-based, as the parser's code frame prints it), else its `id`, the file; the first of the error's
 * and its `errors`' that says. A message whose line is too long for a code frame names no place, and
 * these still do (agent#348). Undefined where none says.
 */
function located(error) {
  if (error === null || typeof error !== 'object') return undefined
  for (const held of [error, ...(Array.isArray(error.errors) ? error.errors : [])]) {
    const loc = held?.loc
    const file = typeof loc?.file === 'string' ? loc.file : typeof held?.id === 'string' ? held.id : undefined
    if (file !== undefined && Number.isInteger(loc?.line) && Number.isInteger(loc?.column)) return `${file}:${loc.line}:${loc.column + 1}`
    if (typeof held?.id === 'string') return held.id
  }
  return undefined
}

/** A load error as one line of a table cell: no colour codes, no scratch path, no `|`, bounded. */
function oneLine(message, scratch, error) {
  let text = String(message ?? '').replace(/\x1b\[[0-9;]*m/g, '')
  if (scratch) text = text.split(`${scratch}/`).join('')
  const lines = text.split('\n').map((line) => line.trim()).filter((line) => /[A-Za-z0-9]/.test(line) && !/^[│╭╰─]/.test(line))
  let at = text.match(/[\w./-]+:\d+:\d+/)?.[0] ?? located(error)
  if (at !== undefined && scratch) at = at.split(`${scratch}/`).join('')
  let shown = lines.slice(0, 2).join(' ')
  if (at !== undefined && !shown.includes(at)) shown += ` (at ${at})`
  shown = shown.replace(/\|/g, '/')
  return shown.length > 300 ? `${shown.slice(0, 297)}...` : shown
}

/** Whether a file's text parses as the test run would load it: the error, or null. Files of other kinds are not asked. */
let transform = null
async function parseError(file, text) {
  try {
    if (/\.json$/.test(file)) JSON.parse(text)
    else if (/\.[cm]?[jt]sx?$/.test(file)) {
      transform ??= (await import('vite')).transformWithOxc
      await transform(text, file)
    }
    return null
  } catch (error) {
    return oneLine(error?.message ?? error, undefined, error)
  }
}

if (options.check) {
  let bad = 0
  /** Each file's own parse error, asked once: a row is not blamed for a file that does not parse without it. */
  const unmutated = new Map()
  for (const row of runnable) {
    const path = join(PACKAGE, row.file)
    const text = existsSync(path) ? readFileSync(path, 'utf8') : null
    const count = text === null ? 0 : occurrences(text, row.find)
    if (count !== 1) {
      bad++
      console.log(`DOES NOT APPLY (${count} matches in ${row.file}): ${row.name}`)
    } else {
      if (!unmutated.has(row.file)) {
        const error = await parseError(row.file, text)
        unmutated.set(row.file, error)
        if (error !== null) {
          bad++
          console.log(`DOES NOT LOAD WITH NO MUTANT (${row.file}: ${error})`)
        }
      }
      if (unmutated.get(row.file) === null) {
        const error = await parseError(row.file, text.replace(row.find, () => row.replace))
        if (error !== null) {
          bad++
          console.log(`BROKEN (${row.file} does not load under the mutant: ${error}): ${row.name}`)
        }
      }
    }
    for (const test of row.tests) if (!existsSync(join(PACKAGE, test))) {
      bad++
      console.log(`NO SUCH TEST FILE ${test}: ${row.name}`)
    }
  }
  console.log(`${runnable.length} rows checked, ${bad} problems; ${retired.length} retired`)
  process.exit(bad === 0 ? 0 : 1)
}

if (runnable.length === 0 && !options.noMutant) {
  console.log(`no row chosen to run (${retired.length} retired)`)
  process.exit(0)
}

// The scratch copy: the repository's files as the checkout has them, so that a test reading the
// corpus, the Go sources, the scripts or the generated pages finds them; the built package, which
// the generated reference reads; and the installed packages by link.
const scratch = mkdtempSync(join(tmpdir(), 'mutation-'))
const copy = join(scratch, 'packages', 'harness')
const listed = spawnSync('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard'], { cwd: REPOSITORY, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 })
if (listed.status !== 0) usage(`git ls-files failed: ${listed.stderr}`)
for (const path of listed.stdout.split('\0').filter(Boolean)) {
  // A file deleted from the working tree is still listed; what the checkout does not have is not copied.
  if (existsSync(join(REPOSITORY, path))) cpSync(join(REPOSITORY, path), join(scratch, path), { recursive: true, verbatimSymlinks: true })
}
if (existsSync(join(PACKAGE, 'dist'))) cpSync(join(PACKAGE, 'dist'), join(copy, 'dist'), { recursive: true })
symlinkSync(join(REPOSITORY, 'node_modules'), join(scratch, 'node_modules'), 'dir')
process.on('exit', () => rmSync(scratch, { recursive: true, force: true }))
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => process.exit(130))

const VITEST = join(REPOSITORY, 'node_modules', 'vitest', 'vitest.mjs')
if (!existsSync(VITEST)) usage('vitest is not installed: run npm ci first')

/**
 * One vitest run in the scratch copy: the files named, or the whole suite.
 * Resolves to the names of the tests that failed, [] where none did, or { undecided } where
 * the run timed out or ran nothing and no test file failed to load. The array's `unloaded` holds
 * [file, error] for each test file that did not load: it ran no test, so it can fail none.
 */
function run(files, report, excluded = []) {
  return new Promise((done) => {
    const args = [VITEST, 'run', ...files, ...excluded.flatMap((file) => ['--exclude', `**/${file}`]), '--reporter=json', `--outputFile=${report}`]
    const child = spawn(process.execPath, args, { cwd: copy, detached: true, stdio: ['ignore', 'ignore', 'ignore'] })
    const timer = setTimeout(() => {
      try {
        process.kill(-child.pid, 'SIGKILL')
      } catch {
        /* already gone */
      }
      done({ undecided: `no answer inside ${options.timeout} s` })
    }, options.timeout * 1000)
    child.on('exit', () => {
      clearTimeout(timer)
      // Anything the run left behind goes with its group.
      try {
        process.kill(-child.pid, 'SIGKILL')
      } catch {
        /* nothing left */
      }
      let parsed
      try {
        parsed = JSON.parse(readFileSync(report, 'utf8'))
      } catch {
        return done({ undecided: 'the run wrote no report' })
      }
      const failed = []
      const unloaded = []
      let ran = 0
      for (const file of parsed.testResults ?? []) {
        const name = file.name.replace(/^.*\/packages\/harness\//, '')
        if (file.status === 'failed' && (file.assertionResults ?? []).length === 0) unloaded.push([name, oneLine(file.message, scratch)])
        for (const test of file.assertionResults ?? []) {
          ran++
          if (test.status === 'failed') failed.push(`${name} > ${test.fullName}`)
        }
      }
      if (ran === 0 && failed.length === 0 && unloaded.length === 0) return done({ undecided: 'the run ran no test' })
      done(Object.assign(failed, { unloaded }))
    })
  })
}

/** Test files that fail for any mutant that moves a line: a row's own selection may name one, and the whole suite's run leaves it out. */
const LINE_SENSITIVE = ['providers-reference.test.ts']
let reportNumber = 0
const nextReport = () => join(scratch, `report-${reportNumber++}.json`)
const fileOf = (failure) => failure.split(' > ')[0]

if (options.noMutant) {
  const answer = await run([], nextReport())
  if (!Array.isArray(answer)) {
    console.log(`the whole suite with no mutant decided nothing: ${answer.undecided}`)
    process.exit(1)
  }
  for (const failure of answer) console.log(`fails with no mutant: ${failure}`)
  for (const [file, error] of answer.unloaded) console.log(`does not load with no mutant: ${file}: ${error}`)
  console.log(`the whole suite with no mutant: ${answer.length} failed, ${answer.unloaded.length} test file${answer.unloaded.length === 1 ? '' : 's'} did not load`)
  process.exit(answer.length === 0 && answer.unloaded.length === 0 ? 0 : 1)
}

/** What each test file fails with no mutant, from one run of it: a file is asked once. */
const noMutant = new Map()
/** The test files that do not load with no mutant, from the same runs. */
const unloadedWithNoMutant = new Set()
async function failingWithNoMutant(files) {
  const unknown = [...new Set(files)].filter((file) => !noMutant.has(file))
  if (unknown.length > 0) {
    const answer = await run(unknown, nextReport())
    if (!Array.isArray(answer)) return answer
    for (const file of unknown) noMutant.set(file, new Set())
    for (const failure of answer) {
      noMutant.get(fileOf(failure))?.add(failure)
      console.error(`mutation-baseline fails with no mutant: ${failure}`)
    }
    for (const [file, error] of answer.unloaded) {
      unloadedWithNoMutant.add(file)
      console.error(`mutation-baseline does not load with no mutant: ${file}: ${error}`)
    }
  }
  return new Set(files.flatMap((file) => [...noMutant.get(file)]))
}
/** The failures that are the mutant's: those of the answer that do not also fail with no mutant. */
async function beyondNoMutant(failures) {
  const clean = await failingWithNoMutant(failures.map(fileOf))
  return clean instanceof Set ? failures.filter((failure) => !clean.has(failure)) : clean
}

const results = []
/** One line per row as it ends, on the standard error stream: a shard stopped at its limit prints no
 * table, and a row's cost runs from seconds to many minutes (agent#281). */
const finished = (row, started) => {
  const last = results[results.length - 1]
  console.error(`mutation-row ${((Date.now() - started) / 1000).toFixed(1)} ${last.verdict.replace(/ /g, '-')} ${row.name}`)
}
const shown = (how, failures) => (options.verbose ? `${how}: ${failures.join('; ')}` : `${how}: ${failures[0]}${failures.length > 1 ? ` (+${failures.length - 1})` : ''}`)
for (const row of runnable) {
  const started = Date.now()
  const path = join(copy, row.file)
  const original = readFileSync(path, 'utf8')
  const count = occurrences(original, row.find)
  if (count !== 1) {
    results.push({ row, verdict: 'DID NOT APPLY', detail: `${count} matches of the row's find text in ${row.file}` })
    finished(row, started)
    continue
  }
  const underMutant = async (files, excluded = []) => {
    writeFileSync(path, original.replace(row.find, () => row.replace))
    try {
      return await run(files, nextReport(), excluded)
    } finally {
      writeFileSync(path, original)
    }
  }
  /** The test files that did not load under the mutant, by any run of the row: [file, error]. */
  const unloaded = new Map()
  const noteUnloaded = (answer) => {
    if (Array.isArray(answer)) for (const [file, error] of answer.unloaded) if (!unloaded.has(file)) unloaded.set(file, error)
  }
  /**
   * Where no failure of the mutant's caught the row: BROKEN when a test file that loads with no mutant
   * did not load under it, and does not load again in a run of its own under the mutant; else the
   * NOT CAUGHT this would have been. One file shows it, so the files are asked one at a time, the
   * selection's first, and the first that shows it ends the search: a mutant of a module every test
   * imports leaves nearly the whole suite unloaded, and asking all of it at once can take longer
   * than a run's bound.
   */
  const notCaught = async (how, detail) => {
    for (const file of unloaded.keys()) {
      const clean = await failingWithNoMutant([file])
      if (!(clean instanceof Set)) return results.push({ row, verdict: 'UNDECIDED', detail: `with no mutant: ${clean.undecided}` })
      if (unloadedWithNoMutant.has(file)) continue
      const again = await underMutant([file])
      if (!Array.isArray(again)) return results.push({ row, verdict: 'UNDECIDED', detail: `in its own file: ${again.undecided}` })
      const still = again.unloaded.find(([name]) => name === file)
      if (still) return results.push({ row, verdict: 'BROKEN', detail: `${how}: no test failed, and the mutant stops ${file} from loading: ${still[1]}` })
    }
    results.push({ row, verdict: 'NOT CAUGHT', detail })
  }
  const selection = !options.whole && row.tests.length > 0
  let decided = false
  if (selection) {
    const answer = await underMutant(row.tests)
    noteUnloaded(answer)
    if (Array.isArray(answer) && answer.length > 0) {
      const counted = await beyondNoMutant(answer)
      if (Array.isArray(counted) && counted.length > 0) {
        results.push({ row, verdict: 'caught', detail: shown('selected', counted) })
        decided = true
      } else if (!Array.isArray(counted)) {
        results.push({ row, verdict: 'UNDECIDED', detail: `with no mutant: ${counted.undecided}` })
        decided = true
      }
    }
  }
  if (!decided) {
    const how = selection ? 'whole, after its selection decided nothing' : 'whole'
    const answer = await underMutant([], LINE_SENSITIVE)
    noteUnloaded(answer)
    if (!Array.isArray(answer)) results.push({ row, verdict: 'UNDECIDED', detail: answer.undecided })
    else {
      const counted = answer.length > 0 ? await beyondNoMutant(answer) : []
      if (!Array.isArray(counted)) results.push({ row, verdict: 'UNDECIDED', detail: `with no mutant: ${counted.undecided}` })
      else if (counted.length === 0) await notCaught(how, `${how}: no test failed beyond the failures with no mutant`)
      else {
        // Only the whole suite saw these: they must fail again without the rest of the suite beside them.
        const again = await underMutant([...new Set(counted.map(fileOf))])
        if (!Array.isArray(again)) results.push({ row, verdict: 'UNDECIDED', detail: `in its own file: ${again.undecided}` })
        else {
          const kept = counted.filter((failure) => again.includes(failure))
          if (kept.length > 0) results.push({ row, verdict: 'caught', detail: shown(how, kept) })
          else await notCaught(how, `${how}: what failed did not fail again in its own file: ${counted[0]}`)
        }
      }
    }
  }
  finished(row, started)
}

console.log('| row | file | result |')
console.log('| --- | --- | --- |')
for (const { row, verdict, detail } of results) console.log(`| ${row.name} | ${row.file} | ${verdict}: ${detail} |`)
for (const row of retired) console.log(`| ${row.name} | ${row.file} | retired: ${row.reason} |`)
const count = (verdict) => results.filter((result) => result.verdict === verdict).length
console.log(`\n${chosen.length} rows chosen: ${count('caught')} caught, ${count('NOT CAUGHT')} not caught, ${count('BROKEN')} broken, ${count('DID NOT APPLY')} did not apply, ${count('UNDECIDED')} undecided, ${retired.length} retired`)
process.exit(count('caught') === runnable.length ? 0 : 1)
