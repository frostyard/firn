package installer

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// openTypedConfirmation opens the confirmation on the review page and types
// the chosen disk's path into it, the step before Enter erases the disk.
func openTypedConfirmation(t *testing.T) (*app, *ui.Tester, diskInfo) {
	t.Helper()
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.furthest = pageReview
	a.goTo(pageReview)
	tt := ui.NewTester(a.view, 1120, 760)
	tt.Key(ui.Ctrl, ui.KeyEnter)
	shown, ok := a.chosenDisk()
	if !a.confirmOpen || !ok {
		t.Fatal("Ctrl+Enter on the review did not ask for confirmation of a chosen disk")
	}
	tt.Type(shown.Path)
	tt.Frame()
	if a.confirmText != shown.Path {
		t.Fatalf("typed %q, want %q", a.confirmText, shown.Path)
	}
	return a, tt, shown
}

// A scan can land while the confirmation is open (one started on the
// storage page takes up to 30 seconds). When it puts another disk at the
// confirmed path, the dialog must not stay up with the old disk's name while
// Enter would erase the new one: it closes and forgets the typed path.
func TestRescanThatReplacesTheConfirmedDiskClosesTheConfirmation(t *testing.T) {
	a, tt, shown := openTypedConfirmation(t)

	swapped := append([]diskInfo(nil), a.disks...)
	for i := range swapped {
		if swapped[i].Path == shown.Path {
			swapped[i].Vendor, swapped[i].Model = "Other", "Replacement Disk"
			swapped[i].Serial, swapped[i].WWN = "NEW0000001", "eui.00000000000000ff"
			swapped[i].Size = shown.Size * 2
		}
	}
	a.setDisks(swapped, nil)
	a.changed()
	tt.Frame()

	if a.c.disk != shown.Path {
		t.Fatalf("the rescan moved the choice to %q", a.c.disk)
	}
	if a.confirmOpen {
		t.Error("the confirmation stayed open after a rescan replaced the disk at " + shown.Path)
	}
	if a.confirmText != "" {
		t.Errorf("the typed path %q survived the disk's replacement", a.confirmText)
	}
	if old := diskIdentity(shown); tt.HasText(old) {
		t.Errorf("the window still shows the replaced disk (%s): %q", old, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if a.page == pageInstall || a.installing() {
		t.Fatal("Enter after the disk was replaced started the install")
	}
}

// A rescan that finds the same disk again leaves the confirmation as it is.
func TestRescanOfTheSameDiskKeepsTheConfirmation(t *testing.T) {
	a, tt, shown := openTypedConfirmation(t)
	a.setDisks(append([]diskInfo(nil), a.disks...), nil)
	a.changed()
	tt.Frame()
	if !a.confirmOpen || a.confirmText != shown.Path {
		t.Fatalf("an unchanged rescan closed the confirmation (open %t, typed %q)", a.confirmOpen, a.confirmText)
	}
}

// A rescan that drops the chosen disk closes the confirmation too.
func TestRescanThatDropsTheConfirmedDiskClosesTheConfirmation(t *testing.T) {
	a, tt, shown := openTypedConfirmation(t)
	var rest []diskInfo
	for _, d := range a.disks {
		if d.Path != shown.Path {
			rest = append(rest, d)
		}
	}
	a.setDisks(rest, nil)
	a.changed()
	tt.Frame()
	if a.confirmOpen || a.confirmText != "" {
		t.Fatalf("the confirmation outlived its disk (open %t, typed %q)", a.confirmOpen, a.confirmText)
	}
}
