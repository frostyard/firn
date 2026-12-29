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
	"testing/synctest"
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

// Both interactive frontends wrap the emitter with this acknowledgement
// gate. Exercise it at the LUKS step, not just at a display reducer: while
// the user is saving the key neither cryptsetup command can run.
func TestLUKSFormatWaitsForInteractiveRecoveryKey(t *testing.T) {
	l := load(t, fmt.Sprintf(bootcBase, "tpm2-luks"))
	for _, tc := range []struct {
		name   string
		cancel bool
	}{
		{name: "acknowledged"},
		{name: "canceled", cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				ch := progress.NewChannel(1)
				ack := make(chan struct{})
				var calls, keys []string
				env := &pipeline.Env{
					Recipe:  &l.Recipe,
					Emitter: progress.WaitForKeyAcknowledgement(ctx, ch, ack),
					Runner: runner.NewFake(func(ctx context.Context, name string, args ...string) ([]byte, error) {
						if name == "cryptsetup" && len(args) != 0 && (args[0] == "luksFormat" || args[0] == "luksOpen") {
							key, _ := runner.Stdin(ctx)
							calls = append(calls, args[0])
							keys = append(keys, key)
						}
						return nil, nil
					}, bootcFixtureLookPath),
				}
				result := make(chan error, 1)
				go func() { result <- runLuksFormat(ctx, env) }()
				synctest.Wait()
				var key string
				select {
				case e := <-ch.Events():
					if ev, ok := e.(progress.RecoveryKey); ok {
						key = ev.Key
					}
				default:
				}
				if len(key) != 32 || strings.Trim(key, "cbdefghijklnrtuv") != "" || len(calls) != 0 {
					t.Fatal("the literal modhex key must be delivered before either cryptsetup command")
				}
				select {
				case <-result:
					t.Fatal("the LUKS step returned before acknowledgement")
				default:
				}

				if tc.cancel {
					cancel()
					if err := <-result; !errors.Is(err, context.Canceled) || len(calls) != 0 {
						t.Fatalf("cancellation must stop before either cryptsetup command (error %v, calls %v)", err, calls)
					}
					return
				}
				close(ack)
				if err := <-result; err != nil {
					t.Fatalf("format after acknowledgement: %v", err)
				}
				if !slices.Equal(calls, []string{"luksFormat", "luksOpen"}) || !slices.Equal(keys, []string{key, key}) {
					t.Fatal("luksFormat then luksOpen must get the exact disclosed key via stdin")
				}
			})
		})
	}
}

// The step engine promises to unwind the install on every exit path. Cancel
// during TPM enrollment, while the mapper and the on-disk unlock key both exist
// and before retag-root has a chance to close the mapper itself.
func TestBootcLUKSCancellationCleansUp(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	l := load(t, fmt.Sprintf(bootcBase, "tpm2-luks"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var mapperOpen bool
	var keyPath string
	fake := runner.NewFake(func(cmdCtx context.Context, name string, args ...string) ([]byte, error) {
		// Like exec.CommandContext, a canceled context cannot start a
		// subprocess. A cleanup attempt with that context is not a close.
		if err := cmdCtx.Err(); err != nil {
			return nil, err
		}
		switch {
		case name == "cryptsetup" && len(args) > 0 && args[0] == "luksOpen":
			mapperOpen = true
		case name == "cryptsetup" && slices.Equal(args, []string{"luksClose", "firn-root"}):
			mapperOpen = false
		case name == "systemd-cryptenroll":
			if !mapperOpen {
				t.Fatal("fixture reached TPM enrollment without an open LUKS mapper")
			}
			for _, arg := range args {
				if path, ok := strings.CutPrefix(arg, "--unlock-key-file="); ok {
					keyPath = path
					break
				}
			}
			if fi, err := os.Stat(keyPath); err != nil || fi.Size() == 0 {
				t.Fatalf("expected a nonempty temporary unlock-key file before cancellation (stat error: %v)", err)
			}
			cancel()
			return nil, ctx.Err()
		}
		return bootcFixtureExec(cmdCtx, name, args...)
	}, bootcFixtureLookPath)
	env := &pipeline.Env{
		Recipe: &l.Recipe, Runner: fake, UEFI: true, Version: "test",
		InstallLockPath: lockPath(t), TargetDir: bootcFixtureTarget(t), ScratchDir: t.TempDir(),
		Emitter: progress.EmitterFunc(func(progress.Event) error { return nil }),
	}
	env.Machine.TPM = true
	if err := Assemble(l).Run(ctx, env, false); !errors.Is(err, context.Canceled) || keyPath == "" {
		t.Fatalf("expected cancellation during TPM enrollment, got %v", err)
	}
	if mapperOpen {
		t.Error("LUKS mapper is still open after cancellation")
	}
	if _, err := os.Stat(keyPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary unlock-key file was not removed after cancellation (stat error: %v)", err)
	}
}
