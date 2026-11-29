# Org-wide decisions (frostyard/core ADRs)

Some conventions are decided at org level. They are ADRs in
[frostyard/core](https://github.com/frostyard/core/tree/main/docs/adr).

These ADRs bind firn. The list below says what each one binds here, and where
it lives in this repository.

## Baseline decisions

- [ADR-0018 — Org-wide agent instruction and knowledge surfaces](https://github.com/frostyard/core/blob/main/docs/adr/0018-org-wide-agent-instruction-and-knowledge-surfaces.md) — `AGENTS.md` is the canonical instruction file; `CLAUDE.md`, `GEMINI.md`, `.cursorrules` and `.github/copilot-instructions.md` are symlinks to it. Durable corrections go in the inbox ([`.memory/README.md`](../.memory/README.md)): 1 file for each record in `.memory/corrections/`.
- [ADR-0019 — Repository governance as machine-readable policy with risk tiers](https://github.com/frostyard/core/blob/main/docs/adr/0019-governance-as-code-and-risk-tiers.md) — the risk tiers are machine-readable in [`policies/agent-governance.json`](../policies/agent-governance.json), and every pull request declares one in the risk tier section of [`.github/pull_request_template.md`](../.github/pull_request_template.md).
- [ADR-0021 — SHA-pinned actions and least-privilege CI workflows](https://github.com/frostyard/core/blob/main/docs/adr/0021-sha-pinned-actions-and-least-privilege-ci.md) — the workflows in [`.github/workflows/`](../.github/workflows/) must pin every action to a full SHA with the version in a comment, set `permissions: {}` at the top level, and set `persist-credentials: false`. [`ci.yml`](../.github/workflows/ci.yml), [`risk-paths.yml`](../.github/workflows/risk-paths.yml), [`release.yml`](../.github/workflows/release.yml), [`snapshot.yml`](../.github/workflows/snapshot.yml) and [`site.yml`](../.github/workflows/site.yml) do: each sets `permissions: {}` at the top level, grants write permissions only to the job that needs them, and checks out with `persist-credentials: false` (`risk-paths.yml` checks out nothing).
- [ADR-0025 — One docs/ tree per repository, in core's four-category shape](https://github.com/frostyard/core/blob/main/docs/adr/0025-consolidate-repository-docs-into-docs.md) — all documentation lives in this [`docs/`](README.md) tree, in 4 categories, each with a `TEMPLATE.md`.
- [ADR-0029 — ACMM conformance via canonical aliases](https://github.com/frostyard/core/blob/main/docs/adr/0029-acmm-conformance-via-canonical-aliases.md) — the tool paths are alias symlinks, and `.claude/skills` is a symlink to `.agents/skills/`.
- [ADR-0040 — Publish the repository settings contract](https://github.com/frostyard/core/blob/main/docs/adr/0040-publish-the-repository-settings-contract.md) — [`SECURITY.md`](../SECURITY.md) states the support policy, and private vulnerability reporting is on.
- [ADR-0043 — Pin repository tools in mise and name the verify gate](https://github.com/frostyard/core/blob/main/docs/adr/0043-pin-repository-tools-in-mise-and-name-the-verify-gate.md) — [`mise.toml`](../mise.toml) and [`mise.lock`](../mise.lock) pin every tool the gate runs, and CI installs that same set.
- [ADR-0044 — Expose the make gate triad in every repository](https://github.com/frostyard/core/blob/main/docs/adr/0044-expose-the-make-gate-triad-in-every-repository.md) — the [`Makefile`](../Makefile) has the `verify`, `check` and `ci` targets.
- [ADR-0051 — ADRs state facts only, not the process that produced them](https://github.com/frostyard/core/blob/main/docs/adr/0051-adrs-state-facts-not-process.md) — the ADRs in [`adr/`](adr/) state facts only.
- [ADR-0068 — Label pull requests that touch high-risk paths](https://github.com/frostyard/core/blob/main/docs/adr/0068-label-pull-requests-that-touch-high-risk-paths.md) — [`risk-paths.json`](../.github/risk-paths.json) lists the high-risk paths, and [`risk-paths.yml`](../.github/workflows/risk-paths.yml) calls core's `pr-triage` workflow, which adds `risk:high` at L1 and L2.
- [ADR-0071 — Hold every code repository to one baseline](https://github.com/frostyard/core/blob/main/docs/adr/0071-hold-every-code-repository-to-one-baseline.md) — every code repository carries the baseline checklist ([spec](https://github.com/frostyard/core/blob/main/docs/specs/repository-baseline.md)). It has a [`LICENSE`](../LICENSE), a [Dependabot config](../.github/dependabot.yml), and a [`ci.yml`](../.github/workflows/ci.yml) that runs `make ci`. It has no `CODEOWNERS`.
- [ADR-0072 — Write every README to one standard](https://github.com/frostyard/core/blob/main/docs/adr/0072-write-every-readme-to-one-standard.md) — the [README](../README.md) declares its kind on line 1 and follows core's `tool` template.
- [ADR-0073 — Let CI run the `make ci` targets as separate jobs](https://github.com/frostyard/core/blob/main/docs/adr/0073-let-ci-run-the-make-ci-targets-as-separate-jobs.md) — [`ci.yml`](../.github/workflows/ci.yml) may spread the `make ci` targets over more than one job, so a failure names the target that failed.
- [ADR-0076 — Require status checks on every default branch](https://github.com/frostyard/core/blob/main/docs/adr/0076-require-status-checks-on-every-default-branch.md) — `main` requires 5 checks of [`ci.yml`](../.github/workflows/ci.yml) (`Repository gate`, `Unit Tests`, `Security Scan`, `E2E Harness Syntax`, `Graphical installer gate`), strict, and merges through a merge queue.
- [ADR-0077 — Bind `ready-for-human` to the head commit](https://github.com/frostyard/core/blob/main/docs/adr/0077-bind-ready-for-human-to-the-head-commit.md) — core's `pr-triage` workflow, called by [`risk-paths.yml`](../.github/workflows/risk-paths.yml), removes `ready-for-human` when the head commit moves after the label, and when CI at the head is not green at the moment the label is added. It is a best-effort guard, not proof of the reviewed commit: an agent still checks the review and CI at the current head before it adds the label.
- [ADR-0078 — Sort pull requests by levels L1 to L4](https://github.com/frostyard/core/blob/main/docs/adr/0078-sort-pull-requests-by-levels-l1-to-l4.md) — [`risk-paths.json`](../.github/risk-paths.json) is a version 2 list (`default_level` L3, 1 level for each glob), and the same workflow adds 1 level label, `level:L1` to `level:L4`, with `risk:high` as the alias of L1 and L2.
- [ADR-0081 — Store each correction in a file of its own](https://github.com/frostyard/core/blob/main/docs/adr/0081-store-each-correction-in-a-file-of-its-own.md) — each correction is 1 file in [`.memory/corrections/`](../.memory/README.md) in canonical form; `make verify` refuses a tree with both forms, and `make ci BASE=<ref>` also refuses a removed or renamed record, a changed record other than a filled empty `promoted_to`, and the old single corrections file
- [ADR-0089 — Run Dependabot version updates monthly, in 1 entry for each ecosystem](https://github.com/frostyard/core/blob/main/docs/adr/0089-run-dependabot-version-updates-monthly-in-one-entry-per-ecosystem.md) — .github/dependabot.yml has 1 entry for each ecosystem (`github-actions` in `/`, `gomod` with `directories` `/` and `/gui`), each with only `interval: monthly` and 1 catch-all group with no `group-by` or `applies-to`; test/dependabot.test.mjs checks it

## Release and publication

- [ADR-0012 — svu-derived versions, make bump, and the rolling dev prerelease](https://github.com/frostyard/core/blob/main/docs/adr/0012-svu-versioning-and-rolling-dev-prerelease.md) and [ADR-0053 — Name the svu config file `.svu.yml`](https://github.com/frostyard/core/blob/main/docs/adr/0053-name-the-svu-config-svu-yml.md) — [`.svu.yml`](../.svu.yml) sets the config, and the [`Makefile`](../Makefile) `bump` target runs `svu next` and pushes the tag. A nightly workflow publishes the rolling `dev` prerelease.
- [ADR-0055 — Publish Debian packages through the apt-publisher single writer](https://github.com/frostyard/core/blob/main/docs/adr/0055-publish-debian-packages-through-the-apt-publisher.md) and [ADR-0056 — The APT publisher triggers image rebuilds after packages are live](https://github.com/frostyard/core/blob/main/docs/adr/0056-rebuild-images-after-apt-publication.md) — the tag workflow sends one `publish-deb` request to frostyard/apt-publisher, which publishes the packages and dispatches snosi's rebuild. [ADR-0017](adr/0017-publish-debian-packages-through-apt-publisher.md) records the local decision.

## When they apply

- [ADR-0070 — Build tool docs sites with ProperDocs and MaterialX on GitHub Pages](https://github.com/frostyard/core/blob/main/docs/adr/0070-build-tool-docs-sites-with-materialx-on-github-pages.md) — firn has a user documentation site in `site/`, configured in [properdocs.yml](../site/properdocs.yml), built and deployed by [site.yml](../.github/workflows/site.yml), at [frostyard.github.io/firn](https://frostyard.github.io/firn/).

A Go repository uses the Go minor and the golangci-lint version in core's
`frostyard-go-repo` skill, section
[Fleet toolchain](https://github.com/frostyard/core/blob/main/.agents/skills/frostyard-go-repo/SKILL.md#fleet-toolchain).
firn's root module ([`go.mod`](../go.mod)) and the `gui/` module
([`gui/go.mod`](../gui/go.mod)) are on that Go minor, and
[`mise.toml`](../mise.toml) pins that golangci-lint version.

When you change behavior that one of these ADRs covers, update or supersede the
ADR in frostyard/core first.
