package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
)

func fakeStableDiskSequence(t *testing.T, wantPath string) {
	t.Helper()
	t.Cleanup(disk.SwapReadDiskSequence(func(path string) (uint64, error) {
		if path != wantPath {
			t.Errorf("disk sequence read from %q, want %q", path, wantPath)
			return 0, os.ErrNotExist
		}
		return 41, nil
	}))
}

func TestRetagRootWriteIdentity(t *testing.T) {
	const (
		diskPath = "/dev/vda"
		// The Discoverable Partitions Specification's x86-64 root type is
		// the on-disk contract for systemd-gpt-auto-generator, including
		// for LUKS roots (docs/design/architecture.md, "The bootc path").
		// https://uapi-group.org/specifications/specs/discoverable_partitions_specification/
		write       = "sfdisk --part-type " + diskPath + " 2 4F68BCE3-E8CD-4DB1-96E7-FBCAF984B709"
		original    = 41
		replacement = 42
	)
	cases := []struct {
		name              string
		encrypted, wizard bool
		swapDuring        string
		priorSwap         bool
		layoutMismatch    bool
		probeFailure      error
		failAtEntry       bool
		cancelDuring      string
	}{
		{name: "stable-headless"},
		{name: "stable-encrypted-wizard", encrypted: true, wizard: true},
		{name: "headless-swap-during-unmount", swapDuring: "unmount"},
		{name: "wizard-swap-during-mapper-close", encrypted: true, wizard: true, swapDuring: "close"},
		{name: "replacement-before-wizard-retag", wizard: true, priorSwap: true},
		{name: "wizard-layout-names-different-disk", wizard: true, layoutMismatch: true},
		{name: "canceled-during-unmount", cancelDuring: "unmount"},
		{name: "disk-disappears", probeFailure: os.ErrNotExist},
		{name: "identity-unreadable", probeFailure: os.ErrPermission},
		{name: "wizard-identity-unreadable-at-entry", wizard: true, failAtEntry: true, probeFailure: os.ErrPermission},
		{name: "wizard-identity-unreadable-at-boundary", wizard: true, probeFailure: os.ErrPermission},
		{name: "wizard-canceled-during-verification", wizard: true, cancelDuring: "probe", probeFailure: os.ErrPermission},
		{name: "canceled-during-mapper-close", encrypted: true, cancelDuring: "close"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			layoutDisk := diskPath
			if tc.layoutMismatch {
				layoutDisk = "/dev/vdb"
			}
			t.Cleanup(disk.SwapStat(func(string) (os.FileInfo, error) { return nil, nil }))
			t.Cleanup(disk.SwapEvalSymlinks(func(path string) (string, error) { return path, nil }))
			encryption := "none"
			if tc.encrypted {
				encryption = "tpm2-luks"
			}
			l := load(t, strings.Replace(bootcBase, "%s", encryption, 1))
			p := &pipeline.Pipeline{Steps: bootcSteps(&l.Recipe)}
			p.Steps = []pipeline.Step{stepNamed(t, p, "retag-root")}

			var order []string
			var writes []uint64
			var commands []string
			sequence := uint64(original)
			serial := "original"
			if tc.priorSwap {
				sequence, serial = replacement, "replacement"
			}
			probes := 0
			t.Cleanup(disk.SwapReadDiskSequence(func(path string) (uint64, error) {
				if path != layoutDisk {
					t.Errorf("opened %q, want layout disk %q", path, layoutDisk)
					return 0, os.ErrNotExist
				}
				order = append(order, "probe")
				probes++
				if tc.failAtEntry && probes == 1 {
					return 0, tc.probeFailure
				}
				if probes == 2 {
					if tc.cancelDuring == "probe" {
						cancel()
					}
					if tc.probeFailure != nil {
						return 0, tc.probeFailure
					}
				}
				return sequence, nil
			}))
			fake := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
				joined := strings.Join(append([]string{name}, args...), " ")
				commands = append(commands, joined)
				var op string
				switch {
				case name == "umount":
					op = "unmount"
				case joined == "cryptsetup luksClose firn-root" && len(writes) == 0:
					op = "close"
				case name == "sfdisk":
					op = "write"
					writes = append(writes, sequence)
					if joined != write {
						t.Errorf("unexpected sfdisk: %s", joined)
					}
				case strings.HasPrefix(joined, "cryptsetup luksOpen "):
					op = "reopen"
				case name == "mount":
					op = "mount"
				case name == "lsblk":
					// A same-path replacement during the stage has the
					// same user-visible hardware metadata, even in a wizard.
					return fmt.Appendf(nil, `{"blockdevices":[{"path":%q,"type":"disk","size":123,"serial":%q}]}`, diskPath, serial), nil
				}
				if op != "" {
					order = append(order, op)
					if op == tc.swapDuring {
						sequence = replacement
					}
					if op == tc.cancelDuring {
						cancel()
						return nil, errors.New("command killed")
					}
				}
				return nil, nil
			}, nil)
			var terminal progress.Error
			env := &pipeline.Env{
				Recipe: &l.Recipe, Runner: fake, TargetDir: t.TempDir(), InstallLockPath: lockPath(t),
				Layout:  disk.Layout{Disk: layoutDisk, ESP: layoutDisk + "1", Root: layoutDisk + "2"},
				RootDev: layoutDisk + "2",
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					if failure, ok := e.(progress.Error); ok {
						terminal = failure
					}
					return nil
				}),
			}
			if tc.encrypted {
				env.RootDev = "/dev/mapper/" + luksMapper
			}
			if tc.wizard {
				env.SelectedDisk = &disk.Selection{Path: diskPath, Size: 123, Serial: "original"}
			}

			err := p.Run(ctx, env, false)
			failed := tc.priorSwap || tc.layoutMismatch || tc.swapDuring != "" || tc.probeFailure != nil || tc.cancelDuring != ""
			if failed {
				if len(writes) != 0 {
					t.Errorf("sfdisk --part-type ran on disk sequence(s) %v; want no write", writes)
				}
				if slices.Contains(order, "reopen") || slices.Contains(order, "mount") {
					t.Errorf("resumed mounting after failure: %v", order)
				}
				switch {
				case tc.cancelDuring != "":
					if !errors.Is(err, context.Canceled) || terminal.Code == progress.CodeDiskChoiceChanged {
						t.Errorf("got %v, want cancellation", err)
					}
				case tc.wizard:
					if terminal.Step != "retag-root" || terminal.Code != progress.CodeDiskChoiceChanged ||
						!strings.Contains(strings.ToLower(terminal.Message), "choose the disk again") {
						t.Errorf("got %#v, want retag-root disk_choice_changed asking for a new choice", terminal)
					}
					if tc.failAtEntry && !slices.Equal(order, []string{"probe"}) {
						t.Errorf("continued after failed capture: %v", order)
					}
				default:
					if terminal.Step != "retag-root" || terminal.Code != progress.CodeStepFailed ||
						!strings.Contains(terminal.Message, "changed or could not be verified; stopped before retagging") {
						t.Errorf("got %#v, want a plain retag refusal", terminal)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantOrder := []string{"probe", "unmount", "probe", "write", "mount", "mount"}
			if tc.encrypted {
				wantOrder = []string{"probe", "unmount", "close", "probe", "write", "reopen", "mount", "mount"}
			}
			if !slices.Equal(order, wantOrder) || !slices.Equal(writes, []uint64{original}) {
				t.Errorf("operations %v, writes %v, want %v and a single write to sequence %d; commands: %v", order, writes, wantOrder, original, commands)
			}
		})
	}
}
