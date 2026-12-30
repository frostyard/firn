# Documentation

For installation guides and user reference, see the [firn documentation site](https://frostyard.github.io/firn/).

Docs are split by the question they answer:

| Directory | Question | Contents |
| --- | --- | --- |
| [adr/](adr/) | **Why** did we choose this? | Architecture Decision Records — immutable once accepted; superseded, never edited |
| [design/](design/) | **How** does it fit together? | Living documents describing the current architecture |
| [specs/](specs/) | **What exactly** is the contract? | Precise, testable interface definitions |
| [plans/](plans/) | **When/in what order** do we build? | Roadmaps and phase plans; updated as work lands |

## Index

### Org-wide decisions

- [Org-wide decisions (frostyard/core ADRs)](org-adrs.md) — the org-level
  decisions that bind this repository, and where each one lands here

### Decisions (ADRs)

- [0029 — Save the supported startup keyboard hint (Proposed)](adr/0029-save-the-supported-startup-keyboard-hint.md)

- [0028 — Explain the startup keyboard layout at passphrase entry (Proposed)](adr/0028-explain-startup-keyboard-layout-at-passphrase-entry.md)
- [0001 — Record architecture decisions](adr/0001-record-architecture-decisions.md)
- [0002 — Agent-portable instruction surface](adr/0002-agent-portable-instruction-surface.md)
- [0003 — Rewrite fisherman as firn rather than hard-forking](adr/0003-rewrite-fisherman-as-firn.md)
- [0004 — Single installer for all snosi images, UEFI floor, optional security features](adr/0004-single-installer-scope-and-support-matrix.md)
- [0005 — Versioned, sectioned TOML recipe as the single configuration surface](adr/0005-toml-recipe-model.md)
- [0006 — Install-time, offline-first flatpak provisioning on both paths](adr/0006-install-time-offline-first-flatpaks.md)
- [0007 — TUI-only frontend in a single binary, one progress protocol (amended by 0021)](adr/0007-tui-only-frontend-single-binary.md)
- [0008 — /var filesystem choice for A/B installs (Superseded by 0016)](adr/0008-ab-var-filesystem-choice.md)
- [0009 — A/B installs run only against an isolated partition namespace (Superseded by 0016)](adr/0009-ab-installs-require-partition-isolation.md)
- [0010 — One installer ISO for all image families, built in the snosi repo](adr/0010-single-installer-iso-in-snosi.md)
- [0011 — Adopt the frostyard Go repository conventions](adr/0011-adopt-frostyard-go-conventions.md)
- [0012 — Run bootc installs from the RAM installer over containers-storage](adr/0012-bootc-install-from-ram-installer.md)
- [0013 — btrfs /var on A/B requires a filesystem-agnostic image mount (Superseded by 0016)](adr/0013-btrfs-var-requires-filesystem-agnostic-image-mount.md)
- [0014 — Port fisherman's secure-install (schema-1) into firn's bootc pipeline](adr/0014-port-secure-install-schema-1-for-bootc.md)
- [0015 — Propose a post-cutoff bootc-only installer scope (Accepted)](adr/0015-bootc-only-installer-scope.md)
- [0016 — Version-2 bootc-only recipe contract (Accepted)](adr/0016-bootc-only-recipe-contract.md)
- [0017 — Publish Debian packages through frostyard/apt-publisher](adr/0017-publish-debian-packages-through-apt-publisher.md)
- [0018 — Read each image's core flatpak set from an OCI label](adr/0018-image-published-core-flatpaks-label.md)
- [0019 — Start the wizard's core-flatpaks toggle on](adr/0019-wizard-offers-core-flatpaks-by-default.md)
- [0020 — Pin the preflight-selected digest for unsigned registry installs (Accepted)](adr/0020-pin-preflight-digest-for-unsigned-registry-installs.md)
- [0021 — Ship a graphical installer as a separate executable in its own Go module (Accepted)](adr/0021-graphical-installer-separate-executable.md)
- [0022 — Draw the graphical installer with frostui, in the Frostyard look (Accepted)](adr/0022-draw-the-graphical-installer-with-frostui.md)
- [0023 — Ship license texts and third-party notices in the packages (Accepted)](adr/0023-ship-license-texts-and-third-party-notices-in-packages.md)
- [0024 — Release in-use storage after typed confirmation (Accepted)](adr/0024-release-in-use-storage-after-typed-confirmation.md)
- [0025 — Default graphical disk encryption to TPM2 when available (Accepted)](adr/0025-default-graphical-encryption-to-tpm2.md)
- [0026 — Shorten generated recovery keys and pause both installers (Accepted)](adr/0026-shorten-generated-recovery-keys.md)
- [0027 — Check graphical recovery-key copies before continuing (Accepted)](adr/0027-check-graphical-recovery-key-copies.md)

### Design

- [Firn architecture](design/architecture.md)

### Specs

- [Firn recipe schema (version 2; temporary bootc-v1 compatibility)](specs/recipe-schema.md)
- [Firn progress protocol (version 1)](specs/progress-protocol.md)
- [Core Flatpaks image label (version 1)](specs/core-flatpaks-label.md)

### Plans

- [Firn roadmap](plans/roadmap.md)

## Conventions

- **New docs start from their category's `TEMPLATE.md`** (in each directory).
- New decision → new ADR with the next number; if it reverses an old one, mark
  the old one `Superseded by NNNN` rather than editing it.
- Design docs are updated in place to always reflect reality.
- Specs change only alongside the code that implements them.
- Cross-links between categories are mandatory in both directions — see the
  documentation rules in [AGENTS.md](../AGENTS.md) (`CLAUDE.md`, `GEMINI.md`,
  `.cursorrules` and `.github/copilot-instructions.md` are symlinks to it,
  ADR-0002).
- Adding a doc means adding it to the index above.
