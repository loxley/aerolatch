# Quality gates

Aerolatch CI is designed to use only free GitHub features and CLI tools. There
are no paid coverage services, no Codecov/Coveralls integration, and no
repository secrets are needed for the zero-cost checks. The repository is public,
so GitHub rulesets and CodeQL code scanning are available without GitHub
Advanced Security; a private repository would require a paid GitHub plan for
CodeQL.

The required status checks are **CI passed**, **Analyze Go** (the CodeQL workflow
job), and **CodeQL** (the code-scanning analysis check). **CI passed** aggregates
the `quality`, `test`, `vulnerabilities` (security and static analysis), and
`snapshot` jobs. Pullfrog and Dependabot are separate existing integrations and
are not changed by the quality gate.

## Coverage baseline and ratchet

The measured cross-package baseline on `main` was **86.68%** statements
(3677/4242). `.github/coverage-baseline.json` records:

- enforced overall floor: **86.50%**
- ratchet increment: **0.5 percentage points**
- target band over time: **85–90%**
- changed-line minimum: **80%**
- new-package minimum: **80%**
- the existing package import paths (used to identify new packages)

Coverage is measured with:

```sh
go test -race -covermode=atomic -count=1 -timeout=5m \
  -coverpkg=./... -coverprofile=coverage.out ./...
```

`-coverpkg=./...` instruments cross-package execution and avoids a second test
run. Duplicate blocks from multiple test binaries are merged before statement
weighting so statements are counted once. `coverage.out` is uploaded with
`coverage.txt`, `coverage.html`, and `coverage-summary.txt`; the summary also
appears in the GitHub Actions job summary.

The baseline is a ratchet:

- CI compares the proposed baseline against the target branch's committed
  baseline and rejects lower floors, lower percentage minimums, lower ratchet
  increments, removal of packages that still exist in `go list ./...`, and
  addition of package paths not discovered by `go list ./...` (preventing a PR
  from pre-authorizing a future package).
- The overall floor never goes down.
- When current coverage reaches the next 0.5-point step above the floor, the gate
  asks for a reviewed baseline update. Update it with:
  ```sh
  python3 scripts/coverage_gate.py \
    --profile coverage.out \
    --baseline .github/coverage-baseline.json \
    --write-baseline
  ```
- `--write-baseline` admits new packages only if they already meet the 80%
  new-package minimum, updates the measured percentage and package list, and
  refuses to lower the floor or thresholds.
- CI never commits baseline changes automatically and workflows have no write
  permissions. Baseline updates are normal reviewed commits.

There is one documented narrow zizmor ignore in `.github/zizmor.yml`: `release.yml`
keeps `./.github/workflows/ci.yml` instead of GitHub's newer `$/...`
self-repository syntax because the pinned actionlint v1.7.12 does not parse
`$/` yet.

## Changed-line coverage

On pull requests, `scripts/coverage_gate.py` diffs the target base commit against
the checked-out merge commit and requires at least **80%** coverage of changed
coverable Go lines (test files are excluded). Changed lines are the added or
modified lines in the new file, including the new path of renamed files.
Deleted-only files and pure renames without content changes have no changed
lines to check.

Git-quoted paths (including non-ASCII filenames) are decoded, Git diff
generation disables path quoting and forces text diffs (`--text`, bypassing
`binary`/`-diff` attributes), and binary diff markers for production Go files
fail closed rather than silently reporting `n/a`. Changed build-constrained
files (platform suffixes or `//go:build`/`// +build` constraints with Go's
whitespace rules, etc.) that are absent from the active coverage profile fail
closed: platform-specific changes require coverage collected on that target
platform rather than being treated as non-coverable on Linux. Active files
selected by `go list` are recorded explicitly, so an active declaration-only
build-tagged file is not mistaken for an inactive platform file.

Go block coverage limitations:

- Coverage is statement-block based, not branch or condition based. A branch
  inside a covered block can still be unexecuted while the block counts as
  covered.
- A changed line is counted once and is covered when any intersecting executed
  block covers it. Overlapping blocks and duplicate profile entries do not count
  the line multiple times.
- A multiline block covers the full line range reported by Go, so changed lines
  inside a multiline statement inherit the block's executed status.
- Blank lines, comments, declarations without executable statements, and lines
  not present in any coverage block are not coverable changed lines.
- Generated and build-tag-selected code is only measured when it is instrumented
  in the profile.
- Pull requests that change no coverable Go lines report `n/a` and pass the
  changed-line check.
- Percentages are calculated from exact rational statement/line counts and
  compared against decimal thresholds without floating-point tolerance; display
  rounds half-up to two decimal places.

## New packages

`go list -json ./...` independently discovers all module packages and the active
build-constrained `GoFiles`/`CgoFiles` for each package. A discovered package
absent from the trusted baseline is a new package. New packages with coverable
code must reach **80%** statement coverage. A new coverable package missing from
the coverage profile is treated as 0% and fails rather than bypassing the gate.

Coverability is determined by the stdlib-only Go helper
`.github/scripts/coverability.go` (hidden `.github/scripts` is not part of
`go list ./...` or release binaries), using `go/parser`, `go/ast`, and `go/token`
against the active files selected by `go list`. A package is coverable when a
function declaration or function literal contains executable statements. This
matches Go coverage instrumentation behavior verified with `go test -covermode`:
function type declarations, inline struct/interface result types, fields,
comments, and strings are not coverable; empty function/literal bodies produce
no statements; a semicolon-only body is treated as an `EmptyStmt` statement;
multiline function literals and package-level `var f = func(...) { ... }`
literals with statements are coverable. A body containing only an empty nested
block (`{ {} }`) is treated conservatively as coverable because Go 1.24.2
historically emitted a one-statement coverage counter for it, while Go 1.27.x
may emit a zero-statement block; this avoids under-enforcing the new-package
minimum across observed toolchains. Parse errors, malformed helper output, and
missing files fail the gate safely.

## Static analysis and security

The `Security and static analysis` job runs in parallel with tests:

- **govulncheck v1.11.0** against the current Go vulnerability database.
- **staticcheck v0.8.2** for Go static analysis.
- **zizmor 1.33.1** for GitHub Actions security analysis of `.github/workflows`.
- **Gitleaks v8.30.1** CLI, pinned by release URL and SHA-256 checksum, for
  working-tree and full git-history secret scanning (`gitleaks dir` and
  `gitleaks git` with full checkout history, so a secret added and then removed
  in later PR commits is still detected).

The `quality` job also runs:

- `gofmt -l .`
- `go mod download`, `go mod verify`, `go mod tidy -diff`, and a clean
  `go.mod`/`go.sum` diff check
- `go vet ./...`
- ShellCheck 0.12.0 (via pinned `shellcheck-py==0.12.0.1`), which actionlint uses
  for inline workflow shell and which checks any repository `*.sh` files that
  exist. There are currently no `.sh` files; inline workflow shell is checked.
- `actionlint` v1.7.12
- mandatory Python coverage-gate unit tests
- mandatory unit tests, race detection, and cross-package coverage
- the PTY smoke suite

## CodeQL

`.github/workflows/codeql.yml` runs CodeQL v4.39.7 for Go with pinned action
SHAs and least-privilege job permissions (`contents: read`, `actions: read`,
`security-events: write`). CodeQL runs on pull requests, pushes to `main`,
manual dispatch, and a weekly schedule. It is not a substitute for tests and is
not assumed to mean "no findings".

The `protect-main` ruleset requires CodeQL analysis and merge protection for
high/critical code-scanning alerts where the public-repository ruleset supports
it. CodeQL analysis uploads SARIF to GitHub code scanning; findings remain
visible in the Security tab.

## Branch protection, ruleset, and ownership

- `protect-main` protects `main`, requires a pull request, disallows deleted or
  rewritten history, requires review-thread resolution, and requires the
  **CI passed**, **Analyze Go**, and **CodeQL** status checks.
- The ruleset code-scanning rule requires CodeQL results and blocks merges for
  high/critical security alerts (`security_alerts_threshold: high_or_higher`) and
  error-level code-scanning results (`alerts_threshold: errors`). A green CodeQL
  workflow alone is not treated as proof of zero findings; SARIF results are
  evaluated by the ruleset and remain visible in the Security tab.
- CODEOWNERS lists the repository maintainer for `.github/workflows`,
  `.github/coverage-baseline.json`, `.github/zizmor.yml`, `.github/CODEOWNERS`,
  `scripts/coverage_gate.py`, and `scripts/test_coverage_gate.py`.
- GitHub does not allow an author to approve their own pull request; because
  this repository currently has a single maintainer, required code-owner review
  is intentionally not enabled to avoid blocking legitimate maintainer merges.
  CODEOWNERS remains in place for review routing if additional maintainers are
  added and required owner review can be enabled then without weakening the
  existing protections.

## Local validation

Local validation should use a supported, patched Go toolchain at or above the
minimum declared in `go.mod` (currently Go 1.26.12). The CI minimum-version job
reads the `go.mod` file from the proposed revision and runs with
`GOTOOLCHAIN=local`; it verifies compatibility with that file's declared version
but does not independently enforce a trusted minimum if a pull request changes
the `go` or `toolchain` directive. The existing `govulncheck` step runs
source-mode analysis with the stable Linux toolchain; permanent cross-platform
source scans and release-binary vulnerability gates are not currently
configured. See [docs/releases.md](releases.md) for the toolchain policy.

Run the same checks locally from the repository root:

```sh
gofmt -l .
go mod download
go mod verify
go mod tidy -diff
go vet ./...
python3 -m unittest discover -s scripts -p 'test_*.py' -v
go test -race -covermode=atomic -count=1 -timeout=5m \
  -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out > coverage.txt
go tool cover -html=coverage.out -o coverage.html
python3 scripts/coverage_gate.py \
  --profile coverage.out \
  --baseline .github/coverage-baseline.json \
  --summary-file coverage-summary.txt
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 -color
go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
staticcheck ./...
go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
govulncheck ./...
```

ShellCheck and Python-based tools can be run in a temporary virtual environment:

```sh
python3 -m venv /tmp/aerolatch-tools
/tmp/aerolatch-tools/bin/pip install shellcheck-py==0.12.0.1 zizmor==1.33.1
PATH=/tmp/aerolatch-tools/bin:$PATH \
  go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 -color
/tmp/aerolatch-tools/bin/zizmor .github/workflows
```

Gitleaks (free CLI) can be run from the pinned release:

```sh
curl -fsSL -o /tmp/gitleaks.tar.gz \
  https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_linux_x64.tar.gz
echo "551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb  /tmp/gitleaks.tar.gz" | sha256sum --check --status
tar -xzf /tmp/gitleaks.tar.gz -C /tmp gitleaks
/tmp/gitleaks dir --no-banner --redact .
/tmp/gitleaks git --no-banner --redact .
```

For release validation, install GoReleaser **v2.20.6** and run:

```sh
goreleaser check
goreleaser release --snapshot --clean --skip=publish
(cd dist && sha256sum --check checksums.txt)
```
