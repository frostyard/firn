package consolewifi

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestInstructionsUseOnlySupportedMaps(t *testing.T) {
	for spec, want := range map[string]string{
		"": "firn-wifi us", " de:nodeadkeys ": "firn-wifi de:nodeadkeys", "fr": "firn-wifi fr",
		"us:intl": "retry, or plug in Ethernet", "de; echo unexpected": "retry, or plug in Ethernet",
	} {
		got := Instructions(spec)
		if !strings.Contains(got, want) || strings.Contains(got, "echo unexpected") {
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
