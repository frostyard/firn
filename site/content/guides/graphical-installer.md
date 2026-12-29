---
description: Use firn-gui, its keyboard shortcuts, capability overrides and demo mode.
---

# Graphical installer

`firn-gui` is a separate graphical wizard that generates the same recipe and runs the same pipeline as the terminal installer. The snosi installer ISO's graphical boot entry runs it full screen as root. With no usable display, that entry falls back to the terminal kiosk.

On live desktop media that include it, run:

```sh
firn-gui
```

Without root, it re-runs itself through `pkexec`. The packaged policy requires an administrator's password in an active local session. The package is for installer media only; it must not be included in installed images.

## Try the pages without installing

```sh
firn-gui --demo
```

Demo mode runs without root, uses simulated disks and progress, and writes nothing to disk. It does not test your actual storage or prove that an image will boot.

To choose an appearance explicitly:

```sh
firn-gui --demo --appearance dark
```

`--appearance` accepts `light` or `dark`; the default follows the desktop. Either way the window is drawn in frostyard's look, set in Inter. It follows the desktop's text size and high-contrast setting, but not its accent color.

## Walk through the pages

On a small screen, scroll the page to see more. The navigation buttons stay visible at the bottom, and the keyboard button in the sidebar opens a scrollable list of shortcuts.

| Page | What to check |
| --- | --- |
| Welcome | Network check on the graphical snosi ISO, machine capabilities, and catalog notices. |
| System | The image; optional advanced update reference and bootloader. GRUB 2 is offered only with Secure Boot inactive. |
| Storage | The disk's path, size, transport, labels, serial and WWN; refusal reasons; filesystem and optional btrfs subvolumes. |
| Security | Encryption is on by default if a TPM 2.0 is detected. Select **No encryption** to turn it off. Check any passphrase or MOK choices here too. |
| Region | Hostname, locale, timezone, keyboard and optional root SSH public keys. |
| Account | User, password, groups and optional user SSH public keys. |
| Apps | The image's core Flatpaks preview and extra app IDs. |
| Review | The exact TOML recipe, disk identity and validation issues. |
| Install | Progress, warnings, recovery-key acknowledgement and outcome. |

On the graphical snosi ISO, the Welcome page checks the connection before
letting you choose a system. The installer needs internet access to download
the system. While no connection is detected, Firn checks again automatically. If no connection is detected, plug in an Ethernet cable or connect
to Wi-Fi:

1. Press **Ctrl+Alt+F2** to open a text console. Log in as `root`.
2. Run `nmtui`. Choose **Activate a connection**, select your Wi-Fi network,
   and enter its password if prompted.
3. Quit `nmtui` and run `chvt 1` to return to Firn. Wait for the next check or
   choose **Check again**.

The text console does not speak. If you need speech, use Ethernet or ask for
help connecting to Wi-Fi.

If Firn could not reach the download server but detected a network, check that
your connection has internet access. You can still continue; the installer
checks the selected image again before writing to disk.

Optional locale, timezone and keyboard fields can start with valid values from the running session. The hostname can start from the image name. Change or clear these values as needed; empty optional fields keep the image default.

On **Account**, Firn suggests a lowercase username from the first part of your full name that contains Latin letters, dropping accents where possible. If it cannot make a suggestion, the field stays empty. Edit or clear the suggestion to take over; later changes to your full name will not change your username.

In **Time zone**, start typing a city name, then select a matching zone. For example, `New York` finds `America/New_York`. You can also type the full IANA time zone ID.

An unavailable disk shows a “Can’t use” explanation on its card, including when it holds the running installer.

Rescanning disks never switches the chosen disk automatically. If the chosen disk disappears or becomes refused, the selection clears and a notice explains why. While a rescan runs, or after it fails, no page after Storage continues: the installer returns to Storage and says why.

## Choose whether to encrypt

If the installer detects a TPM 2.0, **Automatic unlock with the TPM** is selected on the **Security** page. It encrypts the root partition and gives you a recovery key to save. To install without disk encryption, select **No encryption** before you continue.

Without a detected TPM 2.0, **No encryption** is selected. Choose **Passphrase** to encrypt without a TPM. Review the selected mode before confirming the install. See [Disks and encryption](disks-and-encryption.md#choose-an-encryption-mode) for all four modes.

![Demo Security page with TPM auto-unlock selected and No encryption available](../assets/04d-security-tpm-default-light.png)

## Screen reader

A launcher that offers a speech boot entry must disable Orca's typing echo so it does not speak typed characters aloud. firn does not change Orca settings.

The launcher must also set `FIRN_SCREEN_READER=1` when it starts `firn-gui`. Any nonempty value hides **Show passwords** and keeps the encryption passphrase, one-time MOK password, and account password masked so Orca cannot read them aloud. The variable is read at startup and is not forwarded through `pkexec`.

The confirmation field shows and announces **Passwords match.** (or **Passphrases match.**) when the entries become equal. If they still differ when you leave the confirmation field, it announces the mismatch again without speaking either value.

If a page cannot continue, a screen reader says why each time you try. If a field needs attention, the focus moves to it. This includes the typed disk path. Without a disk to choose, it says whether the disk scan is still running, failed or found nothing.

If **Show passwords** is on when a page cannot continue, the installer hides the passwords again before it moves the focus.

When a screen reader is active, the wizard announces page changes, install steps and milestones, and how the installation ended, with what the new system may ask for at its first start, such as MOK enrollment. The disk confirmation dialog announces when the exact path you typed makes **Erase and install** available.

A screen reader does not read the [recovery key](#confirm-and-finish) aloud by itself, because others may be listening. When the dialog opens, it says that there is a key to write down and how to hear it:

- Tab and Shift+Tab, or Down and Up, move through the groups of the key. Each group is read one character at a time.
- Right and Left read one character for each press, and go on into the next or previous group without saying so. Letters are also spelled as words, such as "c, charlie".

You can go through the key as often as you like. Install announcements wait until you confirm that you saved it. If you leave the window while the focus is on the key, it is before the first group when you return, so the key is not read again by itself. On the check box or **Continue**, the focus stays where it was.

With `FIRN_SCREEN_READER` set, **Use the console installer** always asks first and says that speech will stop. The console installer has no speech.

## Keyboard shortcuts

| Shortcut | Action |
| --- | --- |
| Alt+Right / Alt+Left | Continue / go back; mouse forward/back also work. |
| Ctrl+Enter | Continue, or open installation confirmation from Review. |
| Alt+1 through Alt+8 | Jump to a reached step whose predecessors are complete. |
| Tab / Shift+Tab | Next / previous control. |
| Arrow keys | Choose between cards and options. |
| Space | Select a card or toggle a switch or check box. |
| Ctrl+R or F5 | Rescan disks on Storage. |
| F1 or Ctrl+/ | Show shortcuts. |
| Ctrl+Shift+L | Switch light/dark appearance. |
| Esc | Close an ordinary dialog; it cannot bypass recovery-key acknowledgement. |
| Ctrl+Q | Quit; asks during recipe collection and is refused during an install. In kiosk mode it does nothing. |

In [kiosk mode](#kiosk-mode) there are three more shortcuts:

| Shortcut | Action |
| --- | --- |
| Ctrl+Shift+T | Use the console installer. |
| Ctrl+Shift+R | Restart, once the install has ended. |
| Ctrl+Shift+P | Power off, once the install has ended. |

## Kiosk mode

```sh
firn-gui --kiosk
```

Kiosk mode is for installer media, where `firn-gui` runs full screen and the console installer waits behind it. Closing the window would drop the user to the console installer with no explanation, so in kiosk mode Close and Ctrl+Q do nothing. The Welcome page checks the network when every catalog entry is under `ghcr.io/frostyard/` and uses the standard Snosi signing key.

The window has these ends:

- **Use the console installer** closes the window and starts the console installer. It is a button on the Welcome page, in the sidebar before the install starts, and on the end screen. In the middle of the wizard it asks first, because your answers are lost, and says whether an earlier install attempt may already have changed a disk. In the [speech boot entry](#screen-reader) it always asks first.
- **Power off** and **Restart** are on the end screen, which shows after an install succeeds, fails or is stopped. After most failures, the end screen also offers **Back to review**, **Choose disk again** if the installer could not verify the disk, or **Try again** if disk release was blocked. After [`store_umount_failed`](../reference/troubleshooting.md#busy-container-store), reboot into the live installer before trying again; the end screen does not offer an in-session retry.

During an install, and while a recovery key waits to be acknowledged, none of these ends works. The window shows why instead. A system signal (SIGINT or SIGTERM) still stops a running install, and then quits. Over an unacknowledged recovery key, the first signal is refused and a second quits.

## Correct capability detection

`--secure-boot`, `--tpm` and `--uefi` each accept `auto`, `on` or `off`. Use overrides only when you know why detection is wrong, such as a controlled VM environment.

```sh
firn-gui --tpm off
```

These flags change firn's probes, not the hardware or firmware. The TPM result controls the initial encryption choice and whether the TPM modes are available. `--uefi on` does not add BIOS support, and `--secure-boot off` does not disable firmware Secure Boot.

The GUI accepts flags only. A recipe path or any other positional argument is an error. Use [headless installation](headless-install.md) for an existing recipe.

## Confirm and finish

Review the recipe, then type the exact disk path in the confirmation dialog. This erases the selected disk once destructive steps begin. **Stop** cancels the running pipeline and lets it clean up; it does not restore earlier data. The window refuses to close during an install.

If a rescan finds a different disk at the same path, choose the target disk again. The installer checks the chosen disk in preflight, before initial partitioning writes, and before writing the root partition type on systemd-boot installs. For the last check it also compares the disk with the device opened before unmounting. If it cannot verify the disk, it stops without making that write. The checks do not cover other later writes or undo any writes already made. Select **Choose disk again** to rescan and make a new choice.

With **Automatic unlock with the TPM**, the install pauses before formatting the encrypted partition and shows **Save your recovery key**. The disk may already have been repartitioned. Write down or photograph all four groups of eight letters, keep the key somewhere other than the target disk, check the acknowledgement box, then select **Continue**. The installer clears the key and resumes. The key is not selectable and has no Copy button. At the disk unlock prompt, [type it in lowercase, without spaces](disks-and-encryption.md#enter-the-key-at-boot).

![Demo recovery-key dialog showing four sample groups and requiring acknowledgement before Continue](../assets/09c-recovery-key-800x600-light.png)

After completion, read warnings and the summary. When shown, the headless command refers to a private session below `/run/firn`, retained until reboot. If a disk check fails (`disk_choice_changed`), including during root retagging, the installer offers **Choose disk again** instead of this command. If a confirmed release fails or the plan changes (`disk_release_blocked`), **Try again** rescans disks and requires a new review and typed confirmation. See [troubleshooting](../reference/troubleshooting.md) for failures and diagnostics.
