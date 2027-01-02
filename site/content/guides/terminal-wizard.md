---
description: Walk through the terminal installer's image, storage, security, system and review pages.
---

# Terminal wizard

Run `firn` as root from live media, or select the installer ISO's console boot entry. The wizard builds a recipe, shows it for review, and runs the installation pipeline in the same process.

If you quit from a shell, run `firn` again to return to Welcome. On the live ISO, the kiosk can restart the installer for you; its built-in text console may clear the message as it restarts.

## Move between fields and pages

Follow the key hints in each form. On **Welcome**, press Enter and choose the keyboard layout for the account password and sign-in. On a local Linux console, choose one of the listed layouts for your account password, sign-in, and Wi-Fi. If your layout is not listed, choose English (US) and use that layout for those passwords. If the installer cannot switch a local console, it explains the English (US) fallback. On serial or SSH, enter the XKB code for your sign-in layout (such as `de` or `us:intl`) and activate that layout on your own computer before typing the account password. Firn does not change a serial or SSH keymap. Changing the choice clears any passwords you already entered.

In versions after v0.16.0, the local Linux console's layout list shows both names and XKB codes. Press **/** to filter the list by either, for example `German` or `de`. On serial or SSH, the field still takes XKB codes, not language names.

The keyboard picker moves from **System** to **Welcome** after Firn 0.15.0. If the local installer shows a **Network** step, plug in Ethernet or choose **Open Wi-Fi** to connect with your chosen layout. Quit the Wi-Fi tool to return to the wizard. If the map cannot load, retry or plug in Ethernet.

Shift+Tab moves backwards through fields; at a page's first field it returns to the previous page. Ctrl+C quits during recipe collection.

An invalid value blocks forward progress, but does not prevent backwards navigation to correct an earlier answer.

## Choose the image

The welcome page shows UEFI, Secure Boot and TPM capabilities, plus catalog notices. The built-in catalog offers Snow, Snowfield and Floe; the installer medium can supply a replacement catalog at `/etc/firn/catalog.json`.

In Firn v0.16.0, choose the bootc image on **Image**, then answer **Yes** to **Advanced image options?** if you want to change the update source (`target_ref`) or bootloader.

After Firn v0.16.0, **Choose your system** replaces **Image**. It points to Snow as the desktop for most computers and explains that Frostyard systems get updates automatically. Answer **Yes** to **Advanced options?** to see the selected install reference or change the update source or bootloader.

systemd-boot is the default; GRUB 2 is offered only when Secure Boot is inactive. Image identity and its cosign key come together from the catalog, not from a separate free-text image field.

## Select storage

Choose a whole disk. The picker shows available vendor, model, serial, WWN, transport, size and filesystem labels. Refused disks remain visible with their reasons. Use **Rescan disks** after changing device availability or mount state.

Choose btrfs, xfs or ext4 for the root filesystem. btrfs starts selected; its optional subvolumes are `@`, `@home` and `@snapshots`. ZFS is not offered because the bootable installation path is incomplete.

See [disks and encryption](disks-and-encryption.md) for layouts and refusal rules.

## Configure the system

Enter a hostname. Leave locale or time zone empty to keep the image default.

You can paste root SSH public keys. Each non-empty line must be an OpenSSH public-key record; do not paste a private key or `authorized_keys` options.

## Set security

When Secure Boot is active, first choose MOK enrollment or skip. Enrollment starts selected and asks for a one-time MokManager password twice. MokManager always reads physical keys as English (US). Skip stages no shim chain and no enrollment request. It is for operators who manage the boot trust themselves, not a way to make an untrusted boot chain work. Read [Secure Boot](secure-boot.md) before choosing.

Choose encryption explicitly. The initial selection is `none`. Passphrase modes ask for the passphrase twice. On a local VT, Firn can use a matching default US, German or French keyboard if the verified systemd-boot image supports it. Otherwise it uses English (US) for disk passphrase entry. Use the layout shown with the field. On serial or SSH, activate English (US) yourself for boot-time passwords, or choose characters you know how to type on that layout. TPM2 modes are unavailable when no TPM is detected. See [disks and encryption](disks-and-encryption.md#supply-a-passphrase) for older installs and rollback.

## Configure the account

User creation starts enabled. The Account step shows the keyboard layout to use for the account password and sign-in. On a local console, use characters you can type directly rather than dead-key sequences: Linux console composition can differ from graphical sign-in (for example, German dead acute followed by `c`). Enter the username, optional full name, password and confirmation, then select supplementary groups. The catalog can preselect groups; without catalog defaults, `sudo` is selected. Groups absent from the installed image are skipped and reported. Additional groups accept commas or spaces. User SSH public keys are optional.

The spacing acute accent (`´`) is a character on its own, not a dead key. Use the same keys in the text installer and at graphical sign-in:

- **German (no dead keys):** Press the key just left of Backspace without a modifier.
- **Portuguese (Brazil):** Hold right Alt and press the acute key just right of P.
- **Swedish:** Hold right Alt and press the key at the US backslash position.

Without a created user, arrange a supported way to log in, such as the configured root SSH key. Do not assume that omitting a user creates an account automatically.

## Choose apps

The [Flatpaks page](flatpaks.md) previews the chosen image's core set. When offered, the toggle starts enabled. No set or a malformed set gets an explanation instead. If inspection fails, the toggle stays available and preflight retries the metadata read at install time.

Extra Flatpak application IDs accept commas, spaces or newlines.

## Review, confirm and watch

The review page shows the exact recipe to install. Choose **Install**, **Start over**, or **Quit without installing**. Install asks you to type the exact disk path shown in the warning above the input before the pipeline starts.

The installer checks the chosen disk in preflight, before initial partitioning writes, and before writing the root partition type on systemd-boot installs. For the last check it also compares the disk with the device opened before unmounting. If it cannot verify the disk, it stops without making that write. The checks do not cover other later writes or undo any writes already made. Restart the wizard and choose the target disk again.

The progress view shows steps, warnings with stable codes and the final summary. Getting the system image, writing it to disk and installing apps can take several minutes. For these steps the installer shows what it is doing and how long the step has been running, rather than guessing a percentage. When apps need to be downloaded, it shows the current app ID, its place in the list, and how many downloads it has tried. It does not estimate how much time is left.

Once the progress view opens, use Ctrl+C to request a stop; Esc does not stop a running install. During the initial checks, the installer cancels the checks and exits. If you started from a shell, run `firn` again. Once it starts work that may change the disk (including releasing storage), it waits for safe cleanup and then shows the outcome. Stopping cannot undo disk changes. When the operating system asks the installer to stop, it exits after cleanup instead of waiting for you to dismiss the outcome. A system stop during setup also exits with the restart hint. The nonzero exit lets the live ISO's kiosk restart the installer when the service itself was not stopped. Its built-in `tty1` service can clear the screen as it restarts.

On success, the console tells you to restart and boot from the installed disk. If the install ran the MOK enrollment step, it also names the blue **MokManager** menu and explains how to complete an expected enrollment. After Firn v0.16.0, a first-restart checklist puts the enrollment steps before the disk unlock instructions, when both apply. In that completion screen, if warnings and details do not fit, use **Up** and **Down** or **Page Up** and **Page Down** to scroll them. Follow the [Secure Boot guide](secure-boot.md#complete-the-next-boot) if you need more detail. Press **Enter** to exit the installer; this does not restart the computer. On the live ISO, the console may go blank after you exit.

For TPM-only encryption, the install pauses before formatting the encrypted partition. Save all four groups of eight letters somewhere other than the target disk, then press Enter. The key is cleared and the install resumes. If you press Esc or Ctrl+C, or the system asks the installer to stop while the key is on screen, the installer asks before clearing it. Press **N** to keep the key on screen or **Y** to stop the installation without saving it. At boot, [type the saved key in lowercase, without spaces](disks-and-encryption.md#enter-the-key-at-boot). The saved recipe and secret files stay in the run's private `/run/firn` session until reboot, unless you stop during preflight; see [headless reuse](headless-install.md#reuse-a-wizard-recipe).
