#!/usr/bin/env python3
"""Build-once release binary security validation (validation-only).

This script is intentionally stdlib-only. It implements the deterministic
preflight, build-manifest, archive/executable validation, binary-mode
govulncheck protocol validation, and validation evidence generation used by the
manual validation-only release workflow. It does not publish releases or create
tags.
"""

from __future__ import annotations

import argparse
import contextlib
import dataclasses
import datetime as dt
import functools
import hashlib
import html
import io
import json
import os
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile
import zlib
from collections import Counter
from pathlib import Path
from typing import Any, Callable, Iterable, Mapping, Sequence

SCHEMA_VERSION = 1
EXPECTED_REPOSITORY = "loxley/aerolatch"
EXPECTED_REPOSITORY_ID = 1431515352
WORKFLOW_PATH = ".github/workflows/release-publish.yml"
WORKFLOW_REF = f"{EXPECTED_REPOSITORY}/{WORKFLOW_PATH}@refs/heads/main"
CI_WORKFLOW_ID = 404639306
CI_WORKFLOW_PATH = ".github/workflows/ci.yml"
CI_WORKFLOW_NAME = "CI"
CODEQL_WORKFLOW_ID = 460671328
CODEQL_WORKFLOW_PATH = ".github/workflows/codeql.yml"
CODEQL_WORKFLOW_NAME = "CodeQL"
CODEQL_ANALYSIS_KEY = ".github/workflows/codeql.yml:analyze"
CODEQL_CATEGORY = "/language:go"
GORELEASER_VERSION = "v2.20.6"
GOVULNCHECK_VERSION = "v1.11.0"
GOVULNCHECK_PROTOCOL_VERSION = "v1.0.0"
CANONICAL_DATABASE = "https://vuln.go.dev"
DEFAULT_VALIDATION_OUTPUT_DIR_NAME = "release-validation"
BUILD_ARTIFACT_NAME = "release-build"
VALIDATION_ARTIFACT_NAME = "release-validation"
MAX_DB_AGE_SECONDS = 7 * 24 * 60 * 60
MAX_PUBLICATION_EVIDENCE_AGE_SECONDS = 24 * 60 * 60
MAX_OUTER_ZIP_BYTES = 64 * 1024 * 1024
MAX_OUTER_EXTRACTED_BYTES = 128 * 1024 * 1024
MAX_OUTER_ENTRIES = 32
MAX_ARCHIVE_BYTES = 32 * 1024 * 1024
MAX_ARCHIVE_EXTRACTED_BYTES = 64 * 1024 * 1024
MAX_ARCHIVE_MEMBERS = 32
MAX_EXECUTABLE_BYTES = 48 * 1024 * 1024
MAX_OTHER_MEMBER_BYTES = 8 * 1024 * 1024
MAX_TOTAL_EXTRACTED_RELEASE_BYTES = 256 * 1024 * 1024
MAX_EXPANSION_RATIO = 20
MAX_CHECKSUMS_BYTES = 4 * 1024
MAX_MANIFEST_BYTES = 1024 * 1024
MAX_SCANNER_STDOUT_BYTES = 16 * 1024 * 1024
MAX_SCANNER_STDERR_BYTES = 256 * 1024
SCANNER_TIMEOUT_SECONDS = 60.0
MAX_VALIDATION_OUTPUT_BYTES = 128 * 1024 * 1024
MAX_FIELD_CHARS = 240
MAX_DIAGNOSTIC_CHARS = 600
MAX_SCAN_FIELD_CHARS = 240
MAX_TRACE_FRAMES = 8
MAX_UNIQUE_OSV_IDS_IN_MANIFEST = 100
MAX_GO_VERSION_LINE_CHARS = 1024

TARGETS: tuple[tuple[str, str], ...] = (
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("darwin", "amd64"),
    ("darwin", "arm64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
)

EXPECTED_SOURCE_FILES = ("README.md", "aerolatch-nearby-tui.png", "aerolatch-tui.png")
CI_REQUIRED_SUCCESS_JOBS = frozenset(
    {
        "Go version policy",
        "Formatting, tests, coverage, and race",
        "Security and static analysis",
        "Test (ubuntu-latest, Go stable)",
        "Test (macos-latest, Go stable)",
        "Test (windows-latest, Go stable)",
        "Test (ubuntu-latest, Go minimum)",
        "Release packaging dry run",
        "CI passed",
    }
)
AUTHORIZATION_JOB_PREFIX = "Authorize Go policy change ("
EXPECTED_CODEQL_JOBS = frozenset({"Analyze Go"})

SEMVER_RE = re.compile(
    r"^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$"
)
SHA_RE = re.compile(r"^[0-9a-f]{40}$")
SHA256_RE = re.compile(r"^[0-9a-f]{64}$")
DIGEST_RE = re.compile(r"^sha256:([0-9a-f]{64})$")
GO_VERSION_RE = re.compile(r"^go[0-9]+\.[0-9]+(?:\.[0-9]+)?$")
TIMESTAMP_RE = re.compile(r"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?Z$")
OSV_ID_RE = re.compile(r"^GO-[0-9]{4}-[0-9]+$")
CHECKSUM_LINE_RE = re.compile(r"^([0-9a-f]{64})  ([A-Za-z0-9._-]+)$")
SAFE_ARCHIVE_MEMBER_RE = re.compile(r"^[A-Za-z0-9._/-]+$")
PRE_RELEASE_IDENT_RE = re.compile(r"^[0-9A-Za-z-]+$")
CONTROL_ESCAPE_MAP = {
    "\n": "\\n",
    "\r": "\\r",
    "\t": "\\t",
}
MARKDOWN_ENTITY_ESCAPES = {
    "\\": "&#92;",
    "*": "&#42;",
    "_": "&#95;",
    "[": "&#91;",
    "]": "&#93;",
    "(": "&#40;",
    ")": "&#41;",
    "!": "&#33;",
    "~": "&#126;",
    "|": "&#124;",
    "`": "&#96;",
}
GO_ENV_KEYS_TO_CLEAR = (
    "GOFLAGS",
    "GOENV",
    "GOWORK",
    "GO111MODULE",
    "GOOS",
    "GOARCH",
    "CGO_ENABLED",
    "GOTOOLCHAIN",
    "GOAMD64",
    "GOARM",
    "GOARM64",
    "GOMIPS",
    "GOMIPS64",
    "GOPPC64",
    "GORISCV64",
    "GOWASM",
    "GOEXPERIMENT",
    "GOFIPS140",
)


class ReleaseSecurityError(Exception):
    """Base fail-closed error with a stable validation failure code."""

    failure_code = "FAIL_VALIDATION"


class InputError(ReleaseSecurityError):
    failure_code = "FAIL_INPUT"


class EligibilityError(ReleaseSecurityError):
    failure_code = "FAIL_ELIGIBILITY"


class ArtifactError(ReleaseSecurityError):
    failure_code = "FAIL_ARTIFACT"


class ArchiveError(ReleaseSecurityError):
    failure_code = "FAIL_ARCHIVE"


class ProtocolError(ReleaseSecurityError):
    failure_code = "FAIL_PROTOCOL"


class ScannerExecutionError(ReleaseSecurityError):
    failure_code = "FAIL_EXECUTION"


class DatabaseFailure(ReleaseSecurityError):
    failure_code = "FAIL_DATABASE"


class ApiError(ReleaseSecurityError):
    failure_code = "FAIL_ELIGIBILITY"


@dataclasses.dataclass(frozen=True)
class Target:
    goos: str
    goarch: str

    @property
    def label(self) -> str:
        return f"{self.goos}/{self.goarch}"

    @property
    def stem(self) -> str:
        return f"{self.goos}_{self.goarch}"

    @property
    def executable_name(self) -> str:
        return "aerolatch.exe" if self.goos == "windows" else "aerolatch"

    @property
    def archive_format(self) -> str:
        return "zip" if self.goos == "windows" else "tar.gz"


TARGET_OBJECTS: tuple[Target, ...] = tuple(Target(goos, goarch) for goos, goarch in TARGETS)


@functools.total_ordering
@dataclasses.dataclass(frozen=True)
class SemVer:
    raw: str
    major: int
    minor: int
    patch: int
    prerelease: tuple[str, ...] = ()

    @property
    def tag(self) -> str:
        return self.raw

    @property
    def version(self) -> str:
        return self.raw[1:]

    @property
    def is_prerelease(self) -> bool:
        return bool(self.prerelease)

    @property
    def title(self) -> str:
        return f"Aerolatch {self.raw}"

    @property
    def make_latest(self) -> bool:
        return not self.is_prerelease

    def _compare(self, other: "SemVer") -> int:
        for left, right in ((self.major, other.major), (self.minor, other.minor), (self.patch, other.patch)):
            if left < right:
                return -1
            if left > right:
                return 1
        if not self.prerelease and not other.prerelease:
            return 0
        if not self.prerelease:
            return 1
        if not other.prerelease:
            return -1
        for left, right in zip(self.prerelease, other.prerelease):
            left_numeric = left.isdigit()
            right_numeric = right.isdigit()
            if left_numeric and right_numeric:
                left_int, right_int = int(left), int(right)
                if left_int < right_int:
                    return -1
                if left_int > right_int:
                    return 1
            elif left_numeric != right_numeric:
                return -1 if left_numeric else 1
            else:
                if left < right:
                    return -1
                if left > right:
                    return 1
        if len(self.prerelease) < len(other.prerelease):
            return -1
        if len(self.prerelease) > len(other.prerelease):
            return 1
        return 0

    def __lt__(self, other: object) -> bool:
        if not isinstance(other, SemVer):
            return NotImplemented
        return self._compare(other) < 0

    def __eq__(self, other: object) -> bool:
        if not isinstance(other, SemVer):
            return NotImplemented
        return self._compare(other) == 0


def parse_semver(value: str) -> SemVer:
    if not isinstance(value, str) or not value:
        raise InputError("release version must be a non-empty string")
    match = SEMVER_RE.fullmatch(value)
    if not match:
        raise InputError(
            "release version must be canonical SemVer with v prefix, no build metadata, "
            "and numeric identifiers without leading zeros"
        )
    prerelease_text = match.group(4)
    prerelease: tuple[str, ...] = ()
    if prerelease_text:
        parts = prerelease_text.split(".")
        validated: list[str] = []
        for part in parts:
            if not PRE_RELEASE_IDENT_RE.fullmatch(part):
                raise InputError(f"invalid prerelease identifier {part!r}")
            if part.isdigit() and len(part) > 1 and part.startswith("0"):
                raise InputError(f"numeric prerelease identifier has a leading zero: {part!r}")
            validated.append(part)
        prerelease = tuple(validated)
    return SemVer(
        raw=value,
        major=int(match.group(1)),
        minor=int(match.group(2)),
        patch=int(match.group(3)),
        prerelease=prerelease,
    )


def utcnow() -> dt.datetime:
    return dt.datetime.now(dt.timezone.utc)


def format_timestamp(value: dt.datetime) -> str:
    if value.tzinfo is None:
        raise ValueError("timestamp must be timezone-aware")
    return value.astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_utc_timestamp(value: object, field_name: str, error_type: type[ReleaseSecurityError] = InputError) -> dt.datetime:
    if not isinstance(value, str) or not TIMESTAMP_RE.fullmatch(value):
        raise error_type(f"{field_name} must be an RFC3339 UTC timestamp ending in Z")
    try:
        parsed = dt.datetime.fromisoformat(value[:-1] + "+00:00")
    except ValueError as exc:
        raise error_type(f"invalid {field_name}: {exc}") from exc
    if parsed.tzinfo is None:
        raise error_type(f"invalid {field_name}")
    return parsed.astimezone(dt.timezone.utc)


def flatten_text(value: object, limit: int = MAX_FIELD_CHARS) -> str:
    text = str(value)
    pieces: list[str] = []
    for char in text:
        if char in CONTROL_ESCAPE_MAP:
            pieces.append(CONTROL_ESCAPE_MAP[char])
        elif ord(char) < 32 or ord(char) == 127:
            pieces.append(f"\\x{ord(char):02x}")
        else:
            pieces.append(char)
    result = "".join(pieces)
    if len(result) > limit:
        result = result[: max(0, limit - 15)] + "... [truncated]"
    return result


def safe_text(value: object, limit: int = 400) -> str:
    return flatten_text(value, limit)


def console_text(value: object, limit: int = MAX_FIELD_CHARS) -> str:
    return html.escape(flatten_text(value, limit), quote=False).replace("|", "&#124;")


def markdown_text(value: object, limit: int = MAX_FIELD_CHARS) -> str:
    escaped = html.escape(flatten_text(value, limit), quote=True)
    for character, entity in MARKDOWN_ENTITY_ESCAPES.items():
        escaped = escaped.replace(character, entity)
    return escaped


def md_code(value: object, limit: int = MAX_FIELD_CHARS) -> str:
    return f"<code>{markdown_text(value, limit)}</code>"


def md_plain(value: object, limit: int = MAX_FIELD_CHARS) -> str:
    return markdown_text(value, limit)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def digest_for_bytes(data: bytes) -> str:
    return "sha256:" + sha256_bytes(data)


def sha256_file(path: Path, max_bytes: int) -> tuple[int, str]:
    if path.is_symlink() or not path.is_file():
        raise ReleaseSecurityError(f"not a regular file: {safe_text(path.name)}")
    size = path.stat().st_size
    if size < 0 or size > max_bytes:
        raise ReleaseSecurityError(f"file exceeds size limit: {safe_text(path.name)}")
    digest = hashlib.sha256()
    total = 0
    with path.open("rb") as handle:
        while True:
            chunk = handle.read(65536)
            if not chunk:
                break
            total += len(chunk)
            if total > max_bytes:
                raise ReleaseSecurityError(f"file exceeds size limit: {safe_text(path.name)}")
            digest.update(chunk)
    return total, digest.hexdigest()


def read_bounded_bytes(path: Path, max_bytes: int) -> bytes:
    if path.is_symlink() or not path.is_file():
        raise ReleaseSecurityError(f"not a regular file: {safe_text(path.name)}")
    data = path.read_bytes()
    if len(data) > max_bytes:
        raise ReleaseSecurityError(f"file exceeds size limit: {safe_text(path.name)}")
    return data


def _duplicate_pairs(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    result: dict[str, Any] = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key: {key!r}")
        result[key] = value
    return result


def strict_json_loads(text: str, error_type: type[ReleaseSecurityError] = ReleaseSecurityError) -> Any:
    try:
        return json.loads(text, object_pairs_hook=_duplicate_pairs)
    except (ValueError, TypeError) as exc:
        raise error_type(f"invalid JSON: {safe_text(exc)}") from exc


def write_json(path: Path, data: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    payload = json.dumps(data, indent=2, sort_keys=True, ensure_ascii=False) + "\n"
    if len(payload.encode("utf-8")) > MAX_MANIFEST_BYTES:
        raise ReleaseSecurityError(f"JSON document exceeds manifest size limit: {safe_text(path.name)}")
    path.write_text(payload, encoding="utf-8")


def write_text_bounded(path: Path, text: str, max_bytes: int) -> None:
    data = text.encode("utf-8")
    if len(data) > max_bytes:
        raise ReleaseSecurityError(f"text document exceeds size limit: {safe_text(path.name)}")
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def append_github_output(values: Mapping[str, object], output_path: str | None = None) -> None:
    target = output_path or os.environ.get("GITHUB_OUTPUT", "")
    if not target:
        return
    lines: list[str] = []
    for key, value in values.items():
        if not re.fullmatch(r"[A-Za-z0-9_]+", key):
            raise ReleaseSecurityError(f"invalid GitHub output key: {safe_text(key)}")
        text = "true" if value is True else "false" if value is False else str(value)
        if "\n" in text or "\r" in text:
            raise ReleaseSecurityError(f"invalid newline in GitHub output {key}")
        lines.append(f"{key}={text}\n")
    with open(target, "a", encoding="utf-8") as handle:
        handle.writelines(lines)


# ---------------------------------------------------------------------------
# GitHub API client
# ---------------------------------------------------------------------------


class _StripAuthOnCrossHostRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        redirected = super().redirect_request(req, fp, code, msg, headers, newurl)
        if redirected is not None:
            old_host = urllib.parse.urlparse(req.full_url).netloc
            new_host = urllib.parse.urlparse(newurl).netloc
            if old_host != new_host:
                redirected.remove_header("Authorization")
        return redirected


class GitHubClient:
    """Minimal read-only GitHub REST client with strict response bounds."""

    def __init__(
        self,
        token: str | None = None,
        *,
        api_url: str = "https://api.github.com",
        timeout: float = 20.0,
        max_response_bytes: int = 4 * 1024 * 1024,
    ) -> None:
        self.token = token or ""
        self.api_url = api_url.rstrip("/")
        self.timeout = timeout
        self.max_response_bytes = max_response_bytes
        self._json_opener = urllib.request.build_opener()
        self._download_opener = urllib.request.build_opener(_StripAuthOnCrossHostRedirect())

    def _headers(self, *, auth: bool = True) -> dict[str, str]:
        headers = {
            "Accept": "application/vnd.github+json",
            "User-Agent": "aerolatch-release-security",
            "X-GitHub-Api-Version": "2022-11-28",
        }
        if auth and self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        return headers

    def get_json(
        self,
        path: str,
        params: Mapping[str, object] | None = None,
        *,
        allow_not_found: bool = False,
    ) -> Any:
        if not path.startswith("/"):
            raise ApiError("API path must start with /")
        url = self.api_url + path
        if params:
            encoded = urllib.parse.urlencode({key: str(value) for key, value in params.items()})
            url = f"{url}?{encoded}"
        request = urllib.request.Request(url, headers=self._headers(), method="GET")
        try:
            with self._json_opener.open(request, timeout=self.timeout) as response:
                chunks: list[bytes] = []
                total = 0
                while True:
                    chunk = response.read(65536)
                    if not chunk:
                        break
                    total += len(chunk)
                    if total > self.max_response_bytes:
                        raise ApiError(f"GitHub API response exceeded limit: {safe_text(path)}")
                    chunks.append(chunk)
                raw = b"".join(chunks)
        except urllib.error.HTTPError as exc:
            if exc.code == 404 and allow_not_found:
                try:
                    exc.read(1024)
                except Exception:
                    pass
                return None
            detail = ""
            try:
                body = exc.read(1024).decode("utf-8", errors="replace")
                detail = safe_text(body, MAX_DIAGNOSTIC_CHARS)
            except Exception:
                detail = ""
            raise ApiError(f"GitHub API {exc.code} for {safe_text(path)}: {detail}") from exc
        except (urllib.error.URLError, TimeoutError, OSError) as exc:
            raise ApiError(f"GitHub API request failed for {safe_text(path)}: {safe_text(exc)}") from exc
        try:
            text = raw.decode("utf-8")
            return json.loads(text)
        except (UnicodeDecodeError, ValueError) as exc:
            raise ApiError(f"invalid GitHub API JSON for {safe_text(path)}: {safe_text(exc)}") from exc

    def download_artifact(self, artifact_id: int, destination: Path, *, max_bytes: int) -> tuple[int, str]:
        if artifact_id <= 0:
            raise ArtifactError("artifact ID must be a positive integer")
        url = f"{self.api_url}/repos/{EXPECTED_REPOSITORY}/actions/artifacts/{artifact_id}/zip"
        request = urllib.request.Request(url, headers=self._headers(), method="GET")
        destination.parent.mkdir(parents=True, exist_ok=True)
        digest = hashlib.sha256()
        total = 0
        try:
            with self._download_opener.open(request, timeout=self.timeout) as response:
                with destination.open("wb") as handle:
                    while True:
                        chunk = response.read(65536)
                        if not chunk:
                            break
                        total += len(chunk)
                        if total > max_bytes:
                            raise ArtifactError("artifact download exceeded size limit")
                        digest.update(chunk)
                        handle.write(chunk)
        except urllib.error.HTTPError as exc:
            raise ApiError(f"artifact download HTTP {exc.code}") from exc
        except urllib.error.URLError as exc:
            raise ApiError(f"artifact download failed: {safe_text(exc)}") from exc
        except ArtifactError:
            with contextlib.suppress(OSError):
                destination.unlink()
            raise
        return total, digest.hexdigest()


# ---------------------------------------------------------------------------
# Eligibility and preflight
# ---------------------------------------------------------------------------


def _require_mapping(value: object, name: str, error_type: type[ReleaseSecurityError] = EligibilityError) -> dict[str, Any]:
    if not isinstance(value, dict) or not all(isinstance(key, str) for key in value):
        raise error_type(f"{name} must be an object")
    return value


def _require_list(value: object, name: str, error_type: type[ReleaseSecurityError] = EligibilityError) -> list[Any]:
    if not isinstance(value, list):
        raise error_type(f"{name} must be a list")
    return value


def _require_str(mapping: Mapping[str, Any], key: str, name: str, *, required: bool = True) -> str:
    value = mapping.get(key)
    if value is None and not required:
        return ""
    if not isinstance(value, str):
        raise EligibilityError(f"{name}.{key} must be a string")
    if required and not value:
        raise EligibilityError(f"{name}.{key} must not be empty")
    return value


def _require_int(mapping: Mapping[str, Any], key: str, name: str, *, minimum: int | None = None) -> int:
    value = mapping.get(key)
    if type(value) is not int:
        raise EligibilityError(f"{name}.{key} must be an integer")
    if minimum is not None and value < minimum:
        raise EligibilityError(f"{name}.{key} must be >= {minimum}")
    return value


def _require_sha(value: object, name: str, error_type: type[ReleaseSecurityError] = EligibilityError) -> str:
    if not isinstance(value, str) or not SHA_RE.fullmatch(value):
        raise error_type(f"{name} must be a lowercase 40-character SHA")
    return value


def verify_repository(client: Any) -> dict[str, Any]:
    repo = _require_mapping(client.get_json(f"/repos/{EXPECTED_REPOSITORY}"), "repository")
    if repo.get("full_name") != EXPECTED_REPOSITORY:
        raise EligibilityError("unexpected repository full_name")
    if repo.get("id") != EXPECTED_REPOSITORY_ID:
        raise EligibilityError("unexpected repository id")
    if repo.get("default_branch") != "main":
        raise EligibilityError("unexpected repository default branch")
    return {
        "full_name": EXPECTED_REPOSITORY,
        "id": EXPECTED_REPOSITORY_ID,
        "default_branch": "main",
    }


def verify_dispatch_context(env: Mapping[str, str], client: Any, version: str) -> tuple[SemVer, str, str, dict[str, Any]]:
    semver = parse_semver(version)
    required_env = {
        "GITHUB_EVENT_NAME": "workflow_dispatch",
        "GITHUB_REF": "refs/heads/main",
        "GITHUB_REPOSITORY": EXPECTED_REPOSITORY,
        "GITHUB_WORKFLOW_REF": WORKFLOW_REF,
        "GITHUB_RUN_ATTEMPT": "1",
    }
    for key, expected in required_env.items():
        actual = env.get(key)
        if actual != expected:
            raise EligibilityError(f"unexpected {key}: expected {expected!r}, got {safe_text(actual)!r}")
    run_id_text = env.get("GITHUB_RUN_ID", "")
    if not run_id_text.isdigit() or int(run_id_text) <= 0:
        raise EligibilityError("GITHUB_RUN_ID must be a positive integer")
    run_id = int(run_id_text)
    source_sha = _require_sha(env.get("GITHUB_SHA"), "GITHUB_SHA", EligibilityError)
    repo = verify_repository(client)
    run = _require_mapping(client.get_json(f"/repos/{EXPECTED_REPOSITORY}/actions/runs/{run_id}"), "workflow run")
    if run.get("id") != run_id:
        raise EligibilityError("workflow run id mismatch")
    if run.get("path") != WORKFLOW_PATH:
        raise EligibilityError("workflow path mismatch")
    if run.get("event") != "workflow_dispatch":
        raise EligibilityError("workflow event mismatch")
    if run.get("head_branch") != "main":
        raise EligibilityError("workflow branch mismatch")
    if run.get("head_sha") != source_sha:
        raise EligibilityError("workflow head SHA mismatch")
    if run.get("run_attempt") != 1:
        raise EligibilityError("workflow run_attempt must be 1")
    head_repository = _require_mapping(run.get("head_repository"), "workflow run head_repository")
    if head_repository.get("full_name") != EXPECTED_REPOSITORY:
        raise EligibilityError("workflow run head repository mismatch")

    main_ref = _require_mapping(client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/ref/heads/main"), "main ref")
    if main_ref.get("ref") != "refs/heads/main":
        raise EligibilityError("unexpected main ref identity")
    main_object = _require_mapping(main_ref.get("object"), "main ref object")
    main_sha = _require_sha(main_object.get("sha"), "main ref sha", EligibilityError)
    if main_sha != source_sha:
        raise EligibilityError("current main advanced; source commit is stale")
    commit = _require_mapping(
        client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/commits/{source_sha}"), "source commit"
    )
    tree = _require_mapping(commit.get("tree"), "source commit tree")
    tree_sha = _require_sha(tree.get("sha"), "source tree sha", EligibilityError)
    workflow = {
        "run_id": run_id,
        "run_attempt": 1,
        "workflow_path": WORKFLOW_PATH,
    }
    return semver, source_sha, tree_sha, {"repository": repo, "workflow": workflow}


def fetch_all_releases(client: Any) -> list[dict[str, Any]]:
    releases: list[dict[str, Any]] = []
    for page in range(1, 21):
        data = client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases", {"per_page": 100, "page": page})
        items = _require_list(data, "releases")
        for item in items:
            releases.append(_require_mapping(item, "release"))
        if len(items) < 100:
            return releases
    raise EligibilityError("too many release pages")


def verify_version_eligibility(client: Any, semver: SemVer) -> dict[str, Any]:
    published: list[SemVer] = []
    for release in fetch_all_releases(client):
        tag_name = release.get("tag_name")
        if not isinstance(tag_name, str) or not tag_name:
            raise EligibilityError("release has invalid tag_name")
        if tag_name == semver.tag:
            raise EligibilityError(f"release tag conflicts with requested version: {safe_text(tag_name)}")
        if release.get("draft") is False:
            try:
                release_version = parse_semver(tag_name)
            except InputError as exc:
                raise EligibilityError(f"published release has invalid SemVer tag {safe_text(tag_name)}") from exc
            published.append(release_version)
            if not semver > release_version:
                raise EligibilityError(
                    f"release version {semver.tag} does not have forward SemVer precedence over published {release_version.tag}"
                )
    ref_path = f"/repos/{EXPECTED_REPOSITORY}/git/ref/tags/{urllib.parse.quote(semver.tag, safe='')}"
    existing_ref = client.get_json(ref_path, allow_not_found=True)
    if existing_ref is not None:
        raise EligibilityError(f"tag already exists: {safe_text(semver.tag)}")
    maximum = max(published).tag if published else None
    return {
        "published_release_count": len(published),
        "max_published_release": maximum,
        "candidate_has_forward_precedence": True,
    }


def fetch_all_jobs(client: Any, run_id: int) -> list[dict[str, Any]]:
    jobs: list[dict[str, Any]] = []
    total_count: int | None = None
    for page in range(1, 21):
        data = _require_mapping(
            client.get_json(
                f"/repos/{EXPECTED_REPOSITORY}/actions/runs/{run_id}/jobs",
                {"per_page": 100, "page": page},
            ),
            "jobs response",
        )
        page_jobs = _require_list(data.get("jobs"), "jobs")
        if total_count is None:
            total_count = data.get("total_count")
            if type(total_count) is not int or total_count < 0:
                raise EligibilityError("jobs response total_count must be an integer")
        for item in page_jobs:
            jobs.append(_require_mapping(item, "job"))
        if len(jobs) >= total_count:
            break
        if not page_jobs:
            raise EligibilityError("jobs response ended before total_count")
    if len(jobs) != total_count:
        raise EligibilityError("jobs response count mismatch")
    return jobs


def _verify_workflow_run(
    run: Any,
    *,
    workflow_id: int,
    workflow_path: str,
    workflow_name: str,
    source_sha: str,
) -> dict[str, Any]:
    run = _require_mapping(run, f"{workflow_name} workflow run")
    if run.get("workflow_id") != workflow_id:
        raise EligibilityError(f"{workflow_name} workflow id mismatch")
    if run.get("path") != workflow_path:
        raise EligibilityError(f"{workflow_name} workflow path mismatch")
    if run.get("name") != workflow_name:
        raise EligibilityError(f"{workflow_name} workflow name mismatch")
    if run.get("event") != "push":
        raise EligibilityError(f"{workflow_name} workflow event must be push")
    if run.get("head_branch") != "main":
        raise EligibilityError(f"{workflow_name} workflow branch must be main")
    if run.get("head_sha") != source_sha:
        raise EligibilityError(f"{workflow_name} workflow head SHA mismatch")
    if run.get("status") != "completed":
        raise EligibilityError(f"{workflow_name} workflow is not completed")
    if run.get("conclusion") != "success":
        raise EligibilityError(f"{workflow_name} workflow conclusion is not success")
    run_id = _require_int(run, "id", f"{workflow_name} run", minimum=1)
    run_attempt = _require_int(run, "run_attempt", f"{workflow_name} run", minimum=1)
    head_repository = _require_mapping(run.get("head_repository"), f"{workflow_name} head_repository")
    if head_repository.get("full_name") != EXPECTED_REPOSITORY:
        raise EligibilityError(f"{workflow_name} head repository mismatch")
    created_at = parse_utc_timestamp(run.get("created_at"), f"{workflow_name}.created_at", EligibilityError)
    updated_at = parse_utc_timestamp(run.get("updated_at"), f"{workflow_name}.updated_at", EligibilityError)
    return {
        "id": run_id,
        "workflow_id": workflow_id,
        "path": workflow_path,
        "name": workflow_name,
        "event": "push",
        "head_branch": "main",
        "head_sha": source_sha,
        "status": "completed",
        "conclusion": "success",
        "run_attempt": run_attempt,
        "created_at": format_timestamp(created_at),
        "updated_at": format_timestamp(updated_at),
        "_created_dt": created_at,
        "_updated_dt": updated_at,
    }


def fetch_exact_push_run(
    client: Any,
    *,
    workflow_id: int,
    workflow_path: str,
    workflow_name: str,
    source_sha: str,
) -> dict[str, Any]:
    data = _require_mapping(
        client.get_json(
            f"/repos/{EXPECTED_REPOSITORY}/actions/workflows/{workflow_id}/runs",
            {
                "event": "push",
                "branch": "main",
                "head_sha": source_sha,
                "per_page": 100,
            },
        ),
        f"{workflow_name} runs response",
    )
    runs = _require_list(data.get("workflow_runs"), f"{workflow_name} workflow_runs")
    if len(runs) != 1:
        raise EligibilityError(
            f"{workflow_name} requires exactly one applicable push run for source commit; found {len(runs)}"
        )
    return _verify_workflow_run(
        runs[0],
        workflow_id=workflow_id,
        workflow_path=workflow_path,
        workflow_name=workflow_name,
        source_sha=source_sha,
    )


def fetch_ci_evidence(client: Any, source_sha: str) -> dict[str, Any]:
    run = fetch_exact_push_run(
        client,
        workflow_id=CI_WORKFLOW_ID,
        workflow_path=CI_WORKFLOW_PATH,
        workflow_name=CI_WORKFLOW_NAME,
        source_sha=source_sha,
    )
    jobs = fetch_all_jobs(client, run["id"])
    if len(jobs) != 10:
        raise EligibilityError(f"CI must have exactly 10 jobs; found {len(jobs)}")
    expected_success: set[str] = set()
    skipped_auth = 0
    normalized_jobs: list[dict[str, Any]] = []
    for job in jobs:
        name = job.get("name")
        if not isinstance(name, str) or not name:
            raise EligibilityError("CI job name missing")
        if job.get("run_id") != run["id"]:
            raise EligibilityError(f"CI job {safe_text(name)} run_id mismatch")
        if job.get("run_attempt") != run["run_attempt"]:
            raise EligibilityError(f"CI job {safe_text(name)} run_attempt mismatch")
        if job.get("head_sha") != source_sha:
            raise EligibilityError(f"CI job {safe_text(name)} head SHA mismatch")
        if job.get("status") != "completed":
            raise EligibilityError(f"CI job {safe_text(name)} is not completed")
        conclusion = job.get("conclusion")
        if name in CI_REQUIRED_SUCCESS_JOBS:
            if conclusion != "success":
                raise EligibilityError(f"mandatory CI job did not succeed: {safe_text(name)}")
            if name in expected_success:
                raise EligibilityError(f"duplicate mandatory CI job: {safe_text(name)}")
            expected_success.add(name)
        elif name.startswith(AUTHORIZATION_JOB_PREFIX):
            if conclusion != "skipped":
                raise EligibilityError("authorization job must be skipped for production push evidence")
            skipped_auth += 1
        else:
            raise EligibilityError(f"unexpected CI job: {safe_text(name)}")
        normalized_jobs.append(
            {
                "id": _require_int(job, "id", "job", minimum=1),
                "name": safe_text(name),
                "status": "completed",
                "conclusion": conclusion,
                "run_id": run["id"],
                "run_attempt": run["run_attempt"],
                "head_sha": source_sha,
            }
        )
    if expected_success != set(CI_REQUIRED_SUCCESS_JOBS) or skipped_auth != 1:
        raise EligibilityError("CI job inventory does not match required production push job set")
    normalized_jobs.sort(key=lambda item: (item["name"], item["id"]))
    public_run = {key: value for key, value in run.items() if not key.startswith("_")}
    public_run["jobs"] = normalized_jobs
    return public_run


def fetch_codeql_evidence(client: Any, source_sha: str) -> dict[str, Any]:
    run = fetch_exact_push_run(
        client,
        workflow_id=CODEQL_WORKFLOW_ID,
        workflow_path=CODEQL_WORKFLOW_PATH,
        workflow_name=CODEQL_WORKFLOW_NAME,
        source_sha=source_sha,
    )
    run_created = run["_created_dt"]
    run_updated = run["_updated_dt"]
    jobs = fetch_all_jobs(client, run["id"])
    if len(jobs) != 1:
        raise EligibilityError(f"CodeQL workflow must have exactly one job; found {len(jobs)}")
    normalized_jobs: list[dict[str, Any]] = []
    for job in jobs:
        name = job.get("name")
        if name not in EXPECTED_CODEQL_JOBS:
            raise EligibilityError(f"unexpected CodeQL job: {safe_text(name)}")
        if job.get("run_id") != run["id"]:
            raise EligibilityError("Analyze Go job run_id mismatch")
        if job.get("run_attempt") != run["run_attempt"]:
            raise EligibilityError("Analyze Go job run_attempt mismatch")
        if job.get("head_sha") != source_sha:
            raise EligibilityError("Analyze Go job head SHA mismatch")
        if job.get("status") != "completed" or job.get("conclusion") != "success":
            raise EligibilityError("Analyze Go job must be completed successfully")
        normalized_jobs.append(
            {
                "id": _require_int(job, "id", "job", minimum=1),
                "name": "Analyze Go",
                "status": "completed",
                "conclusion": "success",
                "run_id": run["id"],
                "run_attempt": run["run_attempt"],
                "head_sha": source_sha,
            }
        )

    analyses: list[dict[str, Any]] = []
    for page in range(1, 21):
        data = client.get_json(
            f"/repos/{EXPECTED_REPOSITORY}/code-scanning/analyses",
            {"ref": "refs/heads/main", "per_page": 100, "page": page},
        )
        items = _require_list(data, "code-scanning analyses")
        for item in items:
            analyses.append(_require_mapping(item, "code-scanning analysis"))
        if len(items) < 100:
            break
    else:
        raise EligibilityError("too many CodeQL analysis pages")

    matching: list[dict[str, Any]] = []
    for analysis in analyses:
        if analysis.get("commit_sha") != source_sha:
            continue
        if analysis.get("ref") != "refs/heads/main":
            continue
        if analysis.get("analysis_key") != CODEQL_ANALYSIS_KEY:
            continue
        if analysis.get("category") != CODEQL_CATEGORY:
            continue
        tool = analysis.get("tool")
        if not isinstance(tool, dict) or tool.get("name") != "CodeQL":
            continue
        matching.append(analysis)
    if len(matching) != 1:
        raise EligibilityError(f"expected exactly one exact CodeQL analysis for source commit; found {len(matching)}")
    analysis = matching[0]
    results_count = analysis.get("results_count")
    if type(results_count) is not int or results_count != 0:
        raise EligibilityError("CodeQL analysis must report zero results")
    rules_count = analysis.get("rules_count")
    if type(rules_count) is not int or rules_count <= 0:
        raise EligibilityError("CodeQL analysis rules_count must be positive")
    error = analysis.get("error")
    if error not in ("", None):
        raise EligibilityError(f"CodeQL analysis reported an error: {safe_text(error)}")
    created_at = parse_utc_timestamp(analysis.get("created_at"), "CodeQL analysis created_at", EligibilityError)
    if created_at < run_created or created_at > run_updated:
        raise EligibilityError("CodeQL analysis timestamp is outside the matching workflow run window")
    for counter_name in ("warning_count", "error_count", "notice_count"):
        value = analysis.get(counter_name)
        if value is not None and type(value) is not int:
            raise EligibilityError(f"CodeQL analysis {counter_name} has invalid type")
    tool = _require_mapping(analysis.get("tool"), "CodeQL analysis tool")
    public_analysis = {
        "id": _require_int(analysis, "id", "analysis", minimum=1),
        "ref": "refs/heads/main",
        "commit_sha": source_sha,
        "created_at": format_timestamp(created_at),
        "analysis_key": CODEQL_ANALYSIS_KEY,
        "category": CODEQL_CATEGORY,
        "tool": {
            "name": "CodeQL",
            "version": safe_text(tool.get("version", ""), 120),
        },
        "rules_count": rules_count,
        "results_count": 0,
        "error": "",
        "warning_count": analysis.get("warning_count"),
        "error_count": analysis.get("error_count"),
        "notice_count": analysis.get("notice_count"),
    }
    public_run = {key: value for key, value in run.items() if not key.startswith("_")}
    public_run["jobs"] = normalized_jobs
    return {
        "run": public_run,
        "analysis": public_analysis,
        "analysis_availability_note": "null CodeQL warning/error/notice counters are unavailable metadata, not numeric zero",
    }


def verify_eligibility(client: Any, source_sha: str) -> dict[str, Any]:
    return {
        "ci": fetch_ci_evidence(client, source_sha),
        "codeql": fetch_codeql_evidence(client, source_sha),
    }


# ---------------------------------------------------------------------------
# Git source helpers
# ---------------------------------------------------------------------------


def run_git(root: Path, args: Sequence[str], *, timeout: float = 30.0) -> bytes:
    completed = subprocess.run(
        ["git", "-C", str(root), *args],
        capture_output=True,
        timeout=timeout,
        check=False,
    )
    if completed.returncode != 0:
        stderr = completed.stderr.decode("utf-8", errors="replace")
        raise ReleaseSecurityError(f"git {' '.join(args[:2])} failed: {safe_text(stderr, MAX_DIAGNOSTIC_CHARS)}")
    return completed.stdout


def verify_git_checkout(root: Path, expected_commit: str, expected_tree: str) -> dict[str, Any]:
    if not root.is_dir():
        raise ReleaseSecurityError("source root does not exist")
    expected_commit = _require_sha(expected_commit, "expected source commit")
    expected_tree = _require_sha(expected_tree, "expected source tree")
    head = run_git(root, ["rev-parse", "HEAD"]).decode().strip()
    tree = run_git(root, ["rev-parse", "HEAD^{tree}"]).decode().strip()
    if head != expected_commit:
        raise EligibilityError("checked-out HEAD does not match exact source commit")
    if tree != expected_tree:
        raise EligibilityError("checked-out tree does not match exact source tree")
    status = run_git(root, ["status", "--porcelain=v1"]).decode("utf-8", errors="replace")
    if status.strip():
        raise EligibilityError("working tree is not clean")
    return {"commit_sha": head, "tree_sha": tree, "clean": True}


def source_asset_hashes(root: Path, commit: str, tree: str) -> list[dict[str, Any]]:
    commit = _require_sha(commit, "source commit")
    tree = _require_sha(tree, "source tree")
    actual_tree = run_git(root, ["rev-parse", f"{commit}^{{tree}}"]).decode().strip()
    if actual_tree != tree:
        raise ArchiveError("source commit tree does not match expected tree")
    raw = run_git(
        root,
        ["ls-tree", "-r", "-z", "--full-tree", commit, "--", *EXPECTED_SOURCE_FILES, "docs"],
    )
    entries: dict[str, dict[str, Any]] = {}
    for record in raw.split(b"\0"):
        if not record:
            continue
        try:
            metadata, path_bytes = record.split(b"\t", 1)
            mode_b, type_b, sha_b = metadata.split(b" ", 2)
        except ValueError as exc:
            raise ArchiveError("malformed git tree entry while deriving source assets") from exc
        path = path_bytes.decode("utf-8", errors="strict")
        mode = mode_b.decode("ascii")
        obj_type = type_b.decode("ascii")
        blob_sha = sha_b.decode("ascii")
        if path in EXPECTED_SOURCE_FILES or (path.startswith("docs/") and path.count("/") == 1 and path.endswith(".md")):
            if mode != "100644" or obj_type != "blob" or not SHA_RE.fullmatch(blob_sha):
                raise ArchiveError(f"unexpected source asset mode or type: {safe_text(path)}")
            if len(path) > 200:
                raise ArchiveError("source asset path is too long")
            if path in entries:
                raise ArchiveError(f"duplicate source asset: {safe_text(path)}")
            blob = subprocess.run(
                ["git", "-C", str(root), "cat-file", "blob", blob_sha],
                capture_output=True,
                timeout=30,
                check=False,
            )
            if blob.returncode != 0:
                raise ArchiveError(f"cannot read source asset: {safe_text(path)}")
            data = blob.stdout
            if len(data) > MAX_OTHER_MEMBER_BYTES:
                raise ArchiveError(f"source asset exceeds member limit: {safe_text(path)}")
            entries[path] = {"path": path, "size": len(data), "sha256": sha256_bytes(data)}
    for required in EXPECTED_SOURCE_FILES:
        if required not in entries:
            raise ArchiveError(f"missing expected source asset: {required}")
    if not any(path.startswith("docs/") for path in entries):
        raise ArchiveError("no docs/*.md source assets found")
    return [entries[path] for path in sorted(entries)]


# ---------------------------------------------------------------------------
# Archive validation and safe extraction
# ---------------------------------------------------------------------------


def archive_names(semver: SemVer) -> dict[str, str]:
    names: dict[str, str] = {}
    for target in TARGET_OBJECTS:
        extension = "zip" if target.goos == "windows" else "tar.gz"
        names[target.stem] = f"aerolatch_{semver.version}_{target.goos}_{target.goarch}.{extension}"
    return names


def _validate_relative_name(name: str, kind: str) -> str:
    if not isinstance(name, str) or not name:
        raise ArchiveError(f"empty {kind} member name")
    if len(name) > 200:
        raise ArchiveError(f"{kind} member name exceeds length limit")
    if not SAFE_ARCHIVE_MEMBER_RE.fullmatch(name):
        raise ArchiveError(f"unsafe {kind} member name: {safe_text(name)}")
    if name.startswith("/") or "\\" in name or ":" in name or "\x00" in name:
        raise ArchiveError(f"unsafe {kind} member path: {safe_text(name)}")
    parts = name.split("/")
    if any(part in ("", ".", "..") for part in parts):
        raise ArchiveError(f"unsafe {kind} member path: {safe_text(name)}")
    if re.match(r"^[A-Za-z]:", name):
        raise ArchiveError(f"unsafe drive path in {kind}: {safe_text(name)}")
    return name


def _new_file_exclusive(path: Path) -> Any:
    path.parent.mkdir(parents=True, exist_ok=True)
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL
    if hasattr(os, "O_NOFOLLOW"):
        flags |= os.O_NOFOLLOW
    fd = os.open(path, flags, 0o600)
    return os.fdopen(fd, "wb")


def _parse_octal_field(raw: bytes, field: str) -> int:
    if not raw:
        raise ArchiveError(f"missing tar {field} field")
    if raw[0] & 0x80:
        raise ArchiveError(f"unsupported base-256 tar {field} field")
    text = raw.split(b"\0", 1)[0].strip(b" ")
    if not text:
        return 0
    if not re.fullmatch(rb"[0-7]+", text):
        raise ArchiveError(f"invalid tar {field} field")
    return int(text, 8)


def _verify_tar_header(header: bytes) -> dict[str, Any]:
    if len(header) != 512:
        raise ArchiveError("truncated tar header")
    stored_checksum = _parse_octal_field(header[148:156], "checksum")
    calculated = sum(header[:148]) + (8 * 32) + sum(header[156:])
    if stored_checksum != calculated:
        raise ArchiveError("tar header checksum mismatch")
    name_raw = header[0:100].split(b"\0", 1)[0]
    prefix_raw = header[345:500].split(b"\0", 1)[0]
    try:
        name = name_raw.decode("ascii")
        prefix = prefix_raw.decode("ascii")
    except UnicodeDecodeError as exc:
        raise ArchiveError("non-ASCII tar member name") from exc
    if prefix:
        raise ArchiveError("unexpected tar prefix/PAX-style extension metadata")
    if header[257:263] != b"ustar\0" or header[263:265] != b"00":
        raise ArchiveError("unexpected tar header magic/version")
    typeflag = header[156:157]
    if typeflag not in (b"0", b"\0"):
        raise ArchiveError(f"unsupported tar member type: {safe_text(typeflag)}")
    if typeflag == b"\0":
        # Old tar regular-file typeflag is not emitted by the pinned GoReleaser;
        # reject to keep the observed contract strict.
        raise ArchiveError("unexpected old tar typeflag")
    if header[157:257].strip(b"\0"):
        raise ArchiveError("unexpected tar link target metadata")
    mode = _parse_octal_field(header[100:108], "mode")
    size = _parse_octal_field(header[124:136], "size")
    if size < 0:
        raise ArchiveError("negative tar member size")
    name = _validate_relative_name(name, "tar")
    return {"name": name, "mode": mode, "size": size}


def validate_and_extract_targz(
    archive_path: Path,
    dest_dir: Path,
    expected_specs: Mapping[str, Mapping[str, Any]],
    *,
    max_compressed_bytes: int = MAX_ARCHIVE_BYTES,
    max_extracted_bytes: int = MAX_ARCHIVE_EXTRACTED_BYTES,
    max_members: int = MAX_ARCHIVE_MEMBERS,
    max_ratio: int = MAX_EXPANSION_RATIO,
    verify_sha256: str | None = None,
) -> dict[str, dict[str, Any]]:
    if archive_path.is_symlink() or not archive_path.is_file():
        raise ArchiveError("release archive is not a regular file")
    if archive_path.stat().st_size > max_compressed_bytes:
        raise ArchiveError("release archive exceeds compressed size limit")
    raw_compressed = archive_path.read_bytes()
    if len(raw_compressed) > max_compressed_bytes:
        raise ArchiveError("release archive exceeds compressed size limit")
    compressed_sha = sha256_bytes(raw_compressed)
    if verify_sha256 is not None and compressed_sha != verify_sha256:
        raise ArchiveError("release archive SHA-256 mismatch")
    decompressor = zlib.decompressobj(16 + zlib.MAX_WBITS)
    tar_path = dest_dir / "_member_stream.tar"
    total_tar = 0
    try:
        with _new_file_exclusive(tar_path) as out:
            remaining = raw_compressed
            while remaining:
                limit = max_extracted_bytes - total_tar + 1
                piece = decompressor.decompress(remaining, limit)
                if piece:
                    total_tar += len(piece)
                    if total_tar > max_extracted_bytes:
                        raise ArchiveError("release archive exceeds extracted tar size limit")
                    out.write(piece)
                remaining = decompressor.unconsumed_tail
            if not decompressor.eof:
                raise ArchiveError("truncated gzip stream")
            if decompressor.unused_data:
                raise ArchiveError("trailing data after gzip stream")
            trailing = decompressor.flush()
            if trailing:
                total_tar += len(trailing)
                if total_tar > max_extracted_bytes:
                    raise ArchiveError("release archive exceeds extracted tar size limit")
                out.write(trailing)
    except ArchiveError:
        with contextlib.suppress(OSError):
            tar_path.unlink()
        raise
    except (zlib.error, OSError) as exc:
        with contextlib.suppress(OSError):
            tar_path.unlink()
        raise ArchiveError(f"invalid gzip stream: {safe_text(exc)}") from exc
    if total_tar <= 0 or len(raw_compressed) <= 0:
        raise ArchiveError("empty gzip archive")
    if total_tar > len(raw_compressed) * max_ratio:
        raise ArchiveError("release archive exceeds expansion ratio limit")

    extracted: dict[str, dict[str, Any]] = {}
    total_content = 0
    member_count = 0
    try:
        with tar_path.open("rb") as handle:
            while True:
                header = handle.read(512)
                if len(header) != 512:
                    raise ArchiveError("truncated tar archive")
                if header == b"\0" * 512:
                    second = handle.read(512)
                    if second != b"\0" * 512:
                        raise ArchiveError("truncated tar end-of-archive marker")
                    if handle.read(1):
                        raise ArchiveError("trailing data after tar end-of-archive marker")
                    break
                member = _verify_tar_header(header)
                member_count += 1
                if member_count > max_members:
                    raise ArchiveError("archive member count limit exceeded")
                name = member["name"]
                if name not in expected_specs:
                    raise ArchiveError(f"unexpected archive member: {safe_text(name)}")
                if name in extracted:
                    raise ArchiveError(f"duplicate archive member: {safe_text(name)}")
                spec = expected_specs[name]
                expected_mode = int(spec["mode"])
                if member["mode"] != expected_mode:
                    raise ArchiveError(f"unexpected archive member mode for {safe_text(name)}")
                size = member["size"]
                if size > int(spec["max_size"]):
                    raise ArchiveError(f"archive member exceeds size limit: {safe_text(name)}")
                total_content += size
                if total_content > max_extracted_bytes:
                    raise ArchiveError("archive extracted content exceeds size limit")
                destination = dest_dir / "files" / name
                digest = hashlib.sha256()
                written = 0
                with _new_file_exclusive(destination) as out:
                    remaining = size
                    while remaining > 0:
                        chunk = handle.read(min(65536, remaining))
                        if not chunk:
                            raise ArchiveError(f"truncated archive member: {safe_text(name)}")
                        remaining -= len(chunk)
                        written += len(chunk)
                        digest.update(chunk)
                        out.write(chunk)
                padding = (-size) % 512
                if padding:
                    pad = handle.read(padding)
                    if len(pad) != padding or pad.strip(b"\0"):
                        raise ArchiveError("invalid tar padding")
                extracted[name] = {
                    "path": name,
                    "size": written,
                    "sha256": digest.hexdigest(),
                    "mode": f"{member['mode']:04o}",
                }
    finally:
        with contextlib.suppress(OSError):
            tar_path.unlink()
    if set(extracted) != set(expected_specs):
        missing = sorted(set(expected_specs) - set(extracted))
        raise ArchiveError(f"missing archive members: {', '.join(safe_text(item) for item in missing)}")
    return {
        "archive_size": len(raw_compressed),
        "archive_sha256": compressed_sha,
        "compressed_bytes": len(raw_compressed),
        "extracted_tar_bytes": total_tar,
        "members": [extracted[name] for name in sorted(extracted)],
        "total_content_bytes": total_content,
        "expansion_ratio": round(total_tar / max(1, len(raw_compressed)), 3),
    }


def _validate_zip_extra(extra: bytes, name: str) -> None:
    """Allow only the single observed Go archive/zip UT mtime field.

    GoReleaser / Go archive/zip emits a 9-byte extended-timestamp field
    (0x5455, length 5, flags 0x01, four-byte UTC mtime) for source files and
    binaries. Any other extra field, malformed TLV, duplicate id or extra
    trailing byte is rejected. Empty extras remain valid for tooling that
    omits timestamps (for example GitHub artifact packaging).
    """
    if not extra:
        return
    if len(extra) != 9 or extra[:5] != b"UT\x05\x00\x01":
        raise ArchiveError(f"unexpected ZIP metadata/extra field for {safe_text(name)}")
    mtime = int.from_bytes(extra[5:9], "little")
    if mtime == 0:
        raise ArchiveError(f"invalid ZIP extended timestamp for {safe_text(name)}")


def _inspect_zip(
    raw: bytes,
    *,
    max_bytes: int,
    max_extracted: int,
    max_entries: int,
    max_ratio: int,
    expected_specs: Mapping[str, Mapping[str, Any]],
    allow_low_dos_attr: bool,
) -> tuple[zipfile.ZipFile, list[zipfile.ZipInfo], int]:
    if len(raw) > max_bytes:
        raise ArchiveError("ZIP archive exceeds compressed size limit")
    if len(raw) < 22 or raw[-22:-18] != b"PK\x05\x06":
        raise ArchiveError("ZIP end-of-central-directory is missing or not at exact EOF")
    comment_length = int.from_bytes(raw[-2:], "little")
    if comment_length != 0:
        raise ArchiveError("ZIP archive comment/trailing data is not allowed")
    disk_number = int.from_bytes(raw[-18:-16], "little")
    cd_disk = int.from_bytes(raw[-16:-14], "little")
    entries_on_disk = int.from_bytes(raw[-14:-12], "little")
    entries_total = int.from_bytes(raw[-12:-10], "little")
    cd_size = int.from_bytes(raw[-10:-6], "little")
    cd_offset = int.from_bytes(raw[-6:-2], "little")
    if disk_number != 0 or cd_disk != 0 or entries_on_disk != entries_total:
        raise ArchiveError("multi-disk ZIP archives are not allowed")
    if entries_total > max_entries:
        raise ArchiveError("ZIP entry count limit exceeded")
    if entries_total == 0xFFFF or cd_size == 0xFFFFFFFF or cd_offset == 0xFFFFFFFF:
        raise ArchiveError("ZIP64 is not supported by the release archive contract")
    if cd_offset + cd_size != len(raw) - 22:
        raise ArchiveError("ZIP central directory bounds mismatch or trailing data")
    if any(raw.find(b"PK\x06\x06", cd_offset) != -1 for _ in (0,)):
        raise ArchiveError("ZIP64 records are not supported")
    try:
        zf = zipfile.ZipFile(io.BytesIO(raw))
    except (zipfile.BadZipFile, OSError, ValueError) as exc:
        raise ArchiveError(f"malformed ZIP archive: {safe_text(exc)}") from exc
    infos = zf.infolist()
    if len(infos) != entries_total:
        zf.close()
        raise ArchiveError("ZIP entry count mismatch")
    if len(infos) > max_entries:
        zf.close()
        raise ArchiveError("ZIP entry count limit exceeded")
    total_declared = 0
    total_compressed = 0
    ranges: list[tuple[int, int]] = []
    seen: set[str] = set()
    try:
        for info in infos:
            name = _validate_relative_name(info.filename, "ZIP")
            if info.is_dir() or info.filename.endswith("/"):
                raise ArchiveError(f"unexpected directory entry in ZIP: {safe_text(name)}")
            folded = name.casefold()
            if folded in seen:
                raise ArchiveError(f"duplicate/case-colliding ZIP member: {safe_text(name)}")
            seen.add(folded)
            if name not in expected_specs:
                raise ArchiveError(f"unexpected ZIP member: {safe_text(name)}")
            if info.flag_bits not in (0, 0x8):
                raise ArchiveError(f"unsupported ZIP flags for {safe_text(name)}")
            if info.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED):
                raise ArchiveError(f"unsupported ZIP compression method for {safe_text(name)}")
            if info.compress_type == zipfile.ZIP_STORED and info.compress_size != info.file_size:
                raise ArchiveError(f"ZIP stored member compressed/declared size mismatch for {safe_text(name)}")
            if info.create_system != 3:
                raise ArchiveError(f"unexpected ZIP creator OS for {safe_text(name)}")
            if info.internal_attr != 0:
                raise ArchiveError(f"unexpected ZIP metadata/internal attributes for {safe_text(name)}")
            _validate_zip_extra(info.extra, name)
            if info.comment:
                raise ArchiveError(f"unexpected ZIP member comment for {safe_text(name)}")
            mode = (info.external_attr >> 16) & 0xFFFF
            if stat.S_IFMT(mode) != stat.S_IFREG:
                raise ArchiveError(f"ZIP member is not a regular file: {safe_text(name)}")
            if (info.external_attr & 0xFFFF) != 0 and not allow_low_dos_attr:
                raise ArchiveError(f"unexpected ZIP DOS attributes for {safe_text(name)}")
            expected_mode = int(expected_specs[name]["mode"])
            if stat.S_IMODE(mode) != expected_mode:
                raise ArchiveError(f"unexpected ZIP member mode for {safe_text(name)}")
            if info.file_size > int(expected_specs[name]["max_size"]):
                raise ArchiveError(f"ZIP member exceeds size limit: {safe_text(name)}")
            total_declared += info.file_size
            total_compressed += info.compress_size
            if total_declared > max_extracted:
                raise ArchiveError("ZIP extracted content exceeds size limit")
            if info.compress_size > max_bytes:
                raise ArchiveError("ZIP member compressed size exceeds limit")
            if info.compress_size == 0 and info.file_size != 0:
                raise ArchiveError("ZIP member compressed size is invalid")
            if info.compress_type == zipfile.ZIP_DEFLATED and info.compress_size == 0 and info.file_size > 0:
                raise ArchiveError("ZIP deflated member has zero compressed size")
            if info.header_offset < 0 or info.header_offset + 30 > len(raw):
                raise ArchiveError(f"ZIP local header offset out of bounds: {safe_text(name)}")
            local = raw[info.header_offset : info.header_offset + 30]
            if local[:4] != b"PK\x03\x04":
                raise ArchiveError(f"missing ZIP local header for {safe_text(name)}")
            local_flags = int.from_bytes(local[6:8], "little")
            local_method = int.from_bytes(local[8:10], "little")
            local_crc = int.from_bytes(local[14:18], "little")
            local_csize = int.from_bytes(local[18:22], "little")
            local_usize = int.from_bytes(local[22:26], "little")
            local_name_len = int.from_bytes(local[26:28], "little")
            local_extra_len = int.from_bytes(local[28:30], "little")
            if local_flags != info.flag_bits or local_method != info.compress_type:
                raise ArchiveError(f"ZIP local/central header mismatch for {safe_text(name)}")
            if info.flag_bits & 0x8:
                if local_crc not in (0, info.CRC) or local_csize not in (0, info.compress_size) or local_usize not in (0, info.file_size):
                    raise ArchiveError(f"ZIP streaming local header metadata mismatch for {safe_text(name)}")
            elif (local_crc, local_csize, local_usize) != (info.CRC, info.compress_size, info.file_size):
                raise ArchiveError(f"ZIP local/central size or CRC mismatch for {safe_text(name)}")
            if info.header_offset + 30 + local_name_len + local_extra_len > len(raw):
                raise ArchiveError(f"ZIP local header extends past EOF for {safe_text(name)}")
            local_name = raw[info.header_offset + 30 : info.header_offset + 30 + local_name_len]
            if local_name != info.filename.encode("utf-8", errors="strict"):
                raise ArchiveError(f"ZIP local filename mismatch for {safe_text(name)}")
            local_extra = raw[
                info.header_offset + 30 + local_name_len
                : info.header_offset + 30 + local_name_len + local_extra_len
            ]
            _validate_zip_extra(local_extra, name)
            if local_extra != info.extra:
                raise ArchiveError(f"ZIP local/central extra mismatch for {safe_text(name)}")
            data_start = info.header_offset + 30 + local_name_len + local_extra_len
            data_end = data_start + info.compress_size
            if data_end > len(raw):
                raise ArchiveError(f"ZIP member data extends past EOF for {safe_text(name)}")
            entry_end = data_end
            if info.flag_bits & 0x8:
                expected_triplet = (info.CRC, info.compress_size, info.file_size)
                signed_descriptor = raw[data_end : data_end + 16]
                unsigned_descriptor = raw[data_end : data_end + 12]
                if (
                    len(signed_descriptor) == 16
                    and signed_descriptor[:4] == b"PK\x07\x08"
                    and tuple(int.from_bytes(signed_descriptor[offset : offset + 4], "little") for offset in (4, 8, 12))
                    == expected_triplet
                ):
                    entry_end = data_end + 16
                elif (
                    len(unsigned_descriptor) == 12
                    and tuple(int.from_bytes(unsigned_descriptor[offset : offset + 4], "little") for offset in (0, 4, 8))
                    == expected_triplet
                ):
                    entry_end = data_end + 12
                else:
                    raise ArchiveError(f"ZIP data descriptor mismatch for {safe_text(name)}")
            ranges.append((info.header_offset, entry_end))
        ranges.sort()
        expected_offset = 0
        for start, end in ranges:
            if start != expected_offset:
                raise ArchiveError("ZIP member ranges overlap or leave unexplained gaps")
            if end <= start:
                raise ArchiveError("ZIP member range is invalid")
            expected_offset = end
        if expected_offset != cd_offset:
            raise ArchiveError("ZIP central directory does not immediately follow member data")
        if total_declared > 0 and total_compressed > 0:
            if total_declared > total_compressed * max_ratio:
                raise ArchiveError("ZIP archive exceeds expansion ratio limit")
        if total_compressed == 0 and total_declared > 0:
            raise ArchiveError("ZIP archive compressed size is invalid")
        return zf, infos, total_declared
    except Exception:
        zf.close()
        raise


def _zip_member_compressed_bytes(raw: bytes, info: zipfile.ZipInfo) -> bytes:
    header = raw[info.header_offset : info.header_offset + 30]
    name_len = int.from_bytes(header[26:28], "little")
    extra_len = int.from_bytes(header[28:30], "little")
    data_start = info.header_offset + 30 + name_len + extra_len
    data_end = data_start + info.compress_size
    return raw[data_start:data_end]


def _verify_zip_member_compressed_stream(raw: bytes, info: zipfile.ZipInfo, name: str) -> None:
    compressed = _zip_member_compressed_bytes(raw, info)
    if info.compress_type == zipfile.ZIP_STORED:
        if info.compress_size != info.file_size:
            raise ArchiveError(f"ZIP stored member compressed/declared size mismatch for {safe_text(name)}")
        return
    decompressor = zlib.decompressobj(-zlib.MAX_WBITS)
    try:
        output = decompressor.decompress(compressed, info.file_size + 1)
        if len(output) > info.file_size:
            raise ArchiveError(f"ZIP member decompressed size exceeds declared size: {safe_text(name)}")
        if decompressor.unconsumed_tail:
            raise ArchiveError(f"ZIP member deflate stream has unconsumed compressed data: {safe_text(name)}")
        output += decompressor.flush()
        if len(output) != info.file_size:
            raise ArchiveError(f"ZIP member decompressed size mismatch for {safe_text(name)}")
        if not decompressor.eof:
            raise ArchiveError(f"ZIP member deflate stream is incomplete: {safe_text(name)}")
        if decompressor.unused_data:
            raise ArchiveError(f"ZIP member deflate stream has trailing compressed data: {safe_text(name)}")
    except ArchiveError:
        raise
    except zlib.error as exc:
        raise ArchiveError(f"malformed ZIP member deflate stream for {safe_text(name)}: {safe_text(exc)}") from exc


def validate_and_extract_zip(
    archive_path: Path,
    dest_dir: Path,
    expected_specs: Mapping[str, Mapping[str, Any]],
    *,
    max_compressed_bytes: int = MAX_OUTER_ZIP_BYTES,
    max_extracted_bytes: int = MAX_OUTER_EXTRACTED_BYTES,
    max_entries: int = MAX_OUTER_ENTRIES,
    max_ratio: int = MAX_EXPANSION_RATIO,
    verify_sha256: str | None = None,
    allow_low_dos_attr: bool = True,
) -> dict[str, dict[str, Any]]:
    if archive_path.is_symlink() or not archive_path.is_file():
        raise ArtifactError("ZIP archive is not a regular file")
    size = archive_path.stat().st_size
    if size > max_compressed_bytes:
        raise ArtifactError("ZIP archive exceeds compressed size limit")
    raw = archive_path.read_bytes()
    if len(raw) > max_compressed_bytes:
        raise ArtifactError("ZIP archive exceeds compressed size limit")
    digest = sha256_bytes(raw)
    if verify_sha256 is not None and digest != verify_sha256:
        raise ArtifactError("ZIP archive SHA-256 mismatch")
    zf, infos, total_declared = _inspect_zip(
        raw,
        max_bytes=max_compressed_bytes,
        max_extracted=max_extracted_bytes,
        max_entries=max_entries,
        max_ratio=max_ratio,
        expected_specs=expected_specs,
        allow_low_dos_attr=allow_low_dos_attr,
    )
    extracted: dict[str, dict[str, Any]] = {}
    total_written = 0
    try:
        for info in infos:
            name = info.filename
            _verify_zip_member_compressed_stream(raw, info, name)
            destination = dest_dir / "files" / name
            file_hash = hashlib.sha256()
            written = 0
            try:
                with zf.open(info, "r") as source, _new_file_exclusive(destination) as out:
                    while True:
                        chunk = source.read(65536)
                        if not chunk:
                            break
                        written += len(chunk)
                        total_written += len(chunk)
                        if written > info.file_size or written > int(expected_specs[name]["max_size"]):
                            raise ArchiveError(f"ZIP member streamed size exceeds declared/size limit: {safe_text(name)}")
                        if total_written > max_extracted_bytes:
                            raise ArchiveError("ZIP extracted content exceeds size limit")
                        file_hash.update(chunk)
                        out.write(chunk)
            except ArchiveError:
                raise
            except (zipfile.BadZipFile, OSError, EOFError, RuntimeError, zlib.error, ValueError) as exc:
                raise ArchiveError(f"malformed/truncated ZIP member {safe_text(name)}: {safe_text(exc)}") from exc
            if written != info.file_size:
                raise ArchiveError(f"ZIP member size mismatch for {safe_text(name)}")
            mode = (info.external_attr >> 16) & 0xFFFF
            extracted[name] = {
                "path": name,
                "size": written,
                "sha256": file_hash.hexdigest(),
                "mode": f"{stat.S_IMODE(mode):04o}",
                "compression": "deflate" if info.compress_type == zipfile.ZIP_DEFLATED else "stored",
                "external_attr": f"0x{info.external_attr:08x}",
                "flag_bits": f"0x{info.flag_bits:x}",
            }
    finally:
        zf.close()
    if set(extracted) != set(expected_specs):
        raise ArchiveError("ZIP archive member inventory mismatch")
    if total_written != total_declared:
        raise ArchiveError("ZIP extracted byte total mismatch")
    return {
        "archive_size": len(raw),
        "archive_sha256": digest,
        "compressed_bytes": len(raw),
        "extracted_content_bytes": total_written,
        "members": [extracted[name] for name in sorted(extracted)],
        "total_content_bytes": total_written,
    }


# ---------------------------------------------------------------------------
# Executable metadata and binary scanner protocol/execution
# ---------------------------------------------------------------------------


@dataclasses.dataclass(frozen=True)
class BuildInfo:
    go_version: str
    main_path: str
    main_module: str
    main_version: str
    modules: dict[str, str]
    settings: dict[str, str]


@dataclasses.dataclass(frozen=True)
class FindingRecord:
    osv: str
    fixed_version: str
    level: str
    module: str
    version: str
    package: str
    function: str
    receiver: str
    trace: tuple[dict[str, Any], ...]


@dataclasses.dataclass
class TargetScanResult:
    target: Target
    status: str
    exit_code: int | None
    timed_out: bool
    output_limit_exceeded: bool
    duration_ms: int
    stdout_bytes: int
    stderr_bytes: int
    stdout_sha256: str
    stderr_sha256: str
    config: dict[str, Any] | None = None
    sbom: dict[str, Any] | None = None
    findings: list[FindingRecord] = dataclasses.field(default_factory=list)
    failure_diagnostics: list[str] = dataclasses.field(default_factory=list)
    validation_errors: list[str] = dataclasses.field(default_factory=list)
    scan_stdout_file: str = ""
    scan_stderr_file: str = ""
    summary_file: str = ""


def detect_executable_format(path: Path, target: Target) -> dict[str, Any]:
    data = read_bounded_bytes(path, MAX_EXECUTABLE_BYTES)
    if not data:
        raise ArchiveError("executable is empty")
    if target.goos == "linux":
        if len(data) < 64 or data[:4] != b"\x7fELF":
            raise ArchiveError("executable is not ELF")
        if data[4] != 2 or data[5] != 1:
            raise ArchiveError("executable is not 64-bit little-endian ELF")
        machine = int.from_bytes(data[18:20], "little")
        expected_machine = {"amd64": 0x3E, "arm64": 0xB7}[target.goarch]
        if machine != expected_machine:
            raise ArchiveError("ELF machine architecture mismatch")
        return {"format": "ELF", "architecture": target.goarch, "machine": hex(machine)}
    if target.goos == "darwin":
        if len(data) < 32:
            raise ArchiveError("truncated Mach-O header")
        if data[:4] == b"\xcf\xfa\xed\xfe":
            endian = "little"
            cpu = int.from_bytes(data[4:8], "little")
        elif data[:4] == b"\xfe\xed\xfa\xcf":
            endian = "big"
            cpu = int.from_bytes(data[4:8], "big")
        else:
            raise ArchiveError("executable is not 64-bit Mach-O")
        expected_cpu = {"amd64": 0x01000007, "arm64": 0x0100000C}[target.goarch]
        if cpu != expected_cpu:
            raise ArchiveError("Mach-O CPU architecture mismatch")
        return {"format": "Mach-O", "architecture": target.goarch, "endian": endian, "cpu": hex(cpu)}
    if target.goos == "windows":
        if len(data) < 0x40 or data[:2] != b"MZ":
            raise ArchiveError("executable is not PE/MZ")
        pe_offset = int.from_bytes(data[0x3C:0x40], "little")
        if pe_offset < 0x40 or pe_offset + 24 > len(data):
            raise ArchiveError("PE header offset out of bounds")
        if data[pe_offset : pe_offset + 4] != b"PE\x00\x00":
            raise ArchiveError("missing PE signature")
        machine = int.from_bytes(data[pe_offset + 4 : pe_offset + 6], "little")
        expected_machine = {"amd64": 0x8664, "arm64": 0xAA64}[target.goarch]
        if machine != expected_machine:
            raise ArchiveError("PE machine architecture mismatch")
        return {"format": "PE", "architecture": target.goarch, "machine": hex(machine)}
    raise ArchiveError("unsupported target OS")


def parse_go_version_m_output(text: str) -> BuildInfo:
    lines = [line for line in text.splitlines() if line.strip()]
    if not lines:
        raise ArchiveError("go version -m produced no output")
    first = lines[0]
    if len(first) > MAX_GO_VERSION_LINE_CHARS or ": " not in first:
        raise ArchiveError("malformed go version -m header")
    _, go_version = first.rsplit(": ", 1)
    go_version = go_version.strip()
    if not GO_VERSION_RE.fullmatch(go_version):
        raise ArchiveError("invalid Go version in build info")
    main_path = ""
    main_module = ""
    main_version = ""
    modules: dict[str, str] = {}
    settings: dict[str, str] = {}
    for line in lines[1:]:
        stripped = line.strip()
        if not stripped:
            continue
        parts = stripped.split()
        kind = parts[0]
        if kind == "path":
            if len(parts) != 2 or main_path:
                raise ArchiveError("malformed build info path line")
            main_path = parts[1]
        elif kind == "mod":
            if len(parts) < 3:
                raise ArchiveError("malformed build info mod line")
            main_module, main_version = parts[1], parts[2]
            if "=>" in parts:
                raise ArchiveError("replaced main module is not supported")
            modules[main_module] = main_version
        elif kind == "dep":
            if len(parts) < 3:
                raise ArchiveError("malformed build info dep line")
            if "=>" in parts:
                raise ArchiveError("replaced dependency modules are not supported")
            dep_path, dep_version = parts[1], parts[2]
            if dep_path in modules:
                raise ArchiveError("duplicate module in build info")
            modules[dep_path] = dep_version
        elif kind == "build":
            remainder = stripped[len("build") :].strip()
            if not remainder or "=" not in remainder:
                raise ArchiveError("malformed build info setting")
            key, value = remainder.split("=", 1)
            if key in settings:
                raise ArchiveError("duplicate build info setting")
            settings[key] = value
        else:
            raise ArchiveError(f"unsupported build info line: {safe_text(kind)}")
    if main_path != "aerolatch" or main_module != "aerolatch" or not main_version:
        raise ArchiveError("unexpected main module/build path in executable build info")
    required_settings = {"-trimpath": "true", "CGO_ENABLED": "0", "vcs": "git", "vcs.modified": "false", "-buildmode": "exe", "-compiler": "gc"}
    for key, expected in required_settings.items():
        if settings.get(key) != expected:
            raise ArchiveError(f"unexpected executable build setting {safe_text(key)}")
    if not settings.get("vcs.revision"):
        raise ArchiveError("missing executable vcs.revision")
    return BuildInfo(
        go_version=go_version,
        main_path=main_path,
        main_module=main_module,
        main_version=main_version,
        modules=modules,
        settings=settings,
    )


def read_go_build_info(executable: Path, target: Target) -> BuildInfo:
    go_binary = shutil.which("go")
    if not go_binary:
        raise ArchiveError("Go toolchain is unavailable for build-info inspection")
    env = dict(os.environ)
    for key in GO_ENV_KEYS_TO_CLEAR:
        env.pop(key, None)
    env.update({"GOTOOLCHAIN": "local", "GOENV": "off", "GOFLAGS": "", "GOWORK": "off"})
    try:
        completed = subprocess.run(
            [go_binary, "version", "-m", str(executable)],
            capture_output=True,
            timeout=30,
            env=env,
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise ArchiveError(f"cannot inspect executable build info: {safe_text(exc)}") from exc
    if completed.returncode != 0:
        stderr = completed.stderr.decode("utf-8", errors="replace")
        raise ArchiveError(f"go version -m failed: {safe_text(stderr)}")
    if len(completed.stdout) > 256 * 1024:
        raise ArchiveError("go version -m output exceeds limit")
    try:
        text = completed.stdout.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise ArchiveError("go version -m output is not UTF-8") from exc
    info = parse_go_version_m_output(text)
    if info.settings.get("GOOS") != target.goos:
        raise ArchiveError("executable GOOS mismatch")
    if info.settings.get("GOARCH") != target.goarch:
        raise ArchiveError("executable GOARCH mismatch")
    return info


def verify_build_info(info: BuildInfo, *, source_commit: str, expected_go_version: str) -> None:
    if info.go_version != expected_go_version:
        raise ArchiveError(
            f"executable Go version {safe_text(info.go_version)} does not match build toolchain {safe_text(expected_go_version)}"
        )
    if info.settings.get("vcs.revision") != source_commit:
        raise ArchiveError("executable vcs.revision does not match exact source commit")
    if info.settings.get("vcs.modified") != "false":
        raise ArchiveError("executable vcs.modified is not false")
    for key in ("GOOS", "GOARCH", "CGO_ENABLED", "-trimpath", "vcs"):
        if key not in info.settings:
            raise ArchiveError(f"executable build info is missing {safe_text(key)}")


def scanner_environment() -> dict[str, str]:
    env = dict(os.environ)
    for key in GO_ENV_KEYS_TO_CLEAR:
        env.pop(key, None)
    for key in ("GITHUB_TOKEN", "GH_TOKEN", "ACTIONS_RUNTIME_TOKEN"):
        env.pop(key, None)
    env.update(
        {
            "GOTOOLCHAIN": "local",
            "GOENV": "off",
            "GOFLAGS": "",
            "GOWORK": "off",
            "CGO_ENABLED": "0",
            "GOTELEMETRY": "off",
        }
    )
    return env


def _validate_string_field(mapping: Mapping[str, Any], key: str, *, required: bool = False) -> str:
    if key not in mapping:
        if required:
            raise ProtocolError(f"missing required field {key!r}")
        return ""
    value = mapping[key]
    if type(value) is not str:
        raise ProtocolError(f"field {key!r} must be a string")
    if required and not value:
        raise ProtocolError(f"field {key!r} must not be empty")
    return value


def _validate_osv_payload(payload: dict[str, Any]) -> tuple[str, str]:
    allowed = {
        "schema_version",
        "id",
        "modified",
        "published",
        "withdrawn",
        "aliases",
        "summary",
        "details",
        "affected",
        "references",
        "credits",
        "database_specific",
        "severities",
    }
    if not set(payload) <= allowed:
        raise ProtocolError("OSV record has unexpected fields")
    osv_id = payload.get("id")
    if type(osv_id) is not str or not OSV_ID_RE.fullmatch(osv_id):
        raise ProtocolError("OSV record has invalid id")
    for key in ("schema_version", "modified", "published", "withdrawn", "summary", "details"):
        if key in payload and type(payload[key]) is not str:
            raise ProtocolError(f"OSV field {key!r} must be a string")
    if "aliases" in payload:
        value = payload["aliases"]
        if not isinstance(value, list) or not all(type(item) is str for item in value):
            raise ProtocolError("OSV aliases must be a list of strings")
    if "affected" in payload and not isinstance(payload["affected"], list):
        raise ProtocolError("OSV affected must be a list")
    if "references" in payload and not isinstance(payload["references"], list):
        raise ProtocolError("OSV references must be a list")
    if "credits" in payload and not isinstance(payload["credits"], list):
        raise ProtocolError("OSV credits must be a list")
    if "database_specific" in payload and not isinstance(payload["database_specific"], dict):
        raise ProtocolError("OSV database_specific must be an object")
    if "severities" in payload and not isinstance(payload["severities"], list):
        raise ProtocolError("OSV severities must be a list")
    summary = payload.get("summary", "")
    return osv_id, summary if type(summary) is str else ""


def _classify_finding(payload: dict[str, Any], osv_map: Mapping[str, dict[str, Any]], osv_summaries: Mapping[str, str]) -> FindingRecord:
    allowed_finding_keys = {"osv", "fixed_version", "trace"}
    if not set(payload) <= allowed_finding_keys:
        raise ProtocolError("finding has unsupported fields")
    osv_id = payload.get("osv")
    if type(osv_id) is not str or not osv_id:
        raise ProtocolError("finding must reference a non-empty OSV id")
    if osv_id not in osv_map:
        raise ProtocolError(f"finding references OSV not emitted earlier: {safe_text(osv_id)}")
    fixed_version = _validate_string_field(payload, "fixed_version", required=False)
    if "fixed_version" in payload and not fixed_version:
        raise ProtocolError("finding fixed_version must not be empty when present")
    trace = payload.get("trace")
    if not isinstance(trace, list) or len(trace) != 1:
        raise ProtocolError("binary-mode finding trace must be a single-frame list")
    frame = trace[0]
    if not isinstance(frame, dict):
        raise ProtocolError("finding trace frame must be an object")
    allowed_frame_keys = {"module", "version", "package", "function", "receiver"}
    if not set(frame) <= allowed_frame_keys:
        raise ProtocolError("binary-mode finding frame has unsupported fields (position metadata is invalid)")
    if any(key in frame for key in ("position", "filename", "offset", "line", "column")):
        raise ProtocolError("binary-mode finding must not include position metadata")
    module = _validate_string_field(frame, "module", required=True)
    version = _validate_string_field(frame, "version", required=False)
    package = _validate_string_field(frame, "package", required=False)
    function = _validate_string_field(frame, "function", required=False)
    receiver = _validate_string_field(frame, "receiver", required=False)
    if function and not package:
        raise ProtocolError("symbol finding frame must include package")
    if receiver and not function:
        raise ProtocolError("receiver requires function in binary finding frame")
    if version and not version:
        raise ProtocolError("empty frame version")
    if function:
        level = "symbol"
    elif package:
        level = "package"
    else:
        level = "module"
    return FindingRecord(
        osv=osv_id,
        fixed_version=fixed_version,
        level=level,
        module=module,
        version=version,
        package=package,
        function=function,
        receiver=receiver,
        trace=(dict(frame),),
    )


def parse_binary_scanner_stream(raw_text: str) -> tuple[dict[str, Any], dict[str, Any], list[FindingRecord], dict[str, Any]]:
    if not raw_text.strip():
        raise ProtocolError("scanner produced empty output")
    decoder = json.JSONDecoder(object_pairs_hook=_duplicate_pairs)
    messages: list[dict[str, Any]] = []
    index = 0
    try:
        while True:
            while index < len(raw_text) and raw_text[index].isspace():
                index += 1
            if index >= len(raw_text):
                break
            value, end = decoder.raw_decode(raw_text, index)
            if not isinstance(value, dict):
                raise ProtocolError("each JSON stream message must be an object")
            messages.append(value)
            index = end
    except ProtocolError:
        raise
    except ValueError as exc:
        raise ProtocolError(f"invalid JSON output: {safe_text(exc)}") from exc
    if not messages:
        raise ProtocolError("scanner produced no JSON messages")
    allowed_messages = {"config", "progress", "SBOM", "osv", "finding"}
    config: dict[str, Any] | None = None
    sbom: dict[str, Any] | None = None
    osv_map: dict[str, dict[str, Any]] = {}
    osv_summaries: dict[str, str] = {}
    findings: list[FindingRecord] = []
    config_count = 0
    sbom_count = 0
    progress_count = 0
    duplicate_osv_count = 0
    seen_osv = False
    seen_finding = False
    for position, message in enumerate(messages):
        if len(message) != 1:
            raise ProtocolError("each JSON message must contain exactly one protocol field")
        key, payload = next(iter(message.items()))
        if key not in allowed_messages:
            raise ProtocolError(f"unknown protocol message field {safe_text(key)}")
        if not isinstance(payload, dict):
            raise ProtocolError(f"protocol field {safe_text(key)} must be an object")
        if key == "config":
            config_count += 1
            if position != 0 or config_count != 1:
                raise ProtocolError("configuration message must be first and unique")
            expected_config_keys = {
                "protocol_version",
                "scanner_name",
                "scanner_version",
                "db",
                "db_last_modified",
                "scan_level",
                "scan_mode",
            }
            if set(payload) != expected_config_keys:
                raise ProtocolError("binary-mode config fields do not match observed protocol")
            for field in expected_config_keys:
                _validate_string_field(payload, field, required=True)
            if payload["protocol_version"] != GOVULNCHECK_PROTOCOL_VERSION:
                raise ProtocolError("unsupported scanner protocol_version")
            if payload["scanner_name"] != "govulncheck":
                raise ProtocolError("unexpected scanner_name")
            if payload["scanner_version"] != GOVULNCHECK_VERSION:
                raise ProtocolError("unexpected scanner_version")
            if payload["scan_level"] != "symbol":
                raise ProtocolError("unexpected scan_level; expected symbol")
            if payload["scan_mode"] != "binary":
                raise ProtocolError("unexpected scan_mode; expected binary")
            if payload["db"] != CANONICAL_DATABASE:
                raise DatabaseFailure("unexpected vulnerability database identity")
            parse_utc_timestamp(payload["db_last_modified"], "db_last_modified", DatabaseFailure)
            config = dict(payload)
            continue
        if config is None:
            raise ProtocolError("configuration message must be the first message")
        if key == "SBOM":
            sbom_count += 1
            if sbom_count != 1 or seen_osv or seen_finding:
                raise ProtocolError("SBOM message must be unique and precede OSV/finding records")
            if set(payload) != {"go_version", "modules", "roots"}:
                raise ProtocolError("SBOM fields must be go_version, modules, and roots")
            go_version = _validate_string_field(payload, "go_version", required=True)
            if not GO_VERSION_RE.fullmatch(go_version):
                raise ProtocolError("SBOM go_version is invalid")
            roots = payload.get("roots")
            if not isinstance(roots, list) or not roots or not all(type(item) is str and item for item in roots):
                raise ProtocolError("SBOM roots must be a non-empty list of strings")
            modules = payload.get("modules")
            if not isinstance(modules, list) or not modules:
                raise ProtocolError("SBOM modules must be a non-empty list")
            validated_modules: list[dict[str, str]] = []
            seen_paths: set[str] = set()
            for module in modules:
                if not isinstance(module, dict) or not set(module) <= {"path", "version"}:
                    raise ProtocolError("malformed SBOM module entry")
                path = _validate_string_field(module, "path", required=True)
                version = _validate_string_field(module, "version", required=False)
                if path in seen_paths:
                    raise ProtocolError(f"duplicate SBOM module path: {safe_text(path)}")
                seen_paths.add(path)
                entry = {"path": path}
                if version:
                    entry["version"] = version
                validated_modules.append(entry)
            sbom = {"go_version": go_version, "modules": validated_modules, "roots": list(roots)}
            continue
        if key == "progress":
            progress_count += 1
            if not set(payload) <= {"message", "time"}:
                raise ProtocolError("progress message has unsupported fields")
            message = _validate_string_field(payload, "message", required=True)
            if "time" in payload:
                parse_utc_timestamp(payload["time"], "progress time", ProtocolError)
            continue
        if sbom is None:
            raise ProtocolError("SBOM message must appear before OSV/finding records")
        if key == "osv":
            seen_osv = True
            osv_id, summary = _validate_osv_payload(payload)
            if osv_id in osv_map:
                if osv_map[osv_id] != payload:
                    raise ProtocolError(f"conflicting duplicate OSV record: {safe_text(osv_id)}")
                duplicate_osv_count += 1
            else:
                osv_map[osv_id] = dict(payload)
                osv_summaries[osv_id] = summary
            continue
        if key == "finding":
            seen_finding = True
            findings.append(_classify_finding(payload, osv_map, osv_summaries))
            continue
    if config is None or config_count != 1:
        raise ProtocolError("missing required unique configuration message")
    if sbom_count != 1 or sbom is None:
        raise ProtocolError("missing required unique SBOM message")
    metadata = {
        "message_count": len(messages),
        "progress_count": progress_count,
        "osv_record_count": len([1 for message in messages if "osv" in message]),
        "osv_unique_count": len(osv_map),
        "duplicate_identical_osv_count": duplicate_osv_count,
        "finding_count": len(findings),
    }
    return config, sbom, findings, metadata


def validate_sbom_against_build_info(sbom: Mapping[str, Any], build_info: BuildInfo) -> None:
    if sbom.get("roots") != ["aerolatch"]:
        raise ProtocolError("SBOM roots must be exactly ['aerolatch']")
    if sbom.get("go_version") != build_info.go_version:
        raise ProtocolError("SBOM go_version does not match executable build info")
    modules = sbom.get("modules")
    if not isinstance(modules, list) or not modules:
        raise ProtocolError("SBOM modules missing")
    module_map: dict[str, str] = {}
    for module in modules:
        if not isinstance(module, dict):
            raise ProtocolError("SBOM module entry is malformed")
        path = module.get("path")
        version = module.get("version", "")
        if type(path) is not str or not path or type(version) is not str:
            raise ProtocolError("SBOM module path/version malformed")
        if path in module_map:
            raise ProtocolError("duplicate SBOM module path")
        module_map[path] = version
    stdlib_version = module_map.pop("stdlib", None)
    if stdlib_version != sbom["go_version"]:
        raise ProtocolError("SBOM stdlib module version must equal go_version")
    if module_map.get("aerolatch") != build_info.main_version:
        raise ProtocolError("SBOM main module version does not match executable build info")
    build_modules = dict(build_info.modules)
    if module_map != build_modules:
        raise ProtocolError("SBOM module inventory does not match executable build info")


def _scan_failure_from_exit(stderr_text: str) -> type[ReleaseSecurityError]:
    lowered = stderr_text.lower()
    db_markers = (
        "vuln.go.dev",
        "database",
        "fetching vulnerabilities",
        "no such host",
        "dial tcp",
        "connection refused",
        "connection reset",
        "i/o timeout",
        "tls handshake",
        "network is unreachable",
        "proxyconnect",
    )
    if any(marker in lowered for marker in db_markers):
        return DatabaseFailure
    return ScannerExecutionError


def _kill_process_group(process: subprocess.Popen[bytes]) -> None:
    if os.name == "posix":
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except (ProcessLookupError, OSError):
            pass
    with contextlib.suppress(ProcessLookupError, OSError):
        process.kill()


def _wait_after_kill(process: subprocess.Popen[bytes]) -> None:
    try:
        process.wait(timeout=5)
    except subprocess.TimeoutExpired:
        _kill_process_group(process)
        with contextlib.suppress(subprocess.TimeoutExpired):
            process.wait(timeout=5)


def run_target_scan(
    scanner: str,
    executable: Path,
    target: Target,
    output_dir: Path,
    *,
    build_info: BuildInfo,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> TargetScanResult:
    stdout_path = output_dir / f"{target.stem}.json"
    stderr_path = output_dir / f"{target.stem}.stderr.log"
    summary_path = output_dir / f"{target.stem}.txt"
    command = [
        scanner,
        "-mode=binary",
        "-scan=symbol",
        "-format=json",
        f"-db={CANONICAL_DATABASE}",
        str(executable),
    ]
    env = scanner_environment()
    started = time.monotonic()
    exit_code: int | None = None
    timed_out = False
    output_limit_exceeded = False
    diagnostics: list[str] = []
    validation_errors: list[str] = []
    try:
        with stdout_path.open("wb") as stdout_handle, stderr_path.open("wb") as stderr_handle:
            try:
                process = subprocess.Popen(
                    command,
                    cwd=str(output_dir),
                    env=env,
                    stdin=subprocess.DEVNULL,
                    stdout=stdout_handle,
                    stderr=stderr_handle,
                    start_new_session=True,
                )
            except OSError as exc:
                diagnostics.append(f"cannot execute scanner: {safe_text(exc)}")
                process = None
            if process is not None:
                deadline = started + SCANNER_TIMEOUT_SECONDS
                while True:
                    return_code = process.poll()
                    try:
                        stdout_size = stdout_path.stat().st_size
                        stderr_size = stderr_path.stat().st_size
                    except OSError as exc:
                        diagnostics.append(f"cannot inspect scanner output: {safe_text(exc)}")
                        _kill_process_group(process)
                        _wait_after_kill(process)
                        break
                    if stdout_size > MAX_SCANNER_STDOUT_BYTES or stderr_size > MAX_SCANNER_STDERR_BYTES:
                        output_limit_exceeded = True
                        diagnostics.append(
                            f"scanner output exceeded limits (stdout={stdout_size}, stderr={stderr_size})"
                        )
                        _kill_process_group(process)
                        _wait_after_kill(process)
                        exit_code = process.returncode
                        break
                    if return_code is not None:
                        exit_code = return_code
                        break
                    if time.monotonic() >= deadline:
                        timed_out = True
                        diagnostics.append(f"scanner timed out after {SCANNER_TIMEOUT_SECONDS:g} seconds")
                        _kill_process_group(process)
                        _wait_after_kill(process)
                        exit_code = process.returncode
                        break
                    time.sleep(0.02)
                if process.returncode is None:
                    _wait_after_kill(process)
                    exit_code = process.returncode
    finally:
        duration_ms = max(0, round((time.monotonic() - started) * 1000))
    stdout_bytes = stdout_path.stat().st_size if stdout_path.exists() else 0
    stderr_bytes = stderr_path.stat().st_size if stderr_path.exists() else 0
    if stdout_bytes > MAX_SCANNER_STDOUT_BYTES or stderr_bytes > MAX_SCANNER_STDERR_BYTES:
        output_limit_exceeded = True

    def hash_limited(path: Path, limit: int) -> tuple[str, bytes]:
        digest = hashlib.sha256()
        first_chunk = b""
        read_total = 0
        if path.exists():
            with path.open("rb") as handle:
                while read_total <= limit:
                    chunk = handle.read(min(65536, limit + 1 - read_total))
                    if not chunk:
                        break
                    if not first_chunk:
                        first_chunk = chunk[:65536]
                    read_total += len(chunk)
                    digest.update(chunk)
        return digest.hexdigest(), first_chunk[:65536]

    stdout_sha, stdout_chunk = hash_limited(stdout_path, MAX_SCANNER_STDOUT_BYTES)
    stderr_sha, stderr_chunk = hash_limited(stderr_path, MAX_SCANNER_STDERR_BYTES)
    if stderr_path.exists() and stderr_bytes <= MAX_SCANNER_STDERR_BYTES:
        stderr_data = stderr_path.read_bytes()
    else:
        stderr_data = stderr_chunk
    stderr_text = stderr_data.decode("utf-8", errors="replace")

    def stderr_excerpt(text: str) -> str:
        if len(text) <= MAX_DIAGNOSTIC_CHARS:
            return safe_text(text, MAX_DIAGNOSTIC_CHARS)
        half = MAX_DIAGNOSTIC_CHARS // 2
        return safe_text(text[:half] + " ... " + text[-half:], MAX_DIAGNOSTIC_CHARS)

    result = TargetScanResult(
        target=target,
        status="FAIL_VALIDATION",
        exit_code=exit_code,
        timed_out=timed_out,
        output_limit_exceeded=output_limit_exceeded,
        duration_ms=duration_ms,
        stdout_bytes=stdout_bytes,
        stderr_bytes=stderr_bytes,
        stdout_sha256=stdout_sha,
        stderr_sha256=stderr_sha,
        failure_diagnostics=diagnostics,
        validation_errors=validation_errors,
        scan_stdout_file=stdout_path.name,
        scan_stderr_file=stderr_path.name,
        summary_file=summary_path.name,
    )
    if timed_out or output_limit_exceeded:
        result.status = "FAIL_EXECUTION"
        if stderr_bytes != 0:
            result.failure_diagnostics.append(f"stderr excerpt: {stderr_excerpt(stderr_text)}")
        write_target_summary(summary_path, result)
        return result
    if exit_code != 0:
        failure_type = _scan_failure_from_exit(stderr_text)
        result.status = "FAIL_DATABASE" if failure_type is DatabaseFailure else "FAIL_EXECUTION"
        if exit_code is None:
            result.failure_diagnostics.append("scanner did not report an exit status")
        else:
            result.failure_diagnostics.append(f"scanner exited with status {exit_code}")
        if stderr_bytes != 0:
            result.failure_diagnostics.append(f"stderr excerpt: {stderr_excerpt(stderr_text)}")
        write_target_summary(summary_path, result)
        return result
    if stderr_bytes != 0:
        result.status = "FAIL_EXECUTION"
        result.failure_diagnostics.append(f"unexpected scanner stderr: {stderr_excerpt(stderr_text)}")
        write_target_summary(summary_path, result)
        return result
    try:
        if stdout_bytes > MAX_SCANNER_STDOUT_BYTES:
            raise ScannerExecutionError("scanner stdout exceeded limit")
        if stdout_bytes > 0 and len(stdout_chunk) < min(stdout_bytes, 65536):
            raise ScannerExecutionError("cannot read complete scanner output chunk")
        raw_bytes = stdout_path.read_bytes()
        if len(raw_bytes) > MAX_SCANNER_STDOUT_BYTES:
            raise ScannerExecutionError("scanner stdout exceeded limit")
        raw_text = raw_bytes.decode("utf-8")
        config, sbom, findings, metadata = parse_binary_scanner_stream(raw_text)
        validate_sbom_against_build_info(sbom, build_info)
    except DatabaseFailure as exc:
        result.status = "FAIL_DATABASE"
        result.validation_errors.append(safe_text(exc, MAX_DIAGNOSTIC_CHARS))
    except ProtocolError as exc:
        result.status = "FAIL_PROTOCOL"
        result.validation_errors.append(safe_text(exc, MAX_DIAGNOSTIC_CHARS))
    except (UnicodeDecodeError, ScannerExecutionError) as exc:
        result.status = "FAIL_EXECUTION"
        result.validation_errors.append(safe_text(exc, MAX_DIAGNOSTIC_CHARS))
    else:
        result.config = config
        result.sbom = sbom
        result.findings = findings
        result.status = "FAIL_BINARY_FINDINGS" if findings else "PASS"
    write_target_summary(summary_path, result)
    return result


def write_target_summary(path: Path, result: TargetScanResult) -> None:
    counts = Counter(item.level for item in result.findings)
    unique_osvs = sorted({item.osv for item in result.findings})
    lines = [
        f"Target: {result.target.label}",
        f"Status: {result.status}",
        f"Exit code: {result.exit_code}",
        f"Timed out: {result.timed_out}",
        f"Output limit exceeded: {result.output_limit_exceeded}",
        f"Duration ms: {result.duration_ms}",
        f"Scanner stdout bytes: {result.stdout_bytes}",
        f"Scanner stderr bytes: {result.stderr_bytes}",
        f"Scanner stdout SHA-256: {result.stdout_sha256}",
        f"Scanner stderr SHA-256: {result.stderr_sha256}",
    ]
    if result.config:
        lines.extend(
            [
                f"Protocol: {safe_text(result.config.get('protocol_version'))}",
                f"Scanner: {safe_text(result.config.get('scanner_name'))} {safe_text(result.config.get('scanner_version'))}",
                f"Database: {safe_text(result.config.get('db'))}",
                f"Database modified: {safe_text(result.config.get('db_last_modified'))}",
                f"Scan mode/level: {safe_text(result.config.get('scan_mode'))}/{safe_text(result.config.get('scan_level'))}",
            ]
        )
    if result.sbom:
        lines.append(f"SBOM Go version: {safe_text(result.sbom.get('go_version'))}")
        lines.append(f"SBOM roots: {safe_text(', '.join(result.sbom.get('roots', [])))}")
        lines.append(f"SBOM module count: {len(result.sbom.get('modules', []))}")
    lines.append(
        f"Findings: total={len(result.findings)} symbol={counts['symbol']} package={counts['package']} module={counts['module']}"
    )
    lines.append(f"Unique OSV IDs: {safe_text(', '.join(unique_osvs) or 'none')}")
    for error in result.validation_errors:
        lines.append(f"Validation error: {safe_text(error, MAX_DIAGNOSTIC_CHARS)}")
    for diagnostic in result.failure_diagnostics:
        lines.append(f"Diagnostic: {safe_text(diagnostic, MAX_DIAGNOSTIC_CHARS)}")
    lines.append(
        "Note: binary findings do not establish source call-graph reachability; any validated finding blocks publication."
    )
    write_text_bounded(path, "\n".join(lines) + "\n", MAX_MANIFEST_BYTES)


# ---------------------------------------------------------------------------
# Build manifest creation
# ---------------------------------------------------------------------------


def _build_archive_specs(semver: SemVer) -> dict[str, dict[str, Any]]:
    names = archive_names(semver)
    specs: dict[str, dict[str, Any]] = {}
    for target in TARGET_OBJECTS:
        specs[names[target.stem]] = {
            "target": target,
            "mode": 0o644,
            "max_size": MAX_ARCHIVE_BYTES,
        }
    return specs


def create_build_manifest(
    *,
    source_root: Path,
    dist_dir: Path,
    stage_dir: Path,
    tag: str,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
    go_version: str,
    goreleaser_version: str,
    github_output: str | None = None,
) -> dict[str, Any]:
    semver = parse_semver(tag)
    _require_sha(source_commit, "source commit")
    _require_sha(source_tree, "source tree")
    if run_attempt != 1:
        raise InputError("run_attempt must be 1")
    if type(run_id) is not int or run_id <= 0:
        raise InputError("invalid workflow run ID")
    if not isinstance(go_version, str) or not GO_VERSION_RE.fullmatch(go_version):
        raise InputError("invalid Go version")
    if goreleaser_version != GORELEASER_VERSION:
        raise InputError("unexpected GoReleaser version")
    verify_git_checkout(source_root, source_commit, source_tree)
    source_assets = source_asset_hashes(source_root, source_commit, source_tree)

    dist_dir = dist_dir.resolve()
    if not dist_dir.is_dir():
        raise ArtifactError("dist directory is missing")
    names = archive_names(semver)
    archive_entries: list[dict[str, Any]] = []
    for target in TARGET_OBJECTS:
        archive_name = names[target.stem]
        archive_path = dist_dir / archive_name
        size = archive_path.stat().st_size if archive_path.exists() else -1
        if size <= 0 or size > MAX_ARCHIVE_BYTES:
            raise ArtifactError(f"missing or oversized release archive: {safe_text(archive_name)}")
        archive_entries.append(
            {
                "name": archive_name,
                "size": size,
                "sha256": sha256_file(archive_path, MAX_ARCHIVE_BYTES)[1],
                "format": target.archive_format,
                "goos": target.goos,
                "goarch": target.goarch,
                "executable_name": target.executable_name,
            }
        )
    checksums_path = dist_dir / "checksums.txt"
    checksums_meta = _read_and_verify_checksums(checksums_path, archive_entries, semver)
    changelog_path = dist_dir / "CHANGELOG.md"
    changelog_size, changelog_sha = sha256_file(changelog_path, MAX_MANIFEST_BYTES)
    if changelog_size == 0:
        raise ArtifactError("CHANGELOG.md is empty")
    metadata_path = dist_dir / "metadata.json"
    metadata_data = strict_json_loads(
        read_bounded_bytes(metadata_path, MAX_MANIFEST_BYTES).decode("utf-8", errors="replace"),
        ArtifactError,
    )
    _verify_metadata_json(metadata_data, semver, source_commit)
    artifacts_path = dist_dir / "artifacts.json"
    artifacts_data = strict_json_loads(
        read_bounded_bytes(artifacts_path, MAX_MANIFEST_BYTES).decode("utf-8", errors="replace"),
        ArtifactError,
    )
    _verify_artifacts_json(artifacts_data, archive_entries)
    config_path = dist_dir / "config.yaml"
    config_size, config_sha = sha256_file(config_path, MAX_MANIFEST_BYTES)
    if config_size == 0:
        raise ArtifactError("config.yaml is empty")

    manifest = {
        "schema_version": SCHEMA_VERSION,
        "kind": "aerolatch-release-build-manifest",
        "repository": {"full_name": EXPECTED_REPOSITORY, "id": EXPECTED_REPOSITORY_ID},
        "release": {
            "tag": semver.tag,
            "version": semver.version,
            "prerelease": semver.is_prerelease,
            "title": semver.title,
            "make_latest": semver.make_latest,
        },
        "source": {
            "commit_sha": source_commit,
            "tree_sha": source_tree,
            "branch": "main",
            "ref": "refs/heads/main",
        },
        "workflow": {
            "run_id": run_id,
            "run_attempt": 1,
            "workflow_path": WORKFLOW_PATH,
        },
        "toolchain": {
            "go_version": go_version,
            "gotoolchain": "local",
            "goreleaser_version": goreleaser_version,
            "cgo_enabled": "0",
        },
        "build": {
            "command": "goreleaser release --clean --skip=publish",
            "local_tag_created": True,
            "local_tag_pushed": False,
        },
        "source_assets": source_assets,
        "archives": archive_entries,
        "checksums_txt": {"name": "checksums.txt", **checksums_meta},
        "release_notes": {"name": "CHANGELOG.md", "size": changelog_size, "sha256": changelog_sha},
        "metadata_json": {
            "name": "metadata.json",
            "size": metadata_path.stat().st_size,
            "sha256": sha256_file(metadata_path, MAX_MANIFEST_BYTES)[1],
        },
        "artifacts_json": {
            "name": "artifacts.json",
            "size": artifacts_path.stat().st_size,
            "sha256": sha256_file(artifacts_path, MAX_MANIFEST_BYTES)[1],
        },
        "config_yaml": {"name": "config.yaml", "size": config_size, "sha256": config_sha},
    }
    if stage_dir.exists():
        shutil.rmtree(stage_dir)
    stage_dir.mkdir(parents=True, mode=0o700)
    expected_stage_files: set[str] = set()
    copy_sources: list[tuple[str, Path]] = [
        ("checksums.txt", checksums_path),
        ("CHANGELOG.md", changelog_path),
        ("metadata.json", metadata_path),
        ("artifacts.json", artifacts_path),
        ("config.yaml", config_path),
    ]
    for archive in archive_entries:
        copy_sources.append((archive["name"], dist_dir / archive["name"]))
    for name, source_path in copy_sources:
        target_path = stage_dir / name
        shutil.copyfile(source_path, target_path)
        expected_stage_files.add(name)
        expected_size = next(
            item["size"]
            for item in (
                archive_entries
                + [
                    manifest["checksums_txt"],
                    manifest["release_notes"],
                    manifest["metadata_json"],
                    manifest["artifacts_json"],
                    manifest["config_yaml"],
                ]
            )
            if item["name"] == name
        )
        copied_size, copied_sha = sha256_file(target_path, MAX_ARCHIVE_BYTES)
        if copied_size != expected_size:
            raise ArtifactError(f"staged file size mismatch: {safe_text(name)}")
        expected_sha = next(
            item["sha256"]
            for item in (
                archive_entries
                + [
                    manifest["checksums_txt"],
                    manifest["release_notes"],
                    manifest["metadata_json"],
                    manifest["artifacts_json"],
                    manifest["config_yaml"],
                ]
            )
            if item["name"] == name
        )
        if copied_sha != expected_sha:
            raise ArtifactError(f"staged file digest mismatch: {safe_text(name)}")
    manifest_path = stage_dir / "build-manifest.json"
    write_json(manifest_path, manifest)
    expected_stage_files.add("build-manifest.json")
    if {item.name for item in stage_dir.iterdir()} != expected_stage_files:
        raise ArtifactError("staged build artifact inventory mismatch")
    manifest_sha = sha256_file(manifest_path, MAX_MANIFEST_BYTES)[1]
    append_github_output({"build_manifest_sha256": manifest_sha}, github_output)
    return {"manifest": manifest, "manifest_path": manifest_path, "manifest_sha256": manifest_sha}


def _read_and_verify_checksums(path: Path, archives: Sequence[Mapping[str, Any]], semver: SemVer) -> dict[str, Any]:
    size = path.stat().st_size if path.exists() else -1
    if size <= 0 or size > MAX_CHECKSUMS_BYTES:
        raise ArtifactError("checksums.txt missing or exceeds size limit")
    try:
        text = read_bounded_bytes(path, MAX_CHECKSUMS_BYTES).decode("utf-8")
    except UnicodeDecodeError as exc:
        raise ArtifactError("checksums.txt is not UTF-8") from exc
    lines = text.splitlines()
    if len(lines) != 6:
        raise ArtifactError("checksums.txt must contain exactly six entries")
    parsed: dict[str, str] = {}
    for line in lines:
        match = CHECKSUM_LINE_RE.fullmatch(line)
        if not match:
            raise ArtifactError("malformed checksums.txt line")
        digest, name = match.group(1), match.group(2)
        if name in parsed:
            raise ArtifactError("duplicate checksum entry")
        parsed[name] = digest
    expected = {item["name"]: item["sha256"] for item in archives}
    if parsed != expected:
        raise ArtifactError("checksums.txt does not match generated archives")
    return {"size": size, "sha256": sha256_file(path, MAX_CHECKSUMS_BYTES)[1]}


def _verify_metadata_json(data: Any, semver: SemVer, commit: str) -> None:
    if not isinstance(data, dict):
        raise ArtifactError("metadata.json must be an object")
    expected_keys = {"project_name", "tag", "previous_tag", "version", "commit", "date", "runtime"}
    if set(data) != expected_keys:
        raise ArtifactError("metadata.json fields do not match observed GoReleaser schema")
    if data.get("project_name") != "aerolatch":
        raise ArtifactError("metadata.json project_name mismatch")
    if data.get("tag") != semver.tag or data.get("version") != semver.version:
        raise ArtifactError("metadata.json release version/tag mismatch")
    if data.get("commit") != commit:
        raise ArtifactError("metadata.json commit mismatch")
    if data.get("previous_tag") is not None and type(data.get("previous_tag")) is not str:
        raise ArtifactError("metadata.json previous_tag invalid")
    if type(data.get("date")) is not str or not data.get("date"):
        raise ArtifactError("metadata.json date invalid")
    runtime = data.get("runtime")
    if not isinstance(runtime, dict) or runtime.get("goos") != "linux" or runtime.get("goarch") != "amd64":
        raise ArtifactError("metadata.json runtime mismatch")


def _verify_artifacts_json(data: Any, archives: Sequence[Mapping[str, Any]]) -> None:
    if not isinstance(data, list):
        raise ArtifactError("artifacts.json must be a list")
    archive_entries: dict[str, dict[str, Any]] = {}
    for item in data:
        if not isinstance(item, dict) or item.get("type") != "Archive":
            continue
        name = item.get("name")
        extra = item.get("extra")
        if not isinstance(name, str) or not isinstance(extra, dict):
            raise ArtifactError("malformed artifacts.json archive entry")
        checksum = extra.get("Checksum")
        if not isinstance(checksum, str) or not checksum.startswith("sha256:"):
            raise ArtifactError("artifacts.json archive checksum missing")
        if name in archive_entries:
            raise ArtifactError("duplicate archive entry in artifacts.json")
        archive_entries[name] = item
    expected = {item["name"]: item["sha256"] for item in archives}
    if set(archive_entries) != set(expected):
        raise ArtifactError("artifacts.json archive inventory mismatch")
    for name, expected_sha in expected.items():
        checksum = archive_entries[name]["extra"]["Checksum"]
        if checksum != f"sha256:{expected_sha}":
            raise ArtifactError(f"artifacts.json archive checksum mismatch for {safe_text(name)}")


# ---------------------------------------------------------------------------
# Validation evidence and reporting
# ---------------------------------------------------------------------------


def _bounded_int_or_none(value: Any) -> int | None:
    return value if type(value) is int else None


def _sanitized_scan_result(result: TargetScanResult) -> dict[str, Any]:
    counts = Counter(item.level for item in result.findings)
    unique_osvs = sorted({item.osv for item in result.findings})
    osv_ids_recorded = unique_osvs[:MAX_UNIQUE_OSV_IDS_IN_MANIFEST]
    return {
        "target": result.target.label,
        "goos": result.target.goos,
        "goarch": result.target.goarch,
        "status": result.status,
        "exit_code": result.exit_code,
        "timed_out": result.timed_out,
        "output_limit_exceeded": result.output_limit_exceeded,
        "duration_ms": result.duration_ms,
        "scanner_stdout_bytes": result.stdout_bytes,
        "scanner_stderr_bytes": result.stderr_bytes,
        "scanner_stdout_sha256": result.stdout_sha256,
        "scanner_stderr_sha256": result.stderr_sha256,
        "scan_files": {
            "stdout": result.scan_stdout_file,
            "stderr": result.scan_stderr_file,
            "summary": result.summary_file,
        },
        "config": (
            {
                "protocol_version": safe_text(result.config.get("protocol_version"), 80),
                "scanner_name": safe_text(result.config.get("scanner_name"), 80),
                "scanner_version": safe_text(result.config.get("scanner_version"), 80),
                "db": safe_text(result.config.get("db"), 120),
                "db_last_modified": safe_text(result.config.get("db_last_modified"), 80),
                "scan_level": safe_text(result.config.get("scan_level"), 40),
                "scan_mode": safe_text(result.config.get("scan_mode"), 40),
            }
            if result.config
            else None
        ),
        "sbom": (
            {
                "go_version": safe_text(result.sbom.get("go_version"), 80),
                "roots": [safe_text(root, 120) for root in result.sbom.get("roots", [])],
                "module_count": len(result.sbom.get("modules", [])),
            }
            if result.sbom
            else None
        ),
        "findings": {
            "total": len(result.findings),
            "symbol": counts["symbol"],
            "package": counts["package"],
            "module": counts["module"],
            "unique_osv_ids": [safe_text(osv_id, 80) for osv_id in osv_ids_recorded],
            "unique_osv_ids_truncated": len(unique_osvs) > len(osv_ids_recorded),
        },
        "validation_errors": [safe_text(item, MAX_DIAGNOSTIC_CHARS) for item in result.validation_errors],
        "failure_diagnostics": [safe_text(item, MAX_DIAGNOSTIC_CHARS) for item in result.failure_diagnostics],
    }


def _validation_report(manifest: Mapping[str, Any]) -> str:
    validation = manifest["validation"]
    release = manifest["release"]
    source = manifest["source"]
    build_artifact = manifest["build_artifact"]
    lines = [
        "# Release binary security validation report",
        "",
        f"- Overall status: **{md_plain(validation['status'])}**",
        f"- Release tag: {md_code(release['tag'])}",
        f"- Release version: {md_code(release['version'])}",
        f"- Prerelease: {md_code(str(release['prerelease']).lower())}",
        f"- Source commit: {md_code(source['commit_sha'])}",
        f"- Source tree: {md_code(source['tree_sha'])}",
        f"- Workflow run ID / attempt: {md_code(manifest['workflow']['run_id'])} / {md_code(manifest['workflow']['run_attempt'])}",
        f"- Build artifact ID: {md_code(build_artifact.get('id'))}",
        f"- Build artifact digest: {md_code(build_artifact.get('digest'))}",
        f"- Build manifest SHA-256: {md_code(build_artifact.get('manifest_sha256'))}",
        f"- Validation completion: {md_code(validation.get('completion_timestamp'))}",
        f"- Evidence expires: {md_code(validation.get('evidence_expires_at'))}",
        f"- Maximum future publication evidence age: {md_code(validation.get('max_publication_age_seconds'))} seconds",
        "",
        "## Failure codes",
        "",
    ]
    failure_codes = validation.get("failure_codes") or []
    if failure_codes:
        lines.extend(f"- {md_code(code)}" for code in failure_codes)
    else:
        lines.append("- None")
    lines.extend(["", "## Eligibility evidence", ""])
    eligibility = manifest.get("eligibility", {})
    if eligibility:
        ci = eligibility.get("ci", {})
        codeql = eligibility.get("codeql", {})
        lines.extend(
            [
                f"- CI run: {md_code(ci.get('id'))} attempt {md_code(ci.get('run_attempt'))} conclusion {md_code(ci.get('conclusion'))}",
                f"- CI workflow: {md_code(ci.get('path'))} ({md_code(ci.get('workflow_id'))})",
                f"- CI mandatory jobs: {md_code(len(ci.get('jobs', [])))} observed; expected production push inventory",
                f"- CodeQL run: {md_code(codeql.get('run', {}).get('id'))} conclusion {md_code(codeql.get('run', {}).get('conclusion'))}",
                f"- CodeQL analysis: {md_code(codeql.get('analysis', {}).get('id'))} results={md_code(codeql.get('analysis', {}).get('results_count'))} rules={md_code(codeql.get('analysis', {}).get('rules_count'))}",
                "- CodeQL warning/error/notice counters are unavailable when null; they were not interpreted as zero.",
            ]
        )
    else:
        lines.append("- Not available due to earlier validation failure.")
    lines.extend(["", "## Archive and executable validation", ""])
    archive_rows = manifest.get("archive_validation", [])
    if archive_rows:
        for item in archive_rows:
            executable = item.get("executable", {})
            lines.append(
                f"- {md_code(item.get('target'))}: {md_code(item.get('status'))}; "
                f"archive {md_code(item.get('archive_name'))} size={md_code(item.get('archive_size'))} "
                f"sha256={md_code(item.get('archive_sha256'))}; members={md_code(item.get('member_count'))}; "
                f"executable={md_code(executable.get('name'))} format={md_code(executable.get('format'))} "
                f"arch={md_code(executable.get('architecture'))} go={md_code(executable.get('go_version'))} "
                f"vcs={md_code(executable.get('vcs_revision'))} modified={md_code(executable.get('vcs_modified'))}"
            )
    else:
        lines.append("- Not available due to earlier validation failure.")
    lines.extend(["", "## Binary vulnerability scan", ""])
    binary_scan = manifest.get("binary_scan") or {}
    if binary_scan.get("targets"):
        lines.extend(
            [
                f"- Scanner: {md_code(binary_scan.get('scanner_name'))} {md_code(binary_scan.get('scanner_version'))}",
                f"- Protocol: {md_code(binary_scan.get('protocol_version'))}",
                f"- Database: {md_code(binary_scan.get('database'))}",
                f"- Database modified: {md_code(binary_scan.get('database_last_modified'))}",
                f"- Overall binary scan status: {md_code(binary_scan.get('overall_status'))}",
                f"- Database validation: {md_code((binary_scan.get('database_validation') or {}).get('status'))}",
                "",
                "| Target | Status | Exit | Duration ms | Findings total (symbol/package/module) | Unique OSV IDs |",
                "|---|---|---:|---:|---|---|",
            ]
        )
        for target in binary_scan["targets"]:
            findings = target.get("findings", {})
            unique_ids = [safe_text(item, 80) for item in findings.get("unique_osv_ids", [])]
            if findings.get("unique_osv_ids_truncated"):
                unique_ids.append("... [truncated]")
            unique_text = ", ".join(unique_ids) if unique_ids else "none"
            lines.append(
                f"| {md_code(target.get('target'))} | {md_code(target.get('status'))} | "
                f"{md_code(target.get('exit_code'))} | {md_code(target.get('duration_ms'))} | "
                f"{md_code(findings.get('total', 0))} "
                f"({md_code(findings.get('symbol', 0))}/{md_code(findings.get('package', 0))}/{md_code(findings.get('module', 0))}) | "
                f"{md_code(unique_text)} |"
            )
        for db_message in (binary_scan.get("database_validation") or {}).get("errors", []):
            lines.append(f"- Database validation error: {md_plain(db_message)}")
        for target in binary_scan["targets"]:
            for message in target.get("validation_errors", []):
                lines.append(f"- {md_code(target.get('target'))} validation error: {md_plain(message)}")
            for message in target.get("failure_diagnostics", []):
                lines.append(f"- {md_code(target.get('target'))} diagnostic: {md_plain(message)}")
    else:
        lines.append("- Binary scanner did not run because earlier validation failed.")
    lines.extend(["", "## Validated prospective release assets", ""])
    assets = manifest.get("validated_assets", [])
    if assets:
        for asset in assets:
            lines.append(
                f"- {md_code(asset.get('name'))}: size={md_code(asset.get('size'))} sha256={md_code(asset.get('sha256'))}"
            )
    else:
        lines.append("- Not available due to earlier validation failure.")
    lines.extend(
        [
            "",
            "## Limitations and notes",
            "",
            "- Validation-only workflow: it does not create tags or releases, does not publish, and does not modify the legacy release workflow.",
            "- Binary findings do not establish source call-graph reachability; any validated binary finding at any level blocks validation.",
            "- govulncheck binary JSON has no terminal record; complete JSON parsing to EOF and process checks cannot eliminate every valid-prefix truncation risk.",
            "- The release version is verified from GoReleaser build metadata, archive names, checksums, and the build manifest; byte-string presence alone is not proof of runtime version.",
            "- Existing published v0.6.0 binaries are not remediated by this validation workflow.",
            "- The vulnerability database must be canonical vuln.go.dev and no older than seven days at validation completion; validation evidence expires 24 hours after completion.",
        ]
    )
    return "\n".join(lines) + "\n"


def write_validation_evidence(output_dir: Path, manifest: dict[str, Any]) -> None:
    output_dir.mkdir(parents=True, exist_ok=True)
    write_json(output_dir / "validation-manifest.json", manifest)
    report = _validation_report(manifest)
    write_text_bounded(output_dir / "report.md", report, MAX_MANIFEST_BYTES)
    total = 0
    for path in output_dir.rglob("*"):
        if path.is_file():
            total += path.stat().st_size
    if total > MAX_VALIDATION_OUTPUT_BYTES:
        raise ArchiveError("validation evidence exceeds report artifact size limit")


def _initial_validation_manifest(
    *,
    semver: SemVer,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
    expected_ci_run_id: int | None,
    expected_ci_run_attempt: int | None,
    expected_codeql_run_id: int | None,
    expected_codeql_analysis_id: int | None,
) -> dict[str, Any]:
    return {
        "schema_version": SCHEMA_VERSION,
        "kind": "aerolatch-release-validation-manifest",
        "repository": {"full_name": EXPECTED_REPOSITORY, "id": EXPECTED_REPOSITORY_ID},
        "release": {
            "tag": semver.tag,
            "version": semver.version,
            "prerelease": semver.is_prerelease,
            "title": semver.title,
            "make_latest": semver.make_latest,
        },
        "source": {
            "commit_sha": source_commit,
            "tree_sha": source_tree,
            "branch": "main",
            "ref": "refs/heads/main",
        },
        "workflow": {
            "run_id": run_id,
            "run_attempt": run_attempt,
            "workflow_path": WORKFLOW_PATH,
        },
        "expected_evidence": {
            "ci_run_id": expected_ci_run_id,
            "ci_run_attempt": expected_ci_run_attempt,
            "codeql_run_id": expected_codeql_run_id,
            "codeql_analysis_id": expected_codeql_analysis_id,
        },
        "build_artifact": {},
        "build_manifest": {},
        "eligibility": {},
        "archive_validation": [],
        "binary_scan": {},
        "validated_assets": [],
        "source_assets": [],
        "release_version_evidence": {
            "source": "GoReleaser metadata.json, archive names, checksums, and build manifest",
            "runtime_version_proof": False,
        },
        "validation": {
            "status": "FAIL",
            "failure_codes": [],
            "errors": [],
            "completion_timestamp": None,
            "evidence_expires_at": None,
            "max_publication_age_seconds": MAX_PUBLICATION_EVIDENCE_AGE_SECONDS,
            "validator_schema_version": SCHEMA_VERSION,
            "limits": {
                "outer_zip_bytes": MAX_OUTER_ZIP_BYTES,
                "outer_zip_extracted_bytes": MAX_OUTER_EXTRACTED_BYTES,
                "outer_zip_entries": MAX_OUTER_ENTRIES,
                "archive_bytes": MAX_ARCHIVE_BYTES,
                "archive_extracted_bytes": MAX_ARCHIVE_EXTRACTED_BYTES,
                "archive_members": MAX_ARCHIVE_MEMBERS,
                "executable_bytes": MAX_EXECUTABLE_BYTES,
                "other_member_bytes": MAX_OTHER_MEMBER_BYTES,
                "expansion_ratio": MAX_EXPANSION_RATIO,
                "total_extracted_release_bytes": MAX_TOTAL_EXTRACTED_RELEASE_BYTES,
                "checksums_bytes": MAX_CHECKSUMS_BYTES,
                "manifest_bytes": MAX_MANIFEST_BYTES,
                "scanner_stdout_bytes": MAX_SCANNER_STDOUT_BYTES,
                "scanner_stderr_bytes": MAX_SCANNER_STDERR_BYTES,
                "scanner_timeout_seconds": SCANNER_TIMEOUT_SECONDS,
                "database_max_age_seconds": MAX_DB_AGE_SECONDS,
                "validation_output_bytes": MAX_VALIDATION_OUTPUT_BYTES,
            },
        },
    }


def _outer_expected_specs(semver: SemVer) -> dict[str, dict[str, Any]]:
    names = archive_names(semver)
    specs: dict[str, dict[str, Any]] = {}
    for target in TARGET_OBJECTS:
        specs[names[target.stem]] = {"mode": 0o644, "max_size": MAX_ARCHIVE_BYTES}
    specs.update(
        {
            "checksums.txt": {"mode": 0o644, "max_size": MAX_CHECKSUMS_BYTES},
            "CHANGELOG.md": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
            "metadata.json": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
            "artifacts.json": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
            "config.yaml": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
            "build-manifest.json": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
        }
    )
    return specs


def _inner_expected_specs(source_assets: Sequence[Mapping[str, Any]], target: Target) -> dict[str, dict[str, Any]]:
    specs: dict[str, dict[str, Any]] = {}
    for asset in source_assets:
        specs[str(asset["path"])] = {"mode": 0o644, "max_size": MAX_OTHER_MEMBER_BYTES}
    specs[target.executable_name] = {"mode": 0o755, "max_size": MAX_EXECUTABLE_BYTES}
    return specs


def validate_release_artifact(
    *,
    client: Any,
    source_root: Path,
    output_dir: Path,
    version: str,
    source_commit: str,
    source_tree: str,
    build_artifact_id: int,
    build_artifact_digest: str,
    build_manifest_sha256: str,
    expected_ci_run_id: int,
    expected_ci_run_attempt: int,
    expected_codeql_run_id: int,
    expected_codeql_analysis_id: int,
    run_id: int,
    run_attempt: int,
    scanner: str = "govulncheck",
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> tuple[int, dict[str, Any]]:
    output_dir.mkdir(parents=True, exist_ok=True)
    semver = parse_semver(version)
    source_commit = _require_sha(source_commit, "source commit")
    source_tree = _require_sha(source_tree, "source tree")
    if not isinstance(build_artifact_digest, str):
        raise ArtifactError("build artifact digest must be a string")
    digest_match = re.fullmatch(r"(?:sha256:)?([0-9a-f]{64})", build_artifact_digest)
    if not digest_match:
        raise ArtifactError("build artifact digest must be 64 lowercase hex or sha256:<64 hex>")
    expected_artifact_sha = digest_match.group(1)
    if not SHA256_RE.fullmatch(build_manifest_sha256):
        raise ArtifactError("build manifest SHA-256 is invalid")
    if run_attempt != 1:
        raise EligibilityError("validation workflow run_attempt must be 1")
    manifest = _initial_validation_manifest(
        semver=semver,
        source_commit=source_commit,
        source_tree=source_tree,
        run_id=run_id,
        run_attempt=run_attempt,
        expected_ci_run_id=expected_ci_run_id,
        expected_ci_run_attempt=expected_ci_run_attempt,
        expected_codeql_run_id=expected_codeql_run_id,
        expected_codeql_analysis_id=expected_codeql_analysis_id,
    )
    failures: list[str] = []
    completion_time: dt.datetime | None = None

    def fail(code: str, message: str) -> None:
        if code not in failures:
            failures.append(code)
        manifest["validation"]["errors"].append(f"{code}: {safe_text(message, MAX_DIAGNOSTIC_CHARS)}")

    try:
        verify_git_checkout(source_root, source_commit, source_tree)
        source_assets = source_asset_hashes(source_root, source_commit, source_tree)
        manifest["source_assets"] = source_assets

        repo = verify_repository(client)
        main_ref = _require_mapping(client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/ref/heads/main"), "main ref")
        if main_ref.get("ref") != "refs/heads/main":
            raise EligibilityError("unexpected main ref identity")
        main_object = _require_mapping(main_ref.get("object"), "main ref object")
        if main_object.get("sha") != source_commit:
            raise EligibilityError("current main is not the validated source commit")
        commit = _require_mapping(
            client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/commits/{source_commit}"), "source commit"
        )
        if _require_mapping(commit.get("tree"), "source tree").get("sha") != source_tree:
            raise EligibilityError("source tree identity mismatch")
        eligibility = verify_eligibility(client, source_commit)
        ci = eligibility["ci"]
        codeql = eligibility["codeql"]
        if ci["id"] != expected_ci_run_id or ci["run_attempt"] != expected_ci_run_attempt:
            raise EligibilityError("CI evidence does not match preflight run identity")
        if codeql["run"]["id"] != expected_codeql_run_id:
            raise EligibilityError("CodeQL workflow run does not match preflight identity")
        if codeql["analysis"]["id"] != expected_codeql_analysis_id:
            raise EligibilityError("CodeQL analysis does not match preflight identity")
        manifest["eligibility"] = {"ci": ci, "codeql": codeql}
        verify_version_eligibility(client, semver)

        artifact_meta = _require_mapping(
            client.get_json(f"/repos/{EXPECTED_REPOSITORY}/actions/artifacts/{build_artifact_id}"),
            "artifact metadata",
        )
        if artifact_meta.get("id") != build_artifact_id:
            raise ArtifactError("artifact metadata id mismatch")
        if artifact_meta.get("name") != BUILD_ARTIFACT_NAME:
            raise ArtifactError("artifact name mismatch")
        if artifact_meta.get("expired") is not False:
            raise ArtifactError("build artifact is expired or expiration state is invalid")
        api_digest = artifact_meta.get("digest")
        if api_digest != f"sha256:{expected_artifact_sha}":
            raise ArtifactError("artifact API digest mismatch")
        if type(artifact_meta.get("size_in_bytes")) is not int or artifact_meta.get("size_in_bytes") <= 0:
            raise ArtifactError("artifact API size invalid")
        if artifact_meta.get("size_in_bytes", 0) > MAX_OUTER_ZIP_BYTES:
            raise ArtifactError("artifact API size exceeds limit")
        workflow_run = _require_mapping(artifact_meta.get("workflow_run"), "artifact workflow_run")
        if workflow_run.get("id") != run_id:
            raise ArtifactError("artifact belongs to a different workflow run")
        if workflow_run.get("repository_id") != EXPECTED_REPOSITORY_ID:
            raise ArtifactError("artifact repository identity mismatch")
        if workflow_run.get("head_repository_id") != EXPECTED_REPOSITORY_ID:
            raise ArtifactError("artifact head repository identity mismatch")
        if workflow_run.get("head_sha") != source_commit:
            raise ArtifactError("artifact belongs to a different source commit")
        if workflow_run.get("head_branch") != "main":
            raise ArtifactError("artifact belongs to a different branch")
        expires_at = parse_utc_timestamp(artifact_meta.get("expires_at"), "artifact expires_at", ArtifactError)
        if expires_at <= now_fn():
            raise ArtifactError("artifact is expired")
        manifest["build_artifact"] = {
            "id": build_artifact_id,
            "name": BUILD_ARTIFACT_NAME,
            "size_in_bytes": artifact_meta["size_in_bytes"],
            "digest": api_digest,
            "expires_at": format_timestamp(expires_at),
            "expired": False,
            "manifest_sha256": build_manifest_sha256,
        }

        with tempfile.TemporaryDirectory(prefix="release-security-") as tmp_root_text:
            tmp_root = Path(tmp_root_text)
            artifact_zip = tmp_root / "build-artifact.zip"
            downloaded_size, downloaded_sha = client.download_artifact(
                build_artifact_id, artifact_zip, max_bytes=MAX_OUTER_ZIP_BYTES
            )
            if downloaded_size != artifact_meta["size_in_bytes"]:
                raise ArtifactError("downloaded artifact size mismatch")
            if downloaded_sha != expected_artifact_sha:
                raise ArtifactError("downloaded artifact SHA-256 mismatch")
            manifest["build_artifact"]["downloaded_sha256"] = downloaded_sha

            outer_dir = tmp_root / "outer"
            outer_specs = _outer_expected_specs(semver)
            outer_meta = validate_and_extract_zip(
                artifact_zip,
                outer_dir,
                outer_specs,
                max_compressed_bytes=MAX_OUTER_ZIP_BYTES,
                max_extracted_bytes=MAX_OUTER_EXTRACTED_BYTES,
                max_entries=MAX_OUTER_ENTRIES,
                verify_sha256=expected_artifact_sha,
                allow_low_dos_attr=True,
            )
            outer_files = outer_dir / "files"
            manifest["build_manifest"] = {
                "name": "build-manifest.json",
                "size": (outer_files / "build-manifest.json").stat().st_size,
                "sha256": sha256_file(outer_files / "build-manifest.json", MAX_MANIFEST_BYTES)[1],
            }
            if manifest["build_manifest"]["sha256"] != build_manifest_sha256:
                raise ArtifactError("build-manifest.json SHA-256 does not match job binding")
            build_manifest_data = strict_json_loads(
                read_bounded_bytes(outer_files / "build-manifest.json", MAX_MANIFEST_BYTES).decode("utf-8"),
                ArtifactError,
            )
            _verify_build_manifest(
                build_manifest_data,
                semver=semver,
                source_commit=source_commit,
                source_tree=source_tree,
                source_assets=source_assets,
                outer_files=outer_files,
                expected_run_id=run_id,
            )
            metadata_data = strict_json_loads(
                read_bounded_bytes(outer_files / "metadata.json", MAX_MANIFEST_BYTES).decode("utf-8"),
                ArtifactError,
            )
            _verify_metadata_json(metadata_data, semver, source_commit)
            archive_metadata = build_manifest_data["archives"]
            artifacts_data = strict_json_loads(
                read_bounded_bytes(outer_files / "artifacts.json", MAX_MANIFEST_BYTES).decode("utf-8"),
                ArtifactError,
            )
            _verify_artifacts_json(artifacts_data, archive_metadata)
            _read_and_verify_checksums(outer_files / "checksums.txt", archive_metadata, semver)
            # Validate CHANGELOG/config hashes again through manifest binding.
            for key, filename in (("release_notes", "CHANGELOG.md"), ("config_yaml", "config.yaml")):
                size, sha = sha256_file(outer_files / filename, MAX_MANIFEST_BYTES)
                if build_manifest_data[key]["size"] != size or build_manifest_data[key]["sha256"] != sha:
                    raise ArtifactError(f"{filename} does not match build manifest")

            archive_rows: list[dict[str, Any]] = []
            executables: dict[str, tuple[Path, BuildInfo]] = {}
            total_extracted = 0
            validated_assets: list[dict[str, Any]] = []
            for target in TARGET_OBJECTS:
                archive_name = archive_names(semver)[target.stem]
                archive_path = outer_files / archive_name
                archive_spec = next(item for item in archive_metadata if item["name"] == archive_name)
                archive_size = archive_path.stat().st_size
                if archive_size != archive_spec["size"]:
                    raise ArchiveError(f"archive size mismatch for {safe_text(archive_name)}")
                archive_sha = sha256_file(archive_path, MAX_ARCHIVE_BYTES)[1]
                if archive_sha != archive_spec["sha256"]:
                    raise ArchiveError(f"archive SHA-256 mismatch for {safe_text(archive_name)}")
                inner_specs = _inner_expected_specs(source_assets, target)
                inner_dir = tmp_root / "archives" / target.stem
                if target.goos == "windows":
                    try:
                        inner_meta = validate_and_extract_zip(
                            archive_path,
                            inner_dir,
                            inner_specs,
                            max_compressed_bytes=MAX_ARCHIVE_BYTES,
                            max_extracted_bytes=MAX_ARCHIVE_EXTRACTED_BYTES,
                            max_entries=MAX_ARCHIVE_MEMBERS,
                            verify_sha256=archive_spec["sha256"],
                            allow_low_dos_attr=False,
                        )
                    except ArtifactError as exc:
                        raise ArchiveError(str(exc)) from exc
                else:
                    inner_meta = validate_and_extract_targz(
                        archive_path,
                        inner_dir,
                        inner_specs,
                        max_compressed_bytes=MAX_ARCHIVE_BYTES,
                        max_extracted_bytes=MAX_ARCHIVE_EXTRACTED_BYTES,
                        max_members=MAX_ARCHIVE_MEMBERS,
                        verify_sha256=archive_spec["sha256"],
                    )
                total_extracted += int(inner_meta["total_content_bytes"])
                if total_extracted > MAX_TOTAL_EXTRACTED_RELEASE_BYTES:
                    raise ArchiveError("total extracted release content exceeds limit")
                files_root = inner_dir / "files"
                member_map = {item["path"]: item for item in inner_meta["members"]}
                for asset in source_assets:
                    member = member_map.get(asset["path"])
                    if member is None:
                        raise ArchiveError(f"source asset missing from archive: {safe_text(asset['path'])}")
                    if member["size"] != asset["size"] or member["sha256"] != asset["sha256"]:
                        raise ArchiveError(f"source documentation/image hash mismatch: {safe_text(asset['path'])}")
                executable_path = files_root / target.executable_name
                if not executable_path.is_file() or executable_path.is_symlink():
                    raise ArchiveError(f"expected executable missing: {target.executable_name}")
                exe_member = member_map[target.executable_name]
                if exe_member["mode"] != "0755":
                    raise ArchiveError("executable member mode must be 0755")
                fmt = detect_executable_format(executable_path, target)
                build_info = read_go_build_info(executable_path, target)
                verify_build_info(
                    build_info,
                    source_commit=source_commit,
                    expected_go_version=build_manifest_data["toolchain"]["go_version"],
                )
                executables[target.stem] = (executable_path, build_info)
                archive_rows.append(
                    {
                        "target": target.label,
                        "goos": target.goos,
                        "goarch": target.goarch,
                        "status": "PASS",
                        "archive_name": archive_name,
                        "archive_size": archive_size,
                        "archive_sha256": archive_sha,
                        "member_count": len(inner_meta["members"]),
                        "archive_format": target.archive_format,
                        "members": inner_meta["members"],
                        "executable": {
                            "name": target.executable_name,
                            "path": target.executable_name,
                            "size": exe_member["size"],
                            "sha256": exe_member["sha256"],
                            "mode": exe_member["mode"],
                            "format": fmt["format"],
                            "architecture": fmt["architecture"],
                            "go_version": build_info.go_version,
                            "vcs_revision": build_info.settings.get("vcs.revision"),
                            "vcs_modified": build_info.settings.get("vcs.modified"),
                            "goos": build_info.settings.get("GOOS"),
                            "goarch": build_info.settings.get("GOARCH"),
                            "cgo_enabled": build_info.settings.get("CGO_ENABLED"),
                            "trimpath": build_info.settings.get("-trimpath"),
                        },
                        "checksums_verified": True,
                    }
                )
                validated_assets.append(
                    {"name": archive_name, "size": archive_size, "sha256": archive_sha, "kind": "archive"}
                )
            checksums_size, checksums_sha = sha256_file(outer_files / "checksums.txt", MAX_CHECKSUMS_BYTES)
            validated_assets.append(
                {"name": "checksums.txt", "size": checksums_size, "sha256": checksums_sha, "kind": "checksum"}
            )
            if len(validated_assets) != 7:
                raise ArchiveError("prospective release asset inventory must contain seven assets")
            manifest["archive_validation"] = archive_rows
            manifest["validated_assets"] = sorted(validated_assets, key=lambda item: item["name"])

            scan_results: list[TargetScanResult] = []
            for target in TARGET_OBJECTS:
                executable_path, build_info = executables[target.stem]
                result = run_target_scan(
                    scanner,
                    executable_path,
                    target,
                    output_dir,
                    build_info=build_info,
                )
                if result.target.stem != target.stem:
                    raise ProtocolError("scan result target does not match requested canonical target")
                scan_results.append(result)
            for target in TARGET_OBJECTS:
                if target.stem not in [item.target.stem for item in scan_results]:
                    raise ProtocolError(f"missing scan result for {target.label}")
            expected_order = [target.label for target in TARGET_OBJECTS]
            actual_order = [item.target.label for item in scan_results]
            if actual_order != expected_order:
                raise ProtocolError("scan target set/order mismatch")
            scanner_results = [_sanitized_scan_result(item) for item in scan_results]
            target_statuses = [item.status for item in scan_results]
            overall_scan_status = "PASS"
            db_values: list[str] = []
            db_configs_valid = True
            if any(status in ("FAIL_PROTOCOL", "FAIL_EXECUTION", "FAIL_DATABASE", "FAIL_VALIDATION") for status in target_statuses):
                overall_scan_status = "FAIL_DATABASE" if "FAIL_DATABASE" in target_statuses else "FAIL_EXECUTION" if "FAIL_EXECUTION" in target_statuses else "FAIL_PROTOCOL"
            elif any(status == "FAIL_BINARY_FINDINGS" for status in target_statuses):
                overall_scan_status = "FAIL_BINARY_FINDINGS"
            configs = [item.config for item in scan_results if item.config]
            for config in configs:
                if config.get("db") != CANONICAL_DATABASE:
                    db_configs_valid = False
                db_last_modified = config.get("db_last_modified")
                if isinstance(db_last_modified, str):
                    db_values.append(db_last_modified)
            db_validation: dict[str, Any] = {"status": "PASS", "errors": []}
            scanner_execution_or_protocol_failure = any(
                status in ("FAIL_PROTOCOL", "FAIL_EXECUTION", "FAIL_DATABASE") for status in target_statuses
            )
            if len(db_values) != 6:
                if scanner_execution_or_protocol_failure:
                    db_validation["status"] = "NOT_EVALUATED"
                    db_validation["errors"].append("database metadata unavailable because at least one scan failed")
                else:
                    db_configs_valid = False
                    db_validation["errors"].append("database metadata missing from one or more scanner streams")
            if len(set(db_values)) > 1:
                db_configs_valid = False
                db_validation["errors"].append("database modification timestamps differ across targets")
            final_scan_time = now_fn()
            if db_values:
                try:
                    parsed_db = parse_utc_timestamp(db_values[0], "db_last_modified", DatabaseFailure)
                except DatabaseFailure as exc:
                    db_configs_valid = False
                    db_validation["errors"].append(str(exc))
                else:
                    if parsed_db > final_scan_time:
                        db_configs_valid = False
                        db_validation["errors"].append("database modification timestamp is in the future")
                    if (final_scan_time - parsed_db).total_seconds() > MAX_DB_AGE_SECONDS:
                        db_configs_valid = False
                        db_validation["errors"].append("vulnerability database is older than seven days")
            if not db_configs_valid and not scanner_execution_or_protocol_failure:
                db_validation["status"] = "FAIL"
                if overall_scan_status == "PASS":
                    overall_scan_status = "FAIL_DATABASE"
                failures.append("FAIL_DATABASE")
            elif db_configs_valid and scanner_execution_or_protocol_failure and len(db_values) == 6:
                # Individual scan failure classification remains authoritative; DB metadata
                # was consistent/fresh where available.
                pass
            if len(set(db_values)) > 1 or (not db_configs_valid and not scanner_execution_or_protocol_failure):
                if "FAIL_DATABASE" not in failures and "FAIL_DATABASE" in target_statuses:
                    failures.append("FAIL_DATABASE")
            for status in target_statuses:
                if status in ("FAIL_PROTOCOL", "FAIL_EXECUTION", "FAIL_DATABASE", "FAIL_BINARY_FINDINGS"):
                    if status not in failures:
                        failures.append(status)
            manifest["binary_scan"] = {
                "scanner_name": "govulncheck",
                "scanner_version": GOVULNCHECK_VERSION,
                "protocol_version": GOVULNCHECK_PROTOCOL_VERSION,
                "database": CANONICAL_DATABASE,
                "database_last_modified": db_values[0] if len(set(db_values)) == 1 and db_values else None,
                "scan_mode": "binary",
                "scan_level": "symbol",
                "targets": scanner_results,
                "overall_status": overall_scan_status,
                "database_validation": db_validation,
                "terminal_marker_available": False,
                "valid_prefix_truncation_limitation": True,
            }
            if db_validation["status"] == "FAIL":
                for db_error in db_validation["errors"]:
                    if "FAIL_DATABASE" not in failures:
                        failures.append("FAIL_DATABASE")
                    manifest["validation"]["errors"].append(f"FAIL_DATABASE: {safe_text(db_error, MAX_DIAGNOSTIC_CHARS)}")
            if overall_scan_status != "PASS" and not any(code in failures for code in ("FAIL_PROTOCOL", "FAIL_EXECUTION", "FAIL_DATABASE", "FAIL_BINARY_FINDINGS")):
                failures.append(overall_scan_status)
            if overall_scan_status != "PASS":
                fail(overall_scan_status, "binary validation did not pass")
            manifest["release_version_evidence"] = {
                "source": "GoReleaser metadata.json, archive names, checksums, and build manifest",
                "metadata_tag": semver.tag,
                "metadata_version": semver.version,
                "metadata_commit": source_commit,
                "archive_names_match_version": True,
                "checksums_match_archives": True,
                "runtime_version_proof": False,
                "note": "Version is verified from non-executing build metadata; byte-string presence alone is not proof of runtime version.",
            }

        # Recheck current main and exact CI/CodeQL evidence immediately before successful completion.
        final_repo = verify_repository(client)
        if final_repo != repo:
            raise EligibilityError("repository identity changed during validation")
        final_main_ref = _require_mapping(
            client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/ref/heads/main"), "final main ref"
        )
        if final_main_ref.get("ref") != "refs/heads/main" or _require_mapping(
            final_main_ref.get("object"), "final main object"
        ).get("sha") != source_commit:
            raise EligibilityError("current main changed during validation")
        final_commit = _require_mapping(
            client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/commits/{source_commit}"), "final source commit"
        )
        if _require_mapping(final_commit.get("tree"), "final source tree").get("sha") != source_tree:
            raise EligibilityError("source tree changed during validation")
        final_eligibility = verify_eligibility(client, source_commit)
        if final_eligibility["ci"]["id"] != expected_ci_run_id or final_eligibility["ci"]["run_attempt"] != expected_ci_run_attempt:
            raise EligibilityError("CI evidence changed during validation")
        if final_eligibility["codeql"]["run"]["id"] != expected_codeql_run_id:
            raise EligibilityError("CodeQL run evidence changed during validation")
        if final_eligibility["codeql"]["analysis"]["id"] != expected_codeql_analysis_id:
            raise EligibilityError("CodeQL analysis evidence changed during validation")
        if final_eligibility != manifest.get("eligibility"):
            raise EligibilityError("eligibility evidence changed during validation")
        verify_version_eligibility(client, semver)
        completion_time = now_fn()
        if (
            not scanner_execution_or_protocol_failure
            and len(db_values) == 6
            and len(set(db_values)) == 1
            and db_validation["status"] != "FAIL"
        ):
            try:
                parsed_db_completion = parse_utc_timestamp(db_values[0], "db_last_modified", DatabaseFailure)
            except DatabaseFailure:
                pass
            else:
                completion_db_issue = None
                if parsed_db_completion > completion_time:
                    completion_db_issue = "database modification timestamp is in the future at validation completion"
                elif (completion_time - parsed_db_completion).total_seconds() > MAX_DB_AGE_SECONDS:
                    completion_db_issue = "vulnerability database is older than seven days at validation completion"
                if completion_db_issue is not None:
                    db_validation["status"] = "FAIL"
                    db_validation["errors"].append(completion_db_issue)
                    if manifest["binary_scan"]["overall_status"] == "PASS":
                        manifest["binary_scan"]["overall_status"] = "FAIL_DATABASE"
                    if "FAIL_DATABASE" not in failures:
                        failures.append("FAIL_DATABASE")
                    manifest["validation"]["errors"].append(
                        f"FAIL_DATABASE: {safe_text(completion_db_issue, MAX_DIAGNOSTIC_CHARS)}"
                    )
    except ReleaseSecurityError as exc:
        fail(exc.failure_code, str(exc))
    except Exception as exc:  # fail closed for unexpected parser/internal errors
        fail("FAIL_VALIDATION", f"unexpected validation error: {safe_text(exc)}")
    finally:
        completion = completion_time if completion_time is not None else now_fn()
        manifest["validation"]["completion_timestamp"] = format_timestamp(completion)
        manifest["validation"]["evidence_expires_at"] = format_timestamp(
            completion + dt.timedelta(seconds=MAX_PUBLICATION_EVIDENCE_AGE_SECONDS)
        )
        manifest["validation"]["failure_codes"] = sorted(set(failures))
        manifest["validation"]["status"] = "PASS" if not failures else "FAIL"
    write_validation_evidence(output_dir, manifest)
    if manifest["validation"]["status"] != "PASS":
        print(
            f"ERROR [release-security] validation failed: status=FAIL failure_codes={','.join(manifest['validation']['failure_codes'])}"
        )
        return 1, manifest
    print(
        f"Release validation passed: version={semver.tag} source={source_commit} "
        f"build_artifact_id={build_artifact_id} targets=6 overall=PASS"
    )
    return 0, manifest


def _verify_build_manifest(
    manifest: Any,
    *,
    semver: SemVer,
    source_commit: str,
    source_tree: str,
    source_assets: Sequence[Mapping[str, Any]],
    outer_files: Path,
    expected_run_id: int,
) -> None:
    if not isinstance(manifest, dict):
        raise ArtifactError("build manifest must be an object")
    if manifest.get("schema_version") != SCHEMA_VERSION or manifest.get("kind") != "aerolatch-release-build-manifest":
        raise ArtifactError("unexpected build manifest schema/kind")
    if manifest.get("repository") != {"full_name": EXPECTED_REPOSITORY, "id": EXPECTED_REPOSITORY_ID}:
        raise ArtifactError("build manifest repository mismatch")
    release = manifest.get("release")
    if not isinstance(release, dict):
        raise ArtifactError("build manifest release missing")
    if (
        release.get("tag") != semver.tag
        or release.get("version") != semver.version
        or release.get("prerelease") is not semver.is_prerelease
        or release.get("title") != semver.title
        or release.get("make_latest") is not semver.make_latest
    ):
        raise ArtifactError("build manifest release metadata mismatch")
    if manifest.get("source") != {
        "commit_sha": source_commit,
        "tree_sha": source_tree,
        "branch": "main",
        "ref": "refs/heads/main",
    }:
        raise ArtifactError("build manifest source identity mismatch")
    workflow = manifest.get("workflow")
    if (
        not isinstance(workflow, dict)
        or workflow.get("workflow_path") != WORKFLOW_PATH
        or workflow.get("run_attempt") != 1
        or workflow.get("run_id") != expected_run_id
    ):
        raise ArtifactError("build manifest workflow binding mismatch")
    toolchain = manifest.get("toolchain")
    if not isinstance(toolchain, dict):
        raise ArtifactError("build manifest toolchain missing")
    go_version = toolchain.get("go_version")
    if not isinstance(go_version, str) or not GO_VERSION_RE.fullmatch(go_version):
        raise ArtifactError("build manifest Go version invalid")
    if (
        toolchain.get("gotoolchain") != "local"
        or toolchain.get("goreleaser_version") != GORELEASER_VERSION
        or toolchain.get("cgo_enabled") != "0"
    ):
        raise ArtifactError("build manifest toolchain metadata mismatch")
    build = manifest.get("build")
    if build != {
        "command": "goreleaser release --clean --skip=publish",
        "local_tag_created": True,
        "local_tag_pushed": False,
    }:
        raise ArtifactError("build manifest build provenance mismatch")
    if manifest.get("source_assets") != list(source_assets):
        raise ArtifactError("build manifest source asset hashes do not match exact source commit")
    archives = manifest.get("archives")
    if not isinstance(archives, list) or len(archives) != 6:
        raise ArtifactError("build manifest archive inventory mismatch")
    names = archive_names(semver)
    expected_names = set(names.values())
    observed_names: set[str] = set()
    for archive in archives:
        if not isinstance(archive, dict):
            raise ArtifactError("malformed build manifest archive entry")
        name = archive.get("name")
        if not isinstance(name, str) or name in observed_names:
            raise ArtifactError("duplicate/malformed build manifest archive name")
        observed_names.add(name)
        target = next((target for target in TARGET_OBJECTS if names[target.stem] == name), None)
        if target is None:
            raise ArtifactError("unexpected build manifest archive name")
        if (
            archive.get("format") != target.archive_format
            or archive.get("goos") != target.goos
            or archive.get("goarch") != target.goarch
            or archive.get("executable_name") != target.executable_name
            or type(archive.get("size")) is not int
            or not isinstance(archive.get("sha256"), str)
            or not SHA256_RE.fullmatch(archive["sha256"])
        ):
            raise ArtifactError(f"build manifest archive metadata mismatch: {safe_text(name)}")
    if observed_names != expected_names:
        raise ArtifactError("build manifest archive set mismatch")
    for key, expected_name, max_size in (
        ("checksums_txt", "checksums.txt", MAX_CHECKSUMS_BYTES),
        ("release_notes", "CHANGELOG.md", MAX_MANIFEST_BYTES),
        ("metadata_json", "metadata.json", MAX_MANIFEST_BYTES),
        ("artifacts_json", "artifacts.json", MAX_MANIFEST_BYTES),
        ("config_yaml", "config.yaml", MAX_MANIFEST_BYTES),
    ):
        entry = manifest.get(key)
        if not isinstance(entry, dict) or entry.get("name") != expected_name:
            raise ArtifactError(f"build manifest {key} metadata missing")
        actual_size, actual_sha = sha256_file(outer_files / expected_name, max_size)
        if entry.get("size") != actual_size or entry.get("sha256") != actual_sha:
            raise ArtifactError(f"build manifest {key} hash mismatch")
    if type(manifest.get("workflow", {}).get("run_id")) is not int:
        raise ArtifactError("build manifest run_id invalid")


# ---------------------------------------------------------------------------
# Preflight command and CLI
# ---------------------------------------------------------------------------


def run_preflight(
    *,
    client: Any,
    version: str,
    env: Mapping[str, str],
    source_root: Path | None = None,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> dict[str, Any]:
    semver, source_commit, source_tree, context = verify_dispatch_context(env, client, version)
    if source_root is not None:
        verify_git_checkout(source_root, source_commit, source_tree)
    release_check = verify_version_eligibility(client, semver)
    eligibility = verify_eligibility(client, source_commit)
    result = {
        "schema_version": SCHEMA_VERSION,
        "kind": "aerolatch-release-preflight",
        "repository": context["repository"],
        "release": {
            "tag": semver.tag,
            "version": semver.version,
            "prerelease": semver.is_prerelease,
            "title": semver.title,
            "make_latest": semver.make_latest,
            "release_check": release_check,
        },
        "source": {
            "commit_sha": source_commit,
            "tree_sha": source_tree,
            "branch": "main",
            "ref": "refs/heads/main",
        },
        "workflow": context["workflow"],
        "eligibility": eligibility,
        "checked_at": format_timestamp(now_fn()),
    }
    return result


def _build_client_from_env() -> GitHubClient:
    token = os.environ.get("GITHUB_TOKEN") or os.environ.get("GH_TOKEN") or ""
    return GitHubClient(token=token)


def _parse_int(value: str | None, name: str, *, required: bool = True) -> int | None:
    if value is None or value == "":
        if required:
            raise InputError(f"{name} is required")
        return None
    if not value.isdigit() or int(value) <= 0:
        raise InputError(f"{name} must be a positive integer")
    return int(value)


def _parse_bool_text(value: str, name: str) -> bool:
    if value == "true":
        return True
    if value == "false":
        return False
    raise InputError(f"{name} must be true or false")


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    preflight = subparsers.add_parser("preflight", help="validate dispatch context and production evidence")
    preflight.add_argument("--version", required=True)
    preflight.add_argument("--source-root", default=None)
    preflight.add_argument("--output", required=True)
    preflight.add_argument("--github-output", default=None)

    build = subparsers.add_parser("create-build-manifest", help="stage build artifact and manifest")
    build.add_argument("--tag", required=True)
    build.add_argument("--source-commit", required=True)
    build.add_argument("--source-tree", required=True)
    build.add_argument("--run-id", required=True)
    build.add_argument("--run-attempt", required=True)
    build.add_argument("--go-version", required=True)
    build.add_argument("--goreleaser-version", required=True)
    build.add_argument("--source-root", required=True)
    build.add_argument("--dist-dir", required=True)
    build.add_argument("--stage-dir", required=True)
    build.add_argument("--github-output", default=None)

    validate = subparsers.add_parser("validate", help="validate build artifact, archives, and exact binaries")
    validate.add_argument("--version", required=True)
    validate.add_argument("--source-commit", required=True)
    validate.add_argument("--source-tree", required=True)
    validate.add_argument("--build-artifact-id", required=True)
    validate.add_argument("--build-artifact-digest", required=True)
    validate.add_argument("--build-manifest-sha256", required=True)
    validate.add_argument("--expected-ci-run-id", required=True)
    validate.add_argument("--expected-ci-run-attempt", required=True)
    validate.add_argument("--expected-codeql-run-id", required=True)
    validate.add_argument("--expected-codeql-analysis-id", required=True)
    validate.add_argument("--run-id", default=os.environ.get("GITHUB_RUN_ID"))
    validate.add_argument("--run-attempt", default=os.environ.get("GITHUB_RUN_ATTEMPT"))
    validate.add_argument("--source-root", required=True)
    validate.add_argument("--output-dir", required=True)
    validate.add_argument("--scanner", default="govulncheck")

    args = parser.parse_args(argv)
    try:
        if args.command == "preflight":
            client = _build_client_from_env()
            result = run_preflight(
                client=client,
                version=args.version,
                env=os.environ,
                source_root=Path(args.source_root).resolve() if args.source_root else None,
            )
            output_path = Path(args.output).resolve()
            write_json(output_path, result)
            append_github_output(
                {
                    "release_tag": result["release"]["tag"],
                    "release_version": result["release"]["version"],
                    "prerelease": result["release"]["prerelease"],
                    "source_commit": result["source"]["commit_sha"],
                    "source_tree": result["source"]["tree_sha"],
                    "ci_run_id": result["eligibility"]["ci"]["id"],
                    "ci_run_attempt": result["eligibility"]["ci"]["run_attempt"],
                    "codeql_run_id": result["eligibility"]["codeql"]["run"]["id"],
                    "codeql_run_attempt": result["eligibility"]["codeql"]["run"]["run_attempt"],
                    "codeql_analysis_id": result["eligibility"]["codeql"]["analysis"]["id"],
                },
                args.github_output,
            )
            print(
                f"Release preflight passed: version={result['release']['tag']} source={result['source']['commit_sha']} "
                f"ci_run={result['eligibility']['ci']['id']} codeql_run={result['eligibility']['codeql']['run']['id']}"
            )
            return 0
        if args.command == "create-build-manifest":
            run_id = _parse_int(args.run_id, "run-id")
            run_attempt = _parse_int(args.run_attempt, "run-attempt")
            result = create_build_manifest(
                source_root=Path(args.source_root).resolve(),
                dist_dir=Path(args.dist_dir).resolve(),
                stage_dir=Path(args.stage_dir).resolve(),
                tag=args.tag,
                source_commit=args.source_commit,
                source_tree=args.source_tree,
                run_id=int(run_id),
                run_attempt=int(run_attempt),
                go_version=args.go_version,
                goreleaser_version=args.goreleaser_version,
                github_output=args.github_output,
            )
            print(f"Build manifest created: sha256={result['manifest_sha256']}")
            return 0
        if args.command == "validate":
            output_dir: Path | None = None
            run_id = None
            run_attempt = None
            build_artifact_id = None
            expected_ci_run_id = None
            expected_ci_run_attempt = None
            expected_codeql_run_id = None
            expected_codeql_analysis_id = None
            try:
                output_dir = Path(args.output_dir).resolve()
                run_id = _parse_int(args.run_id, "run-id")
                run_attempt = _parse_int(args.run_attempt, "run-attempt")
                build_artifact_id = _parse_int(args.build_artifact_id, "build-artifact-id")
                expected_ci_run_id = _parse_int(args.expected_ci_run_id, "expected-ci-run-id")
                expected_ci_run_attempt = _parse_int(args.expected_ci_run_attempt, "expected-ci-run-attempt")
                expected_codeql_run_id = _parse_int(args.expected_codeql_run_id, "expected-codeql-run-id")
                expected_codeql_analysis_id = _parse_int(
                    args.expected_codeql_analysis_id, "expected-codeql-analysis-id"
                )
                client = _build_client_from_env()
                code, _manifest = validate_release_artifact(
                    client=client,
                    source_root=Path(args.source_root).resolve(),
                    output_dir=output_dir,
                    version=args.version,
                    source_commit=args.source_commit,
                    source_tree=args.source_tree,
                    build_artifact_id=int(build_artifact_id),
                    build_artifact_digest=args.build_artifact_digest,
                    build_manifest_sha256=args.build_manifest_sha256,
                    expected_ci_run_id=int(expected_ci_run_id),
                    expected_ci_run_attempt=int(expected_ci_run_attempt),
                    expected_codeql_run_id=int(expected_codeql_run_id),
                    expected_codeql_analysis_id=int(expected_codeql_analysis_id),
                    run_id=int(run_id),
                    run_attempt=int(run_attempt),
                    scanner=args.scanner,
                )
            except Exception as exc:
                # Ensure mandatory failure evidence exists even for argument-level errors.
                semver = None
                with contextlib.suppress(Exception):
                    semver = parse_semver(args.version)
                if semver is None:
                    semver = SemVer("v0.0.0", 0, 0, 0)
                fallback = _initial_validation_manifest(
                    semver=semver,
                    source_commit=args.source_commit if SHA_RE.fullmatch(args.source_commit) else "0" * 40,
                    source_tree=args.source_tree if SHA_RE.fullmatch(args.source_tree) else "0" * 40,
                    run_id=int(run_id or 0),
                    run_attempt=int(run_attempt or 0),
                    expected_ci_run_id=int(expected_ci_run_id) if expected_ci_run_id else None,
                    expected_ci_run_attempt=int(expected_ci_run_attempt) if expected_ci_run_attempt else None,
                    expected_codeql_run_id=int(expected_codeql_run_id) if expected_codeql_run_id else None,
                    expected_codeql_analysis_id=int(expected_codeql_analysis_id) if expected_codeql_analysis_id else None,
                )
                code_name = getattr(exc, "failure_code", "FAIL_VALIDATION")
                fallback["validation"]["failure_codes"] = [code_name]
                fallback["validation"]["errors"] = [f"{code_name}: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}"]
                fallback["validation"]["status"] = "FAIL"
                completion = utcnow()
                fallback["validation"]["completion_timestamp"] = format_timestamp(completion)
                fallback["validation"]["evidence_expires_at"] = format_timestamp(
                    completion + dt.timedelta(seconds=MAX_PUBLICATION_EVIDENCE_AGE_SECONDS)
                )
                if output_dir is not None:
                    with contextlib.suppress(Exception):
                        write_validation_evidence(output_dir, fallback)
                print(
                    f"ERROR [release-security] validation failed: status=FAIL failure_codes={code_name}: "
                    f"{safe_text(exc, MAX_DIAGNOSTIC_CHARS)}"
                )
                return 1
            return int(code)
    except ReleaseSecurityError as exc:
        print(f"ERROR [release-security] {exc.failure_code}: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}", file=sys.stderr)
        return 1
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        print(f"ERROR [release-security] unexpected error: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}", file=sys.stderr)
        return 1
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
