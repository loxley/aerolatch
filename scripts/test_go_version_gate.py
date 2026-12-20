#!/usr/bin/env python3
"""Unit tests for scripts/go_version_gate.py (stdlib unittest only)."""

from __future__ import annotations

import contextlib
import io
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import go_version_gate as gate  # noqa: E402

REPO_ROOT = Path(__file__).resolve().parent.parent
CI_WORKFLOW = REPO_ROOT / ".github" / "workflows" / "ci.yml"
GATE_SCRIPT = REPO_ROOT / "scripts" / "go_version_gate.py"
BOOTSTRAP_REPOSITORY = "loxley/aerolatch"
BOOTSTRAP_PR_NUMBER = "27"
BOOTSTRAP_BASE_SHA = "911f0c727532f1518767dc4ee313cfac5cd0e042"
BOOTSTRAP_ENV_KEYS = (
    "GO_POLICY_BOOTSTRAP_REPOSITORY",
    "GO_POLICY_BOOTSTRAP_PR_NUMBER",
    "GO_POLICY_BOOTSTRAP_BASE_SHA",
)


def write(path: Path, text: str | bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(text, bytes):
        path.write_bytes(text)
    else:
        path.write_text(text, encoding="utf-8")


def go_mod(version: str = "1.26.12", extra: str = "") -> str:
    return f"module example.com/policy\n\ngo {version}\n{extra}"


def run_git(root: Path, *args: str) -> str:
    result = subprocess.run(
        ["git", *args],
        cwd=root,
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0:
        raise AssertionError(f"git {' '.join(args)} failed: {result.stderr}")
    return result.stdout.strip()


def init_repo(root: Path) -> None:
    run_git(root, "init", "-q")
    run_git(root, "config", "user.email", "qa@example.com")
    run_git(root, "config", "user.name", "QA")


def commit_all(root: Path, message: str) -> str:
    run_git(root, "add", "-A")
    run_git(root, "commit", "-qm", message)
    return run_git(root, "rev-parse", "HEAD")


def make_repo_with_base(tmp: str, base_text: str = "") -> tuple[Path, str]:
    root = Path(tmp)
    init_repo(root)
    write(root / "go.mod", base_text or go_mod("1.26.12"))
    write(root / "main.go", "package main\n\nfunc main() {}\n")
    base = commit_all(root, "base")
    return root, base


def commit_change(root: Path, go_version: str | None = None, extra: str = "") -> str:
    if go_version is not None:
        write(root / "go.mod", go_mod(go_version, extra))
    return commit_all(root, "change")


def aggregate_values(**overrides: str) -> dict[str, str]:
    base = {
        "event_name": "pull_request",
        "quality": "success",
        "test": "success",
        "vulnerabilities": "success",
        "snapshot": "success",
        "policy": "success",
        "minimum": "success",
        "approval": "success",
        "current_merge_sha": "c" * 40,
        "event_base_sha": "a" * 40,
        "event_pr_head_sha": "b" * 40,
        "current_run_id": "12345",
        "current_run_attempt": "1",
        "policy_approval_required": "true",
        "policy_base_sha": "a" * 40,
        "policy_pr_head_sha": "b" * 40,
        "policy_merge_sha": "c" * 40,
        "policy_base_go_version": "1.26.12",
        "policy_proposed_go_version": "1.27.5",
        "policy_effective_go_version": "1.27.5",
        "policy_approval_reasons": "version_increase",
        "policy_protected_paths_changed": "",
        "approval_base_sha": "a" * 40,
        "approval_pr_head_sha": "b" * 40,
        "approval_merge_sha": "c" * 40,
        "approval_proposed_go_version": "1.27.5",
        "approval_reasons": "version_increase",
        "approval_protected_paths_changed": "",
        "approval_run_id": "12345",
        "approval_run_attempt": "1",
    }
    base.update(overrides)
    return base


def unchanged_aggregate_values(**overrides: str) -> dict[str, str]:
    values = aggregate_values(
        approval="skipped",
        policy_approval_required="false",
        policy_proposed_go_version="1.26.12",
        policy_effective_go_version="1.26.12",
        policy_approval_reasons="",
        approval_base_sha="",
        approval_pr_head_sha="",
        approval_merge_sha="",
        approval_proposed_go_version="",
        approval_reasons="",
        approval_protected_paths_changed="",
        approval_run_id="",
        approval_run_attempt="",
    )
    values.update(overrides)
    return values


def extract_marked_blocks(begin: str, end: str) -> list[str]:
    text = CI_WORKFLOW.read_text(encoding="utf-8")
    blocks: list[str] = []
    position = 0
    while True:
        start = text.find(begin, position)
        if start == -1:
            break
        stop = text.find(end, start)
        if stop == -1:
            raise AssertionError(f"missing end marker {end!r} after {begin!r}")
        stop += len(end)
        blocks.append(textwrap.dedent(text[start:stop]))
        position = stop
    if not blocks:
        raise AssertionError(f"missing begin marker {begin!r}")
    return blocks


def extract_marked_block(begin: str, end: str) -> str:
    blocks = extract_marked_blocks(begin, end)
    if len(blocks) != 1:
        raise AssertionError(f"expected one {begin!r} block, found {len(blocks)}")
    return blocks[0]


def base_shell_environment() -> dict[str, str]:
    environment = os.environ.copy()
    for key in BOOTSTRAP_ENV_KEYS:
        environment.pop(key, None)
    environment["LC_ALL"] = "C"
    return environment


def run_shell_script(
    script: str,
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    env_overrides: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    environment = dict(env if env is not None else base_shell_environment())
    if env_overrides:
        environment.update(env_overrides)
    return subprocess.run(
        ["bash", "-c", script],
        cwd=str(cwd) if cwd is not None else None,
        env=environment,
        capture_output=True,
        text=True,
        check=False,
    )


def parse_stdout_values(stdout: str) -> dict[str, str]:
    values: dict[str, str] = {}
    for line in stdout.splitlines():
        if "=" in line:
            key, value = line.split("=", 1)
            values[key] = value
    return values


INSPECT_EXTRACTED_GATE = """
printf 'bootstrap=%s\\n' "$TRUSTED_GATE_BOOTSTRAP"
printf 'temp=%s\\n' "$TRUSTED_GATE_TEMP"
printf 'script=%s\\n' "$TRUSTED_GATE_SCRIPT"
printf 'temp_mode=%s\\n' "$(stat -c '%a' "$TRUSTED_GATE_TEMP")"
printf 'script_mode=%s\\n' "$(stat -c '%a' "$TRUSTED_GATE_SCRIPT")"
printf 'script_hash=%s\\n' "$(git -C "$PWD" hash-object "$TRUSTED_GATE_SCRIPT")"
"""


def run_extraction_helper(
    root: Path,
    runner_temp: Path,
    *,
    event_name: str,
    repository: str,
    pr_number: str,
    base_sha: str,
    pr_head_sha: str,
    merge_sha: str,
    body: str = "",
    env_overrides: dict[str, str] | None = None,
) -> subprocess.CompletedProcess[str]:
    helper = extract_marked_blocks(
        "# BEGIN TRUSTED_GATE_HELPER", "# END TRUSTED_GATE_HELPER"
    )[0]
    arguments = " ".join(
        shlex.quote(value)
        for value in (
            event_name,
            repository,
            pr_number,
            base_sha,
            pr_head_sha,
            merge_sha,
        )
    )
    script = "\n".join(
        [
            "set -euo pipefail",
            helper,
            "trap cleanup_trusted_gate EXIT",
            f'prepare_trusted_gate_script {arguments} "$PWD"',
            body,
            "",
        ]
    )
    environment = base_shell_environment()
    environment["RUNNER_TEMP"] = str(runner_temp)
    if env_overrides:
        environment.update(env_overrides)
    return run_shell_script(script, cwd=root, env=environment)


def make_empty_runner_temp(tmp: str) -> Path:
    runner_temp = Path(tmp) / "runner-temp"
    runner_temp.mkdir()
    return runner_temp


def make_fixture_repo(tmp: str) -> Path:
    root = Path(tmp) / "repo"
    root.mkdir()
    init_repo(root)
    write(root / "go.mod", go_mod("1.26.12"))
    return root


def write_git_wrapper(tmp: str) -> tuple[Path, dict[str, str]]:
    bin_dir = Path(tmp) / "bin"
    bin_dir.mkdir(exist_ok=True)
    real_git = shutil.which("git")
    if not real_git:
        raise AssertionError("git is not available")
    wrapper = bin_dir / "git"
    write(
        wrapper,
        textwrap.dedent(
            """\
            #!/usr/bin/env bash
            if [[ -n "${FAKE_GIT_MATCH:-}" && " $* " == *" ${FAKE_GIT_MATCH} "* ]]; then
              if [[ -n "${FAKE_GIT_OUTPUT:-}" ]]; then
                printf '%s\\n' "${FAKE_GIT_OUTPUT}"
              fi
              exit "${FAKE_GIT_EXIT:-1}"
            fi
            exec "${REAL_GIT:?}" "$@"
            """
        ),
    )
    wrapper.chmod(0o755)
    environment = {
        "PATH": f"{bin_dir}{os.pathsep}{os.environ.get('PATH', '')}",
        "REAL_GIT": real_git,
    }
    return wrapper, environment


ALL_PROTECTED_PATHS = (
    ".github/workflows/ci.yml,.github/workflows/codeql.yml,"
    "scripts/go_version_gate.py,scripts/test_go_version_gate.py"
)


def bootstrap_constants_for(base_sha: str) -> dict[str, str]:
    return {
        "GO_POLICY_BOOTSTRAP_REPOSITORY": BOOTSTRAP_REPOSITORY,
        "GO_POLICY_BOOTSTRAP_PR_NUMBER": BOOTSTRAP_PR_NUMBER,
        "GO_POLICY_BOOTSTRAP_BASE_SHA": base_sha,
    }


def bootstrap_auth_environment(base: str, head: str, merge: str) -> dict[str, str]:
    environment = base_shell_environment()
    environment.update(
        {
            "EVENT_NAME": "pull_request",
            "REPOSITORY": BOOTSTRAP_REPOSITORY,
            "PR_NUMBER": BOOTSTRAP_PR_NUMBER,
            **bootstrap_constants_for(base),
            "EVENT_BASE_SHA": base,
            "EVENT_PR_HEAD_SHA": head,
            "CURRENT_MERGE_SHA": merge,
            "CURRENT_RUN_ID": "12345",
            "CURRENT_RUN_ATTEMPT": "1",
            "QUALITY": "success",
            "TEST": "success",
            "VULNERABILITIES": "success",
            "SNAPSHOT": "success",
            "POLICY": "success",
            "MINIMUM": "success",
            "APPROVAL": "success",
            "POLICY_APPROVAL_REQUIRED": "true",
            "POLICY_BASE_SHA": base,
            "POLICY_PR_HEAD_SHA": head,
            "POLICY_MERGE_SHA": merge,
            "POLICY_BASE_GO_VERSION": "1.26.12",
            "POLICY_PROPOSED_GO_VERSION": "1.26.12",
            "POLICY_EFFECTIVE_GO_VERSION": "1.26.12",
            "POLICY_APPROVAL_REASONS": "protected_paths",
            "POLICY_PROTECTED_PATHS_CHANGED": ALL_PROTECTED_PATHS,
            "APPROVAL_BASE_SHA": base,
            "APPROVAL_PR_HEAD_SHA": head,
            "APPROVAL_MERGE_SHA": merge,
            "APPROVAL_PROPOSED_GO_VERSION": "1.26.12",
            "APPROVAL_APPROVAL_REASONS": "protected_paths",
            "APPROVAL_PROTECTED_PATHS_CHANGED": ALL_PROTECTED_PATHS,
            "APPROVAL_RUN_ID": "12345",
            "APPROVAL_RUN_ATTEMPT": "1",
        }
    )
    return environment


def approval_binding_environment(
    base: str, head: str, merge: str, output: Path, summary: Path
) -> dict[str, str]:
    environment = base_shell_environment()
    environment.update(
        {
            "EVENT_NAME": "pull_request",
            "REPOSITORY": BOOTSTRAP_REPOSITORY,
            "PR_NUMBER": BOOTSTRAP_PR_NUMBER,
            **bootstrap_constants_for(base),
            "APPROVAL_REQUIRED": "true",
            "POLICY_BASE_SHA": base,
            "POLICY_PR_HEAD_SHA": head,
            "POLICY_MERGE_SHA": merge,
            "POLICY_PROPOSED_GO_VERSION": "1.26.12",
            "POLICY_APPROVAL_REASONS": "protected_paths",
            "POLICY_PROTECTED_PATHS_CHANGED": ALL_PROTECTED_PATHS,
            "EVENT_BASE_SHA": base,
            "EVENT_PR_HEAD_SHA": head,
            "CURRENT_MERGE_SHA": merge,
            "CURRENT_RUN_ID": "12345",
            "CURRENT_RUN_ATTEMPT": "1",
            "GITHUB_OUTPUT": str(output),
            "GITHUB_STEP_SUMMARY": str(summary),
        }
    )
    return environment


def aggregate_cli_arguments(values: dict[str, str]) -> list[str]:
    arguments: list[str] = []
    for field in gate.AGGREGATE_FIELDS:
        arguments.extend(["--" + field.replace("_", "-"), values.get(field, "")])
    return arguments


class GoVersionGateTests(unittest.TestCase):
    def test_parse_go_mod_valid_comments_whitespace_and_crlf(self) -> None:
        cases = {
            "plain": go_mod("1.26.12"),
            "comments": (
                "// leading comment\nmodule example.com/policy\n\n"
                "// go 9.9.9\ngo 1.26.12 // trailing comment\n"
            ),
            "crlf": "module example.com/policy\r\n\r\ngo 1.26.12\r\n",
            "tabs_spaces": "module example.com/policy\n\t go   1.26.12   \n",
            "require_block": go_mod(
                "1.26.12",
                "\nrequire (\n\texample.com/a v1.0.0\n)\n",
            ),
            "edge_patch_versions": go_mod("1.9.0"),
        }
        with tempfile.TemporaryDirectory() as tmp:
            for name, text in cases.items():
                with self.subTest(name=name):
                    path = Path(tmp) / f"{name}-go.mod"
                    write(path, text)
                    before = path.read_bytes()
                    parsed = gate.parse_go_mod(path)
                    self.assertEqual(path.read_bytes(), before)
                    expected = "1.9.0" if name == "edge_patch_versions" else "1.26.12"
                    self.assertEqual(parsed.text, expected)

    def test_parse_go_mod_rejects_missing_duplicate_and_invalid_directives(self) -> None:
        invalid = {
            "missing_module": "go 1.26.12\n",
            "missing_go": "module example.com/policy\n",
            "duplicate_go": "module example.com/policy\n\ngo 1.26.12\ngo 1.27.0\n",
            "language_only": "module example.com/policy\n\ngo 1.26\n",
            "prerelease_rc": "module example.com/policy\n\ngo 1.27rc1\n",
            "prerelease_beta": "module example.com/policy\n\ngo 1.27beta1\n",
            "leading_zero_patch": "module example.com/policy\n\ngo 1.26.012\n",
            "leading_zero_minor": "module example.com/policy\n\ngo 01.26.12\n",
            "extra_component": "module example.com/policy\n\ngo 1.26.12.1\n",
            "v_prefix": "module example.com/policy\n\ngo v1.26.12\n",
            "malformed": "module example.com/policy\n\ngo nope\n",
            "block_comment": "module example.com/policy\n\n/*x*/\ngo 1.26.12\n",
            "quoted_version": 'module example.com/policy\n\ngo "1.26.12"\n',
            "toolchain_go": (
                "module example.com/policy\n\ngo 1.26.12\n\ntoolchain go1.28.0\n"
            ),
            "toolchain_default": (
                "module example.com/policy\n\ngo 1.26.12\n\ntoolchain default\n"
            ),
            "toolchain_duplicate": (
                "module example.com/policy\n\ngo 1.26.12\n\n"
                "toolchain go1.28.0\ntoolchain go1.29.0\n"
            ),
        }
        with tempfile.TemporaryDirectory() as tmp:
            for name, text in invalid.items():
                with self.subTest(name=name):
                    path = Path(tmp) / f"{name}-go.mod"
                    write(path, text)
                    before = path.read_bytes()
                    with self.assertRaises(gate.GateError):
                        gate.parse_go_mod(path)
                    self.assertEqual(path.read_bytes(), before)

    def test_go_version_numeric_comparison_is_not_lexicographical(self) -> None:
        ordered = [
            gate.GoVersion.parse("1.9.0"),
            gate.GoVersion.parse("1.10.0"),
            gate.GoVersion.parse("1.26.2"),
            gate.GoVersion.parse("1.26.10"),
            gate.GoVersion.parse("1.27.0"),
        ]
        self.assertEqual([version.key for version in ordered], sorted(version.key for version in ordered))
        self.assertLess(ordered[0].key, ordered[1].key)
        self.assertLess(ordered[2].key, ordered[3].key)
        self.assertLess(ordered[3].key, ordered[4].key)
        for bad in ("1.026.0", "01.26.0", "1.26.00", "0.26.12", "1.26", "1.27rc1", "v1.26.12", "1.26.12.0"):
            with self.subTest(bad=bad):
                with self.assertRaises(gate.GateError):
                    gate.GoVersion.parse(bad)

    def test_parser_controls_environment_and_rejects_extreme_version_without_download(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "go.mod"
            write(path, go_mod("1.99.0"))
            before = path.read_bytes()
            parsed = gate.parse_go_mod(path)
            self.assertEqual(parsed.text, "1.99.0")
            self.assertEqual(path.read_bytes(), before)

            captured: dict[str, object] = {}
            real_run = subprocess.run

            def spy(command, *args, **kwargs):
                captured["env"] = dict(kwargs.get("env", {}))
                captured["command"] = command
                return real_run(command, *args, **kwargs)

            write(path, go_mod("1.26.12"))
            with mock.patch.object(gate.subprocess, "run", side_effect=spy):
                gate.parse_go_mod(path)
            parser_env = captured["env"]
            self.assertEqual(parser_env["GOTOOLCHAIN"], "local")
            self.assertEqual(parser_env["GOWORK"], "off")
            self.assertEqual(parser_env["GOPROXY"], "off")
            self.assertEqual(parser_env["GOENV"], "off")
            self.assertEqual(parser_env["GOFLAGS"], "")
            self.assertEqual(captured["command"][:4], ["go", "mod", "edit", "-json"])

    def test_parser_handles_subprocess_and_output_structure_failures(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "go.mod"
            write(path, go_mod("1.26.12"))
            before = path.read_bytes()

            def failed(*args, **kwargs):
                return SimpleNamespace(returncode=1, stdout="", stderr="parse error")

            with mock.patch.object(gate.subprocess, "run", side_effect=failed):
                with self.assertRaises(gate.GateError):
                    gate.parse_go_mod(path)

            def oserror(*args, **kwargs):
                raise OSError("go missing")

            with mock.patch.object(gate.subprocess, "run", side_effect=oserror):
                with self.assertRaises(gate.GateError):
                    gate.parse_go_mod(path)

            bad_outputs = [
                "{not json",
                "[]",
                json.dumps({"Go": "1.26.12"}),
                json.dumps({"Module": {"Path": ""}, "Go": "1.26.12"}),
                json.dumps({"Module": {"Path": "x"}}),
                json.dumps({"Module": {"Path": "x"}, "Go": 123}),
                json.dumps({"Module": {"Path": "x"}, "Go": "1.26.12", "Toolchain": "default"}),
            ]
            for output in bad_outputs:
                with self.subTest(output=output):
                    def bad_json(*args, **kwargs):
                        return SimpleNamespace(returncode=0, stdout=output, stderr="")

                    with mock.patch.object(gate.subprocess, "run", side_effect=bad_json):
                        with self.assertRaises(gate.GateError):
                            gate.parse_go_mod(path)
                    self.assertEqual(path.read_bytes(), before)

            def modifies_input(command, *args, **kwargs):
                Path(command[-1]).write_text(go_mod("1.27.0"), encoding="utf-8")
                return SimpleNamespace(
                    returncode=0,
                    stdout=json.dumps({"Module": {"Path": "example.com/policy"}, "Go": "1.26.12"}),
                    stderr="",
                )

            with mock.patch.object(gate.subprocess, "run", side_effect=modifies_input):
                with self.assertRaises(gate.GateError):
                    gate.parse_go_mod(path)

    def test_verify_actual_toolchain_mocked(self) -> None:
        def fake_env(payload: dict):
            def run(*args, **kwargs):
                return SimpleNamespace(returncode=0, stdout=json.dumps(payload), stderr="")

            return run

        captured: dict[str, object] = {}

        def capturing_run(command, **kwargs):
            captured["command"] = command
            captured["env"] = dict(kwargs.get("env", {}))
            return SimpleNamespace(
                returncode=0,
                stdout=json.dumps({"GOTOOLCHAIN": "local", "GOVERSION": "go1.27.5"}),
                stderr="",
            )

        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "local"}, clear=False):
            with mock.patch.object(gate.subprocess, "run", side_effect=capturing_run):
                self.assertEqual(gate.verify_actual_toolchain("1.27.5"), "go1.27.5")
            self.assertEqual(
                captured["command"], ["go", "env", "-json", "GOTOOLCHAIN", "GOVERSION"]
            )
            self.assertEqual(captured["env"]["GOTOOLCHAIN"], "local")

            with mock.patch.object(
                gate.subprocess,
                "run",
                side_effect=fake_env({"GOTOOLCHAIN": "local", "GOVERSION": "go1.27.5"}),
            ):
                with self.assertRaises(gate.GateError):
                    gate.verify_actual_toolchain("1.26.12")
                with self.assertRaises(gate.GateError):
                    gate.verify_actual_toolchain("1.26")
            with mock.patch.object(
                gate.subprocess,
                "run",
                side_effect=fake_env({"GOTOOLCHAIN": "auto", "GOVERSION": "go1.27.5"}),
            ):
                with self.assertRaises(gate.GateError):
                    gate.verify_actual_toolchain("1.27.5")
            with mock.patch.object(
                gate.subprocess,
                "run",
                side_effect=fake_env({"GOTOOLCHAIN": "local", "GOVERSION": "go1.26.0"}),
            ):
                with self.assertRaises(gate.GateError):
                    gate.verify_actual_toolchain("1.26.12")
            with self.assertRaises(gate.GateError):
                gate.verify_actual_toolchain("go1.27.5")

        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "auto"}, clear=False):
            with self.assertRaises(gate.GateError):
                gate.verify_actual_toolchain("1.26.12")

    def test_verify_actual_toolchain_subprocess_and_json_failures(self) -> None:
        def fake_result(returncode: int = 0, stdout: str = "", stderr: str = ""):
            def run(*args, **kwargs):
                return SimpleNamespace(
                    returncode=returncode, stdout=stdout, stderr=stderr
                )

            return run

        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "local"}, clear=False):
            def oserror(*args, **kwargs):
                raise OSError("go missing")

            with mock.patch.object(gate.subprocess, "run", side_effect=oserror):
                with self.assertRaisesRegex(gate.GateError, "cannot run go env"):
                    gate.verify_actual_toolchain("1.26.12")

            with mock.patch.object(
                gate.subprocess, "run", side_effect=fake_result(returncode=1, stderr="boom")
            ):
                with self.assertRaisesRegex(gate.GateError, "go env failed: boom"):
                    gate.verify_actual_toolchain("1.26.12")

            bad_outputs = [
                "{not json",
                "[]",
                json.dumps({}),
                json.dumps({"GOTOOLCHAIN": "auto", "GOVERSION": "go1.27.5"}),
                json.dumps({"GOTOOLCHAIN": "local"}),
                json.dumps({"GOTOOLCHAIN": "local", "GOVERSION": "go1.27"}),
                json.dumps({"GOTOOLCHAIN": "local", "GOVERSION": 123}),
            ]
            for output in bad_outputs:
                with self.subTest(output=output):
                    with mock.patch.object(
                        gate.subprocess,
                        "run",
                        side_effect=fake_result(returncode=0, stdout=output),
                    ):
                        with self.assertRaises(gate.GateError):
                            gate.verify_actual_toolchain("1.27.5")

    def test_verify_actual_toolchain_real_host_when_canonical(self) -> None:
        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "local"}, clear=False):
            actual = subprocess.run(
                ["go", "env", "GOVERSION"],
                capture_output=True,
                text=True,
                check=True,
            ).stdout.strip()
        if not re.fullmatch(
            r"go(?:[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", actual
        ):
            self.skipTest(
                f"host GOVERSION {actual!r} is not a canonical stable full patch version"
            )
        expected = actual.removeprefix("go")
        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "local"}, clear=False):
            self.assertEqual(gate.verify_actual_toolchain(expected), actual)

    def test_evaluate_policy_pr_unchanged_increase_decrease_and_dependency_change(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = run_git(root, "rev-parse", "HEAD")
            unchanged = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertFalse(unchanged.approval_required)
            self.assertEqual(unchanged.version_change, "unchanged")
            self.assertEqual(unchanged.effective_go_version, "1.26.12")
            self.assertEqual(unchanged.approval_reasons, ())

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = commit_change(root, "1.27.5")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertTrue(result.approval_required)
            self.assertEqual(result.version_change, "increase")
            self.assertEqual(result.approval_reasons, ("version_increase",))
            self.assertEqual(result.base_go_version, "1.26.12")
            self.assertEqual(result.proposed_go_version, "1.27.5")
            self.assertEqual(result.effective_go_version, "1.27.5")

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = commit_change(root, "1.26.0")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertTrue(result.approval_required)
            self.assertEqual(result.version_change, "decrease")
            self.assertEqual(result.approval_reasons, ("version_decrease",))
            self.assertEqual(result.proposed_go_version, "1.26.0")

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            write(
                root / "go.mod",
                go_mod("1.26.12", "\nrequire example.com/a v1.2.3\n"),
            )
            write(root / "extra.txt", "dependency metadata\n")
            head = commit_all(root, "routine dependency update")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertFalse(result.approval_required)
            self.assertEqual(result.approval_reasons, ())
            self.assertEqual(result.protected_paths_changed, ())

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp, go_mod("1.9.0"))
            head = commit_change(root, "1.10.0")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertEqual(result.version_change, "increase")
            self.assertEqual(result.approval_reasons, ("version_increase",))

    def _protected_repo(self, tmp: str) -> tuple[Path, str]:
        root, base = make_repo_with_base(tmp)
        for protected in gate.PROTECTED_PATHS:
            write(root / protected, "baseline\n")
        write(root / "scripts/helper.txt", "helper\n")
        base = commit_all(root, "add protected files")
        return root, base

    def test_protected_paths_add_modify_delete_rename(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            write(root / "scripts/go_version_gate.py", "new\n")
            head = commit_all(root, "add protected file")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertTrue(result.approval_required)
            self.assertIn("protected_paths", result.approval_reasons)
            self.assertEqual(
                result.protected_paths_changed, ("scripts/go_version_gate.py",)
            )

        scenarios = [
            ("add", None, "@@ add"),
            ("modify", ".github/workflows/ci.yml", "modified\n"),
            ("delete", "scripts/test_go_version_gate.py", None),
            ("rename_from_protected", "scripts/go_version_gate.py", "scripts/renamed_gate.py"),
            ("rename_to_protected", ".github/workflows/codeql.yml", "scripts/go_version_gate.py"),
        ]
        for name, path, outcome in scenarios:
            with self.subTest(name=name), tempfile.TemporaryDirectory() as tmp:
                root, base = self._protected_repo(tmp)
                if name == "add":
                    write(root / "scripts/go_version_gate.py", "new\n")
                elif name == "modify":
                    assert path is not None
                    write(root / path, str(outcome))
                elif name == "delete":
                    assert path is not None
                    (root / path).unlink()
                elif name == "rename_from_protected":
                    assert path is not None and isinstance(outcome, str)
                    (root / path).rename(root / outcome)
                elif name == "rename_to_protected":
                    assert path is not None and isinstance(outcome, str)
                    # Remove existing destination, then rename an unprotected file to it.
                    (root / outcome).unlink()
                    (root / path).rename(root / outcome)
                head = commit_all(root, name)
                result = gate.evaluate_policy(
                    root, "pull_request", base, head, head
                )
                self.assertTrue(result.approval_required, name)
                self.assertIn("protected_paths", result.approval_reasons)
                self.assertTrue(result.protected_paths_changed)

        with tempfile.TemporaryDirectory() as tmp:
            root, base = self._protected_repo(tmp)
            source = root / ".github/workflows/ci.yml"
            target = root / "scripts/moved-ci.yml"
            source.rename(target)
            head = commit_all(root, "rename protected away")
            changed = gate.git_changed_paths(root, base, head)
            self.assertIn(".github/workflows/ci.yml", changed)
            self.assertIn("scripts/moved-ci.yml", changed)

        with tempfile.TemporaryDirectory() as tmp:
            root, base = self._protected_repo(tmp)
            source = root / "scripts/helper.txt"
            target = root / ".github/workflows/codeql.yml"
            target.unlink()
            source.rename(target)
            head = commit_all(root, "rename into protected")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertTrue(result.approval_required)
            self.assertIn("protected_paths", result.approval_reasons)
            self.assertIn(".github/workflows/codeql.yml", result.protected_paths_changed)

    def test_protected_path_change_combines_with_version_reason(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, base = self._protected_repo(tmp)
            write(root / "go.mod", go_mod("1.27.5"))
            write(root / ".github/workflows/ci.yml", "changed\n")
            head = commit_all(root, "version and workflow")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            self.assertEqual(
                result.approval_reasons,
                ("protected_paths", "version_increase"),
            )
            self.assertEqual(
                result.protected_paths_changed,
                (".github/workflows/ci.yml",),
            )

    def test_evaluate_policy_fails_closed_for_missing_or_malformed_base_and_head(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp, go_mod("1.27rc1"))
            write(root / "go.mod", go_mod("1.26.12"))
            head = commit_all(root, "valid proposed over malformed base")
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(root, "pull_request", base, head, head)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            init_repo(root)
            write(root / "main.go", "package main\n")
            base = commit_all(root, "base without go.mod")
            write(root / "go.mod", go_mod("1.26.12"))
            head = commit_all(root, "add go.mod")
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(root, "pull_request", base, head, head)

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = base
            for bad_base in ("", "a" * 39, "not-a-sha", "f" * 40):
                with self.subTest(bad_base=bad_base):
                    with self.assertRaises(gate.GateError):
                        gate.evaluate_policy(root, "pull_request", bad_base, head, head)
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(root, "pull_request", base, "", head)
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(root, "pull_request", base, head, "f" * 40)

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = base
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(Path(tmp) / "missing", "pull_request", base, head, head)

    def test_evaluate_policy_non_pr_events_validate_current_go_mod(self) -> None:
        for event in ("push", "schedule", "workflow_dispatch", "workflow_call"):
            with self.subTest(event=event), tempfile.TemporaryDirectory() as tmp:
                root, _ = make_repo_with_base(tmp)
                head = run_git(root, "rev-parse", "HEAD")
                result = gate.evaluate_policy(root, event, merge_sha=head)
                self.assertFalse(result.approval_required)
                self.assertEqual(result.base_sha, head)
                self.assertEqual(result.pr_head_sha, head)
                self.assertEqual(result.merge_sha, head)
                self.assertEqual(result.base_go_version, "1.26.12")
                self.assertEqual(result.proposed_go_version, "1.26.12")
                self.assertEqual(result.effective_go_version, "1.26.12")
                self.assertEqual(result.version_change, "unchanged")
                self.assertEqual(result.approval_reasons, ())
                self.assertEqual(result.protected_paths_changed, ())

        with tempfile.TemporaryDirectory() as tmp:
            root, _ = make_repo_with_base(tmp, "module example.com/policy\n\ngo 1.27rc1\n")
            head = run_git(root, "rev-parse", "HEAD")
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(root, "push", merge_sha=head)
            with self.assertRaises(gate.GateError):
                gate.evaluate_policy(root, "push")

    def test_event_allowlist_is_shared_and_rejects_empty_unknown_and_target(self) -> None:
        self.assertEqual(
            gate.ALLOWED_EVENTS,
            frozenset(
                {"pull_request", "push", "schedule", "workflow_dispatch", "workflow_call"}
            ),
        )
        for event in sorted(gate.ALLOWED_EVENTS):
            with self.subTest(event=event):
                self.assertEqual(gate.validate_event_name(event), event)

        bad_events: list[object] = [
            "",
            "pull_request_target",
            "workflow_run",
            "Push",
            " push",
            "unknown",
            None,
            123,
        ]
        for bad_event in bad_events:
            with self.subTest(bad_event=bad_event):
                with self.assertRaises(gate.GateError):
                    gate.validate_event_name(bad_event)

        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = run_git(root, "rev-parse", "HEAD")
            for bad_event in bad_events:
                with self.subTest(evaluate_bad_event=bad_event):
                    with self.assertRaises(gate.GateError):
                        gate.evaluate_policy(root, bad_event, base, head, head)  # type: ignore[arg-type]

        for event in sorted(gate.ALLOWED_EVENTS - {"pull_request"}):
            with self.subTest(non_pr_event=event):
                values = unchanged_aggregate_values(
                    event_name=event,
                    event_base_sha="",
                    event_pr_head_sha="",
                    policy_base_sha="c" * 40,
                    policy_pr_head_sha="c" * 40,
                )
                self.assertEqual(gate.evaluate_aggregate(values), [])
        for bad_event in bad_events:
            with self.subTest(aggregate_bad_event=bad_event):
                values = aggregate_values()
                values["event_name"] = bad_event  # type: ignore[assignment]
                self.assertTrue(gate.evaluate_aggregate(values))

    def test_aggregate_rejects_malformed_reasons_paths_and_authorization_states(self) -> None:
        mismatches = [
            {"policy_approval_reasons": "bogus"},
            {"policy_approval_reasons": "protected_paths,protected_paths"},
            {"policy_approval_reasons": "version_increase,protected_paths"},
            {"policy_protected_paths_changed": ".github/workflows/release.yml"},
            {
                "policy_protected_paths_changed": (
                    "scripts/test_go_version_gate.py,scripts/go_version_gate.py"
                )
            },
            {"approval_reasons": "bogus"},
            {"approval_reasons": "protected_paths,protected_paths"},
            {"approval_protected_paths_changed": ".github/workflows/release.yml"},
            {"approval_run_id": "abc"},
            {"approval_run_attempt": "1x"},
            {"current_run_id": "abc"},
            {"current_run_attempt": "1x"},
            {"approval": "skipped", "policy_approval_required": "false"},
        ]
        for overrides in mismatches:
            with self.subTest(overrides=overrides):
                self.assertTrue(gate.evaluate_aggregate(aggregate_values(**overrides)))

        for job in (
            "quality",
            "test",
            "vulnerabilities",
            "snapshot",
            "policy",
            "minimum",
        ):
            for result in ("failure", "skipped", "cancelled", ""):
                with self.subTest(job=job, result=result):
                    self.assertTrue(
                        gate.evaluate_aggregate(aggregate_values(**{job: result}))
                    )

        for result in ("success", "failure", "cancelled", ""):
            with self.subTest(unchanged_approval=result):
                self.assertTrue(
                    gate.evaluate_aggregate(
                        unchanged_aggregate_values(approval=result)
                    )
                )

        non_pr = unchanged_aggregate_values(
            event_name="push",
            event_base_sha="",
            event_pr_head_sha="",
            policy_base_sha="c" * 40,
            policy_pr_head_sha="c" * 40,
        )
        self.assertTrue(
            gate.evaluate_aggregate(dict(non_pr, event_base_sha="a" * 40))
        )
        self.assertTrue(
            gate.evaluate_aggregate(dict(non_pr, event_pr_head_sha="b" * 40))
        )

    def test_write_github_output_formats_and_rejects_unsafe_values(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = commit_change(root, "1.27.5")
            result = gate.evaluate_policy(root, "pull_request", base, head, head)
            output = Path(tmp) / "github-output.txt"
            gate.write_github_output(output, result)
            lines = output.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(lines), len(gate.POLICY_OUTPUT_KEYS))
            parsed = dict(line.split("=", 1) for line in lines)
            self.assertEqual(parsed["base_go_version"], "1.26.12")
            self.assertEqual(parsed["proposed_go_version"], "1.27.5")
            self.assertEqual(parsed["effective_go_version"], "1.27.5")
            self.assertEqual(parsed["approval_required"], "true")
            self.assertEqual(parsed["approval_reasons"], "version_increase")
            self.assertEqual(parsed["base_sha"], base)
            self.assertEqual(parsed["pr_head_sha"], head)
            self.assertEqual(parsed["merge_sha"], head)

            unsafe = gate.PolicyResult(
                base_sha="a" * 40,
                pr_head_sha="b" * 40,
                merge_sha="c" * 40,
                base_go_version="1.26.12",
                proposed_go_version="1.27.5",
                effective_go_version="1.27.5",
                approval_required=True,
                approval_reasons=("version_increase",),
                protected_paths_changed=("bad\nvalue",),
                version_change="increase",
            )
            with self.assertRaises(gate.GateError):
                gate.write_github_output(output, unsafe)

    def test_aggregate_truth_table_and_bindings(self) -> None:
        self.assertEqual(gate.evaluate_aggregate(aggregate_values()), [])
        self.assertEqual(gate.evaluate_aggregate(unchanged_aggregate_values()), [])

        # Unexpected skip/success/failure combinations.
        for overrides in (
            {"approval": "skipped"},
            {"approval": "failure"},
            {"approval": "cancelled"},
            {"approval": ""},
            {"policy_approval_required": ""},
            {"policy_approval_required": "yes"},
            {"policy": "failure"},
            {"policy": "skipped"},
            {"policy": "cancelled"},
            {"minimum": "failure"},
            {"minimum": "skipped"},
            {"minimum": "cancelled"},
            {"quality": "failure"},
            {"test": "skipped"},
            {"vulnerabilities": "cancelled"},
            {"snapshot": "failure"},
        ):
            with self.subTest(overrides=overrides):
                self.assertTrue(gate.evaluate_aggregate(aggregate_values(**overrides)))

        # Unexpected approval output when approval not required.
        self.assertTrue(
            gate.evaluate_aggregate(unchanged_aggregate_values(approval="success"))
        )
        self.assertTrue(
            gate.evaluate_aggregate(
                unchanged_aggregate_values(approval_protected_paths_changed="scripts/go_version_gate.py")
            )
        )

        # Missing/malformed policy or approval outputs and mismatched bindings.
        mismatches = [
            {"policy_base_go_version": "1.26"},
            {"policy_proposed_go_version": "1.27rc1"},
            {"policy_effective_go_version": "1.26.12"},
            {"policy_approval_reasons": "version_decrease"},
            {"policy_approval_reasons": ""},
            {"policy_protected_paths_changed": "scripts/go_version_gate.py"},
            {"policy_base_sha": "d" * 40},
            {"policy_pr_head_sha": "d" * 40},
            {"policy_merge_sha": "d" * 40},
            {"event_base_sha": "d" * 40},
            {"event_pr_head_sha": ""},
            {"current_merge_sha": "d" * 40},
            {"approval_base_sha": "d" * 40},
            {"approval_pr_head_sha": "d" * 40},
            {"approval_merge_sha": "d" * 40},
            {"approval_proposed_go_version": "1.26.12"},
            {"approval_reasons": "version_decrease"},
            {"approval_protected_paths_changed": "scripts/go_version_gate.py"},
            {"approval_run_id": "99999"},
            {"approval_run_attempt": "2"},
            {"approval_run_id": ""},
            {"approval_run_attempt": ""},
            {"current_run_id": ""},
            {"current_run_attempt": ""},
        ]
        for overrides in mismatches:
            with self.subTest(mismatches=overrides):
                self.assertTrue(
                    gate.evaluate_aggregate(aggregate_values(**overrides)),
                    overrides,
                )

        # Protected paths with matching reason and binding are allowed.
        protected = aggregate_values(
            policy_approval_reasons="protected_paths,version_increase",
            policy_protected_paths_changed="scripts/go_version_gate.py",
            approval_reasons="protected_paths,version_increase",
            approval_protected_paths_changed="scripts/go_version_gate.py",
        )
        self.assertEqual(gate.evaluate_aggregate(protected), [])

        # Non-PR behavior requires no approval and current commit-only SHA values.
        non_pr = unchanged_aggregate_values(
            event_name="push",
            event_base_sha="",
            event_pr_head_sha="",
            policy_base_sha="c" * 40,
            policy_pr_head_sha="c" * 40,
        )
        self.assertEqual(gate.evaluate_aggregate(non_pr), [])
        self.assertTrue(
            gate.evaluate_aggregate(
                dict(non_pr, policy_base_sha="d" * 40)
            )
        )
        self.assertTrue(
            gate.evaluate_aggregate(
                dict(non_pr, policy_approval_reasons="protected_paths")
            )
        )
        self.assertTrue(
            gate.evaluate_aggregate(
                dict(non_pr, policy_approval_required="true")
            )
        )

    def test_cli_evaluate_and_aggregate(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root, base = make_repo_with_base(tmp)
            head = commit_change(root, "1.27.5")
            output = Path(tmp) / "github-output.txt"
            stdout, stderr = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                code = gate.main(
                    [
                        "evaluate",
                        "--repo-root",
                        str(root),
                        "--event-name",
                        "pull_request",
                        "--base-sha",
                        base,
                        "--pr-head-sha",
                        head,
                        "--merge-sha",
                        head,
                        "--github-output",
                        str(output),
                    ]
                )
            self.assertEqual(code, 0, stderr.getvalue())
            self.assertIn("approval_required=true", stdout.getvalue())
            self.assertIn("reasons=version_increase", stdout.getvalue())
            output_text = output.read_text(encoding="utf-8")
            self.assertIn("approval_required=true", output_text)
            self.assertIn("approval_reasons=version_increase", output_text)

            bad = io.StringIO()
            with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(bad):
                code = gate.main(
                    [
                        "evaluate",
                        "--repo-root",
                        str(root),
                        "--event-name",
                        "pull_request",
                        "--base-sha",
                        "bad",
                        "--pr-head-sha",
                        head,
                        "--merge-sha",
                        head,
                    ]
                )
            self.assertEqual(code, 2)
            self.assertIn("go version gate:", bad.getvalue())

        args = ["aggregate"]
        for key, val in aggregate_values().items():
            args.extend(["--" + key.replace("_", "-"), val])
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(gate.main(args), 0)
        bad_args = list(args)
        bad_args[bad_args.index("--approval-run-attempt") + 1] = "2"
        err = io.StringIO()
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(err):
            self.assertEqual(gate.main(bad_args), 1)
        self.assertIn("approval run attempt", err.getvalue())


class WorkflowTrustedGateTests(unittest.TestCase):
    def test_ci_workflow_contract_and_allowlist_synchronization(self) -> None:
        text = CI_WORKFLOW.read_text(encoding="utf-8")
        helpers = extract_marked_blocks(
            "# BEGIN TRUSTED_GATE_HELPER", "# END TRUSTED_GATE_HELPER"
        )
        self.assertEqual(len(helpers), 3)
        for helper in helpers[1:]:
            self.assertEqual(helper, helpers[0])
        helper = helpers[0]
        self.assertIn("case \"$event_name\" in", helper)
        self.assertIn("push|schedule|workflow_dispatch|workflow_call", helper)
        self.assertNotIn("pull_request_target", helper)
        self.assertIn("python3 -I -B", helper)
        self.assertIn('git -C "$workspace" cat-file blob', helper)
        self.assertIn('git -C "$workspace" hash-object', helper)
        self.assertGreaterEqual(
            text.count('python3 -I -B "$TRUSTED_GATE_SCRIPT"'), 3
        )
        self.assertIn("chmod 700", helper)
        self.assertIn("chmod 600", helper)
        self.assertIn("trap cleanup_trusted_gate EXIT", text)
        self.assertNotIn("python3 scripts/go_version_gate.py", text)
        self.assertIn("# BEGIN POLICY_OUTPUT_VALIDATION_HELPER", text)
        self.assertIn("# END POLICY_OUTPUT_VALIDATION_HELPER", text)
        self.assertIn("# BEGIN BOOTSTRAP_AUTH_CHECK", text)
        self.assertIn("# END BOOTSTRAP_AUTH_CHECK", text)
        self.assertIn("# BEGIN APPROVAL_BINDING_STEP", text)
        self.assertIn("# END APPROVAL_BINDING_STEP", text)

        on_section = text.split("\non:\n", 1)[1].split("\npermissions:\n", 1)[0]
        triggers = set(re.findall(r"^  ([a-z_]+):\s*$", on_section, re.M))
        self.assertEqual(triggers, set(gate.ALLOWED_EVENTS))

        for expected_line in (
            "  GO_POLICY_BOOTSTRAP_REPOSITORY: loxley/aerolatch",
            "  GO_POLICY_BOOTSTRAP_PR_NUMBER: '27'",
            "  GO_POLICY_BOOTSTRAP_BASE_SHA: 911f0c727532f1518767dc4ee313cfac5cd0e042",
            "github.event_name == 'pull_request' && needs.go-policy.result == 'success'",
            "(github.repository == 'loxley/aerolatch' && github.event.pull_request.number == 27 && github.event.pull_request.base.sha == '911f0c727532f1518767dc4ee313cfac5cd0e042')",
        ):
            self.assertIn(expected_line, text)

        def job_section(name: str) -> str:
            match = re.search(
                rf"^  {re.escape(name)}:\s*\n(.*?)(?=^  [a-z0-9-]+:\s*\n|\Z)",
                text,
                re.M | re.S,
            )
            if not match:
                raise AssertionError(f"missing job section {name!r}")
            return match.group(1)

        for job in ("go-policy", "test-minimum", "passed"):
            self.assertIn("fetch-depth: 0", job_section(job), job)
        approval_job = job_section("go-policy-approval")
        self.assertIn("permissions: {}", approval_job)
        self.assertIn("name: go-policy-change", approval_job)
        self.assertIn("deployment: false", approval_job)
        self.assertNotIn("actions/checkout", approval_job)

    def test_trusted_script_extraction_verifies_blob_permissions_and_cleanup(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = make_fixture_repo(tmp)
            base_content = "#!/usr/bin/env python3\nprint('trusted base')\n"
            write(root / "scripts/go_version_gate.py", base_content)
            base = commit_all(root, "base")
            proposed_content = "#!/usr/bin/env python3\nprint('proposed')\n"
            write(root / "scripts/go_version_gate.py", proposed_content)
            head = commit_all(root, "proposed")
            runner_temp = make_empty_runner_temp(tmp)
            expected_hash = run_git(
                root, "rev-parse", f"{base}:scripts/go_version_gate.py"
            )

            result = run_extraction_helper(
                root,
                runner_temp,
                event_name="pull_request",
                repository=BOOTSTRAP_REPOSITORY,
                pr_number="28",
                base_sha=base,
                pr_head_sha=head,
                merge_sha=head,
                body=INSPECT_EXTRACTED_GATE,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn("BOOTSTRAP", result.stderr)
            values = parse_stdout_values(result.stdout)
            self.assertEqual(values["bootstrap"], "false")
            self.assertEqual(values["script_hash"], expected_hash)
            self.assertEqual(values["temp_mode"], "700")
            self.assertEqual(values["script_mode"], "600")
            temp_path = Path(values["temp"])
            script_path = Path(values["script"])
            self.assertTrue(str(temp_path).startswith(str(runner_temp) + os.sep))
            self.assertTrue(temp_path.name.startswith("go-policy-gate."))
            self.assertEqual(script_path.parent, temp_path)
            self.assertFalse(temp_path.exists())
            self.assertFalse(script_path.exists())
            self.assertEqual(
                (root / "scripts/go_version_gate.py").read_text(encoding="utf-8"),
                proposed_content,
            )
            self.assertEqual(list(runner_temp.iterdir()), [])

            for event in ("push", "schedule", "workflow_dispatch", "workflow_call"):
                with self.subTest(event=event):
                    result = run_extraction_helper(
                        root,
                        runner_temp,
                        event_name=event,
                        repository=BOOTSTRAP_REPOSITORY,
                        pr_number="",
                        base_sha="",
                        pr_head_sha="",
                        merge_sha=head,
                        body=INSPECT_EXTRACTED_GATE,
                    )
                    self.assertEqual(result.returncode, 0, result.stderr)
                    values = parse_stdout_values(result.stdout)
                    self.assertEqual(values["bootstrap"], "false")
                    self.assertEqual(
                        Path(values["script"]).resolve(),
                        (root / "scripts/go_version_gate.py").resolve(),
                    )
                    self.assertEqual(values["temp_mode"], "700")
                    self.assertFalse(Path(values["temp"]).exists())
                    self.assertEqual(list(runner_temp.iterdir()), [])

            result = run_extraction_helper(
                root,
                runner_temp,
                event_name="pull_request_target",
                repository=BOOTSTRAP_REPOSITORY,
                pr_number="28",
                base_sha=base,
                pr_head_sha=head,
                merge_sha=head,
                body=INSPECT_EXTRACTED_GATE,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("unsupported event name: pull_request_target", result.stderr)
            self.assertNotIn("bootstrap=true", result.stdout)
            self.assertEqual(list(runner_temp.iterdir()), [])

    def test_trusted_script_extraction_rejects_invalid_modes_and_contents(self) -> None:
        for kind, expected_message in (
            ("symlink", "trusted gate script must be a regular 100644 blob"),
            ("executable", "trusted gate script must be a regular 100644 blob"),
            ("gitlink", "trusted gate script must be a regular 100644 blob"),
            ("empty", "trusted gate script is empty"),
            ("malformed", "trusted gate script is malformed"),
        ):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory() as tmp:
                root = make_fixture_repo(tmp)
                if kind == "symlink":
                    (root / "scripts").mkdir()
                    write(root / "scripts/target.py", "print('target')\n")
                    (root / "scripts/go_version_gate.py").symlink_to("target.py")
                    base = commit_all(root, "base symlink")
                    tree_entry = run_git(
                        root, "ls-tree", base, "--", "scripts/go_version_gate.py"
                    )
                    self.assertTrue(tree_entry.startswith("120000 "))
                elif kind == "executable":
                    write(root / "scripts/go_version_gate.py", "print('exec')\n")
                    (root / "scripts/go_version_gate.py").chmod(0o755)
                    base = commit_all(root, "base executable")
                    tree_entry = run_git(
                        root, "ls-tree", base, "--", "scripts/go_version_gate.py"
                    )
                    self.assertTrue(tree_entry.startswith("100755 "))
                elif kind == "gitlink":
                    initial = commit_all(root, "initial")
                    run_git(
                        root,
                        "update-index",
                        "--add",
                        "--cacheinfo",
                        "160000",
                        initial,
                        "scripts/go_version_gate.py",
                    )
                    run_git(root, "commit", "-qm", "base gitlink")
                    base = run_git(root, "rev-parse", "HEAD")
                    tree_entry = run_git(
                        root, "ls-tree", base, "--", "scripts/go_version_gate.py"
                    )
                    self.assertTrue(tree_entry.startswith("160000 "))
                elif kind == "empty":
                    write(root / "scripts/go_version_gate.py", "")
                    base = commit_all(root, "base empty")
                else:
                    write(root / "scripts/go_version_gate.py", "def broken(:\n")
                    base = commit_all(root, "base malformed")
                write(root / "change.txt", "change\n")
                run_git(root, "add", "change.txt")
                run_git(root, "commit", "-qm", "head")
                head = run_git(root, "rev-parse", "HEAD")
                runner_temp = make_empty_runner_temp(tmp)
                result = run_extraction_helper(
                    root,
                    runner_temp,
                    event_name="pull_request",
                    repository=BOOTSTRAP_REPOSITORY,
                    pr_number=BOOTSTRAP_PR_NUMBER,
                    base_sha=base,
                    pr_head_sha=head,
                    merge_sha=head,
                    body=INSPECT_EXTRACTED_GATE,
                    env_overrides=bootstrap_constants_for(base),
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(expected_message, result.stderr)
                self.assertNotIn("BOOTSTRAP EXCEPTION", result.stderr)
                self.assertNotIn("bootstrap=true", result.stdout)
                self.assertEqual(list(runner_temp.iterdir()), [])

    def test_trusted_script_extraction_fails_closed_on_git_errors(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = make_fixture_repo(tmp)
            write(root / "scripts/go_version_gate.py", "print('trusted')\n")
            base = commit_all(root, "base")
            write(root / "change.txt", "change\n")
            head = commit_all(root, "head")
            runner_temp = make_empty_runner_temp(tmp)
            _, wrapper_env = write_git_wrapper(tmp)
            bootstrap_env = bootstrap_constants_for(base)
            cases = [
                (
                    "ls-tree failure",
                    {"FAKE_GIT_MATCH": "ls-tree", "FAKE_GIT_EXIT": "1"},
                    "failed to inspect trusted base gate script tree entry",
                ),
                (
                    "cat-file extraction failure",
                    {"FAKE_GIT_MATCH": "cat-file blob", "FAKE_GIT_EXIT": "1"},
                    "cannot extract trusted gate script",
                ),
                (
                    "hash-object failure",
                    {"FAKE_GIT_MATCH": "hash-object", "FAKE_GIT_EXIT": "1"},
                    "cannot hash trusted gate script",
                ),
                (
                    "integrity mismatch",
                    {
                        "FAKE_GIT_MATCH": "hash-object",
                        "FAKE_GIT_EXIT": "0",
                        "FAKE_GIT_OUTPUT": "0" * 40,
                    },
                    "trusted gate script integrity mismatch",
                ),
            ]
            for name, fake_env, expected_message in cases:
                with self.subTest(case=name):
                    overrides = {
                        **wrapper_env,
                        **bootstrap_env,
                        **fake_env,
                    }
                    result = run_extraction_helper(
                        root,
                        runner_temp,
                        event_name="pull_request",
                        repository=BOOTSTRAP_REPOSITORY,
                        pr_number=BOOTSTRAP_PR_NUMBER,
                        base_sha=base,
                        pr_head_sha=head,
                        merge_sha=head,
                        body=INSPECT_EXTRACTED_GATE,
                        env_overrides=overrides,
                    )
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(expected_message, result.stderr)
                    self.assertNotIn("BOOTSTRAP EXCEPTION", result.stderr)
                    self.assertEqual(list(runner_temp.iterdir()), [])

            context_cases = [
                (
                    "invalid merge SHA",
                    {
                        "base_sha": base,
                        "pr_head_sha": head,
                        "merge_sha": "bad",
                        "env": bootstrap_env,
                    },
                    "tested merge SHA is invalid",
                ),
                (
                    "HEAD mismatch",
                    {
                        "base_sha": base,
                        "pr_head_sha": head,
                        "merge_sha": "e" * 40,
                        "env": bootstrap_env,
                    },
                    "does not equal tested merge SHA",
                ),
                (
                    "invalid base SHA",
                    {
                        "base_sha": "bad",
                        "pr_head_sha": head,
                        "merge_sha": head,
                        "env": bootstrap_env,
                    },
                    "trusted base SHA is invalid",
                ),
                (
                    "invalid PR head SHA",
                    {
                        "base_sha": base,
                        "pr_head_sha": "bad",
                        "merge_sha": head,
                        "env": bootstrap_env,
                    },
                    "PR head SHA is invalid",
                ),
                (
                    "unavailable base commit",
                    {
                        "base_sha": "f" * 40,
                        "pr_head_sha": head,
                        "merge_sha": head,
                        "env": bootstrap_constants_for("f" * 40),
                    },
                    "trusted base commit is unavailable",
                ),
            ]
            for name, case, expected_message in context_cases:
                with self.subTest(case=name):
                    result = run_extraction_helper(
                        root,
                        runner_temp,
                        event_name="pull_request",
                        repository=BOOTSTRAP_REPOSITORY,
                        pr_number=BOOTSTRAP_PR_NUMBER,
                        base_sha=case["base_sha"],
                        pr_head_sha=case["pr_head_sha"],
                        merge_sha=case["merge_sha"],
                        body=INSPECT_EXTRACTED_GATE,
                        env_overrides=case["env"],
                    )
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(expected_message, result.stderr)
                    self.assertNotIn("BOOTSTRAP EXCEPTION", result.stderr)
                    self.assertEqual(list(runner_temp.iterdir()), [])

    def test_bootstrap_exception_requires_exact_context_and_valid_proposed_script(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = make_fixture_repo(tmp)
            base = commit_all(root, "base without gate script")
            proposed_content = "#!/usr/bin/env python3\nprint('proposed')\n"
            write(root / "scripts/go_version_gate.py", proposed_content)
            head = commit_all(root, "propose gate script")
            runner_temp = make_empty_runner_temp(tmp)
            bootstrap_env = bootstrap_constants_for(base)
            expected_hash = run_git(
                root, "rev-parse", f"{head}:scripts/go_version_gate.py"
            )

            result = run_extraction_helper(
                root,
                runner_temp,
                event_name="pull_request",
                repository=BOOTSTRAP_REPOSITORY,
                pr_number=BOOTSTRAP_PR_NUMBER,
                base_sha=base,
                pr_head_sha=head,
                merge_sha=head,
                body=INSPECT_EXTRACTED_GATE,
                env_overrides=bootstrap_env,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn(
                "BOOTSTRAP EXCEPTION: executing proposed gate script for "
                f"loxley/aerolatch PR #27 at approved bootstrap base {base}",
                result.stderr,
            )
            values = parse_stdout_values(result.stdout)
            self.assertEqual(values["bootstrap"], "true")
            self.assertEqual(values["script_hash"], expected_hash)
            self.assertEqual(values["temp_mode"], "700")
            self.assertEqual(values["script_mode"], "600")
            temp_path = Path(values["temp"])
            script_path = Path(values["script"])
            self.assertTrue(str(temp_path).startswith(str(runner_temp) + os.sep))
            self.assertEqual(script_path.parent, temp_path)
            self.assertNotEqual(
                script_path.resolve(),
                (root / "scripts/go_version_gate.py").resolve(),
            )
            self.assertFalse(temp_path.exists())
            self.assertEqual(
                (root / "scripts/go_version_gate.py").read_text(encoding="utf-8"),
                proposed_content,
            )
            self.assertEqual(list(runner_temp.iterdir()), [])

            mismatch_cases = [
                ("repository", {"repository": "other/repo"}),
                ("pr", {"pr_number": "28"}),
                (
                    "bootstrap base env",
                    {
                        "env": {
                            **bootstrap_env,
                            "GO_POLICY_BOOTSTRAP_BASE_SHA": "d" * 40,
                        }
                    },
                ),
                (
                    "bootstrap repository env",
                    {
                        "env": {
                            **bootstrap_env,
                            "GO_POLICY_BOOTSTRAP_REPOSITORY": "other/repo",
                        }
                    },
                ),
                (
                    "missing bootstrap env",
                    {"env": {}},
                ),
            ]
            for name, override in mismatch_cases:
                with self.subTest(case=name):
                    result = run_extraction_helper(
                        root,
                        runner_temp,
                        event_name="pull_request",
                        repository=override.get("repository", BOOTSTRAP_REPOSITORY),
                        pr_number=override.get("pr_number", BOOTSTRAP_PR_NUMBER),
                        base_sha=base,
                        pr_head_sha=head,
                        merge_sha=head,
                        body=INSPECT_EXTRACTED_GATE,
                        env_overrides=override.get("env", bootstrap_env),
                    )
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("trusted base gate script is missing", result.stderr)
                    self.assertNotIn("BOOTSTRAP EXCEPTION", result.stderr)
                    self.assertNotIn("bootstrap=true", result.stdout)
                    self.assertEqual(list(runner_temp.iterdir()), [])

            _, wrapper_env = write_git_wrapper(tmp)
            result = run_extraction_helper(
                root,
                runner_temp,
                event_name="pull_request",
                repository=BOOTSTRAP_REPOSITORY,
                pr_number=BOOTSTRAP_PR_NUMBER,
                base_sha=base,
                pr_head_sha=head,
                merge_sha=head,
                body=INSPECT_EXTRACTED_GATE,
                env_overrides={
                    **wrapper_env,
                    **bootstrap_env,
                    "FAKE_GIT_MATCH": "ls-tree",
                    "FAKE_GIT_EXIT": "1",
                },
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(
                "failed to inspect trusted base gate script tree entry",
                result.stderr,
            )
            self.assertNotIn("trusted base gate script is missing", result.stderr)
            self.assertNotIn("BOOTSTRAP EXCEPTION", result.stderr)
            self.assertEqual(list(runner_temp.iterdir()), [])

        invalid_proposed = (
            (
                "missing",
                "bootstrap gate script is missing or not a regular file",
            ),
            (
                "symlink",
                "bootstrap gate script is missing or not a regular file",
            ),
            ("empty", "bootstrap gate script is empty"),
            ("malformed", "bootstrap gate script is malformed"),
        )
        for kind, expected_message in invalid_proposed:
            with self.subTest(proposed=kind), tempfile.TemporaryDirectory() as tmp:
                root = make_fixture_repo(tmp)
                base = commit_all(root, "base without gate script")
                if kind == "missing":
                    write(root / "change.txt", "change\n")
                    run_git(root, "add", "change.txt")
                    run_git(root, "commit", "-qm", "head without script")
                elif kind == "symlink":
                    (root / "scripts").mkdir()
                    write(root / "scripts/target.py", "print('target')\n")
                    (root / "scripts/go_version_gate.py").symlink_to("target.py")
                    commit_all(root, "head symlink")
                elif kind == "empty":
                    write(root / "scripts/go_version_gate.py", "")
                    commit_all(root, "head empty")
                else:
                    write(root / "scripts/go_version_gate.py", "def broken(:\n")
                    commit_all(root, "head malformed")
                head = run_git(root, "rev-parse", "HEAD")
                runner_temp = make_empty_runner_temp(tmp)
                result = run_extraction_helper(
                    root,
                    runner_temp,
                    event_name="pull_request",
                    repository=BOOTSTRAP_REPOSITORY,
                    pr_number=BOOTSTRAP_PR_NUMBER,
                    base_sha=base,
                    pr_head_sha=head,
                    merge_sha=head,
                    body=INSPECT_EXTRACTED_GATE,
                    env_overrides=bootstrap_constants_for(base),
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(expected_message, result.stderr)
                self.assertNotIn("BOOTSTRAP EXCEPTION", result.stderr)
                self.assertNotIn("bootstrap=true", result.stdout)
                self.assertEqual(list(runner_temp.iterdir()), [])

    def test_trusted_base_script_preserves_protected_path_and_aggregate_authority(self) -> None:
        malicious_script = (
            "#!/usr/bin/env python3\n"
            "print('approval_required=false reasons=none protected_paths=none')\n"
            "raise SystemExit(0)\n"
        )
        with tempfile.TemporaryDirectory() as tmp:
            root = make_fixture_repo(tmp)
            write(root / "json.py", "raise RuntimeError('workspace module loaded')\n")
            write(root / "scripts/go_version_gate.py", GATE_SCRIPT.read_text(encoding="utf-8"))
            base = commit_all(root, "trusted base gate script")
            write(root / "scripts/go_version_gate.py", malicious_script)
            head = commit_all(root, "proposed gate script suppresses protected paths")
            runner_temp = make_empty_runner_temp(tmp)
            work_dir = Path(tmp) / "work-output"
            work_dir.mkdir()
            expected_hash = run_git(
                root, "rev-parse", f"{base}:scripts/go_version_gate.py"
            )
            evaluate_output = shlex.quote(str(work_dir / "evaluate-output.txt"))
            trusted_aggregate_output = shlex.quote(
                str(work_dir / "trusted-aggregate.txt")
            )
            proposed_aggregate_output = shlex.quote(
                str(work_dir / "proposed-aggregate.txt")
            )

            evaluate_body = "\n".join(
                [
                    INSPECT_EXTRACTED_GATE,
                    f"python3 -I -B \"$TRUSTED_GATE_SCRIPT\" evaluate \\",
                    f"  --repo-root \"$PWD\" --event-name pull_request \\",
                    f"  --base-sha {shlex.quote(base)} --pr-head-sha {shlex.quote(head)} \\",
                    f"  --merge-sha {shlex.quote(head)} \\",
                    f"  --github-output {evaluate_output}",
                    f"cat {evaluate_output}",
                ]
            )
            result = run_extraction_helper(
                root,
                runner_temp,
                event_name="pull_request",
                repository=BOOTSTRAP_REPOSITORY,
                pr_number="28",
                base_sha=base,
                pr_head_sha=head,
                merge_sha=head,
                body=evaluate_body,
                env_overrides={"PYTHONPATH": str(root)},
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            values = parse_stdout_values(result.stdout)
            self.assertEqual(values["bootstrap"], "false")
            self.assertEqual(values["script_hash"], expected_hash)
            self.assertNotEqual(
                Path(values["script"]).resolve(),
                (root / "scripts/go_version_gate.py").resolve(),
            )
            self.assertEqual(values["approval_required"], "true")
            self.assertEqual(values["approval_reasons"], "protected_paths")
            self.assertEqual(
                values["protected_paths_changed"],
                "scripts/go_version_gate.py",
            )
            self.assertEqual(values["base_sha"], base)
            self.assertEqual(values["pr_head_sha"], head)
            self.assertEqual(values["merge_sha"], head)
            self.assertEqual(
                (root / "scripts/go_version_gate.py").read_text(encoding="utf-8"),
                malicious_script,
            )
            self.assertEqual(list(runner_temp.iterdir()), [])

            aggregate_values_for_workflow = aggregate_values(
                approval="skipped",
                policy_approval_required="true",
                current_merge_sha=head,
                event_base_sha=base,
                event_pr_head_sha=head,
                policy_base_sha=base,
                policy_pr_head_sha=head,
                policy_merge_sha=head,
                policy_base_go_version="1.26.12",
                policy_proposed_go_version="1.26.12",
                policy_effective_go_version="1.26.12",
                policy_approval_reasons="protected_paths",
                policy_protected_paths_changed="scripts/go_version_gate.py",
                approval_base_sha="",
                approval_pr_head_sha="",
                approval_merge_sha="",
                approval_proposed_go_version="",
                approval_reasons="",
                approval_protected_paths_changed="",
                approval_run_id="",
                approval_run_attempt="",
            )
            aggregate_args = shlex.join(
                aggregate_cli_arguments(aggregate_values_for_workflow)
            )
            aggregate_body = "\n".join(
                [
                    "printf 'script=%s\\n' \"$TRUSTED_GATE_SCRIPT\"",
                    "set +e",
                    f"python3 -I -B \"$TRUSTED_GATE_SCRIPT\" aggregate {aggregate_args} "
                    f">{trusted_aggregate_output} 2>&1",
                    "trusted_status=$?",
                    f"python3 -I -B \"$PWD/scripts/go_version_gate.py\" aggregate {aggregate_args} "
                    f">{proposed_aggregate_output} 2>&1",
                    "proposed_status=$?",
                    "set -e",
                    "printf 'trusted_status=%s\\n' \"$trusted_status\"",
                    "printf 'proposed_status=%s\\n' \"$proposed_status\"",
                    f"cat {trusted_aggregate_output}",
                    f"cat {proposed_aggregate_output}",
                ]
            )
            result = run_extraction_helper(
                root,
                runner_temp,
                event_name="pull_request",
                repository=BOOTSTRAP_REPOSITORY,
                pr_number="28",
                base_sha=base,
                pr_head_sha=head,
                merge_sha=head,
                body=aggregate_body,
                env_overrides={"PYTHONPATH": str(root)},
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            values = parse_stdout_values(result.stdout)
            self.assertEqual(values["trusted_status"], "1")
            self.assertEqual(values["proposed_status"], "0")
            self.assertIn("authorization job result is 'skipped'", result.stdout)
            self.assertNotEqual(
                Path(values["script"]).resolve(),
                (root / "scripts/go_version_gate.py").resolve(),
            )
            self.assertEqual(list(runner_temp.iterdir()), [])

    def test_bootstrap_policy_output_validation_rejects_inconsistent_outputs(self) -> None:
        block = extract_marked_block(
            "# BEGIN POLICY_OUTPUT_VALIDATION_HELPER",
            "# END POLICY_OUTPUT_VALIDATION_HELPER",
        )
        script = "\n".join(
            [
                "set -euo pipefail",
                block,
                'validate_policy_output_file "$OUTPUT_FILE"',
                'validate_bootstrap_policy_outputs "$OUTPUT_FILE"',
            ]
        )
        base_values = {
            "base_sha": "a" * 40,
            "pr_head_sha": "b" * 40,
            "merge_sha": "c" * 40,
            "base_go_version": "1.26.12",
            "proposed_go_version": "1.26.12",
            "effective_go_version": "1.26.12",
            "approval_required": "true",
            "approval_reasons": "protected_paths",
            "protected_paths_changed": ALL_PROTECTED_PATHS,
        }

        def output_text(
            overrides: dict[str, str] | None = None,
            omit: tuple[str, ...] = (),
        ) -> str:
            values = dict(base_values)
            if overrides:
                values.update(overrides)
            return "".join(
                f"{key}={values[key]}\n"
                for key in gate.POLICY_OUTPUT_KEYS
                if key not in omit
            )

        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "policy-output.txt"
            environment = base_shell_environment()
            environment.update(
                {
                    "BASE_SHA": "a" * 40,
                    "PR_HEAD_SHA": "b" * 40,
                    "MERGE_SHA": "c" * 40,
                    "OUTPUT_FILE": str(output),
                }
            )
            write(output, output_text())
            result = run_shell_script(script, env=environment)
            self.assertEqual(result.returncode, 0, result.stderr)

            invalid_outputs = [
                (
                    "approval not required",
                    output_text({"approval_required": "false"}),
                    "must set approval_required=true",
                ),
                (
                    "empty reasons",
                    output_text({"approval_reasons": ""}),
                    "must report approval reasons and protected paths",
                ),
                (
                    "empty paths",
                    output_text({"protected_paths_changed": ""}),
                    "must report approval reasons and protected paths",
                ),
                (
                    "missing protected reason",
                    output_text({"approval_reasons": "version_increase"}),
                    "must include protected_paths reason",
                ),
                (
                    "unsorted reasons",
                    output_text({"approval_reasons": "version_increase,protected_paths"}),
                    "not canonical",
                ),
                (
                    "invalid reason",
                    output_text({"approval_reasons": "protected_paths,bogus"}),
                    "Invalid bootstrap approval reason",
                ),
                (
                    "missing gate path",
                    output_text({"protected_paths_changed": ".github/workflows/ci.yml"}),
                    "must include scripts/go_version_gate.py",
                ),
                (
                    "unsorted paths",
                    output_text(
                        {
                            "protected_paths_changed": (
                                "scripts/test_go_version_gate.py,scripts/go_version_gate.py"
                            )
                        }
                    ),
                    "not canonical",
                ),
                (
                    "invalid path",
                    output_text(
                        {"protected_paths_changed": ".github/workflows/release.yml"}
                    ),
                    "Invalid bootstrap protected path",
                ),
                (
                    "base SHA mismatch",
                    output_text({"base_sha": "d" * 40}),
                    "SHAs do not match",
                ),
                (
                    "head SHA mismatch",
                    output_text({"pr_head_sha": "d" * 40}),
                    "SHAs do not match",
                ),
                (
                    "merge SHA mismatch",
                    output_text({"merge_sha": "d" * 40}),
                    "SHAs do not match",
                ),
                (
                    "noncanonical version",
                    output_text({"base_go_version": "1.26"}),
                    "version is not canonical",
                ),
                (
                    "inconsistent versions",
                    output_text({"proposed_go_version": "1.26.13"}),
                    "versions must be consistent",
                ),
                (
                    "inconsistent effective version",
                    output_text({"effective_go_version": "1.26.11"}),
                    "versions must be consistent",
                ),
                ("empty output", "", "produced no outputs"),
                ("malformed line", "not-a-line\n", "Malformed Go policy output"),
                (
                    "unexpected key",
                    output_text() + "extra=1\n",
                    "Unexpected Go policy output key",
                ),
                (
                    "duplicate key",
                    output_text() + f"base_sha={'a' * 40}\n",
                    "Duplicate Go policy output key",
                ),
                (
                    "missing key",
                    output_text(omit=("protected_paths_changed",)),
                    "Missing Go policy output",
                ),
            ]
            for name, content, expected_message in invalid_outputs:
                with self.subTest(case=name):
                    write(output, content)
                    result = run_shell_script(script, env=environment)
                    self.assertNotEqual(result.returncode, 0, name)
                    self.assertIn(expected_message, result.stderr, name)

    def test_bootstrap_authorization_assertion_requires_success_and_matching_binding(self) -> None:
        block = extract_marked_block(
            "# BEGIN BOOTSTRAP_AUTH_CHECK", "# END BOOTSTRAP_AUTH_CHECK"
        )
        script = "\n".join(
            ["set -euo pipefail", block, "assert_bootstrap_authorization"]
        )
        base, head, merge = "a" * 40, "b" * 40, "c" * 40
        valid_environment = bootstrap_auth_environment(base, head, merge)
        result = run_shell_script(script, env=valid_environment)
        self.assertEqual(result.returncode, 0, result.stderr)

        invalid_overrides: list[tuple[str, dict[str, str]]] = []
        for job in (
            "QUALITY",
            "TEST",
            "VULNERABILITIES",
            "SNAPSHOT",
            "POLICY",
            "MINIMUM",
            "APPROVAL",
        ):
            for state in ("failure", "skipped", "cancelled", ""):
                invalid_overrides.append((f"{job}={state}", {job: state}))
        invalid_overrides += [
            ("approval_required false", {"POLICY_APPROVAL_REQUIRED": "false"}),
            ("approval_required empty", {"POLICY_APPROVAL_REQUIRED": ""}),
            (
                "missing protected reason",
                {"POLICY_APPROVAL_REASONS": "version_increase"},
            ),
            (
                "invalid policy reason",
                {"POLICY_APPROVAL_REASONS": "protected_paths,bogus"},
            ),
            (
                "unsorted policy reasons",
                {"POLICY_APPROVAL_REASONS": "version_increase,protected_paths"},
            ),
            (
                "missing gate path",
                {"POLICY_PROTECTED_PATHS_CHANGED": ".github/workflows/ci.yml"},
            ),
            (
                "invalid policy path",
                {"POLICY_PROTECTED_PATHS_CHANGED": ".github/workflows/release.yml"},
            ),
            (
                "unsorted policy paths",
                {
                    "POLICY_PROTECTED_PATHS_CHANGED": (
                        "scripts/test_go_version_gate.py,scripts/go_version_gate.py"
                    )
                },
            ),
            ("base version noncanonical", {"POLICY_BASE_GO_VERSION": "1.26"}),
            ("proposed version noncanonical", {"POLICY_PROPOSED_GO_VERSION": "1.27rc1"}),
            ("effective version noncanonical", {"POLICY_EFFECTIVE_GO_VERSION": "1.26"}),
            ("inconsistent base version", {"POLICY_BASE_GO_VERSION": "1.26.11"}),
            ("inconsistent proposed version", {"POLICY_PROPOSED_GO_VERSION": "1.26.13"}),
            ("inconsistent effective version", {"POLICY_EFFECTIVE_GO_VERSION": "1.26.11"}),
            ("policy base mismatch", {"POLICY_BASE_SHA": "d" * 40}),
            ("policy head mismatch", {"POLICY_PR_HEAD_SHA": "d" * 40}),
            ("policy merge mismatch", {"POLICY_MERGE_SHA": "d" * 40}),
            (
                "event base mismatch",
                {
                    "EVENT_BASE_SHA": "d" * 40,
                    "GO_POLICY_BOOTSTRAP_BASE_SHA": "d" * 40,
                },
            ),
            ("event head mismatch", {"EVENT_PR_HEAD_SHA": "d" * 40}),
            ("current merge mismatch", {"CURRENT_MERGE_SHA": "d" * 40}),
            ("approval base mismatch", {"APPROVAL_BASE_SHA": "d" * 40}),
            ("approval head mismatch", {"APPROVAL_PR_HEAD_SHA": "d" * 40}),
            ("approval merge mismatch", {"APPROVAL_MERGE_SHA": "d" * 40}),
            (
                "approval version mismatch",
                {"APPROVAL_PROPOSED_GO_VERSION": "1.26.11"},
            ),
            (
                "approval reasons mismatch",
                {"APPROVAL_APPROVAL_REASONS": "protected_paths,version_increase"},
            ),
            (
                "approval paths mismatch",
                {
                    "APPROVAL_PROTECTED_PATHS_CHANGED": (
                        ".github/workflows/ci.yml,scripts/go_version_gate.py"
                    )
                },
            ),
            ("approval run id mismatch", {"APPROVAL_RUN_ID": "99999"}),
            ("approval run attempt mismatch", {"APPROVAL_RUN_ATTEMPT": "2"}),
            ("approval run id malformed", {"APPROVAL_RUN_ID": "abc"}),
            ("approval run attempt malformed", {"APPROVAL_RUN_ATTEMPT": "1x"}),
            ("approval run id empty", {"APPROVAL_RUN_ID": ""}),
            ("approval run attempt empty", {"APPROVAL_RUN_ATTEMPT": ""}),
        ]
        for name, overrides in invalid_overrides:
            with self.subTest(case=name):
                environment = dict(valid_environment)
                environment.update(overrides)
                result = run_shell_script(script, env=environment)
                self.assertNotEqual(result.returncode, 0, name)

        non_bootstrap = dict(valid_environment)
        non_bootstrap["REPOSITORY"] = "other/repo"
        result = run_shell_script(script, env=non_bootstrap)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_approval_binding_step_enforces_bootstrap_authorization_requirements(self) -> None:
        block = extract_marked_block(
            "# BEGIN APPROVAL_BINDING_STEP", "# END APPROVAL_BINDING_STEP"
        )
        base, head, merge = "a" * 40, "b" * 40, "c" * 40
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "github-output.txt"
            summary = Path(tmp) / "github-summary.txt"

            def run_binding(overrides: dict[str, str] | None = None):
                write(output, "")
                write(summary, "")
                environment = approval_binding_environment(
                    base, head, merge, output, summary
                )
                if overrides:
                    environment.update(overrides)
                return run_shell_script(block, env=environment)

            result = run_binding()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn(f"base_sha={base}", output.read_text(encoding="utf-8"))
            self.assertIn(f"merge_sha={merge}", output.read_text(encoding="utf-8"))
            self.assertIn("approval_reasons=protected_paths", output.read_text(encoding="utf-8"))
            self.assertIn(
                f"protected_paths_changed={ALL_PROTECTED_PATHS}",
                output.read_text(encoding="utf-8"),
            )
            self.assertIn(
                "## Go version policy authorization",
                summary.read_text(encoding="utf-8"),
            )

            invalid_overrides = [
                ("approval required false", {"APPROVAL_REQUIRED": "false"}),
                (
                    "missing protected reason",
                    {"POLICY_APPROVAL_REASONS": "version_increase"},
                ),
                (
                    "missing gate path",
                    {
                        "POLICY_APPROVAL_REASONS": "protected_paths",
                        "POLICY_PROTECTED_PATHS_CHANGED": ".github/workflows/ci.yml",
                    },
                ),
                (
                    "unsorted reasons",
                    {
                        "POLICY_APPROVAL_REASONS": "version_increase,protected_paths"
                    },
                ),
                (
                    "invalid path",
                    {
                        "POLICY_PROTECTED_PATHS_CHANGED": ".github/workflows/release.yml"
                    },
                ),
                ("base SHA mismatch", {"EVENT_BASE_SHA": "d" * 40}),
                ("head SHA mismatch", {"EVENT_PR_HEAD_SHA": "d" * 40}),
                ("merge SHA mismatch", {"CURRENT_MERGE_SHA": "d" * 40}),
                ("noncanonical version", {"POLICY_PROPOSED_GO_VERSION": "1.26"}),
                ("malformed run id", {"CURRENT_RUN_ID": "abc"}),
                ("malformed run attempt", {"CURRENT_RUN_ATTEMPT": "1x"}),
            ]
            for name, overrides in invalid_overrides:
                with self.subTest(case=name):
                    result = run_binding(overrides)
                    self.assertNotEqual(result.returncode, 0, name)

            result = run_binding({"REPOSITORY": "other/repo", "PR_NUMBER": "28"})
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn(f"base_sha={base}", output.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
