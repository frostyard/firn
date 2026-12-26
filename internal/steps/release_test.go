package steps

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
)

func TestReleaseBeforeFirstWrite(t *testing.T) {
	for _, tc := range []struct {
		name           string
		opt, dry, fail bool
		want           []string
		wantErr        bool
	}{
		{name: "strict", wantErr: true},
		{name: "preview", opt: true, dry: true},
		{name: "half release", opt: true, fail: true, wantErr: true, want: []string{"swapoff /dev/vda1", "swapoff /dev/vda2"}},
		{name: "confirmed CLI flag", opt: true, want: []string{"swapoff /dev/vda1", "swapoff /dev/vda2", "sfdisk /dev/vda"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeIdleDisk(t)
			l := load(t, strings.Replace(bootcBase, "%s", "none", 1))
			d := disk.Device{Path: "/dev/vda", Type: "disk", Children: []disk.Device{
				{Path: "/dev/vda1", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}},
				{Path: "/dev/vda2", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}},
			}}
			p := Assemble(l)
			p.Steps = []pipeline.Step{stepNamed(t, p, "preflight-disk"), stepNamed(t, p, "release-disk"), stepNamed(t, p, "partition")}
			var got []string
			var terminal progress.Error
			r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
				switch name {
				case "lsblk":
					return json.Marshal(map[string][]disk.Device{"blockdevices": {d}})
				case "findmnt":
					return []byte("overlay\n"), nil
				case "udevadm":
				case "swapoff", "sfdisk":
					path := args[len(args)-1]
					got = append(got, name+" "+path)
					if name == "swapoff" {
						if path == "/dev/vda1" {
							d.Children[0].Mountpoints = nil
						} else if tc.fail {
							return nil, errors.New("swap is pinned")
						} else {
							d.Children[1].Mountpoints = nil
						}
					}
				default:
					t.Fatalf("unexpected command %s %v", name, args)
				}
				return nil, nil
			}, func(name string) (string, error) { return name, nil })
			env := &pipeline.Env{Recipe: &l.Recipe, Runner: r, AllowRelease: tc.opt, InstallLockPath: filepath.Join(t.TempDir(), "install.lock"), Emitter: progress.EmitterFunc(func(e progress.Event) error {
				if e, ok := e.(progress.Error); ok {
					terminal = e
				}
				return nil
			})}
			err := p.Run(t.Context(), env, tc.dry)
			if (err != nil) != tc.wantErr || !slices.Equal(got, tc.want) {
				t.Fatalf("run: %v, commands %v; want error=%v, commands %v", err, got, tc.wantErr, tc.want)
			}
			if tc.fail && (terminal.Code != progress.CodeDiskReleaseBlocked || terminal.Step != "release-disk" || !strings.Contains(terminal.Message, "/dev/vda2")) {
				t.Fatalf("release failure event: %+v", terminal)
			}
		})
	}
}

func TestPreflightRejectsChangedConfirmedRelease(t *testing.T) {
	fakeIdleDisk(t)
	l := load(t, strings.Replace(bootcBase, "%s", "none", 1))
	d := disk.Device{Path: "/dev/vda", Type: "disk", Children: []disk.Device{
		{Path: "/dev/vda1", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}},
		{Path: "/dev/vda2", Type: "part", Fstype: "swap"},
	}}
	p := Assemble(l)
	p.Steps = []pipeline.Step{stepNamed(t, p, "preflight-disk"), stepNamed(t, p, "release-disk"), stepNamed(t, p, "partition")}
	r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			return json.Marshal(map[string][]disk.Device{"blockdevices": {d}})
		case "findmnt":
			return []byte("overlay\n"), nil
		default:
			t.Fatalf("ran %s %v after the confirmed storage changed", name, args)
			return nil, nil
		}
	}, func(name string) (string, error) { return name, nil })
	confirmed, err := disk.PlanRelease(t.Context(), r, []disk.Device{d}, d, "")
	if err != nil || !confirmed.NeedsConsent() {
		t.Fatalf("fixture did not produce a release plan: %v", err)
	}
	choice := d.Selection()
	d.Children[1].Mountpoints = []string{"[SWAP]"} // not in the plan shown to the user
	var terminal progress.Error
	env := &pipeline.Env{Recipe: &l.Recipe, Runner: r, SelectedDisk: &choice, ConfirmedRelease: &confirmed,
		InstallLockPath: filepath.Join(t.TempDir(), "install.lock"), Emitter: progress.EmitterFunc(func(e progress.Event) error {
			if e, ok := e.(progress.Error); ok {
				terminal = e
			}
			return nil
		})}
	if err := p.Run(t.Context(), env, false); !errors.Is(err, disk.ErrReleaseChanged) ||
		terminal.Step != "preflight-disk" || terminal.Code != progress.CodeDiskReleaseBlocked || env.ReleasePlan != nil {
		t.Fatalf("changed plan reached the pipeline: %v, event %+v, plan %v", err, terminal, env.ReleasePlan)
	}
}
