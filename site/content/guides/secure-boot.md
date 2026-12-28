---
description: Prepare the secure boot chain, stage MOK enrollment and complete the human step at first boot.
---

# Secure Boot

UEFI is required for every install, but Secure Boot is optional. When Secure Boot is active, firn requires an explicit MOK choice in the recipe. When Secure Boot is inactive, `mok` and `mok_password_file` must not be set: validation rejects them. The wizards show the choice only when it applies.

Secure Boot controls trust in the boot chain. It is separate from [cosign image verification](../concepts/trust.md) and [LUKS disk encryption](disks-and-encryption.md).

## The boot chain

For a compatible secure bootc image, the enrollment path stages:

1. Debian shim, trusted by Microsoft firmware keys.
2. snosi's MOK-signed systemd-boot.
3. The unified kernel image (UKI).

firn reads the image's secure-install schema-1 contract and checks the required capability and boot-chain shape. It stages the EFI files from the deployed image and requests MOK enrollment using the image's own certificate. The installed image owns later bootloader reconciliation; firn is a one-time installer.

See [the secure-install decision](https://github.com/frostyard/firn/blob/main/docs/adr/0014-port-secure-install-schema-1-for-bootc.md) for the contract boundary.

## Choose enrollment

Under active Secure Boot, the wizards initially select **enroll**. Enter and confirm a one-time MokManager password using at most 256 printable ASCII characters. This is not your account password or disk passphrase.

For a headless recipe, use this security section with the rest of your recipe:

```toml
[security]
encryption = "none"
mok = "enroll"
mok_password_file = "/run/firn/my-mok-password"
```

Create the password file securely before validation. It must be an existing regular file that is not world-readable; use mode 0600. Use `bootloader = "systemd"` in `[target]`, or omit the field for that default.

`mok = "skip"` does not enroll a key. With `skip`, firn stages neither the shim → MOK-signed systemd-boot chain nor a MOK enrollment request. Use it only when you manage the boot trust yourself. Skipping enrollment does not guarantee that firmware will accept a chain it does not already trust.

## Complete the next boot

After a successful install with enrollment staged, boot the target disk. MokManager opens its blue menu without a countdown. Then:

1. Select **Enroll MOK**. MokManager lists every key in the request: **View key 0**, **View key 1** and so on. There can be more than one, because `mokutil` adds a new key to a request that was already pending on this machine.
2. Open each key and check that you expect its **Fingerprint**. The one for the snosi images is [below](#recover-from-a-missed-enrollment); for another image, ask its publisher. Press a key to go back to the list.
3. Only if you expect every key, select **Continue**, then **Yes**, type the one-time password and reboot. Otherwise select **Continue**, then **No**, and turn the machine off. That gives up the whole request; you can then recover the enrollment.

Answer the menu right away. If it is left alone, the machine may restart: a test VM did after about 5 minutes. The request is then lost, because MokManager removes it from the firmware before it shows the menu. Selecting **Continue boot** loses it too. The way back is the key file on the EFI partition: [recover the enrollment](#recover-from-a-missed-enrollment).

Installers with firn 0.14.0 or older show a 10-second countdown before the menu: press a key before it ends, or the request is lost. If this machine has a MokManager password, MokManager asks for that password first and shows no countdown.

With a MokManager password, the "no countdown" setting also stays in the firmware after the enrollment. firn cannot see from Linux whether there is such a password, so it cannot avoid this. If you remove the password later, the next MokManager request waits at its menu instead of giving up after 10 seconds. To clear the setting, run `mokutil --timeout 10` as root in the installed system.

This human step is required. A headless install can stage the request but cannot complete it unattended. Do not treat successful staging or a passed dry-run as proof of completed enrollment.

## Recover from a missed enrollment

Without the enrollment, the start stops at "Verification failed: (0x1A) Security Violation". You do not need to install again, and Secure Boot can stay on.

firn puts the image's public key on the EFI System Partition as `snosi-secure-boot-key.cer`. MokManager trusts any key you select, and other software can write to that partition. Compare the fingerprint before you enroll the key:

1. At "Security Violation", select **OK**. Press a key if a countdown appears, or type the MokManager password if this machine has one.
2. Select **Enroll key from disk**, then the EFI System Partition (`EFI-SYSTEM`), then `snosi-secure-boot-key.cer`. If the menu also offers **Reset MOK**, do not select it: it deletes enrolled keys.
3. Select **View key 0** and compare **Fingerprint** with the one your image's publisher gives. For the snosi images (Snow, Snowfield, Sundog and Floe) it is:

    ```text
    E6 E0 44 C0 19 2C 2B DA A5 D9
    A0 CB 7D 57 25 14 49 7B 49 49
    ```

4. If it differs, do not enroll the key. Turn the machine off. For a snosi image, use the snosi installer medium as described below. For another image, ask its publisher how to enroll its key.
5. If it matches, press a key to go back. Select **Continue**, then **Yes**, then **Reboot**.

This is the SHA-1 fingerprint of [snosi's public certificate](https://github.com/frostyard/snosi/blob/main/shared/native-ab/keys/mok-2026.crt). To check it yourself, download that file and run `openssl x509 -in mok-2026.crt -noout -fingerprint -sha1`.

firn 0.14.0 and older did not write that file. For a snosi image installed with those versions, or if the fingerprint differs, request the enrollment again from a snosi installer medium you verified. These commands ask for the snosi key, so they do not help with an image from another publisher:

1. Start the installer and press **Ctrl+Alt+F2**. Log in as `root`; there is no password.
2. Run these commands. `mokutil --revoke-import` first clears any enrollment request that is still pending, because `mokutil --import` would add the snosi key to it. If you had asked to enroll another key, ask for that again later. `mokutil --import` asks for a new one-time password.

    ```sh
    openssl x509 -in /usr/lib/snosi/mok.crt -outform DER -out /tmp/snosi.cer
    mokutil --revoke-import
    mokutil --import /tmp/snosi.cer
    mokutil --timeout -1
    poweroff
    ```

3. Remove the medium, start the machine and [complete the enrollment](#complete-the-next-boot) with the new password. Check the keys in the list there too: approve only if every fingerprint is one you expect.

If firmware still refuses the boot chain, check whether MOK enrollment completed and whether you used a compatible secure image. See [troubleshooting](../reference/troubleshooting.md).

## Do not use overrides to change firmware

Detection flags change firn's view of the machine only. `--secure-boot off` does not turn Secure Boot off in firmware, and `--uefi on` cannot make BIOS boot supported. Keep automatic detection unless you have a specific reason to correct it.
