"""The direction between the harness and the gateway bridge helper (ADR-0034 §1).

The helper may import the harness; the harness and the Go adapter packages never import the helper.
Four rules hold it: no file under packages/harness names the helper's package or a path into
packages/gateway-bridge; packages/harness/package.json lists the helper in no dependency field; no Go
file outside go/gatewaybridge imports the helper's Go path; and the helper reaches the harness only
by its published entry points. In TypeScript that is no relative path into packages/harness. In Go a
relative import does not build, but Go lets go/gatewaybridge import the module's own internal
packages, which hosts cannot: so the Go helper imports no internal package of the module but its
own. Standard library only, so the existing Python step runs it with nothing to install.
"""

import json
import os
import re
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = '@judgment-pack/gateway-bridge'
GO_MODULE = 'github.com/Judgment-Pack/judgment-pack-agent/go'
GO_PATH = GO_MODULE + '/gatewaybridge'
SKIPPED = {'node_modules', 'dist', '.git', '.vite'}
DEPENDENCY_FIELDS = ('dependencies', 'devDependencies', 'peerDependencies', 'optionalDependencies',
                     'bundleDependencies', 'bundledDependencies', 'peerDependenciesMeta', 'overrides')
# A path into the helper's directory: by its repository path, or relative from a sibling.
HELPER_PATH = re.compile(r'packages/gateway-bridge|(?:^|[^A-Za-z0-9_.-])(?:\.\./)+gateway-bridge(?:[/"\'`]|$)')
GO_IMPORT = re.compile(r'"' + re.escape(GO_PATH) + r'(?:/[^"]*)?"')
# A quoted path of the module with an internal element: the package Go hides from hosts.
GO_INTERNAL = re.compile(r'"' + re.escape(GO_MODULE) + r'/((?:[^"/]+/)*internal(?:/[^"]*)?)"')
# A quoted relative path, or a Markdown link to one.
RELATIVE = re.compile(r'["\'`](\.{1,2}/[^"\'`\s]*)["\'`]|\]\((\.{1,2}/[^)\s]+)\)')


def files(top):
    """Every file under top, leaving out installed modules, build output and version-control state."""
    for directory, children, names in os.walk(top):
        children[:] = sorted(name for name in children if name not in SKIPPED)
        for name in sorted(names):
            yield Path(directory) / name


def text(path):
    return path.read_bytes().decode('utf-8', errors='replace')


def harness_naming_problems(root):
    harness = root / 'packages' / 'harness'
    problems = []
    for path in files(harness):
        body = text(path)
        if PACKAGE in body or HELPER_PATH.search(body):
            problems.append(path.relative_to(root).as_posix())
    return problems


def manifest_problems(root):
    manifest = json.loads((root / 'packages' / 'harness' / 'package.json').read_text(encoding='utf-8'))

    def names(value):
        if isinstance(value, dict):
            return any(key == PACKAGE or names(item) for key, item in value.items())
        if isinstance(value, list):
            return any(names(item) for item in value)
        return value == PACKAGE

    return [field for field in DEPENDENCY_FIELDS if field in manifest and names(manifest[field])]


def go_import_problems(root):
    own = root / 'go' / 'gatewaybridge'
    problems = []
    for path in files(root):
        if path.suffix != '.go' or own in path.parents:
            continue
        if GO_IMPORT.search(text(path)):
            problems.append(path.relative_to(root).as_posix())
    return problems


def go_helper_files(root):
    """The Go helper's own files: the package hosts import, never empty while the helper exists."""
    own = root / 'go' / 'gatewaybridge'
    return [path for path in files(own) if path.suffix == '.go'] if own.is_dir() else []


def go_internal_reach_problems(root):
    problems = []
    for path in go_helper_files(root):
        for match in GO_INTERNAL.finditer(text(path)):
            if not match.group(1).startswith('gatewaybridge/'):
                problems.append('%s: %s' % (path.relative_to(root).as_posix(), match.group(0)))
    return problems


def relative_reach_problems(root):
    helper = root / 'packages' / 'gateway-bridge'
    harness = (root / 'packages' / 'harness').resolve()
    problems = []
    for path in files(helper):
        for match in RELATIVE.finditer(text(path)):
            target = (path.parent / (match.group(1) or match.group(2))).resolve()
            if target == harness or harness in target.parents:
                problems.append('%s: %s' % (path.relative_to(root).as_posix(), match.group(0)))
    return problems


class GatewayBridgeDirectionTests(unittest.TestCase):
    def test_no_file_of_the_harness_names_the_helper(self):
        self.assertEqual(harness_naming_problems(ROOT), [])

    def test_the_harness_manifest_lists_the_helper_in_no_dependency_field(self):
        self.assertEqual(manifest_problems(ROOT), [])

    def test_no_go_file_outside_the_helper_imports_it(self):
        self.assertTrue(any(path.name == 'bridge.go' for path in go_helper_files(ROOT)))
        self.assertEqual(go_import_problems(ROOT), [])

    def test_the_go_helper_imports_no_internal_package_of_the_harness(self):
        self.assertEqual(go_internal_reach_problems(ROOT), [])

    def test_the_helper_reaches_the_harness_by_no_relative_path(self):
        self.assertTrue((ROOT / 'packages' / 'gateway-bridge' / 'package.json').is_file())
        self.assertEqual(relative_reach_problems(ROOT), [])

    def test_each_rule_finds_what_it_refuses_in_a_tree_made_for_it(self):
        with tempfile.TemporaryDirectory() as made:
            root = Path(made)
            (root / 'packages' / 'harness').mkdir(parents=True)
            (root / 'packages' / 'gateway-bridge').mkdir(parents=True)
            (root / 'go' / 'adapter').mkdir(parents=True)
            (root / 'go' / 'gatewaybridge').mkdir(parents=True)
            (root / 'packages' / 'harness' / 'package.json').write_text('{"peerDependencies":{"%s":"0.0.0"}}' % PACKAGE)
            (root / 'packages' / 'harness' / 'a.ts').write_text("import x from '%s'\n" % PACKAGE)
            (root / 'packages' / 'harness' / 'b.ts').write_text("import y from '../gateway-bridge/index.js'\n")
            (root / 'packages' / 'harness' / 'c.md').write_text('see packages/gateway-bridge/README.md\n')
            (root / 'go' / 'adapter' / 'a.go').write_text('package adapter\n\nimport _ "%s"\n' % GO_PATH)
            (root / 'go' / 'gatewaybridge' / 'own.go').write_text('package gatewaybridge\n\nimport _ "%s/internal"\n' % GO_PATH)
            (root / 'go' / 'gatewaybridge' / 'deep.go').write_text(
                'package gatewaybridge\n\nimport (\n\t_ "%s/internal/depcheck"\n\tx "%s/adapter/internal/physicaldispatch"\n\t_ "%s/context"\n)\n'
                % (GO_MODULE, GO_MODULE, GO_MODULE))
            (root / 'go' / 'context').mkdir()
            (root / 'go' / 'context' / 'b_test.go').write_text('package context_test\n\nimport _ "%s/inner"\n' % GO_PATH)
            (root / 'packages' / 'gateway-bridge' / 'a.ts').write_text("import z from '../harness/engine.js'\n")
            (root / 'packages' / 'gateway-bridge' / 'b.json').write_text('{"extends": "../../packages/harness/tsconfig.json"}\n')
            (root / 'packages' / 'gateway-bridge' / 'c.md').write_text('[guide](../harness/README.md)\n')
            (root / 'packages' / 'gateway-bridge' / 'd.ts').write_text("import ok from '@judgment-pack/harness/engine'\nimport own from './own.js'\n")
            self.assertEqual(harness_naming_problems(root), ['packages/harness/a.ts', 'packages/harness/b.ts', 'packages/harness/c.md', 'packages/harness/package.json'])
            self.assertEqual(manifest_problems(root), ['peerDependencies'])
            self.assertEqual(go_import_problems(root), ['go/adapter/a.go', 'go/context/b_test.go'])
            self.assertEqual([problem.split(': ')[1] for problem in go_internal_reach_problems(root)],
                             ['"%s/internal/depcheck"' % GO_MODULE, '"%s/adapter/internal/physicaldispatch"' % GO_MODULE])
            self.assertEqual([problem.split(':')[0] for problem in relative_reach_problems(root)],
                             ['packages/gateway-bridge/a.ts', 'packages/gateway-bridge/b.json', 'packages/gateway-bridge/c.md'])


if __name__ == '__main__':
    unittest.main()
