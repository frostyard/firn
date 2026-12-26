package disk

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/frostyard/firn/internal/runner"
)

// ErrReleaseChanged means the current storage graph is not the one the
// operator saw. Nothing new is added to a confirmed release plan.
var ErrReleaseChanged = errors.New("disk contents or release plan changed; rescan, review and confirm the disk again")

// ErrReleaseBlocked marks a failure before partitioning. A partial release
// is not undone: remounting or activating old storage is not safe rollback.
var ErrReleaseBlocked = errors.New("no install data was written. Resolve the holder and try again")

type releaseAction struct {
	tool, operand, detail, identity string
}

func (a releaseAction) argv() []string {
	switch a.tool {
	case "umount":
		return []string{"--internal-only", "--no-canonicalize", "--", a.operand}
	case "swapoff":
		return []string{"--", a.operand}
	case "cryptsetup":
		return []string{"close", "--", a.operand}
	case "mdadm":
		return []string{"--stop", "--", a.operand}
	case "vgchange":
		return []string{"--activate", "n", "--select", "vg_uuid=" + a.operand}
	default:
		panic("unknown disk release action")
	}
}

type diskImpact struct {
	selection Selection
	devno     string
}

// ReleasePlan is a read-only snapshot. Its private fields prevent a frontend
// from constructing or widening the set of approved operations.
// The zero value is not an approval for an occupied disk.
type ReleasePlan struct {
	contents []string
	actions  []releaseAction
	others   []diskImpact
	members  []string
	// idle is a kernel check, not an inference from an absent mountpoint.
	idle bool
}

// NeedsConsent is true for a disk with active users or recognized storage
// membership. Such disks must not be preselected by the wizards.
func (p ReleasePlan) NeedsConsent() bool { return len(p.actions)+len(p.members) != 0 }

// Matches compares the complete snapshot shown for confirmation.
func (p ReleasePlan) Matches(other ReleasePlan) bool { return reflect.DeepEqual(p, other) }

// Description separates the target (erased) from the other disks (not
// repartitioned or formatted, but storage on them may stop working).
func (p ReleasePlan) Description() string {
	var parts []string
	if len(p.contents) > 0 {
		parts = append(parts, "On the disk to be erased: "+strings.Join(p.contents, "; ")+".")
	}
	if len(p.actions) > 0 {
		var actions []string
		for _, a := range p.actions {
			actions = append(actions, a.detail)
		}
		parts = append(parts, "Firn will "+strings.Join(actions, "; ")+".")
	}
	if len(p.members) > 0 {
		parts = append(parts, "Storage membership: "+strings.Join(p.members, "; ")+".")
	}
	if len(p.others) > 0 {
		var paths []string
		for _, d := range p.others {
			paths = append(paths, d.selection.Path)
		}
		parts = append(parts, "Other disks affected: "+strings.Join(paths, ", ")+". Their shared storage can stop working. Firn will not erase, partition or format these disks.")
	}
	return strings.Join(parts, "\n")
}

// PlanRelease reads topology, never closes anything. Pass the complete lsblk
// inventory: the same RAID/LV can appear under several whole-disk trees.
func PlanRelease(ctx context.Context, r *runner.Runner, disks []Device, target Device, root string) (ReleasePlan, error) {
	var p ReleasePlan
	if reason := protectedReason(target, root); reason != "" {
		return p, errors.New(reason)
	}
	if err := checkLoopBackings(target); err != nil {
		return p, err
	}
	g := releaseGraphFor(disks)
	if err := g.include(target.Path); err != nil {
		return p, err
	}
	for _, path := range g.order {
		d := g.nodes[path]
		if d.Fstype != "" {
			p.contents = append(p.contents, describeDevice(d))
		}
	}
	if err := g.includeGroups(ctx, r, &p); err != nil {
		return p, err
	}
	if err := g.collectActions(&p); err != nil {
		return p, err
	}
	if err := g.recordImpact(&p, disks, target, root); err != nil {
		return p, err
	}
	for _, a := range p.actions {
		if _, err := r.LookPath(a.tool); err != nil {
			return p, fmt.Errorf("cannot %s: installer tool %s is missing; close it from a system with that tool and try again", a.detail, a.tool)
		}
	}
	// A visible release plan accounts for expected EBUSY, but not inability
	// to probe. Probe the whole disk (a mounted partition may stop claimIdle
	// early), and still run the complete guard at the write boundary.
	if len(p.actions) > 0 {
		claim, err := claimDevice(target.Path)
		if errors.Is(err, syscall.EBUSY) {
			return p, nil
		}
		if err != nil {
			return p, err
		}
		return p, releaseClaim(claim, target.Path)
	}
	claim, err := claimIdle(target)
	if err != nil {
		return p, err
	}
	p.idle = true
	return p, releaseClaim(claim, target.Path)
}

func describeDevice(d Device) string {
	parts := []string{d.Path}
	if d.Fstype != "" {
		parts = append(parts, d.Fstype)
	}
	if d.Label != "" {
		parts = append(parts, fmt.Sprintf("label %q", d.Label))
	}
	if d.UUID != "" {
		parts = append(parts, fmt.Sprintf("UUID %q", d.UUID))
	}
	return strings.Join(parts, " ")
}

func devicePath(path string) bool {
	return strings.HasPrefix(path, "/dev/") && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\r\n")
}

// Release executes only the reviewed actions. Reprobe between operations
// rather than trusting path names or mountpoints removed earlier in the run.
// A successful command that did not remove its holder is not retried.
func Release(ctx context.Context, r *runner.Runner, approved ReleasePlan, refresh func() (ReleasePlan, error), announce func(string) error) error {
	current, err := refresh()
	if err != nil {
		return errors.Join(ErrReleaseBlocked, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !approved.Matches(current) {
		return ErrReleaseChanged
	}
	for len(current.actions) != 0 {
		if err := ctx.Err(); err != nil {
			return errors.Join(ErrReleaseBlocked, err)
		}
		a := current.actions[0]
		if err := announce("Releasing storage: " + a.detail); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(ErrReleaseBlocked, err)
		}
		if _, err := r.Run(ctx, a.tool, a.argv()...); err != nil {
			if a.tool == "umount" {
				err = fmt.Errorf("%w; %s", err, mountDiagnostics("/proc", a.operand))
			}
			return errors.Join(ErrReleaseBlocked, fmt.Errorf("could not %s: %w", a.detail, err))
		}
		_, _ = r.Run(ctx, "udevadm", "settle", "--timeout=5")
		next, err := refresh()
		if err != nil {
			return errors.Join(ErrReleaseBlocked, fmt.Errorf("after trying to %s: %w", a.detail, err))
		}
		if slices.Contains(next.actions, a) {
			return errors.Join(ErrReleaseBlocked, fmt.Errorf("still in use after trying to %s", a.detail))
		}
		if !subset(next.actions, current.actions) || !subset(next.others, current.others) ||
			!subset(next.contents, current.contents) || !subset(next.members, current.members) {
			return ErrReleaseChanged
		}
		current = next
	}
	if !current.idle {
		return ErrReleaseBlocked
	}
	return nil
}

func subset[T comparable](xs, ys []T) bool {
	for _, x := range xs {
		if !slices.Contains(ys, x) {
			return false
		}
	}
	return true
}
