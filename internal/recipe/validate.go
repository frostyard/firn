package recipe

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/frostyard/firn/internal/bootcimg"
)

// BootcV1EndDate is the day bootc recipe version 1 stops being accepted:
// from 2026-12-30T00:00:00Z the validator rejects it.
const BootcV1EndDate = "2026-12-30"

// bootcV1End is the UTC instant BootcV1EndDate names.
var bootcV1End = time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)

// BootcV1Expired reports whether now is on or after BootcV1EndDate. The
// comparison is in UTC, so the local zone of now does not matter.
func BootcV1Expired(now time.Time) bool { return !now.UTC().Before(bootcV1End) }

// Env carries the install-machine facts validation depends on (spec
// rule 3). Callers supply these without hardware probing in validation.
type Env struct {
	SecureBoot bool
	TPM        bool
	// ZoneinfoDir is the install machine's TZif directory. An empty path
	// uses /usr/share/zoneinfo.
	ZoneinfoDir string
	// Now reports the current time for the bootc-v1 end-date check. Nil
	// means time.Now; tests inject a fixed clock.
	Now func() time.Time
}

// now applies the injected clock, defaulting to time.Now.
func (e Env) now() time.Time {
	if e.Now == nil {
		return time.Now()
	}
	return e.Now()
}

// Issue is one validation failure. Code is a stable identifier (one
// per spec rule family) so tests and callers can assert on the exact
// violation; Field is the dotted recipe path.
type Issue struct {
	Code    string
	Field   string
	Message string
}

func (i Issue) Error() string { return fmt.Sprintf("%s: %s (%s)", i.Field, i.Message, i.Code) }

// Issue codes.
const (
	CodeVersion           = "bad-version"
	CodeDeprecatedVersion = "deprecated-version"
	CodeExpiredVersion    = "expired-version"
	CodeRequired          = "required"
	CodeEnum              = "enum"
	CodeFamilyScope       = "family-scope"
	CodeMutex             = "mutex"
	CodeSecretFile        = "secret-file"
	CodeFile              = "file"
	CodeDisk              = "disk"
	CodeHostname          = "hostname"
	CodeLocale            = "locale"
	CodeTimezone          = "timezone"
	CodeKeyboard          = "keyboard"
	CodeUsername          = "username"
	CodeFullname          = "fullname"
	CodeGroup             = "group"
	CodeSSHKey            = "ssh-key"
	CodeHash              = "password-hash"
	CodePassphrase        = "passphrase"
	CodeMok               = "mok"
	CodeTPM               = "tpm"
	CodeSubvolumes        = "subvolumes"
)

var (
	hostnameLabelRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$`)
	localeRe        = regexp.MustCompile(`^[a-z]{2,3}_[A-Z]{2}(\.[A-Za-z0-9-]+)?$`)
	usernameRe      = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)
	sshKeyRe        = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-[a-z0-9-]+|sk-[a-z0-9-]+@openssh\.com|sk-ssh-ed25519@openssh\.com)[ \t]+[A-Za-z0-9+/]+={0,3}(?:[ \t]+[^\r\n]*)?$`)
)

// Deprecations reports migration guidance separately from validation errors.
// Bootc version 1 gets the deprecation warning only before its end date; on
// and after that date validation rejects it instead.
func Deprecations(l *Loaded, env Env) []Issue {
	if l.Recipe.Version != SchemaVersionV1Bootc || l.Recipe.Image.Family != FamilyBootc {
		return nil
	}
	if BootcV1Expired(env.now()) {
		return nil
	}
	return []Issue{{Code: CodeDeprecatedVersion, Field: "version", Message: fmt.Sprintf("bootc recipe version 1 is deprecated and is rejected on and after %s; validate the bootc fields, then change only version to 2", BootcV1EndDate)}}
}

// Validate checks a loaded recipe against the schema spec and the
// install-machine environment. It returns every violation found (spec
// asks for a distinct error per rule), or nil when the recipe is valid.
func Validate(l *Loaded, env Env) []Issue {
	var issues []Issue
	add := func(code, field, format string, args ...any) {
		issues = append(issues, Issue{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}
	r := &l.Recipe
	if l.legacyAB {
		return []Issue{{Code: CodeFamilyScope, Field: "image.family", Message: "A/B version 1 is unsupported by this bootc-only Firn; no conversion was performed; use a pre-transition installer only where separately authorized"}}
	}
	if r.Version == SchemaVersionV1Bootc && BootcV1Expired(env.now()) {
		return []Issue{{Code: CodeExpiredVersion, Field: "version", Message: fmt.Sprintf("bootc recipe version 1 is no longer accepted on and after %s; validate the bootc fields, then change only version to 2; no conversion was performed", BootcV1EndDate)}}
	}

	if r.Version != SchemaVersion && r.Version != SchemaVersionV1Bootc {
		add(CodeVersion, "version", "schema version %d is not supported (this firn implements version %d)", r.Version, SchemaVersion)
	}

	family := r.Image.Family
	switch family {
	case FamilyBootc:
	case "":
		add(CodeRequired, "image.family", "family is required and never inferred")
	default:
		add(CodeEnum, "image.family", "must be %q, got %q", FamilyBootc, family)
	}

	validateImage(l, add)
	validateTarget(l, add)
	validateSecurity(l, env, add)
	validateSystem(l, env, add)

	return issues
}

// ValidateImageSelection applies the canonical, machine-independent image
// constraints to a prospective image selection. The TUI catalog uses this
// before displaying an entry; full recipe validation additionally checks
// field presence/scoping and files on the install machine.
func ValidateImageSelection(img Image) []Issue {
	var issues []Issue
	add := func(code, field, format string, args ...any) {
		issues = append(issues, Issue{Code: code, Field: field, Message: fmt.Sprintf(format, args...)})
	}
	validateImageSelection(&img, add)
	return issues
}

func validateImage(l *Loaded, add func(code, field, format string, args ...any)) {
	img := &l.Recipe.Image
	validateImageSelection(img, add)
	if img.CosignPubKey != "" {
		checkFile(img.CosignPubKey, "image.cosign_pub_key", false, add)
	}
}

func validateImageSelection(img *Image, add func(code, field, format string, args ...any)) {
	family := img.Family
	switch family {
	case FamilyBootc:
		if img.Ref == "" {
			add(CodeRequired, "image.ref", "OCI image reference is required for family %q", FamilyBootc)
		} else if strings.ContainsAny(img.Ref, " \t") {
			add(CodeEnum, "image.ref", "not a valid OCI reference")
		}
		if img.TargetRef != "" && strings.ContainsAny(img.TargetRef, " \t\r\n") {
			add(CodeEnum, "image.target_ref", "not a valid OCI reference")
		}
		if img.CosignPubKey != "" {
			if !bootcimg.IsRegistryRef(img.Ref) {
				add(CodeEnum, "image.ref", "cosign verification requires a registry image reference")
			}
		}
	}
}

func validateTarget(l *Loaded, add func(code, field, format string, args ...any)) {
	t := &l.Recipe.Target
	if t.Disk == "" {
		add(CodeRequired, "target.disk", "target disk is required")
	} else if !strings.HasPrefix(t.Disk, "/dev/") {
		add(CodeDisk, "target.disk", "must be a whole-disk block device path under /dev/")
	}

	switch t.Filesystem {
	case "btrfs", "xfs", "ext4":
	case "":
		add(CodeRequired, "target.filesystem", "root filesystem is required for family %q", FamilyBootc)
	default:
		add(CodeEnum, "target.filesystem", "must be btrfs, xfs, or ext4; got %q", t.Filesystem)
	}
	if t.BtrfsSubvolumes && t.Filesystem != "btrfs" {
		add(CodeSubvolumes, "target.btrfs_subvolumes", "requires filesystem = %q", "btrfs")
	}
	switch t.Bootloader {
	case "", "systemd", "grub2":
	default:
		add(CodeEnum, "target.bootloader", "must be systemd or grub2; got %q", t.Bootloader)
	}
}

func validateSecurity(l *Loaded, env Env, add func(code, field, format string, args ...any)) {
	s := &l.Recipe.Security

	wantsPassphrase := false
	switch s.Encryption {
	case "none", "tpm2-luks":
	case "luks-passphrase", "tpm2-luks-passphrase":
		wantsPassphrase = true
	case "":
		add(CodeRequired, "security.encryption", "encryption is always explicit (ADR-0004); it is never defaulted")
	default:
		add(CodeEnum, "security.encryption", "must be none, luks-passphrase, tpm2-luks, or tpm2-luks-passphrase for family %q; got %q", FamilyBootc, s.Encryption)
	}

	if strings.HasPrefix(s.Encryption, "tpm2-") && !env.TPM {
		add(CodeTPM, "security.encryption", "%q requires a TPM and this machine has none (no silent fallback)", s.Encryption)
	}

	hasInline, hasFile := s.Passphrase != "", s.PassphraseFile != ""
	switch {
	case wantsPassphrase && hasInline == hasFile: // both or neither
		add(CodePassphrase, "security.passphrase", "exactly one of passphrase or passphrase_file is required for %q", s.Encryption)
	case !wantsPassphrase && (hasInline || hasFile):
		add(CodePassphrase, "security.passphrase", "passphrase fields do not apply to encryption %q", s.Encryption)
	}
	if hasFile {
		checkSecretFile(s.PassphraseFile, "security.passphrase_file", nil, add)
	}
	if l.IsSet("security", "unlock_layout") {
		layout := bootcimg.StartupLayout(l.Recipe.Target.Bootloader, l.Recipe.System.Keyboard)
		if !wantsPassphrase || layout == "" || s.UnlockLayout != layout || l.Recipe.Image.CosignPubKey == "" ||
			!bootcimg.IsImmutableRegistryRef(l.Recipe.Image.Ref) {
			add(CodeEnum, "security.unlock_layout", "requires a matching default us, de or fr keyboard, passphrase encryption, systemd-boot, and a signature-verified image digest")
		}
	}
	// Secure Boot MOK enrollment is explicit (ADR-0014).
	if env.SecureBoot {
		switch s.Mok {
		case "enroll":
			if s.MokPasswordFile == "" {
				add(CodeRequired, "security.mok_password_file", "required when mok = %q", "enroll")
			} else {
				checkSecretFile(s.MokPasswordFile, "security.mok_password_file", ValidateMOKPassword, add)
			}
		case "skip":
			if s.MokPasswordFile != "" {
				add(CodeMok, "security.mok_password_file", "does not apply when mok = %q", "skip")
			}
		case "":
			add(CodeRequired, "security.mok", "Secure Boot is active: mok must be %q or %q (explicit, never defaulted)", "enroll", "skip")
		default:
			add(CodeEnum, "security.mok", "must be enroll or skip; got %q", s.Mok)
		}
	} else if l.IsSet("security", "mok") || l.IsSet("security", "mok_password_file") {
		add(CodeMok, "security.mok", "Secure Boot is not active on this machine; mok fields do not apply")
	}
}

func validateSystem(l *Loaded, env Env, add func(code, field, format string, args ...any)) {
	sys := &l.Recipe.System

	if sys.Hostname == "" {
		add(CodeRequired, "system.hostname", "hostname is required")
	} else if !validHostname(sys.Hostname) {
		add(CodeHostname, "system.hostname", "must be RFC 1123 host label(s), max 253 chars")
	}
	if sys.Locale != "" && !localeRe.MatchString(sys.Locale) {
		add(CodeLocale, "system.locale", "must look like ll_CC or ll_CC.ENC (e.g. en_US.UTF-8)")
	}
	if err := ValidateTimezone(sys.Timezone, env.ZoneinfoDir); err != nil {
		add(CodeTimezone, "system.timezone", "%v", err)
	}
	if err := ValidateKeyboard(sys.Keyboard); err != nil {
		add(CodeKeyboard, "system.keyboard", "%v", err)
	}

	checkSSHKey(sys.RootSSHAuthorizedKey, sys.RootSSHAuthorizedKeyFile, "system.root_ssh_authorized_key", add)

	if l.IsSet("system", "user") {
		u := sys.User
		if u == nil || u.Name == "" {
			add(CodeRequired, "system.user.name", "user table requires a name")
		} else if err := ValidateUsername(u.Name); err != nil {
			add(CodeUsername, "system.user.name", "%v", err)
		}
		if u != nil {
			if err := ValidateFullname(u.Fullname); err != nil {
				add(CodeFullname, "system.user.fullname", "%v", err)
			}
			hasFile, hasHash := u.PasswordFile != "", u.PasswordHash != ""
			if hasFile == hasHash { // both or neither
				add(CodeMutex, "system.user.password_file", "exactly one of password_file or password_hash is required")
			}
			if hasFile {
				checkSecretFile(u.PasswordFile, "system.user.password_file", nil, add)
			}
			if hasHash && !strings.HasPrefix(u.PasswordHash, "$") {
				add(CodeHash, "system.user.password_hash", "must be a crypt(5) hash beginning with $")
			}
			for _, g := range u.Groups {
				if !usernameRe.MatchString(g) {
					add(CodeGroup, "system.user.groups", "invalid group name %q", g)
				}
			}
			checkSSHKey(u.SSHAuthorizedKey, u.SSHAuthorizedKeyFile, "system.user.ssh_authorized_key", add)
		}
	}
}

func checkSSHKey(inline, file, field string, add func(code, field, format string, args ...any)) {
	if inline != "" && file != "" {
		add(CodeMutex, field, "inline and _file variants are mutually exclusive")
		return
	}
	if inline != "" {
		if err := ValidateSSHAuthorizedKeys(inline); err != nil {
			add(CodeSSHKey, field, "%v", err)
		}
	}
	if file != "" {
		fileField := field + "_file"
		checkFile(file, fileField, false, add)
		fi, err := os.Stat(file)
		if err != nil || !fi.Mode().IsRegular() {
			return
		}
		data, err := os.ReadFile(file)
		if err != nil {
			add(CodeFile, fileField, "cannot read %q: %v", file, err)
			return
		}
		if err := ValidateSSHAuthorizedKeys(string(data)); err != nil {
			add(CodeSSHKey, fileField, "%v", err)
		}
	}
}

// ValidateSSHAuthorizedKeys validates one or more newline-separated OpenSSH
// public-key records. Unlike snosi-install, which copied a caller-provided
// file verbatim, firn fails closed at its recipe boundary: blank lines,
// authorized_keys options, and non-key content are rejected. A trailing
// newline is permitted.
func ValidateSSHAuthorizedKeys(keys string) error {
	// Permit the conventional single final newline without erasing leading
	// or repeated blank records, which must still fail per the schema.
	keys = strings.TrimSuffix(keys, "\n")
	if strings.TrimSpace(keys) == "" {
		return errors.New("must contain at least one OpenSSH public key line")
	}
	for i, line := range strings.Split(keys, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !sshKeyRe.MatchString(line) {
			return fmt.Errorf("line %d must be an OpenSSH public key (ssh-ed25519 AAAA...)", i+1)
		}
	}
	return nil
}

// checkFile enforces spec rule 2: *_file fields reference existing
// regular files; secret-valued ones must additionally not be
// world-readable.
func checkFile(path, field string, secret bool, add func(code, field, format string, args ...any)) bool {
	code := CodeFile
	if secret {
		code = CodeSecretFile
	}
	fi, err := os.Stat(path)
	if err != nil {
		add(code, field, "cannot read %q: file must exist at validation time", path)
		return false
	}
	if !fi.Mode().IsRegular() {
		add(code, field, "%q is not a regular file", path)
		return false
	}
	if secret && fi.Mode().Perm()&0o004 != 0 {
		add(code, field, "%q is world-readable; secret files must not be", path)
		return false
	}
	return true
}

func validHostname(h string) bool {
	if len(h) > 253 {
		return false
	}
	for label := range strings.SplitSeq(h, ".") {
		if len(label) == 0 || len(label) > 63 || !hostnameLabelRe.MatchString(label) {
			return false
		}
	}
	return true
}
