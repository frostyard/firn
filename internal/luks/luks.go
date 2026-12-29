// Ported from frostyard/fisherman (GPL-3.0-only), fisherman/internal/luks/luks.go.

// Package luks wraps cryptsetup for LUKS2 root-partition encryption.
package luks

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/frostyard/firn/internal/runner"
)

const (
	mapperPrefix  = "/dev/mapper/"
	closeBusyExit = 5
	closeTries    = 5
)

// stat probes /dev/mapper nodes for Open. Like evalSymlinks, readDir and
// readFile in holders.go, it is a package variable. A test that replaces one,
// or that runs code that calls one, must run serially (no t.Parallel): a
// parallel test could call another test's replacement or race with the write
// that installs or restores it. A test that replaces one restores the original
// in t.Cleanup, which runs even when the test fails, so the next test starts
// with the real function.
var stat = os.Stat

// MapperPath returns the /dev/mapper/ device path for a mapper name.
func MapperPath(name string) string {
	return mapperPrefix + name
}

// GenerateRecoveryKey encodes 128 bits from crypto/rand as 32 lowercase
// modhex letters. The enrolled key has no separators.
func GenerateRecoveryKey() (string, error) {
	const modhex = "cbdefghijklnrtuv"
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("luks: crypto/rand unavailable: %w", err)
	}
	var key [2 * len(random)]byte
	for i, b := range random {
		key[2*i] = modhex[b>>4]
		key[2*i+1] = modhex[b&0xf]
	}
	return string(key[:]), nil
}

// RecoveryKeyGroups splits the literal key into groups of eight for display
// only. Join with no separators to get the exact key for LUKS.
func RecoveryKeyGroups(key string) []string {
	const groupSize = 8
	var groups []string
	for len(key) > 0 {
		n := min(groupSize, len(key))
		groups = append(groups, key[:n])
		key = key[n:]
	}
	return groups
}

// Format creates a LUKS2 container on dev, reading the passphrase from
// stdin to avoid it appearing in the process table.
func Format(ctx context.Context, r *runner.Runner, dev, passphrase string) error {
	_, err := r.RunInput(ctx, passphrase,
		"cryptsetup", "luksFormat",
		"--batch-mode",
		"--type=luks2",
		"--key-file=-",
		dev,
	)
	if err != nil {
		return fmt.Errorf("luks: format %s: %w", dev, err)
	}
	return nil
}

// Open opens the LUKS container on dev, making it available at
// /dev/mapper/<mapper>, and returns that path. The passphrase is
// passed via stdin so it never appears in the process table.
//
// A previous interrupted run may have left the mapper open. Close it
// before opening so luksOpen succeeds cleanly (fisherman performs this
// stale-mapper close before luksFormat/luksOpen for the same reason).
// If that cleanup close fails, Open returns the failure immediately
// rather than attempting luksOpen against a still-open mapper.
func Open(ctx context.Context, r *runner.Runner, dev, mapper, passphrase string) (string, error) {
	if _, err := stat(MapperPath(mapper)); err == nil {
		if err := Close(ctx, r, mapper); err != nil {
			return "", fmt.Errorf("luks: open %s: stale mapper cleanup: %w", dev, err)
		}
	}
	_, err := r.RunInput(ctx, passphrase,
		"cryptsetup", "luksOpen",
		"--key-file=-",
		dev,
		mapper,
	)
	if err != nil {
		return "", fmt.Errorf("luks: open %s: %w", dev, err)
	}
	return MapperPath(mapper), nil
}

// Close closes the LUKS device identified by mapper. It runs a best-effort
// udevadm settle before each attempt and retries only cryptsetup exit status 5
// (device busy). After retag-root unmounts the target, a udev probe or btrfs
// worker can briefly hold the device open (issue #177, lab run
// dev-snow-bootc-lifecycle-mgz9z).
//
// Close waits 1 second between attempts and stops before the next attempt if
// ctx is canceled. After 5 busy failures, it reports device holders and matching
// mounts and wraps the last cryptsetup error.
func Close(ctx context.Context, r *runner.Runner, mapper string) error {
	var lastErr error
	for attempt := 1; attempt <= closeTries; attempt++ {
		if attempt > 1 {
			r.Sleep(time.Second)
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("luks: close %s: %w", mapper, err)
			}
		}
		_, _ = r.Run(ctx, "udevadm", "settle")
		_, err := r.Run(ctx, "cryptsetup", "luksClose", mapper)
		if err == nil {
			return nil
		}
		var exitErr interface{ ExitCode() int }
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != closeBusyExit {
			return fmt.Errorf("luks: close %s: %w", mapper, err)
		}
		lastErr = err
	}
	holders, mounts := closeDiagnostics(mapper)
	return fmt.Errorf(
		"luks: close %s: still in use after %d tries (holders: %s; mounts: %s): %w",
		mapper,
		closeTries,
		holders,
		mounts,
		lastErr,
	)
}
