package recipe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateUnlockLayout(t *testing.T) {
	ref := "ghcr.io/frostyard/snow@sha256:" + strings.Repeat("a", 64)
	key := filepath.Join(t.TempDir(), "cosign.pub")
	if err := os.WriteFile(key, []byte("public key"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Recipe)
		ok     bool
	}{
		{name: "valid", ok: true},
		{name: "variant", change: func(r *Recipe) { r.System.Keyboard = "de:nodeadkeys" }},
		{name: "different keyboard", change: func(r *Recipe) { r.System.Keyboard = "fr" }},
		{name: "unsupported matching layout", change: func(r *Recipe) { r.System.Keyboard, r.Security.UnlockLayout = "gb", "gb" }},
		{name: "hostile id", change: func(r *Recipe) { r.Security.UnlockLayout = "de\n" }},
		{name: "grub", change: func(r *Recipe) { r.Target.Bootloader = "grub2" }},
		{name: "moving tag", change: func(r *Recipe) { r.Image.Ref = "ghcr.io/frostyard/snow:latest" }},
		{name: "unsigned", change: func(r *Recipe) { r.Image.CosignPubKey = "" }},
		{name: "tpm only", change: func(r *Recipe) { r.Security.Encryption, r.Security.Passphrase = "tpm2-luks", "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Recipe{
				Version:  SchemaVersion,
				Image:    Image{Family: FamilyBootc, Ref: ref, CosignPubKey: key},
				Target:   Target{Disk: "/dev/vda", Filesystem: "ext4"},
				Security: Security{Encryption: "luks-passphrase", Passphrase: "test only", UnlockLayout: "de"},
				System:   System{Hostname: "frost01", Keyboard: "de"},
			}
			if tc.change != nil {
				tc.change(&r)
			}
			data, err := Marshal(&r)
			if err != nil {
				t.Fatal(err)
			}
			l, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			issues := Validate(l, Env{TPM: true})
			if (len(issues) == 0) != tc.ok || !tc.ok && !hasIssue(issues, "security.unlock_layout", CodeEnum) {
				t.Fatalf("validate = %v; want unlock layout accepted = %t", issues, tc.ok)
			}
		})
	}
}
