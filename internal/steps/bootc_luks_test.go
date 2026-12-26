package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
)

func requireCryptsetup(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("cryptsetup")
	if err != nil {
		const message = "cryptsetup not on PATH; install cryptsetup (cryptsetup-bin on Debian/Ubuntu) to run file-backed LUKS tests"
		if os.Getenv("FIRN_REQUIRE_CRYPTSETUP") == "1" {
			t.Fatal(message)
		}
		t.Skip(message)
	}
	out, err := exec.CommandContext(t.Context(), path, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("cryptsetup --version: %v: %s", err, out)
	}
	t.Logf("cryptsetup --version: %s", strings.TrimSpace(string(out)))
	return path
}

// The recovery-key disclosure and fallback-passphrase promises (progress
// protocol and the disks-and-encryption guide) mean the string the user holds
// must actually unlock the root volume. Only cryptsetup format and key checks
// run for real, on a sparse file; no mapper, mounts, actual disks or TPM.
func TestBootcLUKSUnlockMaterialOpensVolume(t *testing.T) {
	cryptsetup := requireCryptsetup(t)
	for _, mode := range []string{"tpm2-luks", "tpm2-luks-passphrase"} {
		t.Run(mode, func(t *testing.T) {
			const typed = "  a disk passphrase  "
			src := fmt.Sprintf(bootcBase, mode)
			if mode == "tpm2-luks-passphrase" {
				file := filepath.Join(t.TempDir(), "passphrase")
				// A text file's final LF is not part of the typed passphrase;
				// leading and trailing spaces are.
				if err := os.WriteFile(file, []byte(typed+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				src = strings.Replace(src, "[system]", fmt.Sprintf("passphrase_file = %q\n[system]", file), 1)
			}
			l := load(t, src)
			image := filepath.Join(t.TempDir(), "root.luks")
			if err := os.WriteFile(image, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(image, 40<<20); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			real := runner.New()
			enrolls := 0
			fake := runner.NewFake(func(ctx context.Context, name string, args ...string) ([]byte, error) {
				switch {
				case name == "cryptsetup" && len(args) > 0 && args[0] == "luksFormat":
					// Refuse any unexpected operands or options. The only real
					// format command can write to the test's own regular file.
					format := []string{"luksFormat", "--batch-mode", "--type=luks2", "--key-file=-"}
					if !slices.Equal(args, append(format, "/dev/vda2")) {
						return nil, errors.New("unexpected cryptsetup format arguments for the fixture root partition")
					}
					input, ok := runner.Stdin(ctx)
					if !ok {
						return nil, errors.New("luksFormat did not receive its key via stdin")
					}
					// Keep the fixture cheap and within unprivileged CI's locked
					// memory limit. These KDF options are test-only.
					return real.RunInput(ctx, input, cryptsetup,
						append(format, "--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000", image)...)
				case name == "systemd-cryptenroll":
					enrolls++
					if len(args) == 0 || args[len(args)-1] != "/dev/vda2" {
						return nil, errors.New("TPM enrollment must use the LUKS partition, not its mapper")
					}
					for _, arg := range args {
						if path, ok := strings.CutPrefix(arg, "--unlock-key-file="); ok {
							key, err := os.ReadFile(path)
							if err != nil || len(key) == 0 {
								return nil, fmt.Errorf("TPM enrollment needs a readable, nonempty unlock key file (read error: %v)", err)
							}
							// Test the raw file bytes, just as enrollment consumes them.
							return real.RunInput(ctx, string(key), cryptsetup, "open", "--test-passphrase", "--key-file=-", image)
						}
					}
					return nil, errors.New("TPM enrollment did not supply an unlock key file")
				}
				return bootcFixtureExec(ctx, name, args...)
			}, bootcFixtureLookPath)
			var disclosed []string
			env := &pipeline.Env{
				Recipe: &l.Recipe, Runner: fake, UEFI: true, Version: "test",
				InstallLockPath: lockPath(t), TargetDir: bootcFixtureTarget(t), ScratchDir: t.TempDir(),
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					if k, ok := e.(progress.RecoveryKey); ok {
						disclosed = append(disclosed, k.Key)
					}
					return nil
				}),
			}
			env.Machine.TPM = true
			if err := Assemble(l).Run(ctx, env, false); err != nil {
				t.Fatalf("encrypted pipeline: %v", err)
			}
			if enrolls != 1 {
				t.Errorf("TPM enrollment ran %d times, want once", enrolls)
			}
			unlock := typed
			if mode == "tpm2-luks" {
				if len(disclosed) != 1 || disclosed[0] == "" {
					t.Fatal("expected one nonempty recovery_key event")
				}
				unlock = disclosed[0]
			}
			// Without --key-file, cryptsetup reads a newline-terminated
			// passphrase from stdin just as a person would type it.
			if _, err := real.RunInput(ctx, unlock+"\n", cryptsetup, "open", "--test-passphrase", image); err != nil {
				t.Fatalf("user's unlock secret did not open the file-backed LUKS volume: %v", err)
			}
		})
	}
}
