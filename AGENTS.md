# Firn

Firn installs snosi bootc OCI images from version-2 recipes, with a
built-in TUI and a separate graphical installer, `firn-gui` (nested module
`gui/`, ADR-0021).
It is a deeply-inspired GPL-3.0-only rewrite of fisherman (attribution in
`NOTICE`, rationale in ADR-0003). Start at
[docs/README.md](docs/README.md).

This file (`AGENTS.md`) is the CANONICAL agent instructions — `CLAUDE.md`,
`GEMINI.md`, `.cursorrules`, and `.github/copilot-instructions.md` are
symlinks to it, and `.claude/skills` symlinks to `.agents/skills/`
([ADR-0002](docs/adr/0002-agent-portable-instruction-surface.md)). Edit only
the canonical paths; keep content tool-agnostic.

## Skills (follow these for common tasks)

Step-by-step procedures live in [.agents/skills/](.agents/skills/); follow
them rather than improvising, whichever agent you are:

<!-- One bullet per skill: **When to use it** → [.agents/skills/<name>/SKILL.md].
Add a skill whenever you find yourself re-explaining a multi-step procedure.
Start from .agents/skills/TEMPLATE/SKILL.md. -->

- **Changing a wizard page or debugging `make e2e-tui`** →
  [.agents/skills/drive-tui-e2e/SKILL.md](.agents/skills/drive-tui-e2e/SKILL.md)
  — the tmux expect-driver is a contract with `internal/tui/wizard_pages.go`.
- **Extending or debugging any nested-VM E2E** (`e2e-tui`, `e2e-bootc-secure`) →
  [.agents/skills/nested-vm-e2e/SKILL.md](.agents/skills/nested-vm-e2e/SKILL.md)
  — includes guest isolation and artifact locations.
- **Implementing anything fisherman or snosi-install already does** →
  [.agents/skills/port-from-parents/SKILL.md](.agents/skills/port-from-parents/SKILL.md)
  — provenance, incident comments, runner seam, fake-runner tests.

## Code conventions (live — the code exists)

<!-- The most important section. Rules here must describe the code AS IT IS,
not aspirations — an agent that follows a stale rule produces broken work.
Graduate a rule into this list only when the code enforcing or exemplifying
it has landed; until then it lives in a design doc as intent.

Write rules imperatively and concretely, each with enough mechanism to be
followed without asking ("Storage only via db.Open(slug, migrations)" — not
"use the database layer"). Point at one canonical example in the code for
every structural rule. Rules that remove a degree of freedom are the
valuable ones: every choice an agent doesn't have to make is a failure mode
removed. -->

- Use `make check` (fmt + lint + test) for the quick loop and run it before
  calling any change done (ADR-0011; exemplar: frostyard/updex). Before
  pushing, run `make ci BASE=origin/main` for the full gate (substitute the
  target branch's ref if it isn't `origin/main`). `make ci` is the full local
  gate (core ADR-0083): it aggregates
  `ci-core` (the root module: `make verify`, the credential-free,
  non-mutating gate a read-only reviewer runs instead — tidy diff, the
  `THIRD_PARTY_NOTICES` check, `gofmt -l`, the pinned golangci-lint,
  `go vet`, `go test` — plus coverage, the race detector, cross-arch
  builds, and with `BASE=<ref>` the corrections records check),
  `gui-check`, and `e2e-harness-syntax` (a `bash -n` parse of each
  `test/e2e-*.sh` harness; it never runs one). `make ci` is
  prerequisites-only, and each of the 3 targets is a job of `ci.yml`,
  so CI runs every part of `make ci` and no lint or format check
  outside it (core ADR-0073, ADR-0083). Because `gui-check` is in it,
  `make ci` needs Pango and Cairo installed; `make ci-core` is the
  root-only gate. `make lint` fails naming `mise install` when
  golangci-lint is absent (core ADR-0043). Run `mise install` once to
  provision the pinned golangci-lint (and Go) from
  [`mise.toml`](mise.toml)/[`mise.lock`](mise.lock) before any target.
- `make vuln` scans both the root and `gui/` modules with the govulncheck
  pinned in `mise.toml`/`mise.lock`; the CI `Security Scan` job runs it too.
  It requires network access, so it stays outside `verify`, `check` and `ci`.
  A missing govulncheck fails with a `mise install` hint.
- `make verify` (so also `make check`, `make ci-core` and `make ci`) runs the template gate
  first: `node scripts/check-template.mjs` (agent symlinks, every doc under
  `docs/` indexed in `docs/README.md`, `.github/risk-paths.json`,
  `.memory/corrections/`, 2 hash-pinned core copies) and
  `node --test test/*.test.mjs`; it needs Node 22 or later from `mise
  install`. `scripts/check-*.mjs`, `scripts/lib/` and
  `test/check-template.test.mjs` are copies of bketelsen/agentic-template:
  never edit them here. The rule C level check of
  `scripts/check-template.mjs` is the one hand edit, until the template
  takes it. `test/risk-paths-policy.test.mjs` holds
  `.github/risk-paths.json` to `policies/agent-governance.json`: change both
  together. `.github/risk-paths.json` is a version 2 list (core ADR-0078):
  each glob has 1 `level`, `default_level` is L3, and the globs that match
  the list or the caller are L1 or L2. `.github/workflows/risk-paths.yml`
  calls core's `pr-triage` workflow, which adds the level label and
  `risk:high` at L1 and L2. `make ci BASE=<ref>` adds the corrections records
  check of `.memory/corrections/` against the base: no record removed or
  renamed, only an empty `promoted_to` filled, and the old corrections file
  does not come back. A blocking review point is fixed with a guard
  (a test that fails without the fix, or an `AGENTS.md` rule) and 1 record
  file under `.memory/corrections/` (name `<date>-pr-<N>-<words>.json`; core
  ADR-0018, ADR-0081).
- The graphical installer is the nested Go module `gui/`
  (`github.com/frostyard/firn/gui`, Go pinned in `gui/go.mod`; mygo needs 1.27.3 or
  later; ADR-0021). Root verification targets never enter it (`make vuln`
  scans both modules): changes under `gui/` also
  run `make gui-check` (tidy diff, the `gui/THIRD_PARTY_NOTICES` check,
  gofmt, the pinned golangci-lint, vet, tests), which CI's `gui` job runs
  with Go from `gui/go.mod` and which is a prerequisite of `make ci`.
  Install Pango and Cairo first (so before `make ci` too): without them
  mygo's text engine falls back to a stub that draws no text and the
  tests pass without real layout. Its field validation calls
  `recipe.Validate` on an assembled recipe
  (`gui/internal/installer/validate.go`) — never copy
  schema patterns into it. Its look is frostui's Frostyard theme
  (ADR-0022): build pages from the kit's components, colors, text styles
  and metrics (`frostui.Card`, `ColorsOf`, `ToneFill`, `Heading`,
  `RadiusChip`, ...) rather than colors and sizes of their own, add a
  helper to `gui/internal/installer/style.go` only for what the kit lacks,
  and add a new icon to `firnIcons` (`icons.go`). Changing a page:
  re-render with
  `FIRN_GUI_SNAPSHOTS=<dir> go test ./internal/installer -run TestSnapshots`
  (from `gui/`) and look at both appearances.
- The installer runs on MyGo 1.0 (ADR-0021's amendment; GTK 4 4.14 or
  later at run time): views are built once and follow the revision
  `app.rev`. After changing `app`'s state outside a handler made with
  `app.act` or a function passed to `app.post` (a test included), call
  `app.changed()`, or the window keeps showing the old state. Show state
  through `app.follow`/`app.shows`; bind controls with `app.text`/
  `app.flag` and never put a text input inside `app.follow`, which would
  remake it on every keystroke. Read the theme in a style function
  (`themed`, `s.Dynamic`), not in a view body.
- Layout follows the frostyard Go conventions with documented
  deviations (ADR-0011): `cmd/firn-cli/main.go` is the clix entry,
  `cmd/firn/` holds cobra handlers, and — deviating from SDK-first —
  the pipeline stays under `internal/` (firn's public contracts are
  the recipe schema and progress protocol, not Go APIs).
- Releases: conventional commits; `make bump` tags via svu; GoReleaser
  Pro builds `frostyard-firn` and `frostyard-firn-gui` packages (the
  latter from `gui/` with `GOTOOLCHAIN=auto`, installed alone in
  `/usr/libexec/firn-gui` because mygo deletes `.*.old-*` files beside
  its executable; the release workflow runs `make gui-check` first) plus a
  nightly `dev` snapshot. The tag workflow attests every release asset, then sends
  one unguarded `publish-deb` request to frostyard/apt-publisher, which
  publishes the `.deb` files and dispatches snosi's rebuild (ADR-0017).
  apt-publisher refuses a release with a package name its
  `config/producers.tsv` does not list for firn: register a new package
  there before the tag that ships it. Every archive and nfpm entry names
  its build `ids`. Never add a repogen publish step or a direct snosi
  dispatch; `cmd/firn-cli/release_workflow_contract_test.go` pins the workflow
  (with `go.yaml.in/yaml/v3`, test-only, sanctioned by ADR-0017). Both
  packages and archives ship `LICENSE`, `NOTICE` and the module notices
  (`THIRD_PARTY_NOTICES`, `gui/THIRD_PARTY_NOTICES`), which
  `scripts/third-party-notices.mjs` generates: run `make notices` after a Go
  dependency change, and never hand-edit them;
  `cmd/firn-cli/release_packaging_contract_test.go` pins the package
  contents (ADR-0023).
- Pipeline and domain packages (`internal/*` except the TUI) use only the
  Go stdlib plus shelling out to host tools; the sanctioned exceptions are
  the TOML decoder (ADR-0005), in the TUI layer only, the Charm stack
  (ADR-0007), and, in the `gui/` module only, mygo (ADR-0021), frostui
  (ADR-0022), and `github.com/skip2/go-qrcode`
  ([ADR-0027](docs/adr/0027-check-graphical-recovery-key-copies.md)). Do not add
  other dependencies without an ADR. The image catalog and offered user
  groups live in `internal/catalog`, shared by both frontends.
- Recipe validation is fail-closed: unknown fields, unknown enum values,
  and wrong-family fields are errors (`internal/recipe/validate.go` is the
  canonical example). New recipe fields change
  `docs/specs/recipe-schema.md` in the same commit.
- Progress events are the only user-visible output of pipeline code; new
  event types and stable codes change `docs/specs/progress-protocol.md`
  in the same commit (`internal/progress`).
- After `store_umount_failed`, give one recovery instruction: restart the
  live installer by rebooting into it before retrying. Do not suggest
  unmounting the remaining binds and retrying; an encrypted target can
  still have an open LUKS mapper. See
  [Busy container store](site/content/reference/troubleshooting.md#busy-container-store).
- User docs live in `site/content/` (ProperDocs + MaterialX, core ADR-0070);
  `make site` builds them strict. Update the affected site page in the same PR
  as a user-visible behavior change. Regenerate `site/requirements.txt` with
  `uv pip compile --universal --generate-hashes site/requirements.in -o site/requirements.txt`;
  never hand-edit it.
- Files copied or substantially derived from fisherman keep a provenance
  comment at the top identifying their origin (see `NOTICE`).

## Releases and dependencies

- Tag format: `vX.Y.Z` by convention (for example `v0.13.2`), plus the
  rolling `dev` tag and pre-release, which each nightly replaces.
- How a release starts: a tag push runs `.github/workflows/release.yml`
  (workflow name `goreleaser`), whose filter `*` matches any tag without a
  `/`, so a tag with a `/` starts nothing; it runs `make verify` and
  `make gui-check` first, then GoReleaser Pro builds the release, attests
  every asset, and sends 1 `publish-deb` request to frostyard/apt-publisher,
  which publishes the `.deb` files and dispatches snosi's rebuild (ADR-0017).
  apt-publisher accepts firn only when the tag matches the pattern
  `refs/tags/v*` in its `config/producers.tsv`, compared as a shell glob, so
  a pre-release such as `v1.2.3-rc.1` matches too. A merge to `main` also
  publishes: when the `Tests` workflow succeeds,
  `.github/workflows/snapshot.yml` runs GoReleaser `release --nightly`, which
  replaces the `dev` tag and its pre-release; and a merge touching `site/**`,
  `Makefile` or `.github/workflows/site.yml` deploys the documentation site to
  GitHub Pages (`.github/workflows/site.yml`).
- Stable release notes come from [`changelog.d/`](changelog.d/README.md)
  when the render has valid, non-empty notes; otherwise GoReleaser uses
  its generated list. The fragment check is advisory, never a required check.
- Who tags: the maintainer, with `make bump`: svu computes the next
  version, and the target creates the annotated tag and pushes it after the
  build, tests, fmt and lint and a clean tree check. Agents never tag, push
  tags or release.
- Version rule: semver computed by svu from the Conventional Commit
  subjects since the last tag. A `!` or `BREAKING CHANGE` footer is evaluated
  first and, because `.svu.yml` sets `v0: true`, bumps the minor while the
  major is 0, even when no commit is a `feat` or `fix`; otherwise a `feat`
  bumps the minor and a `fix` the patch, and `always: true` makes a patch the
  fallback when no commit calls for any bump.
- Internal dependencies:
  - `github.com/frostyard/clix` in `go.mod` and `github.com/frostyard/std`,
    `go.mod`'s indirect module dependency;
  - `github.com/frostyard/frostui` in `gui/go.mod` (the `replace` there
    points firn at the local tree, not frostui);
  - frostyard/core's pr-triage workflow, pinned to a commit, in
    `.github/workflows/risk-paths.yml`;
  - core's `scripts/lib/risk-paths.mjs` and
    `scripts/check-corrections.mjs`, copied and sha256-pinned in
    `scripts/check-template.mjs`.
- Who uses this repository: frostyard/snosi pins `frostyard-firn` and
  `frostyard-firn-gui` in `shared/firn-installer/mkosi.conf`, the single
  installer ISO for all four products; apt-publisher serves the `.deb` files
  from https://repository.frostyard.org/debian/.
- Write each fact here from the workflow, script or config that decides
  it, and use `only` or `nothing` only after checking every path that
  reaches the outcome.

## Repository boundary

<!-- What does NOT belong in this repo (secrets, personal data, generated
files that are actually build outputs, apps that belong elsewhere)? How are
releases cut? Delete the section if genuinely not applicable. -->

## Documentation rules (enforced)

Docs live in `docs/` in four categories. **Every new doc starts from its
category's `TEMPLATE.md`** and follows its structure:

- `docs/adr/` — why we decided. Immutable once Accepted; reversals are new
  ADRs that mark the old one Superseded.
- `docs/design/` — how it fits together. Living; updated in place to match
  reality.
- `docs/specs/` — exact contracts. Change only alongside implementing code.
- `docs/plans/` — order of work. Phases with "Done when" outcomes.

### Cross-linking is mandatory

A doc without its required links is incomplete — do not finish a docs change
until they exist, in both directions:

- **ADR** → links every design doc/spec it shapes, and prior ADRs it builds on.
- **Design doc** → links the ADR(s) providing its rationale, the spec(s)
  pinning its contracts, and the roadmap phase that builds it.
- **Spec** → links its motivating ADR(s) and the design doc showing where it
  fits.
- **Plan** → every phase links the design docs/specs it implements; resolved
  open questions become ADRs.

When you touch a doc, verify its links still hold (targets exist, section
anchors valid) and add the back-links on the targets. Use relative paths.

### Housekeeping

- When removing a compatibility window or cutoff, search the whole tracked
  tree for the old terms, including summaries and link text in `site/content/`.
  Keep accurate history, accepted ADRs, and existing link anchors.
- When retiring or replacing an implementation helper, search the tracked
  docs for the old symbol. Link to the implementing source file rather than
  naming a helper that is not part of the documented contract.
- New doc ⇒ add a line to the index in [docs/README.md](docs/README.md).
- New significant decision ⇒ new ADR *first*, then update the affected design
  docs/specs in the same change.
- Convert relative dates ("next weekend") to absolute dates in all docs.
  When an ADR status notes a partial supersession, keep the acceptance
  date next to "Accepted" and date the superseding decision separately.
- Before a README rewrite drops a fact, move it to `docs/` or `AGENTS.md`,
  checked against the code, and list where each old section went (core
  ADR-0072). A flag reference names every flag the code registers, or says
  which ones it covers.
