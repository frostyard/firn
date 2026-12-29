package luks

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

	"github.com/frostyard/firn/internal/runner"
)

// call records one intercepted command invocation, including any stdin
// fed via runner.RunInput.
type call struct {
	name  string
	args  []string
	stdin string
}

type recorder struct {
	calls []call
	err   error // returned for every call; nil means success
}

func (rec *recorder) runner() *runner.Runner {
	return runner.NewFake(
		func(ctx context.Context, name string, args ...string) ([]byte, error) {
			c := call{name: name, args: args}
			if in, ok := runner.Stdin(ctx); ok {
				c.stdin = in
			}
			rec.calls = append(rec.calls, c)
			return nil, rec.err
		},
		func(name string) (string, error) { return "/usr/bin/" + name, nil },
	)
}

func assertCall(t *testing.T, rec *recorder, i int, name string, args ...string) {
	t.Helper()
	if i >= len(rec.calls) {
		t.Fatalf("expected call %d (%s %v), but only %d calls made: %+v", i, name, args, len(rec.calls), rec.calls)
	}
	c := rec.calls[i]
	if c.name != name || !slices.Equal(c.args, args) {
		t.Errorf("call %d = %s %v, want %s %v", i, c.name, c.args, name, args)
	}
}

// noStaleMapper makes the stale-mapper probe report that no
// /dev/mapper node exists.
func noStaleMapper(t *testing.T) {
	t.Helper()
	old := stat
	stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	t.Cleanup(func() { stat = old })
}

// staleMapper makes the stale-mapper probe report that path exists.
func staleMapper(t *testing.T, path string) {
	t.Helper()
	old := stat
	stat = func(p string) (os.FileInfo, error) {
		if p == path {
			return nil, nil
		}
		return nil, os.ErrNotExist
	}
	t.Cleanup(func() { stat = old })
}

func TestMapperPath(t *testing.T) {
	if got := MapperPath("firn-root"); got != "/dev/mapper/firn-root" {
		t.Errorf("MapperPath = %q, want /dev/mapper/firn-root", got)
	}
}

func TestFormat(t *testing.T) {
	const dev = "/dev/sda3"
	const pass = "hunter2"

	rec := &recorder{}
	if err := Format(context.Background(), rec.runner(), dev, pass); err != nil {
		t.Fatalf("Format: %v", err)
	}

	if len(rec.calls) != 1 {
		t.Fatalf("expected 1 call, got %d: %+v", len(rec.calls), rec.calls)
	}
	assertCall(t, rec, 0, "cryptsetup", "luksFormat", "--batch-mode", "--type=luks2", "--key-file=-", dev)
	if rec.calls[0].stdin != pass {
		t.Errorf("stdin = %q, want passphrase %q", rec.calls[0].stdin, pass)
	}
	// Passphrase must not appear in the argv (process table is public).
	for _, arg := range rec.calls[0].args {
		if strings.Contains(arg, pass) {
			t.Errorf("passphrase leaked into argv: %q", arg)
		}
	}
}

func TestOpen(t *testing.T) {
	const dev = "/dev/sda3"
	const pass = "hunter2"
	const mapper = "firn-root"

	noStaleMapper(t)
	rec := &recorder{}
	got, err := Open(context.Background(), rec.runner(), dev, mapper, pass)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got != "/dev/mapper/firn-root" {
		t.Errorf("Open returned %q, want /dev/mapper/firn-root", got)
	}

	if len(rec.calls) != 1 {
		t.Fatalf("expected 1 call, got %d: %+v", len(rec.calls), rec.calls)
	}
	assertCall(t, rec, 0, "cryptsetup", "luksOpen", "--key-file=-", dev, mapper)
	if rec.calls[0].stdin != pass {
		t.Errorf("stdin = %q, want passphrase %q", rec.calls[0].stdin, pass)
	}
	for _, arg := range rec.calls[0].args {
		if strings.Contains(arg, pass) {
			t.Errorf("passphrase leaked into argv: %q", arg)
		}
	}
}

// TestOpenClosesStaleMapper: a previous interrupted run may have left
// the mapper open; Open must luksClose it before luksOpen so the open
// succeeds cleanly.
func TestOpenClosesStaleMapper(t *testing.T) {
	const mapper = "firn-root"

	staleMapper(t, "/dev/mapper/"+mapper)
	rec := &recorder{}
	if _, err := Open(context.Background(), rec.runner(), "/dev/sda3", mapper, "pass"); err != nil {
		t.Fatalf("Open: %v", err)
	}

	if len(rec.calls) != 3 {
		t.Fatalf("expected settle, luksClose, then luksOpen; got %d calls: %+v", len(rec.calls), rec.calls)
	}
	assertCall(t, rec, 0, "udevadm", "settle")
	assertCall(t, rec, 1, "cryptsetup", "luksClose", mapper)
	assertCall(t, rec, 2, "cryptsetup", "luksOpen", "--key-file=-", "/dev/sda3", mapper)
}

// TestOpenStaleMapperCloseFailure: when the stale-mapper luksClose
// fails, Open must surface that failure immediately and never attempt
// luksOpen against a mapper that failed to close.
func TestOpenStaleMapperCloseFailure(t *testing.T) {
	const mapper = "firn-root"
	closeErr := errors.New("cryptsetup: device or resource busy")

	staleMapper(t, "/dev/mapper/"+mapper)
	var calls []call
	r := runner.NewFake(
		func(ctx context.Context, name string, args ...string) ([]byte, error) {
			c := call{name: name, args: args}
			if in, ok := runner.Stdin(ctx); ok {
				c.stdin = in
			}
			calls = append(calls, c)
			if len(args) > 0 && args[0] == "luksClose" {
				return nil, closeErr
			}
			return nil, nil
		},
		func(name string) (string, error) { return "/usr/bin/" + name, nil },
	)

	_, err := Open(context.Background(), r, "/dev/sda3", mapper, "pass")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, closeErr) {
		t.Errorf("Open error = %v, want it to wrap %v", err, closeErr)
	}
	if len(calls) != 2 {
		t.Fatalf("expected only settle and luksClose, got %d calls: %+v", len(calls), calls)
	}
	rec := &recorder{calls: calls}
	assertCall(t, rec, 0, "udevadm", "settle")
	assertCall(t, rec, 1, "cryptsetup", "luksClose", mapper)
}

func TestClose(t *testing.T) {
	rec := &recorder{}
	if err := Close(context.Background(), rec.runner(), "firn-root"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(rec.calls) != 2 {
		t.Fatalf("expected 2 calls, got %d: %+v", len(rec.calls), rec.calls)
	}
	assertCall(t, rec, 0, "udevadm", "settle")
	assertCall(t, rec, 1, "cryptsetup", "luksClose", "firn-root")
}

type closeExitError int

func (e closeExitError) Error() string { return fmt.Sprintf("exit status %d", e) }
func (e closeExitError) ExitCode() int { return int(e) }

type closeRecorder struct {
	recorder
	closeErrors []error
	settleErr   error
	closeCalls  int
	sleeps      []time.Duration
}

func (rec *closeRecorder) runner(t *testing.T) *runner.Runner {
	t.Helper()
	return runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
		rec.calls = append(rec.calls, call{name: name, args: args})
		switch {
		case name == "udevadm" && slices.Equal(args, []string{"settle"}):
			return nil, rec.settleErr
		case name == "cryptsetup" && slices.Equal(args, []string{"luksClose", "firn-root"}):
			attempt := rec.closeCalls
			rec.closeCalls++
			if attempt < len(rec.closeErrors) {
				return nil, rec.closeErrors[attempt]
			}
			return nil, nil
		default:
			t.Fatalf("unexpected command: %s %v", name, args)
			return nil, nil
		}
	}, nil).WithSleep(func(d time.Duration) { rec.sleeps = append(rec.sleeps, d) })
}

func (rec *closeRecorder) assertAttempts(t *testing.T, want int, sleeps ...time.Duration) {
	t.Helper()
	if rec.closeCalls != want {
		t.Errorf("luksClose called %d times, want %d", rec.closeCalls, want)
	}
	if !slices.Equal(rec.sleeps, sleeps) {
		t.Errorf("sleeps = %v, want %v", rec.sleeps, sleeps)
	}
}

func TestCloseRetriesBusyThenSucceeds(t *testing.T) {
	busy := fmt.Errorf("cryptsetup: %w", closeExitError(5))
	rec := &closeRecorder{closeErrors: []error{busy, busy}}
	err := Close(t.Context(), rec.runner(t), "firn-root")
	rec.assertAttempts(t, 3, time.Second, time.Second)
	if err != nil {
		t.Errorf("Close: %v, want success", err)
	}
}

// TestCloseRealBusyExitRetries pins the busy detection to the error wrap a real
// failed process produces: runner.New wraps the *exec.ExitError in
// fmt.Errorf("%s: %w ..."), so Close must still see exit status 5 through it.
// Only sh runs for real; Close itself uses the fake runner below, so no
// cryptsetup, udevadm, sleep or disk access happens.
//
// Prerequisite: sh must be on PATH. Without it the test fails; it does not skip,
// because a skip would hide that the real process check did not run.
func TestCloseRealBusyExitRetries(t *testing.T) {
	_, err := runner.New().Run(t.Context(), "sh", "-c", "exit 5")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 5 {
		t.Fatalf("runner.New().Run(sh -c 'exit 5') error = %v, want a wrapped *exec.ExitError with exit status 5 (sh must be on PATH)", err)
	}
	// errors.As also matches a bare *exec.ExitError, so check for the wrap itself.
	if err == error(exitErr) {
		t.Fatalf("runner.New().Run(sh -c 'exit 5') returned a bare %T, want it wrapped", err)
	}

	rec := &closeRecorder{closeErrors: []error{err}}
	if err := Close(t.Context(), rec.runner(t), "firn-root"); err != nil {
		t.Errorf("Close: %v, want success after the retry", err)
	}
	rec.assertAttempts(t, 2, time.Second)
	if len(rec.calls) != 4 {
		t.Fatalf("expected settle and luksClose twice, got %d calls: %+v", len(rec.calls), rec.calls)
	}
	assertCall(t, &rec.recorder, 0, "udevadm", "settle")
	assertCall(t, &rec.recorder, 1, "cryptsetup", "luksClose", "firn-root")
	assertCall(t, &rec.recorder, 2, "udevadm", "settle")
	assertCall(t, &rec.recorder, 3, "cryptsetup", "luksClose", "firn-root")
}

func restoreDiagnosticSeams(t *testing.T) {
	t.Helper()
	oldEval, oldReadDir, oldReadFile := evalSymlinks, readDir, readFile
	t.Cleanup(func() { evalSymlinks, readDir, readFile = oldEval, oldReadDir, oldReadFile })
}

func TestCloseBusyFiveTimesNamesHolders(t *testing.T) {
	restoreDiagnosticSeams(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dm-7"), 0o700); err != nil {
		t.Fatal(err)
	}
	evalSymlinks = func(path string) (string, error) {
		if path != "/dev/mapper/firn-root" {
			t.Errorf("resolve %q, want /dev/mapper/firn-root", path)
		}
		return "/dev/dm-3", nil
	}
	readDir = func(path string) ([]os.DirEntry, error) {
		if path != "/sys/block/dm-3/holders" {
			t.Errorf("read dir %q, want /sys/block/dm-3/holders", path)
		}
		return os.ReadDir(dir)
	}
	const matching = "31 28 253:3 / /mnt rw - btrfs /dev/mapper/firn-root rw"
	const nearMatch = "32 28 253:30 / /other rw - btrfs /dev/dm-30 rw"
	const unrelated = "33 28 8:1 / /boot rw - ext4 /dev/sda1 rw"
	readFile = func(path string) ([]byte, error) {
		if path != "/proc/self/mountinfo" {
			t.Errorf("read %q, want /proc/self/mountinfo", path)
		}
		return []byte(" " + matching + " \n" + nearMatch + "\n" + unrelated + "\n"), nil
	}

	busy := closeExitError(5)
	last := fmt.Errorf("last attempt: %w", busy)
	rec := &closeRecorder{closeErrors: []error{busy, busy, busy, busy, last}}
	err := Close(t.Context(), rec.runner(t), "firn-root")
	rec.assertAttempts(t, 5, time.Second, time.Second, time.Second, time.Second)
	want := "luks: close firn-root: still in use after 5 tries (holders: dm-7; mounts: " + matching + "): " + last.Error()
	if err == nil || err.Error() != want {
		t.Errorf("Close error = %v, want %q", err, want)
	}
	var exitErr closeExitError
	if !errors.Is(err, last) || !errors.As(err, &exitErr) || exitErr.ExitCode() != 5 {
		t.Errorf("Close error = %v, want the last attempt's exit-5 error", err)
	}
}

func TestCloseBusyHoldersUnknown(t *testing.T) {
	restoreDiagnosticSeams(t)
	evalSymlinks = func(string) (string, error) { return "", os.ErrNotExist }
	readDir = func(string) ([]os.DirEntry, error) { return nil, os.ErrNotExist }
	readFile = func(string) ([]byte, error) { return nil, os.ErrNotExist }
	busy := closeExitError(5)
	rec := &closeRecorder{closeErrors: []error{busy, busy, busy, busy, busy}}
	err := Close(t.Context(), rec.runner(t), "firn-root")
	if err == nil || !strings.Contains(err.Error(), "holders: unknown; mounts: unknown") {
		t.Errorf("Close error = %v, want unknown holders and mounts", err)
	}
}

func TestCloseOtherExitFailsAtOnce(t *testing.T) {
	failure := closeExitError(1)
	rec := &closeRecorder{closeErrors: []error{failure}}
	err := Close(t.Context(), rec.runner(t), "firn-root")
	rec.assertAttempts(t, 1)
	if !errors.Is(err, failure) || err.Error() != "luks: close firn-root: exit status 1" {
		t.Errorf("Close error = %v, want wrapped exit status 1", err)
	}
	if len(rec.calls) != 2 {
		t.Fatalf("expected settle and one luksClose, got %d calls: %+v", len(rec.calls), rec.calls)
	}
	assertCall(t, &rec.recorder, 0, "udevadm", "settle")
	assertCall(t, &rec.recorder, 1, "cryptsetup", "luksClose", "firn-root")
}

func TestCloseSettlesBeforeEachTry(t *testing.T) {
	busy := closeExitError(5)
	rec := &closeRecorder{closeErrors: []error{busy, busy}}
	if err := Close(t.Context(), rec.runner(t), "firn-root"); err != nil {
		t.Errorf("Close: %v", err)
	}
	if len(rec.calls) != 6 {
		t.Fatalf("expected 6 calls, got %d: %+v", len(rec.calls), rec.calls)
	}
	for i := 0; i < 6; i += 2 {
		assertCall(t, &rec.recorder, i, "udevadm", "settle")
		assertCall(t, &rec.recorder, i+1, "cryptsetup", "luksClose", "firn-root")
	}
}

func TestCloseIgnoresSettleError(t *testing.T) {
	rec := &closeRecorder{settleErr: errors.New("udev did not settle")}
	if err := Close(t.Context(), rec.runner(t), "firn-root"); err != nil {
		t.Errorf("Close: %v, want success despite settle error", err)
	}
	rec.assertAttempts(t, 1)
}

func TestCloseStopsRetryAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rec := &closeRecorder{closeErrors: []error{closeExitError(5)}}
	r := rec.runner(t).WithSleep(func(d time.Duration) {
		rec.sleeps = append(rec.sleeps, d)
		cancel()
	})
	if err := Close(ctx, r, "firn-root"); !errors.Is(err, context.Canceled) {
		t.Errorf("Close error = %v, want it to wrap context cancellation", err)
	}
	rec.assertAttempts(t, 1, time.Second)
	if len(rec.calls) != 2 {
		t.Errorf("expected no commands after cancellation, got %v", rec.calls)
	}
}

func TestFormatErrorPropagation(t *testing.T) {
	rec := &recorder{err: errors.New("cryptsetup: device busy")}
	if err := Format(context.Background(), rec.runner(), "/dev/sda3", "pass"); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestOpenErrorPropagation(t *testing.T) {
	noStaleMapper(t)
	rec := &recorder{err: errors.New("cryptsetup: no key available")}
	if _, err := Open(context.Background(), rec.runner(), "/dev/sda3", "mapper", "pass"); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestGenerateRecoveryKey(t *testing.T) {
	k1, err := GenerateRecoveryKey()
	if err != nil {
		t.Fatalf("GenerateRecoveryKey: %v", err)
	}
	k2, err := GenerateRecoveryKey()
	if err != nil {
		t.Fatalf("GenerateRecoveryKey: %v", err)
	}

	for _, k := range []string{k1, k2} {
		if len(k) != 32 || strings.Trim(k, "cbdefghijklnrtuv") != "" {
			t.Fatal("expected exactly 32 lowercase modhex letters")
		}
		var sizes []int
		groups := RecoveryKeyGroups(k)
		for _, group := range groups {
			sizes = append(sizes, len(group))
		}
		if !slices.Equal(sizes, []int{8, 8, 8, 8}) || strings.Join(groups, "") != k {
			t.Fatal("display must split the literal key into four groups of eight")
		}
	}
	// Two calls must not return the same value.
	if k1 == k2 {
		t.Error("GenerateRecoveryKey returned the same value twice (collision or non-random)")
	}
}
