package steps

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/flatpak"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/platform"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
)

// preflightSteps builds the checks that run before anything
// destructive — in dry-run mode they are the only steps that execute.
// The tool check is derived from p's assembled work steps
// (docs/design/architecture.md, "Preflight").
func preflightSteps(p *pipeline.Pipeline, r *recipe.Recipe) []pipeline.Step {
	steps := []pipeline.Step{
		{
			Name: "preflight-uefi", Weight: 1, Preflight: true,
			Run: func(_ context.Context, env *pipeline.Env) error {
				if err := platform.RequireUEFI(env.UEFI); err != nil {
					return err
				}
				if !env.Machine.TPM {
					if err := env.Emit(progress.Warning{Code: progress.CodeNoTPM, Message: "no TPM device present"}); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			Name: "preflight-tools", Weight: 1, Preflight: true,
			Tools: []string{"lsblk", "findmnt"},
			Run: func(_ context.Context, env *pipeline.Env) error {
				var missing []string
				for _, t := range p.Tools() {
					if _, err := env.Runner.LookPath(t); err != nil {
						missing = append(missing, t)
					}
				}
				if len(missing) > 0 {
					return fmt.Errorf("required tools not found on PATH: %s", strings.Join(missing, ", "))
				}
				return env.Emit(progress.Info{Message: fmt.Sprintf("all %d required tools present", len(p.Tools()))})
			},
		},
	}
	if r.Image.Family == recipe.FamilyBootc {
		steps = append(steps, pipeline.Step{
			Name: "preflight-image", Weight: 1, Preflight: true,
			Run: func(ctx context.Context, env *pipeline.Env) error {
				source, err := bootcimg.CheckAndPinImage(ctx, env.Runner, env.Recipe.Image.Ref, env.Recipe.Image.CosignPubKey,
					func(msg string) {
						_ = env.Emit(progress.Warning{Code: progress.CodeImageVerifyRetried, Message: msg})
					}, env.RegistryProbe)
				if err != nil {
					// Reachability outranks the blanket verification code: an
					// unreachable registry is not a signature problem.
					var unreachable *bootcimg.RegistryUnreachableError
					if errors.As(err, &unreachable) {
						code := progress.CodeRegistryUnreachable
						if unreachable.NoNetwork {
							code = progress.CodeNetworkUnreachable
						}
						return pipeline.WithErrorCode(code, err)
					}
					if env.Recipe.Image.CosignPubKey != "" {
						return pipeline.WithErrorCode(progress.CodeImageVerifyFailed, err)
					}
					return err
				}
				if env.Recipe.Security.UnlockLayout != "" &&
					(env.Recipe.Image.CosignPubKey == "" || !source.HasUnlockLayoutV1() ||
						source.Ref != strings.TrimPrefix(env.Recipe.Image.Ref, "docker://")) {
					return errors.New("cannot confirm the startup keyboard on the pinned image; choose the image and re-enter the disk passphrase in the installer before trying again")
				}
				if user := env.Recipe.System.User; user != nil {
					if err := checkImageUsername(ctx, env.Runner, source.Ref, user.Name); err != nil {
						return err
					}
				}
				env.BootcSourceRef = source.Ref
				if env.Recipe.Image.CosignPubKey != "" {
					if err := env.Emit(progress.Info{Message: "bootc image signature verified at immutable digest"}); err != nil {
						return err
					}
				} else if source.Pinned {
					// ADR-0020: the install matches what preflight inspected, but
					// no signature backs it.
					if err := env.Emit(progress.Info{Message: fmt.Sprintf("bootc image pinned to %s (unsigned; not verified)", source.Ref)}); err != nil {
						return err
					}
				}
				if env.Recipe.System.CoreFlatpaks {
					return readCoreFlatpaks(env, source)
				}
				return nil
			},
		})
	}
	steps = append(steps, pipeline.Step{
		Name: "preflight-disk", Weight: 1, Preflight: true,
		Run: func(ctx context.Context, env *pipeline.Env) error {
			target := env.Recipe.Target.Disk
			// Resolve a /dev/disk/by-id target to its canonical device here,
			// before anything destructive: the refusal rules and every later
			// disk step must agree on the same device, and partition names
			// must be built from it, not from the link.
			dev, devices, err := targetInventory(ctx, env)
			if err != nil {
				return err
			}
			root := disk.RootDevice(ctx, env.Runner)
			if env.AllowRelease || env.ConfirmedRelease != nil {
				p, err := disk.PlanRelease(ctx, env.Runner, devices, dev, root)
				if err != nil {
					return diskReleaseError(errors.Join(disk.ErrReleaseBlocked, err))
				}
				if confirm := env.ConfirmedRelease; confirm != nil && !confirm.Matches(p) {
					return diskReleaseError(disk.ErrReleaseChanged)
				}
				env.ReleasePlan, env.ReleaseTarget = &p, dev.Selection()
				if description := p.Description(); description != "" {
					if err := env.Emit(progress.Info{Message: description}); err != nil {
						return err
					}
				}
			} else if reason := disk.RefusalReason(dev, root); reason != "" {
				if env.SelectedDisk != nil {
					return diskReleaseError(errors.Join(disk.ErrReleaseBlocked, errors.New(reason)))
				}
				return fmt.Errorf("refusing to install to %s: %s", target, reason)
			}
			env.TargetDisk = dev.Path
			msg := fmt.Sprintf("target disk %s acceptable (%d bytes)", dev.Path, dev.Size)
			if dev.Path != target {
				msg = fmt.Sprintf("target disk %s resolves to %s, acceptable (%d bytes)", target, dev.Path, dev.Size)
			}
			return env.Emit(progress.Info{Message: msg})
		},
	})
	return steps
}

// checkTargetIdentity probes the current device rather than trusting the
// cached path. Refusal rules belong to preflight; the write-time probe
// must not refuse stale signatures that partitioning itself exposes and
// is about to remove.
func checkTargetIdentity(ctx context.Context, env *pipeline.Env) (disk.Device, error) {
	dev, _, err := targetInventory(ctx, env)
	return dev, err
}

func targetInventory(ctx context.Context, env *pipeline.Env) (disk.Device, []disk.Device, error) {
	// The runner may report a killed subprocess rather than wrap the
	// cancellation error. Check the context before calling it and again
	// before classifying a probe failure as a disk identity problem.
	if err := ctx.Err(); err != nil {
		return disk.Device{}, nil, err
	}
	devices, err := disk.List(ctx, env.Runner)
	target := env.Recipe.Target.Disk
	var dev disk.Device
	if err == nil {
		dev, err = disk.Resolve(devices, target)
	}
	if err := ctx.Err(); err != nil {
		return disk.Device{}, nil, err
	}
	if choice := env.SelectedDisk; choice != nil && (err != nil || choice.Path != target || *choice != dev.Selection()) {
		return disk.Device{}, nil, pipeline.WithErrorCode(progress.CodeDiskChoiceChanged,
			errors.New(disk.ChoiceChangedMessage(target)))
	}
	if err != nil {
		return disk.Device{}, nil, err
	}
	return dev, devices, nil
}

// readCoreFlatpaks parses the selected image's core Flatpak label before any
// disk write (ADR-0018): a malformed label fails the install here, and an
// image that publishes no set is reported, not fatal.
func readCoreFlatpaks(env *pipeline.Env, source bootcimg.Source) error {
	if !source.Inspected {
		// Unknown labels are not an absent label: installing without the
		// requested set, or skipping its validation, would be silent.
		return pipeline.WithErrorCode(progress.CodeCoreLabelUnreadable,
			fmt.Errorf("core_flatpaks: could not inspect image %s to read its %s label; check registry access and retry",
				env.Recipe.Image.Ref, flatpak.CoreLabel))
	}
	value, present := source.Labels[flatpak.CoreLabel]
	apps, err := flatpak.ParseCoreLabelApps(value, present)
	if err != nil {
		return pipeline.WithErrorCode(progress.CodeCoreLabelInvalid,
			fmt.Errorf("core_flatpaks: image %s: %w", env.Recipe.Image.Ref, err))
	}
	if len(apps) == 0 {
		msg := fmt.Sprintf("core_flatpaks: image %s publishes no core Flatpak set", env.Recipe.Image.Ref)
		if err := env.Emit(progress.Warning{Code: progress.CodeNoCoreSet, Message: msg}); err != nil {
			return err
		}
		env.AddSummary(progress.CodeNoCoreSet, msg)
		return nil
	}
	env.CoreFlatpaks = apps
	return env.Emit(progress.Info{Message: fmt.Sprintf("core_flatpaks: image publishes %d core Flatpaks", len(apps))})
}
