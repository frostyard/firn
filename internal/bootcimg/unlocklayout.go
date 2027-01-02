package bootcimg

import (
	"context"

	"github.com/frostyard/firn/internal/runner"
)

// UnlockLayoutLabel advertises snosi's signed startup keyboard protocol,
// not the layout used by the installed system after unlock.
const UnlockLayoutLabel = "io.snosi.bootc.unlock-layout"

// HasUnlockLayoutV1 checks just the metadata. The caller must independently
// verify the digest before relying on this label.
func (s Source) HasUnlockLayoutV1() bool {
	return s.Pinned && s.Inspected && s.Labels[UnlockLayoutLabel] == "1"
}

// VerifiedUnlockRef confirms an optional capability before passphrase entry.
// Reinspect the exact digest, not the tag that led to it. A single best-effort
// signature check fits in the preview's deadline; preflight still uses the
// normal required verification, with retries.
func VerifiedUnlockRef(ctx context.Context, r *runner.Runner, source Source, key string) string {
	if key == "" || !source.HasUnlockLayoutV1() || !IsImmutableRegistryRef(source.Ref) {
		return ""
	}
	ref := bareImageRef(source.Ref)
	selected, err := CheckAndPinImage(ctx, r, ref, "", nil, nil)
	if err != nil || !selected.HasUnlockLayoutV1() {
		return ""
	}
	if _, err := r.Run(ctx, "cosign", "verify", "--key", key, ref); err != nil {
		return ""
	}
	return ref
}

// StartupLayout identifies the plain pc105 maps in snosi's signed UKI. Both
// wizards apply these canonical specs with no variant, model override or
// additional options. Do not normalize other inputs into an allowed layout.
func StartupLayout(bootloader, spec string) string {
	if bootloader != "" && bootloader != "systemd" {
		return ""
	}
	switch spec {
	case "us", "de", "fr":
		return spec
	default:
		return ""
	}
}

// UnlockKeyboard is the verified image pin and the keyboard applied for disk
// passphrase entry. The zero value leaves startup on the US fallback path.
type UnlockKeyboard struct {
	Ref    string
	Layout string
}

// UnlockKeyboardName names the layout used at the disk unlock prompt.
func UnlockKeyboardName(layout string) string {
	switch layout {
	case "de":
		return "German (DE)"
	case "fr":
		return "French (FR)"
	default:
		return "US"
	}
}

// UnlockKeyboardHelp describes only the maps the v1 startup prompt can select.
func UnlockKeyboardHelp(layout string) string {
	return "Startup keyboard: " + UnlockKeyboardName(layout) + ". Use the same keys here and at startup. Prefer characters you can type directly on that layout."
}
