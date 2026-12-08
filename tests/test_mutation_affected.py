"""The pull request's mutation rows (agent#400): what `mutation-check.mjs --affected` chooses, how --part
splits it, and the workflow that runs it, .github/workflows/mutation-affected.yml.

The selection tests run packages/harness/scripts/mutation-check.mjs as it stands over a small fixture
repository, with --plan, --names and --part, which choose rows and run none: no test runner is needed. The
workflow tests read the workflow file and run its own shell steps in a fixture whose HEAD is a merge commit,
as a pull request's checkout is. No remote workflow ran for any of it.
"""
import json
import math
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
RUNNER = ROOT / 'packages/harness/scripts/mutation-check.mjs'
WORKFLOW = ROOT / '.github/workflows/mutation-affected.yml'
NODE = shutil.which('node')
GIT_ENV = dict(os.environ, GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM='1',
               GIT_AUTHOR_NAME='Fixture', GIT_AUTHOR_EMAIL='fixture@example.invalid',
               GIT_COMMITTER_NAME='Fixture', GIT_COMMITTER_EMAIL='fixture@example.invalid')

H = 'packages/harness/'
LOCK = {
    'name': 'fixture', 'lockfileVersion': 3, 'requires': True,
    'packages': {
        '': {'name': 'fixture', 'workspaces': ['packages/harness']},
        'packages/harness': {'name': '@fixture/harness', 'version': '1.0.0', 'dependencies': {'left-pad': '1.0.0'},
                             'devDependencies': {'vitest': '1.0.0', 'typescript': '1.0.0', 'jsdom': '1.0.0'}},
        'node_modules/@fixture/harness': {'resolved': 'packages/harness', 'link': True},
        'node_modules/vitest': {'version': '1.0.0', 'integrity': 'sha512-vitest',
                                'dependencies': {'tinypool': '1.0.0', 'nested': '2.0.0'}},
        'node_modules/tinypool': {'version': '1.0.0', 'integrity': 'sha512-tinypool'},
        # vitest resolves its own copy; the top-level one is another package's.
        'node_modules/vitest/node_modules/nested': {'version': '2.0.0', 'integrity': 'sha512-nested-2', 'dependencies': {'deep': '2.0.0'}},
        # npm's lookup walks up one node_modules at a time: the nested copy's dependency is vitest's own copy, not
        # the root's.
        'node_modules/vitest/node_modules/deep': {'version': '2.0.0', 'integrity': 'sha512-deep-2'},
        'node_modules/deep': {'version': '1.0.0', 'integrity': 'sha512-deep-1'},
        'node_modules/nested': {'version': '1.0.0', 'integrity': 'sha512-nested-1'},
        'node_modules/typescript': {'version': '1.0.0', 'integrity': 'sha512-typescript'},
        'node_modules/jsdom': {'version': '1.0.0', 'integrity': 'sha512-jsdom', 'optionalDependencies': {'undici': '1.0.0'}},
        'node_modules/undici': {'version': '1.0.0', 'integrity': 'sha512-undici'},
        'node_modules/left-pad': {'version': '1.0.0', 'integrity': 'sha512-left-pad', 'dependencies': {'nested': '1.0.0'}},
    },
}
SOURCES = {
    'README.md': 'a fixture\n',
    'dev.json': json.dumps({'toolchains': {'node': {'version': '22.0.0'}, 'go': {'version': '1.0.0'}}}) + '\n',
    'package.json': '{"name":"fixture","private":true,"workspaces":["packages/harness"]}\n',
    'package-lock.json': json.dumps(LOCK, indent=1) + '\n',
    'contract/vectors/v.json': '{"kept": true}\n',
    'docs/page.md': 'a page a row breaks\n',
    H + 'package.json': '{"name":"@fixture/harness","version":"1.0.0"}\n',
    H + 'vitest.config.ts': "export default {test:{environment:'jsdom',setupFiles:['testing/setup.ts'],include:['**/*.test.ts']}}\n",
    H + 'tsconfig.json': '{"compilerOptions":{"strict":true},"include":["**/*.ts"]}\n',
    H + 'tsconfig.build.json': json.dumps({'extends': './tsconfig.json', 'include': ['**/*.ts', 'contract/*.json'],
                                           'exclude': ['node_modules', 'dist', 'testing', 'scripts', '**/*.test.ts',
                                                       'vitest.config.ts']}) + '\n',
    H + 'contract/shipped.json': '{"shipped": true}\n',
    # The setup file loads a shipped module (shared.ts), which loads another (deeper.ts); the type-only imports
    # (typed.ts, typedInline.ts) load nothing.
    H + 'testing/setup.ts': "import {host} from './host'\nimport {shared} from '../shared'\nimport type {Typed} from '../typed'\n"
                            "export type Inline=import('../typedInline').Inline\nexport const setup=[host,shared]\n",
    H + 'testing/host.ts': "export const host='host'\n",
    H + 'testing/helper.ts': "import {deep} from './deep'\nexport const helper=deep\n",
    H + 'testing/deep.ts': "export const deep='deep'\n",
    H + 'testing/unused.ts': "export const unused='unused'\n",
    H + 'shared.ts': "import {deeper} from './deeper'\nexport const shared=deeper\n",
    H + 'deeper.ts': "export const deeper='deeper'\n",
    H + 'typed.ts': "export type Typed=string\n",
    H + 'typedInline.ts': "export type Inline=number\n",
    H + 'plain.ts': "export const plain='plain'\n",
    H + 'big.ts': ''.join('export const big%d=%d\n' % (n, n) for n in range(21)),
    H + 'big.test.ts': "import {big0} from './big'\nimport {plain} from './plain'\nexport const used=[big0,plain]\n",
    # Test data read at run time, each spelled as the harness's tests spell it.
    'contract/vectors/plain.json': '{"case": 1}\n',
    'contract/vectors/url.json': '{"case": 1}\n',
    'contract/vectors/cases/a.json': '{"case": "a"}\n',
    'contract/vectors/cases/b.json': '{"case": "b"}\n',
    'contract/vectors/prefixed/one.json': '{"case": 1}\n',
    'contract/vectors/templated/one.json': '{"case": 1}\n',
    'contract/vectors/unread.json': '{"case": 1}\n',
    H + 'fixtures/pieces.json': '{"case": 1}\n',
    H + 'reader.ts': "export const reader=1\n",
    # Relative to the package directory, vitest's working directory; a backtick and a quote in a comment pair with
    # nothing; a bare word that is a directory of the package (`sub`) names nothing outside a path call.
    H + 'sub/byPackage.test.ts': "import {readFileSync} from 'node:fs'\n// the `plain` vector, which isn't imported\n"
                                 "const tool='sub'\nexport const read=JSON.parse(readFileSync('../../contract/vectors/plain.json','utf8'))\n",
    # Relative to the test file.
    H + 'sub/byFile.test.ts': "import {readFileSync} from 'node:fs'\n"
                              "export const read=readFileSync(new URL('../../../contract/vectors/url.json', import.meta.url))\n",
    # A directory, every file under it.
    H + 'sub/byDirectory.test.ts': "import {readdirSync} from 'node:fs'\n"
                                   "const dir=new URL('../../../contract/vectors/cases/', import.meta.url)\nexport const read=readdirSync(dir)\n",
    # A path joined from literal pieces.
    H + 'sub/byPieces.test.ts': "import {readFileSync} from 'node:fs'\nimport {resolve} from 'node:path'\n"
                                "export const read=readFileSync(resolve(import.meta.dirname, '..', 'fixtures', 'pieces.json'))\n",
    # A path finished at run time: its directory is the edge.
    H + 'sub/byPrefix.test.ts': "import {readFileSync} from 'node:fs'\nconst name=process.env.NAME??'one.json'\n"
                                "export const read=[readFileSync('../../contract/vectors/prefixed/'+name),\n"
                                "  readFileSync(`../../contract/vectors/templated/${name}`)]\n",
    # Literals that resolve to nothing name nothing.
    H + 'sub/byNothing.test.ts': "export const paths=['../../contract/vectors/missing.json', 'no/such/place', 'vectors/plain.json']\n",
    H + 'small.ts': "export const small=1\n",
    H + 'small.test.ts': "import {small} from './small'\nimport {helper} from './testing/helper'\n"
                         "import v from '../../contract/vectors/v.json'\nimport s from './contract/shipped.json'\n"
                         "export const used=[small,helper,v,s]\n",
    H + 'other.test.ts': "import {small} from './small'\nexport const used=small\n",
}
ROWS = ([{'name': 'big %d' % n, 'file': 'big.ts', 'find': 'big%d=%d' % (n, n), 'replace': 'big%d=-1' % n,
          'tests': ['big.test.ts'], 'status': 'caught', 'origin': 'fixture'} for n in range(20)] +
        [{'name': 'big retired', 'file': 'big.ts', 'find': 'big20=20', 'replace': 'big20=-1', 'tests': ['big.test.ts'],
          'status': 'retired', 'reason': 'kept as a retired row', 'origin': 'fixture'},
         {'name': 'small by its test', 'file': 'small.ts', 'find': 'small=1', 'replace': 'small=2',
          'tests': ['small.test.ts'], 'status': 'caught', 'origin': 'fixture'},
         {'name': 'small by another test', 'file': 'small.ts', 'find': 'small=1', 'replace': 'small=3',
          'tests': ['other.test.ts'], 'status': 'caught', 'origin': 'fixture'},
         {'name': 'a page outside the package', 'file': '../../docs/page.md', 'find': 'breaks', 'replace': 'mends',
          'tests': ['small.test.ts'], 'status': 'caught', 'origin': 'fixture'}] +
        [{'name': 'read %s' % how, 'file': 'reader.ts', 'find': 'reader=1', 'replace': 'reader=%d' % (n + 2),
          'tests': ['sub/%s.test.ts' % how], 'status': 'caught', 'origin': 'fixture'}
         for n, how in enumerate(('byPackage', 'byFile', 'byDirectory', 'byPieces', 'byPrefix', 'byNothing'))])
BIG = ['big %d' % n for n in range(20)] + ['big retired']
EVERY = [row['name'] for row in ROWS]


def git(cwd, *argv):
    return subprocess.run(['git', *argv], cwd=cwd, check=True, env=GIT_ENV, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True).stdout


def job_block(workflow, job_id):
    """The text of one job of a workflow file: from its key to the next job's key."""
    begin = workflow.index('\n  %s:\n' % job_id) + 1
    following = re.search(r'\n  [A-Za-z0-9_-]+:\n', workflow[begin:])
    return workflow[begin:begin + following.start() + 1] if following else workflow[begin:]


def step_script(job, name):
    """The `run: |` script of the step named `name` of a job."""
    begin = job.index('      - name: %s\n' % name)
    following = job.find('\n      - ', begin + 1)
    step = job[begin:following + 1] if following != -1 else job[begin:]
    lines = []
    for line in step[step.index('        run: |\n') + len('        run: |\n'):].splitlines():
        if line and not line.startswith(' ' * 10):
            break
        lines.append(line[10:])
    return '\n'.join(lines) + '\n'


class Fixture(unittest.TestCase):
    """A fresh copy of the fixture repository for each test, committed as the ref the change is compared with."""

    @classmethod
    def setUpClass(cls):
        cls.directory = tempfile.TemporaryDirectory(prefix='mutation-affected-')
        cls.addClassCleanup(cls.directory.cleanup)
        cls.template = Path(cls.directory.name, 'template')
        for name, text in SOURCES.items():
            path = cls.template / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, encoding='utf-8')
        scripts = cls.template / H / 'scripts'
        scripts.mkdir(parents=True)
        shutil.copy(RUNNER, scripts / RUNNER.name)
        (scripts / 'mutation-rows.json').write_text(json.dumps({'description': 'the fixture', 'rows': ROWS}, indent=1) + '\n',
                                                    encoding='utf-8')
        git(cls.template, 'init', '-q', '-b', 'main')
        git(cls.template, 'add', '.')
        git(cls.template, 'commit', '-qm', 'base')

    def setUp(self):
        self.root = Path(tempfile.mkdtemp(prefix='repo-', dir=self.directory.name))
        shutil.rmtree(self.root)
        shutil.copytree(self.template, self.root, symlinks=True)

    def write(self, name, text):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding='utf-8')

    def append(self, name, text='// changed\n'):
        self.write(name, (self.root / name).read_text(encoding='utf-8') + text)

    def edit_json(self, name, change):
        data = json.loads((self.root / name).read_text(encoding='utf-8'))
        change(data)
        self.write(name, json.dumps(data, indent=1) + '\n')

    def mutation(self, *options):
        return subprocess.run([NODE, str(self.root / H / 'scripts' / RUNNER.name), *options], cwd=self.root,
                              stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                              timeout=60)

    def chosen(self, *options):
        done = self.mutation('--affected', 'HEAD', '--names', *options)
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        return done.stdout.splitlines()

    def plan(self):
        done = self.mutation('--affected', 'HEAD', '--plan')
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        return done.stdout


class Selection(Fixture):
    def test_a_changed_source_file_chooses_every_one_of_its_rows_uncapped(self):
        self.append(H + 'big.ts')
        self.assertEqual(self.chosen(), BIG)
        self.assertGreater(len(BIG), 15)
        self.assertIn('chosen: 21 rows, its file big.ts changed\n', self.plan())

    def test_a_changed_test_file_chooses_the_rows_that_name_it(self):
        self.append(H + 'other.test.ts')
        self.assertEqual(self.chosen(), ['small by another test'])
        self.append(H + 'small.test.ts')
        self.assertEqual(self.chosen(), ['small by its test', 'small by another test', 'a page outside the package'])

    def test_a_row_file_outside_the_package_is_a_changed_file(self):
        self.append('docs/page.md', 'more\n')
        self.assertEqual(self.chosen(), ['a page outside the package'])

    def test_a_helper_a_test_reaches_chooses_that_tests_rows(self):
        """Directly, through another helper, or a vector outside the package: each is a change to the test file."""
        for changed in (H + 'testing/helper.ts', H + 'testing/deep.ts', 'contract/vectors/v.json'):
            with self.subTest(changed=changed):
                self.setUp()
                self.append(changed, '\n')
                self.assertEqual(self.chosen(), ['small by its test', 'a page outside the package'])
                self.assertRegex(self.plan(), r'chosen: 2 rows, its test small\.test\.ts reaches \S*%s, which changed\n'
                                 % re.escape(changed.replace(H, '')))

    def test_what_no_test_reaches_or_the_build_ships_chooses_nothing(self):
        """The trade agent#400 accepted: a shipped module with no rows (plain.ts), shipped data, a helper no
        test imports, a vector no test names, a module the setup file imports only as a type, and a file outside
        all of them are the nightly table's."""
        for changed in ('README.md', H + 'plain.ts', H + 'contract/shipped.json', H + 'testing/unused.ts', H + 'package.json',
                        'contract/vectors/unread.json', H + 'typed.ts', H + 'typedInline.ts'):
            with self.subTest(changed=changed):
                self.setUp()
                self.append(changed, '\n')
                self.assertEqual(self.chosen(), [])
                plan = self.plan()
                self.assertTrue(plan.endswith('0 rows chosen: 0 to run, 0 retired; about 0 minutes of rows in 0 parts, '
                                              'the longest about 0\nparallel=14\nparts=0\n'), plan)

    def test_no_change_chooses_nothing(self):
        self.assertEqual(self.chosen(), [])

    def test_a_renamed_file_counts_as_both_of_its_paths(self):
        git(self.root, 'mv', H + 'big.ts', H + 'bigger.ts')
        self.assertEqual(self.chosen(), BIG)
        self.setUp()
        git(self.root, 'mv', H + 'other.test.ts', H + 'another.test.ts')
        self.assertEqual(self.chosen(), ['small by another test'])

    def test_a_deleted_file_chooses_its_rows_and_a_deleted_helper_the_rows_of_the_tests_that_import_it(self):
        git(self.root, 'rm', '-q', H + 'big.ts')
        self.assertEqual(self.chosen(), BIG)
        self.setUp()
        git(self.root, 'rm', '-q', H + 'testing/deep.ts')
        self.assertEqual(self.chosen(), ['small by its test', 'a page outside the package'])

    def test_rows_added_or_changed_in_the_table_are_chosen_and_a_removed_row_chooses_nothing(self):
        table = H + 'scripts/mutation-rows.json'

        def change(data):
            data['rows'][21]['replace'] = 'small=4'
            data['rows'].append(dict(data['rows'][0], name='big added'))
        self.edit_json(table, change)
        self.assertEqual(self.chosen(), ['small by its test', 'big added'])
        self.assertIn('chosen: 1 row, changed in the table\nchosen: 1 row, added to the table\n', self.plan())
        self.setUp()
        self.edit_json(table, lambda data: data['rows'].pop(22))
        self.assertEqual(self.chosen(), [])

    def test_each_whole_table_trigger_chooses_every_row(self):
        def lock(path, field='integrity'):
            def change(data):
                data['packages'][path][field] = 'sha512-changed'
            return lambda: self.edit_json('package-lock.json', change)

        def node():
            self.edit_json('dev.json', lambda data: data['toolchains']['node'].update(version='22.1.0'))

        def table():
            self.edit_json(H + 'scripts/mutation-rows.json', lambda data: data.update(description='reworded'))
        triggers = {
            'the runner': (lambda: self.append(H + 'scripts/mutation-check.mjs'), 'scripts/mutation-check.mjs changed'),
            "the table's keys": (table, 'scripts/mutation-rows.json changed in more than its rows'),
            'the vitest configuration': (lambda: self.append(H + 'vitest.config.ts'), 'vitest.config.ts changed'),
            'the TypeScript configuration': (lambda: self.append(H + 'tsconfig.json', '\n'), 'tsconfig.json changed'),
            'the build configuration': (lambda: self.append(H + 'tsconfig.build.json', '\n'), 'tsconfig.build.json changed'),
            'the setup file': (lambda: self.append(H + 'testing/setup.ts'), 'testing/setup.ts changed: loaded before every test file'),
            'a helper the setup file imports': (lambda: self.append(H + 'testing/host.ts'),
                                                'testing/host.ts changed: loaded before every test file'),
            'a shipped module the setup file loads': (lambda: self.append(H + 'shared.ts'),
                                                      'shared.ts changed: loaded before every test file'),
            'a module it loads through a shipped one': (lambda: self.append(H + 'deeper.ts'),
                                                        'deeper.ts changed: loaded before every test file'),
            'vitest': (lock('node_modules/vitest', 'version'), 'package-lock.json changed the test toolchain'),
            "vitest's dependency": (lock('node_modules/tinypool'), 'package-lock.json changed the test toolchain'),
            "vitest's own nested copy": (lock('node_modules/vitest/node_modules/nested'), 'package-lock.json changed the test toolchain'),
            "the nested copy's dependency, found one level up": (lock('node_modules/vitest/node_modules/deep'), 'package-lock.json changed the test toolchain'),
            'typescript': (lock('node_modules/typescript'), 'package-lock.json changed the test toolchain'),
            "the environment's optional dependency": (lock('node_modules/undici'), 'package-lock.json changed the test toolchain'),
            "dev.json's Node release": (node, 'dev.json changed the Node release'),
        }
        for name, (change, reason) in triggers.items():
            with self.subTest(trigger=name):
                self.setUp()
                change()
                self.assertEqual(self.chosen(), EVERY)
                self.assertIn('whole table: ' + reason, self.plan())

    def test_test_data_read_at_run_time_chooses_the_reading_tests_rows(self):
        """A test that reads a vector rather than importing it reaches it, in each spelling the harness's tests use."""
        def added(name):
            def change():
                self.write(name, '{"case": "added"}\n')
                git(self.root, 'add', name)
            return change
        cases = {
            'a vector changed, read relative to the package': (lambda: self.append('contract/vectors/plain.json', '\n'),
                                                               'byPackage', '../../contract/vectors/plain.json'),
            'a vector deleted': (lambda: git(self.root, 'rm', '-q', 'contract/vectors/plain.json'),
                                 'byPackage', '../../contract/vectors/plain.json'),
            'a vector read relative to the test file': (lambda: self.append('contract/vectors/url.json', '\n'),
                                                        'byFile', '../../contract/vectors/url.json'),
            'a file changed in a directory read': (lambda: self.append('contract/vectors/cases/a.json', '\n'),
                                                   'byDirectory', '../../contract/vectors/cases/a.json'),
            'a file added to a directory read': (added('contract/vectors/cases/c.json'),
                                                 'byDirectory', '../../contract/vectors/cases/c.json'),
            'a directory read deleted': (lambda: git(self.root, 'rm', '-qr', 'contract/vectors/cases'),
                                         'byDirectory', '../../contract/vectors/cases/a.json'),
            'a path joined from literal pieces': (lambda: self.append(H + 'fixtures/pieces.json', '\n'),
                                                  'byPieces', 'fixtures/pieces.json'),
            'a path finished with +': (lambda: self.append('contract/vectors/prefixed/one.json', '\n'),
                                       'byPrefix', '../../contract/vectors/prefixed/one.json'),
            'a path finished in a template': (lambda: self.append('contract/vectors/templated/one.json', '\n'),
                                              'byPrefix', '../../contract/vectors/templated/one.json'),
        }
        for name, (change, reader, path) in cases.items():
            with self.subTest(case=name):
                self.setUp()
                change()
                self.assertEqual(self.chosen(), ['read ' + reader])
                self.assertIn('chosen: 1 row, its test sub/%s.test.ts reaches %s' % (reader, path), self.plan())

    def test_a_literal_that_names_nothing_chooses_nothing(self):
        """A literal naming no file, a vector none names, and a bare word outside a path call choose nothing; the
        same literal names a path once the file exists."""
        self.append('contract/vectors/unread.json', '\n')
        self.assertEqual(self.chosen(), [])
        self.setUp()
        # byPackage.test.ts says 'sub' as a name, not as a path: a change under sub/ is not a change to it.
        self.append(H + 'sub/byFile.test.ts')
        self.assertEqual(self.chosen(), ['read byFile'])
        self.setUp()
        self.write('contract/vectors/missing.json', '{}\n')
        git(self.root, 'add', 'contract/vectors/missing.json')
        self.assertEqual(self.chosen(), ['read byNothing'])

    def test_lockfile_and_dev_json_changes_outside_the_toolchain_choose_nothing(self):
        """A release's version bump or a production dependency is not the test toolchain."""
        def bump(data):
            data['packages']['packages/harness']['version'] = '1.1.0'
            data['packages']['node_modules/left-pad']['version'] = '1.0.1'
            data['packages']['node_modules/nested']['integrity'] = 'sha512-changed'
            data['packages']['node_modules/deep']['integrity'] = 'sha512-changed'
        self.edit_json('package-lock.json', bump)
        self.edit_json('dev.json', lambda data: data['toolchains']['go'].update(version='1.1.0'))
        self.assertEqual(self.chosen(), [])

    def test_a_ref_or_configuration_it_cannot_read_is_refused_not_read_as_no_change(self):
        for options in (['--affected', 'no-such-ref', '--plan'], ['--affected', '--plan'],
                        ['--shard', '1/2', '--part', '1/2'], ['--part', '3/2'], ['--changed', 'HEAD', '--affected', 'HEAD']):
            with self.subTest(options=options):
                done = self.mutation(*options)
                self.assertEqual(done.returncode, 2, done.stdout + done.stderr)
                self.assertEqual(done.stdout, '')
        for name, text, message in ((H + 'vitest.config.ts', 'const files=["testing/setup.ts"]\nexport default {test:{setupFiles:files}}\n',
                                     'names setupFiles, but not as string literals'),
                                    (H + 'tsconfig.build.json', '{"include": [', 'tsconfig.build.json does not parse')):
            with self.subTest(file=name):
                self.setUp()
                self.write(name, text)
                done = self.mutation('--affected', 'HEAD', '--plan')
                self.assertEqual(done.returncode, 2, done.stdout + done.stderr)
                self.assertIn(message, done.stderr)

    def test_changed_keeps_its_old_selection(self):
        """--changed is unchanged: the rows whose file under the package changed, nothing else."""
        self.append(H + 'small.test.ts')
        self.append('docs/page.md', 'more\n')
        done = self.mutation('--changed', 'HEAD', '--names')
        self.assertEqual(done.stdout.splitlines(), [])
        self.append(H + 'small.ts', '\n')
        done = self.mutation('--changed', 'HEAD', '--names')
        self.assertEqual(done.stdout.splitlines(), ['small by its test', 'small by another test'])


class Parts(Fixture):
    COSTS = {'big %d' % n: (900 if n == 0 else 30 * n) for n in range(20)}

    def setUp(self):
        super().setUp()
        self.write(H + 'scripts/mutation-costs.json', json.dumps({'description': 'fixture', 'seconds': self.COSTS}) + '\n')
        self.append(H + 'big.ts')

    def test_the_parts_of_any_number_are_the_selection_each_row_once(self):
        chosen = self.chosen()
        for n in range(1, 7):
            with self.subTest(parts=n):
                parts = [self.chosen('--part', '%d/%d' % (k, n)) for k in range(1, n + 1)]
                self.assertEqual(sorted(name for part in parts for name in part), sorted(chosen))
                # The retired row is listed by the first part only, and runs in none.
                self.assertIn('big retired', parts[0])

    def test_the_plan_names_parts_of_about_ten_minutes_of_measured_rows(self):
        total = sum(self.COSTS.values())
        plan = self.plan()
        parts = math.ceil(total / 600)
        self.assertTrue(plan.endswith('parts=%d\n' % parts), plan)
        self.assertIn('21 rows chosen: 20 to run, 1 retired; about %d minutes of rows in %d parts, the longest about 15\n'
                      % (round(total / 60), parts), plan)
        # The costliest row has a part to itself, and the rest share the others about evenly.
        loads = [sum(self.COSTS[name] for name in self.chosen('--part', '%d/%d' % (k, parts)) if name in self.COSTS)
                 for k in range(1, parts + 1)]
        self.assertEqual(sorted(loads)[-1], 900)
        self.assertLessEqual(max(sorted(loads)[:-1]) - min(sorted(loads)[:-1]), 60)

    def test_an_affected_plan_runs_fourteen_parts_at_a_time(self):
        self.assertTrue(self.plan().endswith('\nparallel=14\nparts=%d\n' % math.ceil(sum(self.COSTS.values()) / 600)))

    def test_a_whole_table_plan_names_the_full_tables_28_parts_six_at_a_time(self):
        """Not parts of ten minutes: each part pays an install and a build, and the organization's jobs are shared."""
        self.append(H + 'scripts/mutation-check.mjs')
        plan = self.plan()
        self.assertIn('whole table: scripts/mutation-check.mjs changed', plan)
        self.assertTrue(plan.endswith('rows in 28 parts, the longest about 15\nparallel=6\nparts=28\n'), plan)
        parts = [self.chosen('--part', '%d/28' % k) for k in range(1, 29)]
        self.assertEqual(sorted(name for part in parts for name in part), sorted(EVERY))

    def test_a_row_with_no_cost_takes_its_files_mean(self):
        self.write(H + 'scripts/mutation-costs.json', json.dumps({'seconds': {'big 1': 1200, 'big 2': 1200}}) + '\n')
        # 21 rows at 1200 seconds: one part each, the retired row costing nothing.
        self.assertTrue(self.plan().endswith('parts=20\n'))

    def test_record_costs_reads_a_runs_log_and_keeps_the_rest(self):
        log = self.root / 'table.log'
        log.write_text('every row (shard 1 of 28)\tUNKNOWN STEP\t2026-12-06T15:07:05Z mutation-row 235.4 caught big 3\n'
                       'mutation-row 2.6 NOT-CAUGHT big 4\nmutation-row 9.0 caught a row no longer in the table\nnoise\n',
                       encoding='utf-8')
        done = self.mutation('--record-costs', str(log))
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        seconds = json.loads((self.root / H / 'scripts/mutation-costs.json').read_text(encoding='utf-8'))['seconds']
        self.assertEqual(seconds, dict(self.COSTS, **{'big 3': 235, 'big 4': 3}))
        self.assertEqual(list(seconds), BIG[:20])


class Workflow(unittest.TestCase):
    """mutation-affected.yml: one trigger with no path filter, a plan, the parts, and one gate job."""

    @classmethod
    def setUpClass(cls):
        cls.text = WORKFLOW.read_text(encoding='utf-8')

    def test_every_pull_request_runs_it_and_a_dispatch_with_a_base_and_nothing_else_does(self):
        triggers = self.text[self.text.index('\non:\n'):self.text.index('\npermissions:')]
        self.assertEqual(re.findall(r'^  ([a-z_]+):', triggers, re.M), ['pull_request', 'workflow_dispatch'])
        self.assertNotIn('paths', triggers)
        # A release's rows since its table (agent#400, part 2): the dispatch names the table's commit.
        self.assertIn('  workflow_dispatch:\n    inputs:\n      base:\n', triggers)
        self.assertEqual(re.findall(r'^        (required|type): (.*)$', triggers, re.M), [('required', 'true'), ('type', 'string')])
        self.assertIn('permissions:\n  contents: read\n', self.text)
        # A newer push to the pull request replaces the run before it; nothing cancels a dispatch. The group's
        # expression is held in test_release_evidence.py: no source a check runs names the ref.
        self.assertRegex(self.text, r"\nconcurrency:\n  group: mutation-affected-\$\{\{ [^\n]+ \}\}\n"
                                    r"  cancel-in-progress: \$\{\{ github\.event_name == 'pull_request' \}\}\n")

    def test_the_jobs_are_the_plan_the_parts_and_one_gate(self):
        jobs = self.text[self.text.index('\njobs:\n'):]
        self.assertEqual(re.findall(r'^  ([A-Za-z0-9_-]+):$', jobs, re.M), ['plan', 'rows', 'affected'])
        plan = job_block(jobs, 'plan')
        self.assertEqual(re.findall(r'mutation-check\.mjs[^\n]*', plan), ['mutation-check.mjs --affected "$base" --plan > "$RUNNER_TEMP/plan.txt"'])
        self.assertNotIn('npm ci', plan)
        rows = job_block(jobs, 'rows')
        self.assertIn('    name: affected rows (part ${{ matrix.part }} of ${{ needs.plan.outputs.parts }})\n'
                      '    needs: plan\n    if: needs.plan.outputs.parts != \'0\'\n', rows)
        self.assertIn('    strategy:\n      fail-fast: false\n', rows)
        # The plan says how many parts run at a time: 14, or 6 for the whole table.
        self.assertIn('      parallel: ${{ steps.plan.outputs.parallel }}\n', plan)
        self.assertIn('      max-parallel: ${{ fromJSON(needs.plan.outputs.parallel) }}\n      matrix:\n'
                      '        part: ${{ fromJSON(needs.plan.outputs.matrix) }}\n', rows)
        self.assertNotRegex(rows, r'max-parallel: *[0-9]')
        self.assertEqual(re.findall(r'mutation-check\.mjs[^\n]*', rows),
                         ['mutation-check.mjs --affected "$BASE" --plan > "$RUNNER_TEMP/plan.txt"',
                          'mutation-check.mjs --affected "$BASE" --part "$PART/$PARTS" --timeout 1500'])
        for name in ('BASE: ${{ needs.plan.outputs.base }}', 'DIGEST: ${{ needs.plan.outputs.digest }}',
                     'PART: ${{ matrix.part }}', 'PARTS: ${{ needs.plan.outputs.parts }}'):
            self.assertIn('          %s\n' % name, rows)
        gate = job_block(jobs, 'affected')
        self.assertIn('    name: every affected row\n    needs: [plan, rows]\n    if: always()\n', gate)
        self.assertNotIn('uses:', gate)
        # No expression is spliced into a script: each reaches it through the environment.
        for job_id in ('plan', 'rows', 'affected'):
            block = job_block(jobs, job_id)
            for script in re.findall(r'        run: \|\n((?: {10}[^\n]*\n|\n)+)', block):
                self.assertNotIn('${{', script, job_id)

    def gate(self, plan, parts, rows):
        script = step_script(job_block(self.text, 'affected'), 'Every part passed, or the plan chose no row to run')
        env = dict(os.environ, PLAN=plan, PARTS=parts, ROWS=rows)
        return subprocess.run(['bash', '-c', script], env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, text=True, timeout=30)

    def test_the_gate_passes_only_an_empty_plan_or_parts_that_all_passed(self):
        passing = [('success', '0', 'skipped'), ('success', '3', 'success')]
        failing = [('failure', '', 'skipped'), ('cancelled', '', 'skipped'), ('skipped', '', 'skipped'),
                   ('success', '3', 'failure'), ('success', '3', 'cancelled'), ('success', '3', 'skipped'),
                   ('success', '0', 'success'), ('success', '0', 'failure'),
                   # A plan that did not pass fails the gate even where its outputs read as an empty plan or as
                   # parts that all passed: nothing it names can be trusted.
                   ('failure', '0', 'skipped'), ('failure', '3', 'success'), ('cancelled', '3', 'success')]
        for case in passing:
            with self.subTest(case=case):
                done = self.gate(*case)
                self.assertEqual(done.returncode, 0, done.stdout)
        for case in failing:
            with self.subTest(case=case):
                done = self.gate(*case)
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::', done.stdout)


class WorkflowSteps(Fixture):
    """The plan step and the part step's guards, run as the workflow writes them, in a merge commit's checkout."""

    def merge(self, changed=H + 'big.ts'):
        git(self.root, 'checkout', '-qb', 'change')
        self.append(changed)
        git(self.root, 'commit', '-qam', 'change')
        git(self.root, 'checkout', '-q', 'main')
        self.append('README.md', 'main moved\n')
        git(self.root, 'commit', '-qam', 'main moved')
        git(self.root, 'merge', '-q', '--no-ff', '-m', 'merge', 'change')
        return git(self.root, 'rev-parse', 'HEAD^1').strip()

    def run_step(self, job_id, name, **env):
        room = Path(tempfile.mkdtemp(prefix='runner-', dir=self.directory.name))
        output, summary = room / 'output', room / 'summary'
        output.write_text('', encoding='utf-8')
        env = dict({'EVENT': 'pull_request', 'BASE_INPUT': ''}, **env)
        environment = dict(os.environ, PATH='%s%s%s' % (Path(NODE).parent, os.pathsep, os.environ['PATH']),
                           GITHUB_OUTPUT=str(output), GITHUB_STEP_SUMMARY=str(summary), RUNNER_TEMP=str(room), **env)
        script = step_script(job_block(WORKFLOW.read_text(encoding='utf-8'), job_id), name)
        done = subprocess.run(['bash', '-c', script], cwd=self.root, env=environment, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=60)
        outputs = dict(line.split('=', 1) for line in output.read_text(encoding='utf-8').splitlines() if line)
        return done, outputs

    def test_the_plan_compares_the_merge_with_its_first_parent_and_names_the_parts(self):
        base = self.merge()
        done, outputs = self.run_step('plan', 'Plan the rows and their parts')
        self.assertEqual(done.returncode, 0, done.stdout)
        self.assertEqual(outputs['base'], base)
        # The change on main since the branch is not the pull request's: only big.ts's rows.
        self.assertIn('chosen: 21 rows, its file big.ts changed\n', done.stdout)
        parts = int(outputs['parts'])
        self.assertGreater(parts, 0)
        self.assertEqual(json.loads(outputs['matrix']), list(range(1, parts + 1)))
        self.assertEqual(outputs['parallel'], '14')
        self.assertRegex(outputs['digest'], r'^[0-9a-f]{64}$')

    def test_a_whole_table_plan_runs_28_parts_six_at_a_time_and_each_part_reproduces_it(self):
        base = self.merge(H + 'scripts/mutation-check.mjs')
        done, outputs = self.run_step('plan', 'Plan the rows and their parts')
        self.assertEqual(done.returncode, 0, done.stdout)
        self.assertEqual((outputs['parts'], outputs['parallel']), ('28', '6'))
        self.assertEqual(json.loads(outputs['matrix']), list(range(1, 29)))
        # A part's own plan is the plan job's to the byte: it passes both guards and goes on to its rows, which
        # need the installed test runner the fixture does not have.
        done, _ = self.run_step('rows', 'The rows of this part', PART='1', PARTS='28', BASE=base, DIGEST=outputs['digest'])
        self.assertNotIn('::error::', done.stdout)
        self.assertIn('vitest is not installed', done.stdout)

    def test_the_plan_refuses_a_checkout_that_is_not_a_merge(self):
        self.append(H + 'big.ts')
        git(self.root, 'commit', '-qam', 'not a merge')
        done, outputs = self.run_step('plan', 'Plan the rows and their parts')
        self.assertEqual(done.returncode, 1, done.stdout)
        self.assertIn("::error::the checkout is not the pull request's merge commit", done.stdout)
        self.assertEqual(outputs, {})

    def test_a_part_refuses_another_base_or_another_plan(self):
        base = self.merge()
        _, outputs = self.run_step('plan', 'Plan the rows and their parts')
        for env, message in (({'BASE': '0' * 40, 'DIGEST': outputs['digest']}, "this part's base is not the plan's"),
                             ({'BASE': base, 'DIGEST': '0' * 64}, "this part's plan is not the plan job's")):
            with self.subTest(message=message):
                done, _ = self.run_step('rows', 'The rows of this part', PART='1', PARTS=outputs['parts'], **env)
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::' + message, done.stdout)
                # It stopped before the part's rows: nothing was chosen or run.
                self.assertNotIn('row chosen', done.stdout)
                self.assertNotIn('rows chosen', done.stdout)


class DispatchSteps(Fixture):
    """The same steps on a dispatch (agent#400, part 2): a release commit with several changes since the
    commit of its table, which the dispatch names as its base."""

    run_step = WorkflowSteps.run_step

    def release(self):
        """Two changes merged one after the other since the table's commit: (the table's commit, the release)."""
        table = git(self.root, 'rev-parse', 'HEAD').strip()
        for changed in (H + 'big.ts', 'README.md'):
            self.append(changed)
            git(self.root, 'commit', '-qam', 'change ' + changed)
        return table, git(self.root, 'rev-parse', 'HEAD').strip()

    def test_the_plan_compares_the_commit_with_the_dispatched_base_over_every_change_since(self):
        table, _ = self.release()
        done, outputs = self.run_step('plan', 'Plan the rows and their parts', EVENT='workflow_dispatch', BASE_INPUT=table)
        self.assertEqual(done.returncode, 0, done.stdout)
        self.assertEqual(outputs['base'], table)
        # Planned once over the range: the first change's rows, though the last commit changed only README.md.
        self.assertIn('chosen: 21 rows, its file big.ts changed\n', done.stdout)
        self.assertGreater(int(outputs['parts']), 0)
        self.assertRegex(outputs['digest'], r'^[0-9a-f]{64}$')

    def test_a_range_that_changes_no_row_plans_no_part(self):
        table = git(self.root, 'rev-parse', 'HEAD').strip()
        self.append('README.md')
        git(self.root, 'commit', '-qam', 'docs only')
        done, outputs = self.run_step('plan', 'Plan the rows and their parts', EVENT='workflow_dispatch', BASE_INPUT=table)
        self.assertEqual(done.returncode, 0, done.stdout)
        self.assertEqual((outputs['parts'], outputs['matrix']), ('0', '[]'))

    def test_the_plan_refuses_a_base_that_is_not_a_commit_id_or_not_an_ancestor(self):
        table, release = self.release()
        git(self.root, 'checkout', '-qb', 'side', table)
        self.append(H + 'big.ts')
        git(self.root, 'commit', '-qam', 'beside')
        side = git(self.root, 'rev-parse', 'HEAD').strip()
        git(self.root, 'checkout', '-q', release)
        for base, message in ((table[:12], 'the base is not a full commit id'), ('main', 'the base is not a full commit id'),
                              ('', 'the base is not a full commit id'), (side, 'the base is not an ancestor of this commit'),
                              (release, 'the base is not an ancestor of this commit'),
                              ('0' * 40, 'the base is not an ancestor of this commit')):
            with self.subTest(base=base):
                done, outputs = self.run_step('plan', 'Plan the rows and their parts', EVENT='workflow_dispatch', BASE_INPUT=base)
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::' + message, done.stdout)
                self.assertEqual(outputs, {})

    def test_a_part_refuses_a_base_that_is_not_the_dispatched_one_or_another_plan(self):
        table, release = self.release()
        _, outputs = self.run_step('plan', 'Plan the rows and their parts', EVENT='workflow_dispatch', BASE_INPUT=table)
        parent = git(self.root, 'rev-parse', 'HEAD^1').strip()
        for env, message in (({'BASE_INPUT': table, 'BASE': parent, 'DIGEST': outputs['digest']}, "this part's base is not the plan's"),
                             ({'BASE_INPUT': parent, 'BASE': table, 'DIGEST': outputs['digest']}, "this part's base is not the plan's"),
                             ({'BASE_INPUT': table, 'BASE': table, 'DIGEST': '0' * 64}, "this part's plan is not the plan job's")):
            with self.subTest(message=message, env=env):
                done, _ = self.run_step('rows', 'The rows of this part', EVENT='workflow_dispatch', PART='1',
                                        PARTS=outputs['parts'], **env)
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::' + message, done.stdout)
                self.assertNotIn('row chosen', done.stdout)
                self.assertNotIn('rows chosen', done.stdout)
        # The dispatched base and the plan job's plan pass both guards, on to the rows, which need the test
        # runner the fixture does not have.
        done, _ = self.run_step('rows', 'The rows of this part', EVENT='workflow_dispatch', PART='1', PARTS=outputs['parts'],
                                BASE_INPUT=table, BASE=table, DIGEST=outputs['digest'])
        self.assertNotIn('::error::', done.stdout)


if __name__ == '__main__':
    unittest.main()
