package installer

import (
	"context"
	"errors"
	"github.com/egoist/mygo/ui"
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

// Use the real bridge and assembled pipeline, but simulate every host tool.
func TestRealBackendInstallStopsOnReplacedDisk(t *testing.T) {
	const path = "/dev/vda"
	selected := disk.Selection{Path: path, Size: 64_000_000_000, Model: "DemoDisk", Serial: "as-shown"}
	t.Cleanup(disk.SwapEvalSymlinks(func(path string) (string, error) { return path, nil }))
	b := realBackend{
		machine:         machineInfo{uefi: true},
		installLockPath: filepath.Join(t.TempDir(), "install.lock"),
		runner: runner.NewFake(func(_ context.Context, name string, argv ...string) ([]byte, error) {
			switch name {
			case "skopeo":
				return []byte(`{"Labels":{"containers.bootc":"1"}}`), nil
			case "findmnt":
				return []byte("overlay\n"), nil
			case "lsblk":
				return []byte(`{"blockdevices":[{"path":"/dev/vda","type":"disk","size":64000000000,"model":"DemoDisk","serial":"replacement"}]}`), nil
			case "sfdisk":
				t.Fatalf("sfdisk would have written to the replacement disk: %v", argv)
			default:
				t.Fatalf("unexpected command: %s %v", name, argv)
			}
			return nil, nil
		}, func(name string) (string, error) { return "/not-a-real-tool/" + name, nil }),
	}
	var terminal progress.Error
	l := &recipe.Loaded{}
	l.Recipe.Image.Family, l.Recipe.Image.Ref = recipe.FamilyBootc, "example.test/bootc:latest"
	l.Recipe.Target.Disk, l.Recipe.Target.Filesystem = path, "ext4"
	l.Recipe.Security.Encryption = "none"
	l.Recipe.Version, l.Recipe.System.Hostname = recipe.SchemaVersion, "frost01"
	if issues := recipe.Validate(l, b.machine.env); len(issues) != 0 {
		t.Fatalf("invalid test recipe: %v", issues)
	}
	err := b.Install(t.Context(), l, selected, nil, progress.EmitterFunc(func(e progress.Event) error {
		if e, ok := e.(progress.Error); ok {
			terminal = e
		}
		return nil
	}))
	if err == nil || terminal.Code != progress.CodeDiskChoiceChanged || terminal.Step != "preflight-disk" {
		t.Fatalf("Install returned %v, issued %+v; want disk_choice_changed at preflight-disk", err, terminal)
	}
}

func TestRealDiskScanDoesNotPreselectBusyOrUnverifiedDisk(t *testing.T) {
	for _, tc := range []struct {
		name     string
		probeErr error
		want     string
	}{
		{"busy", syscall.EBUSY, "/dev/vda1 is in use"},
		{"permission denied", syscall.EACCES, "could not check whether /dev/vda1 is in use"},
		{"unexpected probe failure", errors.New("not a block device"), "could not check whether /dev/vda1 is in use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
			t.Cleanup(disk.SwapOpenExclusive(func(path string) (io.Closer, error) {
				if path == "/dev/vda1" {
					return nil, tc.probeErr
				}
				return io.NopCloser(strings.NewReader("")), nil
			}))
			b := realBackend{runner: runner.NewFake(func(_ context.Context, name string, _ ...string) ([]byte, error) {
				switch name {
				case "findmnt":
					return []byte("overlay\n"), nil
				case "lsblk":
					return []byte(`{"blockdevices":[
						{"path":"/dev/vda","type":"disk","children":[{"path":"/dev/vda1","type":"part"}]},
						{"path":"/dev/vdb","type":"disk"}]}`), nil
				default:
					t.Fatalf("unexpected command %s", name)
					return nil, nil
				}
			}, nil)}
			disks, err := b.Disks(t.Context())
			if err != nil || len(disks) != 2 || !strings.Contains(disks[0].refused, tc.want) {
				t.Fatalf("Disks = %+v, %v; want first disk refused with %q", disks, err, tc.want)
			}
			a, _ := newTestApp(t, Options{})
			a.setDisks(disks[:1], nil)
			if a.c.disk != "" {
				t.Fatalf("preselected %s without a successful busy check", a.c.disk)
			}
			a, _ = newTestApp(t, Options{})
			a.setDisks(disks, nil)
			if a.c.disk != "/dev/vdb" {
				t.Fatalf("preselected %q, want the verified idle disk /dev/vdb", a.c.disk)
			}
		})
	}
}

func swapCandidate(t *testing.T) diskInfo {
	t.Helper()
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(string) (io.Closer, error) {
		return nil, syscall.EBUSY // visible swap accounts for this kernel claim
	}))
	r := runner.NewFake(func(_ context.Context, name string, _ ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			return []byte(`{"blockdevices":[{"path":"/dev/nvme0n1","type":"disk","model":"VM Scratch SSD","size":128849018880,"children":[
				{"path":"/dev/nvme0n1p1","type":"part","fstype":"swap","mountpoints":["[SWAP]"]}]}]}`), nil
		case "findmnt":
			return []byte("overlay\n"), nil
		default:
			t.Fatalf("scan or canceled confirmation invoked %s", name)
			return nil, nil
		}
	}, func(name string) (string, error) { return name, nil })
	b := realBackend{runner: r}
	disks, err := b.Disks(t.Context())
	if err != nil || len(disks) != 1 || disks[0].refused != "" || !disks[0].plan.NeedsConsent() {
		t.Fatalf("Disks = %+v, %v; want a selectable release candidate", disks, err)
	}
	return disks[0]
}

func TestReleaseCandidateIsNotPreselectedAndIsSpokenAtConfirmation(t *testing.T) {
	a, _, tt := reviewReady(t)
	d := swapCandidate(t)
	a.setDiskChoice(disk.Selection{})
	a.disksScanned = false
	a.setDisks([]diskInfo{d}, nil)
	if a.c.disk != "" {
		t.Fatalf("busy candidate was preselected: %s", a.c.disk)
	}
	a.setDiskChoice(d.Selection())
	a.changed()
	tt.UseScreenReader()
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if !a.confirmOpen || !strings.Contains(strings.Join(tt.Announcements(), "\n"), "turn off swap on /dev/nvme0n1p1") {
		t.Fatal("typed confirmation did not speak the release action")
	}
	tt.Key(0, ui.KeyEscape)
	if a.installing() || a.confirmOpen {
		t.Fatal("cancel did not dismiss confirmation without installing")
	}
}
