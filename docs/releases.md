# CI and releases

## Workflow layout

- `.github/workflows/ci.yml`: read-only quality, test, coverage, security,
  static-analysis, and release-packaging checks on pull requests, `main`, manual
  dispatch, and a weekly schedule. It is also reusable by the release workflow.
- `.github/workflows/codeql.yml`: CodeQL Go code scanning with required merge
  protection for high/critical findings on public repositories.
- `.github/workflows/release.yml`: validates a pushed version tag, runs the full
  CI workflow against that exact tagged commit, then publishes using GoReleaser.
- `.goreleaser.yaml`: builds and archives Linux, macOS, and Windows binaries for
  amd64 and arm64, with CGO disabled, SHA-256 checksums, and commit-based notes.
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
Raising the minimum version or changing the toolchain policy requires explicit
maintainer approval.

A `go` directive is a minimum language/toolchain compatibility requirement, not
a guarantee that every toolchain used to build Aerolatch is patched or secure.
The Linux minimum-version job reads the `go.mod` file from the proposed revision
and tests source compatibility with automatic toolchain upgrades disabled; it
checks compatibility with that file and is not an independent trusted-baseline
enforcement of minimum-version changes.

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
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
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
current Go vulnerability database. The pinned `govulncheck`, `staticcheck`,
`actionlint`, `zizmor`, `ShellCheck`, `Gitleaks`, GoReleaser, and CodeQL
versions are recorded in CI and [quality gates](quality.md). Keep these versions
aligned when updating them; keep the pinned GoReleaser version aligned in both
workflows and this document, and validate a snapshot after changing it.
Dependabot updates Action references, not tool version inputs or versions
embedded in shell commands or checksummed release assets.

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
