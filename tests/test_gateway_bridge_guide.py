"""The host guide of the gateway bridge helper (docs/design/gateway-bridge-host.md) shows compiled code.

The guide's code blocks are regions of two example files: packages/gateway-bridge/examples/host.ts,
which the package's typecheck compiles, and go/gatewaybridge/example_test.go, which go vet and go test
compile. Each region sits between a `// guide:<name>` line and an `// end` line. The guide names each
block's region in a comment just before it. These tests hold every block to its region, every region
to one block, and the guide's refusal table to the codes both languages define. Standard library only,
so the existing Python step runs it with nothing to install.
"""

import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
GUIDE = 'docs/design/gateway-bridge-host.md'
TS_EXAMPLE = 'packages/gateway-bridge/examples/host.ts'
GO_EXAMPLE = 'go/gatewaybridge/example_test.go'
LANGUAGES = {TS_EXAMPLE: 'ts', GO_EXAMPLE: 'go'}
# The example imports the package by its source path; a host imports it by its name.
TS_IMPORT = ("'../index.js'", "'@judgment-pack/gateway-bridge'")
MARKER = re.compile(r'^<!-- example: (\S+) ([a-z-]+) -->\n```([a-z]+)\n(.*?)\n```$', re.M | re.S)
LOOSE_MARKER = re.compile(r'<!-- example:')
REGION = re.compile(r'^// guide:([a-z-]+)$')


def read(path):
    return (ROOT / path).read_text(encoding='utf-8')


def regions(path, text=None):
    """Each region of an example file by its name, as a host would write it."""
    found, name, lines = {}, None, []
    for line in (read(path) if text is None else text).split('\n'):
        start = REGION.match(line)
        if start:
            if name is not None:
                raise ValueError('%s: region %s opens inside %s' % (path, start.group(1), name))
            name, lines = start.group(1), []
            continue
        if line == '// end':
            if name is None or name in found:
                raise ValueError('%s: an end with no open region, or a region named twice' % path)
            found[name] = '\n'.join(lines).strip('\n')
            name = None
            continue
        if name is not None:
            lines.append(line.replace(*TS_IMPORT) if path == TS_EXAMPLE else line)
    if name is not None:
        raise ValueError('%s: region %s is not closed' % (path, name))
    return found


def shown(guide):
    """Each block the guide shows, as (file, region, language, text)."""
    return [match.groups() for match in MARKER.finditer(guide)]


def problems(guide, examples):
    """What differs between the guide's blocks and the examples' regions."""
    found = []
    blocks = shown(guide)
    if len(blocks) != len(LOOSE_MARKER.findall(guide)):
        found.append('a marker is not followed directly by its code block')
    seen = set()
    for path, name, language, text in blocks:
        if path not in examples:
            found.append('%s is not an example file' % path)
            continue
        if language != LANGUAGES[path]:
            found.append('%s %s is shown as %s' % (path, name, language))
        if (path, name) in seen:
            found.append('%s %s is shown twice' % (path, name))
        seen.add((path, name))
        region = examples[path].get(name)
        if region is None:
            found.append('%s has no region %s' % (path, name))
        elif region != text:
            found.append('%s %s differs from the guide' % (path, name))
    for path, named in examples.items():
        for name in named:
            if (path, name) not in seen:
                found.append('%s %s is not shown' % (path, name))
    return found


def table_codes(guide):
    return re.findall(r'^\| `([a-z-]+)` \|', guide, re.M)


def ts_codes():
    body = read('packages/gateway-bridge/refusal.ts')
    listed = re.search(r'export const GATEWAY_BRIDGE_CODES = \[(.*?)\]', body, re.S).group(1)
    return re.findall(r"'([a-z-]+)'", listed)


def go_codes():
    return re.findall(r'^\t[A-Z][A-Za-z]* +Code = "([a-z-]+)"$', read('go/gatewaybridge/refusal.go'), re.M)


class TheGuide(unittest.TestCase):
    def setUp(self):
        self.guide = read(GUIDE)
        self.examples = {path: regions(path) for path in LANGUAGES}

    def test_every_block_is_its_region_and_every_region_is_shown(self):
        self.assertEqual(problems(self.guide, self.examples), [])
        # Both languages show the same parts.
        self.assertEqual(sorted(self.examples[TS_EXAMPLE]), sorted(self.examples[GO_EXAMPLE]))
        self.assertEqual(sorted(self.examples[TS_EXAMPLE]), ['credentials', 'imports', 'make'])

    def test_a_block_that_drifts_is_found(self):
        ts = self.examples[TS_EXAMPLE]
        for name, text in ts.items():
            with self.subTest(region=name):
                changed = dict(self.examples, **{TS_EXAMPLE: dict(ts, **{name: text + '\n// another line'})})
                self.assertIn('%s %s differs from the guide' % (TS_EXAMPLE, name), problems(self.guide, changed))
        dropped = self.guide.replace('<!-- example: go/gatewaybridge/example_test.go credentials -->\n', '', 1)
        self.assertIn('%s credentials is not shown' % GO_EXAMPLE, problems(dropped, self.examples))
        spaced = self.guide.replace('<!-- example: go/gatewaybridge/example_test.go make -->\n', '<!-- example: go/gatewaybridge/example_test.go make -->\n\n', 1)
        self.assertIn('a marker is not followed directly by its code block', problems(spaced, self.examples))

    def test_a_region_is_read_as_a_host_writes_it(self):
        self.assertIn("from '@judgment-pack/gateway-bridge'", self.examples[TS_EXAMPLE]['imports'])
        self.assertNotIn("'../index.js'", ''.join(self.examples[TS_EXAMPLE].values()))
        with self.assertRaises(ValueError):
            regions(GO_EXAMPLE, '// guide:make\nfunc A() {}\n')
        with self.assertRaises(ValueError):
            regions(GO_EXAMPLE, '// guide:make\n// guide:run\n// end\n')

    def test_the_refusal_table_lists_every_code_once(self):
        listed = table_codes(self.guide)
        self.assertEqual(ts_codes(), go_codes())
        self.assertEqual(len(ts_codes()), 33)
        self.assertEqual(sorted(listed), sorted(ts_codes()))

    def test_the_examples_are_compiled_and_not_shipped(self):
        # The package's typecheck takes every .ts file; its build and its archive take neither example.
        config = json.loads(read('packages/gateway-bridge/tsconfig.json'))
        build = json.loads(read('packages/gateway-bridge/tsconfig.build.json'))
        manifest = json.loads(read('packages/gateway-bridge/package.json'))
        self.assertEqual(config['include'], ['**/*.ts'])
        self.assertEqual(build['include'], ['*.ts'])
        self.assertEqual(manifest['files'], ['dist', 'README.md'])
        self.assertIn('tsc -p tsconfig.json', manifest['scripts']['build'])
        # A Go file named _test.go is compiled by go vet and go test, and is in no host's build.
        self.assertTrue(GO_EXAMPLE.endswith('_test.go'))
        self.assertIn('\nfunc Example() {\n', read(GO_EXAMPLE))
        self.assertTrue(read(GO_EXAMPLE).startswith('package gatewaybridge_test\n'))


if __name__ == '__main__':
    unittest.main()
