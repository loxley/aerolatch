#!/usr/bin/env python3
"""Deterministic offline tests for scripts/release_security.py."""

from __future__ import annotations

import copy
import datetime as dt
import gzip
import hashlib
import http.client
import io
import json
import os
import re
import shutil
import signal
import ssl
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import time
import types
import unittest
import urllib.error
import urllib.request
import zipfile
import zlib
from pathlib import Path
from unittest import mock

REPO_ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = REPO_ROOT / ".github" / "workflows" / "release-publish.yml"
sys.path.insert(0, str(Path(__file__).resolve().parent))
import release_security as rs  # noqa: E402

NOW = dt.datetime(2026, 12, 20, 23, 0, 0, tzinfo=dt.timezone.utc)
SOURCE_COMMIT = "5dc506f4c6ee5f89bd3f228055ee8d2cb0d650e5"
SOURCE_TREE = "8506b350845b9d80ce54ddf512ec3950002be8ac"
DEFAULT_DB_MODIFIED = "2026-12-16T21:59:06Z"
ARTIFACT_EXPIRES = "2026-12-27T20:52:31Z"


def database_metadata_observation(modified=DEFAULT_DB_MODIFIED, *, observed_at=NOW):
    return {
        "database": rs.CANONICAL_DATABASE,
        "metadata_url": rs.CANONICAL_DATABASE_METADATA_URL,
        "modified": modified,
        "observed_at": rs.format_timestamp(observed_at),
    }


class FakeDatabaseMetadataFetcher:
    """Offline canonical metadata transport double with deterministic call tracking."""

    def __init__(self, modified=DEFAULT_DB_MODIFIED, *, responses=None):
        self.modified = modified
        self.responses = list(responses) if responses is not None else None
        self.calls: list[dict[str, object]] = []

    def __call__(self, *, now_fn=rs.utcnow):
        index = len(self.calls)
        observed = now_fn()
        self.calls.append({"index": index, "observed_at": observed})
        if self.responses is None:
            value = self.modified
        else:
            if not self.responses:
                raise AssertionError("fake metadata response sequence is empty")
            value = self.responses[min(index, len(self.responses) - 1)]
        if isinstance(value, BaseException):
            raise value
        if callable(value):
            value = value(observed)
            if isinstance(value, BaseException):
                raise value
        if isinstance(value, dict):
            return copy.deepcopy(value)
        if not isinstance(value, str):
            raise AssertionError(f"invalid fake metadata response: {value!r}")
        return database_metadata_observation(value, observed_at=observed)


class FakeHTTPResponse:
    def __init__(self, body: bytes, *, status: int = 200, url: str | None = None, geturl_value: str | None = None):
        self._body = body
        self.status = status
        self._url = url
        self._geturl_value = geturl_value

    def __enter__(self):
        return self

    def __exit__(self, exc_type, exc, tb):
        return False

    def getcode(self):
        return self.status

    def geturl(self):
        return self._geturl_value if self._geturl_value is not None else self._url

    def read(self, size: int = -1) -> bytes:
        return self._body if size < 0 else self._body[:size]


class FakeMetadataOpener:
    def __init__(self, response: FakeHTTPResponse | BaseException):
        self.response = response
        self.calls: list[dict[str, object]] = []

    def open(self, request, timeout=None):
        self.calls.append(
            {
                "request": request,
                "url": request.full_url,
                "headers": dict(request.header_items()),
                "timeout": timeout,
            }
        )
        if isinstance(self.response, BaseException):
            raise self.response
        response = self.response
        if getattr(response, "_geturl_value", None) is None:
            response._url = request.full_url
        return response

APPROVED_PUBLISH_CONDITION = "    if: ${{ github.event_name == 'workflow_dispatch' }}"
APPROVED_PUBLISH_NEEDS = (
    "    needs:\n"
    "      - preflight\n"
    "      - build\n"
    "      - validate\n"
    "      - prepare\n"
)


def activation_contract_violations(workflow_text: str, script_text: str) -> list[str]:
    """Return deterministic activation-contract violations for workflow/script source."""
    errors: list[str] = []
    on_match = re.search(
        r"(?ms)^on:\n(.*?)^[A-Za-z_][A-Za-z0-9_-]*:\s*$",
        workflow_text,
    )
    if on_match is None:
        errors.append("workflow on: block is missing or malformed")
    else:
        events = [
            line.strip()
            for line in on_match.group(1).splitlines()
            if line.startswith("  ") and not line.startswith("   ") and line.strip() and not line.lstrip().startswith("#")
        ]
        if events != ["workflow_dispatch:"]:
            errors.append(f"workflow trigger set must be exactly workflow_dispatch, got {events!r}")
    publish_marker = "\n  publish:\n"
    if workflow_text.count(publish_marker) != 1:
        errors.append("publish job marker must occur exactly once")
    else:
        publish_index = workflow_text.index(publish_marker) + 1
        before_publish = workflow_text[:publish_index]
        publish_block = workflow_text[publish_index:]
        write_lines = [
            line.strip()
            for line in workflow_text.splitlines()
            if re.match(r"^\s+[A-Za-z0-9_-]+:\s*write\s*$", line)
        ]
        if write_lines != ["contents: write"]:
            errors.append(f"only publish may declare write permission, got {write_lines!r}")
        if re.search(r"(?m)^\s+(?:contents|actions|security-events):\s*write\s*$", before_publish):
            errors.append("an executable job before publish declares write permission")
        if "environment:" in before_publish:
            errors.append("only publish may reference an environment")
        if publish_block.count("environment:") != 1:
            errors.append("publish must directly reference exactly one environment")
        if "    environment:\n      name: release-publish\n      deployment: false" not in publish_block:
            errors.append("publish must directly reference release-publish with deployment: false")
        if APPROVED_PUBLISH_NEEDS not in publish_block:
            errors.append("publish must require preflight, build, validate, and prepare")
        condition_lines = [line for line in publish_block.splitlines() if line.startswith("    if:")]
        if condition_lines != [APPROVED_PUBLISH_CONDITION]:
            errors.append(f"publish condition must be exactly {APPROVED_PUBLISH_CONDITION!r}, got {condition_lines!r}")
    activation_assignments = re.findall(r"(?m)^PUBLICATION_ACTIVATION_ENABLED\s*=.*$", script_text)
    if activation_assignments != ["PUBLICATION_ACTIVATION_ENABLED = True"]:
        errors.append(f"publication activation guard must be committed true, got {activation_assignments!r}")
    env_assignments = re.findall(
        r"(?m)^PUBLICATION_ENVIRONMENT_ID(?:\s*:[^=\n]+)?\s*=.*$", script_text
    )
    if env_assignments != ["PUBLICATION_ENVIRONMENT_ID: int | None = 31557730650"]:
        errors.append(f"publication environment ID must be configured for release-publish, got {env_assignments!r}")
    return errors


def write(path: Path, data: str | bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(data, bytes):
        path.write_bytes(data)
    else:
        path.write_text(data, encoding="utf-8")


def init_git(root: Path) -> None:
    rs.run_git(root, ["init", "-q"])
    rs.run_git(root, ["config", "user.email", "release@example.com"])
    rs.run_git(root, ["config", "user.name", "Release Test"])


def make_source_repo(root: Path, docs: dict[str, str] | None = None) -> tuple[str, str]:
    init_git(root)
    write(root / "README.md", "# Aerolatch\n")
    write(root / "LICENSE", "Apache License 2.0\n")
    write(root / "NOTICE", "Aerolatch\n")
    write(root / "THIRD_PARTY_NOTICES.md", "# Third-Party Notices\n")
    write(root / "aerolatch-nearby-tui.png", b"\x89PNG\r\n\x1a\nnearby")
    write(root / "aerolatch-tui.png", b"\x89PNG\r\n\x1a\ntui")
    docs = docs or {
        "measurements.md": "# Measurements\n",
        "nearby.md": "# Nearby\n",
        "quality.md": "# Quality\n",
        "recording.md": "# Recording\n",
        "releases.md": "# Releases\n",
        "swedavia.md": "# Swedavia\n",
    }
    for name, text in docs.items():
        write(root / "docs" / name, text)
    rs.run_git(root, ["add", "-A"])
    rs.run_git(root, ["commit", "-qm", "source"])
    commit = rs.run_git(root, ["rev-parse", "HEAD"]).decode().strip()
    tree = rs.run_git(root, ["rev-parse", "HEAD^{tree}"]).decode().strip()
    return commit, tree


def source_asset_bytes(root: Path) -> dict[str, bytes]:
    result = {}
    for relative in (
        "README.md",
        "LICENSE",
        "NOTICE",
        "THIRD_PARTY_NOTICES.md",
        "aerolatch-nearby-tui.png",
        "aerolatch-tui.png",
    ):
        result[relative] = (root / relative).read_bytes()
    for path in sorted((root / "docs").glob("*.md")):
        result[f"docs/{path.name}"] = path.read_bytes()
    return result


def target(name: str) -> rs.Target:
    for item in rs.TARGET_OBJECTS:
        if item.stem == name:
            return item
    raise AssertionError(name)


def fake_executable(target_obj: rs.Target) -> bytes:
    data = bytearray(4096)
    body = b"".join(hashlib.sha256(f"exe-body-{index}".encode()).digest() for index in range(128))
    data[128:] = body[: len(data) - 128]
    if target_obj.goos == "linux":
        data[:4] = b"\x7fELF"
        data[4] = 2
        data[5] = 1
        data[18:20] = {"amd64": 0x3E, "arm64": 0xB7}[target_obj.goarch].to_bytes(2, "little")
        return bytes(data)
    if target_obj.goos == "darwin":
        data[:4] = b"\xcf\xfa\xed\xfe"
        data[4:8] = {"amd64": 0x01000007, "arm64": 0x0100000C}[target_obj.goarch].to_bytes(4, "little")
        return bytes(data)
    data[:2] = b"MZ"
    data[0x3C:0x40] = (0x40).to_bytes(4, "little")
    data[0x40:0x44] = b"PE\x00\x00"
    data[0x44:0x46] = {"amd64": 0x8664, "arm64": 0xAA64}[target_obj.goarch].to_bytes(2, "little")
    return bytes(data)


def tar_header(name: str, size: int, mode: int, *, typeflag: bytes = b"0") -> bytes:
    header = bytearray(512)
    encoded_name = name.encode("ascii")
    header[0 : len(encoded_name)] = encoded_name
    header[100:108] = f"{mode:07o}\0".encode("ascii")
    header[108:116] = b"0000000\0"
    header[116:124] = b"0000000\0"
    header[124:136] = f"{size:011o}\0".encode("ascii")
    header[136:148] = b"00000000000\0"
    header[148:156] = b"        "
    header[156:157] = typeflag
    header[257:263] = b"ustar\0"
    header[263:265] = b"00"
    checksum = sum(header)
    header[148:156] = f"{checksum:06o}\0 ".encode("ascii")
    return bytes(header)


def make_tar_gz(
    members: dict[str, bytes],
    modes: dict[str, int],
    *,
    trailing_zero_blocks: int = 2,
    trailing_bytes: bytes = b"",
    header_mutator=None,
) -> bytes:
    out = bytearray()
    for name, data in members.items():
        mode = modes.get(name, 0o755 if name in ("aerolatch", "aerolatch.exe") else 0o644)
        header = tar_header(name, len(data), mode)
        if header_mutator is not None:
            header = header_mutator(name, header)
        out.extend(header)
        out.extend(data)
        out.extend(b"\0" * ((-len(data)) % 512))
    out.extend(b"\0" * 512 * trailing_zero_blocks)
    out.extend(trailing_bytes)
    if trailing_zero_blocks == 1:
        out = out[:-512] if len(out) >= 1024 else out
    return gzip.compress(bytes(out), mtime=0)


def make_zip(
    members: dict[str, bytes],
    modes: dict[str, int],
    *,
    method: int = zipfile.ZIP_DEFLATED,
    comment: bytes = b"",
    trailing: bytes = b"",
) -> bytes:
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w", compression=method) as zf:
        for name, data in members.items():
            mode = modes.get(name, 0o755 if name in ("aerolatch", "aerolatch.exe") else 0o644)
            info = zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.compress_type = method
            info.external_attr = (stat.S_IFREG | mode) << 16
            info.internal_attr = 0
            zf.writestr(info, data)
        if comment:
            zf.comment = comment
    return buffer.getvalue() + trailing


def make_streaming_zip(
    members: dict[str, bytes],
    modes: dict[str, int],
    *,
    signed_descriptor: bool = True,
    extended_timestamp: bool = True,
    corrupt_descriptor: bool = False,
    gap_before_central: bytes = b"",
    method: int = zipfile.ZIP_DEFLATED,
    declared_sizes: dict[str, int] | None = None,
) -> bytes:
    out = bytearray()
    central: list[tuple[bytes, int, int, int, int, int, bytes]] = []
    for index, (name, data) in enumerate(members.items()):
        encoded = name.encode("utf-8")
        mode = modes.get(name, 0o755 if name in ("aerolatch", "aerolatch.exe") else 0o644)
        declared_size = (declared_sizes or {}).get(name, len(data))
        if method == zipfile.ZIP_DEFLATED:
            compressor = zlib.compressobj(6, zlib.DEFLATED, -15)
            compressed = compressor.compress(data) + compressor.flush()
        elif method == zipfile.ZIP_STORED:
            compressed = data
        else:
            raise ValueError(f"unsupported test method: {method}")
        crc = zlib.crc32(data[:declared_size]) & 0xFFFFFFFF
        extra = b""
        if extended_timestamp:
            extra = b"UT\x05\x00\x01" + (1797802844 + index).to_bytes(4, "little")
        offset = len(out)
        flags = 0x8
        out.extend(
            struct.pack(
                "<IHHHHHIIIHH",
                0x04034B50,
                20,
                flags,
                method,
                0,
                0,
                0,
                0,
                0,
                len(encoded),
                len(extra),
            )
        )
        out.extend(encoded)
        out.extend(extra)
        out.extend(compressed)
        descriptor_crc = crc ^ 1 if corrupt_descriptor else crc
        descriptor = struct.pack("<III", descriptor_crc, len(compressed), declared_size)
        if signed_descriptor:
            out.extend(b"PK\x07\x08" + descriptor)
        else:
            out.extend(descriptor)
        central.append((encoded, mode, crc, len(compressed), declared_size, offset, extra))
    out.extend(gap_before_central)
    cd_offset = len(out)
    for encoded, mode, crc, compressed_size, size, offset, extra in central:
        external_attr = (stat.S_IFREG | mode) << 16
        out.extend(
            struct.pack(
                "<IHHHHHHIIIHHHHHII",
                0x02014B50,
                (3 << 8) | 20,
                20,
                0x8,
                method,
                0,
                0,
                crc,
                compressed_size,
                size,
                len(encoded),
                len(extra),
                0,
                0,
                0,
                external_attr,
                offset,
            )
        )
        out.extend(encoded)
        out.extend(extra)
    cd_size = len(out) - cd_offset
    out.extend(struct.pack("<IHHHHIIH", 0x06054B50, 0, 0, len(central), len(central), cd_size, cd_offset, 0))
    return bytes(out)


def make_release_artifacts(
    root: Path,
    version: str,
    dist: Path,
    *,
    source_commit: str,
    mutate_docs: str | None = None,
) -> dict[str, dict[str, object]]:
    assets = source_asset_bytes(root)
    if mutate_docs:
        assets["docs/quality.md"] = mutate_docs.encode("utf-8")
    archives: dict[str, dict[str, object]] = {}
    for target_obj in rs.TARGET_OBJECTS:
        name = (
            f"aerolatch_{version}_{target_obj.goos}_{target_obj.goarch}."
            f"{'zip' if target_obj.goos == 'windows' else 'tar.gz'}"
        )
        members = dict(assets)
        members[target_obj.executable_name] = fake_executable(target_obj)
        modes = {key: 0o644 for key in assets}
        modes[target_obj.executable_name] = 0o755
        if target_obj.goos == "windows":
            data = make_zip(members, modes)
        else:
            data = make_tar_gz(members, modes)
        path = dist / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        archives[target_obj.stem] = {"name": name, "size": len(data), "sha256": hashlib.sha256(data).hexdigest()}
    dist.mkdir(parents=True, exist_ok=True)
    (dist / "checksums.txt").write_text(
        "\n".join(f"{item['sha256']}  {item['name']}" for item in sorted(archives.values(), key=lambda item: item["name"]))
        + "\n",
        encoding="utf-8",
    )
    (dist / "CHANGELOG.md").write_text("## Changelog\n\n* change\n", encoding="utf-8")
    (dist / "metadata.json").write_text(
        json.dumps(
            {
                "project_name": "aerolatch",
                "tag": "v" + version,
                "previous_tag": "v0.6.0",
                "version": version,
                "commit": source_commit,
                "date": NOW.isoformat(),
                "runtime": {"goos": "linux", "goarch": "amd64"},
            }
        )
        + "\n",
        encoding="utf-8",
    )
    artifacts_entries = []
    for item in archives.values():
        artifacts_entries.append(
            {
                "name": item["name"],
                "path": f"dist/{item['name']}",
                "goos": next(t.goos for t in rs.TARGET_OBJECTS if item["name"].endswith(f"_{t.goos}_{t.goarch}.{t.archive_format}")),
                "goarch": next(t.goarch for t in rs.TARGET_OBJECTS if item["name"].endswith(f"_{t.goos}_{t.goarch}.{t.archive_format}")),
                "type": "Archive",
                "extra": {"Checksum": f"sha256:{item['sha256']}", "Files": [], "Format": "zip"},
            }
        )
    artifacts_entries.append({"name": "checksums.txt", "path": "dist/checksums.txt", "type": "Checksum", "extra": {}})
    (dist / "artifacts.json").write_text(json.dumps(artifacts_entries) + "\n", encoding="utf-8")
    (dist / "config.yaml").write_text("version: 2\nproject_name: aerolatch\n", encoding="utf-8")
    return archives


def make_outer_zip_from_stage(stage: Path) -> bytes:
    members = {path.name: path.read_bytes() for path in sorted(stage.iterdir()) if path.is_file()}
    return make_zip(members, {name: 0o644 for name in members}, method=zipfile.ZIP_DEFLATED)


def make_scanner_script(directory: Path) -> Path:
    script = directory / "fake_govulncheck.py"
    script.write_text(
        """#!/usr/bin/env python3
import json, os, sys, time
mode = os.environ.get("FAKE_SCANNER_MODE", "clean")
db_modified = os.environ.get("FAKE_SCANNER_DB_MODIFIED", "2026-12-16T21:59:06Z")
tail_stderr = None
if mode == "stderr_whitespace":
    tail_stderr = " \\n\\t\\n"
if mode == "stderr_late":
    tail_stderr = (" " * 65536) + "late warning\\n"
value = sys.argv[-1]
if mode == "sleep":
    time.sleep(10)
    sys.exit(0)
if mode == "exit":
    sys.stderr.write("simulated scanner failure\\n")
    sys.exit(3)
if mode == "dbfailure":
    sys.stderr.write("dial tcp: lookup vuln.go.dev: no such host\\n")
    sys.exit(2)
if mode == "stderr":
    sys.stderr.write("unexpected warning\\n")
    sys.exit(0)
if mode == "malformed":
    sys.stdout.write("{not-json")
    sys.exit(0)
if mode == "huge":
    sys.stdout.write("x" * 10000)
    sys.exit(0)
if mode == "inconsistent_db":
    parts = value.replace("\\\\", "/").split("/")
    for index, part in enumerate(parts):
        if part == "archives" and index + 1 < len(parts):
            if parts[index + 1] == "windows_arm64":
                db_modified = "2026-12-17T21:59:06Z"
            break
config = {
    "protocol_version": "v1.0.0",
    "scanner_name": "govulncheck",
    "scanner_version": "v1.11.0",
    "db": "https://vuln.go.dev",
    "db_last_modified": db_modified,
    "scan_level": "symbol",
    "scan_mode": "binary",
}
sbom = {
    "go_version": "go1.27.5",
    "modules": [
        {"path": "aerolatch", "version": "v0.0.0"},
        {"path": "stdlib", "version": "go1.27.5"},
    ],
    "roots": ["aerolatch"],
}
osv = {
    "schema_version": "1.3.1",
    "id": "GO-2026-9999",
    "modified": "2026-01-01T00:00:00Z",
    "published": "2026-01-01T00:00:00Z",
    "aliases": ["CVE-2026-0000"],
    "summary": "Test vulnerability",
    "details": "Synthetic fixture",
    "affected": [{"package": {"name": "example.com/dep", "ecosystem": "Go"}}],
    "references": [{"type": "WEB", "url": "https://example.invalid/GO-2026-9999"}],
    "credits": [],
    "database_specific": {"url": "https://pkg.go.dev/vuln/GO-2026-9999"},
}
findings = {
    "module": {"osv": "GO-2026-9999", "fixed_version": "v1.2.3", "trace": [{"module": "example.com/dep", "version": "v1.0.0"}]},
    "package": {"osv": "GO-2026-9999", "fixed_version": "v1.2.3", "trace": [{"module": "example.com/dep", "version": "v1.0.0", "package": "example.com/dep/pkg"}]},
    "symbol": {"osv": "GO-2026-9999", "fixed_version": "v1.2.3", "trace": [{"module": "example.com/dep", "version": "v1.0.0", "package": "example.com/dep/pkg", "function": "Vuln", "receiver": "T"}]},
}
messages = [
    {"config": config},
    {"progress": {"message": "Scanning your binary for known vulnerabilities..."}},
    {"SBOM": sbom},
    {"progress": {"message": "Fetching vulnerabilities from the database..."}},
]
if mode.startswith("findings_"):
    messages.append({"osv": osv})
    messages.append({"progress": {"message": "Checking the binary against the vulnerabilities..."}})
    level = mode.split("_", 1)[1]
    if level == "mixed":
        for item in findings.values():
            messages.append({"finding": item})
    else:
        messages.append({"finding": findings[level]})
else:
    messages.append({"progress": {"message": "Checking the binary against the vulnerabilities..."}})
for message in messages:
    sys.stdout.write(json.dumps(message) + "\\n")
if tail_stderr is not None:
    sys.stderr.write(tail_stderr)
""",
        encoding="utf-8",
    )
    script.chmod(0o755)
    return script


def fake_build_info(source_commit: str, target_obj: rs.Target, go_version: str = "go1.27.5") -> rs.BuildInfo:
    return rs.BuildInfo(
        go_version=go_version,
        main_path="aerolatch",
        main_module="aerolatch",
        main_version="v0.0.0",
        modules={"aerolatch": "v0.0.0"},
        settings={
            "GOOS": target_obj.goos,
            "GOARCH": target_obj.goarch,
            "CGO_ENABLED": "0",
            "-trimpath": "true",
            "vcs": "git",
            "vcs.revision": source_commit,
            "vcs.modified": "false",
            "-buildmode": "exe",
            "-compiler": "gc",
        },
    )


class FakeGitHubClient:
    def __init__(
        self,
        routes: dict[str, object],
        artifact_data: bytes | None = None,
        *,
        artifacts: dict[int, bytes] | None = None,
    ):
        self.routes = routes
        self.artifact_data = artifact_data
        self.artifacts = artifacts
        self.calls: list[tuple[str, object]] = []

    def get_json(self, path: str, params=None, *, allow_not_found: bool = False):
        self.calls.append((path, params))
        if path in self.routes:
            value = self.routes[path]
            return copy.deepcopy(value() if callable(value) else value)
        if allow_not_found:
            return None
        raise AssertionError(f"unexpected API path in test: {path} {params}")

    def download_artifact(self, artifact_id: int, destination: Path, *, max_bytes: int) -> tuple[int, str]:
        data = None
        if self.artifacts is not None and artifact_id in self.artifacts:
            data = self.artifacts[artifact_id]
        elif self.artifact_data is not None:
            data = self.artifact_data
        if data is None:
            raise AssertionError(f"no artifact data configured for {artifact_id}")
        if len(data) > max_bytes:
            raise rs.ArtifactError("artifact exceeds test limit")
        destination.write_bytes(data)
        return len(data), hashlib.sha256(data).hexdigest()


def base_routes(source_commit: str, source_tree: str) -> dict[str, object]:
    ci_jobs = []
    job_id = 1000
    for name in sorted(rs.CI_REQUIRED_SUCCESS_JOBS):
        ci_jobs.append(
            {
                "id": job_id,
                "name": name,
                "status": "completed",
                "conclusion": "success",
                "run_id": 50678407170,
                "run_attempt": 1,
                "head_sha": source_commit,
            }
        )
        job_id += 1
    ci_jobs.append(
        {
            "id": job_id,
            "name": "Authorize Go policy change (${{ needs.go-policy.outputs.base_go_version }} -> ${{ needs.go-policy.outputs.proposed_go_version }})",
            "status": "completed",
            "conclusion": "skipped",
            "run_id": 50678407170,
            "run_attempt": 1,
            "head_sha": source_commit,
        }
    )
    return {
        "/repos/loxley/aerolatch": {
            "full_name": "loxley/aerolatch",
            "id": 1431515352,
            "default_branch": "main",
        },
        "/repos/loxley/aerolatch/actions/runs/123456": {
            "id": 123456,
            "path": ".github/workflows/release-publish.yml",
            "event": "workflow_dispatch",
            "head_branch": "main",
            "head_sha": source_commit,
            "run_attempt": 1,
            "head_repository": {"full_name": "loxley/aerolatch"},
        },
        "/repos/loxley/aerolatch/git/ref/heads/main": {
            "ref": "refs/heads/main",
            "object": {"sha": source_commit},
        },
        f"/repos/loxley/aerolatch/git/commits/{source_commit}": {
            "sha": source_commit,
            "tree": {"sha": source_tree},
        },
        "/repos/loxley/aerolatch/actions/workflows/404639306/runs": {
            "workflow_runs": [
                {
                    "id": 50678407170,
                    "workflow_id": 404639306,
                    "path": ".github/workflows/ci.yml",
                    "name": "CI",
                    "event": "push",
                    "head_branch": "main",
                    "head_sha": source_commit,
                    "head_repository": {"full_name": "loxley/aerolatch"},
                    "status": "completed",
                    "conclusion": "success",
                    "run_attempt": 1,
                    "created_at": "2026-12-20T20:51:54Z",
                    "updated_at": "2026-12-20T20:53:37Z",
                }
            ]
        },
        "/repos/loxley/aerolatch/actions/runs/50678407170/jobs": {
            "total_count": len(ci_jobs),
            "jobs": ci_jobs,
        },
        "/repos/loxley/aerolatch/actions/workflows/460671328/runs": {
            "workflow_runs": [
                {
                    "id": 50678407154,
                    "workflow_id": 460671328,
                    "path": ".github/workflows/codeql.yml",
                    "name": "CodeQL",
                    "event": "push",
                    "head_branch": "main",
                    "head_sha": source_commit,
                    "head_repository": {"full_name": "loxley/aerolatch"},
                    "status": "completed",
                    "conclusion": "success",
                    "run_attempt": 1,
                    "created_at": "2026-12-20T20:51:54Z",
                    "updated_at": "2026-12-20T20:53:28Z",
                }
            ]
        },
        "/repos/loxley/aerolatch/actions/runs/50678407154/jobs": {
            "total_count": 1,
            "jobs": [
                {
                    "id": 156378200933,
                    "name": "Analyze Go",
                    "status": "completed",
                    "conclusion": "success",
                    "run_id": 50678407154,
                    "run_attempt": 1,
                    "head_sha": source_commit,
                }
            ],
        },
        "/repos/loxley/aerolatch/code-scanning/analyses": [
            {
                "id": 2448411699,
                "ref": "refs/heads/main",
                "commit_sha": source_commit,
                "created_at": "2026-12-20T20:53:13Z",
                "analysis_key": ".github/workflows/codeql.yml:analyze",
                "category": "/language:go",
                "tool": {"name": "CodeQL", "version": "2.27.7"},
                "rules_count": 34,
                "results_count": 0,
                "error": "",
                "warning_count": None,
                "error_count": None,
                "notice_count": None,
            }
        ],
        "/repos/loxley/aerolatch/releases": [
            {"id": 489286980, "tag_name": "v0.6.0", "draft": False, "prerelease": False}
        ],
        "/repos/loxley/aerolatch/git/ref/tags/v0.7.0": None,
    }


def build_validation_fixture(
    tmp: Path,
    *,
    version: str = "v0.7.0",
    scanner_mode: str = "clean",
    mutate_docs: str | None = None,
    db_modified: str = DEFAULT_DB_MODIFIED,
):
    root = tmp / "source"
    root.mkdir(parents=True)
    commit, tree = make_source_repo(root)
    dist = tmp / "dist"
    make_release_artifacts(root, version[1:], dist, source_commit=commit, mutate_docs=mutate_docs)
    stage = tmp / "stage"
    manifest_result = rs.create_build_manifest(
        source_root=root,
        dist_dir=dist,
        stage_dir=stage,
        tag=version,
        source_commit=commit,
        source_tree=tree,
        run_id=123456,
        run_attempt=1,
        go_version="go1.27.5",
        goreleaser_version=rs.GORELEASER_VERSION,
    )
    outer_data = make_outer_zip_from_stage(stage)
    outer_digest = "sha256:" + hashlib.sha256(outer_data).hexdigest()
    routes = base_routes(commit, tree)
    routes["/repos/loxley/aerolatch/actions/artifacts/555"] = {
        "id": 555,
        "name": "release-build",
        "size_in_bytes": len(outer_data),
        "digest": outer_digest,
        "expired": False,
        "expires_at": ARTIFACT_EXPIRES,
        "workflow_run": {
            "id": 123456,
            "repository_id": 1431515352,
            "head_repository_id": 1431515352,
            "head_sha": commit,
            "head_branch": "main",
        },
    }
    scanner = make_scanner_script(tmp)
    client = FakeGitHubClient(routes, outer_data)
    return {
        "root": root,
        "commit": commit,
        "tree": tree,
        "dist": dist,
        "stage": stage,
        "manifest_result": manifest_result,
        "outer_data": outer_data,
        "outer_digest": outer_digest,
        "manifest_sha": manifest_result["manifest_sha256"],
        "client": client,
        "scanner": scanner,
        "version": version,
        "db_modified": db_modified,
        "database_metadata_fetcher": FakeDatabaseMetadataFetcher(db_modified),
    }


def patch_build_info(fixture):
    commit = fixture["commit"]
    return mock.patch.object(
        rs,
        "read_go_build_info",
        side_effect=lambda executable, target_obj: fake_build_info(commit, target_obj),
    )


class PublicationFakeClient(FakeGitHubClient):
    """Test double for publication GET/mutation boundaries; never performs network I/O."""

    def __init__(self, routes: dict[str, object], artifacts: dict[int, bytes]):
        super().__init__(routes, artifacts=artifacts)
        self.mutations: list[tuple[str, object]] = []
        self.tag_create_mode = "create"
        self.tag_read_mode = "read"
        self.draft_create_mode = "create"
        self.asset_upload_mode = "upload"
        self.asset_upload_fail_after: int | None = None
        self.publish_mode = "publish"
        self.next_release_id = 9001
        self.next_asset_id = 7001
        self.draft_release: dict[str, object] | None = None
        self.assets: list[dict[str, object]] = []
        self.tag_ref: dict[str, object] | None = None

    def get_json(self, path: str, params=None, *, allow_not_found: bool = False):
        if path == "/repos/loxley/aerolatch/releases" and isinstance(self.routes.get(path), list):
            self.calls.append((path, params))
            return copy.deepcopy(self.routes[path])
        if (
            self.tag_read_mode == "fail_after_create"
            and path.startswith("/repos/loxley/aerolatch/git/ref/tags/")
            and any(name == "create_tag_ref" for name, _ in self.mutations)
        ):
            self.calls.append((path, params))
            raise rs.ApiError("simulated tag read failure", status_code=502)
        return super().get_json(path, params, allow_not_found=allow_not_found)

    def create_tag_ref(self, tag: str, sha: str) -> dict[str, object]:
        self.mutations.append(("create_tag_ref", {"tag": tag, "sha": sha}))
        if self.tag_create_mode == "ambiguous_present":
            self.tag_ref = {"ref": f"refs/tags/{tag}", "object": {"sha": sha, "type": "commit"}}
            self.routes[f"/repos/loxley/aerolatch/git/ref/tags/{tag}"] = self.tag_ref
            raise rs.AmbiguousMutationError("simulated ambiguous tag creation")
        if self.tag_create_mode == "ambiguous_absent":
            raise rs.AmbiguousMutationError("simulated ambiguous tag creation")
        if self.tag_create_mode == "fail":
            raise rs.ApiError("simulated tag creation failure", status_code=422)
        if self.tag_create_mode == "wrong_sha":
            self.tag_ref = {"ref": f"refs/tags/{tag}", "object": {"sha": "0" * 40, "type": "commit"}}
            self.routes[f"/repos/loxley/aerolatch/git/ref/tags/{tag}"] = self.tag_ref
            return copy.deepcopy(self.tag_ref)
        self.tag_ref = {"ref": f"refs/tags/{tag}", "object": {"sha": sha, "type": "commit"}}
        self.routes[f"/repos/loxley/aerolatch/git/ref/tags/{tag}"] = self.tag_ref
        return copy.deepcopy(self.tag_ref)

    def create_release(self, payload) -> dict[str, object]:
        self.mutations.append(("create_release", copy.deepcopy(dict(payload))))
        if self.draft_create_mode == "ambiguous_present":
            self._make_draft(payload)
            raise rs.AmbiguousMutationError("simulated ambiguous draft creation")
        if self.draft_create_mode == "ambiguous_absent":
            raise rs.AmbiguousMutationError("simulated ambiguous draft creation")
        if self.draft_create_mode == "fail":
            raise rs.ApiError("simulated draft creation failure", status_code=422)
        if self.draft_create_mode == "bad_metadata":
            release = self._make_draft(payload)
            release["body"] = "tampered body"
            self.routes[f"/repos/loxley/aerolatch/releases/{release['id']}"] = release
            return copy.deepcopy(release)
        if self.draft_create_mode == "bad_title":
            release = self._make_draft(payload)
            release["name"] = "tampered title"
            self.routes[f"/repos/loxley/aerolatch/releases/{release['id']}"] = release
            return copy.deepcopy(release)
        if self.draft_create_mode == "bad_upload_url":
            release = self._make_draft(payload)
            release["upload_url"] = "https://evil.example/repos/loxley/aerolatch/releases/9001/assets{?name,label}"
            return copy.deepcopy(release)
        release = self._make_draft(payload)
        return copy.deepcopy(release)

    def _make_draft(self, payload) -> dict[str, object]:
        release_id = self.next_release_id
        release: dict[str, object] = {
            "id": release_id,
            "tag_name": payload["tag_name"],
            "target_commitish": payload.get("target_commitish", "main"),
            "name": payload["name"],
            "body": payload["body"],
            "draft": True,
            "prerelease": bool(payload.get("prerelease", False)),
            "published_at": None,
            "upload_url": f"https://uploads.github.com/repos/loxley/aerolatch/releases/{release_id}/assets{{?name,label}}",
            "assets": [],
        }
        self.draft_release = release
        self.assets = []
        self.routes[f"/repos/loxley/aerolatch/releases/{release_id}"] = release
        self.routes[f"/repos/loxley/aerolatch/releases/{release_id}/assets"] = self.assets
        releases = copy.deepcopy(self.routes["/repos/loxley/aerolatch/releases"])
        releases.append(copy.deepcopy(release))
        self.routes["/repos/loxley/aerolatch/releases"] = releases
        return release

    def upload_release_asset(self, upload_url: str, release_id: int, name: str, data: bytes, content_type: str):
        rs.validate_release_upload_url(upload_url, release_id)
        self.mutations.append(("upload_release_asset", {"release_id": release_id, "name": name, "size": len(data), "content_type": content_type}))
        if self.asset_upload_fail_after is not None:
            prior_uploads = sum(1 for item_name, _ in self.mutations if item_name == "upload_release_asset")
            if prior_uploads > self.asset_upload_fail_after:
                raise rs.ApiError("simulated partial asset upload failure", status_code=502)
        if self.asset_upload_mode == "ambiguous_present":
            self._add_asset(name, data)
            raise rs.AmbiguousMutationError("simulated ambiguous asset upload")
        if self.asset_upload_mode == "ambiguous_absent":
            raise rs.AmbiguousMutationError("simulated ambiguous asset upload")
        if self.asset_upload_mode == "fail":
            raise rs.ApiError("simulated asset upload failure", status_code=502)
        if self.asset_upload_mode == "digest_null":
            asset = self._add_asset(name, data, digest=None)
            return copy.deepcopy(asset)
        if self.asset_upload_mode == "digest_bad":
            asset = self._add_asset(name, data, digest="sha256:" + "0" * 64)
            return copy.deepcopy(asset)
        if self.asset_upload_mode == "state_open":
            asset = self._add_asset(name, data, state="open")
            return copy.deepcopy(asset)
        if self.asset_upload_mode == "unexpected_asset":
            self._add_asset("unexpected.bin", b"unexpected")
            raise rs.ApiError("simulated asset upload failure", status_code=500)
        asset = self._add_asset(name, data)
        return copy.deepcopy(asset)

    def _add_asset(self, name: str, data: bytes, *, digest: str | None = "computed", state: str = "uploaded"):
        asset_id = self.next_asset_id
        self.next_asset_id += 1
        if digest == "computed":
            digest = "sha256:" + hashlib.sha256(data).hexdigest()
        asset = {
            "id": asset_id,
            "name": name,
            "state": state,
            "size": len(data),
            "digest": digest,
            "content_type": "application/octet-stream",
        }
        self.assets.append(asset)
        # refresh release view assets copy
        if self.draft_release is not None:
            self.draft_release["assets"] = copy.deepcopy(self.assets)
        return asset

    def update_release(self, release_id: int, payload) -> dict[str, object]:
        self.mutations.append(("update_release", {"release_id": release_id, "payload": copy.deepcopy(dict(payload))}))
        if self.publish_mode == "ambiguous_not_published":
            raise rs.AmbiguousMutationError("simulated ambiguous final publication")
        if self.publish_mode == "ambiguous_published":
            self._apply_publish(release_id, payload)
            raise rs.AmbiguousMutationError("simulated ambiguous final publication")
        if self.publish_mode == "fail":
            raise rs.ApiError("simulated final publication failure", status_code=422)
        if self.publish_mode == "still_draft":
            if self.draft_release is not None:
                return copy.deepcopy(self.draft_release)
            raise rs.ApiError("missing draft", status_code=404)
        release = self._apply_publish(release_id, payload)
        if self.publish_mode == "bad_verification":
            self.assets[0]["digest"] = "sha256:" + "f" * 64
            self.routes[f"/repos/loxley/aerolatch/releases/{release_id}/assets"] = self.assets
            release["assets"] = copy.deepcopy(self.assets)
        return copy.deepcopy(release)

    def _apply_publish(self, release_id: int, payload) -> dict[str, object]:
        release = self.routes.get(f"/repos/loxley/aerolatch/releases/{release_id}")
        if not isinstance(release, dict):
            raise rs.ApiError("missing draft", status_code=404)
        release["draft"] = bool(payload.get("draft", False))
        release["prerelease"] = bool(payload.get("prerelease", release.get("prerelease", False)))
        release["published_at"] = "2026-12-20T23:30:00Z" if release["draft"] is False else None
        release["assets"] = copy.deepcopy(self.assets)
        self.routes[f"/repos/loxley/aerolatch/releases/{release_id}"] = release
        releases = []
        for item in self.routes["/repos/loxley/aerolatch/releases"]:
            if isinstance(item, dict) and item.get("id") == release_id:
                releases.append(copy.deepcopy(release))
            else:
                releases.append(copy.deepcopy(item))
        self.routes["/repos/loxley/aerolatch/releases"] = releases
        if release["draft"] is False and not release["prerelease"] and str(payload.get("make_latest", "")).lower() == "true":
            self.routes["/repos/loxley/aerolatch/releases/latest"] = copy.deepcopy(release)
        return release


def build_publication_fixture(tmp: Path, *, version: str = "v0.7.0", db_modified: str = DEFAULT_DB_MODIFIED):
    validation_fixture = build_validation_fixture(tmp, version=version, db_modified=db_modified)
    root = validation_fixture["root"]
    commit = validation_fixture["commit"]
    tree = validation_fixture["tree"]
    routes = validation_fixture["client"].routes
    env = {
        "GITHUB_EVENT_NAME": "workflow_dispatch",
        "GITHUB_REF": "refs/heads/main",
        "GITHUB_REPOSITORY": "loxley/aerolatch",
        "GITHUB_WORKFLOW_REF": "loxley/aerolatch/.github/workflows/release-publish.yml@refs/heads/main",
        "GITHUB_RUN_ATTEMPT": "1",
        "GITHUB_RUN_ID": "123456",
        "GITHUB_SHA": commit,
    }
    pre_client = FakeGitHubClient(routes, artifacts={555: validation_fixture["outer_data"]})
    preflight = rs.run_preflight(
        client=pre_client,
        version=version,
        env=env,
        source_root=root,
        now_fn=lambda: NOW,
    )
    preflight_bytes = (json.dumps(preflight, indent=2, sort_keys=True) + "\n").encode("utf-8")
    preflight_sha = hashlib.sha256(preflight_bytes).hexdigest()
    preflight_zip = make_zip(
        {rs.PREFLIGHT_EVIDENCE_FILENAME: preflight_bytes},
        {rs.PREFLIGHT_EVIDENCE_FILENAME: 0o644},
        method=zipfile.ZIP_DEFLATED,
    )
    preflight_digest = "sha256:" + hashlib.sha256(preflight_zip).hexdigest()
    routes["/repos/loxley/aerolatch/actions/artifacts/444"] = {
        "id": 444,
        "name": "release-preflight",
        "size_in_bytes": len(preflight_zip),
        "digest": preflight_digest,
        "expired": False,
        "expires_at": "2026-12-27T23:12:00Z",
        "workflow_run": {
            "id": 123456,
            "repository_id": 1431515352,
            "head_repository_id": 1431515352,
            "head_sha": commit,
            "head_branch": "main",
        },
    }
    validate_client = FakeGitHubClient(
        routes,
        artifacts={444: preflight_zip, 555: validation_fixture["outer_data"]},
    )
    output = tmp / "validation-output"
    with patch_build_info(validation_fixture), mock.patch.dict(
        os.environ,
        {"FAKE_SCANNER_MODE": "clean", "FAKE_SCANNER_DB_MODIFIED": db_modified},
        clear=False,
    ):
        code, validation_manifest = rs.validate_release_artifact(
            client=validate_client,
            source_root=root,
            output_dir=output,
            version=version,
            source_commit=commit,
            source_tree=tree,
            build_artifact_id=555,
            build_artifact_digest=validation_fixture["outer_digest"],
            build_manifest_sha256=validation_fixture["manifest_sha"],
            expected_ci_run_id=50678407170,
            expected_ci_run_attempt=1,
            expected_codeql_run_id=50678407154,
            expected_codeql_analysis_id=2448411699,
            run_id=123456,
            run_attempt=1,
            preflight_artifact_id=444,
            preflight_artifact_digest=preflight_digest,
            preflight_manifest_sha256=preflight_sha,
            scanner=str(validation_fixture["scanner"]),
            database_metadata_fetcher=validation_fixture["database_metadata_fetcher"],
            now_fn=lambda: NOW,
        )
    assert code == 0, validation_manifest["validation"]
    validation_manifest_path = output / "validation-manifest.json"
    validation_manifest_bytes = validation_manifest_path.read_bytes()
    validation_manifest_sha = hashlib.sha256(validation_manifest_bytes).hexdigest()
    validation_manifest_size = len(validation_manifest_bytes)
    validation_zip = make_outer_zip_from_stage(output)
    validation_digest = "sha256:" + hashlib.sha256(validation_zip).hexdigest()
    routes["/repos/loxley/aerolatch/actions/artifacts/666"] = {
        "id": 666,
        "name": "release-validation",
        "size_in_bytes": len(validation_zip),
        "digest": validation_digest,
        "expired": False,
        "expires_at": "2027-03-20T23:13:00Z",
        "workflow_run": {
            "id": 123456,
            "repository_id": 1431515352,
            "head_repository_id": 1431515352,
            "head_sha": commit,
            "head_branch": "main",
        },
    }
    routes["/repos/loxley/aerolatch/releases/latest"] = {
        "id": 489286980,
        "tag_name": "v0.6.0",
        "draft": False,
        "prerelease": False,
    }
    env_id = 777001
    routes["/repos/loxley/aerolatch/environments/release-publish"] = {
        "id": env_id,
        "name": "release-publish",
        "can_admins_bypass": False,
        "deployment_branch_policy": {"protected_branches": False, "custom_branch_policies": True},
        "protection_rules": [
            {
                "id": 9,
                "node_id": "branch-policy-node",
                "prevent_self_review": None,
                "reviewers": None,
                "type": "branch_policy",
            },
            {
                "id": 10,
                "node_id": "node",
                "type": "required_reviewers",
                "prevent_self_review": False,
                "reviewers": [
                    {
                        "type": "User",
                        "reviewer": {
                            "id": 837283,
                            "login": "loxley",
                        },
                    }
                ],
            }
        ],
        "updated_at": "2026-12-20T22:00:00Z",
    }
    routes["/repos/loxley/aerolatch/environments/release-publish/deployment-branch-policies"] = {
        "total_count": 1,
        "branch_policies": [{"id": 11, "node_id": "bp", "name": "main", "type": "branch"}],
    }
    routes["/repos/loxley/aerolatch/actions/runs/123456/approvals"] = [
        {
            "state": "approved",
            "user": {"id": 837283, "login": "loxley"},
            "comment": "test approval",
            "environments": [
                {
                    "id": env_id,
                    "name": "release-publish",
                    "can_admins_bypass": False,
                }
            ],
        }
    ]
    client = PublicationFakeClient(
        routes,
        artifacts={444: preflight_zip, 555: validation_fixture["outer_data"], 666: validation_zip},
    )
    common = dict(
        client=client,
        source_root=root,
        version=version,
        source_commit=commit,
        source_tree=tree,
        run_id=123456,
        run_attempt=1,
        preflight_artifact_id=444,
        preflight_artifact_digest=preflight_digest,
        preflight_manifest_sha256=preflight_sha,
        build_artifact_id=555,
        build_artifact_digest=validation_fixture["outer_digest"],
        build_manifest_sha256=validation_fixture["manifest_sha"],
        validation_artifact_id=666,
        validation_artifact_digest=validation_digest,
        validation_manifest_sha256=validation_manifest_sha,
        expected_ci_run_id=50678407170,
        expected_ci_run_attempt=1,
        expected_codeql_run_id=50678407154,
        expected_codeql_analysis_id=2448411699,
    )
    binding_bundle = rs.prepare_publication_binding(**common, now_fn=lambda: NOW)
    return {
        **validation_fixture,
        **common,
        "validation_fixture": validation_fixture,
        "preflight_zip": preflight_zip,
        "preflight_digest": preflight_digest,
        "preflight_sha": preflight_sha,
        "validation_zip": validation_zip,
        "validation_digest": validation_digest,
        "validation_manifest_sha": validation_manifest_sha,
        "validation_manifest_size": validation_manifest_size,
        "validation_manifest": validation_manifest,
        "binding_bundle": binding_bundle,
        "binding_sha": binding_bundle["binding_sha256"],
        "environment_id": env_id,
        "publication_database_metadata_fetcher": FakeDatabaseMetadataFetcher(db_modified),
    }


class CanonicalDatabaseMetadataTests(unittest.TestCase):
    def valid_body(self, modified=DEFAULT_DB_MODIFIED):
        return json.dumps({"modified": modified}, separators=(",", ":")).encode("utf-8")

    def test_request_cache_bypass_headers_nonce_identity_and_tls_verification(self):
        body = self.valid_body()
        response = FakeHTTPResponse(body)
        opener = FakeMetadataOpener(response)
        nonces = iter(["nonce-one", "nonce-two"])
        with mock.patch.object(urllib.request, "build_opener", return_value=opener) as build:
            first = rs.fetch_canonical_database_metadata(
                now_fn=lambda: NOW,
                nonce_fn=lambda: next(nonces),
            )
            second = rs.fetch_canonical_database_metadata(
                now_fn=lambda: NOW,
                nonce_fn=lambda: next(nonces),
            )
        self.assertEqual(len(opener.calls), 2)
        self.assertEqual(len(build.call_args_list), 2)
        for call, expected_nonce in zip(opener.calls, ("nonce-one", "nonce-two")):
            parsed = rs.urllib.parse.urlsplit(call["url"])
            self.assertEqual(parsed.scheme, "https")
            self.assertEqual(parsed.hostname, "vuln.go.dev")
            self.assertEqual(parsed.path, "/index/db.json")
            self.assertEqual(parsed.username, None)
            self.assertEqual(parsed.password, None)
            self.assertEqual(rs.urllib.parse.parse_qs(parsed.query), {rs.DATABASE_METADATA_NONCE_PARAM: [expected_nonce]})
            headers = {key.lower(): value for key, value in call["headers"].items()}
            self.assertEqual(headers["cache-control"], "no-cache, no-store")
            self.assertEqual(headers["pragma"], "no-cache")
            self.assertNotIn("authorization", headers)
            self.assertNotIn("cookie", headers)
            self.assertEqual(call["timeout"], rs.DATABASE_METADATA_TIMEOUT_SECONDS)
            self.assertEqual(call["request"].get_method(), "GET")
        for handler in build.call_args.args:
            if isinstance(handler, urllib.request.HTTPSHandler):
                self.assertEqual(handler._context.verify_mode, ssl.CERT_REQUIRED)
                self.assertTrue(handler._context.check_hostname)
            if isinstance(handler, rs._RejectDatabaseMetadataRedirectHandler):
                break
        else:
            self.fail("redirect-rejecting handler was not installed")
        for result in (first, second):
            self.assertEqual(
                result,
                {
                    "database": rs.CANONICAL_DATABASE,
                    "metadata_url": rs.CANONICAL_DATABASE_METADATA_URL,
                    "modified": DEFAULT_DB_MODIFIED,
                    "observed_at": rs.format_timestamp(NOW),
                },
            )
            self.assertNotIn("nonce", json.dumps(result))
        real_opener = urllib.request.build_opener(
            urllib.request.HTTPSHandler(context=ssl.create_default_context()),
            rs._RejectDatabaseMetadataRedirectHandler(),
        )
        redirect_handlers = [
            handler
            for handler in real_opener.handlers
            if isinstance(handler, urllib.request.HTTPRedirectHandler)
        ]
        self.assertEqual(len(redirect_handlers), 1)
        self.assertIsInstance(redirect_handlers[0], rs._RejectDatabaseMetadataRedirectHandler)

    def test_request_url_rejects_invalid_nonce_and_redirects(self):
        for nonce in ("", "bad nonce", "abc&x=1", "a" * 129, "abc/def", None, 123):
            with self.subTest(nonce=nonce), self.assertRaises(rs.DatabaseFailure):
                rs.canonical_database_metadata_request_url(nonce)  # type: ignore[arg-type]
        with self.assertRaises(rs.DatabaseFailure):
            rs.fetch_canonical_database_metadata(
                now_fn=lambda: NOW,
                nonce_fn=lambda: "bad nonce",
                opener=FakeMetadataOpener(FakeHTTPResponse(self.valid_body())),
            )
        handler = rs._RejectDatabaseMetadataRedirectHandler()
        with self.assertRaises(rs.DatabaseFailure):
            handler.redirect_request(
                None,
                None,
                302,
                "Found",
                {},
                "https://vuln.go.dev/index/db.json?nonce=redirected",
            )

    def test_fetch_rejects_noncanonical_responses_and_sanitizes_transport_errors(self):
        nonce = "secret-nonce-123"
        request_url = rs.canonical_database_metadata_request_url(nonce)
        response_cases = (
            ("status_204", FakeHTTPResponse(self.valid_body(), status=204), "HTTP status 204"),
            (
                "redirected_url",
                FakeHTTPResponse(
                    self.valid_body(),
                    geturl_value="https://vuln.go.dev/index/db.json?nonce=other",
                ),
                "response URL mismatch",
            ),
            (
                "oversized",
                FakeHTTPResponse(b"x" * (rs.MAX_DATABASE_METADATA_BYTES + 1)),
                "exceeds size limit",
            ),
            ("invalid_utf8", FakeHTTPResponse(b"\xff"), "not UTF-8"),
            ("invalid_json", FakeHTTPResponse(b"{not-json"), "invalid JSON"),
            (
                "duplicate_key",
                FakeHTTPResponse(b'{"modified":"2026-12-16T21:59:06Z","modified":"2026-12-16T21:59:06Z"}'),
                "duplicate JSON key",
            ),
            (
                "trailing_content",
                FakeHTTPResponse(self.valid_body() + b" {}"),
                "invalid JSON",
            ),
            ("missing_field", FakeHTTPResponse(b"{}"), "exactly the modified field"),
            (
                "extra_field",
                FakeHTTPResponse(b'{"modified":"2026-12-16T21:59:06Z","extra":1}'),
                "exactly the modified field",
            ),
            ("array_root", FakeHTTPResponse(b"[]"), "exactly the modified field"),
            ("numeric_modified", FakeHTTPResponse(b'{"modified":123}'), "RFC3339"),
            (
                "non_z_modified",
                FakeHTTPResponse(b'{"modified":"2026-12-16T21:59:06+00:00"}'),
                "RFC3339",
            ),
            (
                "future_modified",
                FakeHTTPResponse(self.valid_body(rs.format_timestamp(NOW + dt.timedelta(seconds=1)))),
                "future-dated",
            ),
        )
        for label, response, expected in response_cases:
            with self.subTest(label=label):
                opener = FakeMetadataOpener(response)
                with self.assertRaisesRegex(rs.DatabaseFailure, expected):
                    rs.fetch_canonical_database_metadata(
                        now_fn=lambda: NOW,
                        nonce_fn=lambda: nonce,
                        opener=opener,
                    )
                self.assertEqual(len(opener.calls), 1)
        transport_cases = (
            (
                "http_error",
                urllib.error.HTTPError(request_url, 500, "server error", None, None),
                "HTTP 500",
            ),
            (
                "url_error",
                urllib.error.URLError(f"transport failure for {request_url} nonce={nonce}\nline2"),
                "canonical vulnerability database metadata request failed",
            ),
            (
                "timeout",
                TimeoutError(f"timed out contacting {request_url} ({nonce})"),
                "canonical vulnerability database metadata request failed",
            ),
            (
                "incomplete_read",
                http.client.IncompleteRead(b"partial"),
                "canonical vulnerability database metadata request failed",
            ),
        )
        for label, exc, expected in transport_cases:
            with self.subTest(label=label):
                with self.assertRaises(rs.DatabaseFailure) as caught:
                    rs.fetch_canonical_database_metadata(
                        now_fn=lambda: NOW,
                        nonce_fn=lambda: nonce,
                        opener=FakeMetadataOpener(exc),
                    )
                message = str(caught.exception)
                self.assertIn(expected, message)
                self.assertNotIn(request_url, message)
                self.assertNotIn(nonce, message)
                self.assertNotIn("\n", message)


class SemVerTests(unittest.TestCase):
    def test_strict_semver_acceptance_and_rejection(self):
        for value in ("v0.0.0", "v1.2.3", "v0.7.0-rc.1", "v1.0.0-alpha.1", "v1.0.0-0"):
            parsed = rs.parse_semver(value)
            self.assertEqual(parsed.tag, value)
        for value in (
            "",
            "0.7.0",
            "v1.2",
            "v01.2.3",
            "v1.2.3-01",
            "v1.2.3-",
            "v1.2.3+build",
            "v1.2.3-rc..1",
            "v1.2.3-rc_1",
            "V1.2.3",
            "v1.2.3 \n",
        ):
            with self.subTest(value=value), self.assertRaises(rs.InputError):
                rs.parse_semver(value)

    def test_numeric_and_prerelease_precedence(self):
        ordered = [
            "v0.7.0-1",
            "v0.7.0-2",
            "v0.7.0-10",
            "v0.7.0-alpha",
            "v0.7.0-alpha.1",
            "v0.7.0-alpha.beta",
            "v0.7.0-beta",
            "v0.7.0-beta.2",
            "v0.7.0-beta.11",
            "v0.7.0-rc.1",
            "v0.7.0",
            "v0.10.0",
            "v1.0.0",
        ]
        parsed = [rs.parse_semver(value) for value in ordered]
        for index in range(len(parsed) - 1):
            self.assertLess(parsed[index], parsed[index + 1])
            self.assertFalse(parsed[index] == parsed[index + 1])
        self.assertEqual(rs.parse_semver("v0.7.0").version, "0.7.0")
        self.assertTrue(rs.parse_semver("v0.7.0-rc.1").is_prerelease)
        self.assertFalse(rs.parse_semver("v0.7.0").is_prerelease)
        self.assertFalse(rs.parse_semver("v0.7.0-rc.1").make_latest)
        self.assertTrue(rs.parse_semver("v0.7.0").make_latest)


class EligibilityTests(unittest.TestCase):
    def setUp(self):
        self.env = {
            "GITHUB_EVENT_NAME": "workflow_dispatch",
            "GITHUB_REF": "refs/heads/main",
            "GITHUB_REPOSITORY": "loxley/aerolatch",
            "GITHUB_WORKFLOW_REF": "loxley/aerolatch/.github/workflows/release-publish.yml@refs/heads/main",
            "GITHUB_RUN_ATTEMPT": "1",
            "GITHUB_RUN_ID": "123456",
            "GITHUB_SHA": SOURCE_COMMIT,
        }
        self.client = FakeGitHubClient(base_routes(SOURCE_COMMIT, SOURCE_TREE))

    def test_preflight_valid_context_and_outputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            commit, tree = make_source_repo(root)
            env = dict(self.env, GITHUB_SHA=commit)
            client = FakeGitHubClient(base_routes(commit, tree))
            out = root / "github-output.txt"
            with mock.patch.dict(os.environ, {}, clear=False):
                result = rs.run_preflight(client=client, version="v0.7.0", env=env, source_root=root, now_fn=lambda: NOW)
            self.assertEqual(result["release"]["tag"], "v0.7.0")
            self.assertFalse(result["release"]["prerelease"])
            self.assertEqual(result["source"]["commit_sha"], commit)
            self.assertEqual(result["eligibility"]["codeql"]["analysis"]["results_count"], 0)
            self.assertIsNone(result["eligibility"]["codeql"]["analysis"]["warning_count"])
            rs.append_github_output(
                {"release_tag": result["release"]["tag"], "prerelease": result["release"]["prerelease"]},
                str(out),
            )
            self.assertIn("release_tag=v0.7.0\n", out.read_text())

    def test_dispatch_context_rejections(self):
        cases = [
            ("GITHUB_EVENT_NAME", "push"),
            ("GITHUB_REF", "refs/tags/v0.7.0"),
            ("GITHUB_REPOSITORY", "other/repo"),
            ("GITHUB_WORKFLOW_REF", "loxley/aerolatch/.github/workflows/ci.yml@refs/heads/main"),
            ("GITHUB_RUN_ATTEMPT", "2"),
            ("GITHUB_SHA", "not-a-sha"),
        ]
        for key, value in cases:
            with self.subTest(key=key):
                env = dict(self.env, **{key: value})
                with self.assertRaises(rs.EligibilityError):
                    rs.verify_dispatch_context(env, self.client, "v0.7.0")

    def test_dispatch_requires_exact_main_and_run_identity(self):
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/git/ref/heads/main"]["object"]["sha"] = "b" * 40
        with self.assertRaises(rs.EligibilityError):
            rs.verify_dispatch_context(self.env, FakeGitHubClient(routes), "v0.7.0")
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/actions/runs/123456"] = {
            "id": 123456,
            "path": ".github/workflows/release-publish.yml",
            "event": "workflow_dispatch",
            "head_branch": "main",
            "head_sha": SOURCE_COMMIT,
            "run_attempt": 1,
            "head_repository": {"full_name": "loxley/aerolatch"},
        }
        self.assertTrue(rs.verify_dispatch_context(self.env, FakeGitHubClient(routes), "v0.7.0"))

    def test_forward_version_and_conflicts(self):
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/releases"] = [
            {"tag_name": "v0.6.0", "draft": False},
            {"tag_name": "v0.7.0-rc.1", "draft": False},
        ]
        for version in ("v0.7.0-rc.2", "v0.7.0", "v0.8.0"):
            with self.subTest(version=version):
                rs.verify_version_eligibility(FakeGitHubClient(routes), rs.parse_semver(version))
        for version in ("v0.6.0", "v0.6.1", "v0.7.0-rc.1"):
            with self.subTest(version=version), self.assertRaises(rs.EligibilityError):
                rs.verify_version_eligibility(FakeGitHubClient(routes), rs.parse_semver(version))

    def test_conflicting_draft_and_tag_ref_rejected(self):
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/releases"] = [{"tag_name": "v0.7.0", "draft": True}]
        with self.assertRaises(rs.EligibilityError):
            rs.verify_version_eligibility(FakeGitHubClient(routes), rs.parse_semver("v0.7.0"))
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/git/ref/tags/v0.7.0"] = {"ref": "refs/tags/v0.7.0"}
        with self.assertRaises(rs.EligibilityError):
            rs.verify_version_eligibility(FakeGitHubClient(routes), rs.parse_semver("v0.7.0"))

    def test_ci_evidence_exact_jobs_and_failures(self):
        evidence = rs.fetch_ci_evidence(self.client, SOURCE_COMMIT)
        self.assertEqual(evidence["id"], 50678407170)
        self.assertEqual(len(evidence["jobs"]), 10)
        self.assertEqual(evidence["status"], "completed")
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/actions/workflows/404639306/runs"]["workflow_runs"] = []
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_ci_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/actions/runs/50678407170/jobs"]["jobs"][0]["conclusion"] = "failure"
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_ci_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/actions/workflows/404639306/runs"]["workflow_runs"].append(
            copy.deepcopy(routes["/repos/loxley/aerolatch/actions/workflows/404639306/runs"]["workflow_runs"][0])
        )
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_ci_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        auth = next(job for job in routes["/repos/loxley/aerolatch/actions/runs/50678407170/jobs"]["jobs"] if job["name"].startswith(rs.AUTHORIZATION_JOB_PREFIX))
        auth["conclusion"] = "success"
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_ci_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)

    def test_codeql_evidence_and_ambiguous_or_failed(self):
        evidence = rs.fetch_codeql_evidence(self.client, SOURCE_COMMIT)
        self.assertEqual(evidence["analysis"]["id"], 2448411699)
        self.assertIsNone(evidence["analysis"]["error_count"])
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/code-scanning/analyses"] = []
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_codeql_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/code-scanning/analyses"][0]["results_count"] = 1
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_codeql_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/code-scanning/analyses"].append(
            copy.deepcopy(routes["/repos/loxley/aerolatch/code-scanning/analyses"][0])
        )
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_codeql_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/actions/workflows/460671328/runs"]["workflow_runs"][0]["conclusion"] = "failure"
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_codeql_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)
        routes = base_routes(SOURCE_COMMIT, SOURCE_TREE)
        routes["/repos/loxley/aerolatch/code-scanning/analyses"][0]["error"] = "upload failed"
        with self.assertRaises(rs.EligibilityError):
            rs.fetch_codeql_evidence(FakeGitHubClient(routes), SOURCE_COMMIT)


class ProtocolParserTests(unittest.TestCase):
    def config(self, **updates):
        value = {
            "protocol_version": "v1.0.0",
            "scanner_name": "govulncheck",
            "scanner_version": "v1.11.0",
            "db": "https://vuln.go.dev",
            "db_last_modified": DEFAULT_DB_MODIFIED,
            "scan_level": "symbol",
            "scan_mode": "binary",
        }
        value.update(updates)
        return {"config": value}

    def sbom(self, **updates):
        value = {
            "go_version": "go1.27.5",
            "modules": [
                {"path": "aerolatch", "version": "v0.0.0"},
                {"path": "stdlib", "version": "go1.27.5"},
            ],
            "roots": ["aerolatch"],
        }
        value.update(updates)
        return {"SBOM": value}

    def osv(self, osv_id="GO-2026-0001", **updates):
        value = {
            "schema_version": "1.3.1",
            "id": osv_id,
            "modified": "2026-01-01T00:00:00Z",
            "published": "2026-01-01T00:00:00Z",
            "aliases": [],
            "summary": "example",
            "details": "details",
            "affected": [],
            "references": [],
            "credits": [],
            "database_specific": {},
        }
        value.update(updates)
        return {"osv": value}

    def finding(self, level="symbol", osv_id="GO-2026-0001", **updates):
        frame = {"module": "example.com/dep", "version": "v1.0.0"}
        if level in ("package", "symbol"):
            frame["package"] = "example.com/dep/pkg"
        if level == "symbol":
            frame["function"] = "Vuln"
            frame["receiver"] = "T"
        value = {"osv": osv_id, "fixed_version": "v1.2.3", "trace": [frame]}
        value.update(updates)
        return {"finding": value}

    def stream(self, messages):
        return "\n".join(json.dumps(item) for item in messages) + "\n"

    def test_clean_stream_and_duplicate_identical_osv(self):
        messages = [
            self.config(),
            {"progress": {"message": "scan"}},
            self.sbom(),
            {"progress": {"message": "fetch"}},
            self.osv(),
            self.osv(),
            {"progress": {"message": "check"}},
        ]
        config, sbom, findings, metadata = rs.parse_binary_scanner_stream(self.stream(messages))
        self.assertEqual(config["scan_mode"], "binary")
        self.assertNotIn("go_version", config)
        self.assertEqual(sbom["roots"], ["aerolatch"])
        self.assertEqual(findings, [])
        self.assertEqual(metadata["duplicate_identical_osv_count"], 1)

    def test_config_has_exact_observed_fields(self):
        config = dict(self.config()["config"])
        config["go_version"] = "go1.27.5"
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([{"config": config}, self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(protocol_version="v0.1.0"), self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(scan_mode="source"), self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(scan_level="package"), self.sbom()]))
        with self.assertRaises(rs.DatabaseFailure):
            rs.parse_binary_scanner_stream(self.stream([self.config(db="https://example.com"), self.sbom()]))
        with self.assertRaises(rs.DatabaseFailure):
            rs.parse_binary_scanner_stream(self.stream([self.config(db_last_modified="not-a-time"), self.sbom()]))

    def test_missing_or_duplicate_required_records(self):
        for messages in (
            [self.sbom()],
            [self.config()],
            [self.config(), self.sbom(), self.sbom()],
            [self.config(), self.sbom(), self.config()],
            [self.config(), self.osv()],
            [self.config(), self.sbom(), self.finding()],
        ):
            with self.subTest(messages=messages), self.assertRaises(rs.ProtocolError):
                rs.parse_binary_scanner_stream(self.stream(messages))

    def test_finding_trace_classification_and_position_rejection(self):
        for level in ("symbol", "package", "module"):
            messages = [self.config(), self.sbom(), self.osv(), self.finding(level)]
            _, _, findings, _ = rs.parse_binary_scanner_stream(self.stream(messages))
            self.assertEqual([item.level for item in findings], [level])
            self.assertEqual(len(findings[0].trace), 1)
            self.assertNotIn("position", findings[0].trace[0])
        bad_trace = self.finding()["finding"]
        bad_trace["trace"][0]["position"] = {"filename": "x.go", "offset": 0, "line": 1, "column": 1}
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), self.osv(), {"finding": bad_trace}]))
        multi = self.finding()["finding"]
        multi["trace"].append({"module": "aerolatch"})
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), self.osv(), {"finding": multi}]))
        receiver_without_function = self.finding(level="module")["finding"]
        receiver_without_function["trace"][0]["receiver"] = "T"
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(
                self.stream([self.config(), self.sbom(), self.osv(), {"finding": receiver_without_function}])
            )

    def test_osv_validation_unknown_reference_and_conflict(self):
        messages = [self.config(), self.sbom(), self.osv(), self.finding("symbol")]
        _, _, findings, _ = rs.parse_binary_scanner_stream(self.stream(messages))
        self.assertTrue(findings)
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), self.finding()]))
        conflicted = self.osv(summary="changed")
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), self.osv(), conflicted]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), self.osv(osv_id="NOT-GO")]))

    def test_malformed_duplicate_keys_types_ordering_trailing(self):
        messages = [self.config(), self.sbom(), {"progress": {"message": "ok"}}]
        raw = self.stream(messages)
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(raw + '{"progress":{"message":"x"}} trailing')
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream('{"config":{"protocol_version":"v1.0.0","protocol_version":"v1.0.0"}}')
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), {"progress": {"message": 123}}, self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), {"unknown": {}}, self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), {"progress": {"message": "ok", "extra": 1}}, self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), {"progress": {"message": "ok", "time": "bad"}}]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.osv(), self.sbom()]))
        with self.assertRaises(rs.ProtocolError):
            rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom(), {"message": "x"}]))

    def test_sbom_cross_check_against_build_info(self):
        _, sbom, _, _ = rs.parse_binary_scanner_stream(self.stream([self.config(), self.sbom()]))
        info = fake_build_info(SOURCE_COMMIT, rs.TARGET_OBJECTS[0])
        rs.validate_sbom_against_build_info(sbom, info)
        bad = dict(sbom, modules=[{"path": "aerolatch", "version": "v9.9.9"}, {"path": "stdlib", "version": "go1.27.5"}])
        with self.assertRaises(rs.ProtocolError):
            rs.validate_sbom_against_build_info(bad, info)
        bad_roots = dict(sbom, roots=["other"])
        with self.assertRaises(rs.ProtocolError):
            rs.validate_sbom_against_build_info(bad_roots, info)


class ArchiveAndMetadataTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.source_root = self.root / "source"
        self.source_root.mkdir()
        self.commit, self.tree = make_source_repo(self.source_root)
        self.assets = source_asset_bytes(self.source_root)
        self.specs = {name: {"mode": 0o644, "max_size": 1024 * 1024} for name in self.assets}
        self.specs["aerolatch"] = {"mode": 0o755, "max_size": 1024 * 1024}

    def tearDown(self):
        self.tmp.cleanup()

    def members(self, exe_name="aerolatch", docs_override=None):
        members = dict(self.assets)
        if docs_override:
            members["docs/quality.md"] = docs_override
        members[exe_name] = fake_executable(rs.TARGET_OBJECTS[0])
        return members

    def test_valid_tar_and_zip_extraction(self):
        members = self.members()
        modes = {name: 0o644 for name in members}
        modes["aerolatch"] = 0o755
        tar_path = self.root / "valid.tar.gz"
        tar_path.write_bytes(make_tar_gz(members, modes))
        dest = self.root / "tar-out"
        meta = rs.validate_and_extract_targz(tar_path, dest, self.specs)
        self.assertEqual(meta["total_content_bytes"], sum(len(v) for v in members.values()))
        self.assertTrue((dest / "files" / "aerolatch").is_file())
        zip_path = self.root / "valid.zip"
        zip_path.write_bytes(make_zip(members, modes))
        dest2 = self.root / "zip-out"
        meta2 = rs.validate_and_extract_zip(
            zip_path, dest2, self.specs, max_compressed_bytes=1024 * 1024, max_extracted_bytes=1024 * 1024, max_entries=32
        )
        self.assertEqual(meta2["total_content_bytes"], sum(len(v) for v in members.values()))
        self.assertTrue((dest2 / "files" / "aerolatch").is_file())

    def test_tar_rejects_pax_traversal_links_trailing_malformed(self):
        members = self.members()
        modes = {name: 0o755 if name == "aerolatch" else 0o644 for name in members}
        for typeflag in (b"2", b"5", b"1", b"x"):
            header = tar_header("bad", 0, 0o644, typeflag=typeflag)
            raw = gzip.compress(header + b"\0" * 1024, mtime=0)
            with self.subTest(typeflag=typeflag), self.assertRaises(rs.ArchiveError):
                rs.validate_and_extract_targz(self._write_tar(raw), self.root / f"bad-{typeflag!r}", self.specs)
        cases = {
            "pax": make_tar_gz(members, modes, header_mutator=lambda name, header: header[:156] + b"x" + header[157:]),
            "trailing": make_tar_gz(members, modes, trailing_bytes=b"junk"),
            "one-zero": make_tar_gz(members, modes, trailing_zero_blocks=1),
        }
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(self._write_tar(cases["pax"]), self.root / "o1", self.specs)
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(self._write_tar(cases["trailing"]), self.root / "o2", self.specs)
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(self._write_tar(cases["one-zero"]), self.root / "o3", self.specs)
        unsafe = dict(members)
        unsafe["../escape"] = b"x"
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(
                self._write_tar(make_tar_gz(unsafe, modes)), self.root / "o4", {**self.specs, "../escape": {"mode": 0o644, "max_size": 1024}}
            )
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(
                self._write_tar(make_tar_gz(members, modes)), self.root / "o4b", self.specs, max_members=1
            )
        truncated = make_tar_gz(members, modes)[:-8]
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(self._write_tar(truncated), self.root / "o5", self.specs)
        with self.assertRaises(rs.ArchiveError):
            rs.validate_and_extract_targz(self._write_tar(b"not gzip"), self.root / "o6", self.specs)

    def _write_tar(self, data: bytes) -> Path:
        path = self.root / f"tar-{time.time_ns()}.tar.gz"
        path.write_bytes(data)
        return path

    def test_zip_rejects_traversal_duplicate_links_comment_trailing_encryption_limits(self):
        members = self.members()
        modes = {name: 0o644 for name in members}
        modes["aerolatch"] = 0o755
        valid = make_zip(members, modes)
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(valid + b"trailing"), self.root / "z1", self.specs)
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(valid[:-8]), self.root / "z2", self.specs)
        commented = make_zip(members, modes, comment=b"comment")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(commented), self.root / "z3", self.specs)
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(valid), self.root / "z4", self.specs, max_compressed_bytes=10
            )
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(valid), self.root / "z5", {name: {"mode": 0o644, "max_size": 1} for name in members}
            )
        unsafe = dict(members)
        unsafe["/abs"] = b"x"
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(make_zip(unsafe, modes)), self.root / "z6", {**self.specs, "/abs": {"mode": 0o644, "max_size": 1024}}
            )
        backslash = dict(members)
        backslash["docs\\bad.md"] = b"x"
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(make_zip(backslash, modes)), self.root / "z7", {**self.specs, "docs\\bad.md": {"mode": 0o644, "max_size": 1024}}
            )
        wrong_mode = make_zip(members, {**modes, "aerolatch": 0o644})
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(wrong_mode), self.root / "z8", self.specs)
        # Corrupt CRC / data byte in a stored archive.
        stored = bytearray(make_zip(members, modes, method=zipfile.ZIP_STORED))
        idx = stored.find(b"README.md")
        stored[idx + len(b"README.md") + 10] ^= 0xFF
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(bytes(stored)), self.root / "z9", self.specs)
        # Encrypted flag bit.
        flagged = bytearray(valid)
        # Modify first local header flag and central header flag; exact CRC would still be valid but flags reject.
        local = flagged.find(b"PK\x03\x04")
        flagged[local + 6] |= 0x1
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(bytes(flagged)), self.root / "z10", self.specs)
        # Directory entry, symlink, duplicate/case-colliding names and member count.
        dir_buf = io.BytesIO()
        with zipfile.ZipFile(dir_buf, "w") as zf:
            info = zipfile.ZipInfo("dir/", date_time=(2026, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.external_attr = (stat.S_IFDIR | 0o755) << 16
            zf.writestr(info, b"")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(dir_buf.getvalue()), self.root / "z11", {"dir/": {"mode": 0o644, "max_size": 1024}}
            )
        link_buf = io.BytesIO()
        with zipfile.ZipFile(link_buf, "w") as zf:
            info = zipfile.ZipInfo("link", date_time=(2026, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.external_attr = (stat.S_IFLNK | 0o777) << 16
            zf.writestr(info, b"target")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(link_buf.getvalue()), self.root / "z12", {"link": {"mode": 0o644, "max_size": 1024}}
            )
        dup_buf = io.BytesIO()
        with zipfile.ZipFile(dup_buf, "w") as zf:
            for name in ("same", "same"):
                info = zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
                info.create_system = 3
                info.external_attr = (stat.S_IFREG | 0o644) << 16
                zf.writestr(info, b"x")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(dup_buf.getvalue()), self.root / "z13", {"same": {"mode": 0o644, "max_size": 1024}}
            )
        case_buf = io.BytesIO()
        with zipfile.ZipFile(case_buf, "w") as zf:
            for name in ("README.md", "readme.md"):
                info = zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
                info.create_system = 3
                info.external_attr = (stat.S_IFREG | 0o644) << 16
                zf.writestr(info, b"x")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(case_buf.getvalue()),
                self.root / "z14",
                {"README.md": {"mode": 0o644, "max_size": 1024}, "readme.md": {"mode": 0o644, "max_size": 1024}},
            )
        many_members = {f"f{index}": b"x" for index in range(33)}
        many_modes = {name: 0o644 for name in many_members}
        many_specs = {name: {"mode": 0o644, "max_size": 1024} for name in many_members}
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(
                self._write_zip(make_zip(many_members, many_modes)),
                self.root / "z15",
                many_specs,
                max_entries=32,
                max_compressed_bytes=1024 * 1024,
                max_extracted_bytes=1024 * 1024,
            )

    def test_zip_extended_timestamp_extra_contract(self):
        members = self.members()
        modes = {name: 0o644 for name in members}
        modes["aerolatch"] = 0o755

        def build_with_extra(extra_for=None):
            buffer = io.BytesIO()
            with zipfile.ZipFile(buffer, "w") as zf:
                for name, data in members.items():
                    info = zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
                    info.create_system = 3
                    info.compress_type = zipfile.ZIP_DEFLATED
                    info.external_attr = (stat.S_IFREG | modes[name]) << 16
                    info.internal_attr = 0
                    extra = b"UT\x05\x00\x01" + (1797802844).to_bytes(4, "little")
                    info.extra = extra_for(name, extra) if extra_for else extra
                    zf.writestr(info, data)
            return buffer.getvalue()

        good = self._write_zip(build_with_extra())
        dest = self.root / "zip-extra-out"
        meta = rs.validate_and_extract_zip(
            good, dest, self.specs, max_compressed_bytes=1024 * 1024, max_extracted_bytes=1024 * 1024, max_entries=32
        )
        self.assertEqual(meta["total_content_bytes"], sum(len(value) for value in members.values()))
        self.assertTrue((dest / "files" / "aerolatch").is_file())

        bad_extras = {
            "unknown-id": b"XX\x05\x00\x01" + (1797802844).to_bytes(4, "little"),
            "wrong-length": b"UT\x06\x00\x01" + (1797802844).to_bytes(4, "little"),
            "zero-mtime": b"UT\x05\x00\x01" + (0).to_bytes(4, "little"),
            "truncated": b"UT\x05\x00\x01" + b"\x00\x01",
            "two-fields": b"UT\x05\x00\x01" + (1797802844).to_bytes(4, "little") + b"UT\x05\x00\x01" + (1797802844).to_bytes(4, "little"),
        }
        for label, bad_extra in bad_extras.items():
            with self.subTest(label=label):
                data = build_with_extra(lambda name, good_extra, bad=bad_extra: bad if name == "README.md" else good_extra)
                with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
                    rs.validate_and_extract_zip(self._write_zip(data), self.root / f"zip-extra-{label}", self.specs)
        # Local-only extra bytes must match the central directory field.
        local_mismatch = bytearray(build_with_extra())
        local_pos = local_mismatch.find(b"PK\x03\x04")
        name_len = int.from_bytes(local_mismatch[local_pos + 26 : local_pos + 28], "little")
        extra_pos = local_pos + 30 + name_len
        self.assertEqual(local_mismatch[extra_pos : extra_pos + 2], b"UT")
        local_mismatch[extra_pos : extra_pos + 9] = b"XX\x05\x00\x01" + (1797802844).to_bytes(4, "little")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(bytes(local_mismatch)), self.root / "zip-extra-local", self.specs)

    def _write_zip(self, data: bytes) -> Path:
        path = self.root / f"zip-{time.time_ns()}.zip"
        path.write_bytes(data)
        return path

    def test_zip_streaming_descriptors_extended_timestamps_and_gaps(self):
        members = self.members()
        modes = {name: 0o644 for name in members}
        modes["aerolatch"] = 0o755
        expected_total = sum(len(value) for value in members.values())
        for label, kwargs in (
            ("signed", {}),
            ("unsigned", {"signed_descriptor": False}),
            ("no-extra", {"extended_timestamp": False}),
        ):
            with self.subTest(label=label):
                raw = make_streaming_zip(members, modes, **kwargs)
                dest = self.root / f"streaming-{label}"
                meta = rs.validate_and_extract_zip(
                    self._write_zip(raw),
                    dest,
                    self.specs,
                    max_compressed_bytes=1024 * 1024,
                    max_extracted_bytes=1024 * 1024,
                    max_entries=32,
                )
                self.assertEqual(meta["total_content_bytes"], expected_total)
                self.assertTrue((dest / "files" / "aerolatch").is_file())
        bad_raw = make_streaming_zip(members, modes, corrupt_descriptor=True)
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(bad_raw), self.root / "streaming-bad-descriptor", self.specs)
        gap_raw = make_streaming_zip(members, modes, gap_before_central=b"hidden-bytes")
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(gap_raw), self.root / "streaming-gap", self.specs)
        hidden_members = dict(members)
        hidden_members["README.md"] = b"hello" + (b"X" * 95)
        hidden_raw = make_streaming_zip(hidden_members, modes, declared_sizes={"README.md": 5})
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(hidden_raw), self.root / "streaming-hidden-deflate", self.specs)
        stored_members = dict(members)
        stored_members["README.md"] = b"hello" + b"extra"
        stored_raw = make_streaming_zip(
            stored_members,
            modes,
            method=zipfile.ZIP_STORED,
            declared_sizes={"README.md": 5},
        )
        with self.assertRaises((rs.ArchiveError, rs.ArtifactError)):
            rs.validate_and_extract_zip(self._write_zip(stored_raw), self.root / "streaming-stored-mismatch", self.specs)

    def test_executable_format_and_machine_validation(self):
        for target_obj in rs.TARGET_OBJECTS:
            path = self.root / f"exe-{target_obj.stem}"
            path.write_bytes(fake_executable(target_obj))
            fmt = rs.detect_executable_format(path, target_obj)
            self.assertIn(fmt["format"], ("ELF", "Mach-O", "PE"))
            wrong = rs.Target("linux" if target_obj.goos != "linux" else "windows", target_obj.goarch)
            with self.assertRaises(rs.ArchiveError):
                rs.detect_executable_format(path, wrong)
        bad_elf = self.root / "bad-elf"
        bad_elf.write_bytes(b"\x7fELF" + b"\0" * 60)
        with self.assertRaises(rs.ArchiveError):
            rs.detect_executable_format(bad_elf, rs.TARGET_OBJECTS[0])

    def test_build_info_parser_and_verify(self):
        text = f"""/tmp/aerolatch: go1.27.5
\tpath\taerolatch
\tmod\taerolatch\tv0.6.1-0.20261220205151-5dc506f4c6ee
\tdep\tgolang.org/x/sys\tv0.51.0\th1:abc=
\tbuild\t-buildmode=exe
\tbuild\t-compiler=gc
\tbuild\t-trimpath=true
\tbuild\tCGO_ENABLED=0
\tbuild\tGOARCH=amd64
\tbuild\tGOOS=linux
\tbuild\tvcs=git
\tbuild\tvcs.revision={SOURCE_COMMIT}
\tbuild\tvcs.time=2026-12-20T20:51:51Z
\tbuild\tvcs.modified=false
"""
        info = rs.parse_go_version_m_output(text)
        self.assertEqual(info.go_version, "go1.27.5")
        self.assertEqual(info.settings["vcs.revision"], SOURCE_COMMIT)
        rs.verify_build_info(info, source_commit=SOURCE_COMMIT, expected_go_version="go1.27.5")
        with self.assertRaises(rs.ArchiveError):
            rs.verify_build_info(info, source_commit="0" * 40, expected_go_version="go1.27.5")
        with self.assertRaises(rs.ArchiveError):
            rs.verify_build_info(info, source_commit=SOURCE_COMMIT, expected_go_version="go1.27.4")
        bad = text.replace("vcs.modified=false", "vcs.modified=true")
        with self.assertRaises(rs.ArchiveError):
            rs.verify_build_info(rs.parse_go_version_m_output(bad), source_commit=SOURCE_COMMIT, expected_go_version="go1.27.5")

    def test_source_asset_hashes_and_manifest_metadata(self):
        assets = rs.source_asset_hashes(self.source_root, self.commit, self.tree)
        names = {item["path"] for item in assets}
        self.assertIn("README.md", names)
        self.assertIn("LICENSE", names)
        self.assertIn("NOTICE", names)
        self.assertIn("THIRD_PARTY_NOTICES.md", names)
        self.assertIn("docs/quality.md", names)
        with self.assertRaises(rs.ArchiveError):
            rs.source_asset_hashes(self.source_root, self.commit, "0" * 40)
        write(self.source_root / "README.md", "# dirty\n")
        with self.assertRaises(rs.EligibilityError):
            rs.verify_git_checkout(self.source_root, self.commit, self.tree)

    def test_checksum_file_validation(self):
        archives = [{"name": f"archive{index}.tar.gz", "sha256": chr(ord("a") + index) * 64} for index in range(6)]
        good = self.root / "checksums.txt"
        good.write_text(
            "".join(f"{item['sha256']}  {item['name']}\n" for item in archives), encoding="utf-8"
        )
        self.assertEqual(
            rs._read_and_verify_checksums(good, archives, rs.parse_semver("v0.7.0"))["size"],
            len(good.read_bytes()),
        )
        bad = self.root / "bad-checksums.txt"
        bad.write_text(
            "".join(
                f"{('f' * 64) if index == 1 else item['sha256']}  {item['name']}\n"
                for index, item in enumerate(archives)
            ),
            encoding="utf-8",
        )
        with self.assertRaises(rs.ArtifactError):
            rs._read_and_verify_checksums(bad, archives, rs.parse_semver("v0.7.0"))
        good.write_text(
            "".join(f"{item['sha256']}  {item['name']}\n" for item in archives[:5]), encoding="utf-8"
        )
        with self.assertRaises(rs.ArtifactError):
            rs._read_and_verify_checksums(good, archives, rs.parse_semver("v0.7.0"))


class BuildManifestAndValidationTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)

    def tearDown(self):
        self.tmp.cleanup()

    def test_create_build_manifest_and_validator_clean_pass(self):
        fixture = build_validation_fixture(self.root)
        self.assertEqual(fixture["manifest_result"]["manifest"]["schema_version"], 1)
        self.assertEqual(len(fixture["manifest_result"]["manifest"]["archives"]), 6)
        self.assertNotIn("id", fixture["manifest_result"]["manifest"])
        self.assertNotIn("digest", fixture["manifest_result"]["manifest"])
        self.assertEqual(
            fixture["manifest_result"]["manifest"]["build"],
            {
                "command": "goreleaser release --clean --skip=publish "
                "--release-footer-tmpl .github/release-footer.md.tmpl",
                "local_tag_created": True,
                "local_tag_pushed": False,
            },
        )
        output = self.root / "validation-output"
        with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(
                client=fixture["client"],
                source_root=fixture["root"],
                output_dir=output,
                version=fixture["version"],
                source_commit=fixture["commit"],
                source_tree=fixture["tree"],
                build_artifact_id=555,
                build_artifact_digest=fixture["outer_digest"],
                build_manifest_sha256=fixture["manifest_sha"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                scanner=str(fixture["scanner"]),
                database_metadata_fetcher=fixture["database_metadata_fetcher"],
                now_fn=lambda: NOW,
            )
        self.assertEqual(code, 0, manifest["validation"])
        self.assertEqual(manifest["validation"]["status"], "PASS")
        self.assertEqual(manifest["binary_scan"]["overall_status"], "PASS")
        self.assertEqual(len(manifest["archive_validation"]), 6)
        self.assertEqual(len(manifest["validated_assets"]), 7)
        self.assertEqual(
            [item["target"] for item in manifest["binary_scan"]["targets"]],
            ["linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"],
        )
        self.assertEqual(manifest["validation"]["max_publication_age_seconds"], 86400)
        self.assertTrue((output / "validation-manifest.json").is_file())
        self.assertTrue((output / "report.md").is_file())
        for target_obj in rs.TARGET_OBJECTS:
            self.assertTrue((output / f"{target_obj.stem}.json").is_file())
            self.assertTrue((output / f"{target_obj.stem}.stderr.log").is_file())
            self.assertTrue((output / f"{target_obj.stem}.txt").is_file())
        report = (output / "report.md").read_text(encoding="utf-8")
        self.assertIn("PASS", report)
        self.assertIn("does not create tags or releases", report)
        self.assertIn("no terminal record", report)
        verify_kwargs = {
            "semver": rs.parse_semver(fixture["version"]),
            "source_commit": fixture["commit"],
            "source_tree": fixture["tree"],
            "source_assets": rs.source_asset_hashes(
                fixture["root"], fixture["commit"], fixture["tree"]
            ),
            "outer_files": fixture["stage"],
            "expected_run_id": 123456,
        }
        valid_build_manifest = fixture["manifest_result"]["manifest"]
        rs._verify_build_manifest(valid_build_manifest, **verify_kwargs)
        for legacy_command in (
            "goreleaser release --clean --skip=publish",
            "goreleaser release --clean --skip=publish --release-footer-tmpl .github/other.md.tmpl",
        ):
            with self.subTest(legacy_command=legacy_command):
                mutated_manifest = copy.deepcopy(valid_build_manifest)
                mutated_manifest["build"]["command"] = legacy_command
                with self.assertRaisesRegex(
                    rs.ArtifactError, "build manifest build provenance mismatch"
                ):
                    rs._verify_build_manifest(mutated_manifest, **verify_kwargs)

    def test_validator_exit_zero_findings_all_levels_block_and_retain_evidence(self):
        for level in ("symbol", "package", "module", "mixed"):
            with self.subTest(level=level), tempfile.TemporaryDirectory() as tmp_text:
                tmp = Path(tmp_text)
                fixture = build_validation_fixture(tmp)
                output = tmp / "validation-output"
                with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": f"findings_{level}"}, clear=False):
                    code, manifest = rs.validate_release_artifact(
                        client=fixture["client"],
                        source_root=fixture["root"],
                        output_dir=output,
                        version=fixture["version"],
                        source_commit=fixture["commit"],
                        source_tree=fixture["tree"],
                        build_artifact_id=555,
                        build_artifact_digest=fixture["outer_digest"],
                        build_manifest_sha256=fixture["manifest_sha"],
                        expected_ci_run_id=50678407170,
                        expected_ci_run_attempt=1,
                        expected_codeql_run_id=50678407154,
                        expected_codeql_analysis_id=2448411699,
                        run_id=123456,
                        run_attempt=1,
                        scanner=str(fixture["scanner"]),
                        database_metadata_fetcher=fixture["database_metadata_fetcher"],
                        now_fn=lambda: NOW,
                    )
                self.assertEqual(code, 1)
                self.assertEqual(manifest["validation"]["status"], "FAIL")
                self.assertIn("FAIL_BINARY_FINDINGS", manifest["validation"]["failure_codes"])
                self.assertEqual(manifest["binary_scan"]["overall_status"], "FAIL_BINARY_FINDINGS")
                self.assertTrue(all(t["status"] == "FAIL_BINARY_FINDINGS" for t in manifest["binary_scan"]["targets"]))
                self.assertTrue((output / "validation-manifest.json").is_file())
                self.assertTrue((output / "report.md").is_file())
                report = (output / "report.md").read_text(encoding="utf-8")
                self.assertIn("Unique OSV IDs", report)
                self.assertIn("GO-2026-9999", report)
                if level == "mixed":
                    self.assertIn("<code>3</code> (", report)
                else:
                    self.assertIn("<code>1</code> (", report)

    def test_validator_execution_protocol_database_failures(self):
        cases = [
            ("exit", "FAIL_EXECUTION", {}),
            ("stderr", "FAIL_EXECUTION", {}),
            ("stderr_whitespace", "FAIL_EXECUTION", {}),
            ("stderr_late", "FAIL_EXECUTION", {}),
            ("dbfailure", "FAIL_DATABASE", {}),
            ("malformed", "FAIL_PROTOCOL", {}),
            ("inconsistent_db", "FAIL_DATABASE", {}),
            ("clean", "FAIL_DATABASE", {"FAKE_SCANNER_DB_MODIFIED": "2999-01-01T00:00:00Z"}),
            ("huge", "FAIL_EXECUTION", {"PATCH_HUGE": "1"}),
            ("sleep", "FAIL_EXECUTION", {"PATCH_TIMEOUT": "1"}),
        ]
        for mode, expected_code, extra_env in cases:
            with self.subTest(mode=mode, extra=extra_env), tempfile.TemporaryDirectory() as tmp_text:
                tmp = Path(tmp_text)
                fixture = build_validation_fixture(tmp)
                output = tmp / "validation-output"
                env = {"FAKE_SCANNER_MODE": mode}
                env.update({k: v for k, v in extra_env.items() if k.startswith("FAKE_")})
                patches = [patch_build_info(fixture), mock.patch.dict(os.environ, env, clear=False)]
                if extra_env.get("PATCH_HUGE"):
                    patches.append(mock.patch.object(rs, "MAX_SCANNER_STDOUT_BYTES", 100))
                if extra_env.get("PATCH_TIMEOUT"):
                    patches.append(mock.patch.object(rs, "SCANNER_TIMEOUT_SECONDS", 0.2))
                for patcher in patches:
                    patcher.start()
                try:
                    code, manifest = rs.validate_release_artifact(
                        client=fixture["client"],
                        source_root=fixture["root"],
                        output_dir=output,
                        version=fixture["version"],
                        source_commit=fixture["commit"],
                        source_tree=fixture["tree"],
                        build_artifact_id=555,
                        build_artifact_digest=fixture["outer_digest"],
                        build_manifest_sha256=fixture["manifest_sha"],
                        expected_ci_run_id=50678407170,
                        expected_ci_run_attempt=1,
                        expected_codeql_run_id=50678407154,
                        expected_codeql_analysis_id=2448411699,
                        run_id=123456,
                        run_attempt=1,
                        scanner=str(fixture["scanner"]),
                        database_metadata_fetcher=fixture["database_metadata_fetcher"],
                        now_fn=lambda: NOW,
                    )
                finally:
                    for patcher in reversed(patches):
                        patcher.stop()
                self.assertEqual(code, 1, manifest["validation"])
                self.assertEqual(manifest["validation"]["status"], "FAIL")
                self.assertIn(expected_code, manifest["validation"]["failure_codes"])
                self.assertTrue((output / "validation-manifest.json").is_file())
                self.assertTrue((output / "report.md").is_file())
                self.assertTrue((output / "linux_amd64.json").is_file())

    def test_artifact_identity_digest_expiry_manifest_binding_and_metadata(self):
        fixture = build_validation_fixture(self.root)
        base_kwargs = dict(
            client=fixture["client"],
            source_root=fixture["root"],
            output_dir=self.root / "out",
            version=fixture["version"],
            source_commit=fixture["commit"],
            source_tree=fixture["tree"],
            build_artifact_id=555,
            build_artifact_digest=fixture["outer_digest"],
            build_manifest_sha256=fixture["manifest_sha"],
            expected_ci_run_id=50678407170,
            expected_ci_run_attempt=1,
            expected_codeql_run_id=50678407154,
            expected_codeql_analysis_id=2448411699,
            run_id=123456,
            run_attempt=1,
            scanner=str(fixture["scanner"]),
            database_metadata_fetcher=fixture["database_metadata_fetcher"],
            now_fn=lambda: NOW,
        )
        mutations = [
            ("digest", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"].__setitem__("digest", "sha256:" + "0" * 64)),
            ("name", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"].__setitem__("name", "other")),
            ("expired", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"].__setitem__("expired", True)),
            ("run_id", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"]["workflow_run"].__setitem__("id", 999)),
            ("commit", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"]["workflow_run"].__setitem__("head_sha", "b" * 40)),
            ("size", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"].__setitem__("size_in_bytes", 1)),
            ("repository", lambda client: client.routes["/repos/loxley/aerolatch/actions/artifacts/555"]["workflow_run"].__setitem__("repository_id", 1)),
        ]
        for label, mutate in mutations:
            with self.subTest(label=label):
                fixture_local = build_validation_fixture(self.root / label)
                kwargs = dict(base_kwargs)
                kwargs.update(
                    client=fixture_local["client"],
                    source_root=fixture_local["root"],
                    output_dir=self.root / label / "out",
                    version=fixture_local["version"],
                    source_commit=fixture_local["commit"],
                    source_tree=fixture_local["tree"],
                    build_artifact_digest=fixture_local["outer_digest"],
                    build_manifest_sha256=fixture_local["manifest_sha"],
                    scanner=str(fixture_local["scanner"]),
                    database_metadata_fetcher=fixture_local["database_metadata_fetcher"],
                )
                mutate(fixture_local["client"])
                with patch_build_info(fixture_local), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
                    code, manifest = rs.validate_release_artifact(**kwargs)
                self.assertEqual(code, 1)
                self.assertIn("FAIL_ARTIFACT", manifest["validation"]["failure_codes"])
        # upload-artifact v7 emits a bare 64-hex digest; accept and normalize it
        # while still requiring the API metadata to carry the sha256: prefix.
        bare_fixture = build_validation_fixture(self.root / "bare-digest")
        bare_kwargs = dict(base_kwargs)
        bare_kwargs.update(
            client=bare_fixture["client"],
            source_root=bare_fixture["root"],
            output_dir=self.root / "bare-digest" / "out",
            version=bare_fixture["version"],
            source_commit=bare_fixture["commit"],
            source_tree=bare_fixture["tree"],
            build_artifact_digest=bare_fixture["outer_digest"].removeprefix("sha256:"),
            build_manifest_sha256=bare_fixture["manifest_sha"],
            scanner=str(bare_fixture["scanner"]),
            database_metadata_fetcher=bare_fixture["database_metadata_fetcher"],
        )
        with patch_build_info(bare_fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(**bare_kwargs)
        self.assertEqual(code, 0, manifest["validation"])
        self.assertEqual(manifest["build_artifact"]["digest"], bare_fixture["outer_digest"])
        # Wrong manifest hash binding.
        kwargs = dict(base_kwargs)
        kwargs.update(output_dir=self.root / "badmanifest" / "out", build_manifest_sha256="0" * 64)
        with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(**kwargs)
        self.assertEqual(code, 1)
        self.assertIn("FAIL_ARTIFACT", manifest["validation"]["failure_codes"])

    def _validate_with_metadata(
        self,
        fixture,
        output,
        *,
        db_modified=None,
        metadata_responses=None,
        now_fn=None,
    ):
        modified = fixture["db_modified"] if db_modified is None else db_modified
        fetcher = (
            FakeDatabaseMetadataFetcher(modified)
            if metadata_responses is None
            else FakeDatabaseMetadataFetcher(modified, responses=metadata_responses)
        )
        with patch_build_info(fixture), mock.patch.dict(
            os.environ,
            {
                "FAKE_SCANNER_MODE": "clean",
                "FAKE_SCANNER_DB_MODIFIED": modified,
            },
            clear=False,
        ):
            code, manifest = rs.validate_release_artifact(
                client=fixture["client"],
                source_root=fixture["root"],
                output_dir=output,
                version=fixture["version"],
                source_commit=fixture["commit"],
                source_tree=fixture["tree"],
                build_artifact_id=555,
                build_artifact_digest=fixture["outer_digest"],
                build_manifest_sha256=fixture["manifest_sha"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                scanner=str(fixture["scanner"]),
                database_metadata_fetcher=fetcher,
                now_fn=now_fn or (lambda: NOW),
            )
        return code, manifest, fetcher

    def test_database_age_over_seven_days_is_warning_only(self):
        old_modified = rs.format_timestamp(NOW - dt.timedelta(days=8))
        fixture = build_validation_fixture(self.root)
        output = self.root / "out-old-db"
        code, manifest, fetcher = self._validate_with_metadata(
            fixture, output, db_modified=old_modified
        )
        self.assertEqual(code, 0, manifest["validation"])
        self.assertEqual(manifest["validation"]["status"], "PASS")
        self.assertEqual(manifest["validation"]["failure_codes"], [])
        self.assertEqual(manifest["binary_scan"]["overall_status"], "PASS")
        db_validation = manifest["binary_scan"]["database_validation"]
        self.assertEqual(db_validation["status"], "PASS")
        self.assertEqual(db_validation["errors"], [])
        self.assertTrue(db_validation["age_warning"])
        self.assertGreater(db_validation["age_seconds"], rs.DATABASE_AGE_WARNING_SECONDS)
        self.assertEqual(db_validation["age_warning_threshold_seconds"], rs.DATABASE_AGE_WARNING_SECONDS)
        self.assertEqual(db_validation["warnings"], [rs.DATABASE_AGE_WARNING_MESSAGE])
        self.assertEqual([call["index"] for call in fetcher.calls], [0, 1])
        self.assertEqual(manifest["database_metadata"]["pre_scan"]["status"], "PASS")
        self.assertEqual(manifest["database_metadata"]["post_scan"]["status"], "PASS")
        self.assertEqual(manifest["database_metadata"]["consistency"]["status"], "PASS")
        self.assertEqual(manifest["database_metadata"]["consistency"]["transition"], "unchanged")
        report = (output / "report.md").read_text(encoding="utf-8")
        self.assertIn("vulnerability database metadata is older than seven days", report)
        self.assertIn("Database validation warning:", report)
        self.assertIn("not cryptographic database/scanner integrity", report)

    def test_pre_scan_metadata_unavailable_or_malformed_does_not_block_when_post_matches(self):
        malformed = {
            "database": rs.CANONICAL_DATABASE,
            "metadata_url": rs.CANONICAL_DATABASE_METADATA_URL,
            "modified": DEFAULT_DB_MODIFIED,
            "observed_at": "not-a-timestamp",
        }
        for label, pre_response in (
            ("fetch_failure", rs.DatabaseFailure("simulated pre-scan metadata failure")),
            ("malformed", malformed),
        ):
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_validation_fixture(Path(tmp_text))
                code, manifest, _ = self._validate_with_metadata(
                    fixture,
                    Path(tmp_text) / "out",
                    metadata_responses=[pre_response, DEFAULT_DB_MODIFIED],
                )
                self.assertEqual(code, 0, manifest["validation"])
                metadata = manifest["database_metadata"]
                self.assertEqual(metadata["pre_scan"]["status"], "UNAVAILABLE")
                self.assertTrue(metadata["pre_scan"]["error"])
                self.assertIsNone(metadata["pre_scan"]["modified"])
                self.assertEqual(metadata["post_scan"]["status"], "PASS")
                self.assertEqual(metadata["post_scan"]["modified"], DEFAULT_DB_MODIFIED)
                self.assertEqual(metadata["consistency"]["status"], "PASS")
                self.assertEqual(metadata["consistency"]["transition"], "unavailable")
                self.assertEqual(manifest["binary_scan"]["overall_status"], "PASS")
                rs._verify_database_metadata_evidence(
                    metadata,
                    database_last_modified=manifest["binary_scan"]["database_last_modified"],
                    error_type=rs.ArtifactError,
                )

    def test_pre_scan_metadata_advance_is_allowed_only_when_scanners_match_post(self):
        earlier = rs.format_timestamp(NOW - dt.timedelta(days=2))
        later = rs.format_timestamp(NOW - dt.timedelta(days=1))
        with tempfile.TemporaryDirectory() as tmp_text:
            fixture = build_validation_fixture(Path(tmp_text))
            code, manifest, _ = self._validate_with_metadata(
                fixture,
                Path(tmp_text) / "out",
                db_modified=later,
                metadata_responses=[earlier, later],
            )
        self.assertEqual(code, 0, manifest["validation"])
        consistency = manifest["database_metadata"]["consistency"]
        self.assertEqual(consistency["status"], "PASS")
        self.assertEqual(consistency["transition"], "advanced")
        self.assertEqual(consistency["pre_scan_modified"], earlier)
        self.assertEqual(consistency["post_scan_modified"], later)
        self.assertTrue(consistency["scanner_matches_canonical"])
        rs._verify_database_metadata_evidence(
            manifest["database_metadata"],
            database_last_modified=manifest["binary_scan"]["database_last_modified"],
            error_type=rs.ArtifactError,
        )

    def test_scan_metadata_rollback_and_stale_scanner_matching_pre_fail_database(self):
        earlier = rs.format_timestamp(NOW - dt.timedelta(days=2))
        later = rs.format_timestamp(NOW - dt.timedelta(days=1))
        cases = (
            ("rollback", later, [later, earlier], later, "rollback"),
            ("scanner_matches_pre_only", earlier, [earlier, later], earlier, "advanced"),
        )
        for label, scanner_modified, responses, expected_scanner, expected_transition in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_validation_fixture(Path(tmp_text))
                code, manifest, _ = self._validate_with_metadata(
                    fixture,
                    Path(tmp_text) / "out",
                    db_modified=scanner_modified,
                    metadata_responses=responses,
                )
                self.assertEqual(code, 1)
                self.assertEqual(manifest["validation"]["status"], "FAIL")
                self.assertIn("FAIL_DATABASE", manifest["validation"]["failure_codes"])
                self.assertEqual(manifest["binary_scan"]["overall_status"], "FAIL_DATABASE")
                db_validation = manifest["binary_scan"]["database_validation"]
                self.assertEqual(db_validation["status"], "FAIL")
                consistency = manifest["database_metadata"]["consistency"]
                self.assertEqual(consistency["status"], "FAIL")
                self.assertEqual(consistency["transition"], expected_transition)
                self.assertEqual(consistency["scanner_last_modified"], expected_scanner)
                self.assertFalse(consistency["scanner_matches_canonical"])
                self.assertTrue(
                    any("FAIL_DATABASE" in error for error in manifest["validation"]["errors"])
                )
                if label == "rollback":
                    self.assertTrue(
                        any("newer than post-scan" in error for error in db_validation["errors"])
                    )
                else:
                    self.assertTrue(
                        any(
                            "does not match live canonical vulnerability database metadata" in error
                            for error in db_validation["errors"]
                        )
                    )

    def test_post_scan_metadata_failures_are_sanitized_database_failures(self):
        malformed_identity = {
            "database": "https://example.invalid",
            "metadata_url": rs.CANONICAL_DATABASE_METADATA_URL,
            "modified": DEFAULT_DB_MODIFIED,
            "observed_at": rs.format_timestamp(NOW),
        }
        future = database_metadata_observation(
            rs.format_timestamp(NOW + dt.timedelta(seconds=1)), observed_at=NOW
        )
        cases = (
            ("fetch_failure", rs.DatabaseFailure("simulated post-scan failure\ncontrol")),
            ("malformed_identity", malformed_identity),
            ("future", future),
        )
        for label, post_response in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_validation_fixture(Path(tmp_text))
                code, manifest, _ = self._validate_with_metadata(
                    fixture,
                    Path(tmp_text) / "out",
                    metadata_responses=[DEFAULT_DB_MODIFIED, post_response],
                )
                self.assertEqual(code, 1)
                self.assertEqual(manifest["validation"]["status"], "FAIL")
                self.assertIn("FAIL_DATABASE", manifest["validation"]["failure_codes"])
                self.assertEqual(manifest["database_metadata"]["pre_scan"]["status"], "PASS")
                self.assertEqual(manifest["database_metadata"]["post_scan"]["status"], "FAIL")
                self.assertIsNone(manifest["database_metadata"]["post_scan"]["modified"])
                post_error = manifest["database_metadata"]["post_scan"]["error"]
                self.assertTrue(post_error)
                self.assertNotIn("\n", post_error)
                self.assertEqual(manifest["database_metadata"]["consistency"]["status"], "FAIL")
                self.assertTrue(
                    any("FAIL_DATABASE" in error for error in manifest["validation"]["errors"])
                )
                self.assertTrue(
                    all("\n" not in error for error in manifest["validation"]["errors"])
                )

    def test_cli_argument_failure_writes_mandatory_evidence(self):
        output = self.root / "cli-invalid"
        stdout = io.StringIO()
        stderr = io.StringIO()
        argv = [
            "validate",
            "--version",
            "v0.7.0",
            "--source-commit",
            SOURCE_COMMIT,
            "--source-tree",
            SOURCE_TREE,
            "--build-artifact-id",
            "",
            "--build-artifact-digest",
            "sha256:" + "a" * 64,
            "--build-manifest-sha256",
            "b" * 64,
            "--expected-ci-run-id",
            "50678407170",
            "--expected-ci-run-attempt",
            "1",
            "--expected-codeql-run-id",
            "50678407154",
            "--expected-codeql-analysis-id",
            "2448411699",
            "--run-id",
            "123456",
            "--run-attempt",
            "1",
            "--source-root",
            str(self.root),
            "--output-dir",
            str(output),
            "--scanner",
            "govulncheck",
        ]
        with mock.patch.object(sys, "stdout", stdout), mock.patch.object(sys, "stderr", stderr):
            code = rs.main(argv)
        self.assertEqual(code, 1)
        self.assertIn("FAIL_INPUT", stdout.getvalue())
        manifest = json.loads((output / "validation-manifest.json").read_text(encoding="utf-8"))
        self.assertEqual(manifest["validation"]["status"], "FAIL")
        self.assertIn("FAIL_INPUT", manifest["validation"]["failure_codes"])
        self.assertTrue((output / "report.md").is_file())

    def test_prerelease_validator_pass(self):
        fixture = build_validation_fixture(self.root, version="v0.7.0-rc.1")
        output = self.root / "out-prerelease"
        with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(
                client=fixture["client"],
                source_root=fixture["root"],
                output_dir=output,
                version=fixture["version"],
                source_commit=fixture["commit"],
                source_tree=fixture["tree"],
                build_artifact_id=555,
                build_artifact_digest=fixture["outer_digest"],
                build_manifest_sha256=fixture["manifest_sha"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                scanner=str(fixture["scanner"]),
                database_metadata_fetcher=fixture["database_metadata_fetcher"],
                now_fn=lambda: NOW,
            )
        self.assertEqual(code, 0, manifest["validation"])
        self.assertEqual(manifest["validation"]["status"], "PASS")
        self.assertTrue(manifest["release"]["prerelease"])
        self.assertFalse(manifest["release"]["make_latest"])
        self.assertEqual(manifest["release"]["tag"], "v0.7.0-rc.1")

    def test_misordered_scan_target_result_rejected(self):
        fixture = build_validation_fixture(self.root, version="v0.7.0-rc.2")
        output = self.root / "out-order"
        original_run = rs.run_target_scan
        state = {"index": 0}

        def wrong_target(*args, **kwargs):
            result = original_run(*args, **kwargs)
            state["index"] += 1
            if state["index"] == 2:
                result.target = rs.TARGET_OBJECTS[0]
            return result

        with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False), mock.patch.object(
            rs, "run_target_scan", side_effect=wrong_target
        ):
            code, manifest = rs.validate_release_artifact(
                client=fixture["client"],
                source_root=fixture["root"],
                output_dir=output,
                version=fixture["version"],
                source_commit=fixture["commit"],
                source_tree=fixture["tree"],
                build_artifact_id=555,
                build_artifact_digest=fixture["outer_digest"],
                build_manifest_sha256=fixture["manifest_sha"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                scanner=str(fixture["scanner"]),
                database_metadata_fetcher=fixture["database_metadata_fetcher"],
                now_fn=lambda: NOW,
            )
        self.assertEqual(code, 1)
        self.assertIn("FAIL_PROTOCOL", manifest["validation"]["failure_codes"])

    def test_eligibility_recheck_and_stale_main(self):
        fixture = build_validation_fixture(self.root)
        routes = fixture["client"].routes
        original = routes["/repos/loxley/aerolatch/git/ref/heads/main"]
        state = {"calls": 0}

        def dynamic_main():
            state["calls"] += 1
            if state["calls"] >= 2:
                return {"ref": "refs/heads/main", "object": {"sha": "b" * 40}}
            return original

        routes["/repos/loxley/aerolatch/git/ref/heads/main"] = dynamic_main
        output = self.root / "out"
        with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(
                client=fixture["client"],
                source_root=fixture["root"],
                output_dir=output,
                version=fixture["version"],
                source_commit=fixture["commit"],
                source_tree=fixture["tree"],
                build_artifact_id=555,
                build_artifact_digest=fixture["outer_digest"],
                build_manifest_sha256=fixture["manifest_sha"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                scanner=str(fixture["scanner"]),
                database_metadata_fetcher=fixture["database_metadata_fetcher"],
                now_fn=lambda: NOW,
            )
        self.assertEqual(code, 1)
        self.assertIn("FAIL_ELIGIBILITY", manifest["validation"]["failure_codes"])
        self.assertTrue((output / "validation-manifest.json").is_file())

    def test_mutated_archive_docs_against_source_rejected(self):
        root = self.root / "src2"
        root.mkdir()
        commit, tree = make_source_repo(root)
        dist = self.root / "dist2"
        make_release_artifacts(
            root, "0.7.0", dist, source_commit=commit, mutate_docs="# Mutated archive docs\n"
        )
        stage = self.root / "stage2"
        manifest_result = rs.create_build_manifest(
            source_root=root,
            dist_dir=dist,
            stage_dir=stage,
            tag="v0.7.0",
            source_commit=commit,
            source_tree=tree,
            run_id=123456,
            run_attempt=1,
            go_version="go1.27.5",
            goreleaser_version=rs.GORELEASER_VERSION,
        )
        outer = make_outer_zip_from_stage(stage)
        digest = "sha256:" + hashlib.sha256(outer).hexdigest()
        routes = base_routes(commit, tree)
        routes["/repos/loxley/aerolatch/actions/artifacts/555"] = {
            "id": 555,
            "name": "release-build",
            "size_in_bytes": len(outer),
            "digest": digest,
            "expired": False,
            "expires_at": ARTIFACT_EXPIRES,
            "workflow_run": {
                "id": 123456,
                "repository_id": 1431515352,
                "head_repository_id": 1431515352,
                "head_sha": commit,
                "head_branch": "main",
            },
        }
        client = FakeGitHubClient(routes, outer)
        scanner = make_scanner_script(self.root)
        with mock.patch.object(
            rs, "read_go_build_info", side_effect=lambda executable, target_obj: fake_build_info(commit, target_obj)
        ), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(
                client=client,
                source_root=root,
                output_dir=self.root / "out2",
                version="v0.7.0",
                source_commit=commit,
                source_tree=tree,
                build_artifact_id=555,
                build_artifact_digest=digest,
                build_manifest_sha256=manifest_result["manifest_sha256"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                scanner=str(scanner),
                database_metadata_fetcher=FakeDatabaseMetadataFetcher(),
                now_fn=lambda: NOW,
            )
        self.assertEqual(code, 1)
        self.assertIn("FAIL_ARCHIVE", manifest["validation"]["failure_codes"])

    def test_workflow_contract_validation_only_read_only_and_pinned(self):
        text = WORKFLOW.read_text(encoding="utf-8")
        self.assertRegex(text, r"(?m)^on:\n  workflow_dispatch:\n    inputs:\n      version:")
        for forbidden in (
            "  release:",
            "  workflow_call:",
            "  push:",
            "  pull_request:",
            "  schedule:",
            "  repository_dispatch:",
        ):
            self.assertNotIn(forbidden, text)
        self.assertNotIn("RELEASE_PUBLICATION_ENABLED", text)
        self.assertNotIn("continue-on-error", text)
        self.assertNotIn("gh release", text)
        self.assertNotIn("vars.", text)
        self.assertNotIn("secrets.", text)
        self.assertNotIn("environment_probe", text)
        self.assertNotIn("environment_verification", text)
        self.assertNotIn("goreleaser release --clean --skip=publish", text.split("jobs:")[0])
        self.assertIn(rs.GORELEASER_BUILD_COMMAND, re.sub(r"[ \t]*\\\n[ \t]*", " ", text))
        self.assertIn("cancel-in-progress: false", text)
        self.assertIn("retention-days: 7", text)
        self.assertIn("retention-days: 90", text)
        self.assertIn("if: always()", text)
        for job_name in ("preflight", "build", "validate", "prepare", "publish"):
            self.assertEqual(text.count(f"  {job_name}:\n"), 1, job_name)
        publish_index = text.index("\n  publish:\n")
        before_publish = text[:publish_index]
        publish_block = text[publish_index:]
        self.assertNotIn("contents: write", before_publish)
        self.assertNotIn("environment:", before_publish)
        self.assertEqual(text.count("contents: write"), 1)
        self.assertIn("contents: write", publish_block)
        self.assertIn("    name: Publish validated release\n", publish_block)
        self.assertIn(APPROVED_PUBLISH_NEEDS, publish_block)
        self.assertRegex(publish_block, r"(?m)^    if: \$\{\{ github\.event_name == 'workflow_dispatch' \}\}$")
        self.assertIn("    environment:\n      name: release-publish\n      deployment: false", publish_block)
        self.assertEqual(text.count("environment:"), 1)
        # All executable jobs are read-only; only the active publish job has write.
        for job_name in ("preflight", "build", "validate", "prepare"):
            start = text.index(f"\n  {job_name}:\n")
            next_marker = min(
                [pos for pos in (text.find(f"\n  {other}:\n", start + 1) for other in ("preflight", "build", "validate", "prepare", "publish")) if pos != -1]
                or [len(text)]
            )
            block = text[start:next_marker]
            self.assertNotIn("contents: write", block, job_name)
            self.assertNotIn("environment:", block, job_name)
        uses = re.findall(r"uses:\s+([^\s#]+)", text)
        self.assertTrue(uses)
        for action in uses:
            self.assertRegex(action, r"@[0-9a-f]{40}$")
        self.assertNotIn("actions/download-artifact", text)
        self.assertNotIn("pullfrog", text.lower())
        # Independent committed Python activation and environment identity guards.
        script_text = (REPO_ROOT / "scripts" / "release_security.py").read_text(encoding="utf-8")
        self.assertEqual(activation_contract_violations(text, script_text), [])
        self.assertTrue(rs.PUBLICATION_ACTIVATION_ENABLED)
        self.assertEqual(rs.PUBLICATION_ENVIRONMENT_ID, 31557730650)

    def test_workflow_contract_rejects_activation_scope_mutations(self):
        text = WORKFLOW.read_text(encoding="utf-8")
        script_text = (REPO_ROOT / "scripts" / "release_security.py").read_text(encoding="utf-8")
        self.assertEqual(activation_contract_violations(text, script_text), [])
        condition_line = APPROVED_PUBLISH_CONDITION + "\n"
        self.assertIn(condition_line, text)
        trigger_mutations = {
            "release_trigger": "  release:\n    types: [published]\n",
            "workflow_call_trigger": "  workflow_call:\n",
            "push_trigger": "  push:\n",
            "pull_request_trigger": "  pull_request:\n",
            "schedule_trigger": "  schedule:\n    - cron: '0 0 * * *'\n",
            "repository_dispatch_trigger": "  repository_dispatch:\n",
        }
        for label, trigger in trigger_mutations.items():
            with self.subTest(label=label):
                mutated = text.replace("\npermissions:\n", "\n" + trigger + "\npermissions:\n", 1)
                self.assertNotEqual(mutated, text)
                self.assertTrue(activation_contract_violations(mutated, script_text))
        condition_mutations = {
            "condition_removed": "",
            "condition_replaced": "    if: ${{ github.repository == 'loxley/aerolatch' }}\n",
            "condition_literal_false": "    if: ${{ false }}\n",
            "condition_release_event": "    if: ${{ github.event_name == 'release' }}\n",
            "condition_inputs": "    if: ${{ github.event_name == 'workflow_dispatch' && inputs.version != '' }}\n",
            "condition_vars": "    if: ${{ github.event_name == 'workflow_dispatch' && vars.PUBLISH_ENABLED == 'true' }}\n",
            "condition_secrets": "    if: ${{ github.event_name == 'workflow_dispatch' && secrets.PUBLISH_ENABLED == 'true' }}\n",
            "condition_env": "    if: ${{ github.event_name == 'workflow_dispatch' && env.PUBLISH_ENABLED == 'true' }}\n",
            "condition_trailing_comment": "    if: ${{ github.event_name == 'workflow_dispatch' }} # extra\n",
        }
        for label, replacement in condition_mutations.items():
            with self.subTest(label=label):
                mutated = text.replace(condition_line, replacement, 1)
                self.assertNotEqual(mutated, text)
                self.assertTrue(activation_contract_violations(mutated, script_text))
        self.assertIn(APPROVED_PUBLISH_NEEDS, text)
        mutated_needs = text.replace(APPROVED_PUBLISH_NEEDS, APPROVED_PUBLISH_NEEDS.replace("      - prepare\n", ""), 1)
        self.assertNotEqual(mutated_needs, text)
        self.assertTrue(activation_contract_violations(mutated_needs, script_text))
        prepare_block = (
            "  prepare:\n"
            "    name: Prepare publication authorization binding\n"
            "    needs:\n"
            "      - preflight\n"
            "      - build\n"
            "      - validate\n"
            "    runs-on: ubuntu-latest\n"
            "    timeout-minutes: 10\n"
            "    permissions:\n"
            "      contents: read\n"
            "      actions: read\n"
        )
        self.assertIn(prepare_block, text)
        mutated_prepare = text.replace(prepare_block, prepare_block + "      contents: write\n", 1)
        self.assertTrue(activation_contract_violations(mutated_prepare, script_text))
        self.assertTrue(
            activation_contract_violations(
                text, script_text.replace("PUBLICATION_ACTIVATION_ENABLED = True", "PUBLICATION_ACTIVATION_ENABLED = False", 1)
            )
        )
        self.assertTrue(
            activation_contract_violations(
                text, script_text.replace("PUBLICATION_ENVIRONMENT_ID: int | None = 31557730650", "PUBLICATION_ENVIRONMENT_ID: int | None = None", 1)
            )
        )
        self.assertTrue(
            activation_contract_violations(
                text, script_text.replace("PUBLICATION_ENVIRONMENT_ID: int | None = 31557730650", "PUBLICATION_ENVIRONMENT_ID: int | None = 777001", 1)
            )
        )


class PublicationTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)

    def tearDown(self):
        self.tmp.cleanup()

    def _fresh_client(self, fixture) -> PublicationFakeClient:
        return PublicationFakeClient(
            copy.deepcopy(fixture["client"].routes),
            dict(fixture["client"].artifacts or {}),
        )

    def _publish_kwargs(self, fixture, client, **overrides):
        keys = (
            "source_root",
            "version",
            "source_commit",
            "source_tree",
            "run_id",
            "run_attempt",
            "preflight_artifact_id",
            "preflight_artifact_digest",
            "preflight_manifest_sha256",
            "build_artifact_id",
            "build_artifact_digest",
            "build_manifest_sha256",
            "validation_artifact_id",
            "validation_artifact_digest",
            "validation_manifest_sha256",
            "expected_ci_run_id",
            "expected_ci_run_attempt",
            "expected_codeql_run_id",
            "expected_codeql_analysis_id",
        )
        kwargs = {key: fixture[key] for key in keys}
        kwargs["client"] = client
        kwargs["database_metadata_fetcher"] = fixture["publication_database_metadata_fetcher"]
        kwargs.update(overrides)
        return kwargs

    def _run_publish(self, fixture, client=None, *, binding=None, now_fn=None, **overrides):
        client = client or self._fresh_client(fixture)
        kwargs = self._publish_kwargs(fixture, client, **overrides)
        with mock.patch.object(rs, "PUBLICATION_ACTIVATION_ENABLED", True), mock.patch.object(
            rs, "PUBLICATION_ENVIRONMENT_ID", fixture["environment_id"]
        ):
            return rs.publish_release_artifact(
                **kwargs,
                authorization_binding_sha256=binding or fixture["binding_sha"],
                now_fn=now_fn or (lambda: NOW),
            )

    def _rewrite_validation_zip(self, fixture, mutate):
        raw = fixture["validation_zip"]
        with zipfile.ZipFile(io.BytesIO(raw)) as zf:
            members = {info.filename: zf.read(info.filename) for info in zf.infolist()}
        manifest = json.loads(members["validation-manifest.json"].decode("utf-8"))
        mutate(manifest)
        new_manifest_bytes = (
            json.dumps(manifest, indent=2, sort_keys=True, ensure_ascii=False) + "\n"
        ).encode("utf-8")
        members["validation-manifest.json"] = new_manifest_bytes
        new_zip = make_zip(members, {name: 0o644 for name in members}, method=zipfile.ZIP_DEFLATED)
        new_digest = "sha256:" + hashlib.sha256(new_zip).hexdigest()
        new_manifest_sha = hashlib.sha256(new_manifest_bytes).hexdigest()
        metadata = fixture["client"].routes["/repos/loxley/aerolatch/actions/artifacts/666"]
        metadata["size_in_bytes"] = len(new_zip)
        metadata["digest"] = new_digest
        fixture["client"].artifacts[666] = new_zip
        fixture["validation_zip"] = new_zip
        fixture["validation_digest"] = new_digest
        fixture["validation_manifest_sha"] = new_manifest_sha
        fixture["validation_manifest_size"] = len(new_manifest_bytes)
        return {
            "validation_artifact_digest": new_digest,
            "validation_manifest_sha256": new_manifest_sha,
        }

    def _prepare_kwargs(self, fixture, client, **overrides):
        keys = (
            "source_root",
            "version",
            "source_commit",
            "source_tree",
            "run_id",
            "run_attempt",
            "preflight_artifact_id",
            "preflight_artifact_digest",
            "preflight_manifest_sha256",
            "build_artifact_id",
            "build_artifact_digest",
            "build_manifest_sha256",
            "validation_artifact_id",
            "validation_artifact_digest",
            "validation_manifest_sha256",
            "expected_ci_run_id",
            "expected_ci_run_attempt",
            "expected_codeql_run_id",
            "expected_codeql_analysis_id",
        )
        kwargs = {key: fixture[key] for key in keys}
        kwargs["client"] = client
        kwargs.update(overrides)
        return kwargs

    def test_activation_guards_reject_before_client_or_requests(self):
        client = mock.Mock()
        self.assertEqual(rs.require_publication_activation(), 31557730650)
        with mock.patch.object(rs, "PUBLICATION_ACTIVATION_ENABLED", False):
            with self.assertRaises(rs.ActivationError):
                rs.require_publication_activation()
        with mock.patch.object(rs, "PUBLICATION_ENVIRONMENT_ID", None):
            with self.assertRaises(rs.ActivationError):
                rs.require_publication_activation()
        for bad_id in (0, -1, True, "123"):
            with mock.patch.object(rs, "PUBLICATION_ENVIRONMENT_ID", bad_id):
                with self.assertRaises(rs.ActivationError):
                    rs.require_publication_activation()
        argv = [
            "publish",
            "--version",
            "v0.7.0",
            "--source-commit",
            "a" * 40,
            "--source-tree",
            "b" * 40,
            "--run-id",
            "123456",
            "--run-attempt",
            "1",
            "--preflight-artifact-id",
            "444",
            "--preflight-artifact-digest",
            "sha256:" + "1" * 64,
            "--preflight-manifest-sha256",
            "2" * 64,
            "--build-artifact-id",
            "555",
            "--build-artifact-digest",
            "sha256:" + "3" * 64,
            "--build-manifest-sha256",
            "4" * 64,
            "--validation-artifact-id",
            "666",
            "--validation-artifact-digest",
            "sha256:" + "5" * 64,
            "--validation-manifest-sha256",
            "6" * 64,
            "--authorization-binding-sha256",
            "7" * 64,
            "--expected-ci-run-id",
            "50678407170",
            "--expected-ci-run-attempt",
            "1",
            "--expected-codeql-run-id",
            "50678407154",
            "--expected-codeql-analysis-id",
            "2448411699",
            "--source-root",
            str(self.root),
        ]
        stdout, stderr = io.StringIO(), io.StringIO()
        with mock.patch.object(rs, "PUBLICATION_ACTIVATION_ENABLED", False), mock.patch.object(
            rs, "_build_client_from_env", side_effect=AssertionError("client constructed")
        ), mock.patch.object(sys, "stdout", stdout), mock.patch.object(sys, "stderr", stderr):
            code = rs.main(argv)
        self.assertEqual(code, 1)
        self.assertIn("FAIL_ACTIVATION", stderr.getvalue())
        with mock.patch.object(rs, "PUBLICATION_ACTIVATION_ENABLED", False):
            with self.assertRaises(rs.ActivationError):
                rs.publish_release_artifact(
                    client=client,
                    source_root=self.root,
                    version="v0.7.0",
                    source_commit="a" * 40,
                    source_tree="b" * 40,
                    run_id=1,
                    run_attempt=1,
                    preflight_artifact_id=1,
                    preflight_artifact_digest="sha256:" + "1" * 64,
                    preflight_manifest_sha256="2" * 64,
                    build_artifact_id=1,
                    build_artifact_digest="sha256:" + "3" * 64,
                    build_manifest_sha256="4" * 64,
                    validation_artifact_id=1,
                    validation_artifact_digest="sha256:" + "5" * 64,
                    validation_manifest_sha256="6" * 64,
                    authorization_binding_sha256="7" * 64,
                    expected_ci_run_id=1,
                    expected_ci_run_attempt=1,
                    expected_codeql_run_id=1,
                    expected_codeql_analysis_id=1,
                )
        client.get_json.assert_not_called()
        client.create_tag_ref.assert_not_called()

    def test_preflight_retention_binding_and_sanitized_summaries(self):
        summary_path = self.root / "summary.md"
        with mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(summary_path)}, clear=False):
            fixture = build_publication_fixture(self.root)
        validation_manifest = fixture["validation_manifest"]
        self.assertIsInstance(validation_manifest["preflight_evidence"], dict)
        self.assertEqual(
            validation_manifest["preflight_evidence"]["manifest_sha256"], fixture["preflight_sha"]
        )
        with zipfile.ZipFile(io.BytesIO(fixture["validation_zip"])) as zf:
            self.assertIn(rs.PREFLIGHT_EVIDENCE_FILENAME, zf.namelist())
            self.assertEqual(
                hashlib.sha256(zf.read(rs.PREFLIGHT_EVIDENCE_FILENAME)).hexdigest(),
                fixture["preflight_sha"],
            )
        binding = fixture["binding_bundle"]["binding"]
        self.assertEqual(binding["kind"], rs.PUBLICATION_BINDING_KIND)
        self.assertEqual(binding["release"]["tag"], fixture["version"])
        self.assertEqual(binding["release_notes"]["name"], "CHANGELOG.md")
        self.assertEqual(len(binding["assets"]), 7)
        self.assertEqual(binding["preflight"]["manifest_sha256"], fixture["preflight_sha"])
        self.assertEqual(binding["build"]["manifest_sha256"], fixture["manifest_sha"])
        self.assertEqual(binding["validation"]["manifest_sha256"], fixture["validation_manifest_sha"])
        self.assertEqual(
            binding["validation"]["database_metadata"],
            validation_manifest["database_metadata"],
        )
        self.assertEqual(binding["validation"]["database_last_modified"], DEFAULT_DB_MODIFIED)
        self.assertEqual(
            rs.publication_binding_sha256(binding),
            fixture["binding_sha"],
        )
        summary = summary_path.read_text(encoding="utf-8")
        self.assertIn("## Release validation summary", summary)
        self.assertIn("Overall status: **PASS**", summary)
        self.assertIn("Source commit", summary)
        self.assertIn("Build artifact", summary)
        self.assertIn("Preflight artifact", summary)
        self.assertIn("Binary scanner targets", summary)
        self.assertIn("Database modified", summary)
        self.assertIn("Canonical metadata consistency", summary)
        self.assertIn("Pre-scan canonical metadata", summary)
        self.assertIn("Post-scan canonical metadata", summary)
        self.assertIn("Database age warning threshold", summary)
        self.assertIn("Evidence expires", summary)
        self.assertIn("## Publication authorization preparation", summary)
        self.assertIn(fixture["binding_sha"], summary)
        self.assertIn(
            "Publication activation: <code>enabled for manual dispatch with release-publish approval</code>",
            summary,
        )
        self.assertNotIn("disabled in committed source", summary)
        malicious = {
            "release": {"tag": "v1.0.0\n<script>alert(1)</script>", "prerelease": True},
            "source": {"commit_sha": "a" * 40, "tree_sha": "b" * 40},
            "workflow": {"run_id": 1, "run_attempt": 1},
            "build_artifact": {"id": 1, "digest": "sha256:" + "c" * 64},
            "build_manifest": {"sha256": "d" * 64},
            "preflight_evidence": {"artifact_id": 2, "artifact_digest": "sha256:" + "e" * 64, "manifest_sha256": "f" * 64},
            "validation": {
                "status": "FAIL",
                "completion_timestamp": NOW.isoformat(),
                "evidence_expires_at": NOW.isoformat(),
                "failure_codes": ["FAIL_X"],
                "errors": ["bad <script>\nline2 | `x`"],
            },
            "binary_scan": {
                "database": "https://vuln.go.dev",
                "database_last_modified": "2026-12-16T21:59:06Z",
                "database_validation": {"status": "FAIL", "errors": ["bad\nmessage"]},
                "targets": [
                    {
                        "target": "linux/amd64\nmalicious",
                        "status": "FAIL",
                        "exit_code": 1,
                        "timed_out": False,
                        "duration_ms": 1,
                        "findings": {"symbol": 1, "package": 0, "module": 0, "total": 1, "unique_osv_ids": ["GO-2026-9999\nbad"]},
                    }
                ],
            },
        }
        markdown = rs.validation_summary_markdown(malicious)
        self.assertNotIn("<script>", markdown)
        self.assertNotIn("\nline2", markdown)
        self.assertIn("&#92;n", markdown)
        self.assertIn("GO-2026-9999", markdown)

    def test_validation_preflight_expiry_uses_injected_clock(self):
        fixture = build_publication_fixture(self.root)
        client = self._fresh_client(fixture)
        later = NOW + dt.timedelta(days=30)
        # Keep the build artifact valid under the injected clock so only the
        # preflight artifact's fixed-calendar expiry rejects validation.
        client.routes["/repos/loxley/aerolatch/actions/artifacts/555"]["expires_at"] = "2030-01-01T00:00:00Z"
        output = self.root / "expired-preflight-validation"
        with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
            code, manifest = rs.validate_release_artifact(
                client=client,
                source_root=fixture["root"],
                output_dir=output,
                version=fixture["version"],
                source_commit=fixture["commit"],
                source_tree=fixture["tree"],
                build_artifact_id=555,
                build_artifact_digest=fixture["outer_digest"],
                build_manifest_sha256=fixture["manifest_sha"],
                expected_ci_run_id=50678407170,
                expected_ci_run_attempt=1,
                expected_codeql_run_id=50678407154,
                expected_codeql_analysis_id=2448411699,
                run_id=123456,
                run_attempt=1,
                preflight_artifact_id=444,
                preflight_artifact_digest=fixture["preflight_digest"],
                preflight_manifest_sha256=fixture["preflight_sha"],
                scanner=str(fixture["scanner"]),
                database_metadata_fetcher=fixture["database_metadata_fetcher"],
                now_fn=lambda: later,
            )
        self.assertEqual(code, 1)
        self.assertEqual(manifest["validation"]["status"], "FAIL")
        self.assertIn("FAIL_ARTIFACT", manifest["validation"]["failure_codes"])
        self.assertTrue(any("preflight artifact is expired" in error for error in manifest["validation"]["errors"]))

    def test_prepare_binding_tampering_and_legacy_manifest_rejection(self):
        def swap_pre_and_post(m):
            pre = m["database_metadata"]["pre_scan"]
            post = m["database_metadata"]["post_scan"]
            post["modified"] = rs.format_timestamp(NOW - dt.timedelta(seconds=1))
            m["database_metadata"]["pre_scan"] = post
            m["database_metadata"]["post_scan"] = pre

        cases = [
            ("missing_preflight", lambda m: m.pop("preflight_evidence", None)),
            ("missing_database_metadata", lambda m: m.pop("database_metadata", None)),
            (
                "database_metadata_identity",
                lambda m: m["database_metadata"].__setitem__(
                    "metadata_url", "https://example.invalid/index/db.json"
                ),
            ),
            (
                "database_metadata_missing_pre_scan",
                lambda m: m["database_metadata"].pop("pre_scan", None),
            ),
            (
                "database_metadata_missing_post_scan",
                lambda m: m["database_metadata"].pop("post_scan", None),
            ),
            (
                "database_metadata_missing_consistency",
                lambda m: m["database_metadata"].pop("consistency", None),
            ),
            (
                "database_metadata_pre_modified_mismatch",
                lambda m: m["database_metadata"]["pre_scan"].__setitem__(
                    "modified", rs.format_timestamp(NOW - dt.timedelta(days=1))
                ),
            ),
            ("database_metadata_swapped", swap_pre_and_post),
            (
                "database_metadata_consistency_failed",
                lambda m: m["database_metadata"]["consistency"].__setitem__("status", "FAIL"),
            ),
            (
                "database_metadata_consistency_transition_mismatch",
                lambda m: m["database_metadata"]["consistency"].__setitem__("transition", "advanced"),
            ),
            (
                "database_metadata_consistency_scanner_match_missing",
                lambda m: m["database_metadata"]["consistency"].__setitem__(
                    "scanner_matches_canonical", False
                ),
            ),
            (
                "database_metadata_post_status_missing",
                lambda m: m["database_metadata"]["post_scan"].__setitem__("status", "UNAVAILABLE"),
            ),
            (
                "database_age_warning_metadata",
                lambda m: m["binary_scan"]["database_validation"].__setitem__("age_warning", True),
            ),
            (
                "database_age_warning_list",
                lambda m: m["binary_scan"]["database_validation"]["warnings"].append("unexpected"),
            ),
            (
                "ci_identity",
                lambda m: m["expected_evidence"].__setitem__("ci_run_id", 999),
            ),
            (
                "ci_eligibility",
                lambda m: m["eligibility"]["ci"].__setitem__("id", 999),
            ),
            (
                "codeql_identity",
                lambda m: m["expected_evidence"].__setitem__("codeql_analysis_id", 999),
            ),
            (
                "release_title",
                lambda m: m["release"].__setitem__("title", "tampered title"),
            ),
            (
                "validation_status",
                lambda m: m["validation"].__setitem__("status", "FAIL"),
            ),
            (
                "finding",
                lambda m: m["binary_scan"]["targets"][0]["findings"].__setitem__("total", 1),
            ),
            (
                "asset_hash",
                lambda m: m["validated_assets"][0].__setitem__("sha256", "0" * 64),
            ),
            (
                "build_artifact_digest",
                lambda m: m["build_artifact"].__setitem__("digest", "sha256:" + "0" * 64),
            ),
            (
                "source_tree",
                lambda m: m["source"].__setitem__("tree_sha", "0" * 40),
            ),
        ]
        for label, mutate in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                updated = self._rewrite_validation_zip(fixture, mutate)
                client = self._fresh_client(fixture)
                with self.assertRaises(rs.ReleaseSecurityError):
                    rs.prepare_publication_binding(
                        **self._prepare_kwargs(fixture, client, **updated),
                        now_fn=lambda: NOW,
                    )

    def test_publication_environment_guard_rejects_missing_autocreated_and_drifted(self):
        fixture = build_publication_fixture(self.root)
        base_routes = copy.deepcopy(fixture["client"].routes)
        env_path = "/repos/loxley/aerolatch/environments/release-publish"
        policies_path = f"{env_path}/deployment-branch-policies"
        approvals_path = "/repos/loxley/aerolatch/actions/runs/123456/approvals"

        def drop(path):
            return lambda r: r.pop(path, None)

        mutations = [
            ("missing_env", drop(env_path)),
            ("wrong_id", lambda r: r[env_path].__setitem__("id", 1)),
            ("wrong_name", lambda r: r[env_path].__setitem__("name", "other")),
            ("admin_bypass", lambda r: r[env_path].__setitem__("can_admins_bypass", True)),
            ("missing_bypass", lambda r: r[env_path].pop("can_admins_bypass", None)),
            ("policy_null", lambda r: r[env_path].__setitem__("deployment_branch_policy", None)),
            (
                "protected_branch_policy",
                lambda r: r[env_path].__setitem__(
                    "deployment_branch_policy", {"protected_branches": True, "custom_branch_policies": False}
                ),
            ),
            ("no_rules", lambda r: r[env_path].__setitem__("protection_rules", [])),
            (
                "missing_branch_policy",
                lambda r: r[env_path].__setitem__("protection_rules", r[env_path]["protection_rules"][1:]),
            ),
            (
                "missing_required_reviewers",
                lambda r: r[env_path].__setitem__("protection_rules", r[env_path]["protection_rules"][:1]),
            ),
            (
                "duplicate_branch_policy",
                lambda r: r[env_path]["protection_rules"][1].__setitem__("type", "branch_policy"),
            ),
            (
                "duplicate_required_reviewers",
                lambda r: r[env_path]["protection_rules"][0].__setitem__("type", "required_reviewers"),
            ),
            (
                "branch_policy_unhashable_type",
                lambda r: r[env_path]["protection_rules"][0].__setitem__("type", []),
            ),
            (
                "wait_timer",
                lambda r: r[env_path]["protection_rules"].append({"id": 2, "type": "wait_timer", "wait_timer": 1}),
            ),
            ("wrong_rule_type", lambda r: r[env_path]["protection_rules"][1].__setitem__("type", "wait_timer")),
            (
                "branch_policy_wrong_type",
                lambda r: r[env_path]["protection_rules"][0].__setitem__("type", "wait_timer"),
            ),
            (
                "branch_policy_unexpected_field",
                lambda r: r[env_path]["protection_rules"][0].__setitem__("wait_timer", 5),
            ),
            (
                "unexpected_rule_field",
                lambda r: r[env_path]["protection_rules"][1].__setitem__("wait_timer", 5),
            ),
            (
                "self_review",
                lambda r: r[env_path]["protection_rules"][1].__setitem__("prevent_self_review", True),
            ),
            (
                "reviewer_missing",
                lambda r: r[env_path]["protection_rules"][1].__setitem__("reviewers", []),
            ),
            (
                "reviewer_wrong_id",
                lambda r: r[env_path]["protection_rules"][1]["reviewers"][0]["reviewer"].__setitem__("id", 1),
            ),
            (
                "reviewer_wrong_login",
                lambda r: r[env_path]["protection_rules"][1]["reviewers"][0]["reviewer"].__setitem__("login", "other"),
            ),
            (
                "reviewer_team",
                lambda r: r[env_path]["protection_rules"][1]["reviewers"][0].__setitem__("type", "Team"),
            ),
            ("policies_missing", drop(policies_path)),
            ("policies_zero", lambda r: r[policies_path].__setitem__("total_count", 0)),
            (
                "branch_wildcard",
                lambda r: r[policies_path]["branch_policies"][0].__setitem__("name", "*"),
            ),
            (
                "branch_tag",
                lambda r: r[policies_path]["branch_policies"][0].__setitem__("type", "tag"),
            ),
            (
                "extra_policy",
                lambda r: r[policies_path]["branch_policies"].append({"id": 12, "type": "branch", "name": "dev"}),
            ),
            ("approvals_missing", drop(approvals_path)),
            ("approvals_empty", lambda r: r.__setitem__(approvals_path, [])),
            ("approval_rejected", lambda r: r[approvals_path][0].__setitem__("state", "rejected")),
            ("approval_wrong_user", lambda r: r[approvals_path][0]["user"].__setitem__("id", 1)),
            ("approval_wrong_env", lambda r: r[approvals_path][0]["environments"][0].__setitem__("id", 1)),
            (
                "approval_env_bypass",
                lambda r: r[approvals_path][0]["environments"][0].__setitem__("can_admins_bypass", True),
            ),
            (
                "approval_duplicate",
                lambda r: r[approvals_path].append(copy.deepcopy(r[approvals_path][0])),
            ),
        ]
        for label, mutate in mutations:
            with self.subTest(label=label):
                routes = copy.deepcopy(base_routes)
                mutate(routes)
                client = FakeGitHubClient(routes)
                with self.assertRaises(rs.EnvironmentGateError):
                    rs.verify_publication_environment(
                        client,
                        run_id=123456,
                        expected_environment_id=fixture["environment_id"],
                        now_fn=lambda: NOW,
                    )
        valid = rs.verify_publication_environment(
            FakeGitHubClient(copy.deepcopy(base_routes)),
            run_id=123456,
            expected_environment_id=fixture["environment_id"],
            now_fn=lambda: NOW,
        )
        self.assertEqual(valid["environment"]["id"], fixture["environment_id"])
        self.assertEqual(valid["approval"]["state"], "approved")
        reversed_routes = copy.deepcopy(base_routes)
        reversed_routes[env_path]["protection_rules"].reverse()
        valid_reversed = rs.verify_publication_environment(
            FakeGitHubClient(reversed_routes),
            run_id=123456,
            expected_environment_id=fixture["environment_id"],
            now_fn=lambda: NOW,
        )
        self.assertEqual(valid_reversed["environment"]["id"], fixture["environment_id"])
        self.assertEqual(valid_reversed["approval"]["state"], "approved")

    def test_freshness_boundaries_and_expired_artifacts(self):
        fixture = build_publication_fixture(self.root)
        binding = fixture["binding_bundle"]["binding"]
        fetcher = FakeDatabaseMetadataFetcher(fixture["db_modified"])
        valid = rs.verify_validation_publication_freshness(
            binding,
            database_metadata_fetcher=fetcher,
            now_fn=lambda: NOW,
        )
        self.assertEqual(valid["validation_age_seconds"], 0.0)
        self.assertEqual(
            valid["database_age_seconds"],
            (NOW - dt.datetime(2026, 12, 16, 21, 59, 6, tzinfo=dt.timezone.utc)).total_seconds(),
        )
        self.assertFalse(valid["database_age_warning"])
        self.assertEqual(valid["canonical_database_metadata"]["modified"], DEFAULT_DB_MODIFIED)
        self.assertEqual(len(fetcher.calls), 1)
        bad_bindings = []
        future = copy.deepcopy(binding)
        future["validation"]["completion_timestamp"] = rs.format_timestamp(NOW + dt.timedelta(seconds=1))
        future["validation"]["evidence_expires_at"] = rs.format_timestamp(NOW + dt.timedelta(hours=24, seconds=1))
        bad_bindings.append(("future_completion", future, NOW, DEFAULT_DB_MODIFIED))
        expired = copy.deepcopy(binding)
        expired["validation"]["completion_timestamp"] = rs.format_timestamp(NOW - dt.timedelta(hours=25))
        expired["validation"]["evidence_expires_at"] = rs.format_timestamp(NOW - dt.timedelta(hours=1))
        bad_bindings.append(("expired_evidence", expired, NOW, DEFAULT_DB_MODIFIED))
        future_db = copy.deepcopy(binding)
        future_db["validation"]["database_last_modified"] = rs.format_timestamp(NOW + dt.timedelta(seconds=1))
        bad_bindings.append(("future_db", future_db, NOW, DEFAULT_DB_MODIFIED))
        for label, candidate, when, live_modified in bad_bindings:
            with self.subTest(label=label), self.assertRaises(rs.PublicationEligibilityError):
                rs.verify_validation_publication_freshness(
                    candidate,
                    database_metadata_fetcher=FakeDatabaseMetadataFetcher(live_modified),
                    now_fn=lambda when=when: when,
                )
        live_mismatch = FakeDatabaseMetadataFetcher(
            rs.format_timestamp(NOW - dt.timedelta(days=1))
        )
        with self.assertRaisesRegex(
            rs.PublicationEligibilityError, "does not match validation-bound database timestamp"
        ):
            rs.verify_validation_publication_freshness(
                binding,
                database_metadata_fetcher=live_mismatch,
                now_fn=lambda: NOW,
            )
        fetch_failure = FakeDatabaseMetadataFetcher(
            responses=[rs.DatabaseFailure("live metadata unavailable\ncontrol")]
        )
        with self.assertRaises(rs.PublicationEligibilityError) as caught:
            rs.verify_validation_publication_freshness(
                binding,
                database_metadata_fetcher=fetch_failure,
                now_fn=lambda: NOW,
            )
        self.assertIn("live canonical vulnerability database metadata check failed", str(caught.exception))
        self.assertNotIn("\n", str(caught.exception))
        # Artifact metadata expiration fails before any mutation.
        routes = copy.deepcopy(fixture["client"].routes)
        routes["/repos/loxley/aerolatch/actions/artifacts/555"]["expired"] = True
        client = PublicationFakeClient(routes, dict(fixture["client"].artifacts))
        code, result = self._run_publish(fixture, client=client)
        self.assertEqual(code, 1)
        self.assertEqual(result["state"], rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE)
        self.assertEqual(client.mutations, [])

    def test_publication_allows_old_database_metadata_with_live_match_and_warning(self):
        old_modified = rs.format_timestamp(NOW - dt.timedelta(days=8))
        with tempfile.TemporaryDirectory() as tmp_text:
            fixture = build_publication_fixture(Path(tmp_text), db_modified=old_modified)
            binding = fixture["binding_bundle"]["binding"]
            self.assertTrue(fixture["validation_manifest"]["binary_scan"]["database_validation"]["age_warning"])
            self.assertEqual(
                fixture["validation_manifest"]["binary_scan"]["database_validation"]["warnings"],
                [rs.DATABASE_AGE_WARNING_MESSAGE],
            )
            fetcher = FakeDatabaseMetadataFetcher(old_modified)
            freshness = rs.verify_validation_publication_freshness(
                binding,
                database_metadata_fetcher=fetcher,
                now_fn=lambda: NOW,
            )
            self.assertTrue(freshness["database_age_warning"])
            self.assertEqual(freshness["canonical_database_metadata"]["modified"], old_modified)
            client = self._fresh_client(fixture)
            summary_path = Path(tmp_text) / "publish-summary.md"
            with mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(summary_path)}, clear=False):
                code, result = self._run_publish(
                    fixture,
                    client=client,
                    database_metadata_fetcher=FakeDatabaseMetadataFetcher(old_modified),
                )
            self.assertEqual(code, 0, result)
            self.assertEqual(result["state"], rs.PUBLICATION_STATE_PUBLISHED_VERIFIED)
            self.assertTrue(result["database_age_warning"])
            self.assertEqual(result["database_age_warning_message"], rs.DATABASE_AGE_WARNING_MESSAGE)
            retained = result["database_freshness"]
            self.assertEqual(retained["checked_at"], rs.format_timestamp(NOW))
            self.assertEqual(retained["validation_age_seconds"], 0.0)
            self.assertEqual(
                retained["evidence_expires_at"],
                rs.format_timestamp(NOW + dt.timedelta(seconds=rs.MAX_PUBLICATION_EVIDENCE_AGE_SECONDS)),
            )
            self.assertEqual(
                retained["database_age_seconds"],
                (NOW - dt.datetime(2026, 12, 12, 23, 0, 0, tzinfo=dt.timezone.utc)).total_seconds(),
            )
            self.assertTrue(retained["database_age_warning"])
            self.assertEqual(
                retained["database_age_warning_threshold_seconds"],
                rs.DATABASE_AGE_WARNING_SECONDS,
            )
            self.assertEqual(retained["canonical_database_metadata"]["modified"], old_modified)
            summary = summary_path.read_text(encoding="utf-8")
            markdown = rs.publication_result_summary_markdown(result)
            for output in (summary, markdown):
                self.assertIn("## Release publication result", output)
                self.assertIn("- Database age warning:", output)
                self.assertIn(rs.md_plain(rs.DATABASE_AGE_WARNING_MESSAGE), output)

    def test_publication_rechecks_refetch_metadata_and_fail_closed_before_mutation(self):
        fixture = build_publication_fixture(self.root)
        advanced = rs.format_timestamp(NOW - dt.timedelta(days=1))
        for label, responses, expected_error in (
            (
                "advance_on_recheck",
                [DEFAULT_DB_MODIFIED, advanced],
                "does not match validation-bound database timestamp",
            ),
            (
                "fetch_failure_on_recheck",
                [DEFAULT_DB_MODIFIED, rs.DatabaseFailure("live metadata unavailable")],
                "live canonical vulnerability database metadata check failed",
            ),
        ):
            with self.subTest(label=label):
                fetcher = FakeDatabaseMetadataFetcher(responses=responses)
                client = PublicationFakeClient(
                    copy.deepcopy(fixture["client"].routes),
                    dict(fixture["client"].artifacts or {}),
                )
                code, result = self._run_publish(
                    fixture,
                    client=client,
                    database_metadata_fetcher=fetcher,
                )
                self.assertEqual(code, 1)
                self.assertEqual(result["state"], rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE)
                self.assertFalse(result["published"])
                self.assertIn(expected_error, result["error"])
                self.assertEqual(client.mutations, [])
                self.assertEqual(len(fetcher.calls), 2)
                self.assertFalse(result["database_age_warning"])
                self.assertIsNone(result["database_age_warning_message"])
                self.assertEqual(
                    result["database_freshness"]["canonical_database_metadata"]["modified"],
                    DEFAULT_DB_MODIFIED,
                )
                self.assertEqual(result["database_freshness"]["checked_at"], rs.format_timestamp(NOW))

    def test_publication_retains_latest_successful_database_freshness_across_rechecks(self):
        fixture = build_publication_fixture(self.root)
        original = rs.verify_validation_publication_freshness
        observed: list[dict[str, object]] = []
        clock = {"calls": 0}

        def advancing_now():
            clock["calls"] += 1
            return NOW + dt.timedelta(seconds=clock["calls"])

        def tracking_freshness(binding, **kwargs):
            value = original(binding, **kwargs)
            observed.append(copy.deepcopy(value))
            return value

        with mock.patch.object(rs, "verify_validation_publication_freshness", side_effect=tracking_freshness):
            code, result = self._run_publish(fixture, now_fn=advancing_now)
        self.assertEqual(code, 0, result)
        self.assertEqual(len(observed), 11)
        self.assertEqual(result["database_freshness"], observed[-1])
        self.assertNotEqual(observed[0]["checked_at"], observed[-1]["checked_at"])
        self.assertGreater(str(observed[-1]["checked_at"]), str(observed[0]["checked_at"]))
        self.assertFalse(result["database_freshness"]["database_age_warning"])
        self.assertFalse(result["database_age_warning"])
        self.assertIsNone(result["database_age_warning_message"])

    def test_publication_tampered_database_metadata_evidence_fails_closed(self):
        mutations = (
            ("missing_metadata", lambda m: m.pop("database_metadata", None)),
            (
                "warning_state_tamper",
                lambda m: m["binary_scan"]["database_validation"].__setitem__("age_warning", True),
            ),
        )
        for label, mutate in mutations:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                updated = self._rewrite_validation_zip(fixture, mutate)
                client = self._fresh_client(fixture)
                code, result = self._run_publish(fixture, client=client, **updated)
                self.assertEqual(code, 1)
                self.assertEqual(result["state"], rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE)
                self.assertFalse(result["published"])
                self.assertEqual(client.mutations, [])
                self.assertIsNone(result["database_freshness"])
                self.assertFalse(result["database_age_warning"])
                self.assertIsNone(result["database_age_warning_message"])

    def test_freshness_verifier_requires_bound_manifest_metadata_evidence(self):
        fixture = build_publication_fixture(self.root)
        binding = fixture["binding_bundle"]["binding"]

        def set_post_as_pre(candidate):
            validation = candidate["validation"]
            post = validation["database_metadata"]["post_scan"]
            validation["database_metadata"]["pre_scan"] = post
            validation["database_metadata"]["post_scan"] = {
                "status": "UNAVAILABLE",
                "database": rs.CANONICAL_DATABASE,
                "metadata_url": rs.CANONICAL_DATABASE_METADATA_URL,
                "modified": None,
                "observed_at": None,
                "error": "swapped post observation",
            }

        cases = (
            ("missing_metadata", lambda c: c["validation"].pop("database_metadata")),
            (
                "wrong_metadata_url",
                lambda c: c["validation"]["database_metadata"].__setitem__(
                    "metadata_url", "https://example.invalid/index/db.json"
                ),
            ),
            (
                "consistency_failed",
                lambda c: c["validation"]["database_metadata"]["consistency"].__setitem__(
                    "status", "FAIL"
                ),
            ),
            (
                "consistency_transition",
                lambda c: c["validation"]["database_metadata"]["consistency"].__setitem__(
                    "transition", "advanced"
                ),
            ),
            (
                "bound_timestamp_mismatch",
                lambda c: c["validation"].__setitem__(
                    "database_last_modified", rs.format_timestamp(NOW - dt.timedelta(seconds=1))
                ),
            ),
            ("swapped_post_unavailable", set_post_as_pre),
        )
        for label, mutate in cases:
            with self.subTest(label=label):
                candidate = copy.deepcopy(binding)
                mutate(candidate)
                fetcher = FakeDatabaseMetadataFetcher(fixture["db_modified"])
                with self.assertRaises(rs.PublicationEligibilityError):
                    rs.verify_validation_publication_freshness(
                        candidate,
                        database_metadata_fetcher=fetcher,
                        now_fn=lambda: NOW,
                    )
                self.assertEqual(fetcher.calls, [])

    def test_publication_happy_path_stable_and_prerelease(self):
        for version, prerelease, expected_latest in (
            ("v0.7.0", False, 9001),
            ("v0.7.0-rc.1", True, 489286980),
        ):
            with self.subTest(version=version), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text), version=version)
                client = self._fresh_client(fixture)
                summary_path = Path(tmp_text) / "publish-summary.md"
                with mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(summary_path)}, clear=False):
                    code, result = self._run_publish(fixture, client=client)
                self.assertEqual(code, 0, result)
                self.assertEqual(result["state"], rs.PUBLICATION_STATE_PUBLISHED_VERIFIED)
                self.assertTrue(result["published"])
                self.assertFalse(result["reconciled"])
                self.assertIsNone(result["failure_code"])
                self.assertEqual(len(fixture["publication_database_metadata_fetcher"].calls), 11)
                self.assertFalse(result["database_age_warning"])
                self.assertIsNone(result["database_age_warning_message"])
                self.assertFalse(result["database_freshness"]["database_age_warning"])
                self.assertEqual(
                    result["database_freshness"]["database_age_warning_threshold_seconds"],
                    rs.DATABASE_AGE_WARNING_SECONDS,
                )
                self.assertEqual(
                    result["database_freshness"]["canonical_database_metadata"]["modified"],
                    DEFAULT_DB_MODIFIED,
                )
                summary = summary_path.read_text(encoding="utf-8")
                self.assertIn("## Release publication result", summary)
                self.assertNotIn("Database age warning", summary)
                self.assertNotIn("older than seven days", summary)
                self.assertEqual(result["release"]["prerelease"], prerelease)
                self.assertEqual(result["release"]["make_latest"], not prerelease)
                mutation_names = [name for name, _ in client.mutations]
                self.assertEqual(
                    mutation_names,
                    ["create_tag_ref", "create_release"] + ["upload_release_asset"] * 7 + ["update_release"],
                )
                tag_mutation = client.mutations[0][1]
                self.assertEqual(tag_mutation["tag"], version)
                self.assertEqual(tag_mutation["sha"], fixture["source_commit"])
                release_payload = client.mutations[1][1]
                self.assertTrue(release_payload["draft"])
                self.assertEqual(release_payload["target_commitish"], fixture["source_commit"])
                self.assertEqual(release_payload["prerelease"], prerelease)
                self.assertEqual(release_payload["make_latest"], "false" if prerelease else "true")
                uploads = [payload for name, payload in client.mutations if name == "upload_release_asset"]
                self.assertEqual([item["name"] for item in uploads], sorted(item["name"] for item in fixture["binding_bundle"]["binding"]["assets"]))
                self.assertTrue(all(item["size"] > 0 for item in uploads))
                publish_payload = client.mutations[-1][1]["payload"]
                self.assertEqual(
                    publish_payload,
                    {"draft": False, "prerelease": prerelease, "make_latest": "false" if prerelease else "true"},
                )
                latest = client.routes["/repos/loxley/aerolatch/releases/latest"]
                self.assertEqual(latest["id"], expected_latest)
                self.assertEqual(client.routes["/repos/loxley/aerolatch/releases/9001"]["tag_name"], version)
        destructive_names = {
            name for name in dir(rs.GitHubClient) if any(word in name.lower() for word in ("delete", "remove", "overwrite"))
        }
        self.assertEqual(destructive_names, set())

    def test_publication_rejects_before_mutation_on_all_mandatory_gates(self):
        fixture = build_publication_fixture(self.root)
        base_routes = copy.deepcopy(fixture["client"].routes)
        base_artifacts = dict(fixture["client"].artifacts or {})
        cases = []
        cases.append(("binding_mismatch", copy.deepcopy(base_routes), "0" * 64, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/git/ref/heads/main"]["object"]["sha"] = "0" * 40
        cases.append(("main_advanced", routes, None, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/git/ref/tags/v0.7.0"] = {
            "ref": "refs/tags/v0.7.0",
            "object": {"sha": fixture["source_commit"], "type": "commit"},
        }
        cases.append(("tag_conflict", routes, None, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/releases"].append(
            {"id": 1, "tag_name": fixture["version"], "draft": True, "prerelease": False}
        )
        cases.append(("release_conflict", routes, None, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/actions/workflows/404639306/runs"]["workflow_runs"][0]["conclusion"] = "failure"
        cases.append(("ci_failed", routes, None, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/code-scanning/analyses"][0]["results_count"] = 1
        cases.append(("codeql_results", routes, None, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/releases"].append(
            {"id": 9002, "tag_name": "v0.8.0", "draft": False, "prerelease": False}
        )
        cases.append(("semver_not_forward", routes, None, lambda: NOW))
        cases.append(("stale_evidence", copy.deepcopy(base_routes), None, lambda: NOW + dt.timedelta(hours=24, seconds=1)))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/environments/release-publish"]["can_admins_bypass"] = True
        cases.append(("environment_drift", routes, None, lambda: NOW))
        routes = copy.deepcopy(base_routes)
        routes["/repos/loxley/aerolatch/actions/artifacts/555"]["digest"] = "sha256:" + "0" * 64
        cases.append(("artifact_metadata_tamper", routes, None, lambda: NOW))
        for label, routes, binding_digest, now_fn in cases:
            with self.subTest(label=label):
                client = PublicationFakeClient(routes, dict(base_artifacts))
                code, result = self._run_publish(
                    fixture,
                    client=client,
                    binding=binding_digest,
                    now_fn=now_fn,
                )
                self.assertEqual(code, 1)
                self.assertFalse(result["published"])
                self.assertIn(
                    result["state"],
                    (rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE, rs.PUBLICATION_STATE_OUTCOME_UNKNOWN),
                )
                self.assertEqual(client.mutations, [])
                if label in {"binding_mismatch", "stale_evidence", "environment_drift", "artifact_metadata_tamper"}:
                    self.assertIsNone(result["database_freshness"])
                else:
                    self.assertIsNotNone(result["database_freshness"])
                    self.assertEqual(result["database_freshness"]["checked_at"], rs.format_timestamp(NOW))
                self.assertFalse(result["database_age_warning"])
                self.assertIsNone(result["database_age_warning_message"])

    def test_publication_summary_sanitizes_database_warning_and_omits_when_false(self):
        base = {
            "state": rs.PUBLICATION_STATE_PUBLISHED_VERIFIED,
            "published": True,
            "reconciled": True,
            "failure_code": None,
            "error": None,
            "release": {"tag": "v0.7.0"},
            "source": {"commit_sha": "a" * 40},
            "release_id": 9001,
            "mutations_attempted": [],
        }
        warning_result = {
            **base,
            "database_age_warning": True,
            "database_age_warning_message": "older\n<script>alert(1)</script> | `x`",
            "database_freshness": {"database_age_warning": True},
        }
        markdown = rs.publication_result_summary_markdown(warning_result)
        self.assertIn("- Database age warning:", markdown)
        self.assertNotIn("<script>", markdown)
        self.assertNotIn("\n<script>", markdown)
        self.assertIn("&#92;n", markdown)
        self.assertIn("&#124;", markdown)
        freshness_only = {
            **base,
            "database_age_warning": False,
            "database_age_warning_message": None,
            "database_freshness": {"database_age_warning": True},
        }
        fallback = rs.publication_result_summary_markdown(freshness_only)
        self.assertIn(rs.md_plain(rs.DATABASE_AGE_WARNING_MESSAGE), fallback)
        no_warning = {
            **base,
            "database_age_warning": False,
            "database_age_warning_message": "stale warning must not render",
            "database_freshness": {"database_age_warning": False},
        }
        clean = rs.publication_result_summary_markdown(no_warning)
        self.assertNotIn("Database age warning", clean)
        self.assertNotIn("stale warning", clean)
        self.assertNotIn("older than seven days", clean)

    def test_cli_publish_outputs_database_age_warning_only_when_active(self):
        argv = [
            "publish",
            "--version",
            "v0.7.0",
            "--source-commit",
            "a" * 40,
            "--source-tree",
            "b" * 40,
            "--run-id",
            "123456",
            "--run-attempt",
            "1",
            "--preflight-artifact-id",
            "444",
            "--preflight-artifact-digest",
            "sha256:" + "1" * 64,
            "--preflight-manifest-sha256",
            "2" * 64,
            "--build-artifact-id",
            "555",
            "--build-artifact-digest",
            "sha256:" + "3" * 64,
            "--build-manifest-sha256",
            "4" * 64,
            "--validation-artifact-id",
            "666",
            "--validation-artifact-digest",
            "sha256:" + "5" * 64,
            "--validation-manifest-sha256",
            "6" * 64,
            "--authorization-binding-sha256",
            "7" * 64,
            "--expected-ci-run-id",
            "50678407170",
            "--expected-ci-run-attempt",
            "1",
            "--expected-codeql-run-id",
            "50678407154",
            "--expected-codeql-analysis-id",
            "2448411699",
            "--source-root",
            str(self.root),
        ]
        base_result = {
            "state": rs.PUBLICATION_STATE_PUBLISHED_VERIFIED,
            "published": True,
            "reconciled": True,
            "failure_code": None,
            "error": None,
            "release": {"tag": "v0.7.0"},
            "release_id": 9001,
            "database_freshness": {"database_age_warning": True},
            "database_age_warning": True,
            "database_age_warning_message": rs.DATABASE_AGE_WARNING_MESSAGE,
        }
        for label, warning_active, output in (
            ("warning", True, base_result),
            (
                "fresh",
                False,
                {
                    **base_result,
                    "database_freshness": {"database_age_warning": False},
                    "database_age_warning": False,
                    "database_age_warning_message": None,
                },
            ),
        ):
            with self.subTest(label=label):
                stdout, stderr = io.StringIO(), io.StringIO()
                with mock.patch.object(rs, "_build_client_from_env", return_value=mock.Mock()), mock.patch.object(
                    rs, "publish_release_artifact", return_value=(0, output)
                ), mock.patch.object(sys, "stdout", stdout), mock.patch.object(sys, "stderr", stderr):
                    code = rs.main(argv)
                self.assertEqual(code, 0)
                self.assertIn("Release publication verified:", stdout.getvalue())
                if warning_active:
                    self.assertIn(
                        f"WARNING [release-security] {rs.DATABASE_AGE_WARNING_MESSAGE}",
                        stdout.getvalue(),
                    )
                else:
                    self.assertNotIn("WARNING [release-security]", stdout.getvalue())
                    self.assertNotIn("older than seven days", stdout.getvalue())
                self.assertEqual(stderr.getvalue(), "")

    def test_publication_upload_url_redirect_and_credential_safety(self):
        release_id = 9001
        valid_urls = (
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets{?name,label}",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets{?name}",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets",
        )
        for value in valid_urls:
            self.assertEqual(
                rs.validate_release_upload_url(value, release_id),
                "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets",
            )
        bad_urls = (
            "http://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets{?name,label}",
            "https://evil.example/repos/loxley/aerolatch/releases/9001/assets{?name,label}",
            "https://api.github.com/repos/loxley/aerolatch/releases/9001/assets",
            "https://user:supersecret@uploads.github.com/repos/loxley/aerolatch/releases/9001/assets",
            "https://uploads.github.com/repos/loxley/other/releases/9001/assets",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9002/assets",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets/extra",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets?name=x",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets#frag",
            "https://uploads.github.com/repos/loxley/aerolatch/releases/9001/assets{?name,other}",
        )
        for value in bad_urls:
            with self.subTest(url=value), self.assertRaises(rs.PublicationStateError) as caught:
                rs.validate_release_upload_url(value, release_id)
            self.assertNotIn("supersecret", str(caught.exception))
        client = rs.GitHubClient(token="TOP_SECRET_TOKEN", api_url="https://evil.example")
        with self.assertRaises(rs.ApiError) as caught:
            client._trusted_api_url("/repos/loxley/aerolatch/git/refs")
        self.assertNotIn("TOP_SECRET_TOKEN", str(caught.exception))
        valid_client = rs.GitHubClient(token="TOP_SECRET_TOKEN")
        self.assertEqual(
            valid_client._trusted_api_url("/repos/loxley/aerolatch/releases"),
            "https://api.github.com/repos/loxley/aerolatch/releases",
        )
        with self.assertRaises(rs.ApiError):
            rs._RejectRedirectHandler().redirect_request(
                None, None, 302, "Found", {}, "https://evil.example/steal"
            )
        handler = rs._StripAuthOnCrossHostRedirect()
        req = urllib.request.Request(
            "https://api.github.com/repos/loxley/aerolatch/releases",
            headers={"Authorization": "Bearer TOP_SECRET_TOKEN"},
        )
        redirected = handler.redirect_request(
            req, None, 302, "Found", {}, "https://pipelines.actions.githubusercontent.com/download"
        )
        self.assertNotIn("Authorization", redirected.headers)
        self.assertNotIn("TOP_SECRET_TOKEN", str(redirected.header_items()))
        with self.assertRaises(rs.PublicationStateError):
            valid_client.upload_release_asset(
                "https://evil.example/repos/loxley/aerolatch/releases/9001/assets",
                release_id,
                "checksums.txt",
                b"data",
                "text/plain",
            )
        # Untrusted API-provided upload URL is rejected before any upload mutation.
        fixture = build_publication_fixture(self.root)
        client = self._fresh_client(fixture)
        client.draft_create_mode = "bad_upload_url"
        code, result = self._run_publish(fixture, client=client)
        self.assertEqual(code, 1)
        self.assertEqual(result["state"], rs.PUBLICATION_STATE_PARTIAL_REMOTE)
        self.assertFalse(result["published"])
        self.assertEqual([name for name, _ in client.mutations], ["create_tag_ref", "create_release"])

    def test_publication_bad_draft_metadata_stops_before_upload(self):
        for mode, expected_fragment in (("bad_metadata", "body"), ("bad_title", "title")):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                client = self._fresh_client(fixture)
                client.draft_create_mode = mode
                code, result = self._run_publish(fixture, client=client)
                self.assertEqual(code, 1)
                self.assertEqual(result["state"], rs.PUBLICATION_STATE_PARTIAL_REMOTE)
                self.assertFalse(result["published"])
                self.assertEqual([name for name, _ in client.mutations], ["create_tag_ref", "create_release"])
                self.assertIn(expected_fragment, result["error"])

    def test_known_tag_failure_distinguishes_absent_from_unreadable_observation(self):
        cases = (
            ("known_absent", "read", rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE, True, False),
            ("unreadable_after_failed_mutation", "fail_after_create", rs.PUBLICATION_STATE_OUTCOME_UNKNOWN, False, None),
        )
        for label, read_mode, expected_state, expected_known, expected_present in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                client = self._fresh_client(fixture)
                client.tag_create_mode = "fail"
                client.tag_read_mode = read_mode
                code, result = self._run_publish(fixture, client=client)
                self.assertEqual(code, 1)
                self.assertEqual(result["state"], expected_state)
                self.assertFalse(result["published"])
                self.assertEqual([name for name, _ in client.mutations], ["create_tag_ref"])
                observed = result["observed_remote_state"]["tag"]
                self.assertIs(observed.get("known"), expected_known)
                if expected_present is not None:
                    self.assertIs(observed.get("present"), expected_present)

    def test_ambiguous_early_mutations_reconcile_and_never_adopt_or_continue(self):
        cases = [
            ("tag_present", "tag_create_mode", "ambiguous_present", ["create_tag_ref"], rs.PUBLICATION_STATE_PARTIAL_REMOTE, False),
            ("tag_absent", "tag_create_mode", "ambiguous_absent", ["create_tag_ref"], rs.PUBLICATION_STATE_OUTCOME_UNKNOWN, False),
            ("draft_present", "draft_create_mode", "ambiguous_present", ["create_tag_ref", "create_release"], rs.PUBLICATION_STATE_PARTIAL_REMOTE, False),
            ("draft_absent", "draft_create_mode", "ambiguous_absent", ["create_tag_ref", "create_release"], rs.PUBLICATION_STATE_OUTCOME_UNKNOWN, False),
            (
                "asset_present",
                "asset_upload_mode",
                "ambiguous_present",
                ["create_tag_ref", "create_release", "upload_release_asset"],
                rs.PUBLICATION_STATE_PARTIAL_REMOTE,
                False,
            ),
            (
                "asset_absent",
                "asset_upload_mode",
                "ambiguous_absent",
                ["create_tag_ref", "create_release", "upload_release_asset"],
                rs.PUBLICATION_STATE_PARTIAL_REMOTE,
                False,
            ),
        ]
        for label, attribute, mode, expected_mutations, expected_state, published in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                client = self._fresh_client(fixture)
                setattr(client, attribute, mode)
                code, result = self._run_publish(fixture, client=client)
                self.assertEqual(code, 1)
                self.assertEqual(result["state"], expected_state)
                self.assertIs(result["published"], published)
                self.assertEqual([name for name, _ in client.mutations], expected_mutations)
                self.assertNotIn("update_release", [name for name, _ in client.mutations])
                self.assertIn("observed_remote_state", result)

    def test_ambiguous_final_patch_reconciliation_and_published_verification_failure(self):
        cases = [
            (
                "ambiguous_published",
                "ambiguous_published",
                0,
                rs.PUBLICATION_STATE_PUBLISHED_VERIFIED,
                True,
                True,
            ),
            (
                "ambiguous_not_published",
                "ambiguous_not_published",
                1,
                rs.PUBLICATION_STATE_PARTIAL_REMOTE,
                False,
                False,
            ),
            (
                "published_bad_verification",
                "bad_verification",
                1,
                rs.PUBLICATION_STATE_PUBLISHED_VERIFICATION_FAILED,
                True,
                False,
            ),
            (
                "publish_failure",
                "fail",
                1,
                rs.PUBLICATION_STATE_PARTIAL_REMOTE,
                False,
                False,
            ),
            (
                "still_draft_response",
                "still_draft",
                1,
                rs.PUBLICATION_STATE_PARTIAL_REMOTE,
                False,
                False,
            ),
        ]
        for label, mode, expected_code, expected_state, published, reconciled in cases:
            with self.subTest(label=label), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                client = self._fresh_client(fixture)
                client.publish_mode = mode
                code, result = self._run_publish(fixture, client=client)
                self.assertEqual(code, expected_code)
                self.assertEqual(result["state"], expected_state)
                self.assertIs(result["published"], published)
                self.assertEqual(result["reconciled"], reconciled)
                self.assertEqual([name for name, _ in client.mutations].count("update_release"), 1)

    def test_publication_asset_response_and_inventory_failures(self):
        for mode in ("digest_null", "digest_bad", "state_open", "fail", "unexpected_asset"):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as tmp_text:
                fixture = build_publication_fixture(Path(tmp_text))
                client = self._fresh_client(fixture)
                client.asset_upload_mode = mode
                code, result = self._run_publish(fixture, client=client)
                self.assertEqual(code, 1)
                self.assertEqual(result["state"], rs.PUBLICATION_STATE_PARTIAL_REMOTE)
                self.assertFalse(result["published"])
                self.assertEqual([name for name, _ in client.mutations].count("upload_release_asset"), 1)
                self.assertNotIn("update_release", [name for name, _ in client.mutations])

    def test_publication_partial_asset_upload_failure_stops_without_retry(self):
        fixture = build_publication_fixture(self.root)
        client = self._fresh_client(fixture)
        client.asset_upload_fail_after = 2
        code, result = self._run_publish(fixture, client=client)
        self.assertEqual(code, 1)
        self.assertEqual(result["state"], rs.PUBLICATION_STATE_PARTIAL_REMOTE)
        self.assertFalse(result["published"])
        mutation_names = [name for name, _ in client.mutations]
        self.assertEqual(mutation_names.count("upload_release_asset"), 3)
        self.assertEqual(mutation_names[:2], ["create_tag_ref", "create_release"])
        self.assertNotIn("update_release", mutation_names)
        observed_assets = result["observed_remote_state"]["assets"]["assets"]
        self.assertEqual(len(observed_assets), 2)
        self.assertTrue(all(asset["state"] == "uploaded" for asset in observed_assets))

    def test_publication_tampered_binding_and_asset_bytes_rejected_without_mutation(self):
        fixture = build_publication_fixture(self.root)
        client = PublicationFakeClient(
            copy.deepcopy(fixture["client"].routes), dict(fixture["client"].artifacts or {})
        )
        # Tamper build artifact bytes while API digest/size metadata stays old: fail before mutation.
        client.artifacts[555] = fixture["outer_data"] + b"tampered"
        code, result = self._run_publish(fixture, client=client)
        self.assertEqual(code, 1)
        self.assertEqual(result["state"], rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE)
        self.assertFalse(result["published"])
        self.assertEqual(client.mutations, [])
        # Tamper preflight evidence bytes inside validation artifact while metadata is unchanged.
        client = PublicationFakeClient(
            copy.deepcopy(fixture["client"].routes), dict(fixture["client"].artifacts or {})
        )
        with zipfile.ZipFile(io.BytesIO(fixture["validation_zip"])) as zf:
            members = {info.filename: zf.read(info.filename) for info in zf.infolist()}
        members[rs.PREFLIGHT_EVIDENCE_FILENAME] = members[rs.PREFLIGHT_EVIDENCE_FILENAME].replace(b"v0.7.0", b"v0.7.1")
        client.artifacts[666] = make_zip(
            members, {name: 0o644 for name in members}, method=zipfile.ZIP_DEFLATED
        )
        code, result = self._run_publish(fixture, client=client)
        self.assertEqual(code, 1)
        self.assertEqual(result["state"], rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE)
        self.assertEqual(client.mutations, [])
        # Preflight artifact metadata tampering is rejected before any mutation.
        fixture2 = build_publication_fixture(self.root / "preflight-tamper")
        client2 = self._fresh_client(fixture2)
        client2.routes["/repos/loxley/aerolatch/actions/artifacts/444"]["digest"] = "sha256:" + "0" * 64
        code, result = self._run_publish(fixture2, client=client2)
        self.assertEqual(code, 1)
        self.assertEqual(result["state"], rs.PUBLICATION_STATE_FAILED_BEFORE_REMOTE)
        self.assertEqual(client2.mutations, [])


class EvidenceReportTests(unittest.TestCase):
    def test_sanitization_boundaries(self):
        value = "line1\nline2\r\x1b[31m|`*_[x](y)`::set-env name=X::Y" + "a" * 2000
        flat = rs.flatten_text(value, 120)
        self.assertIn("\\n", flat)
        self.assertIn("\\x1b", flat)
        self.assertNotIn("\n", flat)
        self.assertLessEqual(len(flat), 120)
        md = rs.md_code(value)
        self.assertFalse(any(ch in md.replace("&#124;", "") for ch in ("\n", "\r")))
        self.assertTrue(md.startswith("<code>"))
        self.assertIn("&#40;", md)
        self.assertIn("&#124;", md)

    def test_report_contains_unavailable_codeql_note_and_scope_limits(self):
        root = Path(tempfile.mkdtemp())
        try:
            fixture = build_validation_fixture(root)
            output = root / "out"
            with patch_build_info(fixture), mock.patch.dict(os.environ, {"FAKE_SCANNER_MODE": "clean"}, clear=False):
                code, manifest = rs.validate_release_artifact(
                    client=fixture["client"],
                    source_root=fixture["root"],
                    output_dir=output,
                    version=fixture["version"],
                    source_commit=fixture["commit"],
                    source_tree=fixture["tree"],
                    build_artifact_id=555,
                    build_artifact_digest=fixture["outer_digest"],
                    build_manifest_sha256=fixture["manifest_sha"],
                    expected_ci_run_id=50678407170,
                    expected_ci_run_attempt=1,
                    expected_codeql_run_id=50678407154,
                    expected_codeql_analysis_id=2448411699,
                    run_id=123456,
                    run_attempt=1,
                    scanner=str(fixture["scanner"]),
                    database_metadata_fetcher=fixture["database_metadata_fetcher"],
                    now_fn=lambda: NOW,
                )
            self.assertEqual(code, 0)
            self.assertEqual(manifest["eligibility"]["codeql"]["analysis"]["warning_count"], None)
            report = (output / "report.md").read_text(encoding="utf-8")
            self.assertIn("unavailable when null", report)
            self.assertIn("seven days", report)
            self.assertIn("24 hours", report)
            self.assertIn("live canonical index/db.json metadata", report)
            self.assertIn("metadata consistency, not cryptographic database/scanner integrity", report)
            self.assertIn("no unknown vulnerabilities exist", report)
            self.assertIn("Canonical metadata consistency: status=<code>PASS</code>", report)
            self.assertIn("Pre-scan canonical metadata", report)
            self.assertIn("Post-scan canonical metadata", report)
            self.assertIn("Existing published v0.6.0 binaries are not remediated", report)
            self.assertIn("Validation-only", report)
        finally:
            shutil.rmtree(root, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
