# 0029 — Save the supported startup keyboard hint

- **Status:** Proposed
- **Date:** 2026-12-30

## Context

The installers used to warn at passphrase entry that startup uses US.
New snosi UKIs can select a startup keyboard layout, but older images
remain installable and the two releases do not have to land together.

## Decision

Use `io.snosi.bootc.unlock-layout=1` from the config of a verified immutable
image. Both wizards offer the layout only when they can apply the exact default
US, German or French map locally and the target uses systemd-boot. Collect the
MokManager password separately with US active. Do not inspect or transform the
passphrase to infer a layout.

Record the chosen layout and pin `image.ref` in the reviewed recipe; retain the
usual update reference. Preflight re-verifies the exact digest and its config
label before disk writes. This includes a headless retry of that recipe. If no
layout was promised, a new image gaining the label does not change how the
passphrase is typed. On a compatible encrypted installation, write the ID and
one LF at `EFI/frostyard/unlock-layout` on the mounted target ESP. The installer
does not copy a map, modify the UKI, or change TPM enrollment.

## Consequences

An old image with a new installer retains the US warning and US startup. A new
image with an old installer defaults to US at startup. Variants, other layouts,
external terminals/desktops, and unverifiable images retain US guidance.
Installations with no disk passphrase and ordinary headless recipes leave the
hint absent. Updates do not write or migrate it.

## Alternatives considered

- **Infer from a release date or a catalog entry:** Neither identifies the
  exact image present in local storage or resolved by the installer.
- **Leave the warning conditional on the preview alone:** A mutable tag can
  change between entry and install. The installed image decides the hint.

## References

- Shapes: [Firn architecture](../design/architecture.md#startup-keyboard), [recipe schema](../specs/recipe-schema.md#security).
- Builds on: [ADR-0014](0014-port-secure-install-schema-1-for-bootc.md) and
  [ADR-0028](0028-explain-startup-keyboard-layout-at-passphrase-entry.md).
