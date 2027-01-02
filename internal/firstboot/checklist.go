// Package firstboot supplies the next-boot guidance shared by the installers.
package firstboot

import "github.com/frostyard/firn/internal/bootcimg"

// Options describes the completed install, without passwords or key material.
type Options struct {
	Encryption   string
	UnlockLayout string
	EnrollMOK    bool
}

// Steps lists the actions in startup order. MokManager runs before the disk
// unlock prompt, but mokutil may succeed without staging a request. A pending
// deletion can also open MokManager without offering Enroll MOK.
func (o Options) Steps() []string {
	var steps []string
	if o.EnrollMOK {
		steps = append(steps,
			"If the blue MokManager screen counts down, press a key. For the expected enrollment, choose Enroll MOK right away if offered, not Continue boot.",
			"To finish enrolling, choose Continue, then Yes. Type the one-time password with English (US) keys, then choose Reboot.",
		)
	}
	switch o.Encryption {
	case "luks-passphrase":
		steps = append(steps, "At the disk unlock prompt, type your disk passphrase with "+bootcimg.UnlockKeyboardName(o.UnlockLayout)+" keys.")
	case "tpm2-luks":
		steps = append(steps, "The TPM normally unlocks the disk automatically.")
	case "tpm2-luks-passphrase":
		steps = append(steps, "The TPM normally unlocks the disk automatically. If prompted, type your disk passphrase with "+bootcimg.UnlockKeyboardName(o.UnlockLayout)+" keys.")
	}
	return steps
}

// Recovery describes how to recover an expected enrollment. mokutil skips an
// already-pending key without replacing its password. MokManager consumes the
// pending request before showing its menu. The EFI key file can be replaced,
// so a matching file name is not proof that the key is the one to enroll.
func (o Options) Recovery() []string {
	if !o.EnrollMOK {
		return nil
	}
	return []string{
		"Continue boot or restarting from the blue menu loses a pending enrollment. If the password is refused, try the one from an earlier install, if any.",
		"If startup stops at a Security Violation, see the Secure Boot guide at frostyard.github.io/firn. Recover with snosi-secure-boot-key.cer on the EFI partition. Check its fingerprint in View key 0 against the guide before enrolling it.",
	}
}
