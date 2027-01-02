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

This walkthrough shows Firn v0.16.0. After **Welcome**, the installer numbers eight steps from **System** (1 of 8) to **Review** (8 of 8). **Install** shows progress after you confirm. Once you've reached **Review**, **Alt+9** takes you back to it.

On a small screen, scroll the page to see more. The navigation buttons stay visible at the bottom, and the keyboard button in the sidebar opens a scrollable list of shortcuts.

| Page | What to check |
| --- | --- |
| Welcome | Keyboard layout, network check on the graphical snosi ISO, machine capabilities, and catalog notices. |
| System | The image; optional advanced update reference and bootloader. GRUB 2 is offered only with Secure Boot inactive. |
| Storage | The disk's path, size, transport, labels, serial and WWN; refusal reasons; filesystem and optional btrfs subvolumes. |
| Region | Hostname, locale, timezone and optional root SSH public keys. |
| Secure Boot | When Secure Boot is on, choose **Enroll snosi's key** or **Skip enrollment**. If enrolling, type the one-time MokManager password using English (US). When Secure Boot is off, there is no key to enroll. |
| Security | Encryption is on by default if a TPM 2.0 is detected. Select **No encryption** to turn it off. For a disk passphrase, use the layout shown at the passphrase field. |
| Account | User, password, groups and optional user SSH public keys. You can keep the preselected groups. In versions after v0.16.0, open **Advanced permissions** to change them. |
| Apps | The image's core Flatpaks preview and extra app IDs. |
| Review | The exact TOML recipe, disk identity and validation issues. |
| Install | Progress, warnings, saving and checking the recovery key, and outcome. |

After Firn v0.16.0, **System** points to Snow as the desktop for most computers
and explains that Frostyard systems get updates automatically. In those versions,
open **Advanced options** to see the install references. In v0.16.0, the references
are on the system cards.

On **Apps**, leave **Application IDs** blank if you don't want to add any
extras. In v0.16.0, the IDs you see in an empty field are examples, not
selections. Later versions show the examples below the field instead.

On the graphical snosi ISO, the Welcome page checks the connection before
letting you choose a system. The installer needs internet access to download
the system. If no connection is detected, the installer checks again automatically.
Plug in an Ethernet cable or connect to Wi-Fi:

1. Choose your keyboard layout on **Welcome**. If the Wi-Fi console cannot use it, choose English (US) and retry, or plug in Ethernet. When **Welcome** shows a `firn-wifi` command, press **Ctrl+Alt+F2** to open a text console and log in as `root`.
2. Run the command shown on **Welcome**, including the layout after it. Select your network and enter its password if asked. If the installer cannot load the map, retry or plug in Ethernet.
3. Quit the Wi-Fi tool and run `chvt 1` to return to the installer. Wait for the next check or choose **Check again**.

If **Welcome** shows `nmtui` instead of `firn-wifi`, follow the on-screen instructions and use English (US) on the text console.

The text console does not speak. If you need speech, use Ethernet or ask for
help connecting to Wi-Fi.

If the installer detects a network but cannot reach the download server, check
that your connection has internet access. You can still continue; the installer
checks the selected image again before writing to disk.

Locale and time zone can start with valid values from the running session. Leave either empty to keep the image default. The hostname can start from the image name.

On **Welcome**, choose the **Keyboard layout** for the **Account** step and sign-in. The window may close briefly while the installer switches layouts. Your other choices stay in place. Use the same keys to enter the account password and to sign in after installation. If the layout cannot be applied or cannot type the letters, numbers and symbols needed for fields such as the username and disk path, the installer tells you and uses English (US) for both. Changing the layout clears any passwords and confirmations you already entered. Enter them again when prompted.

Versions after v0.16.0 let you search the keyboard field by name or XKB code. Click the field, type `German` or `de`, and choose **German [de]** for the plain German layout; its variants appear below it. You can still enter an XKB code directly.

Automatic switching needs installer media that support it. On a separate live desktop, you can still choose the sign-in layout. The installer cannot switch the desktop for you: activate that layout on your computer before typing your account password, and use characters you can also enter at sign-in.

If you choose to enroll the key on **Secure Boot**, use English (US) for the one-time MokManager password. On **Security**, follow the layout shown at the disk passphrase field. On supported systemd-boot images the managed live installer can use your default US, German or French layout there and at startup. Otherwise, including on older images or when you run the installer on a separate desktop, the field keeps its English (US) startup instructions. Switch a separate desktop to English (US) for those passwords or use characters you can type on that layout.

On **Account**, the installer suggests a lowercase username from the first part of your full name that contains Latin letters, dropping accents where possible. If it cannot make a suggestion, the field stays empty. Edit or clear the suggestion to take over; later changes to your full name will not change your username.

In **Time zone**, start typing a city name, then select a matching zone. For example, `New York` finds `America/New_York`. You can also type the full IANA time zone ID.

An unavailable disk shows a “Can’t use” explanation on its card, including when it holds the running installer.

Rescanning disks never switches the chosen disk automatically. If the chosen disk disappears or becomes refused, the selection clears and a notice explains why. While a rescan runs, or after it fails, no page after Storage continues: the installer returns to Storage and says why.

## Choose whether to encrypt

If the installer detects a TPM 2.0, **Automatic unlock with the TPM** is selected on the **Security** page. It encrypts the root partition and gives you a recovery key to save. To install without disk encryption, select **No encryption** before you continue.

Without a detected TPM 2.0, **No encryption** is selected. Choose **Passphrase** to encrypt without a TPM. Review the selected mode before confirming the install. See [Disks and encryption](disks-and-encryption.md#choose-an-encryption-mode) for all four modes.

![Demo Security page with TPM auto-unlock selected and No encryption available](../assets/04d-security-tpm-default-light.png)

## First restart

After Firn v0.16.0, the completion screen lists any first-restart steps near **Restart**. If text is enlarged, the checklist is at the top of the scrollable page. When enrollment was selected, follow the [Secure Boot steps](secure-boot.md#complete-the-next-boot) before entering a disk passphrase. Use English (US) keys in MokManager, and the layout shown for your disk passphrase at the disk unlock prompt.

## Screen reader

A launcher that offers a speech boot entry must disable Orca's typing echo so it does not speak typed characters aloud. The installer does not change Orca settings.

The launcher must also set `FIRN_SCREEN_READER=1` when it starts `firn-gui`. Any nonempty value hides **Show passwords** and keeps the encryption passphrase, one-time MOK password, and account password masked so Orca cannot read them aloud. The variable is read at startup and is not forwarded through `pkexec`.

The confirmation field shows and announces **Passwords match.** (or **Passphrases match.**) when the entries become equal. If they still differ when you leave the confirmation field, it announces the mismatch again without speaking either value.

If a page cannot continue, a screen reader says why each time you try. If a field needs attention, the focus moves to it. This includes the typed disk path. Without a disk to choose, it says whether the disk scan is still running, failed or found nothing.

If **Show passwords** is on when a page cannot continue, the installer hides the passwords again before it moves the focus.

When a screen reader is active, the wizard announces page changes, install steps and milestones, and how the installation ended, with what the new system may ask for at its first start, such as MOK enrollment. It says once at each long step that it can take several minutes; it does not speak every activity or clock update. The disk confirmation dialog announces when the exact path you typed makes **Erase and install** available.

A screen reader does not read the [recovery key](#confirm-and-finish) aloud by itself, because others may be listening. When the dialog opens, the installer announces that installation is paused and explains why to save the key. The dialog tells you how to hear it:

- Tab and Shift+Tab, or Down and Up, move through the groups of the key. Each group is read one character at a time.
- Right and Left read one character for each press, and go on into the next or previous group without saying so. Letters are also spelled as words, such as "c, charlie".

You can go through the key as often as you like. After the last group, Tab reaches **Save to USB**, **Show QR code**, and **Check my copy**. Progress announcements wait until the copy is checked. If you leave the window while the focus is on the key, it is before the first group when you return, so the key is not read again by itself.

The QR, USB, and check screens announce their title and instructions when you open them. On the check screen, each field's name includes its group number and **hidden input**. Once you've typed something, its name also includes **entry present**. Orca may still call the entry empty because the toolkit withholds the field's text. If the groups do not match, the installer announces the error without repeating what you typed.

With `FIRN_SCREEN_READER` set, **Use the console installer** always asks first and says that speech will stop. The console installer has no speech.

## Keyboard shortcuts

| Shortcut | Action |
| --- | --- |
| Alt+Right / Alt+Left | Continue / go back; mouse forward/back also work. |
| Ctrl+Enter | Continue, or open installation confirmation from Review. |
| Alt+1 through Alt+9 | Jump to a reached step whose predecessors are complete. |
| Tab / Shift+Tab | Next / previous control. |
| Arrow keys | Choose between cards and options. |
| Space | Select a card or toggle a switch or check box. |
| Ctrl+R or F5 | Rescan disks on Storage. |
| F1 or Ctrl+/ | Show shortcuts. |
| Ctrl+Shift+L | Switch light/dark appearance. |
| Esc | Close an ordinary dialog; it cannot bypass the recovery-key check. |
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

During an install, and while a recovery key waits to be checked, none of these ends works. The window shows why instead. A system signal (SIGINT or SIGTERM) still stops a running install, and then quits. While the recovery key is waiting, the first signal is refused and a second quits.

## Correct capability detection

`--secure-boot`, `--tpm` and `--uefi` each accept `auto`, `on` or `off`. Use overrides only when you know why detection is wrong, such as a controlled VM environment.

```sh
firn-gui --tpm off
```

These flags change what the installer detects, not the hardware or firmware. The TPM result controls the initial encryption choice and whether the TPM modes are available. `--uefi on` does not add BIOS support, and `--secure-boot off` does not disable firmware Secure Boot.

The GUI accepts flags only. A recipe path or any other positional argument is an error. Use [headless installation](headless-install.md) for an existing recipe.

## Confirm and finish

Review the recipe, then type the exact disk path named above the field in the confirmation dialog. This erases the selected disk once destructive steps begin. **Stop** cancels the running pipeline and lets it clean up; it does not restore earlier data. The window refuses to close during an install.

If a rescan finds a different disk at the same path, choose the target disk again. The installer checks the chosen disk in preflight, before initial partitioning writes, and before writing the root partition type on systemd-boot installs. For the last check it also compares the disk with the device opened before unmounting. If it cannot verify the disk, it stops without making that write. The checks do not cover other later writes or undo any writes already made. Select **Choose disk again** to rescan and make a new choice.

With **Automatic unlock with the TPM**, the install pauses before formatting the encrypted partition and shows **Save your recovery key**. The disk may already have been repartitioned. Keep your copy somewhere you can reach without this computer.

- **Save to USB**: Insert a separate, unmounted FAT32 or exFAT USB drive. Use **Scan again** if it is not listed yet. Select the drive to create `firn-recovery-key.txt` at the top level of the volume. The installer does not replace an existing file, and it does not offer the target disk or the live filesystem. When it reports **USB copy checked**, it has read back the exact key and unmounted the drive. Remove the drive and select **Continue installation**. The file is plain text; anyone who can read it has the key.

    If the installer can tell that the drive is write-protected or full, it says so. If saving fails after it started writing, the drive may already hold the key even though the copy was not verified. Keep the drive safe or delete `firn-recovery-key.txt`, and make another copy you can check.

- **Show QR code**: Scan it with a private offline scanner and keep the result where you can retrieve it offline. The QR code contains the key itself, not a link. It cannot be scanned at boot. Select **Check my copy** when you have saved it.
- **Write it down**: Copy all four groups of eight letters in order, then select **Check my copy**.

In **Check my copy**, the installer hides the key and QR and asks for two groups by number. Type those groups from your saved copy. If the copy is one line, count eight letters per group from the start. Use **Back to key** if you need to see or hear the key again. After a successful check, the installer clears the key and resumes. There is no clipboard or print option. At the disk unlock prompt, [type the full key in lowercase, without spaces or hyphens](disks-and-encryption.md#enter-the-key-at-boot).

![Demo recovery-key screen with four numbered groups and USB, QR and check options](../assets/09c-recovery-key-800x600-light.png)

Getting the system image, writing it to disk and installing apps can take several minutes. During these steps the installer shows what it is doing and how long the step has been running, rather than guessing a percentage. See [app download progress](flatpaks.md#read-app-download-progress) for what the app counter means.

After completion, read warnings and the summary. When shown, the headless command refers to a private session below `/run/firn`, retained until reboot. If a disk check fails (`disk_choice_changed`), including during root retagging, the installer offers **Choose disk again** instead of this command. If a confirmed release fails or the plan changes (`disk_release_blocked`), **Try again** rescans disks and requires a new review and typed confirmation. See [troubleshooting](../reference/troubleshooting.md) for failures and diagnostics.
