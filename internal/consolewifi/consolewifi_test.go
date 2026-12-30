package consolewifi

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestConsoleLayoutContract(t *testing.T) {
	// Same ordered contract as test/firn-wifi-test.py in snosi.
	const want = "us de de:nodeadkeys fr gb us:intl es it pt br nl pl se no dk fi cz jp"
	var specs []string
	for _, layout := range Layouts() {
		specs = append(specs, layout.Spec)
		if layout.Name == "" || !strings.Contains(Instructions(layout.Spec), "Run firn-wifi "+layout.Spec+" to connect") {
			t.Errorf("missing picker label or Wi-Fi instructions for %q", layout.Spec)
		}
	}
	if got := strings.Join(specs, " "); got != want {
		t.Fatalf("console layout contract: got %q; want %q", got, want)
	}
}

func TestInstructionsUseOnlySupportedMaps(t *testing.T) {
	for spec, want := range map[string]string{
		"": "firn-wifi us", " de:nodeadkeys ": "firn-wifi de:nodeadkeys", "fr": "firn-wifi fr",
		"ru":                  "choose English (US) on Welcome and retry, or plug in Ethernet",
		"de; echo unexpected": "choose English (US) on Welcome and retry, or plug in Ethernet",
	} {
		got := Instructions(spec)
		if !strings.Contains(got, want) || strings.Contains(got, "echo unexpected") ||
			(spec == "ru" && strings.Contains(got, "Run firn-wifi")) {
			t.Errorf("Instructions(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestAvailableNeedsExecutableFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "firn-wifi")
	if available(dir) || available(path) {
		t.Fatal("an absent helper or a directory cannot run Wi-Fi")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if available(path) {
		t.Fatal("non-executable helper reported available")
	}
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if !available(path) {
		t.Fatal("executable helper not found")
	}
}

func TestLockSerializesVTKeyboardOwners(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lock(path); !errors.Is(err, syscall.EWOULDBLOCK) {
		if second != nil {
			second()
		}
		unlock()
		t.Fatalf("second VT owner: got %v, want EWOULDBLOCK", err)
	}
	unlock()
	next, err := lock(path)
	if err != nil {
		t.Fatalf("lock was not released: %v", err)
	}
	next()
	if _, err := lock(path + "/not-a-file"); err == nil {
		t.Fatal("bad lock path reported success")
	}
}
