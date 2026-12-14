package installer

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The rule for the confirmation and disk scans is simple and strict: no
// confirmation and no install while a scan runs, and any finished rescan
// closes the confirmation and clears the typed path, changed disk or not.
// The review then says why, so the user checks the disk and confirms again.

const (
	scanRunningLine = "Install waits for the disk scan to finish."
	rescannedLine   = "The disks were rescanned. Check the disk, then confirm again."
)

// reviewReady is an app with every answer given, on the review page.
func reviewReady(t *testing.T) (*app, *testQueue, *ui.Tester) {
	t.Helper()
	a, q := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.furthest = pageReview
	a.goTo(pageReview)
	a.changed()
	return a, q, ui.NewTester(a.view, 1120, 760)
}

// typeConfirmation opens the confirmation and types the chosen disk's path,
// the step before Enter erases the disk.
func typeConfirmation(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	if !a.confirmOpen {
		t.Fatal("Ctrl+Enter on the review did not ask for confirmation")
	}
	tt.Type(a.c.disk)
	tt.Frame()
	if a.confirmText != a.c.disk {
		t.Fatalf("typed %q, want %q", a.confirmText, a.c.disk)
	}
}

// waitForScan applies the running scan's result.
func waitForScan(t *testing.T, a *app, q *testQueue, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for q.drain() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if a.disksLoading {
		t.Fatal("the scan did not finish")
	}
	tt.Frame()
}

// Reviewer's first case: rescan, go to the review and confirm before the
// scan returns. Neither the confirmation nor the install may go ahead on
// the old disk list.
func TestNoConfirmationOrInstallWhileAScanRuns(t *testing.T) {
	a, q, tt := reviewReady(t)
	a.goTo(pageStorage)
	a.changed()
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyR)
	if !a.disksLoading {
		t.Fatal("Ctrl+R did not start a rescan")
	}
	a.goTo(pageReview)
	a.changed()
	tt.Frame()
	if !tt.HasText(scanRunningLine) {
		t.Errorf("the review does not say install waits for the scan: %q", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyEnter)
	if a.confirmOpen {
		t.Error("the confirmation opened while a scan was running")
	}
	// The install is refused too, even from a confirmation already open.
	a.confirmOpen, a.confirmText = true, ""
	a.changed()
	tt.Frame()
	tt.Type(a.c.disk)
	tt.Key(0, ui.KeyEnter)
	if a.page == pageInstall || a.installing() {
		t.Fatal("the install started from the old disk list while a scan was running")
	}
	waitForScan(t, a, q, tt)
}

// Reviewer's second case: a finished scan where serial and WWN are blank,
// everything the cards show matches, and only a partition's filesystem
// changed. Any rescan closes the confirmation, whatever changed.
func TestRescanClosesTheConfirmationWhateverChanged(t *testing.T) {
	a, _, tt := reviewReady(t)
	blank := append([]diskInfo(nil), a.disks...)
	for i := range blank {
		blank[i].Serial, blank[i].WWN = "", ""
	}
	a.setDisks(blank, nil)
	a.changed()
	tt.Frame()
	typeConfirmation(t, a, tt)

	refs := append([]diskInfo(nil), blank...)
	for i := range refs {
		if refs[i].Path == a.c.disk {
			kids := append(refs[i].Children[:0:0], refs[i].Children...)
			kids[len(kids)-1].Fstype = "ext4"
			refs[i].Children = kids
		}
	}
	a.setDisks(refs, nil)
	a.changed()
	tt.Frame()
	assertClosedByRescan(t, a, tt)
}

// A rescan that finds exactly the same disks closes the confirmation too.
func TestRescanOfTheSameDisksClosesTheConfirmation(t *testing.T) {
	a, _, tt := reviewReady(t)
	typeConfirmation(t, a, tt)
	a.setDisks(append([]diskInfo(nil), a.disks...), nil)
	a.changed()
	tt.Frame()
	assertClosedByRescan(t, a, tt)
}

func assertClosedByRescan(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	if a.confirmOpen || a.confirmText != "" {
		t.Errorf("a rescan kept the confirmation (open %t, typed %q)", a.confirmOpen, a.confirmText)
	}
	if !tt.HasText(rescannedLine) {
		t.Errorf("the review does not say the disks were rescanned: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if a.page == pageInstall || a.installing() {
		t.Fatal("Enter after the rescan started the install")
	}
	// Confirming again clears the line.
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if !a.confirmOpen || tt.HasText(rescannedLine) {
		t.Errorf("confirming again: open %t, line still shown %t", a.confirmOpen, tt.HasText(rescannedLine))
	}
}
