package steps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
)

func TestConfirmedDiskCheckedBeforeWrites(t *testing.T) {
	for _, bootloader := range []string{"systemd", "grub2"} {
		t.Run(bootloader, func(t *testing.T) {
			testConfirmedDiskCheckedBeforeWrites(t, bootloader)
		})
	}
}

func testConfirmedDiskCheckedBeforeWrites(t *testing.T, bootloader string) {
	t.Helper()
	original := disk.Device{Path: "/dev/vda", Type: "disk", Serial: "S1", WWN: "W1", Size: 500_000_000_000, Model: "DemoDisk"}
	tests := []struct {
		name       string
		noIDs      bool
		changeAt   string
		change     func(*disk.Device)
		wantWrites int
	}{
		{name: "unchanged", wantWrites: 1},
		{name: "unchanged without IDs", noIDs: true, wantWrites: 1},
		{name: "swap after confirmation before preflight", changeAt: "preflight-disk", change: func(d *disk.Device) { d.Serial = "S2" }},
		{name: "swap after preflight", changeAt: "partition", change: func(d *disk.Device) { d.Serial = "S2" }},
		{name: "only WWN differs", changeAt: "partition", change: func(d *disk.Device) { d.WWN = "W2" }},
		{name: "identifiers disappeared", changeAt: "partition", change: func(d *disk.Device) { d.Serial, d.WWN = "", "" }},
		{name: "size differs without IDs", noIDs: true, changeAt: "partition", change: func(d *disk.Device) { d.Size++ }},
		{name: "model differs without IDs", noIDs: true, changeAt: "partition", change: func(d *disk.Device) { d.Model = "Different" }},
		{name: "disk disappeared", changeAt: "partition", change: func(d *disk.Device) { d.Path = "/dev/vdb" }},
		{name: "swap before forced retry", changeAt: "retry", change: func(d *disk.Device) { d.Serial = "S2" }, wantWrites: 1},
		{name: "swap before signature wipe", changeAt: "wipe", change: func(d *disk.Device) { d.Serial = "S2" }, wantWrites: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(disk.SwapEvalSymlinks(func(path string) (string, error) { return path, nil }))
			t.Cleanup(disk.SwapStat(func(string) (os.FileInfo, error) {
				if tc.changeAt == "wipe" {
					return nil, nil // simulated partition node
				}
				return nil, os.ErrNotExist
			}))
			current := original
			if tc.noIDs {
				current.Serial, current.WWN = "", ""
			}
			confirmed := current.Selection() // what was shown when the path was confirmed
			loaded := load(t, strings.Replace(bootcBase, "%s", "none", 1))
			loaded.Recipe.Target.Bootloader = bootloader
			assembled := Assemble(loaded)
			p := &pipeline.Pipeline{Steps: []pipeline.Step{
				stepNamed(t, assembled, "preflight-disk"),
				stepNamed(t, assembled, "partition"),
			}}
			var writes int
			fake := runner.NewFake(func(_ context.Context, name string, argv ...string) ([]byte, error) {
				switch name {
				case "findmnt":
					return []byte("overlay\n"), nil
				case "lsblk":
					return json.Marshal(map[string][]disk.Device{"blockdevices": {current}})
				case "udevadm":
					return nil, nil
				case "partprobe":
					if tc.changeAt == "wipe" {
						tc.change(&current)
					}
					return nil, nil
				case "wipefs":
					t.Fatalf("unexpected signature wipe on a replacement: %v", argv)
					return nil, nil
				case "sfdisk":
					writes++
					if writes == 1 && (tc.changeAt == "retry" || tc.changeAt == "wipe") {
						if tc.changeAt == "retry" {
							tc.change(&current)
						}
						return nil, errors.New("device busy")
					}
					if writes > tc.wantWrites {
						t.Errorf("unexpected write command: %s %v", name, argv)
					}
					return nil, nil
				default:
					t.Fatalf("unexpected command: %s %v", name, argv)
					return nil, nil
				}
			}, nil)
			var terminal progress.Error
			env := &pipeline.Env{
				Recipe: &loaded.Recipe, Runner: fake, SelectedDisk: &confirmed,
				InstallLockPath: filepath.Join(t.TempDir(), "install.lock"),
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					switch e := e.(type) {
					case progress.StepStart:
						if e.Name == tc.changeAt {
							tc.change(&current)
						}
					case progress.Error:
						terminal = e
					}
					return nil
				}),
			}
			err := p.Run(t.Context(), env, false)
			if tc.changeAt == "" {
				if err != nil {
					t.Fatalf("unchanged disk refused: %v", err)
				}
			} else {
				wantStep := tc.changeAt
				if wantStep == "retry" || wantStep == "wipe" {
					wantStep = "partition"
				}
				if err == nil || terminal.Step != wantStep || terminal.Code != progress.CodeDiskChoiceChanged || !strings.Contains(terminal.Message, "Choose the disk again.") {
					t.Errorf("did not stop and ask for a new disk choice: err %v, event %+v", err, terminal)
				}
			}
			if writes != tc.wantWrites {
				t.Errorf("write commands = %d, want %d", writes, tc.wantWrites)
			}
		})
	}
}

func TestCancelledDiskCheckIsNotADiskChange(t *testing.T) {
	const unchanged = `{"blockdevices":[{"path":"/dev/vda","type":"disk","size":64000000000,"model":"DemoDisk","serial":"as-shown"}]}`
	for _, tc := range []struct {
		name       string
		cancelScan int // 0 cancels during the first sfdisk instead
		wantStep   string
	}{
		{name: "during preflight lsblk", cancelScan: 1, wantStep: "preflight-disk"},
		{name: "during write-time lsblk", cancelScan: 2, wantStep: "partition"},
		{name: "during first sfdisk", wantStep: "partition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(disk.SwapEvalSymlinks(func(path string) (string, error) { return path, nil }))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var scans, writes int
			killed := errors.New("signal: killed") // exec need not wrap context.Canceled
			fake := runner.NewFake(func(_ context.Context, name string, argv ...string) ([]byte, error) {
				switch name {
				case "findmnt":
					return []byte("overlay\n"), nil
				case "lsblk":
					scans++
					if scans == tc.cancelScan || ctx.Err() != nil {
						cancel()
						return nil, killed
					}
					return []byte(unchanged), nil
				case "sfdisk":
					writes++
					if tc.cancelScan != 0 || writes != 1 {
						t.Fatalf("unexpected write command: %s %v", name, argv)
					}
					cancel()
					return nil, killed
				case "udevadm":
					return nil, nil
				default:
					t.Fatalf("unexpected command: %s %v", name, argv)
					return nil, nil
				}
			}, nil)
			loaded := load(t, strings.Replace(bootcBase, "%s", "none", 1))
			assembled := Assemble(loaded)
			p := &pipeline.Pipeline{Steps: []pipeline.Step{
				stepNamed(t, assembled, "preflight-disk"),
				stepNamed(t, assembled, "partition"),
			}}
			var terminal progress.Error
			env := &pipeline.Env{
				Recipe: &loaded.Recipe, Runner: fake, InstallLockPath: filepath.Join(t.TempDir(), "install.lock"),
				SelectedDisk: &disk.Selection{Path: "/dev/vda", Size: 64_000_000_000, Model: "DemoDisk", Serial: "as-shown"},
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					if e, ok := e.(progress.Error); ok {
						terminal = e
					}
					return nil
				}),
			}
			err := p.Run(ctx, env, false)
			if !errors.Is(err, context.Canceled) || terminal.Step != tc.wantStep || terminal.Code != progress.CodeStepFailed || strings.Contains(terminal.Message, "Choose the disk again") {
				t.Errorf("expected cancellation without changing the disk choice: err %v, event %+v", err, terminal)
			}
		})
	}
}
