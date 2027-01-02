package installer

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
)

// The rule for the confirmation and disk scans is simple and strict: no
// confirmation and no install while a scan runs, and any finished rescan
// closes the confirmation and clears the typed path, changed disk or not.
// If a confirmation had started, Review asks the user to check the disk and confirm again.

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
	for a.disksLoading && time.Now().Before(deadline) {
		q.drain()
		time.Sleep(5 * time.Millisecond)
	}
	if a.disksLoading {
		t.Fatal("the scan did not finish")
	}
	tt.Frame()
}

func TestReviewAfterRescanBeforeConfirmation(t *testing.T) {
	a, q, tt := reviewReady(t)
	tt.Key(ui.Alt, ui.Key3)
	tt.Key(ui.Ctrl, ui.KeyR)
	if !a.disksLoading {
		t.Fatal("rescan did not start on Storage")
	}
	waitForScan(t, a, q, tt)
	tt.Key(ui.Alt, ui.Key9)
	if a.page != pageReview || tt.HasText(rescannedLine) {
		t.Fatalf("first Review after rescan asked to confirm again: %q", tt.Texts())
	}
}

func TestReviewAfterRescanOfPreviouslyCheckedDisk(t *testing.T) {
	a, q, tt := reviewReady(t)
	typeConfirmation(t, a, tt)
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.Key3)
	tt.Key(ui.Ctrl, ui.KeyR)
	if !a.disksLoading {
		t.Fatal("rescan did not start on Storage")
	}
	waitForScan(t, a, q, tt)
	tt.Key(ui.Alt, ui.Key9)
	assertClosedByRescan(t, a, tt)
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
	a.setDiskChoice(blank[0].Selection()) // user chose a disk with no identifiers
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

func TestRescanClearsReplacedDiskAtSamePath(t *testing.T) {
	a, _, tt := reviewReady(t)
	typeConfirmation(t, a, tt)
	replacement := append([]diskInfo(nil), a.disks...)
	replacement[0].Serial = "replacement"
	a.setDisks(replacement, nil)
	a.changed()
	tt.Frame()
	if a.c.disk != "" || a.confirmOpen || a.confirmText != "" {
		t.Fatalf("replacement kept choice %q or confirmation (open %t, text %q)", a.c.disk, a.confirmOpen, a.confirmText)
	}
	if !tt.HasText(a.diskNotice) || !strings.Contains(a.diskNotice, "Choose the disk again.") {
		t.Fatalf("missing reselect message: %q", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyEnter)
	if a.confirmOpen || a.page != pageStorage {
		t.Fatal("review let a replacement disk at the old path be confirmed without choosing it again")
	}
	if err := tt.Click(replacement[0].accessibleName()); err != nil {
		t.Fatal(err)
	}
	if a.diskChoice != replacement[0].Selection() || a.c.disk != replacement[0].Path {
		t.Fatalf("explicit selection did not record the new disk: %+v", a.diskChoice)
	}
}

// changedDiskBackend simulates the shared pipeline rejecting the disk after
// the user typed its path. It records the exact choice passed to Install.
type changedDiskBackend struct {
	backend
	selected disk.Selection
}

func (b *changedDiskBackend) Install(_ context.Context, _ *recipe.Loaded, selected disk.Selection, _ *disk.ReleasePlan, emit progress.Emitter) error {
	b.selected = selected
	return emit.Emit(progress.Error{Step: "partition", Code: progress.CodeDiskChoiceChanged, Message: disk.ChoiceChangedMessage(selected.Path)})
}

func TestDiskChangeDuringInstallRequiresNewChoice(t *testing.T) {
	a, q, tt := reviewReady(t)
	want := a.disks[0].Selection()
	be := &changedDiskBackend{backend: a.be}
	a.be = be
	typeConfirmation(t, a, tt)
	tt.Key(0, ui.KeyEnter)
	if a.pipelineDone == nil {
		t.Fatal("typing the correct path did not start the simulated attempt")
	}
	select {
	case <-a.pipelineDone:
	case <-time.After(5 * time.Second):
		t.Fatal("simulated attempt did not finish")
	}
	if be.selected != want {
		t.Fatalf("install got disk selection %+v, want %+v", be.selected, want)
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.cancelInstall != nil && time.Now().Before(deadline) {
		q.drain()
		time.Sleep(time.Millisecond)
	}
	tt.Frame()
	if a.inst.phase != phaseFailed || !tt.HasText("Choose disk again") || tt.HasText("Reproduce this install without the wizard:") {
		t.Fatalf("disk change didn't offer safe retry: %q", tt.Texts())
	}
	a.act(a.retry)()
	if a.page != pageStorage || a.c.disk != "" || !a.disksLoading {
		t.Fatal("retry did not clear the choice, return to storage and start a fresh scan")
	}
	waitForScan(t, a, q, tt)
	if a.c.disk != "" {
		t.Fatal("fresh scan auto-selected a new target after a mismatch")
	}
}
