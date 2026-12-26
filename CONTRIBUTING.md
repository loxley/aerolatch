# Contributing to Aerolatch

## Introduction and contribution scope

Aerolatch is a small Go CLI maintained as a single-maintainer, public project.
Bug reports, reproduction details, bug fixes, focused features, tests,
documentation suggestions, and tooling improvements are welcome, subject to
the licensing and contribution-term considerations below.

Tests must remain deterministic and must not require live credentials, paid
accounts, or network access to external providers. Prefer local fixtures and
mocked transports. Keep each contribution focused on a clear problem and avoid
unrelated changes in the same pull request.

## Development prerequisites and getting started

- Go: use a supported, patched Go toolchain and at least the minimum version
  declared in the target branch's `go.mod` (currently Go 1.26.12). CI enforces
  that exact minimum on Linux and tests the latest stable Go on Linux, macOS,
  and Windows. See the [release and toolchain policy](docs/releases.md).
- Python 3: used by the coverage-gate and Go-version-policy tests and terminal
  smoke tooling.
- Git and a shell environment. GitHub CLI (`gh`) is optional for opening pull
  requests and inspecting checks.
- Node.js 22+ with built-in `WebSocket` and `fetch`, plus Chromium or Google
  Chrome, for the HTML playback-core and headless browser tests. No npm
  packages, `package.json`, or bundler are required.

### Maintainers with repository write access

Create a topic branch directly in the repository from `main`:

```sh
git switch main
git pull --ff-only origin main
git switch -c feature/short-description
```

### External contributors

External contributors do not have write access to `loxley/aerolatch`. Use a
fork and open a pull request against `loxley/aerolatch:main`:

```sh
git clone https://github.com/<your-account>/aerolatch.git
cd aerolatch
git remote add upstream https://github.com/loxley/aerolatch.git
git fetch upstream
git switch -c feature/short-description upstream/main
git push -u origin feature/short-description
```

Keep your fork's topic branch synchronized with upstream before updating a
pull request.

Rebase workflow:

```sh
git fetch upstream
git rebase upstream/main
git push --force-with-lease
```

Alternative merge workflow:

```sh
git fetch upstream
git merge upstream/main
git push
```

`--force-with-lease` is appropriate only when updating a contributor-owned
topic branch after rewriting its history. Coordinate with collaborators before
rewriting shared branch history, and never force-push the protected `main`
branch. Squash-only merging into `main` does not prohibit merging upstream
changes into a topic branch.

Before significant external code contributions, confirm scope with the
maintainer and review the licensing and contribution terms below.

Download modules with `go mod download`.

## Local development, build, and test workflow

Build the CLI with `go build -o aerolatch .`, then run `go test -race ./...` and
`go vet ./...` as the basic local checks. See [README.md](README.md#development)
for the development notes and opt-in terminal test helpers, and
[docs/quality.md](docs/quality.md) for formatting, module consistency, coverage
gates, static and security analysis, PTY smoke checks, and the full validation
commands. CI and release workflows are described in
[docs/releases.md](docs/releases.md).

Tests use local fixtures and mocked transports; they should not need external
API access or real API keys. Run the checks relevant to your change and record
what you actually ran.

## Branch naming and focused commits

- Create a short topic branch from `main`. Recent branches use prefixes such as
  `feature/`, `fix/`, `docs/`, and `chore/`; follow the repository's existing
  style.
- Keep commits and pull requests focused. Separate refactoring from behavior
  changes where practical, and include related tests and documentation in the
  same pull request.
- Recent history uses short prefix-style commit subjects (for example `fix:`,
  `feat:`, `docs:`, and `ci:`). Matching the surrounding style is helpful, but
  a specific commit-message convention is not enforced.
- Pull requests are squash-merged, so the pull request title and description
  become the commit record on `main`.

## Go coding conventions and maintainability

- Follow standard Go formatting with `gofmt`; use `go vet` and keep the existing
  package and file structure.
- Keep packages small and cohesive under `internal/`, with tests alongside the
  packages they cover. Prefer the standard library and simple, maintainable
  designs over new dependencies or unnecessary abstractions.
- Handle errors explicitly, preserve existing CLI and JSON compatibility unless
  a breaking change is intentional and documented, and follow the existing
  context and cancellation patterns in network and terminal code.
- Update affected documentation when behavior, flags, schemas, or configuration
  change.

## Testing, regression prevention, and quality requirements

- Add or update tests for behavior changes. Bug fixes should include a
  regression test when practical.
- Keep tests deterministic and offline: use local fixtures and mocked
  transports rather than live API calls, live credentials, or paid accounts.
- Run the relevant checks from [docs/quality.md](docs/quality.md), including
  the coverage gate when changing Go production code. Do not weaken, delete,
  skip, or bypass tests, coverage thresholds, static analysis, CodeQL, or other
  security controls to make a change pass.
- All required CI and CodeQL status checks must pass before merge. CI covers the
  quality, test, coverage, static-analysis, security, terminal-smoke, and
  release-packaging checks; the separate CodeQL workflow performs Go analysis
  and uploads results to GitHub code scanning. A green CodeQL workflow is not a
  guarantee of zero findings; SARIF results and code-scanning alerts remain
  visible in the Security tab. See [docs/quality.md](docs/quality.md) for the
  authoritative checks, policy, and coverage rules.
- Never claim validation passed unless you observed the result. If a check was
  not run or is still pending, say so explicitly in the pull request.

## Pull request preparation

- Use [`.github/PULL_REQUEST_TEMPLATE.md`](.github/PULL_REQUEST_TEMPLATE.md) for
  pull requests. Fill in the sections that apply and mark non-applicable
  sections `N/A` with a short reason.
- Describe the motivation and behavior changes, link related issues or task
  references, assess breaking changes, and record actual validation evidence
  and CI/CodeQL results.
- Keep the pull request branch up to date with `main`. Branch protection
  requires checks to pass on the current branch state.
- Resolve review conversations before merging. If a review finding is not
  adopted, explain why in the pull request conversation.
- Dependabot updates keep their generated descriptions; the pull request
  template is intended for human and AI-assisted contributions.

## AI-assisted contributions

AI-assisted contributions are welcome when they meet the same quality, testing,
documentation, and security requirements as any other change. Authors remain
accountable for the entire submitted change, including:

- understanding and reviewing generated code and text;
- verifying tests, dependencies, compatibility, and edge cases;
- checking that no secrets, credentials, or private data were introduced; and
- responding to review findings with evidence or justification.

AI coding agents must not bypass repository protections, expand the approved
scope of a task, or merge pull requests without explicit maintainer
authorization. Disclose material AI assistance in the pull request notes when
it helps reviewers assess the change. Do not paste credentials, private data,
or unreviewed confidential material into prompts or commits.

## Dependency changes and cost policy

- Prefer the standard library and existing dependencies. Add a new dependency
  only when it provides clear value that does not justify maintaining the code
  locally, and explain the reason and trade-offs in the pull request.
- Keep dependency changes isolated and focused. Update `go.mod` and `go.sum`
  with the Go toolchain and verify module consistency with the checks in
  [docs/quality.md](docs/quality.md).
- Do not introduce a mandatory paid service, subscription, or additional
  infrastructure cost for building, testing, or using the project. Preserve
  existing optional provider integrations and keep optional integrations
  optional, documented, and outside the default test path.
- Tests must remain deterministic and must not require live credentials, paid
  accounts, or external provider access.
- Dependabot proposes weekly version updates for Go modules and SHA-pinned
  GitHub Actions in `.github/dependabot.yml`. Routine minor and patch updates
  are grouped separately by ecosystem; eligible major updates are reviewed
  individually. Minor and patch classifications do not guarantee backward
  compatibility, and Go modules using `v0.x` versions may introduce breaking
  changes in minor updates.
- Every dependency pull request remains subject to mandatory CI, coverage gates,
  CodeQL, and repository protections, and requires maintainer review and
  explicit merge authorization. Assess dependency updates for correctness,
  compatibility, security, licensing, and unnecessary resource consumption.
- Dependency changes must preserve the approved minimum supported Go version in
  `go.mod` and must not add a `toolchain` directive unless an explicit maintainer
  decision authorizes changing that policy. The Go-version policy gate requires
  an exact canonical stable full patch version, unconditionally rejects every
  `toolchain` directive, and on pull requests evaluates policy with the trusted
  base implementation of `scripts/go_version_gate.py` after checking regular
  blob mode, Git blob integrity and syntax in an isolated temporary directory.
  The PR-checkout gate script is not executed for pull requests; there is no
  bootstrap or proposed-script fallback, and missing, invalid or inaccessible
  trusted script data fails closed. The initial QA-GO-01C PR #27 temporarily used
  a narrow one-time bootstrap exception, which has been removed. Any version or
  protected-path change requires mandatory environment authorization and
  matching CI authorization-binding validation. Routine Go dependency updates
  that preserve the approved minimum and do not modify protected enforcement
  paths do not require environment authorization.
- Any intentional Go minimum-version change, whether an increase or decrease,
  requires explicit maintainer authorization through the
  `go-policy-change` environment and documented security-support and
  compatibility justification. Changes to protected policy surfaces also require
  explicit environment authorization; those surfaces include the CI and CodeQL
  workflows, the Go policy gate scripts and tests, release workflows,
  GoReleaser configuration, and release security policy scripts and tests. The
  authoritative protected-path inventory is maintained in the
  [Go version policy and authorization section of the quality gates](docs/quality.md#go-version-policy-and-authorization);
  do not duplicate or maintain a conflicting list here. Dependabot or other
  automated updates that affect protected workflow or policy paths may therefore
  require manual environment authorization. Routine application changes and
  ordinary dependency updates that do not change the approved Go minimum or a
  protected policy surface remain subject to normal CI, CodeQL, review, and
  repository protections. Environment authorization is not merge or release
  authorization; separate maintainer review and explicit merge/release
  authorization remain required. The manual release validation/publication
  workflow and release security scripts are implemented under this policy.
  Publication is manual-dispatch only from `main` with protected
  `release-publish` environment approval, committed activation and
  environment-identity guards, and the active `release-tag-immutability`
  ruleset; the legacy `release.yml` workflow is disabled in repository settings
  while its file remains retained. Historical release eligibility remains
  unresolved, and existing published artifacts, including `v0.6.0` Windows
  binaries, require replacement through a new validated release. Maintainers
  must verify the environment configuration manually before approving or merging;
  environment approval alone does not prove the proposed version is secure or
  supported, environment drift is not automatically fail-closed, and
  single-maintainer self-approval is not independent dual control. The supported
  CI event allowlist (`pull_request`, `push`, `schedule`, `workflow_dispatch`,
  `workflow_call`) and its Python/shell implementations must stay synchronized.
  See the authoritative
  [release and toolchain policy](docs/releases.md#go-version-policy-enforcement)
  and [quality gates](docs/quality.md).
- Dependency changes should be validated with a supported, patched Go toolchain.
  Do not disable Dependabot or unpin GitHub Actions; keep Actions SHA-pinned
  according to the existing supply-chain policy.

## Security

- Never commit secrets, API keys, tokens, credentials, or customer data. Use
  dummy values in tests and test doubles for external services.
- Report security vulnerabilities privately through
  [GitHub private vulnerability reporting](https://github.com/loxley/aerolatch/security/advisories/new).
  Do not open a public issue or disclose sensitive vulnerability details
  publicly. See [SECURITY.md](SECURITY.md) for supported versions and the full
  disclosure policy.
- Security tooling, CodeQL analysis, and merge protections are part of the
  repository quality policy; see [docs/quality.md](docs/quality.md).

## Review and merging

- Pull requests must satisfy the active branch protection rules, required status
  checks, and applicable review requirements in `protect-main`. See
  [docs/quality.md](docs/quality.md) for the authoritative current rules.
- Pullfrog review is advisory and does not replace required CI/CodeQL checks or
  branch protection. It is not a required status check, and bot-created updates
  such as Dependabot pull requests are not reviewed by Pullfrog.
- Pull request branches must be up to date with `main`, and review conversations
  must be resolved before merge.
- For pull requests requiring Go policy authorization, do not use partial reruns
  to recover an authorization binding mismatch. New PR commits require fresh
  policy evaluation and authorization when applicable. Matching run-attempt
  values alone do not prove fresh human approval; until rerun approval behavior
  is verified, use a fresh workflow run and explicit maintainer approval for
  policy-changing changes.
- Merging is squash-only with linear history; merge commits and rebase merges
  are disabled. The pull request title becomes the squash commit title and the
  pull request description becomes the commit message. The repository is
  configured to delete topic branches after merge.
- Do not bypass protections or force-push over protected history. If a check
  fails, fix the change or explain the failure in the pull request.

## Licensing and contribution terms

Aerolatch is licensed under the Apache License, Version 2.0 (SPDX:
`Apache-2.0`); see [LICENSE](LICENSE). Copyright 2026 Johan Sandström. Third-party
dependency notices are provided in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

Unless you conspicuously mark a submission as "Not a Contribution", contributions
intentionally submitted for inclusion in Aerolatch are accepted under the Apache
License, Version 2.0, as described in Section 5 of the license. For significant
external code contributions, confirm scope with the maintainer before investing
significant work. External API and data service terms are separate from the
software license; see the data sources and attribution section in
[README.md](README.md#data-sources-and-attribution).
