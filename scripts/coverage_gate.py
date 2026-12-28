#!/usr/bin/env python3
"""Coverage gate for Aerolatch.

Enforces overall coverage, a 0.5 percentage-point ratchet, changed-line
coverage on pull requests, and a minimum for new packages containing
coverable code. Uses Go's block coverage profile directly so duplicate blocks,
statement weighting, multiline blocks, overlapping blocks, and renamed files
are handled consistently.

Only the Python standard library is required.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from collections import defaultdict
from dataclasses import dataclass
from decimal import Decimal, InvalidOperation, ROUND_FLOOR, ROUND_HALF_UP
from fractions import Fraction
from pathlib import Path
from typing import Iterable, Mapping

PROFILE_LINE = re.compile(
    r"^(?P<file>.+):(?P<start_line>\d+)\.(?P<start_col>\d+),"
    r"(?P<end_line>\d+)\.(?P<end_col>\d+) "
    r"(?P<num_stmt>\d+) (?P<count>\d+)$"
)
HUNK_HEADER = re.compile(r"^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@")
PLATFORM_FILENAME = re.compile(
    r"_(?:aix|android|darwin|dragonfly|freebsd|hurd|illumos|ios|js|linux|nacl|"
    r"netbsd|openbsd|plan9|solaris|wasip1|windows|386|amd64|amd64p32|arm|armbe|"
    r"arm64|arm64be|loong64|mips|mipsle|mips64|mips64le|mips64p32|mips64p32le|"
    r"ppc|ppc64|ppc64le|riscv|riscv64|s390|s390x|sparc|sparc64|wasm)(?:_test)?\.go$"
)
class GateError(Exception):
    """A malformed input or a rule violation."""


@dataclass(frozen=True)
class Block:
    file: str
    start_line: int
    start_col: int
    end_line: int
    end_col: int
    num_stmt: int
    count: int

    @property
    def key(self) -> tuple[str, int, int, int, int]:
        return (self.file, self.start_line, self.start_col, self.end_line, self.end_col)


@dataclass(frozen=True)
class PackageInfo:
    import_path: str
    coverable: bool


@dataclass(frozen=True)
class Baseline:
    schema: int
    measured_percent: Decimal | None
    overall_min_percent: Decimal
    ratchet_increment_percent: Decimal
    changed_line_min_percent: Decimal
    new_package_min_percent: Decimal
    target_min_percent: Decimal
    target_max_percent: Decimal
    packages: frozenset[str]

    def as_document(self) -> dict:
        document = {
            "schema": self.schema,
            "overall_min_percent": str(self.overall_min_percent),
            "ratchet_increment_percent": str(self.ratchet_increment_percent),
            "changed_line_min_percent": str(self.changed_line_min_percent),
            "new_package_min_percent": str(self.new_package_min_percent),
            "target_min_percent": str(self.target_min_percent),
            "target_max_percent": str(self.target_max_percent),
            "packages": sorted(self.packages),
        }
        if self.measured_percent is not None:
            document["measured_percent"] = str(self.measured_percent)
        return document


@dataclass(frozen=True)
class CoverageStats:
    covered_stmt: int
    total_stmt: int
    packages: Mapping[str, tuple[int, int]]  # package -> (covered, total)


@dataclass(frozen=True)
class ChangedLineStats:
    covered: int
    total: int
    uncovered: tuple[str, ...]

    @property
    def percent(self) -> Fraction | None:
        if self.total == 0:
            return None
        return Fraction(self.covered * 100, self.total)


@dataclass(frozen=True)
class GateResult:
    lines: list[str]
    violations: list[str]


def parse_decimal(value: object, field: str) -> Decimal:
    if isinstance(value, bool) or value is None or isinstance(value, float):
        raise GateError(f"{field} must be a decimal string or number")
    try:
        result = Decimal(str(value))
    except (InvalidOperation, ValueError) as error:
        raise GateError(f"{field} is not a valid number: {value!r}") from error
    if not result.is_finite():
        raise GateError(f"{field} must be finite")
    return result


def read_module(root: Path) -> str:
    try:
        lines = (root / "go.mod").read_text(encoding="utf-8").splitlines()
    except OSError as error:
        raise GateError(f"cannot read go.mod: {error}") from error
    for line in lines:
        stripped = line.strip()
        if stripped.startswith("module "):
            module = stripped[len("module ") :].strip()
            if module:
                return module
    raise GateError("go.mod has no module declaration")


def normalize_profile_path(path: str, module: str) -> str:
    path = path.replace(os.sep, "/")
    while path.startswith("./"):
        path = path[2:]
    prefix = module.rstrip("/") + "/"
    if path.startswith(prefix):
        return path[len(prefix) :]
    if path == module:
        return "main.go"
    return path


def parse_profile(path: Path, module: str) -> dict[tuple[str, int, int, int, int], Block]:
    try:
        content = path.read_text(encoding="utf-8")
    except OSError as error:
        raise GateError(f"cannot read coverage profile {path}: {error}") from error
    blocks: dict[tuple[str, int, int, int, int], Block] = {}
    mode: str | None = None
    for line_number, raw in enumerate(content.splitlines(), start=1):
        if not raw:
            continue
        if raw.startswith("mode:"):
            if mode is not None:
                raise GateError(f"coverage profile has multiple mode lines at line {line_number}")
            mode = raw[len("mode:") :].strip()
            if mode not in {"set", "count", "atomic"}:
                raise GateError(f"unsupported coverage mode {mode!r}")
            continue
        if mode is None:
            raise GateError("coverage profile is missing its mode line")
        match = PROFILE_LINE.match(raw)
        if not match:
            raise GateError(f"invalid coverage profile line {line_number}: {raw!r}")
        file_path = normalize_profile_path(match.group("file"), module)
        start_line = int(match.group("start_line"))
        start_col = int(match.group("start_col"))
        end_line = int(match.group("end_line"))
        end_col = int(match.group("end_col"))
        num_stmt = int(match.group("num_stmt"))
        count = int(match.group("count"))
        if end_line < start_line or (end_line == start_line and end_col < start_col):
            raise GateError(f"invalid coverage block range at line {line_number}")
        if num_stmt <= 0:
            continue
        key = (file_path, start_line, start_col, end_line, end_col)
        previous = blocks.get(key)
        if previous is not None:
            if previous.num_stmt != num_stmt:
                raise GateError(
                    f"duplicate coverage block has inconsistent statement count at line {line_number}"
                )
            # Multiple test binaries instrument the same packages. Counts are
            # additive for line coverage; statement weight is counted once.
            blocks[key] = Block(
                previous.file,
                previous.start_line,
                previous.start_col,
                previous.end_line,
                previous.end_col,
                previous.num_stmt,
                previous.count + count,
            )
        else:
            blocks[key] = Block(file_path, start_line, start_col, end_line, end_col, num_stmt, count)
    if mode is None:
        raise GateError("coverage profile is empty or missing its mode line")
    return blocks


def package_for_path(path: str, module: str) -> str:
    directory = path.rsplit("/", 1)[0] if "/" in path else ""
    if not directory or directory == ".":
        return module
    return module.rstrip("/") + "/" + directory


def summarize_blocks(blocks: Mapping[tuple[str, int, int, int, int], Block], module: str) -> CoverageStats:
    packages: dict[str, list[int]] = defaultdict(lambda: [0, 0])
    covered = total = 0
    for block in blocks.values():
        package = package_for_path(block.file, module)
        packages[package][1] += block.num_stmt
        total += block.num_stmt
        if block.count > 0:
            packages[package][0] += block.num_stmt
            covered += block.num_stmt
    return CoverageStats(
        covered_stmt=covered,
        total_stmt=total,
        packages={name: (values[0], values[1]) for name, values in sorted(packages.items())},
    )


@dataclass(frozen=True)
class ListedPackage:
    import_path: str
    files: tuple[Path, ...]


def parse_go_list(payload: str) -> list[ListedPackage]:
    decoder = json.JSONDecoder()
    index = 0
    packages: list[ListedPackage] = []
    length = len(payload)
    while index < length:
        while index < length and payload[index].isspace():
            index += 1
        if index >= length:
            break
        try:
            item, index = decoder.raw_decode(payload, index)
        except json.JSONDecodeError as error:
            raise GateError(f"invalid go list JSON: {error}") from error
        import_path = item.get("ImportPath")
        if not isinstance(import_path, str) or not import_path:
            raise GateError("go list package is missing ImportPath")
        directory = Path(item.get("Dir", ""))
        names = [name for name in item.get("GoFiles", []) if isinstance(name, str)]
        names += [name for name in item.get("CgoFiles", []) if isinstance(name, str)]
        packages.append(ListedPackage(import_path=import_path, files=tuple(directory / name for name in names)))
    return packages


def run_coverability_helper(packages: Iterable[ListedPackage]) -> dict[str, bool]:
    repo_root = Path(__file__).resolve().parent.parent
    helper = repo_root / ".github" / "scripts" / "coverability.go"
    if not helper.is_file():
        raise GateError(f"coverability helper is missing: {helper}")
    payload = {package.import_path: [str(path) for path in package.files] for package in packages}
    try:
        result = subprocess.run(
            ["go", "run", str(helper)],
            cwd=repo_root,
            input=json.dumps(payload),
            capture_output=True,
            text=True,
            check=False,
        )
    except OSError as error:
        raise GateError(f"cannot run coverability helper: {error}") from error
    if result.returncode != 0:
        raise GateError(f"coverability helper failed: {result.stderr.strip()}")
    try:
        decoded = json.loads(result.stdout)
    except json.JSONDecodeError as error:
        raise GateError(f"coverability helper returned invalid JSON: {error}") from error
    if not isinstance(decoded, dict) or set(decoded) != set(payload):
        raise GateError("coverability helper returned unexpected package keys")
    output: dict[str, bool] = {}
    for package, value in decoded.items():
        if not isinstance(value, bool):
            raise GateError(f"coverability helper returned non-boolean result for {package!r}")
        output[package] = value
    return output


def discover_packages_with_files(root: Path) -> tuple[list[PackageInfo], frozenset[str]]:
    try:
        result = subprocess.run(
            ["go", "list", "-json", "./..."],
            cwd=root,
            capture_output=True,
            text=True,
            check=False,
        )
    except OSError as error:
        raise GateError(f"cannot run go list: {error}") from error
    if result.returncode != 0:
        raise GateError(f"go list ./... failed: {result.stderr.strip()}")
    listed = parse_go_list(result.stdout)
    coverability = run_coverability_helper(listed)
    active_files: set[str] = set()
    resolved_root = root.resolve()
    for package in listed:
        for path in package.files:
            try:
                relative = path.resolve().relative_to(resolved_root).as_posix()
            except ValueError:
                continue
            active_files.add(relative)
    return (
        [
            PackageInfo(import_path=package.import_path, coverable=coverability[package.import_path])
            for package in listed
        ],
        frozenset(active_files),
    )


def discover_packages(root: Path) -> list[PackageInfo]:
    packages, _ = discover_packages_with_files(root)
    return packages


def load_baseline(path: Path) -> Baseline:
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as error:
        raise GateError(f"cannot read baseline {path}: {error}") from error
    try:
        raw = json.loads(text)
    except json.JSONDecodeError as error:
        raise GateError(f"baseline {path} is not valid JSON: {error}") from error
    if not isinstance(raw, dict):
        raise GateError("baseline must be a JSON object")
    schema = raw.get("schema")
    if schema != 1:
        raise GateError(f"unsupported coverage baseline schema {schema!r}; expected 1")
    overall_min = parse_decimal(raw.get("overall_min_percent"), "overall_min_percent")
    ratchet = parse_decimal(raw.get("ratchet_increment_percent"), "ratchet_increment_percent")
    changed_min = parse_decimal(raw.get("changed_line_min_percent"), "changed_line_min_percent")
    new_min = parse_decimal(raw.get("new_package_min_percent"), "new_package_min_percent")
    target_min = parse_decimal(raw.get("target_min_percent"), "target_min_percent")
    target_max = parse_decimal(raw.get("target_max_percent"), "target_max_percent")
    measured_raw = raw.get("measured_percent")
    measured = parse_decimal(measured_raw, "measured_percent") if measured_raw is not None else None
    if not (Decimal("0") <= overall_min <= Decimal("100")):
        raise GateError("overall_min_percent must be between 0 and 100")
    if ratchet <= 0 or ratchet > Decimal("100"):
        raise GateError("ratchet_increment_percent must be greater than zero")
    if changed_min < Decimal("80"):
        raise GateError("changed_line_min_percent must be at least 80")
    if new_min < Decimal("80"):
        raise GateError("new_package_min_percent must be at least 80")
    if target_min < Decimal("85") or target_max > Decimal("90") or target_min > target_max:
        raise GateError("coverage target must stay within 85–90 percent")
    if measured is not None and not (Decimal("0") <= measured <= Decimal("100")):
        raise GateError("measured_percent must be between 0 and 100")
    ratio = overall_min / ratchet
    if ratio != ratio.to_integral_value():
        raise GateError("overall_min_percent must align to ratchet_increment_percent steps")
    packages = raw.get("packages")
    if not isinstance(packages, list) or not packages or not all(isinstance(p, str) and p for p in packages):
        raise GateError("packages must be a non-empty list of package import paths")
    if len(set(packages)) != len(packages):
        raise GateError("packages must not contain duplicates")
    return Baseline(
        schema=schema,
        measured_percent=measured,
        overall_min_percent=overall_min,
        ratchet_increment_percent=ratchet,
        changed_line_min_percent=changed_min,
        new_package_min_percent=new_min,
        target_min_percent=target_min,
        target_max_percent=target_max,
        packages=frozenset(packages),
    )


def check_baseline_proposal(
    proposed: Baseline,
    base: Baseline | None,
    discovered: Iterable[PackageInfo],
) -> list[str]:
    violations: list[str] = []
    if base is None:
        return violations
    comparisons = [
        ("overall_min_percent", base.overall_min_percent, proposed.overall_min_percent),
        ("changed_line_min_percent", base.changed_line_min_percent, proposed.changed_line_min_percent),
        ("new_package_min_percent", base.new_package_min_percent, proposed.new_package_min_percent),
        ("ratchet_increment_percent", base.ratchet_increment_percent, proposed.ratchet_increment_percent),
    ]
    for name, old, new in comparisons:
        if new < old:
            violations.append(
                f"proposed baseline reduces {name}: {old} -> {new}; reductions are forbidden"
            )
    discovered_paths = {info.import_path for info in discovered}
    for package in sorted(base.packages - proposed.packages):
        if package in discovered_paths:
            violations.append(
                f"proposed baseline removes existing package {package!r}; exclusions are forbidden"
            )
    for package in sorted(proposed.packages - base.packages):
        if package not in discovered_paths:
            violations.append(
                f"proposed baseline adds unknown package {package!r} not discovered by go list"
            )
    return violations


def decode_git_quoted_path(raw: str) -> str:
    """Decode Git's C-style quoted path (core.quotePath=true) strictly."""
    if not raw.startswith('"'):
        return raw
    if len(raw) < 2 or not raw.endswith('"'):
        raise GateError(f"unterminated quoted path in diff header: {raw!r}")
    inner = raw[1:-1]
    decoded = bytearray()
    index = 0
    simple = {
        "a": 7, "b": 8, "t": 9, "n": 10, "v": 11, "f": 12, "r": 13,
        '"': 34, "\\": 92,
    }
    while index < len(inner):
        char = inner[index]
        if char != "\\":
            decoded.extend(char.encode("utf-8"))
            index += 1
            continue
        index += 1
        if index >= len(inner):
            raise GateError(f"unterminated escape in quoted path: {raw!r}")
        escaped = inner[index]
        if escaped in simple:
            decoded.append(simple[escaped])
            index += 1
            continue
        if escaped in "0123":
            octal = ""
            while index < len(inner) and len(octal) < 3 and inner[index] in "01234567":
                octal += inner[index]
                index += 1
            value = int(octal, 8)
            if value > 255:
                raise GateError(f"invalid octal escape in quoted path: {raw!r}")
            decoded.append(value)
            continue
        raise GateError(f"unsupported escape \\{escaped} in quoted path: {raw!r}")
    try:
        return decoded.decode("utf-8")
    except UnicodeDecodeError as error:
        raise GateError(f"quoted path is not valid UTF-8: {raw!r}") from error


def parse_path(raw: str) -> str | None:
    raw = raw.rstrip("\r\n")
    if "\t" in raw:
        raw = raw.split("\t", 1)[0]
    raw = decode_git_quoted_path(raw)
    if raw == "/dev/null":
        return None
    if raw.startswith(("a/", "b/")):
        raw = raw[2:]
    return raw


def diff_header_new_path(line: str) -> str | None:
    rest = line[len("diff --git ") :].strip()
    if rest.startswith('"'):
        tokens: list[str] = []
        index = 0
        while index < len(rest) and len(tokens) < 2:
            while index < len(rest) and rest[index].isspace():
                index += 1
            if index >= len(rest):
                break
            if rest[index] == '"':
                start = index
                index += 1
                while index < len(rest):
                    if rest[index] == "\\":
                        index += 2
                        continue
                    if rest[index] == '"':
                        index += 1
                        break
                    index += 1
                tokens.append(rest[start:index])
            else:
                start = index
                while index < len(rest) and not rest[index].isspace():
                    index += 1
                tokens.append(rest[start:index])
        if len(tokens) != 2:
            raise GateError(f"malformed quoted diff header: {line!r}")
        return parse_path(tokens[1])
    marker = " b/"
    boundary = rest.rfind(marker)
    if boundary < 0:
        return None
    return parse_path(rest[boundary + 1 :])


def parse_unified_diff(diff_text: str) -> dict[str, set[int]]:
    """Return added/modified new-file line numbers for added/modified lines."""
    changed: dict[str, set[int]] = defaultdict(set)
    current_file: str | None = None
    diff_file: str | None = None
    new_line: int | None = None
    in_hunk = False

    for line in diff_text.splitlines():
        if line.startswith("diff --git "):
            current_file = None
            diff_file = diff_header_new_path(line)
            new_line = None
            in_hunk = False
            continue
        if line.startswith(("Binary files ", "GIT binary patch")):
            if diff_file and diff_file.endswith(".go") and not diff_file.endswith("_test.go"):
                raise GateError(
                    f"binary diff for production Go file {diff_file!r}; supply a text diff"
                )
            continue
        if not in_hunk and line.startswith("+++ "):
            current_file = parse_path(line[4:])
            new_line = None
            continue
        if not in_hunk and line.startswith("--- "):
            continue
        if line.startswith("@@ "):
            match = HUNK_HEADER.match(line)
            if not match or current_file is None:
                in_hunk = False
                new_line = None
                continue
            new_line = int(match.group(1))
            in_hunk = True
            continue
        if not in_hunk or current_file is None or new_line is None:
            continue
        if line.startswith("\\"):
            continue
        if line.startswith("+"):
            if current_file.endswith(".go") and not current_file.endswith("_test.go"):
                changed[current_file].add(new_line)
            new_line += 1
        elif line.startswith(" "):
            new_line += 1
        elif line.startswith("-"):
            continue
        else:
            in_hunk = False
            new_line = None
    return dict(changed)


def file_has_build_constraint(path: str, root: Path | None) -> bool:
    if PLATFORM_FILENAME.search(Path(path).name):
        return True
    if root is None:
        return False
    try:
        lines = (root / path).read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError as error:
        raise GateError(f"cannot inspect changed build-constrained file {path}: {error}") from error
    for line in lines:
        stripped = line.strip()
        if re.match(r"^//go:build\s", stripped) or re.match(r"^// \+build\s", stripped):
            return True
        if stripped and not stripped.startswith("//") and not stripped.startswith("/*"):
            break
    return False


def changed_line_coverage(
    blocks: Mapping[tuple[str, int, int, int, int], Block],
    changed_lines: Mapping[str, set[int]],
) -> ChangedLineStats:
    blocks_by_file: dict[str, list[Block]] = defaultdict(list)
    for block in blocks.values():
        blocks_by_file[block.file].append(block)
    covered = total = 0
    uncovered: list[str] = []
    for path in sorted(changed_lines):
        lines = changed_lines[path]
        if not lines:
            continue
        line_states: dict[int, list[bool]] = defaultdict(list)
        for block in blocks_by_file.get(path, []):
            if block.num_stmt <= 0:
                continue
            for line in range(block.start_line, block.end_line + 1):
                line_states[line].append(block.count > 0)
        for line in sorted(lines):
            states = line_states.get(line)
            if not states:
                continue
            total += 1
            if any(states):
                covered += 1
            else:
                uncovered.append(f"{path}:{line}")
    return ChangedLineStats(covered=covered, total=total, uncovered=tuple(uncovered))


def format_percent(covered: int, total: int) -> str:
    if total == 0:
        return "n/a"
    value = (Decimal(covered * 100) / Decimal(total)).quantize(Decimal("0.01"), rounding=ROUND_HALF_UP)
    return f"{value:.2f}%"


def format_decimal(value: Decimal) -> str:
    quantized = value.quantize(Decimal("0.01"), rounding=ROUND_HALF_UP)
    return f"{quantized:.2f}%"


def meets_threshold(covered: int, total: int, threshold: Decimal) -> bool:
    if total == 0:
        return False
    return Fraction(covered, total) * 100 >= Fraction(threshold)


def floor_to_increment(value: Decimal, increment: Decimal) -> Decimal:
    return (value / increment).to_integral_value(rounding=ROUND_FLOOR) * increment


def changed_percent_decimal(covered: int, total: int) -> Decimal:
    if total == 0:
        return Decimal("0")
    return (Decimal(covered * 100) / Decimal(total)).quantize(Decimal("0.0001"), rounding=ROUND_HALF_UP)


def make_baseline(
    stats: CoverageStats,
    packages: Iterable[PackageInfo],
    previous: Baseline | None,
) -> Baseline:
    if stats.total_stmt == 0:
        raise GateError("coverage profile contains no statements")
    current_percent = Decimal(stats.covered_stmt * 100) / Decimal(stats.total_stmt)
    if previous is not None:
        previous_percent = Fraction(stats.covered_stmt, stats.total_stmt) * 100
        if previous_percent < Fraction(previous.overall_min_percent):
            raise GateError("current coverage is below the existing baseline; refusing to lower it")
        ratchet = previous.ratchet_increment_percent
        changed_min = previous.changed_line_min_percent
        new_min = previous.new_package_min_percent
        target_min = previous.target_min_percent
        target_max = previous.target_max_percent
        old_floor = previous.overall_min_percent
    else:
        ratchet = Decimal("0.5")
        changed_min = Decimal("80")
        new_min = Decimal("80")
        target_min = Decimal("85")
        target_max = Decimal("90")
        old_floor = Decimal("0")
    new_floor = max(old_floor, floor_to_increment(current_percent, ratchet))
    if new_floor > current_percent:
        new_floor = old_floor
    measured = current_percent.quantize(Decimal("0.01"), rounding=ROUND_HALF_UP)
    return Baseline(
        schema=1,
        measured_percent=measured,
        overall_min_percent=new_floor,
        ratchet_increment_percent=ratchet,
        changed_line_min_percent=changed_min,
        new_package_min_percent=new_min,
        target_min_percent=target_min,
        target_max_percent=target_max,
        packages=frozenset(info.import_path for info in packages),
    )


def evaluate_gate(
    stats: CoverageStats,
    blocks: Mapping[tuple[str, int, int, int, int], Block],
    baseline: Baseline,
    base_baseline: Baseline | None,
    discovered: list[PackageInfo],
    changed_lines: Mapping[str, set[int]] | None,
    root: Path | None = None,
    active_files: frozenset[str] | None = None,
) -> GateResult:
    lines: list[str] = []
    violations: list[str] = []
    violations.extend(check_baseline_proposal(baseline, base_baseline, discovered))
    if stats.total_stmt == 0:
        violations.append("coverage profile contains no coverable statements")
        overall_ok = False
    else:
        overall_ok = meets_threshold(stats.covered_stmt, stats.total_stmt, baseline.overall_min_percent)
        current_percent = Fraction(stats.covered_stmt, stats.total_stmt) * 100
        if not overall_ok:
            violations.append(
                f"overall coverage {format_percent(stats.covered_stmt, stats.total_stmt)} "
                f"is below floor {format_decimal(baseline.overall_min_percent)}"
            )
        pending_floor = baseline.overall_min_percent + baseline.ratchet_increment_percent
        if current_percent >= Fraction(pending_floor):
            violations.append(
                f"coverage {format_percent(stats.covered_stmt, stats.total_stmt)} reached the next "
                f"{baseline.ratchet_increment_percent}pp ratchet step ({format_decimal(pending_floor)}); "
                "run `python3 scripts/coverage_gate.py --profile coverage.out --baseline "
                ".github/coverage-baseline.json --write-baseline` and commit the reviewed baseline update"
            )

    lines.append("# Coverage gate")
    lines.append("")
    lines.append(
        f"- Overall statements: {stats.covered_stmt}/{stats.total_stmt} "
        f"({format_percent(stats.covered_stmt, stats.total_stmt)}) — floor "
        f"{format_decimal(baseline.overall_min_percent)} "
        f"[{'PASS' if overall_ok and stats.total_stmt else 'FAIL'}]"
    )
    lines.append(
        f"- Target band: {format_decimal(baseline.target_min_percent)}–"
        f"{format_decimal(baseline.target_max_percent)}; ratchet increment "
        f"{baseline.ratchet_increment_percent}pp"
    )

    if changed_lines is None:
        lines.append("- Changed-line coverage: not evaluated (no pull-request diff supplied)")
        changed_ok = True
        changed_stats = None
    else:
        changed_stats = changed_line_coverage(blocks, changed_lines)
        covered_paths = {block.file for block in blocks.values()}
        missing_platform = [
            path
            for path, changed in sorted(changed_lines.items())
            if changed
            and path not in covered_paths
            and (active_files is None or path not in active_files)
            and file_has_build_constraint(path, root)
        ]
        if changed_stats.total == 0 and not missing_platform:
            changed_ok = True
            lines.append("- Changed-line coverage: n/a (no coverable changed lines)")
        else:
            changed_ok = changed_stats.total > 0 and meets_threshold(
                changed_stats.covered, changed_stats.total, baseline.changed_line_min_percent
            )
            lines.append(
                f"- Changed-line coverage: {changed_stats.covered}/{changed_stats.total} "
                f"({format_percent(changed_stats.covered, changed_stats.total)}) — minimum "
                f"{format_decimal(baseline.changed_line_min_percent)} "
                f"[{'PASS' if changed_ok else 'FAIL'}]"
            )
            if changed_stats.total > 0 and not changed_ok:
                violations.append(
                    f"changed-line coverage {format_percent(changed_stats.covered, changed_stats.total)} "
                    f"is below minimum {format_decimal(baseline.changed_line_min_percent)}"
                )
            if changed_stats.uncovered:
                preview = ", ".join(changed_stats.uncovered[:20])
                if len(changed_stats.uncovered) > 20:
                    preview += f", … (+{len(changed_stats.uncovered) - 20} more)"
                lines.append(f"- Uncovered changed lines: {preview}")
            if missing_platform:
                changed_ok = False
                lines.append(
                    "- Build-constrained changed files not covered by the active profile: "
                    + ", ".join(missing_platform)
                )
                violations.append(
                    "changed build-constrained file(s) not present in the active coverage "
                    "profile: " + ", ".join(missing_platform)
                    + "; collect coverage on the target platform or avoid uncovered platform-only changes"
                )

    new_packages: list[str] = []
    package_stats: dict[str, tuple[int, int]] = dict(stats.packages)
    # On a pull request, identify new packages against the target branch's
    # trusted baseline. Otherwise a PR could add a deficient package to its
    # own baseline file and skip the new-package minimum.
    trusted_packages = base_baseline.packages if base_baseline is not None else baseline.packages
    for info in sorted(discovered, key=lambda item: item.import_path):
        if info.import_path in trusted_packages:
            continue
        covered, total = package_stats.get(info.import_path, (0, 0))
        if total == 0 and not info.coverable:
            continue
        new_packages.append(info.import_path)
        if total == 0:
            violations.append(
                f"new package {info.import_path!r} contains coverable code but has no coverage blocks"
            )
        elif not meets_threshold(covered, total, baseline.new_package_min_percent):
            violations.append(
                f"new package {info.import_path!r} coverage {format_percent(covered, total)} "
                f"is below minimum {format_decimal(baseline.new_package_min_percent)}"
            )
    if new_packages:
        lines.append(
            f"- New package minimum ({format_decimal(baseline.new_package_min_percent)}): "
            + "; ".join(
                f"{name} {format_percent(*package_stats.get(name, (0, 0)))}" for name in new_packages
            )
        )
    else:
        lines.append("- New package minimum: no new coverable packages discovered")

    lines.append("")
    lines.append("| Package | Covered statements | Total statements | Coverage |")
    lines.append("|---|---:|---:|---:|")
    for package, (covered, total) in sorted(package_stats.items()):
        lines.append(f"| `{package}` | {covered} | {total} | {format_percent(covered, total)} |")
    lines.append("")
    if violations:
        lines.append("## Violations")
        for violation in violations:
            lines.append(f"- {violation}")
    else:
        lines.append("All coverage gates passed.")
    return GateResult(lines=lines, violations=violations)


def write_summary(lines: list[str], summary_file: Path | None, github_summary: Path | None) -> None:
    text = "\n".join(lines) + "\n"
    if summary_file is not None:
        summary_file.write_text(text, encoding="utf-8")
    if github_summary is not None:
        with github_summary.open("a", encoding="utf-8") as handle:
            handle.write(text)


def write_baseline_file(path: Path, baseline: Baseline) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(baseline.as_document(), indent=2) + "\n", encoding="utf-8")


def filter_non_go_diff(diff_text: str) -> str:
    """Drop Go sections from a normal (non-force-text) git diff."""
    kept: list[str] = []
    skip_section = False
    for line in diff_text.splitlines(keepends=True):
        if line.startswith("diff --git "):
            new_path = diff_header_new_path(line.rstrip("\r\n"))
            skip_section = bool(new_path and new_path.endswith(".go"))
        if not skip_section:
            kept.append(line)
    return "".join(kept)


def run_git_diff(root: Path, base: str) -> str:
    """Return a UTF-8 diff, force-texting Go paths and keeping binaries safe."""
    common = [
        "git", "-c", "core.quotePath=false", "diff",
        "--no-ext-diff", "--no-textconv",
        "--unified=0", "--no-color", "--find-renames",
    ]

    def run(force_text: bool, pathspecs: list[str] | None = None) -> bytes:
        arguments = [*common]
        if force_text:
            arguments.append("--text")
        arguments.extend([base, "HEAD", "--", *(pathspecs or [])])
        result = subprocess.run(arguments, cwd=root, capture_output=True, check=False)
        if result.returncode != 0:
            stderr = result.stderr.decode("utf-8", errors="replace").strip()
            raise GateError(f"git diff {base}..HEAD failed: {stderr}")
        return result.stdout

    # Force text only for Go paths so coverage-relevant files cannot hide behind
    # binary attributes or NUL content. Non-UTF-8 Go diff content fails closed.
    forced_go = run(True, ["*.go"])
    try:
        forced_go_text = forced_go.decode("utf-8")
    except UnicodeDecodeError as error:
        raise GateError(
            f"git diff {base}..HEAD produced non-UTF-8 content for Go paths: {error}"
        ) from error

    normal = run(False)
    normal_text = normal.decode("utf-8", errors="surrogateescape")
    return forced_go_text + filter_non_go_diff(normal_text)


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--profile", required=True, type=Path, help="Go coverage profile")
    parser.add_argument("--baseline", required=True, type=Path, help="baseline JSON")
    parser.add_argument("--base-baseline", type=Path, help="target-branch baseline JSON to compare")
    parser.add_argument("--diff-base", help="git revision to diff against HEAD for changed-line coverage")
    parser.add_argument("--diff-file", type=Path, help="unified diff file for changed-line coverage")
    parser.add_argument("--write-baseline", action="store_true", help="write an updated baseline")
    parser.add_argument("--summary-file", type=Path, help="write text summary to this path")
    parser.add_argument(
        "--github-summary", type=Path, help="append Markdown summary (defaults to GITHUB_STEP_SUMMARY)"
    )
    parser.add_argument("--module", help="Go module path (defaults to go.mod)")
    parser.add_argument("--repo-root", type=Path, default=Path("."), help="repository root")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    root = args.repo_root.resolve()
    try:
        if args.diff_base and args.diff_file:
            raise GateError("supply only one of --diff-base or --diff-file")
        module = args.module or read_module(root)
        blocks = parse_profile(args.profile, module)
        stats = summarize_blocks(blocks, module)
        discovered, active_files = discover_packages_with_files(root)
        base_baseline = load_baseline(args.base_baseline) if args.base_baseline else None
        github_summary = args.github_summary
        if github_summary is None:
            env_summary = os.environ.get("GITHUB_STEP_SUMMARY")
            if env_summary:
                github_summary = Path(env_summary)

        if args.write_baseline:
            previous = load_baseline(args.baseline) if args.baseline.exists() else None
            if base_baseline is not None:
                # Base comparison protects against lowering thresholds while updating.
                provisional = make_baseline(stats, discovered, previous)
                proposal_errors = check_baseline_proposal(provisional, base_baseline, discovered)
                if proposal_errors:
                    raise GateError("; ".join(proposal_errors))
            baseline = make_baseline(stats, discovered, previous)
            # New packages must already satisfy the new-package floor before
            # being admitted into the baseline.
            if previous is not None:
                package_stats = stats.packages
                trusted_packages = (
                    base_baseline.packages if base_baseline is not None else previous.packages
                )
                for info in discovered:
                    if info.import_path in trusted_packages:
                        continue
                    covered, total = package_stats.get(info.import_path, (0, 0))
                    if total == 0 and not info.coverable:
                        continue
                    if not meets_threshold(covered, total, baseline.new_package_min_percent):
                        raise GateError(
                            f"new package {info.import_path!r} coverage {format_percent(covered, total)} "
                            f"is below minimum {format_decimal(baseline.new_package_min_percent)}"
                        )
            write_baseline_file(args.baseline, baseline)
            lines = [
                "# Coverage baseline updated",
                "",
                f"- Overall statements: {stats.covered_stmt}/{stats.total_stmt} "
                f"({format_percent(stats.covered_stmt, stats.total_stmt)})",
                f"- Enforced floor: {format_decimal(baseline.overall_min_percent)}",
                f"- Ratchet increment: {baseline.ratchet_increment_percent}pp",
                f"- Baseline: `{args.baseline}`",
            ]
            write_summary(lines, args.summary_file, github_summary)
            print("\n".join(lines))
            return 0

        baseline = load_baseline(args.baseline)
        changed_lines: dict[str, set[int]] | None = None
        if args.diff_base:
            changed_lines = parse_unified_diff(run_git_diff(root, args.diff_base))
        elif args.diff_file:
            try:
                changed_lines = parse_unified_diff(args.diff_file.read_text(encoding="utf-8"))
            except OSError as error:
                raise GateError(f"cannot read diff file {args.diff_file}: {error}") from error
        result = evaluate_gate(
            stats, blocks, baseline, base_baseline, discovered, changed_lines, root, active_files
        )
        write_summary(result.lines, args.summary_file, github_summary)
        print("\n".join(result.lines))
        return 1 if result.violations else 0
    except GateError as error:
        print(f"coverage gate: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
