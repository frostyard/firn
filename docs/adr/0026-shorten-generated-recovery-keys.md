# 0026 — Shorten generated recovery keys and pause both installers

- **Status:** Accepted
- **Date:** 2026-12-29

## Context

Firn used 64 lowercase hexadecimal characters for TPM-only disk recovery.
Writing them down and entering them at boot is cumbersome. The graphical
installer waits for acknowledgement before LUKS formatting, but the
terminal installer only held its progress screen: formatting and later
steps could proceed without the user confirming they saved the key.

## Decision

For new `tpm2-luks` installs, encode 16 bytes from the operating system's
cryptographic random source as 32 lowercase letters using the modhex
alphabet `cbdefghijklnrtuv`: encode each byte's high nibble, then low nibble.
Show four groups of eight in interactive installers, but do not enroll or
emit the spaces. The user types the exact ungrouped string at boot.

Both interactive installers pause the producer at the recovery-key event
before LUKS formatting. Acknowledgement releases it; cancellation aborts
it. The LUKS2 passphrase slot (Argon2id with cryptsetup's default), its
position in the pipeline and subsequent TPM enrollment stay the same.
Headless installs do not wait. Keep the recovery-key event and the human
and machine output streams unchanged apart from the key's value.

## Consequences

The key has 128 bits of entropy instead of 256 and takes half as many
characters to enter. The alphabet avoids digits and some common
keyboard-layout differences, but the boot prompt's active layout still
determines which keystrokes produce the right letters. Automation must
treat the value as an opaque secret, not require the previous length or
alphabet. Existing installs keep their original keys. User-supplied
passphrases are unchanged.

## Alternatives considered

- **Keep grouped hex:** no format change, but users still have to enter all
  64 characters.
- **Use systemd's native recovery key:** still 64 letters plus hyphens, and
  changes the way Firn creates and enrolls the recovery slot.

## References

- Shapes: [Architecture](../design/architecture.md#progress-and-frontends),
  [recovery-key disclosure](../specs/progress-protocol.md#recovery-key-disclosure).
- Builds on: [ADR-0025](0025-default-graphical-encryption-to-tpm2.md).
