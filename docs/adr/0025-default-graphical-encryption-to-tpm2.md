# 0025 — Default graphical disk encryption to TPM2 when available

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

The graphical installer used to start with **No encryption** selected,
including on machines that could unlock a LUKS2 root partition automatically.
The wizard already offers all four recipe modes. It already displays the
TPM-only mode's recovery key in a modal dialog and asks the user to save it,
but the pipeline keeps running behind the dialog.

## Decision

For a new graphical wizard session, preselect `tpm2-luks` when a TPM 2.0
is detected and `none` otherwise. Keep **No encryption** visible and
selectable on Security, along with the existing passphrase choices. The
user must still review and confirm a recipe with an explicit encryption
mode. This replaces the graphical encryption initial selection in
[ADR-0021](0021-graphical-installer-separate-executable.md#decision), not the
console wizard's defaults or the unattended recipe contract.

For graphical `tpm2-luks` installs, wait at the existing recovery-key event
until the user confirms saving the key outside the target. The dialog remains
in-process, clears the key after acknowledgement, and does not copy it to the
clipboard. Cancellation can unwind a waiting installer without acknowledgement.

## Consequences

- The default graphical install protects the root partition on a machine
  with TPM 2.0 without adding a boot passphrase. Users can still opt out or
  choose a passphrase mode.
- TPM-only graphical installs require the user to save recovery material
  before LUKS formatting. The disk may already have been repartitioned by
  then; this is not a second disk confirmation or a rollback point.
- TPM enrolment still needs a compatible deployed UKI. A TPM-dependent
  install does not silently fall back to an unencrypted install.

## Alternatives considered

- **Keep the graphical default off:** This leaves capable machines
  unencrypted unless the user changes the initial selection.
- **Require encryption on all machines:** This removes the unencrypted
  choice and would force passphrase entry at boot on machines without TPM 2.0.
- **Block only the outcome screen:** This still lets the pipeline proceed
  while the recovery key has not been saved.

## References

- Shapes: [Graphical installer design](../design/architecture.md#graphical-installer-gui),
  [recipe security fields](../specs/recipe-schema.md#security),
  [recovery-key disclosure](../specs/progress-protocol.md#recovery-key-disclosure),
  [graphical installer roadmap](../plans/roadmap.md#phase-11-graphical-installer-medium-in-progress).
- Builds on: [ADR-0004](0004-single-installer-scope-and-support-matrix.md),
  [ADR-0021](0021-graphical-installer-separate-executable.md).
