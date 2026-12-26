# 0024 — Release in-use storage after typed confirmation

- **Status:** Accepted
- **Date:** 2026-12-26

## Context

A live installer can find the intended target already in use by mounts,
swap, or storage stacks. Some of those stacks span disks; erasing the
target can break storage on a disk the installer does not erase.

## Decision

The GUI and TUI offer disks with a verifiable release plan but never
preselect them. Show the planned actions and identify affected peer disks
separately from the erase target. One exact typed target path confirms that
plan and erasure. Headless runs stay strict unless the operator passes
`--release-disk` with the normal disk confirmation; a recipe cannot opt in.

The shared pipeline rechecks the plan and releases only approved holders
before partitioning. It never partitions or formats a peer, and refuses
protected disks and unsupported or unverified holders.

## Consequences

A user need not leave the installer to close supported storage. A changed
plan needs fresh consent. Failure can leave old storage partly closed; the
installer does not roll it back or proceed to partitioning. The live ISO
must not auto-activate old storage just to make release tools available.

## Alternatives considered

- **Always refuse in-use disks:** makes users leave the installer even for
  known, supported holders.
- **Release automatically on selection or install:** hides changes to the
  target and its peers behind a disk choice the user may not understand.

## References

- Shapes: [architecture](../design/architecture.md#releasing-in-use-storage),
  [progress protocol](../specs/progress-protocol.md#stable-codes),
  [recipe schema](../specs/recipe-schema.md).
- Builds on: [console flow and pipeline](0007-tui-only-frontend-single-binary.md),
  [graphical frontend](0021-graphical-installer-separate-executable.md).
