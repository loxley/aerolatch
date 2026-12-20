#!/usr/bin/env python3
"""Unit tests for scripts/go_version_gate.py (stdlib unittest only)."""

from __future__ import annotations

import contextlib
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import go_version_gate as gate  # noqa: E402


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

    def test_verify_actual_toolchain_mocked_and_real(self) -> None:
        def fake_env(payload: dict):
            def run(*args, **kwargs):
                return SimpleNamespace(returncode=0, stdout=json.dumps(payload), stderr="")

            return run

        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "local"}, clear=False):
            with mock.patch.object(
                gate.subprocess,
                "run",
                side_effect=fake_env({"GOTOOLCHAIN": "local", "GOVERSION": "go1.27.5"}),
            ):
                self.assertEqual(gate.verify_actual_toolchain("1.27.5"), "go1.27.5")
                with self.assertRaises(gate.GateError):
                    gate.verify_actual_toolchain("1.26.12")

            with mock.patch.object(
                gate.subprocess,
                "run",
                side_effect=fake_env({"GOTOOLCHAIN": "local", "GOVERSION": "go1.27.5"}),
            ):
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

        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "auto"}, clear=False):
            with self.assertRaises(gate.GateError):
                gate.verify_actual_toolchain("1.26.12")

        with mock.patch.dict(os.environ, {"GOTOOLCHAIN": "local"}, clear=False):
            actual = subprocess.run(
                ["go", "env", "GOVERSION"],
                capture_output=True,
                text=True,
                check=True,
            ).stdout.strip()
            expected = actual.removeprefix("go")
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
            changed = gate.git_changed_paths(root, base, "HEAD")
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


if __name__ == "__main__":
    unittest.main()
