# CI and releases

## Workflow layout

- `.github/workflows/ci.yml`: read-only quality, Go-version policy, test,
  coverage, security, static-analysis, and release-packaging checks on pull
  requests, `main`, manual dispatch, and a weekly schedule. It is also reusable
  by the release workflow.
- `.github/workflows/codeql.yml`: CodeQL Go code scanning with required merge
  protection for high/critical findings on public repositories.
- `.github/workflows/release.yml`: legacy tag-triggered release workflow file.
  It remains in the repository unmodified, but the legacy `Release` workflow is
  disabled (`disabled_manually`) in repository settings and must not be used for
  new publication.
- `.github/workflows/release-publish.yml`: manual `workflow_dispatch` workflow
  with required `version` implementing read-only preflight, build-once
  GoReleaser packaging without publication, validation of exact archives and
  binaries with six-target `govulncheck v1.11.0`, retained preflight/validation
  evidence and summaries, read-only canonical binding preparation, and the
  active privileged `publish` job. `publish` requires successful completion of
  all four prerequisite jobs, has the exact condition
  `if: ${{ github.event_name == 'workflow_dispatch' }}`, is the only job allowed
  `contents: write`, and directly references `environment: release-publish`
  (`deployment: false`). The trigger set remains exactly `workflow_dispatch`, so
  publication is manual-dispatch only from `main` and never runs automatically
  on push, tag creation, schedule or pull requests.
- `scripts/release_security.py` and `scripts/test_release_security.py`: release
  validation/evidence, binding, environment-guard and publication
  helper/state-machine implementation with deterministic regression tests;
  protected by the ten-path Go policy. Committed activation guards require
  `PUBLICATION_ACTIVATION_ENABLED = True` and
  `PUBLICATION_ENVIRONMENT_ID = 31557730650`.
- `.goreleaser.yaml`: builds and archives Linux, macOS, and Windows binaries for
  amd64 and arm64, with CGO disabled, SHA-256 checksums, grouped commit-based
  changelog notes, and the templated release-integrity footer. Release archives
  include `README.md`, screenshots, `docs/*.md`, `LICENSE`, `NOTICE`,
  `THIRD_PARTY_NOTICES.md`, and the platform executable. The mandatory security
  job validates this target matrix and build settings and runs cross-target
  source vulnerability scanning for the same six targets.
- `.github/release-footer.md.tmpl`: native GoReleaser footer template rendered
  into release notes for integrity statements, verification commands, and the
  dynamic changelog link; owned in CODEOWNERS and protected by the ten-path Go
  policy.
- `.github/dependabot.yml`: weekly Actions and Go dependency update PRs.
- `.github/CODEOWNERS` and `.github/coverage-baseline.json`: ownership and the
  measured coverage baseline for the quality gates.
- [Quality gates](quality.md): thresholds, coverage ratchet, changed-line and
  new-package rules, security tools, and local validation commands.

Tests use fixtures and mocked transports. No flight-provider secrets are needed.
The legacy `.github/workflows/release.yml` workflow is disabled in repository
settings (`disabled_manually`) and retained unchanged. The active
`release-publish` `publish` job is the only write-capable job in the release
path, uses the built-in `GITHUB_TOKEN` with `contents: write`, and requires
manual dispatch from `main` plus maintainer approval of the `release-publish`
environment; no personal access token is required. Checkout credentials are not
persisted. Actions are pinned to commit SHAs.

The Go compiler for release binaries and stable CI jobs follows the latest
patched stable Go release, currently Go 1.27.5. The minimum supported version is
Go 1.26.12, declared in `go.mod`; building from source requires Go 1.26.12 or
newer and should use a currently supported, patched Go release. The minimum
follows an officially security-supported Go release series and is reviewed
when Go publishes security patches or changes its supported release window.
Any increase or decrease of the minimum, or any change to the toolchain policy,
requires explicit maintainer approval with documented security-support and
compatibility justification.

A `go` directive is a minimum language/toolchain compatibility requirement, not
a guarantee that every toolchain used to build Aerolatch is patched or secure.
The policy gate uses the trusted target branch's `go.mod` as the authoritative
minimum policy; there is no separate policy JSON file.

### Go version policy enforcement

- The trusted target branch's `go.mod` is the authoritative Go minimum-version
  policy; there is no separate policy JSON file. On pull requests, `go-policy`
  reads the trusted base SHA from `github.event.pull_request.base.sha`,
  extracts that commit's `go.mod`, verifies the checked-out `HEAD` equals the
  tested merge SHA from `github.sha`, strictly parses both files, and compares
  versions numerically as integer tuples. It keeps the PR head SHA from
  `github.event.pull_request.head.sha` distinct from the tested merge SHA.
- Missing, malformed or inaccessible trusted base data fails closed; the gate
  never falls back to the proposed `go.mod`. The proposed file must contain a
  valid module declaration and exactly one canonical stable full patch `go`
  directive (`X.Y.Z`). Missing, duplicate, language-only, prerelease, malformed
  and noncanonical versions and every `toolchain` directive (including
  `toolchain default`) are rejected.
- Parsing invokes `go mod edit -json` with an explicitly controlled local
  environment (`GOTOOLCHAIN=local`, `GOWORK=off`, `GOPROXY=off`, `GOENV=off`,
  neutralized `GOFLAGS`) and verifies the input file was not modified. No
  application code is executed during policy parsing.
- **Trusted enforcement code and data extraction.** On pull request events,
  `go-policy`, `test-minimum` and `passed` do not execute the PR-checkout copy
  of `scripts/go_version_gate.py`. Each job uses a full-history checkout and
  the same shell extraction helper to take the enforcement implementation from
  the exact trusted base commit:
  - It validates the base/head/merge SHA formats, verifies checked-out `HEAD`
    equals the tested merge SHA, and verifies the trusted base commit exists.
  - It inspects the base tree entry for `scripts/go_version_gate.py` and
    requires a regular `100644` blob, rejecting symlinks, executable entries,
    gitlinks and every other mode or object type. The raw blob is extracted
    with `git cat-file blob` into a unique
    `$RUNNER_TEMP/go-policy-gate.XXXXXX` directory with mode `700`; the
    extracted script has mode `600`. A cleanup trap removes the temporary
    directory on exit, and the workspace script is never overwritten.
  - It verifies the extracted file against the trusted Git blob object hash
    with `git hash-object`, syntax-checks it, and runs Python as
    `python3 -I -B` so user-site packages, `PYTHONPATH` and workspace modules
    cannot influence the gate. Any Git, metadata, mode, extraction, integrity,
    syntax, parsing or execution error fails closed.
  - After all trusted extraction, object, path, mode, integrity and syntax checks
    succeed, the helper writes a concise stderr audit line identifying the
    trusted base SHA, expected script path, verified Git blob SHA and
    `integrity=verified`. The line is not written on extraction failure, does
    not identify temporary paths or expose script contents or secrets, and does
    not modify `GITHUB_OUTPUT`. The non-PR current-checkout path does not emit
    this extraction audit line.
  - The trusted base implementation is authoritative for policy evaluation
    and protected-path detection in `go-policy`, actual toolchain verification
    in `test-minimum`, and CI aggregation including authorization-binding
    validation in `passed`.
- **No bootstrap or proposed-script fallback.** Every pull request evaluates
  with the gate implementation extracted from the exact trusted base commit.
  Missing, invalid or inaccessible trusted base script data fails closed on
  every pull request, and there is no bootstrap, repository-specific, PR-number
  or proposed-workspace fallback that executes the PR-checkout script. The
  initial QA-GO-01C PR #27 temporarily used a narrow one-time bootstrap exception
  before the trusted base contained the gate script; that exception has been
  removed. Any policy or protected-path change still requires the normal
  `go-policy-change` environment authorization and matching `CI passed`
  authorization binding.
- **Event allowlist.** One shared explicit validation helper in
  `scripts/go_version_gate.py` is used by both policy evaluation and CI
  aggregation. It allows only `pull_request`, `push`, `schedule`,
  `workflow_dispatch` and `workflow_call`; empty, unknown events and
  `pull_request_target` are rejected. The shell extraction helper enforces the
  same allowlist before selecting trusted extraction or current-checkout
  non-PR execution. Workflow triggers and the Python and shell allowlists must
  be kept synchronized and reviewed together when changing policy. GitHub
  reports `workflow_call` inside a reusable workflow; it is a non-PR context
  without pull request payload fields. Non-PR events (`push` to `main`,
  scheduled, manual dispatch and reusable workflow calls) strictly validate the
  current commit's `go.mod` and select its exact minimum version without
  environment approval. This is not independent authorization of historical
  release commits against current `main`.
- Any version difference (increase or decrease) requires explicit environment
  authorization. Changes that add, modify, delete or rename any protected
  enforcement path also require authorization:
  `.github/release-footer.md.tmpl`, `.github/workflows/ci.yml`,
  `.github/workflows/codeql.yml`, `.github/workflows/release.yml`,
  `.github/workflows/release-publish.yml`, `.goreleaser.yaml`,
  `scripts/go_version_gate.py`, `scripts/release_security.py`,
  `scripts/test_go_version_gate.py`, and `scripts/test_release_security.py`.
  For renames, both source and destination paths are inspected. Routine Go
  dependency updates that preserve the approved minimum and do not modify
  protected paths do not require environment authorization. Dependabot GitHub
  Actions updates that modify protected
  workflows, including release workflows, intentionally require maintainer
  environment authorization. Protected release workflow, release configuration,
  and future release security script/test paths require authorization because
  they control or will control release building, publication, scanning, and
  enforcement.
- The QA-GO-01E.2 expansion added the release policy surfaces to the original
  four protected paths, and QA-REL-01B adds the release footer template, for ten
  protected paths total. The pull request that implements this expansion is
  evaluated by the original trusted base policy on `main`, which recognizes
  only the original four paths; the expanded workflow allowlists remain
  compatible with valid outputs from that original policy. The expanded
  ten-path policy became authoritative after that pull request merged.
  QA-GO-01E.3B/3C and E.6 implement the validation workflow,
  protected publication scaffold and manual activation in
  `release-publish.yml` and release security scripts/tests. Publication is
  manual-dispatch only from `main` with `release-publish` environment approval
  and committed guards; the legacy workflow remains disabled, the tag
  immutability ruleset is active, and historical release eligibility remains a
  documented limitation.
- `go-policy-approval` runs only for pull requests requiring authorization and
  references the `go-policy-change`
  environment with `deployment: false`, `permissions: {}`, no checkout, no Go
  installation, no project dependencies, no secrets, no network/API calls, no
  application execution and no deployment object. After environment approval, a
  minimal runner-shell step validates and binds the trusted base SHA, PR head
  SHA, tested merge SHA, proposed version, approval reasons, protected paths,
  workflow run ID and run attempt. It prints a concise authorization summary for
  maintainer inspection. A successful authorization job is not proof of human
  approval if the environment protection configuration has drifted.
- The `test-minimum` job installs the exact validated effective minimum version
  rather than deriving it from unchecked proposed `go.mod` content. It asserts
  `GOTOOLCHAIN=local` and that actual `GOVERSION` equals the required exact
  version before running the preserved minimum-version tests and CLI build
  smoke check. Stable Linux, macOS and Windows test jobs continue using the
  latest stable Go. The required stable macOS test job currently runs on
  `macos-26-intel` for all CI events. A separate scheduled/manual `macos-26`
  arm64 observation workflow is non-blocking and does not contribute to release
  preflight evidence; it can be delayed or cancelled by arm64 capacity. Native
  Apple Silicon (`darwin/arm64`) required runtime CI is temporarily not
  exercised; `darwin/arm64` remains built and release-validated. Restoring
  required arm64 CI requires a protected workflow change.
- `CI passed` preserves its required-check name and aggregates all prior
  mandatory jobs plus `go-policy` and `test-minimum`. It runs with `always()`
  and fails closed on unexpected skips, missing/malformed outputs, unexpected
  approval-job execution, binding mismatches, failed jobs or cancelled jobs.
  When `approval_required` is exactly `false`, `go-policy-approval` must be
  exactly `skipped`; when exactly `true`, it must be exactly `success` with all
  authorization fields matching policy outputs and current workflow context,
  including run ID and run attempt.
- Eligible pull requests modifying only allowlisted flat documentation files
  can use the lightweight `docs-only` path: trusted `go-policy` still verifies
  policy, checks the diff, and runs the pinned Gitleaks scans, while heavy jobs
  are skipped and `CI passed` requires exactly those skipped results. Main
  pushes always run full CI because release preflight requires all ten CI jobs
  with every mandatory job successful for production push evidence; scheduled,
  manual, reusable, bot, mixed, protected-path, mode/type-changing, and
  ambiguous-history runs also remain full validation.
- **CLI and output schema compatibility.** The gate script's `evaluate`,
  `verify-actual` and `aggregate` commands, their flags, GitHub output keys,
  protected-path and approval-reason allowlists, SHA/version formats and
  workflow binding field names are CI interfaces consumed by shell validation
  in `.github/workflows/ci.yml`. Future changes must preserve these interfaces
  or update all workflow consumers, tests and documentation together in a
  reviewed change; do not add a permanent fallback that executes untrusted
  proposed implementations. The `docs_only` policy output and
  `--docs-only`/`--actor` aggregate fields are additive; the workflow omits
  them for old trusted-base outputs, and the new aggregate fails closed when
  `docs_only` is missing or malformed.

### Maintainer authorization procedure

The `go-policy-change` environment is configured manually by the maintainer
with reviewer `loxley`, self-review disabled, administrator bypass disabled, no
custom protection rules, no wait timer, no deployment branch restriction and no
secrets or variables. Single-maintainer self-approval is an explicit
single-person approval action, not independent dual control. CODEOWNERS entries
are advisory for review routing and do not enforce approval.

1. Verify the environment exists with the approved reviewer and protection
   configuration.
2. Review the exact PR diff, proposed Go version, protected paths, security
   support and compatibility justification, trusted base enforcement extraction
   verification audit log, and the exact workflow run.
3. Approve only the intended authorization job for that run.
4. Verify all required checks and the authorization evidence before merge.
5. If environment protection has drifted, do not approve or merge.
6. Restore the environment configuration manually and require a fresh workflow
   run and explicit maintainer approval.

Authorization is bound to the exact base SHA, PR head SHA, tested merge SHA,
proposed version, approval reasons, protected paths, run ID and run attempt.
New PR commits require new policy evaluation and authorization. Existing
concurrency cancels superseded PR runs. Do not assume GitHub requests fresh
human approval on every rerun: matching `run_attempt` values alone do not prove
fresh human approval, do not use partial reruns to recover an authorization
binding mismatch, and until actual rerun behavior is verified require a fresh
workflow run and explicit maintainer approval for policy-changing PRs.

Environment protection drift is not automatically fail-closed. If a referenced
environment does not exist, GitHub can auto-create it without protection rules.
QA-GO-01E.5C hosted validation run `50791822479` confirmed the read-only
`GITHUB_TOKEN` with `actions: read` can GET `release-publish` environment
metadata, deployment branch policies and run approvals (HTTP 200), and the
temporary probe was removed after verification. The `go-policy-change`
authorization path still does not inspect environment protection at runtime, and
anonymous public API access is not used as a security-critical mechanism.
Maintainers must therefore verify the environment manually before approving a
job or merge and treat any drift or auto-created unprotected environment as
unauthorized until repaired and a fresh run is approved.

PR-controlled workflow and script logic is not independently trusted or
tamper-proof; a malicious PR can edit repository workflow files. Extracting the
enforcement implementation from the trusted base protects against a proposed
script suppressing its own checks, but the PR-controlled workflow itself is
still not a trusted execution platform. The policy gate and authorization
binding protect against accidental drift, dependency changes and unapproved
policy changes when the workflow logic remains intact, but they do not replace
maintainer review of workflow changes or explicit merge authorization.

The initial QA-GO-01C PR #27 temporarily used a narrow one-time bootstrap
exception because it needed to be tested before the trusted base contained the
gate script. That exception has been removed; permanent enforcement always uses
the trusted base implementation, and a PR changing protected enforcement paths
or policy still requires explicit maintainer environment approval and merge
authorization without bypassing branch protection or rulesets.

### Historical release eligibility limitation

Release tag validation permits tags pointing to ancestors of `main`, not only
the current `main` tip. Historical commits can retain obsolete Go minimums and
vulnerable dependency versions, and a release from a historical commit may not
satisfy the current security baseline. Historical release eligibility remains
unresolved. The legacy tag-triggered `release.yml` file remains retained but the
workflow is disabled (`disabled_manually`); the existing
`release-tag-immutability` tag ruleset protects existing tags from deletion,
update and non-fast-forward (creation remains intentionally unrestricted), and
the manual protected publication workflow targets exact current-`main` validated
commits only. Protected-path authorization covers the release workflow and
release configuration surfaces. Existing published artifacts, including the
`v0.6.0` Windows binaries, are not remediated and require replacement through a
new validated release. Native immutable releases are enabled; `v0.6.1` is
immutable with verified release and asset attestations, while historical
releases remain mutable. Activation does not add additional rulesets.

## Manual release validation and protected publication

QA-GO-01E.3B added the manual validation workflow; QA-GO-01E.3C implemented the
reviewed five-job scaffold (`preflight`, `build`, `validate`, `prepare`,
`publish`), and QA-GO-01E.6 activates the existing protected publisher while
removing temporary instrumentation. The first four executable jobs are
read-only. The active `publish` job is the only job allowed to declare
`contents: write`, requires successful completion of all four prerequisite jobs,
directly references `environment: release-publish` with `deployment: false`, and
has the exact condition `if: ${{ github.event_name == 'workflow_dispatch' }}`.
The workflow trigger set is exactly `workflow_dispatch`, so publication is
manual-dispatch only from `main`; it never runs automatically on push, tag
creation, schedule or pull requests. Independent committed guards require
`PUBLICATION_ACTIVATION_ENABLED = True` and
`PUBLICATION_ENVIRONMENT_ID = 31557730650`; every publish run still executes all
runtime identity, eligibility, freshness, environment, approval, artifact and
binding checks fail-closed. Maintainer approval of `release-publish` is required
for each publish run; single-maintainer approval is not independent dual
control. The legacy `.github/workflows/release.yml` workflow is disabled in
repository settings, the `release-tag-immutability` ruleset protects existing tags
from deletion/update/non-fast-forward with no bypass while tag creation remains
intentionally unrestricted, and native immutable releases are enabled with
`v0.6.1` immutable and verified with release and asset attestations while
historical releases remain mutable.

- **Request gating.** `workflow_dispatch` only, on `refs/heads/main`, exact
  repository/workflow path, current main commit/tree, and `run_attempt=1`.
  Version input is canonical SemVer with `v` prefix, no leading-zero numeric
  identifiers and no build metadata; prereleases are classified explicitly and
  must progress forward in strict SemVer precedence against published releases.
  Existing tags/releases conflict and fail closed. Missing, failed, conflicting,
  stale or ambiguous production push CI/CodeQL evidence fails closed; existing
  exact-commit CI/CodeQL evidence is reused. Null CodeQL warning/error/notice
  counters are unavailable metadata, not numeric zero.
- **Build once and immutable handoff.** The build job checks out the exact clean
  commit with full Git history and tags, uses stable Go with `GOTOOLCHAIN=local`,
  pins GoReleaser OSS `v2.20.6`, creates an ephemeral local-only tag at the exact
  commit (never pushed; no remote or publication credentials), and runs
  `goreleaser check` and
  `goreleaser release --clean --skip=publish --release-footer-tmpl .github/release-footer.md.tmpl`.
  It captures the six archives,
  `checksums.txt`, structured grouped `CHANGELOG.md`, GoReleaser
  metadata/artifacts/config and a non-circular build manifest. The `release-build`
  artifact is retained 7 days; its artifact ID, digest, manifest SHA-256,
  source/tree/version and run/attempt are bound to validation.
- **Validation.** The validation job downloads the exact artifact by ID and
  verifies API metadata/digest/size/repository/run/head/expiration and manifest
  binding. Outer artifact ZIP and inner release archives are validated with
  bounded streaming, strict inventory, CRC/checksum/EOF checks, safe isolated
  extraction and source-commit asset hashes including README, screenshots,
  documentation, `LICENSE`, `NOTICE`, and `THIRD_PARTY_NOTICES.md`;
  traversal/absolute/drive/UNC/backslash paths, duplicate/case-colliding names,
  links, special files, directories, unsupported compression, encryption,
  malformed/trailing/truncated data and resource violations fail closed. No
  `extractall` and no release-binary execution occur. Executable names/modes,
  ELF/Mach-O/PE format
  and architecture, Go version, GOOS/GOARCH, `CGO_ENABLED=0`, trimpath,
  `vcs.revision` equal to source commit and `vcs.modified=false` are verified by
  non-executing build-info inspection. Version evidence is GoReleaser build
  metadata/archive names/checksums plus manifest, not a byte-string proof of
  runtime version. Limits: outer artifact ZIP 64 MiB compressed / 128 MiB
  extracted / 32 entries; archive 32 MiB compressed / 64 MiB extracted / 32
  members; executable 48 MiB; other member 8 MiB; expansion ratio 20:1; total
  extracted release contents 256 MiB; checksums 4 KiB; individual manifests/notes
  1 MiB; validation report artifact 128 MiB.
- **Binary scanner.** `govulncheck v1.11.0` runs in binary mode
  (`-mode=binary -scan=symbol -format=json -db=https://vuln.go.dev`) against
  all six extracted release binaries in canonical target order with sanitized
  environment, isolated storage, explicit argv, process-group termination,
  60-second per-target timeout, 16 MiB stdout and 256 KiB stderr limits. The
  strict binary protocol parser requires unique seven-field config (no
  `go_version`), unique SBOM cross-checked against build info, valid progress/OSV
  records (identical duplicate OSV accepted, conflicting rejected), findings
  referencing previously emitted OSV IDs, single-frame traces without position
  metadata and explicit symbol/package/module classification. Any validated
  finding at any level blocks with `FAIL_BINARY_FINDINGS` even when the scanner
  exits 0; no exceptions are permitted. Binary findings do not establish source
  call-graph reachability. PASS requires exit 0, complete valid protocol,
  expected config/SBOM, zero findings, no unexpected stderr and bounded
  execution; protocol/execution/database/binary findings are distinguished.
  Database identity must be `https://vuln.go.dev` and all six scans must report
  identical valid UTC, non-future modification timestamps. Scanner timestamps
  are checked against canonical `https://vuln.go.dev/index/db.json` metadata
  using a stdlib-only HTTPS fetch with certificate verification, exact HTTP 200,
  no redirects or credentials, bounded timeout and response size, and strict
  JSON containing only `modified`. Every fetch sends
  `Cache-Control: no-cache, no-store` and `Pragma: no-cache` plus a unique
  cache-busting query nonce so shared GCS/CDN caching is revalidated rather
  than trusted; the nonce
  is ephemeral and excluded from canonical database identity and retained
  evidence. Optional pre-scan metadata is recorded as unavailable/malformed
  without blocking when post-scan metadata matches. Required post-scan metadata
  must equal the common six-scanner timestamp; metadata fetch, JSON, schema or
  equality failure fails `FAIL_DATABASE` and requires fresh validation. If both
  pre- and post-scan observations are valid, pre newer than post is rejected as
  rollback, and pre older than post passes only when all six scanners match
  post-scan metadata (never when they match only pre-scan metadata). Metadata
  older than seven days is retained as a warning only, not a hard failure.
  Timestamp equality is metadata consistency, not cryptographic integrity of
  the database or scanners and not proof that no unknown vulnerabilities exist.
  Candidate findings are never described as source-call-graph reachable.
  `govulncheck` JSON has no terminal record, so valid-prefix truncation remains
  a residual documented limitation.
- **Evidence, preflight retention, summaries and freshness.** Preflight uploads
  exact `release-preflight.json` as a 7-day `release-preflight` artifact. The
  validation job verifies that exact artifact by ID/digest and includes exact
  bytes in the 90-day `release-validation` artifact, bound as
  `preflight_evidence` in the validation manifest; publication rejects older
  manifests lacking mandatory preflight evidence. The validation manifest
  records build/source/run bindings, archive/member/executable hashes, seven
  prospective asset hashes, scanner metadata, all six target results, canonical
  database metadata pre-scan/post-scan observations and consistency/transition
  evidence, warning-only seven-day age metadata, completion timestamp and
  24-hour maximum future publication evidence age. Raw JSON, stderr, per-target
  summaries, sanitized `report.md`, retained preflight JSON and manifest are
  uploaded on success/failure (`if: always()`, retention 90 days,
  `if-no-files-found: error`). A bounded sanitized `GITHUB_STEP_SUMMARY`
  reports overall result, source/artifact identities, manifest hashes,
  six-target results, canonical metadata consistency/pre/post observations,
  database age warning state and expiration; untrusted scanner/changelog/remote
  API text is not rendered unsanitized. Exact main/CI/CodeQL eligibility is
  rechecked before success.
- **Read-only prepare binding.** The `prepare` job independently downloads and
  verifies exact preflight/build/validation artifacts and computes canonical
  sorted-JSON SHA-256 publication binding. Fields include repository, workflow
  identity/run/attempt 1, source commit/tree, release tag/version/title/
  prerelease/latest semantics, production CI/CodeQL IDs, artifact IDs/digests/
  sizes and manifest hashes, validated release-notes hash, validation
  completion/expiration, canonical DB identity/timestamp with bound pre-scan,
  post-scan and consistency metadata evidence, and exact seven asset
  names/sizes/hashes. It writes the digest to a sanitized maintainer summary and
  output only; no mutation or environment reference.
- **Publication database revalidation.** Every publication freshness check and
  recheck refetches canonical `https://vuln.go.dev/index/db.json` with the same
  HTTPS verification, exact-status, no-redirect/no-credential, bounded,
  strict-JSON and cache-bypassing headers/nonce semantics. Live metadata must
  equal the validation-bound `database_last_modified` and the bound manifest
  pre-scan/post-scan consistency evidence must verify coherently; metadata fetch
  failure, schema failure or timestamp mismatch fails closed before remote
  mutation or stops remaining unuploaded assets, requiring fresh validation.
  Database age older than seven days is warning-only at publication too.
  Timestamp equality remains metadata consistency, not cryptographic database
  or scanner integrity and not proof that unknown vulnerabilities are absent.
- **Privileged publication environment and approval contract.** The active
  `publish` job verifies exact environment ID/name (`release-publish`,
  `31557730650`), reviewer `loxley`/`837283`, `prevent_self_review=false`,
  `can_admins_bypass=false`, exactly one required-reviewer rule, exact main-only
  custom branch policy with no tag/wildcard policy (`71921454` observed in
  E.5C), and exact run approval. QA-GO-01E.5C controlled hosted validation run
  `50791822479` confirmed that the actual workflow `GITHUB_TOKEN` with read-only
  `actions: read`, `contents: read` and `security-events: read` receives HTTP
  200 from the environment, deployment-branch-policy and run-approval GET
  endpoints; the temporary probe was removed during E.6 activation. Missing
  environments can be auto-created without protections; the guard fails closed
  before mutation if protection is empty/unprotected or drifted.
  Environment/approval and mutable eligibility are rechecked after approval,
  before mutation and immediately before final publication. Write-capable hosted
  publication completed for the protected v0.6.1 release in workflow run
  `50801603851`; failure and recovery paths remain covered by offline regression
  tests rather than destructive hosted exercises.
- **Publication state machine and conservative recovery.** After read-only
  eligibility verification, the exact sequence is: create lightweight tag at
  exact source SHA; verify tag target; create draft release with validated
  title/body/prerelease/`make_latest`; verify draft metadata/empty inventory;
  upload exactly seven validated assets sequentially; verify complete draft
  inventory (exact names/sizes/`state=uploaded`/non-null matching `sha256:`
  digests); final rechecks; final PATCH publish; verify published state, tag,
  assets and latest semantics. Stable uses `make_latest=true`; prerelease uses
  `make_latest=false` and must not move latest. Upload destinations must be
  exact trusted `https://uploads.github.com/repos/loxley/aerolatch/releases/{id}/assets`;
  unexpected hosts/schemes/userinfo/paths/queries/fragments and redirects fail
  closed without credential/byte disclosure. No rebuild, rescan, regeneration,
  execution, overwrite, force-update, DELETE, blind retry or automatic
  destructive recovery is allowed. Ambiguous tag/draft/asset mutations perform
  bounded read-only reconciliation, record observed remote state and stop
  without adopting matching objects or continuing. Ambiguous final PATCH accepts
  reconciled success only when exact published metadata/tag/assets/latest state
  is verified; otherwise reports observed state. States distinguish failure
  before remote publication, partial remote state, unknown outcome,
  published-but-verification-failed and published-and-verified; later
  verification failure never claims a release was unpublished. All cleanup,
  recovery mutations and subsequent publication attempts require separate
  explicit authorization.
- **Residual limitations and operational constraints.** Publication is
  fail-closed and stops on partial or ambiguous remote state; no automatic
  retry, overwrite, force-update, deletion or destructive recovery is
  implemented, and recovery requires separate explicit authorization. The
  legacy tag-triggered `release.yml` file remains in the repository but its
  workflow is disabled (`disabled_manually`); historical release eligibility
  remains unresolved and existing published artifacts, including the `v0.6.0`
  Windows binaries, require replacement through a new validated release. Tag
  creation remains intentionally unrestricted; the existing
  `release-tag-immutability` ruleset protects existing tags from deletion,
  update and non-fast-forward, and native immutable releases are enabled with
  `v0.6.1` immutable and verified with release and asset attestations while
  historical releases remain mutable. No additional rulesets are added by
  activation. Single-maintainer approval of the
  `release-publish` environment is a single-person approval, not independent
  dual control; environment protection drift is not automatically fail-closed and
  maintainers must verify settings manually before dispatch/approval. Repository
  administrators retain settings-level control over workflows, environments and
  rulesets. Write-capable hosted publication (tag creation, draft/asset upload
  and final PATCH) completed for the protected v0.6.1 release in workflow run
  `50801603851`; read-only token access was verified in E.5C, and failure/
  recovery paths plus the runtime guards and state machine remain covered by
  offline regression tests. Existing `deployment: false` plus branch-policy
  behavior, destructive tag-ruleset enforcement and historical-ref workflow
  suppression have not been exercised destructively. Native immutable releases
  are enabled for future releases; do not change immutable-release settings or
  configure additional rulesets as part of routine release operation without
  separate maintainer authorization.

Local release security regression tests are offline and deterministic:

```sh
python3 -m unittest -v scripts/test_release_security.py
```

## AI review

[Pullfrog](https://pullfrog.com) is an independent, advisory reviewer for human
pull requests through `.github/workflows/pullfrog.yml`. The workflow maps the
repository `OPENCODE_API_KEY` GitHub Actions secret into the agent step and
selects the `opencode-go/deepseek-v4.1-flash` model for an OpenCode Go
subscription. DeepSeek through OpenCode Go requires enabling the Global region
in the workspace's OpenCode privacy settings.

The workflow sets the Pullfrog action's `push: disabled` input so the action
does not publish commits or pushes to the repository. Pullfrog is expected to
remain advisory: it must not implement changes, commit, push, approve, or merge
pull requests. Normal review comments and advisory status reporting remain
permitted. This workflow input controls code pushes from the action; it does not
by itself restrict every possible GitHub App operation. CI, the coverage gates,
CodeQL, and the `protect-main` ruleset remain independent enforcement
mechanisms.

Pullfrog is not a required merge check. Merge requirements remain enforced by
the `protect-main` ruleset together with CI, the coverage gates, and CodeQL as
documented in [quality gates](quality.md).

`AGENTS.md` and the existing project documentation provide shared project
standards. Reviewer-specific instructions and repository-specific review
criteria are maintained through supported Pullfrog console configuration. That
console configuration is externally managed and must be verified separately
from repository files; its current values are not asserted here. Review
triggers, bot filtering, and model selection are maintained through the
Pullfrog console and the existing workflow inputs; they are unchanged by the
push restriction.

## Create a release

Release publication uses the manual protected `release-publish.yml` workflow
(`Release validation`) initiated from `main`. The legacy tag-triggered
`.github/workflows/release.yml` workflow file remains in the repository, but the
legacy `Release` workflow is disabled (`disabled_manually`) in repository
settings and must not be used for new publication.

1. Merge the release changes into `main` and wait for **CI passed** and the
   required CodeQL analysis. The published source must be the exact current
   `main` commit and tree.
2. Verify repository protections, the `release-publish` environment reviewer
   (`loxley`/`837283`), main-only branch policy, disabled administrator bypass,
   no environment secrets/variables, and the active
   `release-tag-immutability` ruleset before dispatch or approval.
3. From a clean up-to-date `main`, choose an unused canonical SemVer version tag
   with forward precedence over all published releases, then dispatch:
   ```sh
   gh workflow run release-publish.yml \
     --repo loxley/aerolatch --ref main -f version=v0.7.0
   ```
4. Monitor the five jobs (`preflight`, `build`, `validate`, `prepare`,
   `publish`). The maintainer must manually approve the `release-publish`
   environment gate for the exact run; neither the workflow nor an agent may
   approve on the maintainer's behalf. Single-maintainer approval is a
   single-person action, not independent dual control.
5. The workflow validates exact preflight evidence, builds once, validates all
   six archives and binaries with six-target binary-mode `govulncheck v1.11.0`,
   prepares the canonical publication authorization binding, and the privileged
   `publish` job creates the lightweight tag and release and uploads the exact
   seven validated assets. No rebuild, rescan, recompression or binary execution
   occurs under write permissions.
6. Publication is fail-closed. Ambiguous or partial tag, draft or asset
   mutations stop with bounded read-only reconciliation and never adopt matching
   objects or continue blindly. No automatic retry, overwrite, force-update,
   deletion or destructive recovery exists; cleanup or another publication
   attempt requires separate explicit authorization.

Write-capable hosted publication completed for the protected v0.6.1 release in
workflow run `50801603851`; failure/recovery paths and the runtime guards and
state machine remain covered by offline regression tests. Existing `v0.6.0`
Windows binaries and other published
artifacts are not remediated by this workflow and require replacement through a
new validated release. Tag creation remains intentionally unrestricted; only
updates, deletion and non-fast-forward changes to existing tags are blocked by
the tag ruleset. Native immutable releases are enabled with `v0.6.1` immutable
and verified with release and asset attestations while historical releases
remain mutable.

## Validate locally without publishing

Install [GoReleaser](https://goreleaser.com/install/) **v2.20.6**, matching the
workflows, and use the latest stable Go. From the repository root:

```sh
go mod download
go mod verify
go mod tidy -diff
go vet ./...
go test -race -covermode=atomic -count=1 -timeout=5m \
  -coverpkg=./... -coverprofile=coverage.out ./...
python3 scripts/coverage_gate.py \
  --profile coverage.out \
  --baseline .github/coverage-baseline.json
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 -color
go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 GOTOOLCHAIN=local \
    govulncheck -mode=source -scan=symbol ./...
done
goreleaser check
goreleaser release --snapshot --clean --skip=publish
```

See [quality gates](quality.md) for the pinned staticcheck, ShellCheck, zizmor,
Gitleaks, and CodeQL checks, coverage artifacts, and baseline update process.

Check formatting with `gofmt -l .`; it should print no files. Snapshot packaging
builds all six targets into the ignored `dist/` directory without creating tags,
uploading assets, or publishing a release. It can run before the first version
tag exists. `--clean` replaces the previous `dist/` output.

On Linux, verify every generated archive:

```sh
(cd dist && sha256sum --check checksums.txt)
```

The `release-snapshot` artifact from CI contains the same platform/archive layout
and can be downloaded to try binaries before a release.

## Maintenance

The **CI passed** job fails if any prerequisite fails or is skipped. Select this
check in a GitHub ruleset or branch protection rule to require the entire CI
suite before merging. Repository rules are configured separately from workflow
files.

Weekly runs also check for newly disclosed reachable vulnerabilities using the
current Go vulnerability database across all six release targets with
`govulncheck v1.11.0` and release-compatible `CGO_ENABLED=0` source scanning.
Source scans are Linux-hosted cross-target analysis, not native execution or
release-binary validation; they preserve non-reachable package/module findings
in reports/artifacts, fail on reachable symbol findings, use the host Go version
for standard-library matching, and depend on live network access to the
canonical database without an independent freshness guarantee. The release
matrix drift validator compares `.goreleaser.yaml` against the scanner matrix
and fails closed on matrix/CGO/tag/override/configuration-shape changes; update
the orchestrator matrix/validator, regression tests, and documentation together
when intentionally changing release targets or build settings. The pinned
`govulncheck`, `staticcheck`, `actionlint`, `zizmor`, `ShellCheck`, `Gitleaks`,
GoReleaser, and CodeQL versions are recorded in CI and
[quality gates](quality.md). Keep these versions aligned when updating them;
keep the pinned GoReleaser version aligned in both workflows and this document,
and validate a snapshot after changing it. Dependabot updates Action references,
not tool version inputs or versions embedded in shell commands or checksummed
release assets.

Dependabot security updates are separate from routine scheduled version
updates and remain subject to required checks and maintainer review. Security
fixes should receive timely, evidence-based assessment. Prefer explicit
vulnerability triage over blanket automatic dismissal; a zero Dependabot alert
count does not prove the absence of vulnerabilities. Automatic approvals and
automatic merging are not part of Aerolatch's dependency maintenance policy.

Dependabot alert coverage for SHA-pinned GitHub Actions has documented
limitations. Do not weaken SHA pinning to obtain additional alert coverage.
Weekly version updates, immutable action pins, existing workflow security
scanners, and maintainer review remain complementary protections; workflow
security scanners are not a complete replacement for dependency vulnerability
advisory coverage.
