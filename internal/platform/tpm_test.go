package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTPMVersionIs2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tpm_version_major")
	if tpmVersionIs2(path) {
		t.Error("missing TPM major version was accepted as TPM 2.0")
	}
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"2\n", true},
		{"1\n", false},
		{"10\n", false},
		{"", false},
	} {
		if err := os.WriteFile(path, []byte(tc.version), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := tpmVersionIs2(path); got != tc.want {
			t.Errorf("TPM major version %q: got %v, want %v", tc.version, got, tc.want)
		}
	}
}
