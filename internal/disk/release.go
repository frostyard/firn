package disk

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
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

func (a releaseAction) key() actionIdentity { return actionIdentity{a.tool, a.operand, a.identity} }

func (a releaseAction) argv() []string {
	switch a.tool {
	case "umount":
		return []string{"--internal-only", "--no-canonicalize", "--", a.operand}
	case "swapoff":
		return []string{"--", a.operand}
	case "cryptsetup":
		return []string{"close", "--", a.operand}
	case "mdadm":
		// mdadm manage mode consumes bare -- without recognizing the
		// device after it. The operand is a verified absolute /dev path.
		return []string{"--stop", a.operand}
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
	facts    releaseIdentities
	// idle is a kernel check, not an inference from an absent mountpoint.
	idle bool
}

// NeedsConsent is true for a disk with active users or recognized storage
// membership. Such disks must not be preselected by the wizards.
func (p ReleasePlan) NeedsConsent() bool { return len(p.actions)+len(p.members) != 0 }

// Matches compares the complete snapshot shown for confirmation.
func (p ReleasePlan) Matches(other ReleasePlan) bool { return reflect.DeepEqual(p, other) }

// Details describes the contents and the ordered release actions. It excludes
// the peer warning, so interactive confirmations can keep the warning in view
// while the operator scrolls through these details.
func (p ReleasePlan) Details() string {
	var parts []string
	if len(p.contents) > 0 {
		parts = append(parts, "On the disk to be erased: "+strings.Join(p.contents, "; ")+".")
	}
	if len(p.actions) > 0 {
		var actions []string
		for _, a := range p.actions {
			actions = append(actions, a.detail)
		}
		parts = append(parts, "The installer will "+strings.Join(actions, "; ")+".")
	}
	if len(p.members) > 0 {
		parts = append(parts, "Storage membership: "+strings.Join(p.members, "; ")+".")
	}
	return strings.Join(parts, "\n")
}

// OtherDisksWarning names the peer disks separately from the erase target.
func (p ReleasePlan) OtherDisksWarning() string {
	if len(p.others) == 0 {
		return ""
	}
	var paths []string
	for _, d := range p.others {
		paths = append(paths, d.selection.Path)
	}
	return "Other disks affected: " + strings.Join(paths, ", ") + ". Their shared storage can stop working. The installer will not erase, partition or format these disks."
}

// Description is the full release plan for CLI output and speech.
func (p ReleasePlan) Description() string {
	details, warning := p.Details(), p.OtherDisksWarning()
	if details != "" && warning != "" {
		return details + "\n" + warning
	}
	return details + warning
}

// PlanRelease reads topology, never closes anything. Pass the complete lsblk
// inventory: the same RAID/LV can appear under several whole-disk trees.
func PlanRelease(ctx context.Context, r *runner.Runner, disks []Device, target Device, root string) (ReleasePlan, error) {
	return planRelease(ctx, r, disks, target, root, lvmWatch{})
}

func planRelease(ctx context.Context, r *runner.Runner, disks []Device, target Device, root string, watch lvmWatch) (ReleasePlan, error) {
	p := ReleasePlan{facts: make(releaseIdentities)}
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
	if err := g.includeGroups(ctx, r, &p, watch); err != nil {
		return p, err
	}
	g.recordStack(&p)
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
func Release(ctx context.Context, r *runner.Runner, approved ReleasePlan, inventory func() ([]Device, Device, string, error), announce func(string) error) error {
	return release(ctx, r, approved, func(watch lvmWatch) (ReleasePlan, error) {
		disks, target, root, err := inventory()
		if err != nil {
			return ReleasePlan{}, err
		}
		return planRelease(ctx, r, disks, target, root, watch)
	}, announce)
}

func release(ctx context.Context, r *runner.Runner, approved ReleasePlan, refresh func(lvmWatch) (ReleasePlan, error), announce func(string) error) error {
	current, err := refresh(lvmWatch{})
	if err != nil {
		return errors.Join(ErrReleaseBlocked, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !approved.Matches(current) {
		return ErrReleaseChanged
	}
	watch, previous := approved.watchLVM(), current.identities()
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
		next, err := refresh(watch)
		if err != nil {
			return errors.Join(ErrReleaseBlocked, fmt.Errorf("after trying to %s: %w", a.detail, err))
		}
		observed := next.identities()
		if _, persists := observed[a.key()]; persists {
			return errors.Join(ErrReleaseBlocked, fmt.Errorf("still in use after trying to %s", a.detail))
		}
		if !observed.subsetOf(previous) {
			return ErrReleaseChanged
		}
		current, previous = next, observed
	}
	if !current.idle {
		return ErrReleaseBlocked
	}
	return nil
}
