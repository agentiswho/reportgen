"""Synthetic regression tests for bounded SVG inspection."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import privacy_scan

SAFE = b'<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" viewBox="0 0 40 20"><rect x="1" y="1" width="5" height="5" fill="#123456"/><path d="M1 1 L4 4 h2 v2 z" fill="#fff"/><text x="8" y="12" font-family="sans-serif" font-size="8" fill="#123">SAFE</text></svg>'
SPLIT = SAFE.replace(b'SAFE</text>', b'/' + b'home/</text><text x="8" y="12" font-family="sans-serif" font-size="8" fill="#123">synthetic-user/private</text>')


def payload(path):
    p = subprocess.run([os.sys.executable, str(Path(privacy_scan.__file__)), '--payload-file', str(path)], capture_output=True, text=True, check=False)
    return p.returncode, json.loads(p.stdout), p.stderr


class SVGPrivacyTests(unittest.TestCase):
    def test_supported_svg_payload_and_unsupported_name(self):
        with tempfile.TemporaryDirectory() as d:
            path = Path(d, 'sample.svg'); path.write_bytes(SAFE)
            status, result, err = payload(path)
            self.assertEqual((status, result, err), (0, {'result': 'PASS', 'rules': []}, ''))
            path = Path(d, 'sample.txt'); path.write_bytes(SAFE)
            status, result, err = payload(path)
            self.assertNotEqual(status, 0)
            self.assertIn('UNINSPECTABLE_ARTIFACT', result['rules'])
            self.assertEqual(err, '')
            path.write_bytes(b'<!-- ' + b'x' * 5000 + b' -->' + SAFE)
            status, result, err = payload(path)
            self.assertNotEqual(status, 0)
            self.assertIn('UNINSPECTABLE_ARTIFACT', result['rules'])
            self.assertEqual(err, '')

    def test_unsafe_ambiguous_or_unbounded_svg_is_rejected(self):
        cases = [
            SAFE.replace(b'<rect ', b'<rect onload="alert(1)" ', 1),
            SAFE.replace(b'<rect ', b'<rect href="https://example.invalid/a" ', 1),
            SAFE.replace(b'<rect ', b'<rect style="fill:red" ', 1),
            SAFE.replace(b'<rect ', b'<rect data-hidden="x" ', 1),
            SAFE.replace(b'<rect ', b'<!-- hidden --><rect ', 1),
            b'<!DOCTYPE svg [<!ENTITY x "synthetic">]>' + SAFE,
            SAFE.replace(b'SAFE', b'&#83;AFE'),
            SAFE.replace(b'<text ', b'<foreignObject ', 1).replace(b'</text>', b'</foreignObject>', 1),
            SAFE.replace(b'<text ', b'<text xmlns:x="https://example.invalid/x" ', 1),
            SAFE.replace(b'M1 1 L4 4 h2 v2 z', b'M1 1 C2 2 3 3 4 4'),
            SAFE.replace(b'M1 1 L4 4 h2 v2 z', b'M1 1 L2'),
            SAFE.replace(b'width="40"', b'width="999999999"', 1),
            SAFE.replace(b'viewBox="0 0 40 20"', b'viewBox="0 0 0 20"', 1),
            SAFE.replace(b'x="8" y="12"', b'x="9999" y="12"', 1),
            SAFE.replace(b'width="5" height="5"', b'width="40" height="5"', 1),
            SAFE.replace(b'M1 1 L4 4 h2 v2 z', b'M1 1 L9999 4'),
            SAFE.replace(b'SAFE', b'X' * 10000),
            SAFE.replace(b'SAFE', b'synthetic@' + b'synthetic.test'),
            SAFE.replace(b'SAFE', b'/' + b'home/' + b'synthetic-user/private'),
            SPLIT,
            SAFE.replace(b'SAFE', b'%25252F' + b'home%25252Fsynthetic-user'),
            SAFE.replace(b'SAFE', b'\\u002F' + b'home\\u002Fsynthetic-user'),
            SAFE[:-6],
        ]
        with tempfile.TemporaryDirectory() as d:
            p = Path(d, 'sample.svg')
            for i, data in enumerate(cases):
                with self.subTest(case=i):
                    p.write_bytes(data); status, result, err = payload(p)
                    self.assertNotEqual(status, 0)
                    self.assertEqual(result['result'], 'BLOCK')
                    self.assertEqual(err, '')

    def test_staged_and_history_inspect_each_svg_alias(self):
        with tempfile.TemporaryDirectory() as d:
            repo = Path(d)
            def git(*args):
                return subprocess.check_output(['git', '-C', str(repo), *args], stderr=subprocess.DEVNULL)
            git('init', '-q'); git('config', 'user.name', 'Synthetic Tester'); git('config', 'user.email', 'synthetic@example.invalid')
            Path(d, 'readme.txt').write_text('safe baseline\n')
            git('add', 'readme.txt'); git('commit', '-qm', 'Baseline')
            base = git('rev-parse', 'HEAD').decode().strip()
            Path(d, 'one.svg').write_bytes(SAFE); Path(d, 'two.svg').write_bytes(SAFE)
            git('add', 'one.svg', 'two.svg')
            self.assertEqual(privacy_scan.inspect_git(repo, staged=True), set())
            git('commit', '-qm', 'Add SVG examples')
            self.assertEqual(privacy_scan.inspect_git(repo, base), set())
            Path(d, 'alias.txt').write_bytes(SAFE); git('add', 'alias.txt')
            self.assertIn('UNINSPECTABLE_ARTIFACT', privacy_scan.inspect_git(repo, staged=True))
            git('commit', '-qm', 'Add ambiguous alias')
            Path(d, 'alias.txt').write_text('safe replacement\n'); git('add', 'alias.txt'); git('commit', '-qm', 'Replace alias')
            self.assertIn('UNINSPECTABLE_ARTIFACT', privacy_scan.inspect_git(repo, base))

    def test_split_text_is_blocked_in_staged_and_removed_history(self):
        with tempfile.TemporaryDirectory() as d:
            repo = Path(d)
            def git(*args):
                return subprocess.check_output(['git', '-C', str(repo), *args], stderr=subprocess.DEVNULL)
            git('init', '-q'); git('config', 'user.name', 'Synthetic Tester'); git('config', 'user.email', 'synthetic@example.invalid')
            Path(d, 'sample.svg').write_bytes(SAFE); git('add', 'sample.svg'); git('commit', '-qm', 'Baseline')
            base = git('rev-parse', 'HEAD').decode().strip()
            Path(d, 'sample.svg').write_bytes(SPLIT); git('add', 'sample.svg')
            self.assertIn('UNINSPECTABLE_ARTIFACT', privacy_scan.inspect_git(repo, staged=True))
            git('commit', '-qm', 'Add synthetic split text')
            Path(d, 'sample.svg').write_bytes(SAFE); git('add', 'sample.svg'); git('commit', '-qm', 'Restore safe example')
            self.assertIn('UNINSPECTABLE_ARTIFACT', privacy_scan.inspect_git(repo, base))


if __name__ == '__main__':
    unittest.main()
