package installer

import (
	"context"
	"path/filepath"
	"testing"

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
	err := b.Install(t.Context(), l, selected, progress.EmitterFunc(func(e progress.Event) error {
		if e, ok := e.(progress.Error); ok {
			terminal = e
		}
		return nil
	}))
	if err == nil || terminal.Code != progress.CodeDiskChoiceChanged || terminal.Step != "preflight-disk" {
		t.Fatalf("Install returned %v, issued %+v; want disk_choice_changed at preflight-disk", err, terminal)
	}
}
