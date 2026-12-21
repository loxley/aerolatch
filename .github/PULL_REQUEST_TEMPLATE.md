> **Completing this template:** Preserve the section headings and standard
> checklist wording, describe the actual change, and record only observed
> results using **Passed**, **Failed**, **Pending**, **Not run**, or **N/A**.
> **N/A** means **Not applicable**: it explains why a check does not apply and
> does not waive applicable mandatory quality gates; never claim a check passed
> unless you observed it. Explain any unchecked quality checklist item inline
> by appending its status and reason without rewriting the statement.

<!--
Evidence status terms:
- Passed — observed success (example: `go test ./...`).
- Failed — observed failure; include the error or run link (example: CI test job).
- Pending — still running or awaiting review/approval (example: CodeQL; run link).
- Not run — intentionally not executed; state why (example: manual smoke).
- N/A — not applicable; state why (example: coverage gate for docs-only).
N/A does not waive applicable mandatory CI, CodeQL, coverage, security, or
governance gates.

Checklist checkboxes:
- `[x]` in Type of change means selected; in Quality checklist it means
  completed or verified and supported by evidence above.
- `[ ]` means not completed/verified, Failed, Pending, Not run, or N/A.
-->

## Summary and motivation

<!-- What problem or use case does this solve, and why is this approach appropriate? -->

## Type of change

<!--
Mark all that apply. Use Documentation for docs-only changes and Dependency or
tooling update for dependency/tool updates.
-->

- [ ] Bug fix
- [ ] New feature or enhancement
- [ ] Documentation
- [ ] Refactor or maintenance
- [ ] Dependency or tooling update
- [ ] CI, quality, or security
- [ ] Other (describe):

## Related issues or tasks

<!-- Link issues or task references; write N/A if none. -->

## Implementation changes

<!--
Key behavior, affected files, and design decisions. For docs-only changes list
updated pages and note no code impact. For dependency/tooling updates identify
affected packages or actions and the reason. Call out deliberately deferred
work.
-->

## Testing and validation evidence

<!--
Use the status terms above with evidence or reasons. For docs-only changes mark
inapplicable code/package checks N/A with the reason. For dependency or
application changes list the commands and targets actually run. State CI,
CodeQL, and review separately and link runs when available.
-->

- **Automated tests / local checks:**
- **Manual / smoke validation:**
- **CI:**
- **CodeQL:**
- **Review:**

## Breaking-change assessment

<!-- User-visible behavior, API, schema, compatibility, release, or migration impact. Write `None` if there is no breaking change. -->

## Security, performance, and configuration impact

<!-- Describe concrete impact and mitigations, or write N/A with a reason. Do not include secrets, tokens, credentials, or customer data. -->

- **Security:**
- **Performance:**
- **Configuration / operations:**

## Quality checklist

<!--
Check `[x]` only for completed/verified items supported by evidence above.
Explain unchecked quality checklist items inline: leave `[ ]` for Failed,
Pending, Not run, or N/A and append the status and reason after the unchanged
statement, for example:
`- [ ] Tests added or updated for behavior changes. — N/A: documentation-only change`
Do not restate coverage thresholds here; see docs/quality.md.
-->

- [ ] Change is focused on the stated request; unrelated work is deferred or noted.
- [ ] Tests added or updated for behavior changes.
- [ ] Relevant local checks run and results recorded above. See the authoritative [quality gates](https://github.com/loxley/aerolatch/blob/main/docs/quality.md).
- [ ] Coverage baseline or gate changes are intentional and validated.
- [ ] Documentation updated for behavior, configuration, or user-facing changes.
- [ ] Security and dependency implications reviewed; no secrets or credentials added.
- [ ] Breaking-change impact assessed above.
- [ ] Review findings have been addressed or justified.
- [ ] Existing quality and security protections have not been weakened. Any intentional policy changes are explicitly documented and validated.
- [ ] CI status verified before claiming checks passed.

## Known limitations and additional notes

<!-- Known gaps, follow-ups, rollout notes, or extra context; write N/A with a short reason if none. -->
