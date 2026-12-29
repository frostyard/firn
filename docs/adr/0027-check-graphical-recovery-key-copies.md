# 0027 — Check graphical recovery-key copies before continuing

- **Status:** Accepted
- **Date:** 2026-12-29

## Context

Both interactive installers pause before LUKS formatting and present the
key used for TPM-only recovery. A checkbox in the graphical installer
could release the pause without checking that a usable copy existed. The
user may need this copy without access to the installed system, and the
live installer can run without a desktop file manager or a network.

## Decision

Offer three ways to save the key in the graphical installer: save a file
on a separate USB drive, show an offline QR code, or write the key down.
Continue only after Firn reads and matches the file it wrote, or the user
enters two distinct groups of the four that Firn chooses. Hide the key
and QR during the check and let the user go back. The key remains
unselectable, with opt-in speech for each group and character, and never
goes to the clipboard, logs, or subprocess arguments. There is no print
option. Do not change the terminal installer's pause, the key format or
the key slot.

For file export, accept only unused FAT or exFAT volumes directly on USB
storage, distinct from the confirmed physical target. Recheck device
identity and topology at save time. Mount the chosen volume temporarily;
never write to a caller-supplied path, a mapper, or the live filesystem.
Create an exact key-only file without overwriting, sync, reopen and match
the bytes, then unmount before reporting success.

Use `github.com/skip2/go-qrcode` in the GUI module for QR encoding. It is
an in-process, pure Go encoder with no further dependencies. Use the
module's existing `golang.org/x/sys/unix` dependency directly for the Linux
mount and device checks. Neither addition enters the root module or CLI.

## Consequences

The check catches some common transcription mistakes but neither proves
all four groups were copied nor guarantees the copy will remain readable.
A plain-text file and a QR scan must be kept private. USB export fails
closed on uncertain topology, busy or unsupported media, failed I/O or a
failed unmount; the other save methods remain available. The QR encoder
is part of the GUI's dependency review and notices.

## Alternatives considered

- **Checkbox only:** cannot show that any usable copy was made.
- **Generic file picker:** can lead to the target disk, its partitions or
  mappers, or files that disappear when the live session ends.
- **Cloud QR generation, clipboard or print:** sends or leaves an extra
  copy outside Firn. A shell-based encoder would also add a runtime tool
  dependency to the installer media.
- **Type all four groups:** more complete transcription checking, but
  more effort; use two distinct groups for this check.

## References

- Shapes: [Architecture](../design/architecture.md#progress-and-frontends),
  [recovery-key disclosure](../specs/progress-protocol.md#recovery-key-disclosure),
  [GUI hardware qualification](../plans/roadmap.md#phase-11-graphical-installer-medium-in-progress).
- Builds on: [ADR-0021](0021-graphical-installer-separate-executable.md),
  [ADR-0025](0025-default-graphical-encryption-to-tpm2.md),
  [ADR-0026](0026-shorten-generated-recovery-keys.md).
