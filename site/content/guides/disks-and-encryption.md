---
description: Choose a whole-disk layout, a root filesystem and a LUKS or TPM2 encryption mode.
---

# Disks and encryption

firn installs onto a whole disk. It replaces the partition table and creates new filesystems; it does not resize an existing system or preserve another operating system beside it.

## Before you install

!!! warning "Prepare the target even if preflight passes"

    Firn 0.13.3 and earlier could miss mounted partitions and other devices stacked on the target disk. That disk-enumeration bug was fixed in 0.14.0. The checks still cannot detect every use, and a passed [preflight](preflight.md) does not mean the target disk is safe to erase.

    - Unplug disks you want to keep.
    - Boot from live installer media. Do not run firn from an installed system.
    - Run `lsblk` to inspect the target and make sure you recognize everything attached to it.

## Identify the target

Firn refuses installer media it recognizes by label. Independently check the target device path against the disk's serial, WWN, model, size and labels where available, and never choose the installer USB stick. Device names such as `/dev/sda` can change between boots.

A headless recipe can use `/dev/disk/by-id/…`. It must resolve to a whole disk, not a partition. firn resolves the canonical device before partitioning. Typed confirmation still matches the recipe path exactly, not the resolved path.

On systemd-boot installs Firn sets the root partition type after installing the image. Before that write it checks that the disk is still the same device it opened before unmounting the target, even in a headless install. A failed check stops that write but does not undo previous writes. The partitioning tool opens the device path itself, so the check and the tool's open are separate.

If preflight refuses a disk, do not remove the condition that caused the refusal until you have independently confirmed which disk you intend to erase.

## Release a disk in use

The graphical and console installers can offer a disk that's mounted, used as swap, or part of LVM, Linux RAID or an open LUKS mapping. They don't choose it for you. The disk-path confirmation lists what firn will close before erasing the target. Nothing is released if you cancel the confirmation.

For shared LVM or RAID, check the separate list of affected disks. Firn doesn't erase, partition or format those other disks, but closing shared storage can make their data unavailable. Normal unmount and storage shutdown can flush pending filesystem or array updates. An idle LVM or RAID member may still belong to a group or array you want to keep. If LVM tools aren't available, firn may not be able to name that group or list its other disks; check elsewhere before deciding to erase it.

Firn won't release the running system's disk or recognized installer media. It doesn't use lazy unmount or kill processes. If release stops partway through, firn does not start partitioning. Anything already closed stays closed. Resolve the holder named in the error, then choose **Try again**, review the updated plan and confirm the path. On the console, press `r` to restart the wizard; you will choose the disk and enter your answers again. Use the arrow or page keys to scroll the release details at confirmation. For headless installs, see [releasing a target](headless-install.md#release-a-target-in-use).

After a partial release, an inactive LVM group may report a missing physical volume because a backing mapping was already closed. Review this warning and any known peer disks in the updated plan; firn cannot identify a missing member's disk. If the incomplete group is still active, deactivate it using LVM tools outside firn, then rescan. Do not remove any volume group or its metadata to retry.

For a loop device backed by the target, unmount it and detach the loop yourself. Export a ZFS pool from a ZFS-capable environment; clear the ZFS member label there only if you intend to erase it. Firn does not export pools or clear their labels for you.

## Layouts and filesystems

Both bootloader layouts use GPT:

| Bootloader | Partitions |
| --- | --- |
| `systemd` (default) | A 2 GiB EFI System Partition, then root using the remaining space. |
| `grub2` | A 2 GiB EFI System Partition, a separate 2 GiB ext4 `/boot`, then root using the remaining space. |

The EFI System Partition is FAT32. Encryption wraps the root partition, not the EFI System Partition or GRUB's separate `/boot`. The interactive installers offer GRUB 2 only when Secure Boot is inactive; the enrollment path uses signed systemd-boot.

Root can use `btrfs`, `xfs` or `ext4`. With btrfs, `btrfs_subvolumes = true` creates top-level `@`, `@home` and `@snapshots`. It defaults to false. ZFS root is rejected because there is no complete bootable installation path.

The [partitioning implementation](https://github.com/frostyard/firn/blob/main/internal/disk/partition.go) defines the layouts; the [recipe contract](https://github.com/frostyard/firn/blob/main/docs/specs/recipe-schema.md#target) defines the supported choices.

## Choose an encryption mode

On the [graphical installer's Security page](graphical-installer.md#choose-whether-to-encrypt), encryption starts on with TPM2 auto-unlock if a TPM 2.0 is detected. Select **No encryption** to turn it off. Without a detected TPM 2.0, encryption starts off; you can still choose **Passphrase**. The [terminal wizard](terminal-wizard.md) starts at `none` on all machines.

`[security].encryption` is always explicit in a recipe, including for unattended installs:

| Mode | Unlock behavior |
| --- | --- |
| `none` | No root encryption. |
| `luks-passphrase` | LUKS2 root, unlocked with your passphrase at boot. No TPM required. |
| `tpm2-luks` | LUKS2 root with TPM2 auto-unlock and a generated recovery key. |
| `tpm2-luks-passphrase` | LUKS2 root with TPM2 auto-unlock plus your fallback passphrase. |

TPM modes fail validation when no TPM is detected; there is no silent fallback. Enrollment happens during installation against the deployed UKI's signed PCR 11 policy. It is not deferred to a first-boot unit.

## Supply a passphrase

Use the layout shown next to the disk passphrase field. On a new systemd-boot install, Firn can use default English (US), German or French when it applies that layout locally and verifies that the image supports it. The startup prompt names its layout. For older images, older installer media, variants, other layouts, separately controlled keyboards, and recipes without a saved startup layout, choose a passphrase you can type with English (US). Existing installs do not change layout when they update.

Prefer characters you can type directly. The startup text console and the splash can handle dead keys differently; in particular the text console does not support the German combining macron below (Shift+AltGr+the ISO `<` key). Keep a passphrase you can also type on US if you might roll back to an older image, or keep the recovery key if your encryption mode provides one.

Passphrase modes require exactly 1 of `passphrase` or `passphrase_file`. Prefer a 0600 regular file for a headless recipe:

```toml
[security]
encryption = "tpm2-luks-passphrase"
passphrase_file = "/run/firn/my-passphrase"
```

This is a section fragment, not a complete recipe. Create the file securely before validation; do not put the secret in an example command or shell history. Firn removes all trailing CR and LF characters, preserves spaces, and refuses a file with no passphrase left. The wizards ask for confirmation and write a session-owned 0600 file rather than placing the passphrase inline in TOML.

## Keep the recovery material

With `tpm2-luks`, Firn generates a recovery key. Store it outside the encrypted machine. Both interactive installers pause before formatting the encrypted partition and show the key in four groups of eight letters. The [graphical installer](graphical-installer.md#confirm-and-finish) checks a USB copy it wrote or asks you to type two groups from a copy you made. The terminal installer waits for you to store the displayed key and press Enter; it does not offer USB or QR saving. It [asks before discarding a displayed key when stopping](terminal-wizard.md#review-confirm-and-watch). Both clear the key when you continue.

Headless output deliberately exposes the key: stderr in human mode, stdout in `--json-progress` mode. Treat that stream as secret-bearing. See [progress events](../reference/progress.md#recovery-key-handling).

With `tpm2-luks-passphrase`, keep your fallback passphrase securely. TPM auto-unlock is not a substitute for recovery material you can use if automatic unlock fails.

### Enter the key at boot

If the TPM cannot unlock the disk, use the disk unlock prompt at startup, not the Secure Boot enrollment prompt or your login screen. Use the prompt's active keyboard layout, which may differ from the one you selected during installation.

- **New installs:** Enter all 32 lowercase letters as one string, without spaces or hyphens. The four groups are for reading only.
- **Existing installs with the older key:** Keep using the 64 lowercase hexadecimal characters (digits `0–9` and letters `a–f`) you originally saved, without spaces or hyphens. Updating does not change your key.

Secure Boot is a separate choice. Read [Secure Boot and MOK enrollment](secure-boot.md) when the firmware enforces it.
