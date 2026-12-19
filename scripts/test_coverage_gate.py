#!/usr/bin/env python3
"""Unit tests for scripts/coverage_gate.py (stdlib unittest only)."""

from __future__ import annotations

import json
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


def weighted_profile(covered: int, total: int, file: str = "mod/a.go", start_line: int = 1) -> str:
    """Build a profile with exactly `covered` of `total` weighted statements."""
    lines = ["mode: atomic"]
    if covered:
        lines.append(f"{file}:{start_line}.1,{start_line}.1 {covered} 1")
    if total - covered:
        lines.append(f"{file}:{start_line + 1}.1,{start_line + 1}.1 {total - covered} 0")
    return "\n".join(lines) + "\n"


class CoverageGateTests(unittest.TestCase):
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

    def test_function_types_are_not_coverable_but_declarations_and_literals_are(self) -> None:
        self.assertFalse(gate.go_source_has_func("package p\ntype Handler func(int) error\n"))
        self.assertFalse(gate.go_source_has_func("package p\ntype S struct { Fn func(int) }\n"))
        self.assertFalse(gate.go_source_has_func("package p\n// func fake() {}\nvar x func()\n"))
        self.assertTrue(gate.go_source_has_func("package p\nfunc run() {}\n"))
        self.assertTrue(gate.go_source_has_func("package p\nfunc (s *S) Run() {}\n"))
        self.assertTrue(gate.go_source_has_func("package p\nfunc F[T any](v T) {}\n"))
        self.assertTrue(gate.go_source_has_func("package p\nvar f = func() { work() }\n"))

    def test_go_list_package_coverability_detection(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write(root / "a.go", 'package a\n// func in comment\nconst raw = `func in string`\ntype Handler func(int) error\n')
            write(root / "b.go", "package b\nfunc run() {}\n")
            payload = (
                json.dumps({"ImportPath": "mod/a", "Dir": str(root), "GoFiles": ["a.go"]})
                + "\n"
                + json.dumps({"ImportPath": "mod/b", "Dir": str(root), "GoFiles": ["b.go"]})
                + "\n"
            )
            packages = gate.parse_go_list(payload)
            self.assertEqual(
                packages,
                [gate.PackageInfo("mod/a", False), gate.PackageInfo("mod/b", True)],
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
