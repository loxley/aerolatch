# Quality gates

Aerolatch CI is designed to use only free GitHub features and CLI tools. There
are no paid coverage services, no Codecov/Coveralls integration, and no
repository secrets are needed for the zero-cost checks. The repository is public,
so GitHub rulesets and CodeQL code scanning are available without GitHub
Advanced Security; a private repository would require a paid GitHub plan for
CodeQL.

The required status checks are **CI passed**, **Analyze Go** (the CodeQL workflow
job), and **CodeQL** (the code-scanning analysis check). **CI passed** aggregates
the `quality`, `test` (stable Linux/macOS/Windows matrix), `test-minimum`,
`vulnerabilities` (security and static analysis), `snapshot`, `go-policy`, and
`go-policy-approval` results. It runs with `always()` and fails closed on any
failed, cancelled or unexpectedly skipped required job, missing or malformed
policy outputs, or authorization binding mismatch. Pullfrog and Dependabot are
separate existing integrations and are not changed by the quality gate.

The required stable macOS test job currently runs on `macos-26-intel` for all CI
events. A separate scheduled/manual `macos-26` arm64 observation workflow is
non-blocking: it is not part of `CI passed`, the required checks, or release
preflight, and can be delayed or cancelled by arm64 capacity. Native Apple
Silicon (`darwin/arm64`) required runtime CI is temporarily not exercised;
`darwin/arm64` remains built and release-validated. Restoring required arm64 CI
requires a protected workflow change.

Eligible documentation-only pull requests use a narrow CI fast path. The
trusted-base `scripts/go_version_gate.py` classifier sets `docs_only=true` only
for a non-bot actor with exact PR base/merge ancestry and plain `100644`
content modifications of existing `README.md`, `CONTRIBUTING.md`, `AGENTS.md`,
`SECURITY.md`, or flat `docs/*.md` files. Additions, deletions, renames, copies,
mode/type changes, mixed or protected paths, empty diffs, and ambiguous or
missing history keep full CI. On the fast path `go-policy` still verifies
policy, runs `git diff --check`, and runs the pinned Gitleaks checks; the five
heavy jobs are skipped and `CI passed` requires those exact skipped results.
Scheduled, manual, reusable, bot, and main push runs remain full; main pushes do
so because release preflight requires all ten CI jobs successful. Old-base
outputs without `docs_only` remain full-only, and the new aggregate fails
closed on missing or malformed `docs_only`.

## Coverage baseline and ratchet

The measured cross-package baseline on `main` was **90.04%** statements
(5055/5614). `.github/coverage-baseline.json` records:

- enforced overall floor: **90.00%**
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
- CI never commits baseline changes automatically and CI workflows are
  read-only; the protected manual release-publication workflow is described
  separately below. Baseline updates are normal reviewed commits.

There is one documented narrow zizmor rule ignore in `.github/zizmor.yml`:
`release.yml` keeps `./.github/workflows/ci.yml` instead of GitHub's newer
`$/...` self-repository syntax because the pinned actionlint v1.7.12 does not
parse `$/` yet.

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

## Go version policy and authorization

The authoritative detailed policy, trusted extraction and integrity behavior,
permanent no-fallback behavior, event allowlist, manual authorization procedure,
CLI/output compatibility rules and limitations are in
[CI and releases](releases.md#go-version-policy-enforcement). In summary:

- On pull requests, `go-policy` reads the trusted target branch's `go.mod` from
  the exact base SHA (`github.event.pull_request.base.sha`), verifies
  checked-out `HEAD` equals the tested merge SHA (`github.sha`), strictly parses
  both files with a local offline Go parser environment, rejects malformed
  versions and every `toolchain` directive, and detects version differences and
  protected enforcement-path changes. Missing, malformed or inaccessible
  trusted base data fails closed.
- For pull request enforcement, `go-policy`, `test-minimum` and `passed` extract
  `scripts/go_version_gate.py` from the exact trusted base commit after
  checking its regular `100644` blob mode, Git blob hash and syntax, then run it
  with `python3 -I -B` from a unique permissions-restricted `$RUNNER_TEMP`
  directory that is cleaned up on exit. The trusted base implementation is
  authoritative for policy evaluation, protected-path detection, actual
  toolchain verification, CI aggregation and binding validation; the workspace
  script is never overwritten. A concise stderr extraction audit line is emitted
  only after all trusted extraction, mode, integrity and syntax checks succeed,
  without exposing script contents, secrets or temporary paths.
- There is no bootstrap or proposed-script fallback. Missing, invalid or
  inaccessible trusted base script data fails closed on every pull request, and
  the PR-checkout script is never executed for `pull_request` events. The
  initial QA-GO-01C PR #27 temporarily used a narrow one-time bootstrap exception,
  which has been removed.
- A shared explicit event validation helper allows only `pull_request`, `push`,
  `schedule`, `workflow_dispatch` and `workflow_call`, rejecting empty, unknown
  events and `pull_request_target`. The shell extraction allowlist and workflow
  triggers must stay synchronized with the Python allowlist and reviewed
  together. Non-PR events validate the current commit's `go.mod` and select its
  exact minimum without environment approval.
- Any version change or change to a protected enforcement path
  (`.github/release-footer.md.tmpl`, `.github/workflows/ci.yml`,
  `.github/workflows/codeql.yml`, `.github/workflows/release.yml`,
  `.github/workflows/release-publish.yml`, `.goreleaser.yaml`,
  `scripts/go_version_gate.py`, `scripts/release_security.py`,
  `scripts/test_go_version_gate.py`, and
  `scripts/test_release_security.py`) requires explicit maintainer environment
  authorization through `go-policy-change`. Protected release workflow, release
  configuration, and future release security script/test paths require
  authorization because they control or will control release building,
  publication, scanning, and enforcement; Dependabot updates to protected
  release workflows may therefore require manual environment authorization.
  `go-policy-approval` runs with `deployment: false`, `permissions: {}`, no
  checkout, no Go, no dependencies, no secrets and no network/API calls, and
  binds the base/head/merge SHAs, proposed version, approval reasons, protected
  paths, run ID and run attempt. Maintainers must verify the environment
  configuration manually: drift is not automatically fail-closed, and
  single-maintainer self-approval is not independent dual control. New PR
  commits require fresh evaluation and authorization; do not assume reruns
  request fresh human approval or use partial reruns to recover a binding
  mismatch.
- `test-minimum` installs the exact validated minimum version and asserts
  `GOTOOLCHAIN=local` and actual `GOVERSION` equality using the trusted base
  gate implementation before tests and CLI build smoke checks. `CI passed`
  preserves its required-check name and fails closed on missing/malformed
  outputs, unexpected skips, failed/cancelled jobs, unexpected approval states
  and binding mismatches. Eligible pull requests emit trusted `docs_only`; the
  classifier and aggregator enforce the allowed event, non-bot actor, exact
  base/merge bindings, and exact expected job results. Missing or malformed
  `docs_only` never authorizes a skip; old-base compatibility ends after merge.
- The gate script's CLI commands, flags, output keys, allowlists and binding
  fields are CI interfaces; future changes must preserve them or update every
  workflow consumer, test and document together (see `releases.md`).
- PR-controlled workflow logic is not independently trusted or tamper-proof;
  maintainer review and explicit merge authorization remain required.
  The QA-GO-01E.2 expansion added the release policy surfaces to the original
  four protected paths, and QA-REL-01B adds the release footer template, for ten
  protected paths total. The pull request that implements this expansion is
  evaluated by the original trusted base policy on `main`, which recognizes
  only the original four paths; expanded workflow allowlists remain compatible
  with valid outputs from that original policy. The expanded ten-path policy
  became authoritative after that pull request merged. The QA-GO-01E.3B
  validation workflow, QA-GO-01E.3C publication scaffold and QA-GO-01E.6
  protected manual activation are implemented under this policy. Publication is
  manual-dispatch only from `main` with `release-publish` environment approval
  and committed activation and environment-identity guards; the legacy
  `release.yml` workflow is disabled in repository settings, the
  `release-tag-immutability` ruleset is active, and
  historical release eligibility remains a documented limitation.

Run the policy gate unit tests locally (offline fixtures using the local Go
parser and isolated shell fixtures for trusted extraction, no-fallback rejection
and audit-log validation; no repository settings or network required):

```sh
python3 -m unittest -v scripts/test_go_version_gate.py
```

## Static analysis and security

The `Security and static analysis` job runs in parallel with tests and remains mandatory through `CI passed`:

- **govulncheck v1.11.0** against the live Go vulnerability database for all six GoReleaser release targets in deterministic order: `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`, `windows/arm64`. The Linux runner executes the scanner in source mode for each target with `GOOS`/`GOARCH`, `CGO_ENABLED=0`, `GOTOOLCHAIN=local`, `GOFLAGS=""`, `GOENV=off`, `GOWORK=off`, no release build tags, and exact invocation `govulncheck -mode=source -scan=symbol -format=json ./...`. This matches release CGO/tag configuration but is cross-target source analysis, not native execution or binary validation.
  - **Release matrix drift protection.** The inline orchestrator validates the constrained single-build `.goreleaser.yaml` shape (core fields, block-list indentation, `goos`, `goarch`, `CGO_ENABLED=0`, flags, ldflags) and compares it with the scanner matrix. Unknown keys, build tags, exclusions/overrides, extra builds, inline/ambiguous values, GoOS/GoArch additions/removals, or CGO changes fail closed. Updating the release matrix therefore requires an intentional update to the orchestrator matrix/validator and its regression tests; no partial YAML parsing silently accepts unsupported configuration.
  - **JSON validation and finding policy.** The inline Python 3 standard-library orchestrator parses the complete streaming JSON stream, validates the unique first config (protocol `v1.0.0`, `govulncheck v1.11.0`, canonical `https://vuln.go.dev`, valid `db_last_modified`, matching host Go version, source/symbol mode), required SBOM roots/modules, OSV record IDs, finding references, and trace structure; it rejects empty/malformed/trailing/excessive output, unexpected metadata, malformed traces and nonzero/unexpected exit codes. There is no explicit terminal protocol message: successful process termination plus structural validation cannot independently detect every possible valid-prefix truncation. JSON mode exits 0 even when findings exist, so reachable symbol findings are explicitly enforced after parsing. Reachable symbol findings fail the step/job and mandatory `CI passed` aggregation. Package- and module-level non-reachable findings do not fail by themselves, but every finding is preserved in raw JSON and clearly reported in per-target text reports, `report.md`, the step summary, and artifacts; they are never counted as clean zero findings. OSV catalog entries are not findings. Six targets run sequentially with a 60-second per-target timeout; timeouts terminate the scanner process group. Stdout/stderr are bounded (4 MiB/256 KiB) and excessive output fails; all six target results must be present exactly once. Reports are written under a clean `$RUNNER_TEMP/vulnerability-scan` directory (`linux_amd64.json`, `linux_amd64.stderr.log`, `linux_amd64.txt`, etc., plus `report.md`), with scanner/database/package text sanitized before console, Markdown, and `GITHUB_STEP_SUMMARY` output; raw output remains in artifacts. The `vulnerability-scan` artifact is uploaded with `if: always()` and `if-no-files-found: error`; upload failure fails the job. Cancellation or infrastructure failure may prevent artifact publication despite `always()`. This scan remains source analysis: it is not native execution or published-binary analysis, uses host Go version for standard-library vulnerability matching, depends on live network access to the canonical database without an independent database freshness guarantee, and source-mode OSV `goos`/`goarch` filtering is limited because target package graphs are selected through Go build configuration. Zero findings do not prove absence of vulnerabilities; manual release binary validation is implemented separately in the validation-only release workflow below.

- **staticcheck v0.8.2** for Go static analysis.
- **zizmor 1.33.1** for GitHub Actions security analysis of `.github/workflows`.
- **Gitleaks v8.30.1** CLI, pinned by release URL and SHA-256 checksum, for
  working-tree and full git-history secret scanning (`gitleaks dir` and
  `gitleaks git` with full checkout history, so a secret added and then removed
  in later PR commits is still detected). The docs-only path runs the same
  pinned download, checksum, and scans when heavy jobs are skipped.

The `quality` job also runs:

- `gofmt -l .`
- `go mod download`, `go mod verify`, `go mod tidy -diff`, and a clean
  `go.mod`/`go.sum` diff check
- `go vet ./...`
- ShellCheck 0.12.0 (via pinned `shellcheck-py==0.12.0.1`), which actionlint uses
  for inline workflow shell and which checks any repository `*.sh` files that
  exist. There are currently no `.sh` files; inline workflow shell is checked.
- `actionlint` v1.7.12
- mandatory Python coverage-gate and Go-version-policy unit tests
- mandatory Node built-in playback-core and live-core tests and headless
  Chromium/Chrome browser tests for tracked-flight HTML playback and the live
  browser view
- mandatory unit tests, race detection, and cross-package coverage
- the PTY smoke suite

## Protected manual release validation and publication

`.github/workflows/release-publish.yml` is a manual `workflow_dispatch`-only
workflow with a required `version` input and five jobs: `preflight`, `build`,
`validate`, `prepare`, and `publish`. The first four executable jobs are
read-only. The active `publish` job is the only job allowed to declare
`contents: write`; it requires successful completion of all four prerequisite
jobs, directly references the protected `release-publish` environment with
`deployment: false`, and has the exact condition
`if: ${{ github.event_name == 'workflow_dispatch' }}`. The trigger set remains
exactly `workflow_dispatch`, so publication is manual-dispatch only and never
runs automatically on push, tag creation, schedule or pull requests. The
committed Python guards require `PUBLICATION_ACTIVATION_ENABLED = True` and
`PUBLICATION_ENVIRONMENT_ID = 31557730650` (environment `release-publish`,
reviewer `loxley`/`837283`), and every publication request still executes all
identity, eligibility, freshness, environment, approval, artifact and binding
verification fail-closed. Maintainer approval of the environment gate is
required for each publish run; single-maintainer approval is a single-person
action, not independent dual control. The existing
`release-tag-immutability` tag ruleset (all tags, deletion/update/non-fast-forward
restrictions, no bypass; creation intentionally unrestricted) is active. The
legacy `.github/workflows/release.yml` file remains in the repository but the
legacy `Release` workflow is disabled (`disabled_manually`). Native immutable
releases are enabled; `v0.6.1` is immutable with verified release and asset
attestations, while historical releases remain mutable. Existing published
artifacts, including the `v0.6.0` Windows binaries, are not remediated and
require replacement through a new validated release.

- **Request and evidence gating.** Only `workflow_dispatch` from
  `refs/heads/main` for the exact repository/workflow path, current `main`
  commit and tree, and `run_attempt=1` is accepted. Version input must be
  canonical SemVer with `v` prefix, no leading-zero numeric identifiers and no
  build metadata; strict SemVer precedence requires forward progression against
  all published releases, with prereleases classified explicitly and excluded
  from `make_latest`. Existing tags and draft/published releases conflict and
  fail closed. The workflow reuses the latest successful production `push`
  CI run for the exact commit (expected CI workflow identity/jobs, including
  skipped push authorization job) and exact CodeQL run/analysis with zero
  results; missing, failed, conflicting, stale or ambiguous evidence fails
  closed. Null CodeQL warning/error/notice counters are unavailable metadata,
  not numeric zero.
- **Build once.** The build job checks out the exact clean source commit with
  full Git history and tags, uses stable Go with `GOTOOLCHAIN=local`, pins
  GoReleaser OSS `v2.20.6`, and creates an ephemeral local-only tag at the exact
  commit (never pushed; no remotes or publication tokens). It runs
  `goreleaser check` and
  `goreleaser release --clean --skip=publish --release-footer-tmpl .github/release-footer.md.tmpl`,
  capturing the six archives,
  `checksums.txt`, structured grouped `CHANGELOG.md`, GoReleaser
  metadata/artifacts/config and a non-circular build manifest. The immutable
  `release-build` artifact is retained for 7 days and bound by artifact ID,
  digest, manifest SHA-256, source commit/tree, version, run ID and attempt.
- **Artifact, archive and executable validation.** The validation job downloads
  the exact artifact by ID and checks API metadata, digest, size, repository/run/
  head identity, expiration and manifest binding. It validates the outer GitHub
  artifact ZIP and all six release archives with bounded streaming, strict
  inventories, CRC/checksum checks and exact EOF; rejects traversal/absolute/
  drive/UNC/backslash paths, duplicate/case-colliding names, links, special
  files, directories, unsupported compression, encryption, malformed headers,
  trailing/truncated data and resource violations; never uses `extractall` and
  never executes release binaries. Expected README/screenshot/license/notice/docs
  inventory and hashes are derived from the exact source commit and verified
  against archive members. Executable names/modes, ELF/Mach-O/PE
  format/architecture, Go version, `GOOS`/`GOARCH`, `CGO_ENABLED=0`, `trimpath`,
  `vcs.revision` equal to the source commit and `vcs.modified=false` are verified
  through non-executing build-info inspection. Release version is verified from GoReleaser
  build metadata/archive names/checksums rather than a byte-string match alone;
  that is build metadata evidence, not proof of runtime version. Limits: outer
  artifact ZIP 64 MiB compressed/128 MiB extracted/32 entries; release archive
  32 MiB compressed/64 MiB extracted/32 members; executable 48 MiB; other
  archive member 8 MiB; expansion ratio 20:1; total extracted release contents
  256 MiB; `checksums.txt` 4 KiB; individual manifests/notes 1 MiB; report
  artifacts 128 MiB.
- **Binary vulnerability scanner.** The validation job installs pinned
  `govulncheck v1.11.0` and runs
  `govulncheck -mode=binary -scan=symbol -format=json -db=https://vuln.go.dev EXECUTABLE`
  over the six exact extracted release binaries in canonical target order with
  sanitized environment, isolated storage, explicit argv, process-group
  termination, 60-second per-target timeout, 16 MiB stdout and 256 KiB stderr
  limits. The dedicated binary-mode parser requires unique first config
  (seven observed fields, no `go_version`), required unique SBOM cross-checked
  against executable build info, structurally valid progress messages, valid
  OSV records (identical duplicates allowed; conflicting duplicates rejected),
  findings referencing previously emitted OSV IDs, single-frame findings without
  position metadata and explicit symbol/package/module classification; it
  rejects malformed/ambiguous records, duplicate JSON keys, invalid types,
  unknown messages, incomplete JSON, trailing content and invalid ordering.
  Any validated finding at any level blocks with `FAIL_BINARY_FINDINGS`, even
  when the scanner exits 0; no exceptions are permitted. Binary findings do not
  establish source call-graph reachability. PASS requires exit 0, complete
  valid protocol, expected config/SBOM, zero findings, no unexpected stderr and
  bounded execution. Protocol, execution, database and binary-finding failures
  are reported distinctly. Database identity must be `https://vuln.go.dev`, with
  identical valid UTC non-future modification timestamps across all six scans
  and equality to live canonical `https://vuln.go.dev/index/db.json` metadata
  at post-scan validation. Metadata fetches use stdlib HTTPS certificate
  verification, exact HTTP 200, no redirects or credentials, bounded timeout
  and response size, strict JSON (`modified` only), and cache-revalidating
  `Cache-Control: no-cache, no-store`/`Pragma: no-cache` headers plus a unique
  ephemeral query nonce excluded from canonical identity and evidence. Optional
  pre-scan metadata is recorded as unavailable/malformed without blocking when
  post-scan matches; if both pre- and post-scan observations are valid, rollback
  fails and advance passes only when all six scanners match post-scan. Metadata
  fetch/JSON/schema/mismatch failure is `FAIL_DATABASE` requiring fresh
  validation; age over seven days is warning-only. The scanner JSON stream has
  no terminal record, so valid-prefix truncation remains a documented residual
  limitation. Timestamp equality is metadata consistency, not cryptographic
  database/scanner integrity or absence of unknown vulnerabilities.
- **Evidence, preflight retention and freshness.** The preflight job uploads
  exact `release-preflight.json` as the 7-day `release-preflight` artifact. The
  validation job downloads that exact artifact by ID/digest, verifies its
  manifest hash, retains exact bytes as `release-preflight.json` inside the
  90-day `release-validation` artifact, and binds it in the validation manifest;
  publication rejects older manifests lacking mandatory retained preflight
  evidence. The validation manifest binds artifact identity, build manifest,
  source/version/run, archive/member/executable hashes, seven prospective asset
  hashes, scanner metadata and six target results, canonical database metadata
  pre-scan/post-scan observations and consistency/transition evidence,
  warning-only seven-day age metadata, completion time and a 24-hour maximum
  future publication evidence age. Raw JSON, stderr, per-target summaries,
  sanitized `report.md`, retained preflight evidence and manifest are uploaded
  with `if: always()`/`if-no-files-found: error`, retention 90 days; missing
  mandatory evidence or upload failure fails validation. The validation job
  also writes a bounded sanitized `GITHUB_STEP_SUMMARY` with overall result,
  source identity, artifact/manifest identities, six-target results, canonical
  metadata consistency/pre/post observations, database age warning state and
  evidence expiration; untrusted scanner output, changelog text and remote API
  messages are not rendered unsanitized. Exact main and CI/CodeQL eligibility
  are rechecked before successful completion.
- **Prepare binding (read-only).** The `prepare` job downloads and independently
  verifies exact preflight/build/validation artifacts and manifests, then
  computes a canonical sorted-JSON SHA-256 publication authorization binding.
  The binding includes repository, workflow identity/run/attempt 1, source
  commit/tree, release tag/version/title/prerelease/latest semantics, production
  CI and CodeQL run/analysis IDs, preflight/build/validation artifact IDs,
  digests, sizes and manifest hashes, validated release-notes hash, validation
  completion/expiration, canonical vulnerability database identity and
  modification timestamp with bound pre-scan/post-scan consistency metadata
  evidence, and exact seven prospective asset names/sizes/hashes. `prepare`
  writes the binding digest into a sanitized maintainer summary and job output;
  it performs no mutation and has no environment reference.
- **Privileged publication state machine.** The active `publish` job verifies
  exact environment identity (`release-publish`, committed numeric ID
  `31557730650`), reviewer `loxley` (User ID `837283`),
  `prevent_self_review=false`, `can_admins_bypass=false`, exactly one
  required-reviewer rule, exact main-only custom deployment branch policy with
  no tag/wildcard policy, and the exact run approval record. QA-GO-01E.5C
  controlled hosted validation run `50791822479` confirmed that the actual
  workflow `GITHUB_TOKEN` with read-only `actions: read`, `contents: read` and
  `security-events: read` can GET the environment metadata, branch-policy and
  run-approval endpoints (all HTTP 200); the temporary probe was removed during
  E.6 activation. Write-capable hosted publication completed for the protected
  v0.6.1 release in workflow run `50801603851`; failure/recovery paths remain
  covered by offline regression tests. It rechecks environment/approval,
  current main/tree, production CI/CodeQL, version/tag/release conflicts,
  validation age `<=24h`, live canonical database metadata equality to the
  validation-bound timestamp with bound pre/post/consistency evidence
  (metadata fetch/schema/mismatch fails closed and requires fresh validation),
  warning-only `>7 day` database age, artifact non-expiration and binding digest
  after approval and before mutation/final publication. Publication uses only the exact validated asset bytes: explicit
  lightweight tag at exact source SHA, draft release with validated title/body/
  prerelease/`make_latest`, sequential seven-asset upload with exact size/state/
  `sha256:` digest verification, complete draft inventory verification, final
  PATCH publication, and read-only verification of published state/tag/assets/
  latest semantics. No rebuild, recompression, rescan, checksum regeneration or
  binary execution occurs under write permissions. Upload URLs must be exact
  trusted `https://uploads.github.com/repos/loxley/aerolatch/releases/{id}/assets`
  endpoints; unexpected hosts/schemes/userinfo/paths/queries/fragments and
  redirects fail closed without forwarding credentials. Bounded strict JSON
  responses are required. No tag force-update, asset overwrite/clobber, DELETE
  request, blind retry or automatic destructive recovery exists.
- **Interruption and failure classification.** Ambiguous tag, draft or asset
  mutation performs bounded read-only reconciliation, records actual observed
  remote state, and stops without adopting matching objects or continuing.
  Ambiguous final publication PATCH reconciles read-only: exact published state
  with correct tag/metadata/assets/latest semantics records
  `PUBLISHED_AND_VERIFIED`; otherwise observed state is reported. Distinct
  states distinguish failure before remote publication, partial remote state,
  unknown outcome, published-but-verification-failed, and published-and-verified.
  A later verification failure never claims a release was not published. All
  cleanup, deletion, recovery mutation or subsequent publication attempt requires
  separate explicit authorization.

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
- CODEOWNERS lists the repository maintainer for `.github/workflows`
  (including protected release workflows), `.github/release-footer.md.tmpl`,
  `.goreleaser.yaml`, `.github/coverage-baseline.json`, `.github/zizmor.yml`,
  `.github/CODEOWNERS`, `SECURITY.md`, `AGENTS.md`, `CONTRIBUTING.md`,
  `LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES.md`, `scripts/coverage_gate.py`,
  `scripts/test_coverage_gate.py`, `scripts/go_version_gate.py`,
  `scripts/test_go_version_gate.py`, `scripts/release_security.py`, and
  `scripts/test_release_security.py`. CODEOWNERS entries are advisory review
  routing and do not require code-owner approval.
- GitHub does not allow an author to approve their own pull request; because
  this repository currently has a single maintainer, required code-owner review
  is intentionally not enabled to avoid blocking legitimate maintainer merges.
  CODEOWNERS remains in place for review routing if additional maintainers are
  added and required owner review can be enabled then without weakening the
  existing protections.

## HTML playback and browser tests

The trackweb tests use only the Node.js built-in test runner, built-in
`WebSocket`/`fetch`, and an installed Chromium or Google Chrome executable; no
npm packages, `package.json`, or bundler are used. The `quality` CI job uses the
Node.js and Chromium/Chrome already present on `ubuntu-latest` and verifies
their versions before running the browser suite. Node.js 22+ is required for the
built-in `WebSocket` and `fetch` globals. Set `AEROLATCH_CHROME` to override
browser autodetection (`chromium`, `chromium-browser`, `google-chrome`,
`google-chrome-stable`, `chrome`).

The browser suite (`scripts/trackweb_browser.test.mjs`) launches headless
Chromium in isolated temporary profiles, uses deterministic local track
fixtures exported by a built CLI binary (`AEROLATCH_BIN`), intercepts all
external HTTP(S) traffic while allowing loopback capability requests for the
live page, and mocks the OpenFreeMap style URL with a minimal local blank style
only for WebGL-available map tests. It makes no live provider or OpenFreeMap
network requests. It covers offline HTML initial state, controls, speeds, scrub
auto-pause, keyboard focus/conflicts, interpolation and antimeridian
heading/UTC info, gaps and discontinuities, route modes, responsive desktop and
mobile layout, reduced motion, WebGL-unavailable graceful fallback, mocked
WebGL synchronization and camera follow, long-recording responsiveness/static
route geometry, optional PNG screenshots via `AEROLATCH_SCREENSHOT_DIR`, and
the live loopback view: capability URL/token shape, connecting only after valid
state events, telemetry/UTC/freshness/stale states, bounded eviction and client
reprojection, no-current-fix with retained last recorded fix, click/keyboard
fix selection, reconnect full-state resync with continued tracking, reduced
motion, optional mocked OpenFreeMap opt-in/map sync/follow/recenter and bounded
camera-call history, and desktop/mobile overflow. The browser test
artificially enables WebGL/software rendering when needed and uses explicit
readiness waits rather than tight wall-clock timing assertions.

Live browser tests use the compiled `internal/cli` test binary
(`AEROLATCH_CLI_TEST_BIN`) so mocked provider/tracker snapshots remain offline
and deterministic. Dashboard and CLI tests also cover the TUI `w` key,
loopback controller publication/history/cleanup, nearby detail session web
wiring and recording coexistence; the browser fixture helper needs no live
browser opener during automated tests. The env-gated
`TestTrackLiveCLIHelper` is enabled with
`AEROLATCH_TRACK_WEB_TEST=1`; `AEROLATCH_TRACK_WEB_TEST_SCENARIO` selects
`live` (default), `no-current`, or `stream`; `AEROLATCH_TRACK_WEB_TEST_STEP_MS`
sets snapshot cadence; `AEROLATCH_TRACK_WEB_TEST_MAX_FIXES` and
`AEROLATCH_TRACK_WEB_TEST_STALE_AFTER_MS` override live retention and freshness;
and `AEROLATCH_TRACK_WEB_TEST_RECORD` writes an optional full-session NDJSON
recording that closes complete on SIGTERM. Tests stop the helper process and
remove browser/temp resources in failure paths.

```sh
node --test scripts/trackweb_playback_core.test.cjs
node --test scripts/trackweb_live_core.test.cjs
go build -o /tmp/aerolatch-browser .
go test -c -o /tmp/aerolatch-cli.test ./internal/cli
AEROLATCH_BIN=/tmp/aerolatch-browser \
AEROLATCH_CLI_TEST_BIN=/tmp/aerolatch-cli.test \
  node --test scripts/trackweb_browser.test.mjs
# Optional screenshots, not committed:
AEROLATCH_SCREENSHOT_DIR=/tmp/aerolatch-browser-shots \
AEROLATCH_BIN=/tmp/aerolatch-browser \
AEROLATCH_CLI_TEST_BIN=/tmp/aerolatch-cli.test \
  node --test scripts/trackweb_browser.test.mjs
```

## Local validation

Local validation should use a supported, patched Go toolchain at or above the
minimum declared in the target branch's `go.mod` (currently Go 1.26.12). CI
enforces that trusted target-branch minimum with the trusted base gate
implementation, rejects missing or malformed policy data and toolchain
directives, and requires explicit environment authorization for version changes
or protected enforcement-path changes. The `test-minimum` job
installs the validated exact minimum and asserts `GOTOOLCHAIN=local` and actual
`GOVERSION` before tests. The `vulnerabilities` job runs source-mode
`govulncheck v1.11.0` for all six supported release targets with release-compatible
`CGO_ENABLED=0`, validating structured JSON output and rejecting reachable
symbol findings while preserving non-reachable package/module findings in
reports and artifacts. Source scanning is not native execution or
release-binary vulnerability validation. Manual release binary validation is
implemented separately; protected manual release publication is implemented in
the manual release workflow and does not resolve legacy historical-tag
eligibility. Historical release eligibility remains a documented limitation, and
existing published artifacts, including the `v0.6.0` Windows binaries, require
replacement through a new validated release.
See [docs/releases.md](releases.md#go-version-policy-enforcement) for the
authoritative toolchain, authorization and limitation policy.

Run the policy gate unit tests locally (offline fixtures using the local Go
parser and isolated shell fixtures for trusted extraction, no-fallback behavior
and audit logging; no repository settings or network required):

```sh
python3 -m unittest -v scripts/test_go_version_gate.py
```

Run the vulnerability-scan orchestration regression tests locally (deterministic
fake scanner fixtures, offline; no repository settings or network required):

```sh
python3 -m unittest -v scripts/test_vulnerability_scan.py
```

Run the validation-only release security regression tests locally
(deterministic archive, SemVer, evidence, protocol and workflow fixtures;
offline; no repository settings or network required):

```sh
python3 -m unittest -v scripts/test_release_security.py
```

Run the same checks locally from the repository root:

```sh
gofmt -l .
go mod download
go mod verify
go mod tidy -diff
go vet ./...
python3 -m unittest discover -s scripts -p 'test_*.py' -v
node --test scripts/trackweb_playback_core.test.cjs
node --test scripts/trackweb_live_core.test.cjs
go build -o /tmp/aerolatch-browser .
go test -c -o /tmp/aerolatch-cli.test ./internal/cli
AEROLATCH_BIN=/tmp/aerolatch-browser \
AEROLATCH_CLI_TEST_BIN=/tmp/aerolatch-cli.test \
  node --test scripts/trackweb_browser.test.mjs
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
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 GOTOOLCHAIN=local \
    govulncheck -mode=source -scan=symbol ./...
done
```

Local govulncheck commands use text mode, which exits nonzero on reachable
findings; CI uses the inline JSON orchestration and explicitly enforces the
reachable finding policy after parsing JSON.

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
