# CI and releases

## Workflow layout

- `.github/workflows/ci.yml`: read-only quality, Go-version policy, test,
  coverage, security, static-analysis, and release-packaging checks on pull
  requests, `main`, manual dispatch, and a weekly schedule. It is also reusable
  by the release workflow.
- `.github/workflows/codeql.yml`: CodeQL Go code scanning with required merge
  protection for high/critical findings on public repositories.
- `.github/workflows/release.yml`: validates a pushed version tag, runs the full
  CI workflow against that exact tagged commit, then publishes using GoReleaser.
- `.goreleaser.yaml`: builds and archives Linux, macOS, and Windows binaries for
  amd64 and arm64, with CGO disabled, SHA-256 checksums, and commit-based notes.
  The mandatory security job validates this target matrix and build settings and
  runs cross-target source vulnerability scanning for the same six targets.
- `.github/dependabot.yml`: weekly Actions and Go dependency update PRs.
- `.github/CODEOWNERS` and `.github/coverage-baseline.json`: ownership and the
  measured coverage baseline for the quality gates.
- [Quality gates](quality.md): thresholds, coverage ratchet, changed-line and
  new-package rules, security tools, and local validation commands.

Tests use fixtures and mocked transports. No flight-provider secrets are needed.
Only the publishing job has `contents: write`; it uses the built-in
`GITHUB_TOKEN`, so no personal access token is required. Checkout credentials are
not persisted. Actions are pinned to commit SHAs.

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
  `.github/workflows/ci.yml`, `.github/workflows/codeql.yml`,
  `.github/workflows/release.yml`, `.github/workflows/release-publish.yml`,
  `.goreleaser.yaml`, `scripts/go_version_gate.py`,
  `scripts/release_security.py`, `scripts/test_go_version_gate.py`, and
  `scripts/test_release_security.py`. For renames, both source and destination
  paths are inspected. Routine Go dependency updates that preserve the approved
  minimum and do not modify protected paths do not require environment
  authorization. Dependabot GitHub Actions updates that modify protected
  workflows, including release workflows, intentionally require maintainer
  environment authorization. Protected release workflow, release configuration,
  and future release security script/test paths require authorization because
  they control or will control release building, publication, scanning, and
  enforcement.
- The QA-GO-01E.2 expansion adds the release policy surfaces to the original
  four protected paths, for nine protected paths total. The pull request that
  implements this expansion is evaluated by the original trusted base policy
  on `main`, which recognizes only the original four paths; the expanded
  workflow allowlists remain compatible with valid outputs from that original
  policy. The expanded nine-path policy becomes authoritative only after that
  pull request is merged. This expansion does not implement release binary
  validation: the release security workflow and helper scripts remain future
  work, and historical release eligibility remains unresolved. Release workflow
  and `.goreleaser.yaml` changes are protected now, but publication is not yet
  protected by a release binary validation gate.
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
  latest stable Go.
- `CI passed` preserves its required-check name and aggregates all prior
  mandatory jobs plus `go-policy` and `test-minimum`. It runs with `always()`
  and fails closed on unexpected skips, missing/malformed outputs, unexpected
  approval-job execution, binding mismatches, failed jobs or cancelled jobs.
  When `approval_required` is exactly `false`, `go-policy-approval` must be
  exactly `skipped`; when exactly `true`, it must be exactly `success` with all
  authorization fields matching policy outputs and current workflow context,
  including run ID and run attempt.
- **CLI and output schema compatibility.** The gate script's `evaluate`,
  `verify-actual` and `aggregate` commands, their flags, GitHub output keys,
  protected-path and approval-reason allowlists, SHA/version formats and
  workflow binding field names are CI interfaces consumed by shell validation
  in `.github/workflows/ci.yml`. Future changes must preserve these interfaces
  or update all workflow consumers, tests and documentation together in a
  reviewed change; do not add a permanent fallback that executes untrusted
  proposed implementations.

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
The existing read-only workflow token lacks the documented REST permission to
verify environment protection or approval history, and anonymous public API
access is not used as a security-critical runtime mechanism. Maintainers must
therefore verify the environment manually before approval and merge and treat
any drift or auto-created unprotected environment as unauthorized until repaired
and a fresh run is approved.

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
unresolved and is retained for later QA-GO-01E work. Protected-path
authorization now covers the release workflow and release configuration
surfaces, but it does not by itself enforce historical-tag eligibility or
implement release binary vulnerability validation.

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

Merge the release changes into `main` and wait for **CI passed**. From a clean
working tree, select the desired version and push its annotated tag:

```sh
git switch main
git pull --ff-only origin main
git tag -a v0.1.0 -m "Aerolatch v0.1.0"
git push origin v0.1.0
```

This starts the **Release** workflow. The tag must point to a commit contained in
`main`. After the checks pass, GoReleaser publishes a GitHub Release containing:

- `aerolatch_0.1.0_linux_amd64.tar.gz`
- `aerolatch_0.1.0_linux_arm64.tar.gz`
- `aerolatch_0.1.0_darwin_amd64.tar.gz`
- `aerolatch_0.1.0_darwin_arm64.tar.gz`
- `aerolatch_0.1.0_windows_amd64.zip`
- `aerolatch_0.1.0_windows_arm64.zip`
- `checksums.txt`

Archives contain the executable, README, screenshot, and usage documentation.
Release notes are generated from commits since the previous tag; the first
release uses the available commit history.

Use a tag such as `v0.2.0-rc.1` for a prerelease. It is marked as a prerelease and
does not become the latest stable release. Use a new version tag for each release;
published tags should stay associated with their original commits.

Watch progress in the repository's **Actions** tab or with GitHub CLI:

```sh
gh run list --workflow release.yml
gh release list
```

If a run fails because of a transient service problem, rerun the failed jobs from
Actions. If a code or configuration fix is needed, merge the fix and use a new
version tag.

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
