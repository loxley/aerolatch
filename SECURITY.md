# Security Policy

## Supported Versions

| Version | Supported |
| --- | --- |
| Latest published stable release | Yes |
| Older releases | No |
| Prereleases | No |

Security fixes target only the latest published stable release. There are no
routine security backports for older releases. Reports concerning unsupported
versions remain welcome.

When reporting a vulnerability, please check whether it still affects the latest
published stable release; you do not need to upgrade before reporting.

## Reporting a Vulnerability

Do not report undisclosed vulnerabilities through public issues, pull requests,
or discussions. Do not disclose vulnerability details publicly before a fix or
advisory is available.

Report vulnerabilities privately through
[GitHub Private Vulnerability Reporting](https://github.com/loxley/aerolatch/security/advisories/new).

Include, when possible:

- affected Aerolatch release or commit;
- affected operating system and architecture;
- vulnerability description;
- reproduction steps or a proof of concept;
- expected security impact;
- optional remediation guidance.

Do not include real credentials, API tokens, or sensitive third-party data. Use
redacted examples.

Reports are handled privately through GitHub Security Advisories. Confirmed
vulnerabilities are handled through the normal validated release process, and
disclosures are published as GitHub Security Advisories when appropriate. No
response-time or remediation SLA is provided.

Please use coordinated disclosure and allow reasonable time for investigation
and remediation before public disclosure.

## Scope

This policy covers the Aerolatch source code, release workflow and
configuration, and published release assets in this repository. If a
vulnerability originates in a dependency or external service and does not
specifically affect Aerolatch, report it upstream; report it here if it affects
an Aerolatch release.

See [quality gates](docs/quality.md) for the repository's security and validation
controls, and [release policy](docs/releases.md) for release validation,
verification, and publication procedures.
