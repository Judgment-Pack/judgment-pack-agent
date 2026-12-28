"""The release's two packages, ADR-0034 section 1 and slice 3: the release packs
@judgment-pack/harness and @judgment-pack/gateway-bridge at one version, writes one checksum
for each, attests both with checksums.txt in one attestation, drafts and publishes all three
files, and refuses the release when the two versions differ or the helper's peer is not exactly
the harness at that version.

Each test runs a step's own run text from .github/workflows/release.yml, as GitHub runs a
`shell: bash` step (bash -eo pipefail), in a directory that stands for the checkout or the run's
files, with `npm` and `gh` stand-ins first on the PATH. None of this is a live release.
"""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
RELEASE = ROOT / '.github/workflows/release.yml'
VERSION = '9.8.7'
TAG = 'v' + VERSION
HARNESS = 'judgment-pack-harness-%s.tgz' % VERSION
BRIDGE = 'judgment-pack-gateway-bridge-%s.tgz' % VERSION


def job_block(workflow, job_id):
    """The text of one job of a workflow file: from its key to the next job's key."""
    begin = workflow.index('\n  %s:\n' % job_id) + 1
    following = re.search(r'\n  [A-Za-z0-9_-]+:\n', workflow[begin:])
    return workflow[begin:begin + following.start() + 1] if following else workflow[begin:]


def step_block(job, name):
    """The text of the step named `name` of a job."""
    begin = job.index('      - name: %s\n' % name)
    following = job.find('\n      - ', begin + 1)
    return job[begin:following + 1] if following != -1 else job[begin:]


def step_script(job_id, name):
    """The run text of one step, without the indentation the workflow gives it."""
    step = step_block(job_block(RELEASE.read_text(encoding='utf-8'), job_id), name)
    script = step[step.index('        run: |\n') + len('        run: |\n'):]
    lines = []
    for line in script.splitlines():
        # The block ends at the first line indented less than it: the comment over the next step.
        if line.strip() and not line.startswith(' ' * 10):
            break
        lines.append(line[10:])
    return '\n'.join(lines) + '\n'


def run(script, cwd, env):
    """The script under bash as GitHub runs a `shell: bash` step."""
    full = {'PATH': os.environ['PATH'], 'LC_ALL': 'C'}
    full.update(env)
    return subprocess.run(['bash', '--noprofile', '--norc', '-eo', 'pipefail', '-c', script], cwd=cwd, env=full,
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                          timeout=60)


def install(room, name, source):
    """A stand-in for the command `name`, first on the PATH: a Python script run in isolated mode."""
    shim = Path(room, 'bin')
    shim.mkdir(exist_ok=True)
    Path(room, name + '.py').write_text(source, encoding='utf-8')
    command = shim / name
    command.write_text('#!/bin/sh\nexec "%s" -I "%s" "$@"\n' % (sys.executable, Path(room, name + '.py')),
                       encoding='utf-8')
    command.chmod(0o755)
    return '%s%s%s' % (shim, os.pathsep, os.environ['PATH'])


# An `npm pack --workspace <name> --pack-destination <dir>` that writes the archive as npm names it,
# at the version NPM_SHIM_VERSIONS gives for the workspace; NPM_SHIM_SKIP names a workspace it packs
# nothing for, exiting 0 as a pack that wrote nothing would; NPM_SHIM_EXTRA a further file it writes.
NPM_SHIM = '''
import json, os, sys
args = sys.argv[1:]
if args[:1] != ['pack'] or '--workspace' not in args or '--pack-destination' not in args:
    sys.exit('npm stand-in: not a workspace pack: %r' % args)
workspace = args[args.index('--workspace') + 1]
destination = args[args.index('--pack-destination') + 1]
if workspace not in json.loads(os.environ['NPM_SHIM_VERSIONS']):
    sys.exit('npm stand-in: no workspace ' + workspace)
if workspace != os.environ.get('NPM_SHIM_SKIP'):
    name = workspace.lstrip('@').replace('/', '-')
    version = json.loads(os.environ['NPM_SHIM_VERSIONS'])[workspace]
    with open(os.path.join(destination, '%s-%s.tgz' % (name, version)), 'wb') as f:
        f.write(('archive of %s at %s' % (workspace, version)).encode())
extra = os.environ.get('NPM_SHIM_EXTRA')
if extra:
    with open(os.path.join(destination, extra), 'w') as f:
        f.write('extra')
'''

# A `gh api` over one release: the state, notes and assets the test gives, and a record of each
# PATCH it is asked for.
GH_SHIM = '''
import json, os, sys
args = sys.argv[1:]
if args[:1] != ['api']:
    sys.exit('gh stand-in: not an api call: %r' % args)
release = json.loads(os.environ['GH_SHIM_RELEASE'])
if '-X' in args and args[args.index('-X') + 1] == 'PATCH':
    with open(os.environ['GH_SHIM_CALLS'], 'a') as f:
        f.write(json.dumps(args) + '\\n')
    sys.exit(0)
path = next(word for word in args[1:] if word.startswith('repos/'))
jq = args[args.index('--jq') + 1] if '--jq' in args else ''
if path.endswith('/assets'):
    for name, digest in release['assets']:
        print('%s %s' % (name, digest))
elif jq == '[.draft, .tag_name, .name] | @tsv':
    print('true\\t%s\\tagent harness %s' % (release['tag'], release['tag']))
elif jq == '.body':
    print(release['notes'])
elif jq == '.draft':
    print(json.dumps(release['draft']))
else:
    sys.exit('gh stand-in: no answer for %r' % args)
'''


def digest(data):
    return 'sha256:' + hashlib.sha256(data).hexdigest()


class TheVersions(unittest.TestCase):
    """Require the package versions to equal the tag: both packages, in their manifests and in the
    lockfile, and the helper's one peer the harness at exactly that version."""

    def checkout(self):
        """The three files the step reads, as this checkout holds them, set to VERSION."""
        lock = json.loads((ROOT / 'package-lock.json').read_text(encoding='utf-8'))
        manifests = {}
        for path in ('packages/harness', 'packages/gateway-bridge'):
            manifests[path] = json.loads((ROOT / path / 'package.json').read_text(encoding='utf-8'))
            manifests[path]['version'] = VERSION
            lock['packages'][path]['version'] = VERSION
        manifests['packages/gateway-bridge']['peerDependencies'] = {'@judgment-pack/harness': VERSION}
        lock['packages']['packages/gateway-bridge']['peerDependencies'] = {'@judgment-pack/harness': VERSION}
        return lock, manifests

    def run_step(self, change=None, tag=TAG):
        with tempfile.TemporaryDirectory(prefix='release-versions-') as room:
            lock, manifests = self.checkout()
            if change:
                change(lock, manifests)
            Path(room, 'package-lock.json').write_text(json.dumps(lock), encoding='utf-8')
            for path, manifest in manifests.items():
                Path(room, path).mkdir(parents=True)
                Path(room, path, 'package.json').write_text(json.dumps(manifest), encoding='utf-8')
            output = Path(room, 'output')
            output.write_text('', encoding='utf-8')
            done = run(step_script('package', 'Require the package versions to equal the tag'), room,
                       {'RELEASE_TAG': tag, 'GITHUB_OUTPUT': str(output)})
            return done, output.read_text(encoding='utf-8')

    def refused(self, change, said):
        done, output = self.run_step(change)
        self.assertEqual(done.returncode, 1, done.stderr)
        self.assertIn(said, done.stderr)
        self.assertEqual(output, '')

    def test_the_two_packages_at_the_tags_version_pass(self):
        done, output = self.run_step()
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(done.stderr, '')
        self.assertEqual(output, 'version=%s\n' % VERSION)

    def test_this_checkout_passes_at_its_own_version(self):
        """The manifests and the lockfile as committed agree with each other and pass at their version."""
        held = json.loads((ROOT / 'packages/harness/package.json').read_text(encoding='utf-8'))['version']
        with tempfile.TemporaryDirectory(prefix='release-versions-') as room:
            for path in ('package-lock.json', 'packages/harness/package.json', 'packages/gateway-bridge/package.json'):
                Path(room, path).parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / path, Path(room, path))
            output = Path(room, 'output')
            output.write_text('', encoding='utf-8')
            done = run(step_script('package', 'Require the package versions to equal the tag'), room,
                       {'RELEASE_TAG': 'v' + held, 'GITHUB_OUTPUT': str(output)})
            self.assertEqual(done.returncode, 0, done.stderr)
            self.assertEqual(output.read_text(encoding='utf-8'), 'version=%s\n' % held)

    def test_a_package_at_another_version_refuses(self):
        for path in ('packages/harness', 'packages/gateway-bridge'):
            with self.subTest(path=path):
                def change(lock, manifests, path=path):
                    manifests[path]['version'] = '9.8.6'
                self.refused(change, '%s/package.json is at version 9.8.6; the tag %s needs %s' % (path, TAG, VERSION))
            with self.subTest(path=path, where='lockfile'):
                def change(lock, manifests, path=path):
                    lock['packages'][path]['version'] = '9.8.6'
                self.refused(change, 'package-lock.json holds %s at version 9.8.6; the tag %s needs %s' % (path, TAG, VERSION))

    def test_the_two_packages_at_one_version_other_than_the_tags_refuse(self):
        done, output = self.run_step(tag='v9.9.0')
        self.assertEqual(done.returncode, 1)
        # Two manifests, two lockfile entries, and the helper's peer in each.
        self.assertEqual(len(done.stderr.splitlines()), 6, done.stderr)
        self.assertEqual(output, '')

    def test_a_peer_that_is_not_exactly_the_harness_at_the_version_refuses(self):
        for peers in ({'@judgment-pack/harness': '^' + VERSION}, {'@judgment-pack/harness': '>=' + VERSION},
                      {'@judgment-pack/harness': '9.8.6'}, {'@judgment-pack/harness': VERSION, 'zod': '4.0.0'}, {}, None):
            for where in ('manifest', 'lockfile'):
                with self.subTest(peers=peers, where=where):
                    def change(lock, manifests, peers=peers, where=where):
                        entry = manifests['packages/gateway-bridge'] if where == 'manifest' else lock['packages']['packages/gateway-bridge']
                        if peers is None:
                            del entry['peerDependencies']
                        else:
                            entry['peerDependencies'] = peers
                    named = 'packages/gateway-bridge/package.json' if where == 'manifest' else 'package-lock.json at packages/gateway-bridge'
                    self.refused(change, '%s declares the peers %s; the tag %s needs exactly {"@judgment-pack/harness": "%s"}'
                                 % (named, json.dumps(peers), TAG, VERSION))

    def test_a_peer_marked_in_peer_dependencies_meta_refuses(self):
        """A harness peer marked optional would let an install hold no harness, or the host's other copy."""
        for meta in ({'@judgment-pack/harness': {'optional': True}}, {'@judgment-pack/harness': {'optional': False}}):
            for where in ('manifest', 'lockfile'):
                with self.subTest(meta=meta, where=where):
                    def change(lock, manifests, meta=meta, where=where):
                        entry = manifests['packages/gateway-bridge'] if where == 'manifest' else lock['packages']['packages/gateway-bridge']
                        entry['peerDependenciesMeta'] = meta
                    named = 'packages/gateway-bridge/package.json' if where == 'manifest' else 'package-lock.json at packages/gateway-bridge'
                    self.refused(change, "%s lists peerDependenciesMeta; the harness is the helper's one required peer" % named)

    def test_the_harness_as_a_dependency_of_the_helper_refuses(self):
        """A dependency on the harness would install a second copy beside the host's."""
        for field, value in (('dependencies', {'@judgment-pack/harness': VERSION}),
                             ('optionalDependencies', {'@judgment-pack/harness': VERSION}),
                             ('bundleDependencies', ['@judgment-pack/harness']), ('bundledDependencies', True)):
            with self.subTest(field=field):
                def change(lock, manifests, field=field, value=value):
                    manifests['packages/gateway-bridge'][field] = value
                self.refused(change, 'packages/gateway-bridge/package.json lists %s; the helper has the harness as its one peer'
                             % field)


class ThePack(unittest.TestCase):
    """Pack the packages and write their checksums: both archives and nothing else, or no release."""

    def run_step(self, versions=None, skip='', extra=''):
        versions = versions or {'@judgment-pack/harness': VERSION, '@judgment-pack/gateway-bridge': VERSION}
        with tempfile.TemporaryDirectory(prefix='release-pack-') as room:
            path = install(room, 'npm', NPM_SHIM)
            work = Path(room, 'checkout')
            work.mkdir()
            done = run(step_script('package', 'Pack the packages and write their checksums'), work,
                       {'PATH': path, 'VERSION': VERSION, 'NPM_SHIM_VERSIONS': json.dumps(versions),
                        'NPM_SHIM_SKIP': skip, 'NPM_SHIM_EXTRA': extra})
            dist = work / 'dist'
            files = {p.name: p.read_bytes() for p in dist.iterdir()} if dist.is_dir() else {}
            return done, files

    def test_both_archives_are_packed_and_named_in_checksums_the_harness_first(self):
        done, files = self.run_step()
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(sorted(files), sorted([HARNESS, BRIDGE, 'checksums.txt']))
        self.assertEqual(files['checksums.txt'].decode().splitlines(), [
            '%s  %s' % (hashlib.sha256(files[HARNESS]).hexdigest(), HARNESS),
            '%s  %s' % (hashlib.sha256(files[BRIDGE]).hexdigest(), BRIDGE)])

    def test_a_missing_archive_refuses_before_any_checksum(self):
        for skip in ('@judgment-pack/gateway-bridge', '@judgment-pack/harness'):
            with self.subTest(skip=skip):
                done, files = self.run_step(skip=skip)
                self.assertEqual(done.returncode, 1)
                self.assertIn('Expected dist to hold %s and %s alone' % (HARNESS, BRIDGE), done.stderr)
                self.assertNotIn('checksums.txt', files)

    def test_an_archive_at_another_version_refuses(self):
        done, files = self.run_step(versions={'@judgment-pack/harness': VERSION, '@judgment-pack/gateway-bridge': '9.8.6'})
        self.assertEqual(done.returncode, 1)
        self.assertIn('Expected dist to hold %s and %s alone' % (HARNESS, BRIDGE), done.stderr)
        self.assertNotIn('checksums.txt', files)

    def test_a_further_file_refuses(self):
        for extra in ('judgment-pack-other-%s.tgz' % VERSION, '.hidden'):
            with self.subTest(extra=extra):
                done, files = self.run_step(extra=extra)
                self.assertEqual(done.returncode, 1)
                self.assertIn('Expected dist to hold %s and %s alone' % (HARNESS, BRIDGE), done.stderr)
                self.assertNotIn('checksums.txt', files)


class TheRunsFiles(unittest.TestCase):
    """Hold the run's files to their checksums, after the gate: the two archives alone, in the order
    the pack step writes them, each at its digest."""

    def run_step(self, lines=None, change=None):
        with tempfile.TemporaryDirectory(prefix='release-run-') as room:
            files = {HARNESS: b'harness archive', BRIDGE: b'bridge archive'}
            for name, data in files.items():
                Path(room, name).write_bytes(data)
            if lines is None:
                lines = [HARNESS, BRIDGE]
            Path(room, 'checksums.txt').write_text(''.join('%s  %s\n' % (hashlib.sha256(files.get(name, b'')).hexdigest(), name)
                                                           for name in lines), encoding='utf-8')
            if change:
                change(room)
            return run(step_script('publish', "Hold the run's files to their checksums"), room, {'VERSION': VERSION})

    def test_the_two_archives_at_their_digests_pass(self):
        done = self.run_step()
        self.assertEqual(done.returncode, 0, done.stderr)

    def test_checksums_that_do_not_name_the_two_archives_alone_refuse(self):
        for lines in ([HARNESS], [BRIDGE], [BRIDGE, HARNESS], [HARNESS, BRIDGE, HARNESS], [HARNESS, BRIDGE, 'other.tgz']):
            with self.subTest(lines=lines):
                done = self.run_step(lines)
                self.assertEqual(done.returncode, 1)
                self.assertIn('checksums.txt does not name %s and %s alone' % (HARNESS, BRIDGE), done.stderr)

    def test_an_archive_changed_after_its_checksum_refuses(self):
        done = self.run_step(change=lambda room: Path(room, BRIDGE).write_bytes(b'another archive'))
        self.assertEqual(done.returncode, 1)
        self.assertIn('FAILED', done.stdout)


class TheRelease(unittest.TestCase):
    """The draft and the published release hold the three files this run wrote, by digest, or the
    run fails: the draft is never published, and a published release that differs is reported."""

    NOTES = 'Notes of the release.'

    def run_step(self, name, assets, draft):
        with tempfile.TemporaryDirectory(prefix='release-publish-') as room:
            files = {HARNESS: b'harness archive', BRIDGE: b'bridge archive'}
            files['checksums.txt'] = ''.join('%s  %s\n' % (hashlib.sha256(files[n]).hexdigest(), n)
                                             for n in (HARNESS, BRIDGE)).encode()
            Path(room, 'run').mkdir()
            for file, data in files.items():
                Path(room, 'run', file).write_bytes(data)
            Path(room, 'run', 'release-notes.md').write_text(self.NOTES + '\n', encoding='utf-8')
            listed = [(file, digest(files[file])) for file in files] if assets is None else assets(files)
            path = install(room, 'gh', GH_SHIM)
            calls = Path(room, 'calls')
            calls.write_text('', encoding='utf-8')
            done = run(step_script('publish', name), room, {
                'PATH': path, 'VERSION': VERSION, 'RELEASE_TAG': TAG, 'RELEASE_ID': '4242', 'GH_TOKEN': 'fake-token',
                'GH_REPO': 'owner/repo', 'GH_SHIM_CALLS': str(calls),
                'GH_SHIM_RELEASE': json.dumps({'tag': TAG, 'notes': self.NOTES, 'draft': draft, 'assets': listed})})
            return done, calls.read_text(encoding='utf-8').splitlines()

    def without(self, name):
        return lambda files: [(file, digest(data)) for file, data in files.items() if file != name]

    def test_the_draft_with_the_three_files_is_published(self):
        done, patched = self.run_step('Require the draft to hold what this run wrote, and publish it', None, True)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(len(patched), 1)
        self.assertIn('draft=false', json.loads(patched[0]))

    def test_a_draft_without_one_of_the_three_files_is_not_published(self):
        for missing in (BRIDGE, HARNESS, 'checksums.txt'):
            with self.subTest(missing=missing):
                done, patched = self.run_step('Require the draft to hold what this run wrote, and publish it',
                                              self.without(missing), True)
                self.assertEqual(done.returncode, 1)
                self.assertIn('The draft does not hold what this run wrote', done.stderr)
                self.assertEqual(patched, [])

    def test_a_draft_whose_bridge_archive_was_replaced_is_not_published(self):
        replaced = lambda files: [(file, digest(b'replaced' if file == BRIDGE else data)) for file, data in files.items()]
        done, patched = self.run_step('Require the draft to hold what this run wrote, and publish it', replaced, True)
        self.assertEqual(done.returncode, 1)
        self.assertEqual(patched, [])

    def test_the_published_release_is_held_to_the_three_files(self):
        name = 'Require the published release to hold what this run wrote'
        done, _ = self.run_step(name, None, False)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn(BRIDGE, done.stdout)
        for missing in (BRIDGE, HARNESS):
            with self.subTest(missing=missing):
                done, _ = self.run_step(name, self.without(missing), False)
                self.assertEqual(done.returncode, 1)
                self.assertIn('The published release does not hold what this run wrote', done.stderr)


class TheWorkflow(unittest.TestCase):
    """The steps that hand the files on name all three: the upload, the attestation and the draft.
    No package registry is involved."""

    def test_the_upload_attestation_and_draft_name_both_archives(self):
        release = RELEASE.read_text(encoding='utf-8')
        upload = step_block(job_block(release, 'package'), "Upload the release's files")
        self.assertIn('            dist/judgment-pack-harness-*.tgz\n            dist/judgment-pack-gateway-bridge-*.tgz\n'
                      '            dist/checksums.txt\n            dist/release-notes.md\n', upload)
        self.assertIn('          if-no-files-found: error\n', upload)
        attest = step_block(job_block(release, 'attest-and-draft'), "Attest the release's files")
        self.assertIn('          subject-path: |\n            dist/judgment-pack-harness-${{ env.VERSION }}.tgz\n'
                      '            dist/judgment-pack-gateway-bridge-${{ env.VERSION }}.tgz\n            dist/checksums.txt\n', attest)
        self.assertEqual(release.count('uses: actions/attest@'), 1)
        draft = step_block(job_block(release, 'attest-and-draft'), 'Create draft release')
        self.assertIn('gh release create "${RELEASE_TAG}" "dist/judgment-pack-harness-${VERSION}.tgz" '
                      '"dist/judgment-pack-gateway-bridge-${VERSION}.tgz" dist/checksums.txt \\\n', draft)

    def test_no_registry_is_published_to(self):
        release = RELEASE.read_text(encoding='utf-8')
        self.assertNotIn('npm publish', release)
        self.assertNotIn('registry-url', release)
        self.assertNotIn('NODE_AUTH_TOKEN', release)


if __name__ == '__main__':
    unittest.main()
