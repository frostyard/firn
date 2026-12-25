package steps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

func TestBootcStorageTeardownBeforeFinalize(t *testing.T) {
	podmanErr := errors.New("podman install failed")
	for _, tt := range []struct {
		name       string
		alwaysBusy bool
		cancel     bool
		flushErr   error
	}{
		{name: "busy then free"},
		{name: "always busy", alwaysBusy: true},
		{name: "cleanup after failed and canceled install", cancel: true},
		{name: "install and cleanup both failed", alwaysBusy: true, cancel: true},
		{name: "flush failure", flushErr: errors.New("freeze failed")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			target, store, staging := filepath.Join(dir, "target"), filepath.Join(dir, "containers"), filepath.Join(dir, "tmp")
			base := filepath.Join(target, ".firn-install")
			t.Setenv("CONTAINERS_CONF_OVERRIDE", "original.conf")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var attemptedUnmounts []string
			var finalizeCalls []string
			var storeAttempts int
			var terminal progress.Event
			fake := runner.NewFake(func(ctx context.Context, name string, args ...string) ([]byte, error) {
				switch name {
				case "podman":
					if tt.alwaysBusy {
						// This open but deleted fd stands in for podman's cleanup.
						path := filepath.Join(store, "db.sql")
						f, err := os.Create(path)
						if err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() { f.Close() })
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
					}
					if tt.cancel {
						cancel()
						return nil, podmanErr
					}
				case "umount":
					if ctx.Err() != nil {
						t.Fatal("unmount inherited install cancellation")
					}
					if len(args) != 2 || args[0] != "-R" {
						t.Fatalf("non-strict unmount: %v", args)
					}
					attemptedUnmounts = append(attemptedUnmounts, args[1])
					if args[1] == store {
						storeAttempts++
						if tt.alwaysBusy || storeAttempts == 1 {
							return nil, errors.New("umount: " + store + ": target is busy")
						}
					}
				case "mount":
					if slices.Contains(args, "remount,ro") {
						finalizeCalls = append(finalizeCalls, "remount,ro")
					}
				case "fstrim":
					if _, err := os.Stat(base); !os.IsNotExist(err) {
						t.Fatalf("finalized before scratch tree was reclaimed: %v", err)
					}
					finalizeCalls = append(finalizeCalls, name)
				case "fsfreeze":
					finalizeCalls = append(finalizeCalls, name+" "+args[0])
					return nil, tt.flushErr
				}
				return nil, nil
			}, func(name string) (string, error) {
				if name == "podman" {
					return "/usr/bin/podman", nil
				}
				return "", os.ErrNotExist
			})
			env := &pipeline.Env{
				Recipe: &recipe.Recipe{}, Runner: fake, TargetDir: target,
				InstallLockPath: lockPath(t), BootcSourceRef: "example.com/image:latest",
				Emitter: progress.EmitterFunc(func(e progress.Event) error { terminal = e; return nil }),
			}
			p := pipeline.Pipeline{Steps: []pipeline.Step{
				{Name: "mount-target", Run: runMountTarget},
				{Name: "bootc-install", Run: func(ctx context.Context, env *pipeline.Env) error {
					return runBootcInstallWithRedirect(ctx, env, []string{store, staging})
				}},
				{Name: "finalize", Run: runFinalize},
			}}
			err := p.Run(ctx, env, false)
			if got := os.Getenv("CONTAINERS_CONF_OVERRIDE"); got != "original.conf" {
				t.Errorf("override was not restored: %q", got)
			}
			if tt.alwaysBusy {
				// Both frontends display the terminal error, not just the
				// store_umount_failed warning in the activity log.
				failure, ok := terminal.(progress.Error)
				if !ok || failure.Step != "bootc-install" {
					t.Fatalf("expected terminal bootc-install error, got %#v", terminal)
				}
				for _, want := range []string{"reboot into the live installer before trying again", "still busy", "db.sql (deleted)"} {
					if !strings.Contains(failure.Message, want) {
						t.Errorf("terminal error missing %q: %s", want, failure.Message)
					}
				}
				if _, err := os.Stat(base); err != nil {
					t.Fatalf("scratch not preserved with a busy mount: %v", err)
				}
				if n := len(attemptedUnmounts); n < 2 || !slices.Equal(attemptedUnmounts[n-2:], []string{base, target}) {
					t.Errorf("remaining cleanup unmounts not attempted: %v", attemptedUnmounts)
				}
			} else {
				want := []string{staging, store, store, base, target}
				if !slices.Equal(attemptedUnmounts, want) {
					t.Errorf("unmounts = %v, want %v", attemptedUnmounts, want)
				}
				if _, err := os.Stat(base); !os.IsNotExist(err) {
					t.Errorf("scratch not reclaimed: %v", err)
				}
			}
			if tt.cancel && !errors.Is(err, podmanErr) {
				t.Errorf("original install error lost: %v", err)
			}
			if tt.flushErr != nil && !errors.Is(err, tt.flushErr) {
				t.Errorf("flush failure lost: %v", err)
			}
			if tt.alwaysBusy || tt.cancel || tt.flushErr != nil {
				if terminal.Kind() != "error" {
					t.Errorf("terminal event = %v, want error", terminal)
				}
				if (tt.alwaysBusy || tt.cancel) && len(finalizeCalls) != 0 {
					t.Errorf("finalization ran after failed bootc-install: %v", finalizeCalls)
				}
			} else {
				if err != nil || terminal.Kind() != "done" {
					t.Fatalf("expected success, got %v, event %v", err, terminal)
				}
				if want := []string{"fstrim", "remount,ro", "fsfreeze -f", "fsfreeze -u"}; !slices.Equal(finalizeCalls, want) {
					t.Errorf("finalize calls = %v, want %v", finalizeCalls, want)
				}
			}
		})
	}
}
