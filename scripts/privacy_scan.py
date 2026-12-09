#!/usr/bin/env python3
"""Offline privacy-pattern checks; no publication or authorization capability."""

import html
import json
import os
from pathlib import Path, PurePosixPath
import re
import stat
import subprocess
from urllib.parse import unquote

from security_scan import SafeArgumentParser
from svg_inspection import inspect_svg, looks_like_svg


MAX_BYTES = 10 * 1024 * 1024
MAX_TOTAL_BYTES = 100 * 1024 * 1024
HOME_PATH = re.compile(r'''(?:/(?:Users|home|Volumes|mnt)/[^\s/\\<>"`]+|[A-Za-z]:\\Users\\[^\s/\\<>"`]+)''')
EMAIL = re.compile(r'''(?<![\w.!#$%&'*+/=?^_`{|}~-])(?:[\w.!#$%&'*+/=?^_`{|}~-]+|"(?:[^"\\\r\n]|\\.)+")@([A-Za-z0-9.-]+\.[A-Za-z]{2,})(?![\w-])''')
PUBLIC_SERVICE_EMAILS = {"noreply@github.com"}
CREDENTIAL_URL = re.compile(r"[A-Za-z][A-Za-z0-9+.-]*://[^\s/:@<>]+:[^\s/@<>]+@")
PRIVATE_PATHS = {"local", "runtime", "sessions", "cache", "transcripts", "private"}
ARTIFACT_SUFFIXES = {".pdf", ".zip", ".tar", ".gz", ".bz2", ".xz", ".7z", ".rar", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".tiff", ".bmp", ".ico", ".svg", ".sqlite", ".db", ".xlsx", ".pptx", ".docx", ".woff", ".woff2"}


class InspectionError(Exception):
    pass


def inspect_text(data):
    if len(data) > MAX_BYTES or b"\0" in data:
        return {"UNINSPECTABLE_CONTENT"}
    if data.lstrip().startswith(b"%PDF-") or data.startswith(b"version https://git-lfs.github.com/spec/v1\n"):
        return {"UNINSPECTABLE_ARTIFACT"}
    try:
        text = data.decode("utf-8")
    except UnicodeError:
        return {"UNINSPECTABLE_CONTENT"}
    # Inspect literal, HTML/URL-escaped and common JSON-escaped representations.
    variants = {text}
    for _ in range(3):
        for value in tuple(variants):
            variants.add(html.unescape(unquote(value)))
            variants.add(value.replace("\\\\", "\\"))
            variants.add(value.replace("\\/", "/"))
            variants.add(re.sub(r"\\u([0-9a-fA-F]{4})", lambda m: chr(int(m[1], 16)), value))
    findings = set()
    for value in variants:
        # Compare the complete surrounding token even when the email regex skips
        # combining marks, symbols or other uncommon Unicode local-part bytes.
        for token in re.finditer(r'''[^\s<>()\[\]:;,"]+''', value):
            address = token[0].lower()
            if address not in PUBLIC_SERVICE_EMAILS and any(service in address for service in PUBLIC_SERVICE_EMAILS):
                findings.add("UNAPPROVED_EMAIL")
        if HOME_PATH.search(value):
            findings.add("PERSONAL_PATH")
        if CREDENTIAL_URL.search(value):
            findings.add("CREDENTIAL_URL")
        for match in EMAIL.finditer(value):
            domain = match[1].lower()
            if match[0].lower() not in PUBLIC_SERVICE_EMAILS and domain != "users.noreply.github.com" and domain not in {"example.com", "example.net", "example.org"} and not domain.endswith(".invalid"):
                findings.add("UNAPPROVED_EMAIL")
    return findings


def inspect_name(name):
    parts = PurePosixPath(name).parts
    restricted = (
        len(parts) > 1 and parts[0] == ".agents" and parts[1] in PRIVATE_PATHS
        or parts[:2] == (".codex", "local")
        or name == ".claude/settings.local.json"
        or PurePosixPath(name).name in {".netrc", "id_rsa", "id_ed25519"}
        or PurePosixPath(name).suffix.lower() in {".pem", ".key", ".p12", ".pfx"}
        or (PurePosixPath(name).name.startswith(".env") and PurePosixPath(name).name != ".env.example")
    )
    findings = inspect_text(name.encode("utf-8"))
    if restricted:
        findings.add("RESTRICTED_RUNTIME_FILE")
    if PurePosixPath(name).suffix.lower() in ARTIFACT_SUFFIXES:
        findings.add("UNINSPECTABLE_ARTIFACT")
    return findings


def inspect_blob(data):
    svg_like = looks_like_svg(data)
    return inspect_text(data), svg_like, svg_like and inspect_svg(data)


def inspect_named_content(name, data, blob_inspection=None):
    """Inspect an exact file name and bytes; an SVG name alone is not clearance."""
    text_findings, svg_like, safe_svg = blob_inspection or inspect_blob(data)
    findings = inspect_name(name) | text_findings
    if PurePosixPath(name).suffix.lower() == ".svg":
        if safe_svg:
            findings.discard("UNINSPECTABLE_ARTIFACT")
    elif svg_like:
        findings.add("UNINSPECTABLE_ARTIFACT")
    return findings


def git(repo, *args):
    try:
        result = subprocess.run(
            ["git", "--no-pager", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.commitGraph=false", "-c", "log.showSignature=false", "-c", "protocol.allow=never", "-C", str(repo), *args],
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=30,
            env={"PATH": os.defpath, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull, "GIT_NO_LAZY_FETCH": "1", "GIT_ALLOW_PROTOCOL": "", "GIT_GRAFT_FILE": os.devnull},
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as error:
        raise InspectionError() from error
    if result.returncode:
        raise InspectionError()
    return result.stdout


def inspect_git(repo, base=None, staged=False):
    findings, seen, total = set(), {}, 0
    if staged:
        trees = [git(repo, "ls-files", "--stage", "-z")]
    else:
        if not base or not re.fullmatch(r"(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})", base) or set(base) == {"0"}:
            raise InspectionError()
        git(repo, "merge-base", "--is-ancestor", base, "HEAD")
        commits = git(repo, "rev-list", base + "..HEAD").decode("ascii").splitlines()
        if len(commits) > 1000:
            raise InspectionError()
        trees = []
        for commit in commits:
            findings |= inspect_text(git(repo, "show", "--no-show-signature", "-s", "--format=%an%n%ae%n%cn%n%ce%n%B", commit))
            trees.append(git(repo, "ls-tree", "-r", "-z", commit))
    for tree in trees:
        entries = tree.split(b"\0")
        if len(entries) > 10000:
            raise InspectionError()
        for entry in entries:
            if not entry:
                continue
            fields, raw_name = entry.split(b"\t", 1)
            mode, middle, last = fields.decode("ascii").split()
            oid = middle if staged else last
            if mode not in {"100644", "100755"} or staged and last != "0":
                findings.add("UNINSPECTABLE_GIT_ENTRY")
                continue
            if oid not in seen:
                size = int(git(repo, "cat-file", "-s", oid))
                total += size
                if size > MAX_BYTES or total > MAX_TOTAL_BYTES:
                    raise InspectionError()
                blob = git(repo, "cat-file", "blob", oid)
                seen[oid] = (blob, inspect_blob(blob))
            blob, inspection = seen[oid]
            findings |= inspect_named_content(raw_name.decode("utf-8"), blob, inspection)
    return findings


def read_payload(path):
    flags = os.O_RDONLY | os.O_NONBLOCK | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(path, flags)
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > MAX_BYTES:
            raise InspectionError()
        with os.fdopen(fd, "rb", closefd=False) as stream:
            return stream.read(MAX_BYTES + 1)
    finally:
        os.close(fd)


def main():
    parser = SafeArgumentParser(prog="privacy_scan.py", description=__doc__)
    parser.add_argument("--payload-file", type=Path)
    parser.add_argument("--repo", type=Path)
    parser.add_argument("--base")
    parser.add_argument("--staged", action="store_true")
    args = parser.parse_args()
    try:
        if args.payload_file is not None and args.repo is None and not args.staged and args.base is None:
            if args.payload_file.is_symlink():
                raise InspectionError()
            findings = inspect_named_content(args.payload_file.name, read_payload(args.payload_file))
        elif args.repo is not None and args.payload_file is None and (args.staged != bool(args.base)):
            findings = inspect_git(args.repo.resolve(), args.base, args.staged)
        else:
            parser.error("Choose a payload, staged index or outgoing commit range")
    except (OSError, RuntimeError, UnicodeError, ValueError, InspectionError):
        findings = {"INSPECTION_ERROR"}
    print(json.dumps({"result": "BLOCK" if findings else "PASS", "rules": sorted(findings)}))
    return 1 if findings else 0


if __name__ == "__main__":
    raise SystemExit(main())
