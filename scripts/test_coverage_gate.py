#!/usr/bin/env python3
"""Unit tests for scripts/coverage_gate.py (stdlib unittest only)."""

from __future__ import annotations

import contextlib
from dataclasses import replace
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from decimal import Decimal
from fractions import Fraction
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import coverage_gate as gate  # noqa: E402


def write(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def write_binary(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)


PNG_BYTES = b"\x89PNG\r\n\x1a\n\xff\xfe\x00\x00\x00\rIHDR" + bytes(range(32))


def init_git_repo(root: Path) -> None:
    for args in (
        ["git", "init", "-q"],
        ["git", "config", "user.email", "qa@example.com"],
        ["git", "config", "user.name", "QA"],
    ):
        result = subprocess.run(args, cwd=root, capture_output=True, text=True, check=False)
        if result.returncode != 0:
            raise AssertionError(result.stderr)


def commit_git(root: Path, message: str) -> str:
    for args in (["git", "add", "-A"], ["git", "commit", "-qm", message]):
        result = subprocess.run(args, cwd=root, capture_output=True, text=True, check=False)
        if result.returncode != 0:
            raise AssertionError(result.stderr)
    result = subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=root, capture_output=True, text=True, check=True
    )
    return result.stdout.strip()


def weighted_profile(covered: int, total: int, file: str = "mod/a.go", start_line: int = 1) -> str:
    """Build a profile with exactly `covered` of `total` weighted statements."""
    lines = ["mode: atomic"]
    if covered:
        lines.append(f"{file}:{start_line}.1,{start_line}.1 {covered} 1")
    if total - covered:
        lines.append(f"{file}:{start_line + 1}.1,{start_line + 1}.1 {total - covered} 0")
    return "\n".join(lines) + "\n"


class CoverageGateTests(unittest.TestCase):
    def setUp(self) -> None:
        self._saved_step_summary = os.environ.pop("GITHUB_STEP_SUMMARY", None)

    def tearDown(self) -> None:
        os.environ.pop("GITHUB_STEP_SUMMARY", None)
        if self._saved_step_summary is not None:
            os.environ["GITHUB_STEP_SUMMARY"] = self._saved_step_summary

    def test_profile_duplicates_statement_weight_and_overlaps(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "coverage.out"
            write(
                path,
                "\n".join(
                    [
                        "mode: atomic",
                        "mod/main.go:1.1,2.10 3 0",
                        "mod/main.go:1.1,2.10 3 2",  # duplicate block merges/adds
                        "mod/main.go:4.1,4.10 1 0",
                        "mod/main.go:5.1,7.10 2 1",  # multiline block
                        "mod/sub/a.go:10.1,10.10 1 1",
                        "mod/sub/a.go:10.1,12.5 2 0",  # distinct overlapping block
                    ]
                )
                + "\n",
            )
            blocks = gate.parse_profile(path, "mod")
            stats = gate.summarize_blocks(blocks, "mod")
            # Unique statement weights: 3 + 1 + 2 + 1 + 2 = 9.
            self.assertEqual(stats.total_stmt, 9)
            # Merged duplicate block is covered; block 4 is not; multiline is.
            self.assertEqual(stats.covered_stmt, 3 + 2 + 1)
            self.assertEqual(stats.packages["mod"], (5, 6))
            self.assertEqual(stats.packages["mod/sub"], (1, 3))
            self.assertEqual(gate.format_percent(stats.covered_stmt, stats.total_stmt), "66.67%")

            changed = {
                "main.go": {1, 2, 4, 5, 6, 7, 99},
                "sub/a.go": {10, 11, 12},
            }
            lines = gate.changed_line_coverage(blocks, changed)
            # main.go coverable lines 1,2 covered; 4 uncovered; 5-7 covered -> 5/6.
            # sub/a.go: line 10 covered by overlapping block; 11,12 uncovered -> 1/3.
            self.assertEqual(lines.covered, 5 + 1)
            self.assertEqual(lines.total, 6 + 3)
            self.assertEqual(lines.uncovered, ("main.go:4", "sub/a.go:11", "sub/a.go:12"))

    def test_profile_rejects_inconsistent_duplicate_and_zero_statements(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "bad.out"
            write(path, "mode: atomic\nmod/a.go:1.1,1.2 1 0\nmod/a.go:1.1,1.2 2 0\n")
            with self.assertRaises(gate.GateError):
                gate.parse_profile(path, "mod")
            write(path, "mode: atomic\nmod/a.go:1.1,1.2 0 1\n")
            blocks = gate.parse_profile(path, "mod")
            self.assertEqual(blocks, {})
            with self.assertRaises(gate.GateError):
                gate.parse_profile(Path(tmp) / "missing.out", "mod")
            write(path, "mode: atomic\nnot a profile line\n")
            with self.assertRaises(gate.GateError):
                gate.parse_profile(path, "mod")

    def test_changed_lines_multiline_rename_test_and_headers(self) -> None:
        diff = """diff --git a/old.go b/pkg/new.go
similarity index 80%
rename from old.go
rename to pkg/new.go
--- a/old.go
+++ b/pkg/new.go
@@ -1,2 +1,4 @@
-old line
+new line
+next line
 context line
+last line
diff --git a/pkg/new_test.go b/pkg/new_test.go
--- /dev/null
+++ b/pkg/new_test.go
@@ -0,0 +1,2 @@
+package pkg
+func TestX(t *testing.T) {}
diff --git a/deleted.go b/deleted.go
--- a/deleted.go
+++ /dev/null
@@ -1,2 +0,0 @@
-package x
-func f() {}
"""
        changed = gate.parse_unified_diff(diff)
        self.assertEqual(changed, {"pkg/new.go": {1, 2, 4}})

    def test_changed_lines_added_content_starting_with_plus(self) -> None:
        diff = """diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1 +1,2 @@
++++ literal-ish header-looking content
+x
"""
        # First content line is "++ literal-ish..." (diff prefix + content "++..."),
        # second is "x".
        changed = gate.parse_unified_diff(diff)
        self.assertEqual(changed, {"a.go": {1, 2}})

    def test_threshold_precision_and_ratchet(self) -> None:
        self.assertTrue(gate.meets_threshold(4, 5, Decimal("80")))
        self.assertTrue(gate.meets_threshold(800, 1000, Decimal("80.00")))
        self.assertFalse(gate.meets_threshold(7999, 10000, Decimal("80.00")))
        self.assertEqual(gate.format_percent(4, 5), "80.00%")
        self.assertEqual(gate.format_percent(2, 3), "66.67%")

        with tempfile.TemporaryDirectory() as tmp:
            baseline_path = Path(tmp) / "baseline.json"
            baseline = gate.Baseline(
                schema=1,
                measured_percent=Decimal("86.50"),
                overall_min_percent=Decimal("86.5"),
                ratchet_increment_percent=Decimal("0.5"),
                changed_line_min_percent=Decimal("80"),
                new_package_min_percent=Decimal("80"),
                target_min_percent=Decimal("85"),
                target_max_percent=Decimal("90"),
                packages=frozenset({"mod"}),
            )
            write(baseline_path, json.dumps(baseline.as_document()) + "\n")
            loaded = gate.load_baseline(baseline_path)
            self.assertEqual(loaded, baseline)

            blocks = gate.parse_profile_from_text(weighted_profile(866, 1000), "mod")
            stats = gate.summarize_blocks(blocks, "mod")
            result = gate.evaluate_gate(stats, blocks, loaded, None, [gate.PackageInfo("mod", True)], None)
            self.assertEqual(result.violations, [])

            # Exact floor passes; just below fails.
            blocks_floor = gate.parse_profile_from_text(weighted_profile(865, 1000), "mod")
            result = gate.evaluate_gate(
                gate.summarize_blocks(blocks_floor, "mod"),
                blocks_floor,
                loaded,
                None,
                [gate.PackageInfo("mod", True)],
                None,
            )
            self.assertEqual(result.violations, [])

            blocks_below = gate.parse_profile_from_text(weighted_profile(864, 1000), "mod")
            result = gate.evaluate_gate(
                gate.summarize_blocks(blocks_below, "mod"),
                blocks_below,
                loaded,
                None,
                [gate.PackageInfo("mod", True)],
                None,
            )
            self.assertTrue(any("below floor" in item for item in result.violations))

            # Reaching the 0.5pp increment requires an explicit baseline update.
            blocks_ratchet = gate.parse_profile_from_text(weighted_profile(870, 1000), "mod")
            result = gate.evaluate_gate(
                gate.summarize_blocks(blocks_ratchet, "mod"),
                blocks_ratchet,
                loaded,
                None,
                [gate.PackageInfo("mod", True)],
                None,
            )
            self.assertTrue(any("ratchet step" in item for item in result.violations))

    def test_baseline_proposal_cannot_lower_thresholds_or_exclude_packages(self) -> None:
        base = gate.Baseline(
            schema=1,
            measured_percent=Decimal("86.70"),
            overall_min_percent=Decimal("86.5"),
            ratchet_increment_percent=Decimal("0.5"),
            changed_line_min_percent=Decimal("80"),
            new_package_min_percent=Decimal("80"),
            target_min_percent=Decimal("85"),
            target_max_percent=Decimal("90"),
            packages=frozenset({"mod", "mod/old"}),
        )
        proposed = gate.Baseline(
            schema=1,
            measured_percent=Decimal("86.70"),
            overall_min_percent=Decimal("86.0"),
            ratchet_increment_percent=Decimal("0.5"),
            changed_line_min_percent=Decimal("79"),  # load_baseline also rejects <80
            new_package_min_percent=Decimal("80"),
            target_min_percent=Decimal("85"),
            target_max_percent=Decimal("90"),
            packages=frozenset({"mod"}),
        )
        violations = gate.check_baseline_proposal(
            proposed, base, [gate.PackageInfo("mod", True), gate.PackageInfo("mod/old", True)]
        )
        self.assertTrue(any("overall_min_percent" in item for item in violations))
        self.assertTrue(any("changed_line_min_percent" in item for item in violations))
        self.assertTrue(any("mod/old" in item for item in violations))

        # Adding a package path not discovered by go list is rejected so a
        # future package cannot be pre-authorized into the baseline.
        violations = gate.check_baseline_proposal(
            replace(proposed, overall_min_percent=Decimal("86.5"), packages=frozenset({"mod", "mod/future"})),
            base,
            [gate.PackageInfo("mod", True), gate.PackageInfo("mod/old", True)],
        )
        self.assertTrue(any("mod/future" in item and "unknown package" in item for item in violations), violations)

        # Removing a package that no longer exists is allowed.
        violations = gate.check_baseline_proposal(
            gate.Baseline(
                schema=1,
                measured_percent=Decimal("86.70"),
                overall_min_percent=Decimal("86.5"),
                ratchet_increment_percent=Decimal("0.5"),
                changed_line_min_percent=Decimal("80"),
                new_package_min_percent=Decimal("80"),
                target_min_percent=Decimal("85"),
                target_max_percent=Decimal("90"),
                packages=frozenset({"mod"}),
            ),
            base,
            [gate.PackageInfo("mod", True)],
        )
        self.assertEqual(violations, [])

    def test_load_baseline_validates_fields(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "baseline.json"
            valid = {
                "schema": 1,
                "overall_min_percent": "86.5",
                "ratchet_increment_percent": "0.5",
                "changed_line_min_percent": "80",
                "new_package_min_percent": "80",
                "target_min_percent": "85",
                "target_max_percent": "90",
                "packages": ["mod"],
            }
            write(path, json.dumps(valid) + "\n")
            self.assertEqual(gate.load_baseline(path).overall_min_percent, Decimal("86.5"))
            for changes in [
                {"changed_line_min_percent": "79.9"},
                {"new_package_min_percent": "79.9"},
                {"overall_min_percent": "86.3"},  # not a 0.5 step
                {"target_min_percent": "84"},
                {"target_max_percent": "91"},
                {"packages": []},
                {"packages": ["mod", "mod"]},
                {"schema": 2},
            ]:
                bad = dict(valid)
                bad.update(changes)
                write(path, json.dumps(bad) + "\n")
                with self.assertRaises(gate.GateError, msg=str(changes)):
                    gate.load_baseline(path)

    def test_new_packages_missing_from_profile_cannot_bypass(self) -> None:
        baseline = gate.Baseline(
            schema=1,
            measured_percent=Decimal("100"),
            overall_min_percent=Decimal("100"),
            ratchet_increment_percent=Decimal("0.5"),
            changed_line_min_percent=Decimal("80"),
            new_package_min_percent=Decimal("80"),
            target_min_percent=Decimal("85"),
            target_max_percent=Decimal("90"),
            packages=frozenset({"mod"}),
        )
        discovered = [
            gate.PackageInfo("mod", True),
            gate.PackageInfo("mod/newpass", True),
            gate.PackageInfo("mod/newfail", True),
            gate.PackageInfo("mod/missing", True),
            gate.PackageInfo("mod/typesonly", False),
        ]
        blocks = gate.parse_profile_from_text(
            "mode: atomic\n"
            + "mod/a.go:1.1,1.1 1 1\n"
            + "mod/newpass/a.go:1.1,1.1 4 1\nmod/newpass/a.go:2.1,2.1 1 0\n"
            + "mod/newfail/a.go:1.1,1.1 3 1\nmod/newfail/a.go:2.1,2.1 2 0\n",
            "mod",
        )
        stats = gate.summarize_blocks(blocks, "mod")
        result = gate.evaluate_gate(stats, blocks, baseline, None, discovered, None)
        text = "\n".join(result.violations)
        self.assertIn("mod/newfail", text)
        self.assertIn("mod/missing", text)
        self.assertNotIn("mod/newpass", text)
        self.assertNotIn("mod/typesonly", text)

    def test_new_package_added_to_proposed_baseline_still_checked_against_base(self) -> None:
        base = gate.Baseline(
            schema=1,
            measured_percent=Decimal("100"),
            overall_min_percent=Decimal("0"),
            ratchet_increment_percent=Decimal("0.5"),
            changed_line_min_percent=Decimal("80"),
            new_package_min_percent=Decimal("80"),
            target_min_percent=Decimal("85"),
            target_max_percent=Decimal("90"),
            packages=frozenset({"mod"}),
        )
        proposed = gate.Baseline(
            schema=1,
            measured_percent=Decimal("100"),
            overall_min_percent=Decimal("0"),
            ratchet_increment_percent=Decimal("0.5"),
            changed_line_min_percent=Decimal("80"),
            new_package_min_percent=Decimal("80"),
            target_min_percent=Decimal("85"),
            target_max_percent=Decimal("90"),
            packages=frozenset({"mod", "mod/sneaky"}),
        )
        blocks = gate.parse_profile_from_text(
            "mode: atomic\n"
            + "mod/a.go:1.1,1.1 80 1\nmod/a.go:2.1,2.1 20 0\n"
            + "mod/sneaky/a.go:1.1,1.1 1 1\nmod/sneaky/a.go:2.1,2.1 4 0\n",
            "mod",
        )
        stats = gate.summarize_blocks(blocks, "mod")
        result = gate.evaluate_gate(
            stats,
            blocks,
            proposed,
            base,
            [gate.PackageInfo("mod", True), gate.PackageInfo("mod/sneaky", True)],
            None,
        )
        self.assertTrue(any("mod/sneaky" in item for item in result.violations), result.violations)

    def test_go_parser_coverability_matches_coverage_instrumentation(self) -> None:
        cases = {
            "type_only": '''package p

type Handler func(int) error
type Inline func(int) struct{ A int }
type S struct { Fn func(int) }
type I interface { Run() }
''',
            "comment_string": '''package p

// func fake() {}
const raw = `func fake() {}`
var x func()
''',
            "empty_body": "package p\nfunc nothing() {}\n",
            "empty_nested_block": "package p\nfunc nested() { {} }\n",
            "empty_literal": "package p\nvar f = func() {}\n",
            "empty_literal_block": "package p\nvar f = func() { {} }\n",
            "empty_statement": "package p\nfunc semicolon() { ; }\n",
            "declaration": 'package p\nfunc run() { println("x") }\n',
            "method": "package p\ntype S struct{}\nfunc (s *S) Run() { work() }\n",
            "generic": "package p\nfunc F[T any](v T) { work() }\n",
            "multiline_literal": '''package p

var f = func(
    x int,
) {
    work(x)
}
''',
            "multiline_function_type": '''package p

type Handler func(
    int,
) struct{ A int }
''',
            "function_literal_assignment": "package p\nvar f = func() { work() }\n",
            "empty_literal_inside_func": "package p\nfunc run() { _ = func() {} }\n",
        }
        expected = {
            "type_only": False,
            "comment_string": False,
            "empty_body": False,
            "empty_nested_block": True,
            "empty_literal": False,
            "empty_literal_block": True,
            "empty_statement": True,
            "declaration": True,
            "method": True,
            "generic": True,
            "multiline_literal": True,
            "multiline_function_type": False,
            "function_literal_assignment": True,
            "empty_literal_inside_func": True,
        }
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            packages = []
            for name, source in cases.items():
                path = root / f"{name}.go"
                write(path, source)
                packages.append(gate.ListedPackage(name, (path,)))
            actual = gate.run_coverability_helper(packages)
            self.assertEqual(actual, expected)

            bad = root / "bad.go"
            write(bad, "package p\nfunc broken( {\n")
            with self.assertRaises(gate.GateError):
                gate.run_coverability_helper([gate.ListedPackage("bad", (bad,))])

    def test_go_list_selects_active_files_not_ignored_or_test_files(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/active\n\ngo 1.24.2\n")
            write(root / "types/type.go", "package types\ntype Handler func(int) error\n")
            write(root / "types/ignored.go", "//go:build ignore\n\npackage types\nfunc ignored() { work() }\n")
            write(root / "types/type_test.go", "package types\nfunc TestOnly() { work() }\n")
            write(root / "real/real.go", "package real\nfunc run() { work() }\n")
            discovered = {item.import_path: item.coverable for item in gate.discover_packages(root)}
            self.assertEqual(
                discovered,
                {"example.com/active/real": True, "example.com/active/types": False},
            )

            payload = "\n".join(
                json.dumps(item)
                for item in [
                    {
                        "ImportPath": "example.com/x",
                        "Dir": str(root),
                        "GoFiles": ["a.go"],
                        "CgoFiles": ["c.go"],
                        "IgnoredGoFiles": ["ignored.go"],
                        "TestGoFiles": ["a_test.go"],
                        "XTestGoFiles": ["x_test.go"],
                    }
                ]
            )
            listed = gate.parse_go_list(payload)
            self.assertEqual(
                listed,
                [gate.ListedPackage("example.com/x", (root / "a.go", root / "c.go"))],
            )

    def test_make_baseline_floor_and_ratchet_update(self) -> None:
        packages = [gate.PackageInfo("mod", True)]
        blocks = gate.parse_profile_from_text(weighted_profile(8670, 10000), "mod")
        stats = gate.summarize_blocks(blocks, "mod")
        initial = gate.make_baseline(stats, packages, None)
        self.assertEqual(initial.overall_min_percent, Decimal("86.5"))
        self.assertEqual(initial.measured_percent, Decimal("86.70"))

        blocks = gate.parse_profile_from_text(weighted_profile(8701, 10000), "mod")
        stats = gate.summarize_blocks(blocks, "mod")
        updated = gate.make_baseline(stats, packages + [gate.PackageInfo("mod/new", True)], initial)
        self.assertEqual(updated.overall_min_percent, Decimal("87.0"))
        self.assertIn("mod/new", updated.packages)

        blocks = gate.parse_profile_from_text(weighted_profile(8640, 10000), "mod")
        stats = gate.summarize_blocks(blocks, "mod")
        with self.assertRaises(gate.GateError):
            gate.make_baseline(stats, packages, initial)

    def test_write_baseline_rejects_lower_and_new_uncovered_package(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/mod\n\ngo 1.24.2\n")
            baseline_path = root / "baseline.json"
            profile = root / "coverage.out"
            write(profile, weighted_profile(90, 100, file="example.com/mod/a.go"))
            write(root / "a.go", "package mod\nfunc a() {}\n")
            code = gate.main(
                [
                    "--profile",
                    str(profile),
                    "--baseline",
                    str(baseline_path),
                    "--repo-root",
                    str(root),
                    "--write-baseline",
                ]
            )
            self.assertEqual(code, 0)
            baseline = gate.load_baseline(baseline_path)
            self.assertEqual(baseline.overall_min_percent, Decimal("90"))
            original = baseline_path.read_text(encoding="utf-8")

            # Lower current coverage refuses to rewrite the baseline.
            write(profile, weighted_profile(80, 100, file="example.com/mod/a.go"))
            code = gate.main(
                [
                    "--profile",
                    str(profile),
                    "--baseline",
                    str(baseline_path),
                    "--repo-root",
                    str(root),
                    "--write-baseline",
                ]
            )
            self.assertNotEqual(code, 0)
            self.assertEqual(baseline_path.read_text(encoding="utf-8"), original)

            # A new package below 80% blocks baseline admission.
            write(
                profile,
                "mode: atomic\n"
                + "example.com/mod/a.go:1.1,1.1 95 1\nexample.com/mod/a.go:2.1,2.1 5 0\n"
                + "example.com/mod/newpkg/a.go:1.1,1.1 7 1\nexample.com/mod/newpkg/a.go:2.1,2.1 3 0\n",
            )
            write(root / "newpkg/a.go", "package newpkg\nfunc n() {}\n")
            code = gate.main(
                [
                    "--profile",
                    str(profile),
                    "--baseline",
                    str(baseline_path),
                    "--repo-root",
                    str(root),
                    "--write-baseline",
                ]
            )
            self.assertNotEqual(code, 0)
            self.assertEqual(baseline_path.read_text(encoding="utf-8"), original)


    def _run_main(self, args: list[str]) -> tuple[int, str, str]:
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
            code = gate.main(args)
        return code, stdout.getvalue(), stderr.getvalue()

    def test_cli_negative_paths_and_summary_retention(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/mod\n\ngo 1.24.2\n")
            write(root / "a.go", "package mod\nfunc work() {}\n")
            profile = root / "coverage.out"
            baseline = root / "baseline.json"
            summary = root / "coverage-summary.txt"
            base_baseline = root / "base-baseline.json"
            diff_file = root / "pr.diff"

            def seed_baseline(overall: str, packages: list[str]) -> None:
                write(
                    baseline,
                    json.dumps(
                        {
                            "schema": 1,
                            "overall_min_percent": overall,
                            "ratchet_increment_percent": "0.5",
                            "changed_line_min_percent": "80",
                            "new_package_min_percent": "80",
                            "target_min_percent": "85",
                            "target_max_percent": "90",
                            "packages": packages,
                        }
                    )
                    + "\n",
                )

            # Overall floor failure still writes the summary.
            seed_baseline("0.5", ["example.com/mod"])
            write(profile, "mode: atomic\nexample.com/mod/a.go:1.1,1.1 100 0\n")
            summary.unlink(missing_ok=True)
            code, _, _ = self._run_main(
                ["--profile", str(profile), "--baseline", str(baseline), "--repo-root", str(root), "--summary-file", str(summary)]
            )
            self.assertEqual(code, 1)
            self.assertIn("below floor", summary.read_text(encoding="utf-8"))

            # Changed-line failure still writes the summary.
            write(
                profile,
                "mode: atomic\n"
                "example.com/mod/a.go:1.1,1.1 1 1\n"
                "example.com/mod/a.go:2.1,2.1 1 0\n",
            )
            write(
                diff_file,
                "diff --git a/a.go b/a.go\n"
                "--- a/a.go\n+++ b/a.go\n@@ -0,0 +1,2 @@\n+line one\n+line two\n",
            )
            summary.unlink(missing_ok=True)
            code, _, _ = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--summary-file", str(summary),
                    "--diff-file", str(diff_file),
                ]
            )
            self.assertEqual(code, 1)
            text = summary.read_text(encoding="utf-8")
            self.assertIn("Changed-line coverage", text)
            self.assertIn("below minimum", text)

            # New package below 80 cannot bypass, and trusted base baseline
            # rejects proposed threshold reductions.
            write(root / "newpkg/a.go", "package newpkg\nfunc n() {}\n")
            write(
                profile,
                "mode: atomic\n"
                "example.com/mod/a.go:1.1,1.1 90 1\nexample.com/mod/a.go:2.1,2.1 10 0\n"
                "example.com/mod/newpkg/a.go:1.1,1.1 3 1\nexample.com/mod/newpkg/a.go:2.1,2.1 2 0\n",
            )
            seed_baseline("88.5", ["example.com/mod"])
            summary.unlink(missing_ok=True)
            code, _, _ = self._run_main(
                ["--profile", str(profile), "--baseline", str(baseline), "--repo-root", str(root), "--summary-file", str(summary)]
            )
            self.assertEqual(code, 1)
            self.assertIn("example.com/mod/newpkg", summary.read_text(encoding="utf-8"))

            seed_baseline("89.0", ["example.com/mod"])
            base_baseline.write_text(baseline.read_text(encoding="utf-8"), encoding="utf-8")
            seed_baseline("88.5", ["example.com/mod"])
            summary.unlink(missing_ok=True)
            code, _, _ = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--base-baseline", str(base_baseline), "--repo-root", str(root),
                    "--summary-file", str(summary),
                ]
            )
            self.assertEqual(code, 1)
            self.assertIn("reduces overall_min_percent", summary.read_text(encoding="utf-8"))

            # Missing and malformed inputs fail safely (exit 2, clear stderr).
            missing = root / "missing.out"
            code, _, stderr = self._run_main(
                ["--profile", str(missing), "--baseline", str(baseline), "--repo-root", str(root)]
            )
            self.assertEqual(code, 2)
            self.assertIn("coverage gate:", stderr)
            bad_profile = root / "bad.out"
            write(bad_profile, "mode: atomic\nnot a profile\n")
            code, _, stderr = self._run_main(
                ["--profile", str(bad_profile), "--baseline", str(baseline), "--repo-root", str(root)]
            )
            self.assertEqual(code, 2)
            self.assertIn("invalid coverage profile", stderr)
            code, _, stderr = self._run_main(
                ["--profile", str(profile), "--baseline", str(missing), "--repo-root", str(root)]
            )
            self.assertEqual(code, 2)
            self.assertIn("cannot read baseline", stderr)
            code, _, stderr = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--diff-file", str(missing),
                ]
            )
            self.assertEqual(code, 2)
            self.assertIn("cannot read diff file", stderr)

    def test_cli_bootstrap_and_coverage_ratchet(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/ratchet\n\ngo 1.24.2\n")
            write(root / "a.go", "package ratchet\nfunc work() {}\n")
            profile = root / "coverage.out"
            baseline = root / "baseline.json"

            # Initial bootstrap with no target-branch baseline and no baseline file.
            write(profile, weighted_profile(90, 100, file="example.com/ratchet/a.go"))
            code, _, _ = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--write-baseline",
                ]
            )
            self.assertEqual(code, 0)
            boot = gate.load_baseline(baseline)
            self.assertEqual(boot.overall_min_percent, Decimal("90"))
            code, _, _ = self._run_main(
                ["--profile", str(profile), "--baseline", str(baseline), "--repo-root", str(root)]
            )
            self.assertEqual(code, 0)

            # Reaching floor + 0.5pp demands a reviewed ratchet update.
            write(profile, weighted_profile(905, 1000, file="example.com/ratchet/a.go"))
            summary = root / "summary.txt"
            code, _, _ = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--summary-file", str(summary),
                ]
            )
            self.assertEqual(code, 1)
            self.assertIn("ratchet step", summary.read_text(encoding="utf-8"))
            code, _, _ = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--write-baseline",
                ]
            )
            self.assertEqual(code, 0)
            self.assertEqual(gate.load_baseline(baseline).overall_min_percent, Decimal("90.5"))
            code, _, _ = self._run_main(
                ["--profile", str(profile), "--baseline", str(baseline), "--repo-root", str(root)]
            )
            self.assertEqual(code, 0)

            # A regression below the newly advanced floor fails and cannot be
            # written into the baseline.
            write(profile, weighted_profile(90, 100, file="example.com/ratchet/a.go"))
            code, _, _ = self._run_main(
                ["--profile", str(profile), "--baseline", str(baseline), "--repo-root", str(root)]
            )
            self.assertEqual(code, 1)
            original = baseline.read_text(encoding="utf-8")
            code, _, stderr = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--write-baseline",
                ]
            )
            self.assertEqual(code, 2)
            self.assertIn("refusing to lower", stderr)
            self.assertEqual(baseline.read_text(encoding="utf-8"), original)

    def test_git_quoted_diff_paths_and_malformed_headers(self) -> None:
        self.assertEqual(gate.decode_git_quoted_path(r'"b/caf\303\251.go"'), "b/café.go")
        self.assertEqual(gate.decode_git_quoted_path('"b/space name.go"'), "b/space name.go")
        for bad in ('"b/unterminated.go', r'"b/bad\q.go"', r'"b/octal\777.go"'):
            with self.assertRaises(gate.GateError, msg=bad):
                gate.decode_git_quoted_path(bad)
        diff = (
            'diff --git "a/caf\\303\\251.go" "b/caf\\303\\251.go"\n'
            '--- "a/caf\\303\\251.go"\n'
            '+++ "b/caf\\303\\251.go"\n'
            "@@ -1 +1,2 @@\n-old\n+new\n+next\n"
        )
        changed = gate.parse_unified_diff(diff)
        self.assertEqual(changed, {"café.go": {1, 2}})
        blocks = gate.parse_profile_from_text(
            "mode: atomic\ncafé.go:1.1,1.1 1 0\n", "mod"
        )
        stats = gate.changed_line_coverage(blocks, changed)
        self.assertEqual((stats.covered, stats.total), (0, 1))

    def test_binary_diff_fails_closed_and_git_diff_forces_text(self) -> None:
        with self.assertRaises(gate.GateError):
            gate.parse_unified_diff(
                "diff --git a/foo.go b/foo.go\nBinary files a/foo.go and b/foo.go differ\n"
            )
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / ".gitattributes", "*.go binary\n")
            write(root / "foo.go", "package p\nfunc a() {}\n")
            write_binary(root / "images/shot.png", PNG_BYTES)
            init_git_repo(root)
            base = commit_git(root, "base")
            write(root / "foo.go", "package p\nfunc a() { println(\"x\") }\n")
            write_binary(root / "images/shot.png", PNG_BYTES + b"\x00changed\xff")
            write_binary(root / "images/added.png", PNG_BYTES + b"\x00added\xfe")
            commit_git(root, "change")
            diff = gate.run_git_diff(root, base)
            self.assertIn("Binary files", diff)
            self.assertEqual(gate.parse_unified_diff(diff), {"foo.go": {2}})

    def test_binary_go_nul_nonutf8_and_rename_cannot_bypass(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / ".gitattributes", "*.go binary\n")
            write(root / "foo.go", "package p\nfunc a() {}\n")
            init_git_repo(root)
            base = commit_git(root, "base")
            write_binary(root / "foo.go", b"package p\nfunc a() {}\nfunc b() { println(\"x\") }\x00\n")
            commit_git(root, "nul change")
            diff = gate.run_git_diff(root, base)
            changed = gate.parse_unified_diff(diff)
            self.assertEqual(changed, {"foo.go": {3}})

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / ".gitattributes", "*.go binary\n")
            write(root / "old.go", "package p\nfunc old() {}\n")
            init_git_repo(root)
            base = commit_git(root, "old head")
            (root / "old.go").rename(root / "new.go")
            write(root / "new.go", "package p\nfunc old() {}\nfunc renamed() { println(\"x\") }\n")
            commit_git(root, "rename")
            diff = gate.run_git_diff(root, base)
            changed = gate.parse_unified_diff(diff)
            self.assertIn("new.go", changed, diff)
            self.assertIn(3, changed["new.go"], diff)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "bad.go", "package p\nfunc bad() {}\n")
            init_git_repo(root)
            base = commit_git(root, "bad head")
            write_binary(root / "bad.go", b"package p\nfunc bad() {}\n// \xff\n")
            commit_git(root, "bad utf8")
            with self.assertRaises(gate.GateError) as raised:
                gate.run_git_diff(root, base)
            self.assertNotIsInstance(raised.exception, UnicodeDecodeError)
            self.assertIn("non-UTF-8", str(raised.exception))

    def test_git_diff_binary_png_with_go_and_text_changes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/binpkg\n\ngo 1.24.2\n")
            write(root / "a.go", "package binpkg\nfunc a() {}\n")
            write(root / "README.md", "base\n")
            write_binary(root / "screens/image.png", PNG_BYTES)
            init_git_repo(root)
            base = commit_git(root, "base")

            write(root / "a.go", "package binpkg\nfunc a() {}\nfunc b() { println(\"x\") }\n")
            write(root / "README.md", "changed\n")
            write_binary(root / "screens/image.png", PNG_BYTES + b"\x00modified\xff")
            write_binary(root / "screens/added.png", PNG_BYTES + b"\x00added\xfe")
            commit_git(root, "change")

            diff = gate.run_git_diff(root, base)
            self.assertIn("Binary files", diff)
            changed = gate.parse_unified_diff(diff)
            self.assertEqual(changed, {"a.go": {3}})
            self.assertNotIn("screens/image.png", changed)
            self.assertNotIn("screens/added.png", changed)
            blocks = gate.parse_profile_from_text(
                "mode: atomic\nexample.com/binpkg/a.go:3.1,3.5 1 0\n", "example.com/binpkg"
            )
            stats = gate.changed_line_coverage(blocks, changed)
            self.assertEqual((stats.covered, stats.total), (0, 1))

    def test_git_diff_added_modified_renamed_binary_paths_with_spaces_unicode(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/binpaths\n\ngo 1.24.2\n")
            write(root / "a.go", "package binpaths\nfunc a() {}\n")
            write_binary(root / "images/old image.png", PNG_BYTES)
            write_binary(root / "images/rename me.png", PNG_BYTES + b"\x00rename-base")
            init_git_repo(root)
            base = commit_git(root, "base")

            write(root / "a.go", "package binpaths\nfunc a() {}\nfunc added() {}\n")
            write_binary(root / "images/old image.png", PNG_BYTES + b"\x00modified")
            write_binary(root / "images/new café image.png", PNG_BYTES + b"\x00added")
            old_rename = root / "images/rename me.png"
            new_rename = root / "images/renamed ü image.png"
            old_rename.rename(new_rename)
            write_binary(new_rename, PNG_BYTES + b"\x00renamed-changed")
            commit_git(root, "binary paths")

            diff = gate.run_git_diff(root, base)
            changed = gate.parse_unified_diff(diff)
            self.assertEqual(changed, {"a.go": {3}})
            self.assertIn("Binary files", diff)

    def test_binary_png_with_uncovered_go_changes_fails_gate(self) -> None:
        for binary_go in (False, True):
            with self.subTest(binary_go=binary_go), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                write(root / "go.mod", "module example.com/binpkg\n\ngo 1.24.2\n")
                if binary_go:
                    write(root / ".gitattributes", "*.go binary\n")
                write(root / "a.go", "package binpkg\nfunc a() {}\n")
                write_binary(root / "shots/ui.png", PNG_BYTES)
                init_git_repo(root)
                base = commit_git(root, "base")

                write(root / "a.go", "package binpkg\nfunc a() {}\nfunc b() { println(\"x\") }\n")
                write_binary(root / "shots/ui.png", PNG_BYTES + b"\x00changed")
                write_binary(root / "shots/extra.png", PNG_BYTES + b"\x00extra")
                commit_git(root, "change")

                profile = root / "coverage.out"
                write(
                    profile,
                    "mode: atomic\n"
                    "example.com/binpkg/a.go:3.1,3.10 20 0\n"
                    "example.com/binpkg/a.go:10.1,10.10 80 1\n",
                )
                baseline = root / "baseline.json"
                write(
                    baseline,
                    json.dumps(
                        gate.Baseline(
                            schema=1,
                            measured_percent=Decimal("80.00"),
                            overall_min_percent=Decimal("80"),
                            ratchet_increment_percent=Decimal("0.5"),
                            changed_line_min_percent=Decimal("80"),
                            new_package_min_percent=Decimal("80"),
                            target_min_percent=Decimal("85"),
                            target_max_percent=Decimal("90"),
                            packages=frozenset({"example.com/binpkg"}),
                        ).as_document()
                    )
                    + "\n",
                )
                code, stdout, stderr = self._run_main(
                    [
                        "--profile", str(profile),
                        "--baseline", str(baseline),
                        "--diff-base", base,
                        "--repo-root", str(root),
                    ]
                )
                self.assertEqual(code, 1, stdout + stderr)
                self.assertIn("changed-line coverage", stdout)
                self.assertIn("below minimum", stdout)
                self.assertNotIn("UnicodeDecodeError", stderr)

    def test_build_constrained_changed_file_fails_closed(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(
                root / "pkg/win_windows.go",
                "//go:build windows\n\npackage pkg\nfunc win() { println(\"x\") }\n",
            )
            write(
                root / "pkg/custom.go",
                "//go:build custom_tag\n\npackage pkg\nfunc custom() { println(\"x\") }\n",
            )
            write(
                root / "pkg/tab_go.go",
                "//go:build\twindows\n\npackage pkg\nfunc tabGo() { println(\"x\") }\n",
            )
            write(
                root / "pkg/tab_plus.go",
                "// +build\twindows\n\npackage pkg\nfunc tabPlus() { println(\"x\") }\n",
            )
            write(root / "a.go", "package mod\nfunc a() {}\n")
            profile = root / "coverage.out"
            write(
                profile,
                "mode: atomic\nexample.com/mod/a.go:2.15,2.19 1 1\n",
            )
            blocks = gate.parse_profile(profile, "example.com/mod")
            stats = gate.summarize_blocks(blocks, "example.com/mod")
            baseline = gate.Baseline(
                schema=1,
                measured_percent=Decimal("100"),
                overall_min_percent=Decimal("100"),
                ratchet_increment_percent=Decimal("0.5"),
                changed_line_min_percent=Decimal("80"),
                new_package_min_percent=Decimal("80"),
                target_min_percent=Decimal("85"),
                target_max_percent=Decimal("90"),
                packages=frozenset({"example.com/mod"}),
            )
            for path in ("pkg/win_windows.go", "pkg/custom.go", "pkg/tab_go.go", "pkg/tab_plus.go"):
                result = gate.evaluate_gate(
                    stats,
                    blocks,
                    baseline,
                    None,
                    [gate.PackageInfo("example.com/mod", True)],
                    {path: {4}},
                    root,
                )
                self.assertTrue(
                    any("build-constrained" in item for item in result.violations),
                    (path, result.violations),
                )

    def test_active_build_tagged_declaration_only_file_is_not_flagged(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/active2\n\ngo 1.24.2\n")
            write(
                root / "pkg/decl_linux.go",
                "//go:build linux\n\npackage pkg\ntype Decl int\n",
            )
            write(
                root / "pkg/win_windows.go",
                "//go:build windows\n\npackage pkg\nfunc win() { println(\"x\") }\n",
            )
            write(root / "a.go", "package mod\nfunc a() {}\n")
            _, active = gate.discover_packages_with_files(root)
            self.assertIn("pkg/decl_linux.go", active)
            self.assertNotIn("pkg/win_windows.go", active)

            profile = root / "coverage.out"
            write(profile, "mode: atomic\nexample.com/active2/a.go:2.15,2.19 1 1\n")
            blocks = gate.parse_profile(profile, "example.com/active2")
            stats = gate.summarize_blocks(blocks, "example.com/active2")
            baseline = gate.Baseline(
                schema=1,
                measured_percent=Decimal("100"),
                overall_min_percent=Decimal("100"),
                ratchet_increment_percent=Decimal("0.5"),
                changed_line_min_percent=Decimal("80"),
                new_package_min_percent=Decimal("80"),
                target_min_percent=Decimal("85"),
                target_max_percent=Decimal("90"),
                packages=frozenset({"example.com/active2"}),
            )
            result = gate.evaluate_gate(
                stats,
                blocks,
                baseline,
                None,
                [gate.PackageInfo("example.com/active2", True)],
                {"pkg/decl_linux.go": {4}},
                root,
                active,
            )
            self.assertFalse(
                any("build-constrained" in item for item in result.violations), result.violations
            )
            result = gate.evaluate_gate(
                stats,
                blocks,
                baseline,
                None,
                [gate.PackageInfo("example.com/active2", True)],
                {"pkg/win_windows.go": {4}},
                root,
                active,
            )
            self.assertTrue(
                any("build-constrained" in item for item in result.violations), result.violations
            )

    def test_github_step_summary_env_is_honored(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/summary\n\ngo 1.24.2\n")
            write(root / "a.go", "package summary\nfunc work() {}\n")
            write(profile := root / "coverage.out", weighted_profile(90, 100, file="example.com/summary/a.go"))
            baseline = root / "baseline.json"
            summary = root / "step-summary.md"
            os.environ["GITHUB_STEP_SUMMARY"] = str(summary)
            code, _, _ = self._run_main(
                [
                    "--profile", str(profile), "--baseline", str(baseline),
                    "--repo-root", str(root), "--write-baseline",
                ]
            )
            self.assertEqual(code, 0)
            self.assertIn("# Coverage baseline updated", summary.read_text(encoding="utf-8"))

    def test_go_parser_coverability_matches_actual_go_coverage_profile(self) -> None:
        cases = {
            "type_only": "package p\ntype Handler func(int) error\ntype Inline func(int) struct{ A int }\n",
            "comment_only": "package p\n// func fake() {}\nconst raw = `func fake() {}`\nvar x func()\n",
            "empty_body": "package p\nfunc nothing() {}\n",
            "empty_literal": "package p\nvar f = func() {}\n",
            "empty_statement": "package p\nfunc semicolon() { ; }\n",
            "declaration": 'package p\nfunc run() { println("x") }\n',
            "method": 'package p\ntype S struct{}\nfunc (s *S) Run() { println("x") }\n',
            "generic": "package p\nfunc F[T any](v T) { println(v) }\n",
            "multiline_literal": "package p\nvar f = func(\n    x int,\n) {\n    println(x)\n}\n",
            "multiline_function_type": "package p\ntype Handler func(\n    int,\n) struct{ A int }\n",
            "function_literal_assignment": 'package p\nvar f = func() { println("x") }\n',
        }
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "go.mod", "module example.com/verify\n\ngo 1.24.2\n")
            for name, source in cases.items():
                write(root / name / "a.go", source)
                write(root / name / "a_test.go", "package p\nimport \"testing\"\nfunc TestX(t *testing.T) {}\n")
            profile = root / "coverage.out"
            result = subprocess.run(
                [
                    "go", "test", "-covermode=atomic", "-coverpkg=./...",
                    "-coverprofile", str(profile), "./...",
                ],
                cwd=root,
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            blocks = gate.parse_profile(profile, "example.com/verify")
            stats = gate.summarize_blocks(blocks, "example.com/verify")
            helper = {item.import_path: item.coverable for item in gate.discover_packages(root)}
            for name in cases:
                package = f"example.com/verify/{name}"
                self.assertEqual(
                    helper[package],
                    package in stats.packages,
                    f"coverability mismatch for {name}: helper={helper[package]}",
                )

# Small helper used by tests to parse inline profiles without touching disk.
def _parse_profile_from_text(text: str, module: str) -> dict:
    with tempfile.NamedTemporaryFile("w", suffix=".out", delete=False) as handle:
        handle.write(text)
        path = Path(handle.name)
    try:
        return gate.parse_profile(path, module)
    finally:
        path.unlink(missing_ok=True)


gate.parse_profile_from_text = _parse_profile_from_text  # type: ignore[attr-defined]


if __name__ == "__main__":
    unittest.main()
