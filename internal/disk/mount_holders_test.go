package disk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/frostyard/firn/internal/runner"
)

func TestUnmountRecursiveReportsBusyHolder(t *testing.T) {
	proc := t.TempDir()
	for path, text := range map[string]string{
		"self/mountinfo": `22 1 0:15 / /var/lib/containers rw - btrfs /dev/vda2 rw
23 22 0:16 / /var/lib/containers/overlay\040mount rw - overlay overlay rw
24 1 0:17 / /var/lib/containers2 rw - ext4 /dev/vdb2 rw
`,
		"123/comm":     "podman\n",
		"123/fdinfo/7": "pos:\t0\nmnt_id:\t23\n",
		"124/comm":     "unrelated\n",
		"124/fdinfo/7": "pos:\t0\nmnt_id:\t24\n",
	} {
		p := filepath.Join(proc, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for pid, db := range map[string]string{"123": "/storage/db.sql (deleted)", "124": "/var/lib/containers2/db.sql"} {
		fdDir := filepath.Join(proc, pid, "fd")
		if err := os.MkdirAll(fdDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(db, filepath.Join(fdDir, "7")); err != nil {
			t.Fatal(err)
		}
	}

	const target = "/var/lib/containers"
	busy := errors.New("umount: /var/lib/containers/overlay mount: target is busy")
	var attempts, sleeps int
	r := runner.NewFake(func(ctx context.Context, name string, args ...string) ([]byte, error) {
		attempts++
		if name != "umount" || len(args) != 2 || args[0] != "-R" || args[1] != target {
			t.Fatalf("unexpected command: %s %v", name, args)
		}
		if _, ok := ctx.Deadline(); ok {
			t.Fatal("retry window must not impose a command deadline")
		}
		return nil, busy
	}, nil).WithSleep(func(d time.Duration) {
		sleeps++
		if d != time.Second {
			t.Errorf("retry interval = %v, want 1s", d)
		}
	})
	err := unmountRecursive(context.Background(), r, target, proc)
	if !errors.Is(err, busy) {
		t.Fatalf("expected wrapped busy error, got %v", err)
	}
	for _, want := range []string{`"podman" (PID 123`, "/storage/db.sql (deleted)", `"/var/lib/containers/overlay mount" (mount ID 23`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "unrelated") || strings.Contains(err.Error(), "/var/lib/containers2") {
		t.Errorf("diagnostic included a mount outside the target: %v", err)
	}
	if attempts != 31 || sleeps != 30 {
		t.Errorf("got %d attempts and %d sleeps, want 31 attempts and 30 sleeps", attempts, sleeps)
	}
}

// Simulate a slow flush without a real disk or a 33-second test. Exercise
// both an initial unmount and a retry that begins inside the busy window.
func TestUnmountRecursiveLetsSlowCommandsFinish(t *testing.T) {
	busy := errors.New("target is busy")
	for _, tt := range []struct {
		name      string
		firstBusy bool
		result    error
	}{
		{name: "slow initial success"},
		{name: "slow retry success", firstBusy: true},
		{name: "slow retry still busy", firstBusy: true, result: busy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			proc := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				wantAttempts := 1
				if tt.firstBusy {
					wantAttempts++
				}
				var attempts int
				r := runner.NewFake(func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
					attempts++
					if attempts > wantAttempts {
						t.Fatal("started another unmount after the retry window expired")
					}
					if tt.firstBusy && attempts == 1 {
						return nil, busy
					}
					flush := time.NewTimer(unmountWait + 3*time.Second)
					defer flush.Stop()
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-flush.C:
						return nil, tt.result
					}
				}, nil).WithSleep(time.Sleep)
				err := unmountRecursive(context.Background(), r, "/mnt/target", proc)
				if !errors.Is(err, tt.result) || attempts != wantAttempts {
					t.Fatalf("got %v after %d attempts, want %v after %d", err, attempts, tt.result, wantAttempts)
				}
			})
		})
	}
}

func TestUnmountRecursiveStopsRetryingOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var attempts int
	r := runner.NewFake(func(context.Context, string, ...string) ([]byte, error) {
		attempts++
		return nil, errors.New("target is busy")
	}, nil).WithSleep(func(time.Duration) { cancel() })
	if err := UnmountRecursive(ctx, r, "/mnt/target"); !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("got %v after %d attempts, want cancellation after one attempt", err, attempts)
	}
}
