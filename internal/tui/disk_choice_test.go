package tui

import (
	"context"
	"encoding/json"
	"fmt"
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
	replacement.Children = []disk.Device{{Path: "/dev/vda1", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}}}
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
	}, func(name string) (string, error) { return name, nil })
	confirmed, err := disk.PlanRelease(t.Context(), fake, []disk.Device{replacement}, replacement, "")
	if err != nil || !confirmed.NeedsConsent() {
		t.Fatalf("fixture did not produce a release plan: %v", err)
	}
	steps := []struct {
		name string
		keys []tea.Msg
	}{
		{"welcome", []tea.Msg{keyEnter, keyEnter}},
		{"image", one(keyEnter)},
		{"advanced", one(keyEnter)},
		{"initial disk", one(keyEnter)},
		{"back to disk", one(keyShiftTab)},
		{"choose replacement", []tea.Msg{tea.KeyMsg{Type: tea.KeyUp}, keyEnter}},
		{"filesystem", []tea.Msg{keyEnter, keyEnter}},
		{"system", seq(typeKeys("frost01"), []tea.Msg{keyEnter, keyEnter, keyEnter, keyEnter})},
		{"security", one(keyEnter)},
		{"no user", []tea.Msg{tea.KeyMsg{Type: tea.KeyLeft}, keyEnter}},
		{"applications", one(keyEnter)},
		{"edit keyboard", []tea.Msg{tea.KeyMsg{Type: tea.KeyDown}, keyEnter}},
		{"welcome again", []tea.Msg{keyEnter, tea.KeyMsg{Type: tea.KeyDown}, keyEnter}},
		{"image", one(keyEnter)},
		{"advanced", one(keyEnter)},
		{"saved disk", one(keyEnter)},
		{"filesystem", []tea.Msg{keyEnter, keyEnter}},
		{"saved system", []tea.Msg{keyEnter, keyEnter, keyEnter, keyEnter}},
		{"security", one(keyEnter)},
		{"no user again", one(keyEnter)},
		{"applications", one(keyEnter)},
		{"review", one(keyEnter)},
		{"confirm", seq(typeKeys(replacement.Path), one(keyEnter))},
	}
	w := &wizard{
		opts:       WizardOpts{UEFI: true, Runner: fake},
		catalog:    []CatalogEntry{bootcEntry()},
		theme:      huh.ThemeBase16(),
		secretsDir: t.TempDir(),
		keyboard:   consoleKeyboard{apply: func(context.Context, string) error { return nil }},
		c:          wizardChoices{keyboard: "us"},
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
		case "welcome again":
			pumpKeys(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
			if !strings.Contains(m.View(), "Install an operating system") || w.c.hostname != "frost01" || w.c.diskSelection != replacement.Selection() {
				t.Fatal("Edit keyboard did not return to Welcome with the other answers")
			}
		case "confirm":
			// An additional swap is invisible to the wizard; do not silently
			// refresh the choice while returning the confirmed result.
			current.Serial = "after-review"
			current.Children = append(current.Children, disk.Device{Path: "/dev/vda2", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}})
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
	if err != nil || result == nil || page != len(steps) || scans != 3 {
		t.Fatalf("wizard did not complete its scans, keyboard edit and confirmation: result %+v, error %v, pages %d, scans %d", result, err, page, scans)
	}
	if result.Disk != replacement.Selection() {
		t.Fatalf("confirmed result returned %+v, want %+v", result.Disk, replacement.Selection())
	}
	if result.Release == nil || !confirmed.Matches(*result.Release) {
		t.Fatal("wizard did not return the exact release plan shown at confirmation")
	}
	loaded, err := recipe.Parse(result.Reviewed)
	if err != nil || loaded.Recipe.Target.Disk != result.Disk.Path || loaded.Recipe.System.Keyboard != "de" {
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

func TestLongReleaseConfirmationFitsAndScrollsAt80x24(t *testing.T) {
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(string) (io.Closer, error) {
		return io.NopCloser(strings.NewReader("")), nil
	}))
	d := disk.Device{Path: "/dev/vdb", Type: "disk"}
	old := disk.Device{Path: "/dev/vdb1", Type: "part", Fstype: "linux_raid_member", UUID: "shared-id"}
	peer := disk.Device{Path: "/dev/vdc", Type: "disk", Children: []disk.Device{{Path: "/dev/vdc1", Type: "part", Fstype: old.Fstype, UUID: old.UUID}}}
	d.Children = append(d.Children, old)
	for i := range 40 {
		d.Children = append(d.Children, disk.Device{Path: fmt.Sprintf("/dev/vdb%d", i+2), Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}})
	}
	r := runner.NewFake(nil, func(name string) (string, error) { return name, nil })
	plan, err := disk.PlanRelease(t.Context(), r, []disk.Device{d, peer}, d, "")
	if err != nil {
		t.Fatal(err)
	}
	w := &wizard{theme: huh.ThemeBase16(), secretsDir: t.TempDir(), c: wizardChoices{
		entry: bootcEntry(), disk: d.Path, diskPlan: plan, bootloader: "systemd", filesystem: "ext4", encryption: "none", hostname: "frost01",
	}}
	page := 0
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		page++
		if page == 1 {
			pumpKeys(t, m, keyEnter)
			return m, nil
		}
		pumpKeys(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
		assertVisible := func() string {
			view := m.View()
			if strings.Count(view, "\n") >= 24 {
				t.Fatalf("confirmation overflows terminal:\n%s", view)
			}
			for _, text := range []string{"Point of no return", "Type the disk path", "Other disks affected: /dev/vdc", "can stop working", d.Path} {
				if !strings.Contains(view, text) {
					t.Fatalf("confirmation doesn't show %q:\n%s", text, view)
				}
			}
			return view
		}
		before := assertVisible()
		pumpKeys(t, m, tea.KeyMsg{Type: tea.KeyPgDown})
		if after := assertVisible(); before == after {
			t.Fatal("PgDn didn't scroll the release plan")
		}
		pumpKeys(t, m, seq(typeKeys(d.Path), one(keyEnter))...)
		if m.form.State != huh.StateCompleted {
			t.Fatalf("typed consent did not complete:\n%s", m.View())
		}
		return m, nil
	}
	if _, reviewed, err := w.reviewLoop(t.Context()); err != nil || reviewed == nil {
		t.Fatalf("could not confirm plan: %v", err)
	}
}
