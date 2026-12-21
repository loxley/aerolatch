#!/usr/bin/env python3
"""Trusted Go-version policy gate and authorization-binding helpers.

Uses only the Python standard library and the installed Go toolchain. The
policy source is the target branch's committed go.mod. Policy validation runs
``go mod edit -json`` with an explicitly local, offline environment so parsing
cannot trigger implicit toolchain switching or module downloads.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import Mapping

CANONICAL_GO_VERSION = re.compile(r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")
SHA_RE = re.compile(r"^[0-9a-f]{40}$")
RUN_ID_RE = re.compile(r"^[0-9]+$")

# Keep this allowlist in sync with supported CI workflow triggers and the
# shell extraction allowlist in .github/workflows/ci.yml. Workflow trigger
# lists and shell reason/path allowlists there must be reviewed together when
# intentionally changing policy. GitHub reports "workflow_call" inside a
# reusable workflow; it is a non-PR context without pull_request payload data.
ALLOWED_EVENTS = frozenset(
    {"pull_request", "push", "schedule", "workflow_dispatch", "workflow_call"}
)

PROTECTED_PATHS = frozenset(
    {
        ".github/release-footer.md.tmpl",
        ".github/workflows/ci.yml",
        ".github/workflows/codeql.yml",
        ".github/workflows/release-publish.yml",
        ".github/workflows/release.yml",
        ".goreleaser.yaml",
        "scripts/go_version_gate.py",
        "scripts/release_security.py",
        "scripts/test_go_version_gate.py",
        "scripts/test_release_security.py",
    }
)
ALLOWED_APPROVAL_REASONS = frozenset(
    {"protected_paths", "version_decrease", "version_increase"}
)
DOCS_ONLY_FILES = frozenset(
    {"README.md", "CONTRIBUTING.md", "AGENTS.md", "SECURITY.md"}
)
DOCS_ONLY_FLAT_PATH = re.compile(r"^docs/[^/]+\.md$")
POLICY_OUTPUT_KEYS = (
    "base_sha",
    "pr_head_sha",
    "merge_sha",
    "base_go_version",
    "proposed_go_version",
    "effective_go_version",
    "approval_required",
    "approval_reasons",
    "protected_paths_changed",
    "docs_only",
    "docs_base_sha",
)
APPROVAL_FIELD_KEYS = (
    "approval_base_sha",
    "approval_pr_head_sha",
    "approval_merge_sha",
    "approval_proposed_go_version",
    "approval_reasons",
    "approval_protected_paths_changed",
    "approval_run_id",
    "approval_run_attempt",
)
AGGREGATE_FIELDS = (
    "event_name",
    "quality",
    "test",
    "vulnerabilities",
    "snapshot",
    "policy",
    "minimum",
    "approval",
    "current_merge_sha",
    "event_base_sha",
    "event_pr_head_sha",
    "current_run_id",
    "current_run_attempt",
    "policy_approval_required",
    "policy_base_sha",
    "policy_pr_head_sha",
    "policy_merge_sha",
    "policy_base_go_version",
    "policy_proposed_go_version",
    "policy_effective_go_version",
    "policy_approval_reasons",
    "policy_protected_paths_changed",
    "approval_base_sha",
    "approval_pr_head_sha",
    "approval_merge_sha",
    "approval_proposed_go_version",
    "approval_reasons",
    "approval_protected_paths_changed",
    "approval_run_id",
    "approval_run_attempt",
    "docs_only",
    "docs_base_sha",
    "actor",
)


class GateError(Exception):
    """A malformed input or a policy violation."""


@dataclass(frozen=True)
class GoVersion:
    major: int
    minor: int
    patch: int

    @property
    def text(self) -> str:
        return f"{self.major}.{self.minor}.{self.patch}"

    @property
    def key(self) -> tuple[int, int, int]:
        return (self.major, self.minor, self.patch)

    @classmethod
    def parse(cls, value: object, field: str = "Go version") -> "GoVersion":
        if not isinstance(value, str):
            raise GateError(f"{field} must be a string")
        if not CANONICAL_GO_VERSION.fullmatch(value):
            raise GateError(
                f"{field} {value!r} must be a canonical stable full patch version "
                "such as 1.26.12"
            )
        major, minor, patch = (int(part) for part in value.split("."))
        if major < 1:
            raise GateError(f"{field} {value!r} must have a positive major version")
        return cls(major=major, minor=minor, patch=patch)


@dataclass(frozen=True)
class PolicyResult:
    base_sha: str
    pr_head_sha: str
    merge_sha: str
    base_go_version: str
    proposed_go_version: str
    effective_go_version: str
    approval_required: bool
    approval_reasons: tuple[str, ...]
    protected_paths_changed: tuple[str, ...]
    version_change: str
    docs_only: bool = False
    docs_base_sha: str = ""

    def outputs(self) -> dict[str, str]:
        return {
            "base_sha": self.base_sha,
            "pr_head_sha": self.pr_head_sha,
            "merge_sha": self.merge_sha,
            "base_go_version": self.base_go_version,
            "proposed_go_version": self.proposed_go_version,
            "effective_go_version": self.effective_go_version,
            "approval_required": "true" if self.approval_required else "false",
            "approval_reasons": ",".join(self.approval_reasons),
            "protected_paths_changed": ",".join(self.protected_paths_changed),
            "docs_only": "true" if self.docs_only else "false",
            "docs_base_sha": self.docs_base_sha,
        }


def validate_sha(value: object, field: str) -> str:
    if not isinstance(value, str) or not SHA_RE.fullmatch(value):
        raise GateError(f"{field} must be a 40-character lowercase hexadecimal SHA")
    return value


def validate_event_name(value: object) -> str:
    if not isinstance(value, str) or not value:
        raise GateError("event name is required")
    if value not in ALLOWED_EVENTS:
        allowed = ", ".join(sorted(ALLOWED_EVENTS))
        raise GateError(f"unsupported event name {value!r}; allowed events: {allowed}")
    return value


def validate_canonical_version(value: object, field: str) -> GoVersion:
    return GoVersion.parse(value, field=field)


def parse_approval_reasons(value: object) -> tuple[str, ...]:
    if not isinstance(value, str):
        raise GateError("approval reasons must be a string")
    if value == "":
        return ()
    parts = value.split(",")
    if any(part not in ALLOWED_APPROVAL_REASONS for part in parts):
        raise GateError(f"unexpected approval reason in {value!r}")
    if len(set(parts)) != len(parts):
        raise GateError(f"duplicate approval reason in {value!r}")
    if tuple(parts) != tuple(sorted(parts)):
        raise GateError(f"approval reasons are not in canonical sorted order: {value!r}")
    return tuple(parts)


def parse_protected_paths(value: object) -> tuple[str, ...]:
    if not isinstance(value, str):
        raise GateError("protected paths must be a string")
    if value == "":
        return ()
    parts = value.split(",")
    if any(part not in PROTECTED_PATHS for part in parts):
        raise GateError(f"unexpected protected path in {value!r}")
    if len(set(parts)) != len(parts):
        raise GateError(f"duplicate protected path in {value!r}")
    if tuple(parts) != tuple(sorted(parts)):
        raise GateError(f"protected paths are not in canonical sorted order: {value!r}")
    return tuple(parts)


def _parser_environment() -> dict[str, str]:
    env = dict(os.environ)
    env.update(
        {
            "GOTOOLCHAIN": "local",
            "GOWORK": "off",
            "GOPROXY": "off",
            "GOENV": "off",
            "GOFLAGS": "",
        }
    )
    return env


def parse_go_mod(path: Path, *, cwd: Path | None = None) -> GoVersion:
    """Strictly parse a go.mod file without allowing toolchain switching."""
    try:
        resolved = path.resolve()
        before = resolved.read_bytes()
    except OSError as error:
        raise GateError(f"cannot read go.mod {path}: {error}") from error

    env = _parser_environment()
    command = ["go", "mod", "edit", "-json", str(resolved)]
    try:
        result = subprocess.run(
            command,
            cwd=str((cwd or resolved.parent).resolve()),
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
    except OSError as error:
        raise GateError(f"cannot run Go module parser: {error}") from error
    if result.returncode != 0:
        detail = result.stderr.strip() or result.stdout.strip() or "unknown error"
        raise GateError(f"go mod edit -json failed: {detail}")

    try:
        after = resolved.read_bytes()
    except OSError as error:
        raise GateError(f"cannot re-read go.mod {path}: {error}") from error
    if before != after:
        raise GateError(f"Go parser unexpectedly modified input file {path}")

    try:
        data = json.loads(result.stdout)
    except json.JSONDecodeError as error:
        raise GateError(f"Go parser returned invalid JSON: {error}") from error
    if not isinstance(data, dict):
        raise GateError("Go parser returned a non-object JSON document")

    module = data.get("Module")
    if not isinstance(module, dict):
        raise GateError("go.mod has no valid module declaration")
    module_path = module.get("Path")
    if not isinstance(module_path, str) or not module_path.strip():
        raise GateError("go.mod has no valid module declaration")

    if "Toolchain" in data:
        raise GateError("go.mod must not contain a toolchain directive")

    if "Go" not in data:
        raise GateError("go.mod is missing a go directive")
    raw_go = data["Go"]
    if not isinstance(raw_go, str) or not raw_go:
        raise GateError("go.mod has an invalid go directive")
    return validate_canonical_version(raw_go, "go directive")


def verify_actual_toolchain(expected_version: str) -> str:
    """Assert GOTOOLCHAIN=local and actual GOVERSION equals the exact minimum."""
    expected = validate_canonical_version(expected_version, "expected Go version")
    if os.environ.get("GOTOOLCHAIN") != "local":
        raise GateError("GOTOOLCHAIN environment must be exactly 'local'")
    env = dict(os.environ)
    env["GOTOOLCHAIN"] = "local"
    try:
        result = subprocess.run(
            ["go", "env", "-json", "GOTOOLCHAIN", "GOVERSION"],
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
    except OSError as error:
        raise GateError(f"cannot run go env: {error}") from error
    if result.returncode != 0:
        detail = result.stderr.strip() or result.stdout.strip() or "unknown error"
        raise GateError(f"go env failed: {detail}")
    try:
        data = json.loads(result.stdout)
    except json.JSONDecodeError as error:
        raise GateError(f"go env returned invalid JSON: {error}") from error
    if not isinstance(data, dict):
        raise GateError("go env returned a non-object JSON document")
    if data.get("GOTOOLCHAIN") != "local":
        raise GateError(
            f"actual GOTOOLCHAIN is {data.get('GOTOOLCHAIN')!r}; expected 'local'"
        )
    expected_runtime = f"go{expected.text}"
    actual_runtime = data.get("GOVERSION")
    if actual_runtime != expected_runtime:
        raise GateError(
            f"actual Go toolchain {actual_runtime!r} does not equal required "
            f"{expected_runtime!r}"
        )
    return actual_runtime


def _run_git(root: Path, arguments: list[str], *, text: bool = False) -> subprocess.CompletedProcess:
    try:
        result = subprocess.run(
            ["git", *arguments],
            cwd=str(root.resolve()),
            capture_output=True,
            text=text,
            check=False,
        )
    except OSError as error:
        raise GateError(f"cannot run git: {error}") from error
    if result.returncode != 0:
        stderr = result.stderr.decode("utf-8", errors="replace") if isinstance(result.stderr, bytes) else result.stderr
        raise GateError(f"git {' '.join(arguments)} failed: {stderr.strip()}")
    return result


def git_head(root: Path) -> str:
    result = _run_git(root, ["rev-parse", "--verify", "HEAD"], text=True)
    return validate_sha(result.stdout.strip(), "checked-out HEAD SHA")


def git_show_file(root: Path, revision: str, path: str) -> bytes:
    validate_sha(revision, "Git revision")
    result = _run_git(root, ["show", f"{revision}:{path}"])
    return result.stdout


def git_changed_paths(root: Path, base_revision: str, head_revision: str) -> set[str]:
    validate_sha(base_revision, "trusted base SHA")
    validate_sha(head_revision, "tested merge SHA")
    result = _run_git(
        root,
        [
            "-c",
            "core.quotePath=false",
            "diff",
            "--name-status",
            "--find-renames",
            "--no-ext-diff",
            "--no-textconv",
            "-z",
            base_revision,
            head_revision,
            "--",
        ],
    )
    try:
        tokens = result.stdout.decode("utf-8", errors="surrogateescape").split("\0")
    except (AttributeError, UnicodeError) as error:
        raise GateError(f"cannot decode git diff output: {error}") from error
    paths: set[str] = set()
    index = 0
    while index < len(tokens):
        status = tokens[index]
        index += 1
        if status == "":
            if any(token != "" for token in tokens[index:]):
                raise GateError("malformed git diff output")
            break
        if not status or status[0] not in "ACDMRTUXB":
            raise GateError(f"unexpected git diff status {status!r}")
        if status[0] in {"R", "C"}:
            if index + 1 >= len(tokens):
                raise GateError("truncated rename entry in git diff output")
            old_path = tokens[index]
            new_path = tokens[index + 1]
            index += 2
            if not old_path or not new_path:
                raise GateError("empty rename path in git diff output")
            paths.update((old_path, new_path))
        else:
            if index >= len(tokens):
                raise GateError("truncated path entry in git diff output")
            changed_path = tokens[index]
            index += 1
            if not changed_path:
                raise GateError("empty path in git diff output")
            paths.add(changed_path)
    return paths


def _actor_text_is_valid(value: object) -> bool:
    if not isinstance(value, str) or not value:
        return False
    return not any(
        character.isspace() or ord(character) < 32 or ord(character) == 127
        for character in value
    )


def actor_allowed_for_docs_only(value: object) -> bool:
    if not isinstance(value, str) or not _actor_text_is_valid(value):
        return False
    lowered = value.lower()
    return lowered != "dependabot" and not lowered.endswith("[bot]")


def is_docs_only_path(path: str) -> bool:
    if any(ord(character) < 32 or ord(character) == 127 for character in path):
        return False
    if path in PROTECTED_PATHS:
        return False
    if path in DOCS_ONLY_FILES:
        return True
    return DOCS_ONLY_FLAT_PATH.fullmatch(path) is not None


def _git_object_is_blob(root: Path, object_sha: str) -> bool:
    validate_sha(object_sha, "Git object SHA")
    result = _run_git(root, ["cat-file", "-t", object_sha], text=True)
    return result.stdout.strip() == "blob"


def _git_is_ancestor(root: Path, ancestor: str, descendant: str) -> bool:
    validate_sha(ancestor, "trusted base SHA")
    validate_sha(descendant, "tested merge SHA")
    try:
        result = subprocess.run(
            ["git", "merge-base", "--is-ancestor", ancestor, descendant],
            cwd=str(root.resolve()),
            capture_output=True,
            check=False,
        )
    except OSError as error:
        raise GateError(f"cannot run git ancestry check: {error}") from error
    if result.returncode == 0:
        return True
    if result.returncode == 1:
        return False
    detail = result.stderr.decode("utf-8", errors="replace").strip()
    raise GateError(f"git ancestry check failed: {detail}")


def git_raw_diff_entries(
    root: Path, base_revision: str, head_revision: str
) -> tuple[tuple[str, str, str, str, str, str, str], ...]:
    validate_sha(base_revision, "trusted base SHA")
    validate_sha(head_revision, "tested merge SHA")
    result = _run_git(
        root,
        [
            "-c",
            "core.quotePath=false",
            "diff",
            "--raw",
            "--no-abbrev",
            "--find-renames",
            "--no-ext-diff",
            "--no-textconv",
            "-z",
            base_revision,
            head_revision,
            "--",
        ],
    )
    raw = result.stdout
    if raw == b"":
        return ()
    if not raw.endswith(b"\0"):
        raise GateError("malformed git diff output: missing terminator")
    tokens = raw[:-1].split(b"\0")
    entries: list[tuple[str, str, str, str, str, str, str]] = []
    index = 0
    while index < len(tokens):
        try:
            header = tokens[index].decode("ascii")
        except UnicodeDecodeError as error:
            raise GateError("malformed git diff output: non-ASCII header") from error
        index += 1
        if not header.startswith(":"):
            raise GateError("malformed git diff output: missing entry header")
        fields = header[1:].split(" ")
        if len(fields) != 5:
            raise GateError("malformed git diff output: unexpected header fields")
        old_mode, new_mode, old_sha, new_sha, status = fields
        if not (
            re.fullmatch(r"[0-7]{6}", old_mode)
            and re.fullmatch(r"[0-7]{6}", new_mode)
            and SHA_RE.fullmatch(old_sha)
            and SHA_RE.fullmatch(new_sha)
            and re.fullmatch(r"[ACDMRTUXB][0-9]*", status)
        ):
            raise GateError("malformed git diff output: invalid entry metadata")
        if status[0] in {"R", "C"}:
            if index + 1 >= len(tokens):
                raise GateError("truncated rename or copy entry in git diff output")
            path_tokens = tokens[index : index + 2]
            index += 2
        else:
            if index >= len(tokens):
                raise GateError("truncated path entry in git diff output")
            path_tokens = tokens[index : index + 1]
            index += 1
        try:
            paths = [token.decode("utf-8") for token in path_tokens]
        except UnicodeDecodeError as error:
            raise GateError("malformed git diff output: invalid UTF-8 path") from error
        if any(not path for path in paths):
            raise GateError("malformed git diff output: empty path")
        if status[0] in {"R", "C"}:
            old_path, new_path = paths
        else:
            old_path = new_path = paths[0]
        entries.append(
            (old_mode, new_mode, old_sha, new_sha, status, old_path, new_path)
        )
    return tuple(entries)


def classify_docs_only(
    root: Path, base_sha: str, merge_sha: str, actor: str
) -> bool:
    if not actor_allowed_for_docs_only(actor):
        return False
    try:
        base = validate_sha(base_sha, "trusted base SHA")
        merge = validate_sha(merge_sha, "tested merge SHA")
        if base == merge:
            return False
        if not _git_is_ancestor(root, base, merge):
            return False
        entries = git_raw_diff_entries(root, base, merge)
    except GateError:
        return False
    if not entries:
        return False
    try:
        for old_mode, new_mode, old_sha, new_sha, status, old_path, new_path in entries:
            if status != "M":
                return False
            if old_mode != "100644" or new_mode != "100644":
                return False
            if old_sha == new_sha or old_sha == "0" * 40 or new_sha == "0" * 40:
                return False
            if old_path != new_path:
                return False
            if not is_docs_only_path(old_path):
                return False
            if not _git_object_is_blob(root, old_sha):
                return False
            if not _git_object_is_blob(root, new_sha):
                return False
    except GateError:
        return False
    return True


def evaluate_policy(
    root: Path,
    event_name: str,
    base_sha: str = "",
    pr_head_sha: str = "",
    merge_sha: str = "",
    *,
    actor: str | None = None,
) -> PolicyResult:
    root = root.resolve()
    event_name = validate_event_name(event_name)
    merge = validate_sha(merge_sha, "tested merge SHA")
    head = git_head(root)
    if head != merge:
        raise GateError(
            f"checked-out HEAD {head} does not equal tested merge SHA {merge}"
        )

    proposed = parse_go_mod(root / "go.mod", cwd=root)
    if event_name != "pull_request":
        return PolicyResult(
            base_sha=merge,
            pr_head_sha=merge,
            merge_sha=merge,
            base_go_version=proposed.text,
            proposed_go_version=proposed.text,
            effective_go_version=proposed.text,
            approval_required=False,
            approval_reasons=(),
            protected_paths_changed=(),
            version_change="unchanged",
            docs_only=False,
            docs_base_sha="",
        )

    base = validate_sha(base_sha, "trusted base SHA")
    pr_head = validate_sha(pr_head_sha, "PR head SHA")
    base_bytes = git_show_file(root, base, "go.mod")
    with tempfile.TemporaryDirectory(prefix="go-version-policy-") as temporary:
        temp_root = Path(temporary)
        base_path = temp_root / "go.mod"
        try:
            base_path.write_bytes(base_bytes)
        except OSError as error:
            raise GateError(f"cannot materialize trusted base go.mod: {error}") from error
        base_version = parse_go_mod(base_path, cwd=temp_root)

    if proposed.key > base_version.key:
        version_change = "increase"
        version_reason = "version_increase"
    elif proposed.key < base_version.key:
        version_change = "decrease"
        version_reason = "version_decrease"
    else:
        version_change = "unchanged"
        version_reason = ""

    changed_paths = git_changed_paths(root, base, merge)
    protected_changed = tuple(sorted(path for path in changed_paths if path in PROTECTED_PATHS))
    reasons: list[str] = []
    if version_reason:
        reasons.append(version_reason)
    if protected_changed:
        reasons.append("protected_paths")
    reasons_tuple = tuple(sorted(reasons))
    resolved_actor = os.environ.get("GITHUB_ACTOR", "") if actor is None else actor
    docs_only = (
        not reasons_tuple
        and isinstance(resolved_actor, str)
        and classify_docs_only(root, base, merge, resolved_actor)
    )

    return PolicyResult(
        base_sha=base,
        pr_head_sha=pr_head,
        merge_sha=merge,
        base_go_version=base_version.text,
        proposed_go_version=proposed.text,
        effective_go_version=proposed.text,
        approval_required=bool(reasons_tuple),
        approval_reasons=reasons_tuple,
        protected_paths_changed=protected_changed,
        version_change=version_change,
        docs_only=docs_only,
        docs_base_sha=base if docs_only else "",
    )


def write_github_output(path: Path, result: PolicyResult) -> None:
    outputs = result.outputs()
    lines: list[str] = []
    for key in POLICY_OUTPUT_KEYS:
        value = outputs[key]
        if any(character in value for character in "\r\n\0"):
            raise GateError(f"policy output {key!r} contains unsafe characters")
        lines.append(f"{key}={value}")
    try:
        with path.open("a", encoding="utf-8") as handle:
            handle.write("\n".join(lines) + "\n")
    except OSError as error:
        raise GateError(f"cannot write GitHub output file {path}: {error}") from error


def evaluate_aggregate(values: Mapping[str, object]) -> list[str]:
    """Return fail-closed CI aggregation violations (empty means allowed)."""
    violations: list[str] = []

    def value(name: str) -> str:
        candidate = values.get(name, "")
        return candidate if isinstance(candidate, str) else ""

    def expect_success(name: str) -> None:
        actual = value(name)
        if actual != "success":
            violations.append(f"required job {name!r} result is {actual!r}; expected 'success'")

    docs_only_raw = value("docs_only")
    if docs_only_raw not in {"true", "false"}:
        violations.append(
            f"docs_only is {docs_only_raw!r}; expected 'true' or 'false'"
        )
        return violations
    docs_only = docs_only_raw == "true"
    actor = value("actor")
    if not _actor_text_is_valid(actor):
        violations.append("actor is missing or malformed")
        return violations
    docs_base_raw = value("docs_base_sha")
    docs_base = ""
    if docs_only:
        try:
            docs_base = validate_sha(docs_base_raw, "docs-only base SHA")
        except GateError as error:
            violations.append(str(error))
        if not actor_allowed_for_docs_only(actor):
            violations.append("docs-only fast path requires a non-bot actor")
    elif docs_base_raw:
        violations.append("docs_base_sha must be empty when docs_only is false")

    expect_success("policy")
    if docs_only:
        for job in ("quality", "test", "vulnerabilities", "snapshot", "minimum"):
            actual = value(job)
            if actual != "skipped":
                violations.append(
                    f"required job {job!r} result is {actual!r}; expected 'skipped' for docs-only"
                )
    else:
        for job in ("quality", "test", "vulnerabilities", "snapshot", "minimum"):
            expect_success(job)

    event_name = value("event_name")
    try:
        event_name = validate_event_name(event_name)
    except GateError as error:
        violations.append(str(error))
        return violations
    if docs_only and event_name != "pull_request":
        violations.append("docs-only fast path is only allowed for pull_request events")
    approval_required = value("policy_approval_required")
    if approval_required not in {"true", "false"}:
        violations.append(
            f"policy approval_required is {approval_required!r}; expected 'true' or 'false'"
        )
        return violations

    try:
        current_merge = validate_sha(value("current_merge_sha"), "current merge SHA")
        policy_base = validate_sha(value("policy_base_sha"), "policy base SHA")
        policy_pr_head = validate_sha(value("policy_pr_head_sha"), "policy PR head SHA")
        policy_merge = validate_sha(value("policy_merge_sha"), "policy merge SHA")
        base_version = validate_canonical_version(
            value("policy_base_go_version"), "policy base Go version"
        )
        proposed_version = validate_canonical_version(
            value("policy_proposed_go_version"), "policy proposed Go version"
        )
        effective_version = validate_canonical_version(
            value("policy_effective_go_version"), "policy effective Go version"
        )
        reasons = parse_approval_reasons(value("policy_approval_reasons"))
        protected_paths = parse_protected_paths(value("policy_protected_paths_changed"))
    except GateError as error:
        violations.append(str(error))
        return violations

    if effective_version != proposed_version:
        violations.append("effective Go version must equal proposed Go version")

    expected_reasons: list[str] = []
    if proposed_version.key > base_version.key:
        expected_reasons.append("version_increase")
    elif proposed_version.key < base_version.key:
        expected_reasons.append("version_decrease")
    if protected_paths:
        expected_reasons.append("protected_paths")
    if reasons != tuple(sorted(expected_reasons)):
        violations.append(
            f"policy approval reasons {reasons!r} do not match version/path state "
            f"{tuple(sorted(expected_reasons))!r}"
        )

    expected_approval_required = "true" if expected_reasons else "false"
    if approval_required != expected_approval_required:
        violations.append(
            f"policy approval_required {approval_required!r} does not match "
            f"computed {expected_approval_required!r}"
        )
    if docs_only:
        if base_version != proposed_version:
            violations.append("docs-only policy must not change the Go version")
        if reasons or protected_paths:
            violations.append(
                "docs-only policy must not report version or protected-path changes"
            )
        if approval_required != "false":
            violations.append("docs-only policy must not require approval")

    if event_name == "pull_request":
        try:
            event_base = validate_sha(value("event_base_sha"), "event base SHA")
            event_pr_head = validate_sha(value("event_pr_head_sha"), "event PR head SHA")
        except GateError as error:
            violations.append(str(error))
            return violations
        if policy_base != event_base:
            violations.append("policy base SHA does not match event base SHA")
        if policy_pr_head != event_pr_head:
            violations.append("policy PR head SHA does not match event PR head SHA")
        if policy_merge != current_merge:
            violations.append("policy merge SHA does not match tested merge SHA")
        if docs_only and docs_base != policy_base:
            violations.append("docs-only base SHA does not match policy base SHA")
    else:
        if not (policy_base == policy_pr_head == policy_merge == current_merge):
            violations.append(
                "non-PR policy SHA outputs must all equal the current tested commit"
            )
        if value("event_base_sha") or value("event_pr_head_sha"):
            violations.append("non-PR event must not provide pull request SHA fields")
        if base_version != proposed_version or reasons or protected_paths:
            violations.append("non-PR policy must not report a policy change")
        if approval_required != "false":
            violations.append("non-PR policy must not require approval")

    approval_result = value("approval")
    if approval_required == "true":
        if event_name != "pull_request":
            violations.append("approval can only be required for pull request events")
        if approval_result != "success":
            violations.append(
                f"authorization job result is {approval_result!r}; expected 'success'"
            )
        try:
            approval_base = validate_sha(value("approval_base_sha"), "approval base SHA")
            approval_head = validate_sha(
                value("approval_pr_head_sha"), "approval PR head SHA"
            )
            approval_merge = validate_sha(
                value("approval_merge_sha"), "approval merge SHA"
            )
            approval_version = validate_canonical_version(
                value("approval_proposed_go_version"), "approval proposed Go version"
            )
            approval_reasons = parse_approval_reasons(value("approval_reasons"))
            approval_paths = parse_protected_paths(
                value("approval_protected_paths_changed")
            )
            approval_run_id = value("approval_run_id")
            approval_run_attempt = value("approval_run_attempt")
            current_run_id = value("current_run_id")
            current_run_attempt = value("current_run_attempt")
            if not RUN_ID_RE.fullmatch(approval_run_id):
                violations.append("approval run ID is missing or malformed")
            if not RUN_ID_RE.fullmatch(approval_run_attempt):
                violations.append("approval run attempt is missing or malformed")
            if not RUN_ID_RE.fullmatch(current_run_id):
                violations.append("current run ID is missing or malformed")
            if not RUN_ID_RE.fullmatch(current_run_attempt):
                violations.append("current run attempt is missing or malformed")
            if approval_base != policy_base:
                violations.append("approval base SHA does not match policy base SHA")
            if approval_head != policy_pr_head:
                violations.append("approval PR head SHA does not match policy PR head SHA")
            if approval_merge != policy_merge:
                violations.append("approval merge SHA does not match policy merge SHA")
            if approval_merge != current_merge:
                violations.append("approval merge SHA does not match tested merge SHA")
            if approval_version != proposed_version:
                violations.append("approval Go version does not match proposed Go version")
            if approval_reasons != reasons:
                violations.append("approval reasons do not match policy reasons")
            if approval_paths != protected_paths:
                violations.append("approval protected paths do not match policy paths")
            if approval_run_id != current_run_id:
                violations.append("approval run ID does not match current run ID")
            if approval_run_attempt != current_run_attempt:
                violations.append(
                    "approval run attempt does not match current run attempt"
                )
        except GateError as error:
            violations.append(str(error))
    else:
        if approval_result != "skipped":
            violations.append(
                f"authorization job result is {approval_result!r}; expected 'skipped' "
                "when approval is not required"
            )
        for key in APPROVAL_FIELD_KEYS:
            if value(key) != "":
                violations.append(
                    f"authorization output {key!r} must be empty when approval is not required"
                )
    return violations


def _add_aggregate_arguments(parser: argparse.ArgumentParser) -> None:
    for field in AGGREGATE_FIELDS:
        parser.add_argument(
            "--" + field.replace("_", "-"),
            dest=field,
            default="",
        )


def parse_args(argv: list[str] | None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    evaluate = subparsers.add_parser("evaluate", help="validate Go version policy")
    evaluate.add_argument("--repo-root", type=Path, default=Path("."))
    evaluate.add_argument("--event-name", required=True)
    evaluate.add_argument("--base-sha", default="")
    evaluate.add_argument("--pr-head-sha", default="")
    evaluate.add_argument("--merge-sha", required=True)
    evaluate.add_argument("--github-output", type=Path)

    actual = subparsers.add_parser(
        "verify-actual", help="verify actual Go toolchain matches exact minimum"
    )
    actual.add_argument("--expected-version", required=True)

    aggregate = subparsers.add_parser("aggregate", help="enforce CI aggregation")
    _add_aggregate_arguments(aggregate)
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    try:
        if args.command == "evaluate":
            result = evaluate_policy(
                args.repo_root,
                args.event_name,
                args.base_sha,
                args.pr_head_sha,
                args.merge_sha,
            )
            if args.github_output is not None:
                write_github_output(args.github_output, result)
            print(
                "Go version policy evaluated: "
                f"base={result.base_go_version} proposed={result.proposed_go_version} "
                f"effective={result.effective_go_version} "
                f"approval_required={str(result.approval_required).lower()} "
                f"reasons={','.join(result.approval_reasons) or 'none'} "
                f"protected_paths={','.join(result.protected_paths_changed) or 'none'} "
                f"docs_only={str(result.docs_only).lower()} "
                f"docs_base_sha={result.docs_base_sha or 'none'} "
                f"base_sha={result.base_sha} pr_head_sha={result.pr_head_sha} "
                f"merge_sha={result.merge_sha}"
            )
            return 0
        if args.command == "verify-actual":
            actual_runtime = verify_actual_toolchain(args.expected_version)
            print(
                f"Verified Go minimum toolchain: GOTOOLCHAIN=local GOVERSION={actual_runtime} "
                f"required=go{validate_canonical_version(args.expected_version, 'expected Go version').text}"
            )
            return 0
        if args.command == "aggregate":
            values = {field: getattr(args, field) for field in AGGREGATE_FIELDS}
            violations = evaluate_aggregate(values)
            if violations:
                print("Go version policy CI aggregation failed:", file=sys.stderr)
                for violation in violations:
                    print(f"- {violation}", file=sys.stderr)
                return 1
            print(
                "CI aggregate passed: required job results validated and authorization "
                f"state={values['policy_approval_required']} "
                f"docs_only={values['docs_only']} "
                f"run_id={values['current_run_id']} "
                f"run_attempt={values['current_run_attempt']}"
            )
            return 0
        raise GateError(f"unknown command {args.command!r}")
    except GateError as error:
        print(f"go version gate: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
