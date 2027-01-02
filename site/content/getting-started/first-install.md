---
description: Prepare a disk, choose an installer, review its recipe and complete the first boot.
---

# Your first install

Use this checklist for an interactive install from the [snosi installer ISO](install.md). For automation, follow [headless install with a recipe](../guides/headless-install.md).

## Before you boot

- Back up the target disk. firn erases the whole disk; it does not offer a dual-boot partition editor.
- Identify the intended disk by model, serial number and size, not just its `/dev/` name.
- Decide whether you need a [LUKS passphrase or TPM2 auto-unlock](../guides/disks-and-encryption.md).
- If Secure Boot is active, prepare to complete [MOK enrollment](../guides/secure-boot.md) at the next boot.
- Arrange registry access if the chosen image is not cached on the medium. Published installer ISOs carry no Flatpak seed, so requested apps need downloads.

## Choose an installer

Boot the console entry for the terminal wizard or the graphical entry for `firn-gui`. On a live-media root shell, `firn` starts the terminal wizard.

Follow the [terminal walkthrough](../guides/terminal-wizard.md) or the [graphical walkthrough](../guides/graphical-installer.md). Both collect:

1. The system to install, plus optional settings for its update source and bootloader.
2. The target disk and root filesystem.
3. Hostname, optional region settings and SSH public keys.
4. MOK enrollment choices when Secure Boot is active.
5. Encryption. If you choose a disk passphrase, use the layout shown next to the field.
6. A user account and supplementary groups, if wanted.
7. The image's core Flatpaks and any extra app IDs.

For Snow and Snowfield, the installer preselects the `kvm` group so the new user can run virtual machines with hardware acceleration. Clear `kvm` in the supplementary groups list to leave it out. In graphical installer versions after v0.16.0, open **Advanced permissions** on **Account** to find that list.

Both installers start at btrfs without subvolumes. The terminal wizard starts with no encryption. The graphical installer starts with TPM2 auto-unlock when it detects a TPM 2.0, and with no encryption otherwise. In the graphical installer, select **No encryption** on **Security** to turn it off. Check every security choice before confirming.

## Review and confirm

The review page shows the TOML recipe that will drive the install. Check the disk identity, image, filesystem and security fields. User and encryption passwords are represented by private file paths, not plaintext in the recipe.

To start, type the exact target disk path requested by the confirmation screen. The pipeline then runs preflight before any destructive step. A failed preflight stops the install; use the [failure message and stable code](../reference/troubleshooting.md) to correct the cause.

!!! warning "Cancellation does not restore data"

    Once destructive steps start, stopping the pipeline only stops further work and runs cleanup. It does not restore the previous partition table, filesystems or operating system.

## Finish and boot

Read the final summary before leaving the installer. Warnings can report apps that were not reachable or groups absent from the image.

If a recovery key appears during installation, store it securely outside the target. The [graphical installer](../guides/graphical-installer.md#confirm-and-finish) asks you to save and check a copy; the terminal installer waits for Enter. Both wait before formatting the encrypted partition and keep the key out of ordinary logs. To unlock the disk at boot, [enter the saved key without spaces](../guides/disks-and-encryption.md#enter-the-key-at-boot).

After a successful install, boot from the target disk. If you selected MOK enrollment, watch for the blue MokManager screen. Press a key if it counts down. For the enrollment you expect, choose **Enroll MOK** if offered, not **Continue boot**. Select **Continue** and **Yes**, type the one-time password with English (US) keys, then select **Reboot**. For a request you did not expect, choose **Continue boot**. See [Secure Boot](../guides/secure-boot.md#complete-the-next-boot) for details.

If the disk unlock prompt asks for your encryption passphrase, enter it there, after enrollment if enrollment was needed.

If startup stops at "Security Violation" because you missed the enrollment, you can recover without a new install:

1. Select **OK**, and press a key if a countdown appears.
2. Select **Enroll key from disk**, then `EFI-SYSTEM`, then `snosi-secure-boot-key.cer`.
3. Select **View key 0** and check the fingerprint as the [Secure Boot guide](../guides/secure-boot.md#recover-from-a-missed-enrollment) says. If it differs, do not enroll the key; follow that guide.
4. If it matches, press a key to go back. Select **Continue**, then **Yes**, then **Reboot**.

The installer can print a headless reproduction command. It skips the command if it could not verify the chosen disk, or if you stop the terminal installer during its initial checks. When shown, the command uses the recipe and secret files in a private session directory below `/run/firn`, which the live environment clears at reboot. They are not a permanent backup. Protect them if you retain a copy, and review them before any later destructive run.
