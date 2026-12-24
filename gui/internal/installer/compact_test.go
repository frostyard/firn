package installer

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
)

// A renderer-only viewport does not exercise the window manager's minimum
// size. Check the options actually passed to MyGo, with 40×80 DIPs reserved
// for decorations and panels on an 800×600 desktop.
func TestSmallDisplayWindowOptions(t *testing.T) {
	var a app
	area := mygo.Rectangle{Width: 800, Height: 600}
	o := a.windowOptions(area)
	if o.MinWidth > area.Width-40 || o.MinHeight > area.Height-80 {
		t.Errorf("minimum %d×%d leaves too little room on an 800×600 desktop", o.MinWidth, o.MinHeight)
	}
	if o.Width > area.Width || o.Height > area.Height {
		t.Errorf("initial size %d×%d exceeds the 800×600 work area", o.Width, o.Height)
	}
}

func TestSmallDisplayWelcomeKeyboardScroll(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.notices = []string{"The installer could not load the catalog from the installation medium."}
	const width, height = 800, 562 // the content height under Cage's title bar
	tt := ui.NewTester(a.view, width, height)
	tt.Frame()
	const bodyLabel = "Welcome content"
	const finalCardText = "Confirm the disk by name; firn does the rest."
	footerButton := insideViewport(t, tt, "Get started", width, height)
	bottom, ok := tt.Find(finalCardText)
	if !ok || bottom.Y+bottom.H <= footerButton.Y {
		t.Fatalf("expected the last Welcome card below the fold, got %v", bottom)
	}
	for i := 0; i < 6 && !tt.Focused(bodyLabel); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(bodyLabel) {
		t.Fatal("Tab did not reach the Welcome scroll area")
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(time.Second)
	if row, ok := tt.Find(finalCardText); !ok || row.Y >= bottom.Y {
		t.Fatalf("Down did not scroll the Welcome page: %v -> %v", bottom, row)
	}
	tt.Key(0, ui.KeyPageDown)
	tt.Advance(time.Second)
	viewport := insideViewport(t, tt, bodyLabel, width, height)
	if row := insideViewport(t, tt, finalCardText, width, height); row.Y < viewport.Y || row.Y+row.H > viewport.Y+viewport.H {
		t.Errorf("Page Down did not bring the last Welcome card into view: %v (viewport %v)", row, viewport)
	}
	if after := insideViewport(t, tt, "Get started", width, height); after != footerButton {
		t.Errorf("Get started moved with the Welcome content: %v -> %v", footerButton, after)
	}
}

func TestSmallDisplayNavigation(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	ready(t, a)
	completeAnswers(a)
	a.c.advanced = true
	tt := ui.NewTester(a.view, 800, 600)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		insideWindow(t, tt, label)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("Get started")
	if a.page != pageImage {
		t.Fatalf("Get started went to page %d, want System", a.page)
	}
	before := insideWindow(t, tt, "Continue")
	bootloader, ok := tt.Find("systemd-boot (default)")
	if !ok || bootloader.Y <= before.Y {
		t.Fatalf("expected the bootloader choice below the fold before scrolling, got %v", bootloader)
	}
	tt.Scroll(ui.Point{X: 550, Y: 300}, 0, 2400)
	if after := insideWindow(t, tt, "systemd-boot (default)"); after.Y+after.H > before.Y {
		t.Errorf("bootloader choice is still below the page body: %v", after)
	}
	if after := insideWindow(t, tt, "Continue"); after != before {
		t.Errorf("Continue moved when the page scrolled: %v -> %v", before, after)
	}
	for p := pageImage; p < pageReview; p++ {
		click("Continue")
		if a.page != p+1 {
			t.Fatalf("Continue from %s went to page %d", pageMeta[p].nav, a.page)
		}
	}
	click("Install…")
	if !a.confirmOpen {
		t.Fatal("Install… did not open disk confirmation")
	}
	insideWindow(t, tt, "Erase and install")
	click("Cancel")
}

func TestSmallDisplayHelp(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	tt := ui.NewTester(a.view, 800, 600)
	tt.Frame()
	insideWindow(t, tt, "Keyboard shortcuts (F1)")
	if err := tt.Click("Keyboard shortcuts (F1)"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	closeBefore := insideWindow(t, tt, "Close")
	list := insideWindow(t, tt, "Shortcut list")
	const last = "Power off (when the install has ended)"
	if row, ok := tt.Find(last); !ok || row.Y+row.H <= list.Y+list.H {
		t.Fatalf("expected the final shortcut below the scroll viewport, got %v", row)
	}
	tt.Key(0, ui.KeyTab) // from Close to the scrollable shortcut list
	tt.Key(0, ui.KeyEnd)
	tt.Advance(time.Second)
	if row := insideWindow(t, tt, last); row.Y < list.Y || row.Y+row.H > list.Y+list.H {
		t.Errorf("End did not bring the final shortcut into view: %v (viewport %v)", row, list)
	}
	if after := insideWindow(t, tt, "Close"); after != closeBefore {
		t.Errorf("Close moved when help scrolled: %v -> %v", closeBefore, after)
	}
	tt.Key(0, ui.KeyEscape)
	if a.showHelp {
		t.Fatal("Escape did not close the shortcuts")
	}
}

func TestKioskFooterWrapAtWindowMinimum(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.page = pageInstall
	a.inst.phase = phaseFailed
	a.inst.errCode = progress.CodeDiskChoiceChanged
	o := a.windowOptions(mygo.Rectangle{})
	w, h := float32(o.MinWidth), float32(o.MinHeight)
	tt := ui.NewTester(a.view, w, h)
	tt.Frame()
	first := insideViewport(t, tt, "Use the console installer", w, h)
	insideViewport(t, tt, "Choose disk again", w, h)
	insideViewport(t, tt, "Power off", w, h)
	last := insideViewport(t, tt, "Restart", w, h)
	if last.Y < first.Y+first.H {
		t.Errorf("Restart did not wrap to a new row: first %v, last %v", first, last)
	}
}

func TestSmallDisplayInstallActions(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.page = pageInstall
	a.inst.phase = phaseFailed
	a.inst.errCode = progress.CodeDiskChoiceChanged
	tt := ui.NewTester(a.view, 800, 600)
	tt.Frame()
	for _, label := range []string{"Use the console installer", "Choose disk again", "Power off", "Restart"} {
		insideWindow(t, tt, label)
	}

	a.inst.phase = phaseRunning
	a.inst.recoveryKey = "demo-recovery-key"
	a.changed()
	tt.Frame()
	tt.Advance(time.Second)
	insideWindow(t, tt, "Continue")
	ack := "I have written down or photographed this key"
	insideWindow(t, tt, ack)
	if err := tt.Click(ack); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatal(err)
	}
	if a.keyPending() {
		t.Fatal("could not acknowledge the recovery key")
	}
	insideWindow(t, tt, "Stop installation")
}

func insideWindow(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	return insideViewport(t, tt, label, 800, 600)
}

func insideViewport(t *testing.T, tt *ui.Tester, label string, w, h float32) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > w || r.Y+r.H > h {
		t.Fatalf("%q not fully in the %g×%g window: %v (found %v)", label, w, h, r, ok)
	}
	return r
}
