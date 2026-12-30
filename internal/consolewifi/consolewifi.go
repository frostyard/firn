// Package consolewifi describes the optional Frostyard ISO Wi-Fi helper.
package consolewifi

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
)

const helper = "/usr/bin/firn-wifi"
const lockFile = "/run/firn-console-keymap.lock"

func Available() bool { return available(helper) }

func available(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// Layout is a tested XKB layout/variant and its name in the terminal picker.
type Layout struct {
	Spec string
	Name string
}

// Only offer XKB maps tested with ckbcomp and loadkeys. Keep the set in
// sync with snosi's firn-wifi; both repositories pin it in their tests.
var layouts = []Layout{
	{"us", "English (US)"},
	{"de", "German"},
	{"de:nodeadkeys", "German (no dead keys)"},
	{"fr", "French"},
	{"gb", "English (UK)"},
	{"us:intl", "English (US, international)"},
	{"es", "Spanish"},
	{"it", "Italian"},
	{"pt", "Portuguese"},
	{"br", "Portuguese (Brazil)"},
	{"nl", "Dutch"},
	{"pl", "Polish"},
	{"se", "Swedish"},
	{"no", "Norwegian"},
	{"dk", "Danish"},
	{"fi", "Finnish"},
	{"cz", "Czech"},
	{"jp", "Japanese"},
}

// Layouts returns the maps offered by the local Linux console wizard.
func Layouts() []Layout { return slices.Clone(layouts) }

// LookupLayout accepts only tested XKB specs, not arbitrary compiler input.
func LookupLayout(spec string) (Layout, bool) {
	for _, layout := range layouts {
		if layout.Spec == spec {
			return layout, true
		}
	}
	return Layout{}, false
}

// Instructions uses the same supported maps as the ISO helper. Never insert
// free-form XKB input into the shell command displayed to the user.
func Instructions(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		spec = "us"
	}
	if _, ok := LookupLayout(spec); !ok {
		return "The Wi-Fi console cannot use that layout; choose English (US) on Welcome and retry, or plug in Ethernet."
	}
	return fmt.Sprintf("Press Ctrl+Alt+F2 and log in as root. Run firn-wifi %s to connect with this layout. Quit the Wi-Fi tool and run chvt 1 to return.", spec)
}

// Configure runs the Wi-Fi tool after the caller releases its terminal.
// The helper independently refuses non-VT input.
func Configure(ctx context.Context, spec string) error {
	cmd := exec.CommandContext(ctx, helper, spec)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stdout
	// Let the helper stop nmtui and restore US before returning.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	return cmd.Run()
}

// Lock protects a complete console password step from the Wi-Fi helper.
// Linux shares the keymap across VTs, even when loadkeys names one VT.
func Lock() (func(), error) { return lock(lockFile) }

func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
