#!/usr/bin/env python3
"""Deterministic offline tests for scripts/release_security.py."""

from __future__ import annotations

import copy
import datetime as dt
import gzip
import hashlib
import io
import json
import os
import re
import shutil
import signal
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import time
import types
import unittest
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
    for relative in ("README.md", "aerolatch-nearby-tui.png", "aerolatch-tui.png"):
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
    def __init__(self, routes: dict[str, object], artifact_data: bytes | None = None):
        self.routes = routes
        self.artifact_data = artifact_data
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
        if self.artifact_data is None:
            raise AssertionError("no artifact data configured")
        if len(self.artifact_data) > max_bytes:
            raise rs.ArtifactError("artifact exceeds test limit")
        destination.write_bytes(self.artifact_data)
        return len(self.artifact_data), hashlib.sha256(self.artifact_data).hexdigest()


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


def build_validation_fixture(tmp: Path, *, version: str = "v0.7.0", scanner_mode: str = "clean", mutate_docs: str | None = None):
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
    }


def patch_build_info(fixture):
    commit = fixture["commit"]
    return mock.patch.object(
        rs,
        "read_go_build_info",
        side_effect=lambda executable, target_obj: fake_build_info(commit, target_obj),
    )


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
            ("clean", "FAIL_DATABASE", {"FAKE_SCANNER_DB_MODIFIED": "2000-01-01T00:00:00Z"}),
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

    def test_database_freshness_rechecked_at_validation_completion(self):
        fixture = build_validation_fixture(self.root)
        output = self.root / "out-completion-boundary"
        calls = {"count": 0}

        def advancing_now():
            calls["count"] += 1
            if calls["count"] >= 3:
                return NOW + dt.timedelta(seconds=1)
            return NOW

        with patch_build_info(fixture), mock.patch.dict(
            os.environ,
            {
                "FAKE_SCANNER_MODE": "clean",
                "FAKE_SCANNER_DB_MODIFIED": "2026-12-13T23:00:00Z",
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
                now_fn=advancing_now,
            )
        self.assertEqual(code, 1)
        self.assertEqual(manifest["validation"]["status"], "FAIL")
        self.assertIn("FAIL_DATABASE", manifest["validation"]["failure_codes"])
        self.assertEqual(manifest["validation"]["completion_timestamp"], "2026-12-20T23:00:01Z")
        self.assertEqual(manifest["binary_scan"]["overall_status"], "FAIL_DATABASE")
        self.assertEqual(manifest["binary_scan"]["database_validation"]["status"], "FAIL")
        self.assertIn(
            "vulnerability database is older than seven days at validation completion",
            manifest["binary_scan"]["database_validation"]["errors"],
        )
        self.assertTrue((output / "validation-manifest.json").is_file())
        self.assertTrue((output / "report.md").is_file())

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
                now_fn=lambda: NOW,
            )
        self.assertEqual(code, 1)
        self.assertIn("FAIL_ARCHIVE", manifest["validation"]["failure_codes"])

    def test_workflow_contract_validation_only_read_only_and_pinned(self):
        text = WORKFLOW.read_text(encoding="utf-8")
        self.assertRegex(text, r"(?m)^on:\n  workflow_dispatch:")
        for forbidden in ("push:", "pull_request:", "schedule:", "repository_dispatch:"):
            self.assertNotIn(forbidden, text)
        self.assertNotIn("contents: write", text)
        self.assertNotIn("environment:", text)
        self.assertNotIn("RELEASE_PUBLICATION_ENABLED", text)
        self.assertNotIn("continue-on-error", text)
        self.assertNotIn("gh release", text)
        self.assertNotIn("goreleaser release --clean --skip=publish", text.split("jobs:")[0])
        self.assertIn("cancel-in-progress: false", text)
        self.assertIn("retention-days: 7", text)
        self.assertIn("retention-days: 90", text)
        self.assertIn("if: always()", text)
        self.assertEqual(text.count("  preflight:"), 1)
        self.assertEqual(text.count("  build:"), 1)
        self.assertEqual(text.count("  validate:"), 1)
        self.assertNotIn("  publish:", text)
        uses = re.findall(r"uses:\s+([^\s#]+)", text)
        self.assertTrue(uses)
        for action in uses:
            self.assertRegex(action, r"@[0-9a-f]{40}$")
        self.assertNotIn("actions/download-artifact", text)
        self.assertNotIn("pullfrog", text.lower())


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
                    now_fn=lambda: NOW,
                )
            self.assertEqual(code, 0)
            self.assertEqual(manifest["eligibility"]["codeql"]["analysis"]["warning_count"], None)
            report = (output / "report.md").read_text(encoding="utf-8")
            self.assertIn("unavailable when null", report)
            self.assertIn("seven days", report)
            self.assertIn("24 hours", report)
            self.assertIn("Existing published v0.6.0 binaries are not remediated", report)
            self.assertIn("Validation-only", report)
        finally:
            shutil.rmtree(root, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
