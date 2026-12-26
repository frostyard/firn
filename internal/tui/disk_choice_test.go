package tui

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

func TestWizardReturnsDiskIdentityAfterExplicitReselection(t *testing.T) {
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(string) (io.Closer, error) {
		return io.NopCloser(strings.NewReader("")), nil
	}))
	original := disk.Device{Path: "/dev/vda", Type: "disk", Size: 64_000_000_000, Model: "DemoDisk", Serial: "as-shown", WWN: "original-wwn"}
	replacement := original
	replacement.Serial, replacement.WWN = "replacement", "replacement-wwn"
	current := original
	var scans int
	fake := runner.NewFake(func(_ context.Context, name string, argv ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			scans++
			return json.Marshal(map[string][]disk.Device{"blockdevices": {current}})
		case "findmnt":
			return []byte("overlay\n"), nil
		case "skopeo":
			return []byte(`{"Labels":{"containers.bootc":"1"}}`), nil
		default:
			t.Fatalf("unexpected command: %s %v", name, argv)
			return nil, nil
		}
	}, nil)
	steps := []struct {
		name string
		keys []tea.Msg
	}{
		{"welcome", one(keyEnter)},
		{"image", one(keyEnter)},
		{"advanced", one(keyEnter)},
		{"initial disk", one(keyEnter)},
		{"back to disk", one(keyShiftTab)},
		{"choose replacement", []tea.Msg{tea.KeyMsg{Type: tea.KeyUp}, keyEnter}},
		{"filesystem", []tea.Msg{keyEnter, keyEnter}},
		{"security", one(keyEnter)},
		{"system", seq(typeKeys("frost01"), []tea.Msg{keyEnter, keyEnter, keyEnter, keyEnter, keyEnter})},
		{"no user", []tea.Msg{tea.KeyMsg{Type: tea.KeyLeft}, keyEnter}},
		{"applications", one(keyEnter)},
		{"review", one(keyEnter)},
		{"confirm", seq(typeKeys(replacement.Path), one(keyEnter))},
	}
	w := &wizard{
		opts:       WizardOpts{UEFI: true, Runner: fake},
		catalog:    []CatalogEntry{bootcEntry()},
		theme:      huh.ThemeBase16(),
		secretsDir: t.TempDir(),
	}
	page := 0
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		if page >= len(steps) {
			t.Fatalf("unexpected extra page: %s", m.View())
		}
		step := steps[page]
		page++
		switch step.name {
		case "back to disk":
			if w.c.diskSelection != original.Selection() {
				t.Fatalf("wizard stored %+v; want the first displayed identity", w.c.diskSelection)
			}
			current = replacement
		case "choose replacement":
			pumpKeys(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
			if focusedValue(m) != rescanValue || !strings.Contains(m.View(), "Choose the disk again.") {
				t.Fatalf("replacement was not cleared and announced: default %q; page %s", focusedValue(m), m.View())
			}
		case "confirm":
			// An additional swap is invisible to the wizard; do not silently
			// refresh the choice while returning the confirmed result.
			current.Serial = "after-review"
		}
		pumpKeys(t, m, step.keys...)
		if step.name == "back to disk" {
			if !m.back {
				t.Fatal("did not navigate back from the filesystem page")
			}
		} else if m.form.State != huh.StateCompleted {
			t.Fatalf("page %q did not complete: %s", step.name, m.View())
		}
		return m, nil
	}
	result, err := w.run(t.Context())
	if err != nil || result == nil || page != len(steps) || scans != 2 {
		t.Fatalf("wizard did not complete its two scans and confirmation: result %+v, error %v, pages %d, scans %d", result, err, page, scans)
	}
	if result.Disk != replacement.Selection() {
		t.Fatalf("confirmed result returned %+v, want %+v", result.Disk, replacement.Selection())
	}
	loaded, err := recipe.Parse(result.Reviewed)
	if err != nil || loaded.Recipe.Target.Disk != result.Disk.Path {
		t.Fatalf("reviewed recipe does not match confirmed disk: recipe %+v, error %v", loaded, err)
	}
}

func TestDiskPageRefusesBusyPartitionWithoutMountpoints(t *testing.T) {
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(path string) (io.Closer, error) {
		if path == "/dev/vda1" {
			return nil, syscall.EBUSY
		}
		return io.NopCloser(strings.NewReader("")), nil
	}))
	r := runner.NewFake(func(_ context.Context, name string, _ ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			return []byte(`{"blockdevices":[
				{"path":"/dev/vda","type":"disk","children":[{"path":"/dev/vda1","type":"part"}]},
				{"path":"/dev/vdb","type":"disk"}]}`), nil
		case "findmnt":
			return []byte("overlay\n"), nil
		default:
			t.Fatalf("unexpected command %s", name)
			return nil, nil
		}
	}, nil)
	w := &wizard{opts: WizardOpts{Runner: r}, theme: huh.ThemeBase16()}
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		pumpKeys(t, m, tea.WindowSizeMsg{Width: 120, Height: 24}, tea.KeyMsg{Type: tea.KeyUp}, keyEnter)
		if m.form.State == huh.StateCompleted || !strings.Contains(m.View(), "/dev/vda1 is in use") {
			t.Fatalf("wizard did not refuse the busy disk: %s", m.View())
		}
		pumpKeys(t, m, tea.KeyMsg{Type: tea.KeyDown}, keyEnter)
		if m.form.State != huh.StateCompleted {
			t.Fatalf("idle disk could not be selected: %s", m.View())
		}
		return m, nil
	}
	if quit, err := w.diskPage(t.Context()); quit || err != nil || w.c.disk != "/dev/vdb" {
		t.Fatalf("diskPage quit=%v, error=%v, choice=%q; want /dev/vdb", quit, err, w.c.disk)
	}
}

func TestDiskPageCanExplicitlyChooseSwapDisk(t *testing.T) {
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(string) (io.Closer, error) { return nil, syscall.EBUSY }))
	r := runner.NewFake(func(_ context.Context, name string, _ ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			return []byte(`{"blockdevices":[{"path":"/dev/vda","type":"disk","children":[
				{"path":"/dev/vda1","type":"part","fstype":"swap","mountpoints":["[SWAP]"]}]}]}`), nil
		case "findmnt":
			return []byte("overlay\n"), nil
		default:
			t.Fatalf("unexpected command %s", name)
			return nil, nil
		}
	}, func(name string) (string, error) { return name, nil })
	w := &wizard{opts: WizardOpts{Runner: r}, theme: huh.ThemeBase16()}
	scans := 0
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		scans++
		pumpKeys(t, m, tea.WindowSizeMsg{Width: 120, Height: 24})
		if scans == 1 {
			pumpKeys(t, m, keyEnter) // first Enter rescans, it doesn't pick the busy disk
		} else {
			pumpKeys(t, m, tea.KeyMsg{Type: tea.KeyDown}, keyEnter)
		}
		return m, nil
	}
	if quit, err := w.diskPage(t.Context()); quit || err != nil || w.c.disk != "/dev/vda" || scans != 2 {
		t.Fatalf("diskPage quit=%v, error=%v, choice=%q, scans=%d", quit, err, w.c.disk, scans)
	}
	if !w.c.diskPlan.NeedsConsent() || !strings.Contains(w.c.diskPlan.Description(), "turn off swap on /dev/vda1") {
		t.Fatal("release action was not retained for typed confirmation")
	}
}
