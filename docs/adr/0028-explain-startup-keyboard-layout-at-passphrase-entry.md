# 0028 — Explain the startup keyboard layout at passphrase entry

- **Status:** Proposed
- **Date:** 2026-12-29

## Context

On Snow trixie, a Secure Boot VM installed with German (`de`) as its keyboard layout still used the US layout at the early disk unlock prompt, both at the splash and on the text console. The installed keyboard setting is on the root filesystem, which is not open at that point. Both interactive installers ask for the disk passphrase before the installed keyboard layout can be set or changed.

## Decision

Tell people at the disk passphrase field in both installers to choose a passphrase they can type with the US keyboard layout used at startup. Show the same advice for both passphrase modes, regardless of the installed layout, which may not match the keyboard used to type the passphrase. Do not inspect or transform any secret for the warning. Headless users supply their own recipe; document the same advice in the disk encryption guide.

## Consequences

The advice is visible before people commit to a passphrase. Even users of a US layout see the sentence. It does not guarantee that a particular passphrase can be typed at startup, and does not change the prompt, disk or boot configuration. Update the advice when the startup prompt learns to use a different layout.

## Alternatives considered

- **Show the hint only for a non-US installed layout:** This is selected later and does not necessarily match what is active while typing the passphrase.
- **Warn only for affected characters:** Doing this accurately would require knowing the active input layout and how the boot prompt translates its keys. A short static hint avoids guessing or examining passphrases.

## References

- Extended by [ADR-0029](0029-save-the-supported-startup-keyboard-hint.md) for verified images and applied layouts.

- Shapes: [Firn architecture](../design/architecture.md#graphical-installer-gui).
- Builds on: [ADR-0014](0014-port-secure-install-schema-1-for-bootc.md), [ADR-0021](0021-graphical-installer-separate-executable.md).
