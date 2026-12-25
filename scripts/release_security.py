#!/usr/bin/env python3
"""Build-once release binary security validation and protected publication support.

This script is intentionally stdlib-only. It implements deterministic preflight,
build-manifest, archive/executable validation, binary-mode govulncheck protocol
validation, retained evidence and sanitized summaries, canonical publication
binding preparation, and a guarded publication state machine used by the manual
release workflow. Publication is manual-dispatch only on main with protected
release-publish environment approval and committed activation and
environment-identity guards.
"""

from __future__ import annotations

import argparse
import contextlib
import dataclasses
import datetime as dt
import functools
import hashlib
import html
import http.client
import io
import json
import os
import re
import secrets
import shutil
import signal
import ssl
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
GORELEASER_BUILD_COMMAND = (
    "goreleaser release --clean --skip=publish "
    "--release-footer-tmpl .github/release-footer.md.tmpl"
)
GOVULNCHECK_VERSION = "v1.11.0"
GOVULNCHECK_PROTOCOL_VERSION = "v1.0.0"
CANONICAL_DATABASE = "https://vuln.go.dev"
CANONICAL_DATABASE_METADATA_URL = "https://vuln.go.dev/index/db.json"
DATABASE_METADATA_NONCE_PARAM = "nonce"
DATABASE_METADATA_TIMEOUT_SECONDS = 10.0
MAX_DATABASE_METADATA_BYTES = 1024
DEFAULT_VALIDATION_OUTPUT_DIR_NAME = "release-validation"
BUILD_ARTIFACT_NAME = "release-build"
VALIDATION_ARTIFACT_NAME = "release-validation"
PREFLIGHT_ARTIFACT_NAME = "release-preflight"
PREFLIGHT_EVIDENCE_FILENAME = "release-preflight.json"
PUBLICATION_ENVIRONMENT_NAME = "release-publish"
PUBLICATION_ENVIRONMENT_ID: int | None = 31557730650
PUBLICATION_REVIEWER_LOGIN = "loxley"
PUBLICATION_REVIEWER_ID = 837283
PUBLICATION_REVIEWER_TYPE = "User"
PUBLICATION_ACTIVATION_ENABLED = True
PUBLICATION_BINDING_KIND = "aerolatch-release-publication-binding"
PUBLICATION_ASSET_COUNT = 7
PUBLICATION_API_HOST = "api.github.com"
PUBLICATION_UPLOAD_HOST = "uploads.github.com"
MAX_PREFLIGHT_ARTIFACT_BYTES = 2 * 1024 * 1024
MAX_PUBLICATION_API_RESPONSE_BYTES = 2 * 1024 * 1024
MAX_UPLOAD_URL_CHARS = 2048
DATABASE_AGE_WARNING_SECONDS = 7 * 24 * 60 * 60
DATABASE_AGE_WARNING_MESSAGE = (
    "vulnerability database metadata is older than seven days (warning only; "
    "scanner/live canonical metadata consistency is authoritative)"
)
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
MAX_PUBLICATION_BINDING_BYTES = MAX_MANIFEST_BYTES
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

EXPECTED_SOURCE_FILES = (
    "README.md",
    "LICENSE",
    "NOTICE",
    "THIRD_PARTY_NOTICES.md",
    "aerolatch-nearby-tui.png",
    "aerolatch-tui.png",
)
CI_REQUIRED_SUCCESS_JOBS = frozenset(
    {
        "Go version policy",
        "Formatting, tests, coverage, and race",
        "Security and static analysis",
        "Test (ubuntu-latest, Go stable)",
        "Test (macos-26-intel, Go stable)",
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

    def __init__(self, message: str, *, status_code: int | None = None) -> None:
        super().__init__(message)
        self.status_code = status_code


class AmbiguousMutationError(ApiError):
    failure_code = "FAIL_AMBIGUOUS_MUTATION"


class ActivationError(ReleaseSecurityError):
    failure_code = "FAIL_ACTIVATION"


class EnvironmentGateError(ReleaseSecurityError):
    failure_code = "FAIL_ENVIRONMENT"


class PublicationEligibilityError(ReleaseSecurityError):
    failure_code = "FAIL_PUBLICATION_ELIGIBILITY"


class PublicationStateError(ReleaseSecurityError):
    failure_code = "FAIL_PUBLICATION"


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


class _RejectRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise ApiError(f"redirect rejected for mutation or upload: HTTP {code}", status_code=code)


class GitHubClient:
    """Minimal GitHub REST client with strict response bounds and trusted mutation endpoints."""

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
        self._json_opener = urllib.request.build_opener(_StripAuthOnCrossHostRedirect())
        self._download_opener = urllib.request.build_opener(_StripAuthOnCrossHostRedirect())
        self._mutation_opener = urllib.request.build_opener(_RejectRedirectHandler())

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

    def _trusted_api_url(self, path: str) -> str:
        if not path.startswith("/") or path.startswith("//"):
            raise ApiError("API path must be a single-slash repository path")
        if any(token in path for token in ("..", "\\", "\x00", "\r", "\n")):
            raise ApiError("API path contains unsafe characters")
        if not path.startswith(f"/repos/{EXPECTED_REPOSITORY}/"):
            raise ApiError("API path is outside the explicitly trusted repository")
        parsed = urllib.parse.urlparse(self.api_url)
        if (
            parsed.scheme != "https"
            or parsed.hostname != PUBLICATION_API_HOST
            or parsed.port is not None
            or parsed.username is not None
            or parsed.password is not None
            or parsed.path not in ("", "/")
            or parsed.query
            or parsed.fragment
        ):
            raise ApiError("untrusted GitHub API base URL for publication mutation")
        return f"https://{PUBLICATION_API_HOST}{path}"

    def _request_json(
        self,
        method: str,
        path: str,
        payload: Mapping[str, Any] | None = None,
        *,
        expected_status: tuple[int, ...] = (200,),
        allow_not_found: bool = False,
        max_bytes: int = MAX_PUBLICATION_API_RESPONSE_BYTES,
    ) -> Any:
        url = self._trusted_api_url(path)
        data: bytes | None = None
        headers = self._headers()
        if payload is not None:
            data = json.dumps(payload, sort_keys=True, separators=(",", ":")).encode("utf-8")
            headers["Content-Type"] = "application/json"
        request = urllib.request.Request(url, data=data, headers=headers, method=method)
        opener = self._json_opener if method == "GET" else self._mutation_opener
        try:
            with opener.open(request, timeout=self.timeout) as response:
                status = getattr(response, "status", 200)
                if status not in expected_status:
                    raise ApiError(f"unexpected GitHub API status {status} for {safe_text(path)}", status_code=status)
                raw = response.read(max_bytes + 1)
                if len(raw) > max_bytes:
                    raise ApiError(f"GitHub API response exceeded limit: {safe_text(path)}")
        except ApiError:
            raise
        except urllib.error.HTTPError as exc:
            if exc.code == 404 and allow_not_found:
                with contextlib.suppress(Exception):
                    exc.read(1024)
                return None
            detail = ""
            with contextlib.suppress(Exception):
                detail = safe_text(exc.read(1024).decode("utf-8", errors="replace"), MAX_DIAGNOSTIC_CHARS)
            raise ApiError(
                f"GitHub API {exc.code} for {safe_text(path)}: {detail}", status_code=exc.code
            ) from exc
        except (urllib.error.URLError, TimeoutError, OSError) as exc:
            if method == "GET":
                raise ApiError(f"GitHub API request failed for {safe_text(path)}: {safe_text(exc)}") from exc
            raise AmbiguousMutationError(
                f"GitHub API mutation outcome ambiguous for {safe_text(path)}: {safe_text(exc)}"
            ) from exc
        try:
            text = raw.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise ApiError(f"GitHub API response is not UTF-8 for {safe_text(path)}") from exc
        return strict_json_loads(text, ApiError)

    def get_environment(self, name: str) -> Any:
        return self._request_json(
            "GET", f"/repos/{EXPECTED_REPOSITORY}/environments/{urllib.parse.quote(name, safe='')}"
        )

    def list_environment_branch_policies(self, name: str) -> Any:
        return self._request_json(
            "GET",
            f"/repos/{EXPECTED_REPOSITORY}/environments/{urllib.parse.quote(name, safe='')}/deployment-branch-policies",
        )

    def get_run_approvals(self, run_id: int) -> Any:
        return self._request_json("GET", f"/repos/{EXPECTED_REPOSITORY}/actions/runs/{run_id}/approvals")

    def create_tag_ref(self, tag: str, sha: str) -> Any:
        result = self._request_json(
            "POST",
            f"/repos/{EXPECTED_REPOSITORY}/git/refs",
            {"ref": f"refs/tags/{tag}", "sha": sha},
            expected_status=(201,),
        )
        return _require_mapping(result, "created tag ref", ApiError)

    def create_release(self, payload: Mapping[str, Any]) -> Any:
        result = self._request_json(
            "POST",
            f"/repos/{EXPECTED_REPOSITORY}/releases",
            payload,
            expected_status=(201,),
        )
        return _require_mapping(result, "created release", ApiError)

    def update_release(self, release_id: int, payload: Mapping[str, Any]) -> Any:
        result = self._request_json(
            "PATCH",
            f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}",
            payload,
            expected_status=(200,),
        )
        return _require_mapping(result, "updated release", ApiError)

    def upload_release_asset(
        self,
        upload_url: str,
        release_id: int,
        name: str,
        data: bytes,
        content_type: str,
    ) -> Any:
        safe_url = validate_release_upload_url(upload_url, release_id)
        safe_url = f"{safe_url}?name={urllib.parse.quote(name, safe='')}"
        headers = self._headers()
        headers["Content-Type"] = content_type
        headers["Content-Length"] = str(len(data))
        request = urllib.request.Request(safe_url, data=data, headers=headers, method="POST")
        try:
            with self._mutation_opener.open(request, timeout=self.timeout) as response:
                status = getattr(response, "status", 0)
                if status != 201:
                    raise ApiError(f"unexpected release asset upload status {status}", status_code=status)
                raw = response.read(MAX_PUBLICATION_API_RESPONSE_BYTES + 1)
                if len(raw) > MAX_PUBLICATION_API_RESPONSE_BYTES:
                    raise ApiError("release asset upload response exceeded limit")
        except ApiError:
            raise
        except urllib.error.HTTPError as exc:
            detail = ""
            with contextlib.suppress(Exception):
                detail = safe_text(exc.read(1024).decode("utf-8", errors="replace"), MAX_DIAGNOSTIC_CHARS)
            raise ApiError(
                f"release asset upload HTTP {exc.code}: {detail}", status_code=exc.code
            ) from exc
        except (urllib.error.URLError, TimeoutError, OSError) as exc:
            raise AmbiguousMutationError(
                f"release asset upload outcome ambiguous for {safe_text(name)}: {safe_text(exc)}"
            ) from exc
        try:
            parsed = strict_json_loads(raw.decode("utf-8"), ApiError)
        except UnicodeDecodeError as exc:
            raise ApiError("release asset upload response is not UTF-8") from exc
        return _require_mapping(parsed, "release asset upload response", ApiError)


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


class _RejectDatabaseMetadataRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise DatabaseFailure(f"canonical vulnerability database metadata redirect rejected: HTTP {code}")


def canonical_database_metadata_request_url(nonce: str) -> str:
    if not isinstance(nonce, str) or not re.fullmatch(r"[A-Za-z0-9_-]{1,128}", nonce):
        raise DatabaseFailure("canonical vulnerability database metadata nonce is invalid")
    parsed = urllib.parse.urlsplit(CANONICAL_DATABASE_METADATA_URL)
    if (
        parsed.scheme != "https"
        or parsed.hostname != "vuln.go.dev"
        or parsed.port not in (None, 443)
        or parsed.username is not None
        or parsed.password is not None
        or parsed.path != "/index/db.json"
        or parsed.query
        or parsed.fragment
    ):
        raise DatabaseFailure("canonical vulnerability database metadata URL is invalid")
    return urllib.parse.urlunsplit(
        (
            parsed.scheme,
            parsed.netloc,
            parsed.path,
            urllib.parse.urlencode({DATABASE_METADATA_NONCE_PARAM: nonce}),
            "",
        )
    )


def _sanitize_database_metadata_error(exc: object, request_url: str, nonce: str) -> str:
    message = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
    message = message.replace(request_url, CANONICAL_DATABASE_METADATA_URL)
    if nonce:
        message = message.replace(nonce, "[redacted-nonce]")
    return message


def fetch_canonical_database_metadata(
    *,
    now_fn: Callable[[], dt.datetime] = utcnow,
    nonce_fn: Callable[[], str] = lambda: secrets.token_hex(16),
    opener: Any | None = None,
) -> dict[str, Any]:
    """Fetch strict canonical vuln.go.dev metadata with cache-bypassing requests.

    vuln.go.dev is served through GCS/CDN caching that may advertise
    ``Cache-Control: public, max-age=3600``. To avoid observing a cached
    object, every request sends ``Cache-Control: no-cache, no-store`` and
    ``Pragma: no-cache`` and adds a unique nonce query parameter. The nonce is
    ephemeral and is never treated as part of canonical database identity.
    Transport uses HTTPS with certificate verification, rejects redirects and
    non-200 responses, sends no credentials, and bounds timeout/response size.
    """
    nonce = nonce_fn()
    request_url = canonical_database_metadata_request_url(nonce)
    headers = {
        "Accept": "application/json",
        "Cache-Control": "no-cache, no-store",
        "Pragma": "no-cache",
        "User-Agent": "aerolatch-release-security",
    }
    request = urllib.request.Request(request_url, headers=headers, method="GET")
    if opener is None:
        opener = urllib.request.build_opener(
            urllib.request.HTTPSHandler(context=ssl.create_default_context()),
            _RejectDatabaseMetadataRedirectHandler(),
        )
    try:
        with opener.open(request, timeout=DATABASE_METADATA_TIMEOUT_SECONDS) as response:
            status = getattr(response, "status", None)
            if status is None:
                getcode = getattr(response, "getcode", None)
                status = getcode() if callable(getcode) else None
            if status != 200:
                raise DatabaseFailure(f"canonical vulnerability database metadata HTTP status {safe_text(status, 40)}")
            final_url = response.geturl() if hasattr(response, "geturl") else request_url
            if final_url != request_url:
                raise DatabaseFailure("canonical vulnerability database metadata response URL mismatch")
            raw = response.read(MAX_DATABASE_METADATA_BYTES + 1)
            if len(raw) > MAX_DATABASE_METADATA_BYTES:
                raise DatabaseFailure("canonical vulnerability database metadata response exceeds size limit")
    except DatabaseFailure:
        raise
    except urllib.error.HTTPError as exc:
        with contextlib.suppress(Exception):
            exc.close()
        raise DatabaseFailure(f"canonical vulnerability database metadata HTTP {exc.code}") from exc
    except (urllib.error.URLError, TimeoutError, OSError, http.client.HTTPException) as exc:
        raise DatabaseFailure(
            "canonical vulnerability database metadata request failed: "
            + _sanitize_database_metadata_error(exc, request_url, nonce)
        ) from exc
    try:
        text = raw.decode("utf-8")
    except UnicodeDecodeError as exc:
        raise DatabaseFailure("canonical vulnerability database metadata is not UTF-8") from exc
    payload = strict_json_loads(text, DatabaseFailure)
    if not isinstance(payload, dict) or set(payload) != {"modified"}:
        raise DatabaseFailure("canonical vulnerability database metadata must contain exactly the modified field")
    modified_text = payload.get("modified")
    modified = parse_utc_timestamp(modified_text, "modified", DatabaseFailure)
    observed = now_fn()
    if not isinstance(observed, dt.datetime) or observed.tzinfo is None:
        raise DatabaseFailure("canonical vulnerability database metadata observation clock is invalid")
    observed = observed.astimezone(dt.timezone.utc)
    if modified > observed:
        raise DatabaseFailure("canonical vulnerability database metadata modified timestamp is future-dated")
    return {
        "database": CANONICAL_DATABASE,
        "metadata_url": CANONICAL_DATABASE_METADATA_URL,
        "modified": modified_text,
        "observed_at": format_timestamp(observed),
    }


def _normalize_database_metadata_observation(
    observation: object, *, error_type: type[ReleaseSecurityError] = DatabaseFailure
) -> dict[str, Any]:
    if not isinstance(observation, dict) or set(observation) != {
        "database",
        "metadata_url",
        "modified",
        "observed_at",
    }:
        raise error_type("canonical vulnerability database metadata observation has unexpected fields")
    if (
        observation.get("database") != CANONICAL_DATABASE
        or observation.get("metadata_url") != CANONICAL_DATABASE_METADATA_URL
    ):
        raise error_type("canonical vulnerability database metadata observation identity mismatch")
    modified = parse_utc_timestamp(observation.get("modified"), "modified", error_type)
    observed = parse_utc_timestamp(observation.get("observed_at"), "observed_at", error_type)
    if modified > observed:
        raise error_type("canonical vulnerability database metadata modified timestamp is future-dated")
    return {
        "status": "PASS",
        "database": CANONICAL_DATABASE,
        "metadata_url": CANONICAL_DATABASE_METADATA_URL,
        "modified": observation["modified"],
        "observed_at": observation["observed_at"],
        "error": None,
    }


def _database_metadata_failure_observation(status: str, message: str) -> dict[str, Any]:
    return {
        "status": status,
        "database": CANONICAL_DATABASE,
        "metadata_url": CANONICAL_DATABASE_METADATA_URL,
        "modified": None,
        "observed_at": None,
        "error": safe_text(message, MAX_DIAGNOSTIC_CHARS),
    }


def _capture_database_metadata_observation(
    fetcher: Callable[..., Mapping[str, Any]],
    *,
    now_fn: Callable[[], dt.datetime],
    failure_status: str,
) -> tuple[dict[str, Any], str | None]:
    try:
        raw = fetcher(now_fn=now_fn)
        return _normalize_database_metadata_observation(raw), None
    except Exception as exc:
        message = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        return _database_metadata_failure_observation(failure_status, message), message


def _database_metadata_consistency(
    *,
    scanner_last_modified: str | None,
    pre_scan: Mapping[str, Any],
    post_scan: Mapping[str, Any],
) -> dict[str, Any]:
    errors: list[str] = []
    pre_status = str(pre_scan.get("status", "UNAVAILABLE"))
    post_status = str(post_scan.get("status", "FAIL"))
    pre_modified = pre_scan.get("modified") if pre_status == "PASS" else None
    post_modified = post_scan.get("modified") if post_status == "PASS" else None
    scanner_matches = False
    transition = "post_scan_failed"
    if post_status != "PASS":
        detail = post_scan.get("error")
        message = "required post-scan canonical vulnerability database metadata observation failed"
        if isinstance(detail, str) and detail:
            message = f"{message}: {safe_text(detail, MAX_DIAGNOSTIC_CHARS)}"
        errors.append(message)
    elif scanner_last_modified is None:
        errors.append("scanner database modification timestamp is unavailable or inconsistent")
        transition = "scanner_unavailable"
    else:
        try:
            scanner_dt = parse_utc_timestamp(scanner_last_modified, "db_last_modified", DatabaseFailure)
            post_dt = parse_utc_timestamp(post_modified, "modified", DatabaseFailure)
        except ReleaseSecurityError as exc:
            errors.append(safe_text(exc, MAX_DIAGNOSTIC_CHARS))
            transition = "invalid_timestamp"
        else:
            scanner_matches = scanner_dt == post_dt
            if not scanner_matches:
                errors.append(
                    "scanner database modification timestamp does not match live canonical vulnerability database metadata"
                )
            if pre_status == "PASS":
                try:
                    pre_dt = parse_utc_timestamp(pre_modified, "modified", DatabaseFailure)
                except ReleaseSecurityError as exc:
                    errors.append(f"pre-scan canonical metadata observation is invalid: {safe_text(exc)}")
                    transition = "invalid_pre_scan_timestamp"
                else:
                    if pre_dt > post_dt:
                        transition = "rollback"
                        errors.append("pre-scan canonical metadata timestamp is newer than post-scan metadata")
                    elif pre_dt < post_dt:
                        transition = "advanced"
                    else:
                        transition = "unchanged"
            elif pre_status == "UNAVAILABLE":
                transition = "unavailable"
            else:
                transition = "invalid_pre_scan_status"
                errors.append("pre-scan canonical metadata observation has an invalid status")
    return {
        "status": "PASS" if not errors else "FAIL",
        "errors": errors,
        "scanner_last_modified": scanner_last_modified,
        "canonical_last_modified": post_modified,
        "scanner_matches_canonical": scanner_matches,
        "pre_scan_status": pre_status,
        "pre_scan_modified": pre_modified,
        "post_scan_status": post_status,
        "post_scan_modified": post_modified,
        "transition": transition,
    }


def _verify_database_metadata_observation(
    observation: object,
    *,
    role: str,
    allowed_statuses: set[str],
    error_type: type[ReleaseSecurityError],
) -> tuple[dict[str, Any], dt.datetime | None]:
    data = _require_mapping(observation, f"{role} canonical metadata observation", error_type)
    if set(data) != {"status", "database", "metadata_url", "modified", "observed_at", "error"}:
        raise error_type(f"{role} canonical metadata observation schema mismatch")
    status = data.get("status")
    if status not in allowed_statuses:
        raise error_type(f"{role} canonical metadata observation status mismatch")
    if data.get("database") != CANONICAL_DATABASE or data.get("metadata_url") != CANONICAL_DATABASE_METADATA_URL:
        raise error_type(f"{role} canonical metadata observation identity mismatch")
    if status == "PASS":
        modified = parse_utc_timestamp(data.get("modified"), f"{role}.modified", error_type)
        observed = parse_utc_timestamp(data.get("observed_at"), f"{role}.observed_at", error_type)
        if modified > observed:
            raise error_type(f"{role} canonical metadata modified timestamp is future-dated")
        if data.get("error") is not None:
            raise error_type(f"{role} canonical metadata observation success contains an error")
        return data, modified
    if data.get("modified") is not None or data.get("observed_at") is not None:
        raise error_type(f"{role} unavailable canonical metadata observation has timestamps")
    error = data.get("error")
    if not isinstance(error, str) or not error:
        raise error_type(f"{role} unavailable canonical metadata observation lacks diagnostics")
    return data, None


def _verify_database_metadata_evidence(
    evidence: object,
    *,
    database_last_modified: str | None,
    error_type: type[ReleaseSecurityError],
) -> dict[str, Any]:
    data = _require_mapping(evidence, "validation database_metadata evidence", error_type)
    if set(data) != {"database", "metadata_url", "pre_scan", "post_scan", "consistency"}:
        raise error_type("validation database_metadata evidence schema mismatch")
    if data.get("database") != CANONICAL_DATABASE or data.get("metadata_url") != CANONICAL_DATABASE_METADATA_URL:
        raise error_type("validation database_metadata evidence identity mismatch")
    pre, pre_modified = _verify_database_metadata_observation(
        data.get("pre_scan"), role="pre-scan", allowed_statuses={"PASS", "UNAVAILABLE"}, error_type=error_type
    )
    post, post_modified = _verify_database_metadata_observation(
        data.get("post_scan"), role="post-scan", allowed_statuses={"PASS"}, error_type=error_type
    )
    assert post_modified is not None
    consistency = _require_mapping(data.get("consistency"), "validation database_metadata consistency", error_type)
    expected_keys = {
        "status",
        "errors",
        "scanner_last_modified",
        "canonical_last_modified",
        "scanner_matches_canonical",
        "pre_scan_status",
        "pre_scan_modified",
        "post_scan_status",
        "post_scan_modified",
        "transition",
    }
    if set(consistency) != expected_keys:
        raise error_type("validation database_metadata consistency schema mismatch")
    if consistency.get("status") != "PASS" or consistency.get("errors") != []:
        raise error_type("validation database_metadata consistency is not PASS")
    if not isinstance(database_last_modified, str):
        raise error_type("validation database_last_modified must be a timestamp")
    bound_db = parse_utc_timestamp(database_last_modified, "database_last_modified", error_type)
    scanner_modified = parse_utc_timestamp(
        consistency.get("scanner_last_modified"), "database_metadata.consistency.scanner_last_modified", error_type
    )
    if bound_db != post_modified or scanner_modified != post_modified:
        raise error_type("validation database metadata timestamps do not match")
    if consistency.get("canonical_last_modified") != post["modified"]:
        raise error_type("validation canonical metadata timestamp mismatch")
    if consistency.get("scanner_matches_canonical") is not True:
        raise error_type("validation scanner/canonical metadata match evidence missing")
    if consistency.get("pre_scan_status") != pre["status"] or consistency.get("pre_scan_modified") != pre["modified"]:
        raise error_type("validation pre-scan canonical metadata evidence mismatch")
    if consistency.get("post_scan_status") != post["status"] or consistency.get("post_scan_modified") != post["modified"]:
        raise error_type("validation post-scan canonical metadata evidence mismatch")
    if pre["status"] == "UNAVAILABLE":
        if consistency.get("transition") != "unavailable":
            raise error_type("validation pre-scan unavailable transition mismatch")
    else:
        assert pre_modified is not None
        if pre_modified > post_modified:
            raise error_type("validation pre-scan canonical metadata is newer than post-scan metadata")
        expected_transition = "unchanged" if pre_modified == post_modified else "advanced"
        if consistency.get("transition") != expected_transition:
            raise error_type("validation canonical metadata transition mismatch")
    return data


def _record_database_age_warning(manifest: dict[str, Any], completion_stamp: str) -> None:
    binary_scan = manifest.get("binary_scan")
    if not isinstance(binary_scan, dict):
        return
    db_validation = binary_scan.get("database_validation")
    if not isinstance(db_validation, dict):
        return
    warnings = db_validation.get("warnings")
    if not isinstance(warnings, list):
        warnings = []
        db_validation["warnings"] = warnings
    db_validation["age_warning_threshold_seconds"] = DATABASE_AGE_WARNING_SECONDS
    age_seconds: int | None = None
    age_warning = False
    db_value = binary_scan.get("database_last_modified")
    if isinstance(db_value, str):
        try:
            db_dt = parse_utc_timestamp(db_value, "database_last_modified", DatabaseFailure)
            completion_dt = parse_utc_timestamp(completion_stamp, "completion_timestamp", DatabaseFailure)
        except DatabaseFailure:
            pass
        else:
            seconds = int((completion_dt - db_dt).total_seconds())
            if seconds >= 0:
                age_seconds = seconds
                age_warning = seconds > DATABASE_AGE_WARNING_SECONDS
    db_validation["age_seconds"] = age_seconds
    db_validation["age_warning"] = age_warning
    if age_warning and DATABASE_AGE_WARNING_MESSAGE not in warnings:
        warnings.append(DATABASE_AGE_WARNING_MESSAGE)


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
            "command": GORELEASER_BUILD_COMMAND,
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
        db_metadata = manifest.get("database_metadata") or {}
        pre_metadata = db_metadata.get("pre_scan") or {}
        post_metadata = db_metadata.get("post_scan") or {}
        metadata_consistency = db_metadata.get("consistency") or {}
        lines.extend(
            [
                f"- Scanner: {md_code(binary_scan.get('scanner_name'))} {md_code(binary_scan.get('scanner_version'))}",
                f"- Protocol: {md_code(binary_scan.get('protocol_version'))}",
                f"- Database: {md_code(binary_scan.get('database'))}",
                f"- Database modified: {md_code(binary_scan.get('database_last_modified'))}",
                f"- Canonical database metadata URL: {md_code(db_metadata.get('metadata_url'))}",
                f"- Pre-scan canonical metadata: status={md_code(pre_metadata.get('status'))} modified={md_code(pre_metadata.get('modified'))} error={md_plain(pre_metadata.get('error'))}",
                f"- Post-scan canonical metadata: status={md_code(post_metadata.get('status'))} modified={md_code(post_metadata.get('modified'))} error={md_plain(post_metadata.get('error'))}",
                f"- Canonical metadata consistency: status={md_code(metadata_consistency.get('status'))} transition={md_code(metadata_consistency.get('transition'))}",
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
        for warning in (binary_scan.get("database_validation") or {}).get("warnings", []):
            lines.append(f"- Database validation warning: {md_plain(warning)}")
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
            "- The vulnerability database must be canonical vuln.go.dev; all six scanner timestamps must equal live canonical index/db.json metadata at post-scan, and publication rechecks refetch that metadata. Metadata older than seven days is warning-only. Timestamp equality is metadata consistency, not cryptographic database/scanner integrity or proof that no unknown vulnerabilities exist; validation evidence expires 24 hours after completion.",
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
        "preflight_evidence": None,
        "eligibility": {},
        "archive_validation": [],
        "binary_scan": {},
        "database_metadata": {
            "database": CANONICAL_DATABASE,
            "metadata_url": CANONICAL_DATABASE_METADATA_URL,
            "pre_scan": None,
            "post_scan": None,
            "consistency": None,
        },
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
                "database_age_warning_seconds": DATABASE_AGE_WARNING_SECONDS,
                "database_metadata_timeout_seconds": DATABASE_METADATA_TIMEOUT_SECONDS,
                "database_metadata_max_bytes": MAX_DATABASE_METADATA_BYTES,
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
    preflight_artifact_id: int | None = None,
    preflight_artifact_digest: str | None = None,
    preflight_manifest_sha256: str | None = None,
    scanner: str = "govulncheck",
    database_metadata_fetcher: Callable[..., Mapping[str, Any]] | None = None,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> tuple[int, dict[str, Any]]:
    output_dir.mkdir(parents=True, exist_ok=True)
    semver = parse_semver(version)
    metadata_fetcher = (
        fetch_canonical_database_metadata
        if database_metadata_fetcher is None
        else database_metadata_fetcher
    )
    preflight_values = (preflight_artifact_id, preflight_artifact_digest, preflight_manifest_sha256)
    if any(value is not None for value in preflight_values) and not all(value is not None for value in preflight_values):
        raise ArtifactError("preflight evidence binding requires artifact ID, digest, and manifest SHA-256 together")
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
            if preflight_artifact_id is not None:
                preflight_result = download_and_verify_preflight_artifact(
                    client,
                    artifact_id=int(preflight_artifact_id),
                    artifact_digest=str(preflight_artifact_digest),
                    manifest_sha256=str(preflight_manifest_sha256),
                    expected_run_id=run_id,
                    source_commit=source_commit,
                    source_tree=source_tree,
                    semver=semver,
                    work_dir=tmp_root / "preflight",
                    now_fn=now_fn,
                )
                preflight_output = output_dir / PREFLIGHT_EVIDENCE_FILENAME
                preflight_output.write_bytes(preflight_result["bytes"])
                manifest["preflight_evidence"] = preflight_result["evidence"]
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

            # Retain optional pre-scan metadata for rollback/transition auditability;
            # required post-scan equality remains authoritative and non-blocking for
            # unavailable/malformed pre-scan observations.
            pre_scan_metadata, _ = _capture_database_metadata_observation(
                metadata_fetcher,
                now_fn=now_fn,
                failure_status="UNAVAILABLE",
            )
            manifest["database_metadata"]["pre_scan"] = pre_scan_metadata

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
            post_scan_metadata, _ = _capture_database_metadata_observation(
                metadata_fetcher,
                now_fn=now_fn,
                failure_status="FAIL",
            )
            manifest["database_metadata"]["post_scan"] = post_scan_metadata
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
            scanner_last_modified_candidate = (
                db_values[0] if len(db_values) == 6 and len(set(db_values)) == 1 else None
            )
            metadata_consistency = _database_metadata_consistency(
                scanner_last_modified=scanner_last_modified_candidate,
                pre_scan=pre_scan_metadata,
                post_scan=post_scan_metadata,
            )
            manifest["database_metadata"]["consistency"] = metadata_consistency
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
            if not scanner_execution_or_protocol_failure and metadata_consistency["status"] != "PASS":
                db_configs_valid = False
                for consistency_error in metadata_consistency["errors"]:
                    if consistency_error not in db_validation["errors"]:
                        db_validation["errors"].append(consistency_error)
            if not db_configs_valid and not scanner_execution_or_protocol_failure:
                db_validation["status"] = "FAIL"
                if overall_scan_status == "PASS":
                    overall_scan_status = "FAIL_DATABASE"
                failures.append("FAIL_DATABASE")
            elif db_configs_valid and scanner_execution_or_protocol_failure and len(db_values) == 6:
                # Individual scan failure classification remains authoritative; DB metadata
                # was consistent where available.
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
        _record_database_age_warning(manifest, manifest["validation"]["completion_timestamp"])
        manifest["validation"]["failure_codes"] = sorted(set(failures))
        manifest["validation"]["status"] = "PASS" if not failures else "FAIL"
    write_validation_evidence(output_dir, manifest)
    write_validation_step_summary(manifest)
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
        "command": GORELEASER_BUILD_COMMAND,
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


# ---------------------------------------------------------------------------
# Preflight evidence retention, summaries, and publication binding
# ---------------------------------------------------------------------------

PUBLICATION_STATE_FAILED_BEFORE_REMOTE = "FAILED_BEFORE_REMOTE_PUBLICATION"
PUBLICATION_STATE_PARTIAL_REMOTE = "PARTIAL_REMOTE_STATE"
PUBLICATION_STATE_OUTCOME_UNKNOWN = "OUTCOME_UNKNOWN"
PUBLICATION_STATE_PUBLISHED_VERIFICATION_FAILED = "PUBLISHED_VERIFICATION_FAILED"
PUBLICATION_STATE_PUBLISHED_VERIFIED = "PUBLISHED_AND_VERIFIED"


def _normalize_sha256_digest(
    value: object,
    name: str,
    error_type: type[ReleaseSecurityError] = ArtifactError,
) -> tuple[str, str]:
    if not isinstance(value, str):
        raise error_type(f"{name} must be a SHA-256 digest")
    match = re.fullmatch(r"(?:sha256:)?([0-9a-f]{64})", value)
    if not match:
        raise error_type(f"{name} must be 64 lowercase hex or sha256:<64 hex>")
    bare = match.group(1)
    return bare, f"sha256:{bare}"


def _get_verified_artifact_metadata(
    client: Any,
    *,
    artifact_id: int,
    expected_name: str,
    expected_digest: str,
    max_size: int,
    expected_run_id: int,
    source_commit: str,
    now_fn: Callable[[], dt.datetime],
    error_type: type[ReleaseSecurityError] = ArtifactError,
) -> tuple[dict[str, Any], dt.datetime, str, str]:
    if type(artifact_id) is not int or artifact_id <= 0:
        raise error_type(f"{expected_name} artifact ID must be a positive integer")
    expected_bare, expected_api_digest = _normalize_sha256_digest(
        expected_digest, f"{expected_name} digest", error_type
    )
    meta = _require_mapping(
        client.get_json(f"/repos/{EXPECTED_REPOSITORY}/actions/artifacts/{artifact_id}"),
        f"{expected_name} artifact metadata",
        error_type,
    )
    if meta.get("id") != artifact_id:
        raise error_type(f"{expected_name} artifact metadata id mismatch")
    if meta.get("name") != expected_name:
        raise error_type(f"{expected_name} artifact name mismatch")
    if meta.get("expired") is not False:
        raise error_type(f"{expected_name} artifact is expired or expiration state is invalid")
    if meta.get("digest") != expected_api_digest:
        raise error_type(f"{expected_name} artifact API digest mismatch")
    size = meta.get("size_in_bytes")
    if type(size) is not int or size <= 0 or size > max_size:
        raise error_type(f"{expected_name} artifact API size invalid or exceeds limit")
    workflow_run = _require_mapping(meta.get("workflow_run"), f"{expected_name} artifact workflow_run", error_type)
    if workflow_run.get("id") != expected_run_id:
        raise error_type(f"{expected_name} artifact belongs to a different workflow run")
    if workflow_run.get("repository_id") != EXPECTED_REPOSITORY_ID:
        raise error_type(f"{expected_name} artifact repository identity mismatch")
    if workflow_run.get("head_repository_id") != EXPECTED_REPOSITORY_ID:
        raise error_type(f"{expected_name} artifact head repository identity mismatch")
    if workflow_run.get("head_sha") != source_commit:
        raise error_type(f"{expected_name} artifact belongs to a different source commit")
    if workflow_run.get("head_branch") != "main":
        raise error_type(f"{expected_name} artifact belongs to a different branch")
    expires_at = parse_utc_timestamp(meta.get("expires_at"), f"{expected_name} artifact expires_at", error_type)
    if expires_at <= now_fn():
        raise error_type(f"{expected_name} artifact is expired")
    return meta, expires_at, expected_bare, expected_api_digest


def verify_preflight_payload(
    payload: object,
    *,
    semver: SemVer,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
) -> dict[str, Any]:
    data = _require_mapping(payload, "preflight evidence", ArtifactError)
    if data.get("schema_version") != SCHEMA_VERSION or data.get("kind") != "aerolatch-release-preflight":
        raise ArtifactError("unexpected preflight evidence schema/kind")
    if data.get("repository") != {
        "full_name": EXPECTED_REPOSITORY,
        "id": EXPECTED_REPOSITORY_ID,
        "default_branch": "main",
    }:
        raise ArtifactError("preflight evidence repository identity mismatch")
    release = _require_mapping(data.get("release"), "preflight release", ArtifactError)
    if (
        release.get("tag") != semver.tag
        or release.get("version") != semver.version
        or release.get("prerelease") is not semver.is_prerelease
        or release.get("title") != semver.title
        or release.get("make_latest") is not semver.make_latest
    ):
        raise ArtifactError("preflight evidence release metadata mismatch")
    release_check = _require_mapping(release.get("release_check"), "preflight release_check", ArtifactError)
    if type(release_check.get("published_release_count")) is not int or release_check["published_release_count"] < 0:
        raise ArtifactError("preflight evidence published_release_count invalid")
    if release_check.get("candidate_has_forward_precedence") is not True:
        raise ArtifactError("preflight evidence forward precedence not verified")
    if data.get("source") != {
        "commit_sha": source_commit,
        "tree_sha": source_tree,
        "branch": "main",
        "ref": "refs/heads/main",
    }:
        raise ArtifactError("preflight evidence source identity mismatch")
    workflow = _require_mapping(data.get("workflow"), "preflight workflow", ArtifactError)
    if (
        workflow.get("run_id") != run_id
        or workflow.get("run_attempt") != run_attempt
        or workflow.get("workflow_path") != WORKFLOW_PATH
    ):
        raise ArtifactError("preflight evidence workflow binding mismatch")
    eligibility = _require_mapping(data.get("eligibility"), "preflight eligibility", ArtifactError)
    ci = _require_mapping(eligibility.get("ci"), "preflight CI eligibility", ArtifactError)
    codeql = _require_mapping(eligibility.get("codeql"), "preflight CodeQL eligibility", ArtifactError)
    if ci.get("head_sha") != source_commit or ci.get("conclusion") != "success" or ci.get("path") != CI_WORKFLOW_PATH:
        raise ArtifactError("preflight CI eligibility mismatch")
    codeql_run = _require_mapping(codeql.get("run"), "preflight CodeQL run", ArtifactError)
    analysis = _require_mapping(codeql.get("analysis"), "preflight CodeQL analysis", ArtifactError)
    if codeql_run.get("head_sha") != source_commit or codeql_run.get("conclusion") != "success":
        raise ArtifactError("preflight CodeQL run mismatch")
    if (
        analysis.get("commit_sha") != source_commit
        or analysis.get("results_count") != 0
        or analysis.get("error") not in ("", None)
    ):
        raise ArtifactError("preflight CodeQL analysis mismatch")
    parse_utc_timestamp(data.get("checked_at"), "preflight checked_at", ArtifactError)
    return data


def download_and_verify_preflight_artifact(
    client: Any,
    *,
    artifact_id: int,
    artifact_digest: str,
    manifest_sha256: str,
    expected_run_id: int,
    source_commit: str,
    source_tree: str,
    semver: SemVer,
    work_dir: Path,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> dict[str, Any]:
    work_dir.mkdir(parents=True, exist_ok=True)
    if not isinstance(manifest_sha256, str) or not SHA256_RE.fullmatch(manifest_sha256):
        raise ArtifactError("preflight manifest SHA-256 is invalid")
    meta, expires_at, bare_digest, api_digest = _get_verified_artifact_metadata(
        client,
        artifact_id=artifact_id,
        expected_name=PREFLIGHT_ARTIFACT_NAME,
        expected_digest=artifact_digest,
        max_size=MAX_PREFLIGHT_ARTIFACT_BYTES,
        expected_run_id=expected_run_id,
        source_commit=source_commit,
        now_fn=now_fn,
    )
    archive_path = work_dir / "preflight-artifact.zip"
    downloaded_size, downloaded_sha = client.download_artifact(
        artifact_id, archive_path, max_bytes=MAX_PREFLIGHT_ARTIFACT_BYTES
    )
    if downloaded_size != meta["size_in_bytes"]:
        raise ArtifactError("downloaded preflight artifact size mismatch")
    if downloaded_sha != bare_digest:
        raise ArtifactError("downloaded preflight artifact SHA-256 mismatch")
    outer_dir = work_dir / "outer"
    specs = {PREFLIGHT_EVIDENCE_FILENAME: {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES}}
    validate_and_extract_zip(
        archive_path,
        outer_dir,
        specs,
        max_compressed_bytes=MAX_PREFLIGHT_ARTIFACT_BYTES,
        max_extracted_bytes=MAX_MANIFEST_BYTES,
        max_entries=2,
        verify_sha256=bare_digest,
        allow_low_dos_attr=True,
    )
    path = outer_dir / "files" / PREFLIGHT_EVIDENCE_FILENAME
    raw = read_bounded_bytes(path, MAX_MANIFEST_BYTES)
    actual_sha = sha256_bytes(raw)
    if actual_sha != manifest_sha256:
        raise ArtifactError("preflight manifest SHA-256 mismatch")
    try:
        payload = strict_json_loads(raw.decode("utf-8"), ArtifactError)
    except UnicodeDecodeError as exc:
        raise ArtifactError("preflight manifest is not UTF-8") from exc
    payload = verify_preflight_payload(
        payload,
        semver=semver,
        source_commit=source_commit,
        source_tree=source_tree,
        run_id=expected_run_id,
        run_attempt=1,
    )
    evidence = {
        "name": PREFLIGHT_EVIDENCE_FILENAME,
        "artifact_name": PREFLIGHT_ARTIFACT_NAME,
        "artifact_id": artifact_id,
        "artifact_digest": api_digest,
        "artifact_size_in_bytes": meta["size_in_bytes"],
        "manifest_sha256": manifest_sha256,
        "manifest_size": len(raw),
        "expires_at": format_timestamp(expires_at),
    }
    return {"bytes": raw, "size": len(raw), "sha256": actual_sha, "payload": payload, "evidence": evidence}


def _append_github_summary(markdown: str) -> None:
    summary_path = os.environ.get("GITHUB_STEP_SUMMARY", "")
    if not summary_path:
        return
    data = markdown.encode("utf-8")
    if len(data) > MAX_MANIFEST_BYTES:
        markdown = markdown[: max(0, MAX_MANIFEST_BYTES - 32)] + "\n... [summary truncated]\n"
    try:
        with open(summary_path, "a", encoding="utf-8") as handle:
            handle.write(markdown)
            if not markdown.endswith("\n"):
                handle.write("\n")
    except OSError as exc:
        print(
            f"WARNING [release-security] unable to write job summary: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}",
            file=sys.stderr,
        )


def validation_summary_markdown(manifest: Mapping[str, Any]) -> str:
    validation = manifest.get("validation", {}) if isinstance(manifest, dict) else {}
    release = manifest.get("release", {}) if isinstance(manifest, dict) else {}
    source = manifest.get("source", {}) if isinstance(manifest, dict) else {}
    build_artifact = manifest.get("build_artifact", {}) if isinstance(manifest, dict) else {}
    build_manifest = manifest.get("build_manifest", {}) if isinstance(manifest, dict) else {}
    preflight = manifest.get("preflight_evidence")
    if not isinstance(preflight, dict):
        preflight = {}
    lines = [
        "## Release validation summary",
        "",
        f"- Overall status: **{md_plain(validation.get('status', 'FAIL'))}**",
        f"- Release: {md_code(release.get('tag', 'unknown'))} (prerelease={md_code(release.get('prerelease'))})",
        f"- Source commit: {md_code(source.get('commit_sha', 'unknown'))}",
        f"- Source tree: {md_code(source.get('tree_sha', 'unknown'))}",
        f"- Workflow run / attempt: {md_code(manifest.get('workflow', {}).get('run_id', 'unknown'))} / {md_code(manifest.get('workflow', {}).get('run_attempt', 'unknown'))}",
        f"- Build artifact: {md_code(build_artifact.get('id', 'unknown'))}; digest={md_code(build_artifact.get('digest', 'unknown'))}; manifest={md_code(build_manifest.get('sha256', 'unknown'))}",
        f"- Preflight artifact: {md_code(preflight.get('artifact_id', 'not retained'))}; digest={md_code(preflight.get('artifact_digest', 'unknown'))}; manifest={md_code(preflight.get('manifest_sha256', 'unknown'))}",
        f"- Validation completion: {md_code(validation.get('completion_timestamp', 'unknown'))}",
        f"- Evidence expires: {md_code(validation.get('evidence_expires_at', 'unknown'))}",
    ]
    failure_codes = validation.get("failure_codes") or []
    lines.append(
        f"- Failure codes: {md_code(', '.join(str(code) for code in failure_codes) if failure_codes else 'none')}"
    )
    errors = validation.get("errors") or []
    if errors:
        lines.append("- Validation errors:")
        for error in errors[:20]:
            lines.append(f"  - {md_plain(error)}")
    lines.extend(["", "### Binary scanner targets", ""])
    binary_scan = manifest.get("binary_scan") if isinstance(manifest.get("binary_scan"), dict) else {}
    targets = binary_scan.get("targets") if isinstance(binary_scan.get("targets"), list) else []
    if targets:
        lines.extend(
            [
                "| Target | Status | Exit | Timeout | Duration ms | Symbol/Package/Module/Total | Unique OSV IDs |",
                "|---|---|---:|---|---:|---|---|",
            ]
        )
        for target in targets:
            if not isinstance(target, dict):
                continue
            findings = target.get("findings") if isinstance(target.get("findings"), dict) else {}
            unique_ids = findings.get("unique_osv_ids") if isinstance(findings.get("unique_osv_ids"), list) else []
            unique_text = ", ".join(str(item) for item in unique_ids[:20]) if unique_ids else "none"
            lines.append(
                f"| {md_code(target.get('target', 'unknown'))} | {md_code(target.get('status', 'unknown'))} | "
                f"{md_code(target.get('exit_code', 'unknown'))} | {md_code(target.get('timed_out', 'unknown'))} | "
                f"{md_code(target.get('duration_ms', 'unknown'))} | "
                f"{md_code(findings.get('symbol', 0))}/{md_code(findings.get('package', 0))}/"
                f"{md_code(findings.get('module', 0))}/{md_code(findings.get('total', 0))} | {md_code(unique_text)} |"
            )
    else:
        lines.append("- Not available due to earlier failure.")
    db_validation = binary_scan.get("database_validation") if isinstance(binary_scan.get("database_validation"), dict) else {}
    db_metadata = manifest.get("database_metadata") if isinstance(manifest.get("database_metadata"), dict) else {}
    pre_metadata = db_metadata.get("pre_scan") if isinstance(db_metadata.get("pre_scan"), dict) else {}
    post_metadata = db_metadata.get("post_scan") if isinstance(db_metadata.get("post_scan"), dict) else {}
    metadata_consistency = db_metadata.get("consistency") if isinstance(db_metadata.get("consistency"), dict) else {}
    db_age_text = "unknown"
    with contextlib.suppress(Exception):
        completion_dt = parse_utc_timestamp(
            validation.get("completion_timestamp"), "completion", ReleaseSecurityError
        )
        db_dt = parse_utc_timestamp(
            binary_scan.get("database_last_modified"), "db_modified", ReleaseSecurityError
        )
        db_age_seconds = (completion_dt - db_dt).total_seconds()
        db_age_text = f"{db_age_seconds:.0f} seconds ({db_age_seconds / 86400:.2f} days)"
    lines.extend(
        [
            "",
            "### Database and freshness",
            "",
            f"- Database: {md_code(binary_scan.get('database', 'unknown'))}",
            f"- Database modified: {md_code(binary_scan.get('database_last_modified', 'unknown'))}",
            f"- Database age at validation completion: {md_code(db_age_text)}",
            f"- Database validation: {md_code(db_validation.get('status', 'unknown'))}",
            f"- Canonical metadata URL: {md_code(db_metadata.get('metadata_url', 'unknown'))}",
            f"- Pre-scan canonical metadata: status={md_code(pre_metadata.get('status', 'unknown'))}; modified={md_code(pre_metadata.get('modified'))}; error={md_plain(pre_metadata.get('error'))}",
            f"- Post-scan canonical metadata: status={md_code(post_metadata.get('status', 'unknown'))}; modified={md_code(post_metadata.get('modified'))}; error={md_plain(post_metadata.get('error'))}",
            f"- Canonical metadata consistency: status={md_code(metadata_consistency.get('status', 'unknown'))}; transition={md_code(metadata_consistency.get('transition', 'unknown'))}",
            f"- Database age warning threshold: {md_code(DATABASE_AGE_WARNING_SECONDS)} seconds (warning only)",
            f"- Database age warning: {md_code(db_validation.get('age_warning', 'unknown'))}",
            f"- Validation max age: {md_code(MAX_PUBLICATION_EVIDENCE_AGE_SECONDS)} seconds",
        ]
    )
    return "\n".join(lines) + "\n"


def write_validation_step_summary(manifest: Mapping[str, Any]) -> None:
    _append_github_summary(validation_summary_markdown(manifest))


def write_publication_binding_step_summary(binding: Mapping[str, Any], binding_sha256: str) -> None:
    release = binding.get("release", {})
    source = binding.get("source", {})
    preflight = binding.get("preflight", {})
    build = binding.get("build", {})
    validation = binding.get("validation", {})
    lines = [
        "## Publication authorization preparation",
        "",
        f"- Binding digest (SHA-256): {md_code(binding_sha256)}",
        f"- Release: {md_code(release.get('tag', 'unknown'))}; prerelease={md_code(release.get('prerelease'))}; make_latest={md_code(release.get('make_latest'))}",
        f"- Source commit: {md_code(source.get('commit_sha', 'unknown'))}",
        f"- Source tree: {md_code(source.get('tree_sha', 'unknown'))}",
        f"- Workflow run / attempt: {md_code(binding.get('workflow', {}).get('run_id', 'unknown'))} / {md_code(binding.get('workflow', {}).get('run_attempt', 'unknown'))}",
        f"- Preflight artifact: {md_code(preflight.get('artifact_id', 'unknown'))}; digest={md_code(preflight.get('artifact_digest', 'unknown'))}; manifest={md_code(preflight.get('manifest_sha256', 'unknown'))}",
        f"- Build artifact: {md_code(build.get('artifact_id', 'unknown'))}; digest={md_code(build.get('artifact_digest', 'unknown'))}; manifest={md_code(build.get('manifest_sha256', 'unknown'))}",
        f"- Validation artifact: {md_code(validation.get('artifact_id', 'unknown'))}; digest={md_code(validation.get('artifact_digest', 'unknown'))}; manifest={md_code(validation.get('manifest_sha256', 'unknown'))}",
        f"- Validation completion / expiry: {md_code(validation.get('completion_timestamp', 'unknown'))} / {md_code(validation.get('evidence_expires_at', 'unknown'))}",
        f"- Publication activation: {md_code('enabled for manual dispatch with release-publish approval')}",
        "- Read-only preparation only; this does not authorize publication.",
    ]
    _append_github_summary("\n".join(lines) + "\n")


def canonical_publication_binding_bytes(binding: Mapping[str, Any]) -> bytes:
    return json.dumps(binding, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode("utf-8")


def publication_binding_sha256(binding: Mapping[str, Any]) -> str:
    return sha256_bytes(canonical_publication_binding_bytes(binding))


def validate_release_upload_url(upload_url: object, release_id: int) -> str:
    if type(release_id) is not int or release_id <= 0:
        raise PublicationStateError("release ID must be a positive integer")
    if not isinstance(upload_url, str) or not upload_url or len(upload_url) > MAX_UPLOAD_URL_CHARS:
        raise PublicationStateError("release upload URL is missing or invalid")
    base = upload_url
    for suffix in ("{?name,label}", "{?name}"):
        if base.endswith(suffix):
            base = base[: -len(suffix)]
            break
    if any(char in base for char in "{}"):
        raise PublicationStateError("release upload URL contains an unsupported template")
    parsed = urllib.parse.urlsplit(base)
    if (
        parsed.scheme != "https"
        or parsed.hostname != PUBLICATION_UPLOAD_HOST
        or parsed.port not in (None, 443)
        or parsed.username is not None
        or parsed.password is not None
        or parsed.query
        or parsed.fragment
        or parsed.path != f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}/assets"
    ):
        raise PublicationStateError("release upload URL is not an explicitly trusted GitHub upload endpoint")
    return f"https://{PUBLICATION_UPLOAD_HOST}{parsed.path}"


def _validation_artifact_expected_specs() -> dict[str, dict[str, Any]]:
    specs: dict[str, dict[str, Any]] = {
        "validation-manifest.json": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
        "report.md": {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
        PREFLIGHT_EVIDENCE_FILENAME: {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES},
    }
    for target in TARGET_OBJECTS:
        stem = target.stem
        specs[f"{stem}.json"] = {"mode": 0o644, "max_size": MAX_SCANNER_STDOUT_BYTES}
        specs[f"{stem}.stderr.log"] = {"mode": 0o644, "max_size": MAX_SCANNER_STDERR_BYTES}
        specs[f"{stem}.txt"] = {"mode": 0o644, "max_size": MAX_MANIFEST_BYTES}
    return specs


def _verify_validation_manifest_for_publication(
    manifest: object,
    *,
    semver: SemVer,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
    expected_ci_run_id: int,
    expected_ci_run_attempt: int,
    expected_codeql_run_id: int,
    expected_codeql_analysis_id: int,
    build_artifact_id: int,
    build_artifact_digest: str,
    build_artifact_size: int,
    build_manifest_sha256: str,
    build_manifest_size: int,
    preflight_evidence: Mapping[str, Any],
    preflight_payload: Mapping[str, Any],
    source_assets: Sequence[Mapping[str, Any]],
    build_asset_list: Sequence[Mapping[str, Any]],
) -> dict[str, Any]:
    data = _require_mapping(manifest, "validation manifest", ArtifactError)
    if data.get("schema_version") != SCHEMA_VERSION or data.get("kind") != "aerolatch-release-validation-manifest":
        raise ArtifactError("unexpected validation manifest schema/kind")
    if data.get("repository") != {"full_name": EXPECTED_REPOSITORY, "id": EXPECTED_REPOSITORY_ID}:
        raise ArtifactError("validation manifest repository identity mismatch")
    release = _require_mapping(data.get("release"), "validation release", ArtifactError)
    if (
        release.get("tag") != semver.tag
        or release.get("version") != semver.version
        or release.get("prerelease") is not semver.is_prerelease
        or release.get("title") != semver.title
        or release.get("make_latest") is not semver.make_latest
    ):
        raise ArtifactError("validation manifest release metadata mismatch")
    if data.get("source") != {
        "commit_sha": source_commit,
        "tree_sha": source_tree,
        "branch": "main",
        "ref": "refs/heads/main",
    }:
        raise ArtifactError("validation manifest source identity mismatch")
    if data.get("workflow") != {"run_id": run_id, "run_attempt": run_attempt, "workflow_path": WORKFLOW_PATH}:
        raise ArtifactError("validation manifest workflow binding mismatch")
    if data.get("expected_evidence") != {
        "ci_run_id": expected_ci_run_id,
        "ci_run_attempt": expected_ci_run_attempt,
        "codeql_run_id": expected_codeql_run_id,
        "codeql_analysis_id": expected_codeql_analysis_id,
    }:
        raise ArtifactError("validation manifest expected CI/CodeQL binding mismatch")
    evidence = data.get("preflight_evidence")
    if not isinstance(evidence, dict):
        raise ArtifactError("validation manifest lacks mandatory retained preflight evidence")
    if evidence != dict(preflight_evidence):
        raise ArtifactError("validation manifest preflight evidence binding mismatch")
    build_artifact = _require_mapping(data.get("build_artifact"), "validation build_artifact", ArtifactError)
    if (
        build_artifact.get("id") != build_artifact_id
        or build_artifact.get("name") != BUILD_ARTIFACT_NAME
        or build_artifact.get("digest") != build_artifact_digest
        or build_artifact.get("size_in_bytes") != build_artifact_size
        or build_artifact.get("expired") is not False
        or build_artifact.get("manifest_sha256") != build_manifest_sha256
    ):
        raise ArtifactError("validation manifest build artifact binding mismatch")
    if data.get("build_manifest") != {
        "name": "build-manifest.json",
        "size": build_manifest_size,
        "sha256": build_manifest_sha256,
    }:
        raise ArtifactError("validation manifest build manifest binding mismatch")
    if data.get("source_assets") != list(source_assets):
        raise ArtifactError("validation manifest source asset hashes mismatch")
    validated_assets = data.get("validated_assets")
    if not isinstance(validated_assets, list) or len(validated_assets) != PUBLICATION_ASSET_COUNT:
        raise ArtifactError("validation manifest prospective asset inventory mismatch")
    expected_assets = {str(item["name"]): item for item in build_asset_list}
    seen_assets: dict[str, dict[str, Any]] = {}
    for item in validated_assets:
        if not isinstance(item, dict) or not isinstance(item.get("name"), str):
            raise ArtifactError("malformed validation manifest prospective asset")
        name = item["name"]
        if name in seen_assets or name not in expected_assets:
            raise ArtifactError("unexpected or duplicate validation manifest prospective asset")
        expected = expected_assets[name]
        expected_kind = "checksum" if name == "checksums.txt" else "archive"
        if (
            item.get("size") != expected["size"]
            or item.get("sha256") != expected["sha256"]
            or item.get("kind") != expected_kind
        ):
            raise ArtifactError("validation manifest prospective asset hash/size/kind mismatch")
        seen_assets[name] = item
    if set(seen_assets) != set(expected_assets):
        raise ArtifactError("validation manifest prospective asset set mismatch")
    validation = _require_mapping(data.get("validation"), "validation.result", ArtifactError)
    if (
        validation.get("status") != "PASS"
        or validation.get("failure_codes") != []
        or validation.get("errors") != []
        or validation.get("validator_schema_version") != SCHEMA_VERSION
        or validation.get("max_publication_age_seconds") != MAX_PUBLICATION_EVIDENCE_AGE_SECONDS
    ):
        raise ArtifactError("validation evidence is not a clean PASS")
    completion = parse_utc_timestamp(validation.get("completion_timestamp"), "validation completion_timestamp", ArtifactError)
    expires = parse_utc_timestamp(validation.get("evidence_expires_at"), "validation evidence_expires_at", ArtifactError)
    if expires != completion + dt.timedelta(seconds=MAX_PUBLICATION_EVIDENCE_AGE_SECONDS):
        raise ArtifactError("validation evidence expiration binding mismatch")
    eligibility = _require_mapping(data.get("eligibility"), "validation eligibility", ArtifactError)
    ci = _require_mapping(eligibility.get("ci"), "validation CI eligibility", ArtifactError)
    if (
        ci.get("id") != expected_ci_run_id
        or ci.get("run_attempt") != expected_ci_run_attempt
        or ci.get("head_sha") != source_commit
        or ci.get("head_branch") != "main"
        or ci.get("event") != "push"
        or ci.get("path") != CI_WORKFLOW_PATH
        or ci.get("workflow_id") != CI_WORKFLOW_ID
        or ci.get("status") != "completed"
        or ci.get("conclusion") != "success"
    ):
        raise ArtifactError("validation CI eligibility binding mismatch")
    codeql = _require_mapping(eligibility.get("codeql"), "validation CodeQL eligibility", ArtifactError)
    codeql_run = _require_mapping(codeql.get("run"), "validation CodeQL run", ArtifactError)
    analysis = _require_mapping(codeql.get("analysis"), "validation CodeQL analysis", ArtifactError)
    if (
        codeql_run.get("id") != expected_codeql_run_id
        or codeql_run.get("head_sha") != source_commit
        or codeql_run.get("head_branch") != "main"
        or codeql_run.get("event") != "push"
        or codeql_run.get("path") != CODEQL_WORKFLOW_PATH
        or codeql_run.get("workflow_id") != CODEQL_WORKFLOW_ID
        or codeql_run.get("conclusion") != "success"
    ):
        raise ArtifactError("validation CodeQL run binding mismatch")
    if (
        analysis.get("id") != expected_codeql_analysis_id
        or analysis.get("commit_sha") != source_commit
        or analysis.get("ref") != "refs/heads/main"
        or analysis.get("analysis_key") != CODEQL_ANALYSIS_KEY
        or analysis.get("category") != CODEQL_CATEGORY
        or analysis.get("results_count") != 0
        or type(analysis.get("rules_count")) is not int
        or analysis.get("rules_count") <= 0
        or analysis.get("error") not in ("", None)
    ):
        raise ArtifactError("validation CodeQL analysis binding mismatch")
    preflight_ci = preflight_payload.get("eligibility", {}).get("ci", {})
    preflight_codeql = preflight_payload.get("eligibility", {}).get("codeql", {})
    if (
        preflight_ci.get("id") != expected_ci_run_id
        or preflight_ci.get("run_attempt") != expected_ci_run_attempt
        or preflight_codeql.get("run", {}).get("id") != expected_codeql_run_id
        or preflight_codeql.get("analysis", {}).get("id") != expected_codeql_analysis_id
    ):
        raise ArtifactError("retained preflight evidence CI/CodeQL binding mismatch")
    binary_scan = _require_mapping(data.get("binary_scan"), "validation binary_scan", ArtifactError)
    if (
        binary_scan.get("scanner_name") != "govulncheck"
        or binary_scan.get("scanner_version") != GOVULNCHECK_VERSION
        or binary_scan.get("protocol_version") != GOVULNCHECK_PROTOCOL_VERSION
        or binary_scan.get("database") != CANONICAL_DATABASE
        or binary_scan.get("scan_mode") != "binary"
        or binary_scan.get("scan_level") != "symbol"
        or binary_scan.get("overall_status") != "PASS"
        or binary_scan.get("terminal_marker_available") is not False
        or binary_scan.get("valid_prefix_truncation_limitation") is not True
    ):
        raise ArtifactError("validation binary scan metadata is not clean PASS")
    db_modified = parse_utc_timestamp(
        binary_scan.get("database_last_modified"), "validation database_last_modified", ArtifactError
    )
    db_validation = _require_mapping(binary_scan.get("database_validation"), "validation database_validation", ArtifactError)
    if db_validation.get("status") != "PASS" or db_validation.get("errors") != []:
        raise ArtifactError("validation database validation is not PASS")
    if db_validation.get("age_warning_threshold_seconds") != DATABASE_AGE_WARNING_SECONDS:
        raise ArtifactError("validation database age warning threshold mismatch")
    warnings = db_validation.get("warnings")
    if not isinstance(warnings, list) or not all(isinstance(item, str) for item in warnings):
        raise ArtifactError("validation database warnings are invalid")
    age_seconds = db_validation.get("age_seconds")
    expected_age_seconds = int((completion - db_modified).total_seconds())
    if (
        type(age_seconds) is not int
        or expected_age_seconds < 0
        or age_seconds != expected_age_seconds
    ):
        raise ArtifactError("validation database age metadata mismatch")
    expected_age_warning = expected_age_seconds > DATABASE_AGE_WARNING_SECONDS
    if db_validation.get("age_warning") is not expected_age_warning:
        raise ArtifactError("validation database age warning state mismatch")
    expected_warnings = [DATABASE_AGE_WARNING_MESSAGE] if expected_age_warning else []
    if warnings != expected_warnings:
        raise ArtifactError("validation database warning evidence mismatch")
    _verify_database_metadata_evidence(
        data.get("database_metadata"),
        database_last_modified=binary_scan.get("database_last_modified"),
        error_type=ArtifactError,
    )
    targets = binary_scan.get("targets")
    if not isinstance(targets, list) or len(targets) != len(TARGET_OBJECTS):
        raise ArtifactError("validation binary scan target inventory mismatch")
    for target_obj, item in zip(TARGET_OBJECTS, targets):
        target = _require_mapping(item, "validation target result", ArtifactError)
        if (
            target.get("target") != target_obj.label
            or target.get("goos") != target_obj.goos
            or target.get("goarch") != target_obj.goarch
            or target.get("status") != "PASS"
            or target.get("exit_code") != 0
            or target.get("timed_out") is not False
            or target.get("output_limit_exceeded") is not False
            or target.get("validation_errors") != []
            or target.get("failure_diagnostics") != []
            or target.get("scanner_stderr_bytes") != 0
        ):
            raise ArtifactError(f"validation target result is not clean PASS: {safe_text(target_obj.label)}")
        findings = _require_mapping(target.get("findings"), "validation target findings", ArtifactError)
        if (
            findings.get("total") != 0
            or findings.get("symbol") != 0
            or findings.get("package") != 0
            or findings.get("module") != 0
            or findings.get("unique_osv_ids") != []
            or findings.get("unique_osv_ids_truncated") is not False
        ):
            raise ArtifactError(f"validation target has findings: {safe_text(target_obj.label)}")
        config = _require_mapping(target.get("config"), "validation target config", ArtifactError)
        if (
            config.get("protocol_version") != GOVULNCHECK_PROTOCOL_VERSION
            or config.get("scanner_name") != "govulncheck"
            or config.get("scanner_version") != GOVULNCHECK_VERSION
            or config.get("db") != CANONICAL_DATABASE
            or config.get("db_last_modified") != binary_scan.get("database_last_modified")
            or config.get("scan_level") != "symbol"
            or config.get("scan_mode") != "binary"
        ):
            raise ArtifactError(f"validation target scanner config mismatch: {safe_text(target_obj.label)}")
        if (
            type(target.get("scanner_stdout_bytes")) is not int
            or target["scanner_stdout_bytes"] <= 0
            or target["scanner_stdout_bytes"] > MAX_SCANNER_STDOUT_BYTES
            or not isinstance(target.get("scanner_stdout_sha256"), str)
            or not SHA256_RE.fullmatch(target["scanner_stdout_sha256"])
            or target.get("scanner_stderr_sha256") != sha256_bytes(b"")
            or type(target.get("duration_ms")) is not int
            or target["duration_ms"] < 0
        ):
            raise ArtifactError(f"validation target output metadata invalid: {safe_text(target_obj.label)}")
        if target.get("scan_files") != {
            "stdout": f"{target_obj.stem}.json",
            "stderr": f"{target_obj.stem}.stderr.log",
            "summary": f"{target_obj.stem}.txt",
        }:
            raise ArtifactError(f"validation target scan file names invalid: {safe_text(target_obj.label)}")
    return data


def verify_publication_inputs(
    *,
    client: Any,
    source_root: Path,
    version: str,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
    preflight_artifact_id: int,
    preflight_artifact_digest: str,
    preflight_manifest_sha256: str,
    build_artifact_id: int,
    build_artifact_digest: str,
    build_manifest_sha256: str,
    validation_artifact_id: int,
    validation_artifact_digest: str,
    validation_manifest_sha256: str,
    expected_ci_run_id: int,
    expected_ci_run_attempt: int,
    expected_codeql_run_id: int,
    expected_codeql_analysis_id: int,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> dict[str, Any]:
    semver = parse_semver(version)
    source_commit = _require_sha(source_commit, "source commit")
    source_tree = _require_sha(source_tree, "source tree")
    if run_attempt != 1:
        raise EligibilityError("publication requires workflow run_attempt 1")
    if type(run_id) is not int or run_id <= 0:
        raise InputError("publication run_id must be a positive integer")
    if not isinstance(validation_manifest_sha256, str) or not SHA256_RE.fullmatch(validation_manifest_sha256):
        raise ArtifactError("validation manifest SHA-256 is invalid")
    if not isinstance(build_manifest_sha256, str) or not SHA256_RE.fullmatch(build_manifest_sha256):
        raise ArtifactError("build manifest SHA-256 is invalid")
    verify_git_checkout(source_root, source_commit, source_tree)
    source_assets = source_asset_hashes(source_root, source_commit, source_tree)
    with tempfile.TemporaryDirectory(prefix="publication-verify-") as tmp_text:
        tmp = Path(tmp_text)
        preflight_result = download_and_verify_preflight_artifact(
            client,
            artifact_id=preflight_artifact_id,
            artifact_digest=preflight_artifact_digest,
            manifest_sha256=preflight_manifest_sha256,
            expected_run_id=run_id,
            source_commit=source_commit,
            source_tree=source_tree,
            semver=semver,
            work_dir=tmp / "preflight",
            now_fn=now_fn,
        )
        build_meta, build_expires, build_bare, build_api_digest = _get_verified_artifact_metadata(
            client,
            artifact_id=build_artifact_id,
            expected_name=BUILD_ARTIFACT_NAME,
            expected_digest=build_artifact_digest,
            max_size=MAX_OUTER_ZIP_BYTES,
            expected_run_id=run_id,
            source_commit=source_commit,
            now_fn=now_fn,
        )
        build_zip = tmp / "build-artifact.zip"
        size, digest = client.download_artifact(build_artifact_id, build_zip, max_bytes=MAX_OUTER_ZIP_BYTES)
        if size != build_meta["size_in_bytes"] or digest != build_bare:
            raise ArtifactError("downloaded build artifact identity mismatch")
        build_outer = tmp / "build-outer"
        validate_and_extract_zip(
            build_zip,
            build_outer,
            _outer_expected_specs(semver),
            max_compressed_bytes=MAX_OUTER_ZIP_BYTES,
            max_extracted_bytes=MAX_OUTER_EXTRACTED_BYTES,
            max_entries=MAX_OUTER_ENTRIES,
            verify_sha256=build_bare,
            allow_low_dos_attr=True,
        )
        build_files = build_outer / "files"
        build_manifest_bytes = read_bounded_bytes(build_files / "build-manifest.json", MAX_MANIFEST_BYTES)
        build_manifest_size = len(build_manifest_bytes)
        if sha256_bytes(build_manifest_bytes) != build_manifest_sha256:
            raise ArtifactError("build manifest SHA-256 mismatch")
        build_manifest_data = strict_json_loads(build_manifest_bytes.decode("utf-8"), ArtifactError)
        _verify_build_manifest(
            build_manifest_data,
            semver=semver,
            source_commit=source_commit,
            source_tree=source_tree,
            source_assets=source_assets,
            outer_files=build_files,
            expected_run_id=run_id,
        )
        metadata_data = strict_json_loads(
            read_bounded_bytes(build_files / "metadata.json", MAX_MANIFEST_BYTES).decode("utf-8"), ArtifactError
        )
        _verify_metadata_json(metadata_data, semver, source_commit)
        archive_metadata = build_manifest_data["archives"]
        artifacts_data = strict_json_loads(
            read_bounded_bytes(build_files / "artifacts.json", MAX_MANIFEST_BYTES).decode("utf-8"), ArtifactError
        )
        _verify_artifacts_json(artifacts_data, archive_metadata)
        _read_and_verify_checksums(build_files / "checksums.txt", archive_metadata, semver)
        release_notes_bytes = read_bounded_bytes(build_files / "CHANGELOG.md", MAX_MANIFEST_BYTES)
        if sha256_bytes(release_notes_bytes) != build_manifest_data["release_notes"]["sha256"]:
            raise ArtifactError("CHANGELOG.md does not match build manifest")
        try:
            release_notes_text = release_notes_bytes.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise ArtifactError("CHANGELOG.md is not UTF-8") from exc
        release_notes = {
            "name": "CHANGELOG.md",
            "size": len(release_notes_bytes),
            "sha256": build_manifest_data["release_notes"]["sha256"],
        }
        asset_specs: dict[str, tuple[int, str]] = {
            str(item["name"]): (int(item["size"]), str(item["sha256"])) for item in archive_metadata
        }
        asset_specs["checksums.txt"] = (
            int(build_manifest_data["checksums_txt"]["size"]),
            str(build_manifest_data["checksums_txt"]["sha256"]),
        )
        expected_asset_names = set(archive_names(semver).values()) | {"checksums.txt"}
        if set(asset_specs) != expected_asset_names or len(asset_specs) != PUBLICATION_ASSET_COUNT:
            raise ArtifactError("prospective release asset inventory mismatch")
        asset_bytes: dict[str, bytes] = {}
        build_asset_list: list[dict[str, Any]] = []
        for name in sorted(asset_specs):
            size, sha = asset_specs[name]
            bound = MAX_CHECKSUMS_BYTES if name == "checksums.txt" else MAX_ARCHIVE_BYTES
            raw = read_bounded_bytes(build_files / name, bound)
            if len(raw) != size or sha256_bytes(raw) != sha:
                raise ArtifactError(f"prospective release asset hash/size mismatch: {safe_text(name)}")
            asset_bytes[name] = raw
            build_asset_list.append({"name": name, "size": size, "sha256": sha})
        validation_meta, validation_expires, validation_bare, validation_api_digest = _get_verified_artifact_metadata(
            client,
            artifact_id=validation_artifact_id,
            expected_name=VALIDATION_ARTIFACT_NAME,
            expected_digest=validation_artifact_digest,
            max_size=MAX_OUTER_ZIP_BYTES,
            expected_run_id=run_id,
            source_commit=source_commit,
            now_fn=now_fn,
        )
        validation_zip = tmp / "validation-artifact.zip"
        size, digest = client.download_artifact(
            validation_artifact_id, validation_zip, max_bytes=MAX_OUTER_ZIP_BYTES
        )
        if size != validation_meta["size_in_bytes"] or digest != validation_bare:
            raise ArtifactError("downloaded validation artifact identity mismatch")
        validation_outer = tmp / "validation-outer"
        validate_and_extract_zip(
            validation_zip,
            validation_outer,
            _validation_artifact_expected_specs(),
            max_compressed_bytes=MAX_OUTER_ZIP_BYTES,
            max_extracted_bytes=MAX_VALIDATION_OUTPUT_BYTES,
            max_entries=MAX_OUTER_ENTRIES,
            verify_sha256=validation_bare,
            allow_low_dos_attr=True,
        )
        validation_files = validation_outer / "files"
        validation_manifest_bytes = read_bounded_bytes(
            validation_files / "validation-manifest.json", MAX_MANIFEST_BYTES
        )
        validation_manifest_size = len(validation_manifest_bytes)
        if sha256_bytes(validation_manifest_bytes) != validation_manifest_sha256:
            raise ArtifactError("validation manifest SHA-256 mismatch")
        validation_manifest_data = strict_json_loads(
            validation_manifest_bytes.decode("utf-8"), ArtifactError
        )
        retained_preflight = read_bounded_bytes(validation_files / PREFLIGHT_EVIDENCE_FILENAME, MAX_MANIFEST_BYTES)
        if retained_preflight != preflight_result["bytes"]:
            raise ArtifactError("retained preflight evidence bytes mismatch")
        validation_manifest_data = _verify_validation_manifest_for_publication(
            validation_manifest_data,
            semver=semver,
            source_commit=source_commit,
            source_tree=source_tree,
            run_id=run_id,
            run_attempt=run_attempt,
            expected_ci_run_id=expected_ci_run_id,
            expected_ci_run_attempt=expected_ci_run_attempt,
            expected_codeql_run_id=expected_codeql_run_id,
            expected_codeql_analysis_id=expected_codeql_analysis_id,
            build_artifact_id=build_artifact_id,
            build_artifact_digest=build_api_digest,
            build_artifact_size=build_meta["size_in_bytes"],
            build_manifest_sha256=build_manifest_sha256,
            build_manifest_size=build_manifest_size,
            preflight_evidence=preflight_result["evidence"],
            preflight_payload=preflight_result["payload"],
            source_assets=source_assets,
            build_asset_list=build_asset_list,
        )
        for target_data in validation_manifest_data["binary_scan"]["targets"]:
            files = target_data["scan_files"]
            stdout_raw = read_bounded_bytes(validation_files / files["stdout"], MAX_SCANNER_STDOUT_BYTES)
            stderr_raw = read_bounded_bytes(validation_files / files["stderr"], MAX_SCANNER_STDERR_BYTES)
            summary_raw = read_bounded_bytes(validation_files / files["summary"], MAX_MANIFEST_BYTES)
            if (
                len(stdout_raw) != target_data["scanner_stdout_bytes"]
                or sha256_bytes(stdout_raw) != target_data["scanner_stdout_sha256"]
                or len(stderr_raw) != target_data["scanner_stderr_bytes"]
                or sha256_bytes(stderr_raw) != target_data["scanner_stderr_sha256"]
                or not summary_raw
            ):
                raise ArtifactError("validation raw scanner evidence hash/size mismatch")
        # Validate report.md exists and is bounded/UTF-8; content is sanitized artifact evidence.
        report_raw = read_bounded_bytes(validation_files / "report.md", MAX_MANIFEST_BYTES)
        try:
            report_raw.decode("utf-8")
        except UnicodeDecodeError as exc:
            raise ArtifactError("validation report.md is not UTF-8") from exc
        if not report_raw:
            raise ArtifactError("validation report.md is empty")
        binding = {
            "schema_version": SCHEMA_VERSION,
            "kind": PUBLICATION_BINDING_KIND,
            "repository": {"full_name": EXPECTED_REPOSITORY, "id": EXPECTED_REPOSITORY_ID},
            "workflow": {
                "workflow_id": 461832799,
                "workflow_path": WORKFLOW_PATH,
                "run_id": run_id,
                "run_attempt": 1,
                "event": "workflow_dispatch",
                "head_branch": "main",
                "ref": "refs/heads/main",
            },
            "source": {"commit_sha": source_commit, "tree_sha": source_tree},
            "release": {
                "tag": semver.tag,
                "version": semver.version,
                "title": semver.title,
                "prerelease": semver.is_prerelease,
                "make_latest": semver.make_latest,
            },
            "release_notes": release_notes,
            "preflight": {
                "artifact_id": preflight_artifact_id,
                "artifact_digest": preflight_result["evidence"]["artifact_digest"],
                "artifact_size_in_bytes": preflight_result["evidence"]["artifact_size_in_bytes"],
                "manifest_sha256": preflight_manifest_sha256,
                "manifest_size": preflight_result["size"],
            },
            "build": {
                "artifact_id": build_artifact_id,
                "artifact_digest": build_api_digest,
                "artifact_size_in_bytes": build_meta["size_in_bytes"],
                "manifest_sha256": build_manifest_sha256,
                "manifest_size": build_manifest_size,
            },
            "validation": {
                "artifact_id": validation_artifact_id,
                "artifact_digest": validation_api_digest,
                "artifact_size_in_bytes": validation_meta["size_in_bytes"],
                "manifest_sha256": validation_manifest_sha256,
                "manifest_size": validation_manifest_size,
                "status": "PASS",
                "completion_timestamp": validation_manifest_data["validation"]["completion_timestamp"],
                "evidence_expires_at": validation_manifest_data["validation"]["evidence_expires_at"],
                "database": CANONICAL_DATABASE,
                "database_last_modified": validation_manifest_data["binary_scan"]["database_last_modified"],
                "database_metadata": validation_manifest_data["database_metadata"],
            },
            "expected_evidence": {
                "ci_run_id": expected_ci_run_id,
                "ci_run_attempt": expected_ci_run_attempt,
                "codeql_run_id": expected_codeql_run_id,
                "codeql_analysis_id": expected_codeql_analysis_id,
            },
            "assets": build_asset_list,
        }
        binding_sha = publication_binding_sha256(binding)
        return {
            "binding": binding,
            "binding_sha256": binding_sha,
            "assets": asset_bytes,
            "release_notes": release_notes_text,
            "build_manifest": build_manifest_data,
            "validation_manifest": validation_manifest_data,
            "preflight_payload": preflight_result["payload"],
            "preflight_evidence": preflight_result["evidence"],
            "artifact_expirations": {
                "preflight": preflight_result["evidence"]["expires_at"],
                "build": format_timestamp(build_expires),
                "validation": format_timestamp(validation_expires),
            },
        }


def prepare_publication_binding(
    *,
    client: Any,
    source_root: Path,
    version: str,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
    preflight_artifact_id: int,
    preflight_artifact_digest: str,
    preflight_manifest_sha256: str,
    build_artifact_id: int,
    build_artifact_digest: str,
    build_manifest_sha256: str,
    validation_artifact_id: int,
    validation_artifact_digest: str,
    validation_manifest_sha256: str,
    expected_ci_run_id: int,
    expected_ci_run_attempt: int,
    expected_codeql_run_id: int,
    expected_codeql_analysis_id: int,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> dict[str, Any]:
    bundle = verify_publication_inputs(
        client=client,
        source_root=source_root,
        version=version,
        source_commit=source_commit,
        source_tree=source_tree,
        run_id=run_id,
        run_attempt=run_attempt,
        preflight_artifact_id=preflight_artifact_id,
        preflight_artifact_digest=preflight_artifact_digest,
        preflight_manifest_sha256=preflight_manifest_sha256,
        build_artifact_id=build_artifact_id,
        build_artifact_digest=build_artifact_digest,
        build_manifest_sha256=build_manifest_sha256,
        validation_artifact_id=validation_artifact_id,
        validation_artifact_digest=validation_artifact_digest,
        validation_manifest_sha256=validation_manifest_sha256,
        expected_ci_run_id=expected_ci_run_id,
        expected_ci_run_attempt=expected_ci_run_attempt,
        expected_codeql_run_id=expected_codeql_run_id,
        expected_codeql_analysis_id=expected_codeql_analysis_id,
        now_fn=now_fn,
    )
    write_publication_binding_step_summary(bundle["binding"], bundle["binding_sha256"])
    return bundle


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


# ---------------------------------------------------------------------------
# Publication activation, environment, eligibility, and state machine
# ---------------------------------------------------------------------------


def require_publication_activation() -> int:
    if PUBLICATION_ACTIVATION_ENABLED is not True:
        raise ActivationError("publication activation is disabled in committed source")
    env_id = PUBLICATION_ENVIRONMENT_ID
    if type(env_id) is not int or env_id <= 0:
        raise ActivationError("committed publication environment identity is missing or invalid")
    return env_id


def _require_bool_field(mapping: Mapping[str, Any], key: str, expected: bool, name: str, error_type: type[ReleaseSecurityError]) -> None:
    value = mapping.get(key)
    if type(value) is not bool or value is not expected:
        raise error_type(f"{name}.{key} must be {str(expected).lower()}")


def verify_publication_environment(
    client: Any,
    *,
    run_id: int,
    run_attempt: int = 1,
    expected_environment_id: int | None = None,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> dict[str, Any]:
    if run_attempt != 1:
        raise EnvironmentGateError("publication environment requires workflow run_attempt 1")
    if expected_environment_id is None:
        expected_environment_id = require_publication_activation()
    if type(expected_environment_id) is not int or expected_environment_id <= 0:
        raise ActivationError("publication environment identity is missing or invalid")
    path = f"/repos/{EXPECTED_REPOSITORY}/environments/{urllib.parse.quote(PUBLICATION_ENVIRONMENT_NAME, safe='')}"
    try:
        environment = client.get_json(path)
    except Exception as exc:
        raise EnvironmentGateError(f"cannot verify publication environment: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}") from exc
    environment = _require_mapping(environment, "publication environment", EnvironmentGateError)
    if type(environment.get("id")) is not int or environment.get("id") != expected_environment_id:
        raise EnvironmentGateError("publication environment ID mismatch or missing")
    if environment.get("name") != PUBLICATION_ENVIRONMENT_NAME:
        raise EnvironmentGateError("publication environment name mismatch")
    _require_bool_field(environment, "can_admins_bypass", False, "publication environment", EnvironmentGateError)
    if environment.get("deployment_branch_policy") != {"protected_branches": False, "custom_branch_policies": True}:
        raise EnvironmentGateError("publication environment must use custom main-only deployment branch policy")
    rules = environment.get("protection_rules")
    if not isinstance(rules, list) or len(rules) != 2:
        raise EnvironmentGateError("publication environment must have exactly two protection rules")
    rules_by_type: dict[str, dict[str, Any]] = {}
    for item in rules:
        rule = _require_mapping(item, "publication environment protection rule", EnvironmentGateError)
        rule_type = rule.get("type")
        if not isinstance(rule_type, str) or rule_type not in {"branch_policy", "required_reviewers"}:
            raise EnvironmentGateError("publication environment has unexpected protection rule type")
        if rule_type in rules_by_type:
            raise EnvironmentGateError("publication environment has duplicate protection rules")
        if not set(rule) <= {"id", "node_id", "type", "prevent_self_review", "reviewers"}:
            raise EnvironmentGateError("publication environment has unexpected protection rule fields")
        rules_by_type[rule_type] = rule
    rule = rules_by_type["required_reviewers"]
    _require_bool_field(rule, "prevent_self_review", False, "publication environment protection rule", EnvironmentGateError)
    reviewers = rule.get("reviewers")
    if not isinstance(reviewers, list) or len(reviewers) != 1:
        raise EnvironmentGateError("publication environment must have exactly one required reviewer")
    reviewer_entry = _require_mapping(reviewers[0], "publication environment reviewer entry", EnvironmentGateError)
    if reviewer_entry.get("type") != PUBLICATION_REVIEWER_TYPE:
        raise EnvironmentGateError("publication environment reviewer must be User")
    reviewer = _require_mapping(reviewer_entry.get("reviewer"), "publication environment reviewer", EnvironmentGateError)
    if (
        type(reviewer.get("id")) is not int
        or reviewer.get("id") != PUBLICATION_REVIEWER_ID
        or reviewer.get("login") != PUBLICATION_REVIEWER_LOGIN
    ):
        raise EnvironmentGateError("publication environment reviewer identity mismatch")
    policies_path = f"{path}/deployment-branch-policies"
    try:
        policy_response = client.get_json(policies_path)
    except Exception as exc:
        raise EnvironmentGateError(f"cannot verify publication environment branch policies: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}") from exc
    policy_response = _require_mapping(policy_response, "publication environment branch policies", EnvironmentGateError)
    policies = policy_response.get("branch_policies")
    if type(policy_response.get("total_count")) is not int or policy_response["total_count"] != 1:
        raise EnvironmentGateError("publication environment must have exactly one deployment branch policy")
    if not isinstance(policies, list) or len(policies) != 1:
        raise EnvironmentGateError("publication environment branch policy inventory mismatch")
    policy = _require_mapping(policies[0], "publication environment branch policy", EnvironmentGateError)
    if policy.get("type") != "branch" or policy.get("name") != "main":
        raise EnvironmentGateError("publication environment branch policy must be exact main-only branch")
    approvals_path = f"/repos/{EXPECTED_REPOSITORY}/actions/runs/{run_id}/approvals"
    try:
        approvals = client.get_json(approvals_path)
    except Exception as exc:
        raise EnvironmentGateError(f"cannot verify publication run approval: {safe_text(exc, MAX_DIAGNOSTIC_CHARS)}") from exc
    if not isinstance(approvals, list) or len(approvals) != 1:
        raise EnvironmentGateError("publication run must have exactly one approval record")
    approval = _require_mapping(approvals[0], "publication approval", EnvironmentGateError)
    if approval.get("state") != "approved":
        raise EnvironmentGateError("publication environment approval is not approved")
    approval_user = _require_mapping(approval.get("user"), "publication approval user", EnvironmentGateError)
    if (
        type(approval_user.get("id")) is not int
        or approval_user.get("id") != PUBLICATION_REVIEWER_ID
        or approval_user.get("login") != PUBLICATION_REVIEWER_LOGIN
    ):
        raise EnvironmentGateError("publication approval user identity mismatch")
    approval_envs = approval.get("environments")
    if not isinstance(approval_envs, list) or len(approval_envs) != 1:
        raise EnvironmentGateError("publication approval environment inventory mismatch")
    approval_env = _require_mapping(approval_envs[0], "publication approval environment", EnvironmentGateError)
    if (
        type(approval_env.get("id")) is not int
        or approval_env.get("id") != expected_environment_id
        or approval_env.get("name") != PUBLICATION_ENVIRONMENT_NAME
    ):
        raise EnvironmentGateError("publication approval environment identity mismatch")
    if approval_env.get("can_admins_bypass") is not False:
        raise EnvironmentGateError("publication approval environment bypass state mismatch")
    checked_at = now_fn()
    return {
        "environment": {
            "id": expected_environment_id,
            "name": PUBLICATION_ENVIRONMENT_NAME,
            "can_admins_bypass": False,
            "updated_at": safe_text(environment.get("updated_at", ""), 80),
            "branch_policy": {"type": "branch", "name": "main"},
        },
        "reviewer": {"login": PUBLICATION_REVIEWER_LOGIN, "id": PUBLICATION_REVIEWER_ID, "type": "User"},
        "approval": {
            "state": "approved",
            "user": {"login": PUBLICATION_REVIEWER_LOGIN, "id": PUBLICATION_REVIEWER_ID},
            "environment_id": expected_environment_id,
        },
        "checked_at": format_timestamp(checked_at),
    }


def verify_validation_publication_freshness(
    binding: Mapping[str, Any],
    *,
    database_metadata_fetcher: Callable[..., Mapping[str, Any]] | None = None,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> dict[str, Any]:
    now = now_fn()
    if not isinstance(now, dt.datetime) or now.tzinfo is None:
        raise PublicationEligibilityError("publication freshness clock is invalid")
    now = now.astimezone(dt.timezone.utc)
    validation = _require_mapping(binding.get("validation"), "publication validation binding", PublicationEligibilityError)
    completion = parse_utc_timestamp(
        validation.get("completion_timestamp"), "validation completion_timestamp", PublicationEligibilityError
    )
    expires = parse_utc_timestamp(
        validation.get("evidence_expires_at"), "validation evidence_expires_at", PublicationEligibilityError
    )
    db_modified = parse_utc_timestamp(
        validation.get("database_last_modified"), "database_last_modified", PublicationEligibilityError
    )
    if completion > now:
        raise PublicationEligibilityError("validation completion timestamp is future-dated")
    if expires <= now:
        raise PublicationEligibilityError("validation evidence has expired")
    validation_age = (now - completion).total_seconds()
    if validation_age > MAX_PUBLICATION_EVIDENCE_AGE_SECONDS:
        raise PublicationEligibilityError("validation evidence is older than 24 hours")
    if db_modified > now:
        raise PublicationEligibilityError("vulnerability database modification timestamp is future-dated")
    _verify_database_metadata_evidence(
        validation.get("database_metadata"),
        database_last_modified=validation.get("database_last_modified"),
        error_type=PublicationEligibilityError,
    )
    fetcher = (
        fetch_canonical_database_metadata
        if database_metadata_fetcher is None
        else database_metadata_fetcher
    )
    live_observation, live_error = _capture_database_metadata_observation(
        fetcher,
        now_fn=now_fn,
        failure_status="FAIL",
    )
    if live_error is not None or live_observation.get("status") != "PASS":
        detail = live_observation.get("error") or live_error or "unknown failure"
        raise PublicationEligibilityError(
            safe_text(
                f"live canonical vulnerability database metadata check failed: {detail}",
                MAX_DIAGNOSTIC_CHARS,
            )
        )
    live_modified = parse_utc_timestamp(
        live_observation.get("modified"),
        "live canonical vulnerability database modified",
        PublicationEligibilityError,
    )
    if live_modified != db_modified:
        raise PublicationEligibilityError(
            "live canonical vulnerability database metadata does not match validation-bound database timestamp"
        )
    db_age = (now - db_modified).total_seconds()
    return {
        "checked_at": format_timestamp(now),
        "validation_age_seconds": validation_age,
        "evidence_expires_at": format_timestamp(expires),
        "database_age_seconds": db_age,
        "database_age_warning": db_age > DATABASE_AGE_WARNING_SECONDS,
        "database_age_warning_threshold_seconds": DATABASE_AGE_WARNING_SECONDS,
        "canonical_database_metadata": live_observation,
    }


def verify_publication_repository_eligibility(
    client: Any,
    *,
    source_commit: str,
    source_tree: str,
    expected_ci_run_id: int,
    expected_ci_run_attempt: int,
    expected_codeql_run_id: int,
    expected_codeql_analysis_id: int,
) -> dict[str, Any]:
    repo = verify_repository(client)
    main_ref = _require_mapping(
        client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/ref/heads/main"),
        "publication main ref",
        PublicationEligibilityError,
    )
    if main_ref.get("ref") != "refs/heads/main":
        raise PublicationEligibilityError("unexpected publication main ref identity")
    main_object = _require_mapping(main_ref.get("object"), "publication main object", PublicationEligibilityError)
    if main_object.get("sha") != source_commit:
        raise PublicationEligibilityError("current main is not the validated source commit")
    commit = _require_mapping(
        client.get_json(f"/repos/{EXPECTED_REPOSITORY}/git/commits/{source_commit}"),
        "publication source commit",
        PublicationEligibilityError,
    )
    if _require_mapping(commit.get("tree"), "publication source tree", PublicationEligibilityError).get("sha") != source_tree:
        raise PublicationEligibilityError("current main tree is not the validated source tree")
    eligibility = verify_eligibility(client, source_commit)
    ci = eligibility["ci"]
    codeql = eligibility["codeql"]
    if (
        ci["id"] != expected_ci_run_id
        or ci["run_attempt"] != expected_ci_run_attempt
        or ci["head_sha"] != source_commit
        or ci["conclusion"] != "success"
    ):
        raise PublicationEligibilityError("production CI evidence does not match expected publication binding")
    if (
        codeql["run"]["id"] != expected_codeql_run_id
        or codeql["analysis"]["id"] != expected_codeql_analysis_id
        or codeql["analysis"]["commit_sha"] != source_commit
        or codeql["analysis"]["results_count"] != 0
        or codeql["analysis"]["error"] not in ("", None)
    ):
        raise PublicationEligibilityError("production CodeQL evidence does not match expected publication binding")
    return {"repository": repo, "ci": ci, "codeql": codeql}


def _tag_ref_path(tag: str) -> str:
    return f"/repos/{EXPECTED_REPOSITORY}/git/ref/tags/{urllib.parse.quote(tag, safe='')}"


def verify_publication_remote_conflicts(
    client: Any,
    semver: SemVer,
    source_commit: str,
    *,
    expected_tag_present: bool,
    own_release_id: int | None = None,
) -> dict[str, Any]:
    ref = client.get_json(_tag_ref_path(semver.tag), allow_not_found=True)
    if expected_tag_present:
        if not isinstance(ref, dict):
            raise PublicationEligibilityError("expected release tag ref is missing")
        if ref.get("ref") != f"refs/tags/{semver.tag}":
            raise PublicationEligibilityError("release tag ref identity mismatch")
        ref_object = _require_mapping(ref.get("object"), "release tag object", PublicationEligibilityError)
        if ref_object.get("sha") != source_commit:
            raise PublicationEligibilityError("release tag target does not equal exact source commit")
        if "type" in ref_object and ref_object.get("type") != "commit":
            raise PublicationEligibilityError("release tag must be a lightweight commit ref")
    elif ref is not None:
        raise PublicationEligibilityError("conflicting remote release tag already exists")
    published: list[SemVer] = []
    own_draft: dict[str, Any] | None = None
    for release in fetch_all_releases(client):
        if not isinstance(release, dict):
            raise PublicationEligibilityError("malformed remote release record")
        tag_name = release.get("tag_name")
        if not isinstance(tag_name, str) or not tag_name:
            raise PublicationEligibilityError("remote release has invalid tag_name")
        draft = release.get("draft")
        if type(draft) is not bool:
            raise PublicationEligibilityError("remote release draft state is invalid")
        if tag_name == semver.tag:
            if own_release_id is not None and type(release.get("id")) is int and release.get("id") == own_release_id and draft is True:
                if own_draft is not None:
                    raise PublicationEligibilityError("duplicate own draft release records")
                own_draft = release
                continue
            raise PublicationEligibilityError(f"conflicting release exists for requested tag: {safe_text(tag_name)}")
        if draft is False:
            try:
                published_version = parse_semver(tag_name)
            except InputError as exc:
                raise PublicationEligibilityError(f"published release has invalid SemVer tag: {safe_text(tag_name)}") from exc
            published.append(published_version)
            if not semver > published_version:
                raise PublicationEligibilityError(
                    f"release version {semver.tag} does not have forward SemVer precedence over published {published_version.tag}"
                )
    if own_release_id is not None and own_draft is None:
        raise PublicationEligibilityError("expected own draft release is missing")
    return {
        "published_release_count": len(published),
        "max_published_release": max(published).tag if published else None,
        "tag_present": expected_tag_present,
        "own_draft_release_id": own_release_id,
    }


def _observe_tag_state(client: Any, tag: str, source_commit: str) -> dict[str, Any]:
    try:
        ref = client.get_json(_tag_ref_path(tag), allow_not_found=True)
    except Exception as exc:
        return {"known": False, "error": safe_text(exc, MAX_DIAGNOSTIC_CHARS)}
    if ref is None:
        return {"known": True, "present": False}
    if not isinstance(ref, dict):
        return {"known": False, "error": "malformed tag ref response"}
    obj = ref.get("object") if isinstance(ref.get("object"), dict) else {}
    return {
        "known": True,
        "present": True,
        "ref": safe_text(ref.get("ref", ""), 120),
        "object_sha": safe_text(obj.get("sha", ""), 80),
        "object_type": safe_text(obj.get("type", ""), 40),
        "exact_source_target": obj.get("sha") == source_commit,
    }


def _fetch_all_release_assets(client: Any, release_id: int) -> list[dict[str, Any]]:
    assets: list[dict[str, Any]] = []
    for page in range(1, 21):
        data = client.get_json(
            f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}/assets",
            {"per_page": 100, "page": page},
        )
        if not isinstance(data, list):
            raise PublicationStateError("release asset list response must be a list")
        for item in data:
            assets.append(_require_mapping(item, "release asset", PublicationStateError))
        if len(data) < 100:
            break
    else:
        raise PublicationStateError("too many release asset pages")
    return assets


def _asset_observation(asset: Mapping[str, Any]) -> dict[str, Any]:
    return {
        "id": asset.get("id") if type(asset.get("id")) is int else None,
        "name": safe_text(asset.get("name", ""), 120),
        "state": safe_text(asset.get("state", ""), 40),
        "size": asset.get("size") if type(asset.get("size")) is int else None,
        "digest": safe_text(asset.get("digest"), 80) if isinstance(asset.get("digest"), str) else None,
    }


def _validate_asset_matches(
    asset: Mapping[str, Any],
    *,
    expected_name: str,
    expected_size: int,
    expected_sha: str,
    error_type: type[ReleaseSecurityError] = PublicationStateError,
) -> None:
    if asset.get("name") != expected_name:
        raise error_type("release asset name mismatch")
    if asset.get("state") != "uploaded":
        raise error_type(f"release asset state is not uploaded: {safe_text(expected_name)}")
    if type(asset.get("size")) is not int or asset.get("size") != expected_size:
        raise error_type(f"release asset size mismatch: {safe_text(expected_name)}")
    if asset.get("digest") != f"sha256:{expected_sha}":
        raise error_type(f"release asset digest mismatch or unavailable: {safe_text(expected_name)}")


def _verify_asset_inventory(
    assets: Sequence[Mapping[str, Any]],
    expected_assets: Sequence[Mapping[str, Any]],
    *,
    allow_partial: bool = False,
) -> dict[str, Any]:
    expected = {str(item["name"]): item for item in expected_assets}
    seen: dict[str, Mapping[str, Any]] = {}
    for asset in assets:
        if not isinstance(asset, Mapping):
            raise PublicationStateError("malformed release asset observation")
        name = asset.get("name")
        if not isinstance(name, str) or not name:
            raise PublicationStateError("release asset missing name")
        if name in seen:
            raise PublicationStateError(f"duplicate release asset: {safe_text(name)}")
        if name not in expected:
            raise PublicationStateError(f"unexpected release asset: {safe_text(name)}")
        item = expected[name]
        _validate_asset_matches(
            asset,
            expected_name=name,
            expected_size=int(item["size"]),
            expected_sha=str(item["sha256"]),
        )
        seen[name] = asset
    if not allow_partial and set(seen) != set(expected):
        raise PublicationStateError("release asset inventory is incomplete")
    if allow_partial and not set(seen) <= set(expected):
        raise PublicationStateError("release asset inventory contains unexpected assets")
    return {
        "complete": set(seen) == set(expected),
        "assets": [_asset_observation(seen[name]) for name in sorted(seen)],
    }


def _observe_assets_readonly(client: Any, release_id: int) -> dict[str, Any]:
    try:
        assets = _fetch_all_release_assets(client, release_id)
    except Exception as exc:
        return {"known": False, "error": safe_text(exc, MAX_DIAGNOSTIC_CHARS)}
    return {"known": True, "assets": [_asset_observation(asset) for asset in sorted(assets, key=lambda a: str(a.get("name", "")))]}


def _observe_releases_for_tag(client: Any, tag: str) -> dict[str, Any]:
    try:
        releases = fetch_all_releases(client)
    except Exception as exc:
        return {"known": False, "error": safe_text(exc, MAX_DIAGNOSTIC_CHARS)}
    matching = []
    for release in releases:
        if isinstance(release, dict) and release.get("tag_name") == tag:
            matching.append(
                {
                    "id": release.get("id") if type(release.get("id")) is int else None,
                    "tag_name": safe_text(release.get("tag_name", ""), 120),
                    "draft": release.get("draft") if type(release.get("draft")) is bool else None,
                    "prerelease": release.get("prerelease") if type(release.get("prerelease")) is bool else None,
                    "target_commitish": safe_text(release.get("target_commitish", ""), 80),
                }
            )
    return {"known": True, "matching_count": len(matching), "matching": matching}


def _observe_release_readonly(client: Any, release_id: int) -> dict[str, Any]:
    try:
        release = client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}")
    except Exception as exc:
        return {"known": False, "error": safe_text(exc, MAX_DIAGNOSTIC_CHARS)}
    if not isinstance(release, dict):
        return {"known": False, "error": "malformed release response"}
    return {
        "known": True,
        "release": release,
        "summary": {
            "id": release.get("id") if type(release.get("id")) is int else None,
            "tag_name": safe_text(release.get("tag_name", ""), 120),
            "name": safe_text(release.get("name", ""), 120),
            "draft": release.get("draft") if type(release.get("draft")) is bool else None,
            "prerelease": release.get("prerelease") if type(release.get("prerelease")) is bool else None,
            "published_at": safe_text(release.get("published_at", ""), 80) if release.get("published_at") else None,
        },
    }


def _release_metadata_matches(
    release: Mapping[str, Any],
    *,
    release_id: int | None,
    semver: SemVer,
    title: str,
    body: str,
    draft: bool,
) -> None:
    if release_id is not None and release.get("id") != release_id:
        raise PublicationStateError("release ID mismatch")
    if type(release.get("id")) is not int or release.get("id") <= 0:
        raise PublicationStateError("release ID is invalid")
    if release.get("tag_name") != semver.tag:
        raise PublicationStateError("release tag name mismatch")
    if release.get("name") != title:
        raise PublicationStateError("release title mismatch against validated metadata")
    if release.get("body") != body:
        raise PublicationStateError("release body mismatch against validated release notes")
    if release.get("draft") is not draft:
        raise PublicationStateError("release draft state mismatch")
    if release.get("prerelease") is not semver.is_prerelease:
        raise PublicationStateError("release prerelease classification mismatch")


def _latest_release_id(client: Any) -> int | None:
    latest = client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases/latest", allow_not_found=True)
    if latest is None:
        return None
    latest = _require_mapping(latest, "latest release", PublicationEligibilityError)
    latest_id = latest.get("id")
    if type(latest_id) is not int or latest_id <= 0:
        raise PublicationEligibilityError("latest release ID is invalid")
    return latest_id


def _verify_published_release_state(
    client: Any,
    *,
    release_id: int,
    semver: SemVer,
    title: str,
    body: str,
    expected_assets: Sequence[Mapping[str, Any]],
    previous_latest_id: int | None,
    source_commit: str,
) -> dict[str, Any]:
    release = _require_mapping(
        client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}"),
        "published release",
        PublicationStateError,
    )
    _release_metadata_matches(release, release_id=release_id, semver=semver, title=title, body=body, draft=False)
    published_at = release.get("published_at")
    if not isinstance(published_at, str) or not published_at:
        raise PublicationStateError("published release lacks published_at timestamp")
    parse_utc_timestamp(published_at, "published_at", PublicationStateError)
    ref = client.get_json(_tag_ref_path(semver.tag), allow_not_found=True)
    if not isinstance(ref, dict) or ref.get("ref") != f"refs/tags/{semver.tag}":
        raise PublicationStateError("published release tag ref is missing or mismatched")
    ref_object = _require_mapping(ref.get("object"), "published release tag object", PublicationStateError)
    if ref_object.get("sha") != source_commit:
        raise PublicationStateError("published release tag target changed from exact source commit")
    assets = _fetch_all_release_assets(client, release_id)
    inventory = _verify_asset_inventory(assets, expected_assets)
    latest_id = _latest_release_id(client)
    if semver.is_prerelease:
        if latest_id == release_id:
            raise PublicationStateError("prerelease was incorrectly marked as latest release")
        if latest_id != previous_latest_id:
            raise PublicationStateError("latest release changed unexpectedly for prerelease publication")
    else:
        if latest_id != release_id:
            raise PublicationStateError("stable release was not marked as latest release")
    return {
        "release_id": release_id,
        "tag": semver.tag,
        "prerelease": semver.is_prerelease,
        "make_latest": semver.make_latest,
        "published_at": published_at,
        "latest_release_id": latest_id,
        "tag_target": ref_object.get("sha"),
        "assets": inventory["assets"],
        "tag_present": True,
    }


def _publication_database_age_warning(result: Mapping[str, Any]) -> str | None:
    freshness = result.get("database_freshness")
    warning_active = result.get("database_age_warning") is True or (
        isinstance(freshness, Mapping) and freshness.get("database_age_warning") is True
    )
    if not warning_active:
        return None
    message = result.get("database_age_warning_message")
    if not isinstance(message, str) or not message:
        message = DATABASE_AGE_WARNING_MESSAGE
    return safe_text(message, MAX_DIAGNOSTIC_CHARS)


def publication_result_summary_markdown(result: Mapping[str, Any]) -> str:
    lines = [
        "## Release publication result",
        "",
        f"- State: **{md_plain(result.get('state', 'UNKNOWN'))}**",
        f"- Published: {md_code(result.get('published'))}",
        f"- Reconciled: {md_code(result.get('reconciled'))}",
        f"- Failure code: {md_code(result.get('failure_code') or 'none')}",
        f"- Release: {md_code(result.get('release', {}).get('tag', 'unknown'))}",
        f"- Source commit: {md_code(result.get('source', {}).get('commit_sha', 'unknown'))}",
        f"- Release ID: {md_code(result.get('release_id', 'unknown'))}",
        f"- Mutations attempted: {md_code(', '.join(result.get('mutations_attempted', [])) or 'none')}",
    ]
    warning = _publication_database_age_warning(result)
    if warning is not None:
        lines.append(f"- Database age warning: {md_plain(warning)}")
    if result.get("error"):
        lines.append(f"- Error: {md_plain(result['error'])}")
    if result.get("observed_remote_state"):
        lines.append("- Observed remote state (sanitized):")
        lines.append(f"  - {md_code(json.dumps(result['observed_remote_state'], sort_keys=True, separators=(',', ':')))}")
    lines.append("- No automatic retry, overwrite, tag force-update, deletion, or destructive recovery was performed.")
    return "\n".join(lines) + "\n"


def write_publication_result_step_summary(result: Mapping[str, Any]) -> None:
    _append_github_summary(publication_result_summary_markdown(result))


def _publication_result_base(*, semver: SemVer, source_commit: str, source_tree: str, run_id: int) -> dict[str, Any]:
    return {
        "schema_version": SCHEMA_VERSION,
        "kind": "aerolatch-release-publication-result",
        "repository": {"full_name": EXPECTED_REPOSITORY, "id": EXPECTED_REPOSITORY_ID},
        "release": {
            "tag": semver.tag,
            "version": semver.version,
            "title": semver.title,
            "prerelease": semver.is_prerelease,
            "make_latest": semver.make_latest,
        },
        "source": {"commit_sha": source_commit, "tree_sha": source_tree},
        "workflow": {"run_id": run_id, "run_attempt": 1, "workflow_path": WORKFLOW_PATH},
        "state": PUBLICATION_STATE_FAILED_BEFORE_REMOTE,
        "published": False,
        "reconciled": False,
        "failure_code": None,
        "error": None,
        "mutations_attempted": [],
        "observed_remote_state": {},
        "release_id": None,
        "checked_at": None,
        "database_freshness": None,
        "database_age_warning": False,
        "database_age_warning_message": None,
    }


def publish_release_artifact(
    *,
    client: Any,
    source_root: Path,
    version: str,
    source_commit: str,
    source_tree: str,
    run_id: int,
    run_attempt: int,
    preflight_artifact_id: int,
    preflight_artifact_digest: str,
    preflight_manifest_sha256: str,
    build_artifact_id: int,
    build_artifact_digest: str,
    build_manifest_sha256: str,
    validation_artifact_id: int,
    validation_artifact_digest: str,
    validation_manifest_sha256: str,
    authorization_binding_sha256: str,
    expected_ci_run_id: int,
    expected_ci_run_attempt: int,
    expected_codeql_run_id: int,
    expected_codeql_analysis_id: int,
    database_metadata_fetcher: Callable[..., Mapping[str, Any]] | None = None,
    now_fn: Callable[[], dt.datetime] = utcnow,
) -> tuple[int, dict[str, Any]]:
    env_id = require_publication_activation()
    semver = parse_semver(version)
    source_commit = _require_sha(source_commit, "source commit")
    source_tree = _require_sha(source_tree, "source tree")
    if not isinstance(authorization_binding_sha256, str) or not SHA256_RE.fullmatch(authorization_binding_sha256):
        raise PublicationEligibilityError("publication authorization binding SHA-256 is invalid")
    result = _publication_result_base(
        semver=semver, source_commit=source_commit, source_tree=source_tree, run_id=run_id
    )

    def finish(code: int) -> tuple[int, dict[str, Any]]:
        result["checked_at"] = format_timestamp(now_fn())
        write_publication_result_step_summary(result)
        return code, result

    def fail_before_remote(exc: ReleaseSecurityError) -> tuple[int, dict[str, Any]]:
        result["state"] = PUBLICATION_STATE_FAILED_BEFORE_REMOTE
        result["published"] = False
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        return finish(1)

    def assert_no_unexpected_assets(client_obj: Any, release_id: int) -> None:
        assets = _fetch_all_release_assets(client_obj, release_id)
        _verify_asset_inventory(assets, bundle["binding"]["assets"])

    def verify_database_freshness(binding_obj: Mapping[str, Any]) -> dict[str, Any]:
        freshness = verify_validation_publication_freshness(
            binding_obj,
            database_metadata_fetcher=database_metadata_fetcher,
            now_fn=now_fn,
        )
        result["database_freshness"] = freshness
        age_warning = freshness.get("database_age_warning") is True
        result["database_age_warning"] = age_warning
        result["database_age_warning_message"] = (
            safe_text(DATABASE_AGE_WARNING_MESSAGE, MAX_DIAGNOSTIC_CHARS)
            if age_warning
            else None
        )
        return freshness

    try:
        environment = verify_publication_environment(
            client, run_id=run_id, run_attempt=run_attempt, expected_environment_id=env_id, now_fn=now_fn
        )
        bundle = verify_publication_inputs(
            client=client,
            source_root=source_root,
            version=version,
            source_commit=source_commit,
            source_tree=source_tree,
            run_id=run_id,
            run_attempt=run_attempt,
            preflight_artifact_id=preflight_artifact_id,
            preflight_artifact_digest=preflight_artifact_digest,
            preflight_manifest_sha256=preflight_manifest_sha256,
            build_artifact_id=build_artifact_id,
            build_artifact_digest=build_artifact_digest,
            build_manifest_sha256=build_manifest_sha256,
            validation_artifact_id=validation_artifact_id,
            validation_artifact_digest=validation_artifact_digest,
            validation_manifest_sha256=validation_manifest_sha256,
            expected_ci_run_id=expected_ci_run_id,
            expected_ci_run_attempt=expected_ci_run_attempt,
            expected_codeql_run_id=expected_codeql_run_id,
            expected_codeql_analysis_id=expected_codeql_analysis_id,
            now_fn=now_fn,
        )
        if bundle["binding_sha256"] != authorization_binding_sha256:
            raise PublicationEligibilityError("recomputed publication authorization binding digest mismatch")
        binding = bundle["binding"]
        assets = bundle["binding"]["assets"]
        release_notes_text = bundle["release_notes"]
        title = semver.title
        verify_database_freshness(binding)
        verify_publication_repository_eligibility(
            client,
            source_commit=source_commit,
            source_tree=source_tree,
            expected_ci_run_id=expected_ci_run_id,
            expected_ci_run_attempt=expected_ci_run_attempt,
            expected_codeql_run_id=expected_codeql_run_id,
            expected_codeql_analysis_id=expected_codeql_analysis_id,
        )
        verify_publication_remote_conflicts(
            client, semver, source_commit, expected_tag_present=False, own_release_id=None
        )
        previous_latest_id = _latest_release_id(client)
        result["environment"] = environment
        result["binding_sha256"] = bundle["binding_sha256"]
    except ReleaseSecurityError as exc:
        return fail_before_remote(exc)

    def recheck_artifacts_unexpired() -> None:
        _get_verified_artifact_metadata(
            client,
            artifact_id=preflight_artifact_id,
            expected_name=PREFLIGHT_ARTIFACT_NAME,
            expected_digest=preflight_artifact_digest,
            max_size=MAX_PREFLIGHT_ARTIFACT_BYTES,
            expected_run_id=run_id,
            source_commit=source_commit,
            now_fn=now_fn,
        )
        _get_verified_artifact_metadata(
            client,
            artifact_id=build_artifact_id,
            expected_name=BUILD_ARTIFACT_NAME,
            expected_digest=build_artifact_digest,
            max_size=MAX_OUTER_ZIP_BYTES,
            expected_run_id=run_id,
            source_commit=source_commit,
            now_fn=now_fn,
        )
        _get_verified_artifact_metadata(
            client,
            artifact_id=validation_artifact_id,
            expected_name=VALIDATION_ARTIFACT_NAME,
            expected_digest=validation_artifact_digest,
            max_size=MAX_OUTER_ZIP_BYTES,
            expected_run_id=run_id,
            source_commit=source_commit,
            now_fn=now_fn,
        )

    def recheck_full(*, expected_tag_present: bool, own_release_id: int | None, include_environment: bool = True) -> None:
        if include_environment:
            verify_publication_environment(
                client, run_id=run_id, run_attempt=run_attempt, expected_environment_id=env_id, now_fn=now_fn
            )
        verify_database_freshness(binding)
        verify_publication_repository_eligibility(
            client,
            source_commit=source_commit,
            source_tree=source_tree,
            expected_ci_run_id=expected_ci_run_id,
            expected_ci_run_attempt=expected_ci_run_attempt,
            expected_codeql_run_id=expected_codeql_run_id,
            expected_codeql_analysis_id=expected_codeql_analysis_id,
        )
        verify_publication_remote_conflicts(
            client,
            semver,
            source_commit,
            expected_tag_present=expected_tag_present,
            own_release_id=own_release_id,
        )
        recheck_artifacts_unexpired()

    # Stage 2: create lightweight tag at exact source commit.
    try:
        recheck_full(expected_tag_present=False, own_release_id=None)
    except ReleaseSecurityError as exc:
        return fail_before_remote(exc)
    result["mutations_attempted"].append("create_tag")
    try:
        created_ref = client.create_tag_ref(semver.tag, source_commit)
    except AmbiguousMutationError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        observed = _observe_tag_state(client, semver.tag, source_commit)
        result["observed_remote_state"] = {"tag": observed}
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE if observed.get("present") else PUBLICATION_STATE_OUTCOME_UNKNOWN
        result["published"] = False
        return finish(1)
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        observed = _observe_tag_state(client, semver.tag, source_commit)
        result["observed_remote_state"] = {"tag": observed}
        if observed.get("present") is True:
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        elif observed.get("known") is False:
            result["state"] = PUBLICATION_STATE_OUTCOME_UNKNOWN
        else:
            result["state"] = PUBLICATION_STATE_FAILED_BEFORE_REMOTE
        result["published"] = False
        return finish(1)
    except Exception as exc:
        result["failure_code"] = "FAIL_PUBLICATION"
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        observed = _observe_tag_state(client, semver.tag, source_commit)
        result["observed_remote_state"] = {"tag": observed}
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE if observed.get("present") else PUBLICATION_STATE_OUTCOME_UNKNOWN
        result["published"] = False
        return finish(1)
    # Verify exact tag after create; create response plus read-only ref check.
    try:
        if not isinstance(created_ref, dict) or created_ref.get("ref") != f"refs/tags/{semver.tag}":
            raise PublicationStateError("created tag response ref mismatch")
        created_obj = _require_mapping(created_ref.get("object"), "created tag object", PublicationStateError)
        if created_obj.get("sha") != source_commit:
            raise PublicationStateError("created tag response target mismatch")
        verify_publication_remote_conflicts(
            client, semver, source_commit, expected_tag_present=True, own_release_id=None
        )
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {"tag": _observe_tag_state(client, semver.tag, source_commit)}
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)

    # Stage 3/4: create draft release.
    draft_payload = {
        "tag_name": semver.tag,
        "target_commitish": source_commit,
        "name": title,
        "body": release_notes_text,
        "draft": True,
        "prerelease": semver.is_prerelease,
        "make_latest": "true" if semver.make_latest else "false",
    }
    try:
        recheck_full(expected_tag_present=True, own_release_id=None)
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": _observe_releases_for_tag(client, semver.tag),
        }
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)
    result["mutations_attempted"].append("create_draft_release")
    try:
        draft_release = client.create_release(draft_payload)
    except AmbiguousMutationError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        observed_release = _observe_releases_for_tag(client, semver.tag)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": observed_release,
        }
        result["state"] = (
            PUBLICATION_STATE_PARTIAL_REMOTE
            if observed_release.get("matching_count", 0) > 0
            else PUBLICATION_STATE_OUTCOME_UNKNOWN
        )
        result["published"] = False
        return finish(1)
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": _observe_releases_for_tag(client, semver.tag),
        }
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)
    except Exception as exc:
        result["failure_code"] = "FAIL_PUBLICATION"
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        observed_release = _observe_releases_for_tag(client, semver.tag)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": observed_release,
        }
        result["state"] = (
            PUBLICATION_STATE_PARTIAL_REMOTE
            if observed_release.get("matching_count", 0) > 0
            else PUBLICATION_STATE_OUTCOME_UNKNOWN
        )
        result["published"] = False
        return finish(1)
    try:
        draft_release = _require_mapping(draft_release, "created draft release", PublicationStateError)
        _release_metadata_matches(
            draft_release,
            release_id=None,
            semver=semver,
            title=title,
            body=release_notes_text,
            draft=True,
        )
        release_id = draft_release.get("id")
        result["release_id"] = release_id
        upload_url = draft_release.get("upload_url")
        safe_upload_base = validate_release_upload_url(upload_url, release_id)
        assets_now = _fetch_all_release_assets(client, release_id)
        _verify_asset_inventory(assets_now, [])
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": _observe_releases_for_tag(client, semver.tag),
            **({"assets": _observe_assets_readonly(client, result["release_id"])} if type(result.get("release_id")) is int else {}),
        }
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)
    except Exception as exc:
        result["failure_code"] = "FAIL_PUBLICATION"
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": _observe_releases_for_tag(client, semver.tag),
        }
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)

    # Stage 5/6: upload exactly seven validated assets in sorted order.
    ordered_assets = list(assets)
    uploaded_names: list[str] = []
    for asset_index, asset_entry in enumerate(ordered_assets):
        name = str(asset_entry["name"])
        expected_size = int(asset_entry["size"])
        expected_sha = str(asset_entry["sha256"])
        raw = bundle["assets"][name]
        if len(raw) != expected_size or sha256_bytes(raw) != expected_sha:
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
            result["failure_code"] = "FAIL_PUBLICATION_ELIGIBILITY"
            result["error"] = "validated asset bytes changed before upload"
            result["observed_remote_state"] = {
                "assets": _observe_assets_readonly(client, release_id),
            }
            return finish(1)
        try:
            verify_publication_environment(
                client, run_id=run_id, run_attempt=run_attempt, expected_environment_id=env_id, now_fn=now_fn
            )
            if asset_index == 0:
                recheck_full(expected_tag_present=True, own_release_id=release_id, include_environment=False)
            else:
                verify_database_freshness(binding)
                verify_publication_repository_eligibility(
                    client,
                    source_commit=source_commit,
                    source_tree=source_tree,
                    expected_ci_run_id=expected_ci_run_id,
                    expected_ci_run_attempt=expected_ci_run_attempt,
                    expected_codeql_run_id=expected_codeql_run_id,
                    expected_codeql_analysis_id=expected_codeql_analysis_id,
                )
                verify_publication_remote_conflicts(
                    client, semver, source_commit, expected_tag_present=True, own_release_id=release_id
                )
                recheck_artifacts_unexpired()
            current_release = _require_mapping(
                client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}"),
                "draft release recheck",
                PublicationStateError,
            )
            _release_metadata_matches(
                current_release,
                release_id=release_id,
                semver=semver,
                title=title,
                body=release_notes_text,
                draft=True,
            )
            current_assets = _fetch_all_release_assets(client, release_id)
            inventory = _verify_asset_inventory(current_assets, assets, allow_partial=True)
            if set(item["name"] for item in current_assets) != set(uploaded_names):
                raise PublicationStateError("unexpected remote asset inventory before upload")
        except ReleaseSecurityError as exc:
            result["failure_code"] = exc.failure_code
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            result["observed_remote_state"] = {
                "tag": _observe_tag_state(client, semver.tag, source_commit),
                "release": _observe_release_readonly(client, release_id).get("summary"),
                "assets": _observe_assets_readonly(client, release_id),
            }
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
            result["published"] = False
            return finish(1)
        content_type = (
            "application/zip"
            if name.endswith(".zip")
            else "application/gzip"
            if name.endswith(".tar.gz")
            else "text/plain; charset=utf-8"
        )
        result["mutations_attempted"].append(f"upload_asset:{name}")
        try:
            uploaded_asset = client.upload_release_asset(
                safe_upload_base, release_id, name, raw, content_type
            )
        except AmbiguousMutationError as exc:
            result["failure_code"] = exc.failure_code
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            observed_assets = _observe_assets_readonly(client, release_id)
            result["observed_remote_state"] = {
                "tag": _observe_tag_state(client, semver.tag, source_commit),
                "release": _observe_release_readonly(client, release_id).get("summary"),
                "assets": observed_assets,
            }
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE if observed_assets.get("known") else PUBLICATION_STATE_OUTCOME_UNKNOWN
            result["published"] = False
            return finish(1)
        except ReleaseSecurityError as exc:
            result["failure_code"] = exc.failure_code
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            result["observed_remote_state"] = {
                "tag": _observe_tag_state(client, semver.tag, source_commit),
                "release": _observe_release_readonly(client, release_id).get("summary"),
                "assets": _observe_assets_readonly(client, release_id),
            }
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
            result["published"] = False
            return finish(1)
        except Exception as exc:
            result["failure_code"] = "FAIL_PUBLICATION"
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            observed_assets = _observe_assets_readonly(client, release_id)
            result["observed_remote_state"] = {
                "tag": _observe_tag_state(client, semver.tag, source_commit),
                "release": _observe_release_readonly(client, release_id).get("summary"),
                "assets": observed_assets,
            }
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE if observed_assets.get("known") else PUBLICATION_STATE_OUTCOME_UNKNOWN
            result["published"] = False
            return finish(1)
        try:
            uploaded_asset = _require_mapping(uploaded_asset, "uploaded release asset", PublicationStateError)
            _validate_asset_matches(
                uploaded_asset,
                expected_name=name,
                expected_size=expected_size,
                expected_sha=expected_sha,
            )
            if type(uploaded_asset.get("id")) is not int or uploaded_asset.get("id") <= 0:
                raise PublicationStateError("uploaded release asset ID is invalid")
            uploaded_names.append(name)
            after_assets = _fetch_all_release_assets(client, release_id)
            _verify_asset_inventory(after_assets, assets, allow_partial=True)
            observed_names = {str(item["name"]) for item in after_assets}
            if observed_names != set(uploaded_names):
                raise PublicationStateError("release asset inventory after upload does not match expected prefix")
        except ReleaseSecurityError as exc:
            result["failure_code"] = exc.failure_code
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            result["observed_remote_state"] = {
                "tag": _observe_tag_state(client, semver.tag, source_commit),
                "release": _observe_release_readonly(client, release_id).get("summary"),
                "assets": _observe_assets_readonly(client, release_id),
            }
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
            result["published"] = False
            return finish(1)

    # Stage 7: complete draft inventory and metadata verification.
    try:
        assert_no_unexpected_assets(client, release_id)
        draft_now = _require_mapping(
            client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}"),
            "draft release inventory verification",
            PublicationStateError,
        )
        _release_metadata_matches(
            draft_now,
            release_id=release_id,
            semver=semver,
            title=title,
            body=release_notes_text,
            draft=True,
        )
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": _observe_release_readonly(client, release_id).get("summary"),
            "assets": _observe_assets_readonly(client, release_id),
        }
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)

    # Stage 8: final eligibility, environment, tag, and asset rechecks immediately before publication.
    try:
        recheck_full(expected_tag_present=True, own_release_id=release_id, include_environment=True)
        assert_no_unexpected_assets(client, release_id)
        final_draft = _require_mapping(
            client.get_json(f"/repos/{EXPECTED_REPOSITORY}/releases/{release_id}"),
            "final pre-publication draft release",
            PublicationStateError,
        )
        _release_metadata_matches(
            final_draft,
            release_id=release_id,
            semver=semver,
            title=title,
            body=release_notes_text,
            draft=True,
        )
    except ReleaseSecurityError as exc:
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
        result["observed_remote_state"] = {
            "tag": _observe_tag_state(client, semver.tag, source_commit),
            "release": _observe_release_readonly(client, release_id).get("summary"),
            "assets": _observe_assets_readonly(client, release_id),
        }
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)

    # Stage 9: final publication PATCH.
    publish_payload = {
        "draft": False,
        "prerelease": semver.is_prerelease,
        "make_latest": "true" if semver.make_latest else "false",
    }
    result["mutations_attempted"].append("publish_release")
    patch_error: ReleaseSecurityError | None = None
    try:
        published_response = client.update_release(release_id, publish_payload)
    except AmbiguousMutationError as exc:
        patch_error = exc
        published_response = None
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
    except ReleaseSecurityError as exc:
        patch_error = exc
        published_response = None
        result["failure_code"] = exc.failure_code
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
    except Exception as exc:
        patch_error = PublicationStateError(str(exc))
        published_response = None
        result["failure_code"] = "FAIL_PUBLICATION"
        result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)

    def reconcile_final_publication() -> tuple[int, dict[str, Any]]:
        observed_release = _observe_release_readonly(client, release_id)
        observed_assets = _observe_assets_readonly(client, release_id)
        observed_tag = _observe_tag_state(client, semver.tag, source_commit)
        result["observed_remote_state"] = {
            "tag": observed_tag,
            "release": observed_release.get("summary") if observed_release.get("known") else observed_release,
            "assets": observed_assets,
        }
        if not observed_release.get("known"):
            result["state"] = PUBLICATION_STATE_OUTCOME_UNKNOWN
            result["published"] = None
            return finish(1)
        raw_release = observed_release.get("release", {})
        draft_state = raw_release.get("draft") if isinstance(raw_release, dict) else None
        if draft_state is True:
            result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
            result["published"] = False
            return finish(1)
        if draft_state is not False:
            result["state"] = PUBLICATION_STATE_OUTCOME_UNKNOWN
            result["published"] = None
            return finish(1)
        # Remote reports published. Verify exact state; failures are post-publication verification failures.
        result["published"] = True
        try:
            verified = _verify_published_release_state(
                client,
                release_id=release_id,
                semver=semver,
                title=title,
                body=release_notes_text,
                expected_assets=assets,
                previous_latest_id=previous_latest_id,
                source_commit=source_commit,
            )
        except ReleaseSecurityError as exc:
            result["state"] = PUBLICATION_STATE_PUBLISHED_VERIFICATION_FAILED
            result["failure_code"] = exc.failure_code
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            return finish(1)
        result["state"] = PUBLICATION_STATE_PUBLISHED_VERIFIED
        result["reconciled"] = True
        result["published_state"] = verified
        result["failure_code"] = None
        result["error"] = None
        return finish(0)

    if patch_error is not None:
        if isinstance(patch_error, AmbiguousMutationError):
            return reconcile_final_publication()
        # Known PATCH failure: reconcile read-only, but never claim unpublished if observed published.
        try:
            observed_release = _observe_release_readonly(client, release_id)
            result["observed_remote_state"] = {
                "tag": _observe_tag_state(client, semver.tag, source_commit),
                "release": observed_release.get("summary") if observed_release.get("known") else observed_release,
                "assets": _observe_assets_readonly(client, release_id),
            }
            raw_release = observed_release.get("release", {}) if observed_release.get("known") else {}
            draft_state = raw_release.get("draft") if isinstance(raw_release, dict) else None
            if draft_state is False:
                return reconcile_final_publication()
        except Exception:
            pass
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        result["published"] = False
        return finish(1)

    # PATCH returned a response; verify full published state.
    if not isinstance(published_response, dict):
        return reconcile_final_publication()
    publish_response_draft = published_response.get("draft")
    if publish_response_draft is False:
        result["published"] = True
        try:
            _release_metadata_matches(
                published_response,
                release_id=release_id,
                semver=semver,
                title=title,
                body=release_notes_text,
                draft=False,
            )
            verified = _verify_published_release_state(
                client,
                release_id=release_id,
                semver=semver,
                title=title,
                body=release_notes_text,
                expected_assets=assets,
                previous_latest_id=previous_latest_id,
                source_commit=source_commit,
            )
        except ReleaseSecurityError as exc:
            result["state"] = PUBLICATION_STATE_PUBLISHED_VERIFICATION_FAILED
            result["failure_code"] = exc.failure_code
            result["error"] = safe_text(exc, MAX_DIAGNOSTIC_CHARS)
            return finish(1)
        result["state"] = PUBLICATION_STATE_PUBLISHED_VERIFIED
        result["published_state"] = verified
        result["failure_code"] = None
        result["error"] = None
        return finish(0)
    if publish_response_draft is True:
        result["published"] = False
        result["failure_code"] = "FAIL_PUBLICATION"
        result["error"] = "final publication response still reports draft state"
        result["state"] = PUBLICATION_STATE_PARTIAL_REMOTE
        return finish(1)
    return reconcile_final_publication()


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


def _emit_validation_manifest_github_output(output_dir: Path | None, github_output: str | None = None) -> None:
    if output_dir is None:
        return
    manifest_path = output_dir / "validation-manifest.json"
    if not manifest_path.is_file():
        return
    raw = read_bounded_bytes(manifest_path, MAX_MANIFEST_BYTES)
    append_github_output(
        {
            "validation_manifest_sha256": sha256_bytes(raw),
            "validation_manifest_size": len(raw),
        },
        github_output,
    )


def _add_publication_common_args(parser: argparse.ArgumentParser) -> None:
    parser.add_argument("--version", required=True)
    parser.add_argument("--source-commit", required=True)
    parser.add_argument("--source-tree", required=True)
    parser.add_argument("--run-id", default=os.environ.get("GITHUB_RUN_ID"))
    parser.add_argument("--run-attempt", default=os.environ.get("GITHUB_RUN_ATTEMPT"))
    parser.add_argument("--preflight-artifact-id", required=True)
    parser.add_argument("--preflight-artifact-digest", required=True)
    parser.add_argument("--preflight-manifest-sha256", required=True)
    parser.add_argument("--build-artifact-id", required=True)
    parser.add_argument("--build-artifact-digest", required=True)
    parser.add_argument("--build-manifest-sha256", required=True)
    parser.add_argument("--validation-artifact-id", required=True)
    parser.add_argument("--validation-artifact-digest", required=True)
    parser.add_argument("--validation-manifest-sha256", required=True)
    parser.add_argument("--expected-ci-run-id", required=True)
    parser.add_argument("--expected-ci-run-attempt", required=True)
    parser.add_argument("--expected-codeql-run-id", required=True)
    parser.add_argument("--expected-codeql-analysis-id", required=True)
    parser.add_argument("--source-root", required=True)
    parser.add_argument("--github-output", default=None)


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
    validate.add_argument("--preflight-artifact-id", default=None)
    validate.add_argument("--preflight-artifact-digest", default=None)
    validate.add_argument("--preflight-manifest-sha256", default=None)
    validate.add_argument("--expected-ci-run-id", required=True)
    validate.add_argument("--expected-ci-run-attempt", required=True)
    validate.add_argument("--expected-codeql-run-id", required=True)
    validate.add_argument("--expected-codeql-analysis-id", required=True)
    validate.add_argument("--run-id", default=os.environ.get("GITHUB_RUN_ID"))
    validate.add_argument("--run-attempt", default=os.environ.get("GITHUB_RUN_ATTEMPT"))
    validate.add_argument("--source-root", required=True)
    validate.add_argument("--output-dir", required=True)
    validate.add_argument("--scanner", default="govulncheck")
    validate.add_argument("--github-output", default=None)

    prepare = subparsers.add_parser(
        "prepare-publication", help="verify exact validation evidence and compute publication binding digest"
    )
    _add_publication_common_args(prepare)
    prepare.add_argument("--output", default=None)

    publish = subparsers.add_parser(
        "publish", help="publish a previously validated release after release-publish approval"
    )
    _add_publication_common_args(publish)
    publish.add_argument("--authorization-binding-sha256", required=True)
    publish.add_argument("--output", default=None)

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
            preflight_raw = read_bounded_bytes(output_path, MAX_MANIFEST_BYTES)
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
                    "preflight_manifest_sha256": sha256_bytes(preflight_raw),
                    "preflight_manifest_size": len(preflight_raw),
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
            preflight_artifact_id = None
            preflight_artifact_digest = None
            preflight_manifest_sha256 = None
            try:
                output_dir = Path(args.output_dir).resolve()
                run_id = _parse_int(args.run_id, "run-id")
                run_attempt = _parse_int(args.run_attempt, "run-attempt")
                build_artifact_id = _parse_int(args.build_artifact_id, "build-artifact-id")
                preflight_args = (
                    args.preflight_artifact_id,
                    args.preflight_artifact_digest,
                    args.preflight_manifest_sha256,
                )
                if any(value is not None for value in preflight_args):
                    if not all(value is not None and value != "" for value in preflight_args):
                        raise InputError("preflight artifact ID, digest, and manifest SHA-256 must be supplied together")
                    preflight_artifact_id = _parse_int(args.preflight_artifact_id, "preflight-artifact-id")
                    preflight_artifact_digest = args.preflight_artifact_digest
                    preflight_manifest_sha256 = args.preflight_manifest_sha256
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
                    preflight_artifact_id=int(preflight_artifact_id) if preflight_artifact_id is not None else None,
                    preflight_artifact_digest=preflight_artifact_digest,
                    preflight_manifest_sha256=preflight_manifest_sha256,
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
                with contextlib.suppress(Exception):
                    write_validation_step_summary(fallback)
                with contextlib.suppress(Exception):
                    _emit_validation_manifest_github_output(output_dir, args.github_output)
                print(
                    f"ERROR [release-security] validation failed: status=FAIL failure_codes={code_name}: "
                    f"{safe_text(exc, MAX_DIAGNOSTIC_CHARS)}"
                )
                return 1
            _emit_validation_manifest_github_output(output_dir, args.github_output)
            return int(code)
        if args.command in ("prepare-publication", "publish"):
            if args.command == "publish":
                require_publication_activation()
            run_id = _parse_int(args.run_id, "run-id")
            run_attempt = _parse_int(args.run_attempt, "run-attempt")
            preflight_artifact_id = _parse_int(args.preflight_artifact_id, "preflight-artifact-id")
            build_artifact_id = _parse_int(args.build_artifact_id, "build-artifact-id")
            validation_artifact_id = _parse_int(args.validation_artifact_id, "validation-artifact-id")
            expected_ci_run_id = _parse_int(args.expected_ci_run_id, "expected-ci-run-id")
            expected_ci_run_attempt = _parse_int(args.expected_ci_run_attempt, "expected-ci-run-attempt")
            expected_codeql_run_id = _parse_int(args.expected_codeql_run_id, "expected-codeql-run-id")
            expected_codeql_analysis_id = _parse_int(
                args.expected_codeql_analysis_id, "expected-codeql-analysis-id"
            )
            client = _build_client_from_env()
            common = dict(
                client=client,
                source_root=Path(args.source_root).resolve(),
                version=args.version,
                source_commit=args.source_commit,
                source_tree=args.source_tree,
                run_id=int(run_id),
                run_attempt=int(run_attempt),
                preflight_artifact_id=int(preflight_artifact_id),
                preflight_artifact_digest=args.preflight_artifact_digest,
                preflight_manifest_sha256=args.preflight_manifest_sha256,
                build_artifact_id=int(build_artifact_id),
                build_artifact_digest=args.build_artifact_digest,
                build_manifest_sha256=args.build_manifest_sha256,
                validation_artifact_id=int(validation_artifact_id),
                validation_artifact_digest=args.validation_artifact_digest,
                validation_manifest_sha256=args.validation_manifest_sha256,
                expected_ci_run_id=int(expected_ci_run_id),
                expected_ci_run_attempt=int(expected_ci_run_attempt),
                expected_codeql_run_id=int(expected_codeql_run_id),
                expected_codeql_analysis_id=int(expected_codeql_analysis_id),
            )
            if args.command == "prepare-publication":
                bundle = prepare_publication_binding(**common)
                binding = bundle["binding"]
                output_path = None
                if getattr(args, "output", None):
                    output_path = Path(args.output).resolve()
                    write_json(output_path, binding)
                append_github_output(
                    {
                        "binding_sha256": bundle["binding_sha256"],
                        "source_commit": binding["source"]["commit_sha"],
                        "source_tree": binding["source"]["tree_sha"],
                        "release_tag": binding["release"]["tag"],
                        "release_version": binding["release"]["version"],
                        "prerelease": binding["release"]["prerelease"],
                        "preflight_manifest_sha256": binding["preflight"]["manifest_sha256"],
                        "build_manifest_sha256": binding["build"]["manifest_sha256"],
                        "validation_manifest_sha256": binding["validation"]["manifest_sha256"],
                        "validation_completion_timestamp": binding["validation"]["completion_timestamp"],
                        "validation_evidence_expires_at": binding["validation"]["evidence_expires_at"],
                    },
                    args.github_output,
                )
                print(f"Publication binding prepared: sha256={bundle['binding_sha256']}")
                return 0
            code, result = publish_release_artifact(
                **common,
                authorization_binding_sha256=args.authorization_binding_sha256,
            )
            if getattr(args, "output", None):
                with contextlib.suppress(Exception):
                    write_json(Path(args.output).resolve(), result)
            warning = _publication_database_age_warning(result)
            if warning is not None:
                print(f"WARNING [release-security] {warning}")
            if code == 0:
                print(
                    f"Release publication verified: state={result['state']} release_id={result.get('release_id')} "
                    f"tag={result['release']['tag']}"
                )
            else:
                print(
                    f"ERROR [release-security] publication failed: state={result['state']} "
                    f"published={result.get('published')} failure_code={result.get('failure_code')} "
                    f"error={safe_text(result.get('error'), MAX_DIAGNOSTIC_CHARS)}"
                )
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
