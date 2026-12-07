"""Synthetic privacy and publication-range regressions; no remote publisher."""

import json
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest

import privacy_scan


class PrivacyScanTests(unittest.TestCase):
    def test_synthetic_paths_in_plain_json_url_and_html_are_blocked(self):
        path = "/" + "home/" + "synthetic-user/workspace"
        samples = [path, json.dumps({"body": path}), path.replace("/", "\\u002f"), path.replace("/", "%2F"), json.dumps({"body": path}).replace("/", "\\/")]
        windows = "C:" + "\\Users\\" + "synthetic-user\\workspace"
        samples.extend([windows, json.dumps({"body": windows}), "<!-- " + path + " -->"])
        samples.append(json.dumps({"body": "/" + "home/" + "کاربر_آزمایشی/workspace"}))
        for value in samples:
            with self.subTest(format=type(value).__name__):
                self.assertIn("PERSONAL_PATH", privacy_scan.inspect_text(value.encode()))

    def test_public_references_and_reviewed_synthetic_examples_are_allowed(self):
        safe = "internal/service.go:42; synthetic@example.invalid; user@example.com; <local-user>"
        placeholder = "/" + "home/<local-user>/workspace"
        self.assertEqual(privacy_scan.inspect_text((safe + placeholder).encode()), set())

    def test_unapproved_email_and_credential_url_are_blocked(self):
        self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_text(("synthetic-person@" + "synthetic.test").encode()))
        self.assertIn("CREDENTIAL_URL", privacy_scan.inspect_text(("https://" + "synthetic-user:synthetic-password@host.invalid").encode()))
        self.assertEqual(privacy_scan.inspect_text(b"123+synthetic@users.noreply.github.com"), set())

    def test_only_exact_public_github_service_identity_is_allowed(self):
        self.assertEqual(privacy_scan.inspect_text(b"GitHub <noreply@github.com>"), set())
        self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_text(("synthetic-staff@" + "github.com").encode()))
        for prefix in ["+", "-", "%", "!", "#", "$", "&", "'", "*", "/", "=", "?", "^", "`", "{", "|", "}", "~", "π", "\u0301", "\u2211", "\U0001f4bc", "\u200d"]:
            self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_text((prefix + "noreply@github.com").encode()))
        for suffix in ["\u0301", "\u2211", "\U0001f4bc", "\u200d", ".synthetic.test"]:
            self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_text(("noreply@github.com" + suffix).encode()))
        quoted = '"noreply"@' + "github.com"
        self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_text(quoted.encode()))

    def test_unknown_binary_and_sensitive_filenames_are_blocked(self):
        self.assertIn("UNINSPECTABLE_CONTENT", privacy_scan.inspect_text(b"\xff\0synthetic"))
        for name in [".agents/private/session.json", ".codex/local/config.json", ".env.production", "example.key"]:
            self.assertIn("RESTRICTED_RUNTIME_FILE", privacy_scan.inspect_name(name))
        for name in [".agents/protocols/security.md", "internal/cache/.gitkeep", ".env.example"]:
            self.assertEqual(privacy_scan.inspect_name(name), set())

    def test_artifacts_lfs_and_personal_filenames_are_blocked(self):
        for name in ["report.pdf", "bundle.zip", "figure.svg", "export.sqlite"]:
            self.assertIn("UNINSPECTABLE_ARTIFACT", privacy_scan.inspect_name(name))
        for content in [b"%PDF-1.7 synthetic", b"version https://git-lfs.github.com/spec/v1\noid sha256:synthetic\nsize 12\n"]:
            self.assertIn("UNINSPECTABLE_ARTIFACT", privacy_scan.inspect_text(content))
        self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_name("synthetic-person@" + "synthetic.test.txt"))

    def test_removed_historical_content_and_metadata_in_outgoing_range_are_checked(self):
        with tempfile.TemporaryDirectory() as scratch:
            repo = Path(scratch)
            def git(*args):
                return subprocess.check_output(["git", "-C", str(repo), *args], stderr=subprocess.DEVNULL)
            git("init", "-q")
            git("config", "user.name", "Synthetic Tester")
            git("config", "user.email", "synthetic@example.invalid")
            file = repo / "file.txt"
            file.write_text("safe baseline\n")
            git("add", "file.txt"); git("commit", "-qm", "Baseline")
            base = git("rev-parse", "HEAD").decode().strip()
            file.write_text("/" + "home/" + "synthetic-user/workspace\n")
            git("add", "file.txt"); git("commit", "-qm", "Synthetic path")
            file.write_text("safe current content\n")
            git("add", "file.txt"); git("commit", "-qm", "Remove synthetic path")
            self.assertIn("PERSONAL_PATH", privacy_scan.inspect_git(repo, base))
            self.assertEqual(privacy_scan.inspect_git(repo, staged=True), set())
            git("config", "user.email", "synthetic@" + "synthetic.test")
            git("commit", "--allow-empty", "-qm", "Synthetic identity")
            self.assertIn("UNAPPROVED_EMAIL", privacy_scan.inspect_git(repo, base))
            with self.assertRaises(privacy_scan.InspectionError):
                privacy_scan.inspect_git(repo, "not-a-commit")

    def test_error_output_contains_only_rule_identifiers(self):
        with tempfile.TemporaryDirectory() as scratch:
            result = subprocess.run(
                [os.sys.executable, str(Path(privacy_scan.__file__)), "--payload-file", str(Path(scratch) / "absent")],
                capture_output=True, text=True, check=False,
            )
        self.assertEqual(result.returncode, 1)
        self.assertEqual(json.loads(result.stdout), {"result": "BLOCK", "rules": ["INSPECTION_ERROR"]})
        self.assertEqual(result.stderr, "")

    def test_fifo_payload_is_denied_without_waiting_for_a_writer(self):
        if not hasattr(os, "mkfifo"):
            self.skipTest("FIFO is unavailable on this platform")
        with tempfile.TemporaryDirectory() as scratch:
            fifo = Path(scratch) / "synthetic-payload"
            os.mkfifo(fifo)
            result = subprocess.run(
                [os.sys.executable, str(Path(privacy_scan.__file__)), "--payload-file", str(fifo)],
                capture_output=True, text=True, timeout=5, check=False,
            )
        self.assertEqual(result.returncode, 1)
        self.assertEqual(json.loads(result.stdout), {"result": "BLOCK", "rules": ["INSPECTION_ERROR"]})
        self.assertEqual(result.stderr, "")

    def test_sha256_commit_ranges_are_supported(self):
        with tempfile.TemporaryDirectory() as scratch:
            repo = Path(scratch)
            def git(*args):
                return subprocess.check_output(["git", "-C", str(repo), *args], stderr=subprocess.DEVNULL)
            git("init", "-q", "--object-format=sha256")
            git("config", "user.name", "Synthetic Tester")
            git("config", "user.email", "synthetic@example.invalid")
            git("commit", "--allow-empty", "-qm", "Baseline")
            base = git("rev-parse", "HEAD").decode().strip()
            self.assertEqual(len(base), 64)
            (repo / "file.txt").write_text("safe public content")
            git("add", "file.txt"); git("commit", "-qm", "Safe change")
            self.assertEqual(privacy_scan.inspect_git(repo, base), set())

    def test_partial_clone_cannot_invoke_a_repository_configured_helper(self):
        with tempfile.TemporaryDirectory() as scratch:
            root = Path(scratch)
            repo = root / "repo"
            repo.mkdir()
            marker = root / "helper-invoked"
            helper = root / "synthetic-helper"
            helper.write_text("#!/bin/sh\necho invoked > " + shlex.quote(str(marker)) + "\nexit 1\n")
            helper.chmod(0o700)
            def git(*args):
                return subprocess.check_output(["git", "-C", str(repo), *args], stderr=subprocess.DEVNULL)
            git("init", "-q")
            git("config", "user.name", "Synthetic Tester")
            git("config", "user.email", "synthetic@example.invalid")
            git("commit", "--allow-empty", "-qm", "Baseline")
            base = git("rev-parse", "HEAD").decode().strip()
            (repo / "file.txt").write_text("safe synthetic content")
            git("add", "file.txt"); git("commit", "-qm", "Synthetic partial clone")
            oid = git("rev-parse", "HEAD:file.txt").decode().strip()
            (repo / ".git" / "objects" / oid[:2] / oid[2:]).unlink()
            git("config", "core.repositoryformatversion", "1")
            git("config", "extensions.partialClone", "synthetic")
            git("config", "remote.synthetic.url", "ext::" + str(helper))
            git("config", "remote.synthetic.promisor", "true")
            git("config", "remote.synthetic.partialclonefilter", "blob:none")
            git("config", "protocol.ext.allow", "always")
            with self.assertRaises(privacy_scan.InspectionError):
                privacy_scan.inspect_git(repo, base)
            self.assertFalse(marker.exists())

    def test_grafts_cannot_hide_a_historical_personal_path(self):
        with tempfile.TemporaryDirectory() as scratch:
            repo = Path(scratch)
            def git(*args):
                return subprocess.check_output(["git", "-C", str(repo), *args], stderr=subprocess.DEVNULL)
            git("init", "-q")
            git("config", "user.name", "Synthetic Tester")
            git("config", "user.email", "synthetic@example.invalid")
            git("commit", "--allow-empty", "-qm", "Baseline")
            base = git("rev-parse", "HEAD").decode().strip()
            file = repo / "file.txt"
            file.write_text("/" + "home/" + "synthetic-user/workspace")
            git("add", "file.txt"); git("commit", "-qm", "Synthetic historical path")
            file.write_text("safe current content")
            git("add", "file.txt"); git("commit", "-qm", "Safe head")
            head = git("rev-parse", "HEAD").decode().strip()
            (repo / ".git/info/grafts").write_text(head + " " + base + "\n")
            self.assertIn("PERSONAL_PATH", privacy_scan.inspect_git(repo, base))

    def test_signature_display_cannot_execute_repository_configured_gpg(self):
        with tempfile.TemporaryDirectory() as scratch:
            root = Path(scratch)
            repo = root / "repo"
            repo.mkdir()
            marker = root / "gpg-invoked"
            helper = root / "synthetic-gpg"
            helper.write_text("#!/bin/sh\necho invoked > " + shlex.quote(str(marker)) + "\nexit 1\n")
            helper.chmod(0o700)
            def git(*args, **kwargs):
                return subprocess.check_output(["git", "-C", str(repo), *args], stderr=subprocess.DEVNULL, **kwargs)
            git("init", "-q")
            git("config", "user.name", "Synthetic Tester")
            git("config", "user.email", "synthetic@example.invalid")
            git("commit", "--allow-empty", "-qm", "Baseline")
            base = git("rev-parse", "HEAD").decode().strip()
            tree = git("rev-parse", "HEAD^{tree}").decode().strip()
            raw = ("tree " + tree + "\nparent " + base + "\nauthor Synthetic <synthetic@example.invalid> 1700000000 +0000\ncommitter Synthetic <synthetic@example.invalid> 1700000000 +0000\ngpgsig -----BEGIN PGP SIGNATURE-----\n synthetic-not-a-signature\n -----END PGP SIGNATURE-----\n\nSynthetic signature test\n")
            signed = git("hash-object", "-t", "commit", "-w", "--stdin", input=raw.encode()).decode().strip()
            git("update-ref", "HEAD", signed)
            git("config", "log.showSignature", "true")
            git("config", "gpg.program", str(helper))
            self.assertEqual(privacy_scan.inspect_git(repo, base), set())
            self.assertFalse(marker.exists())


if __name__ == "__main__":
    unittest.main()
