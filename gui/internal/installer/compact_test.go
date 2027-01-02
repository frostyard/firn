package installer

import (
	"fmt"
	"os"
	"strings"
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
	area := mygo.Rectangle{Width: 784, Height: 556} // desktop work area after panels
	called := false
	a.openWindow(func(o mygo.WindowOptions) *mygo.Window {
		called = true
		if o.MinWidth > 760 || o.MinHeight > 520 || o.MinWidth <= 0 || o.MinHeight <= 0 {
			t.Errorf("minimum %d×%d leaves too little room on an 800×600 desktop", o.MinWidth, o.MinHeight)
		}
		if o.Width != area.Width || o.Height != area.Height {
			t.Errorf("native constructor got %d×%d, want work area %d×%d", o.Width, o.Height, area.Width, area.Height)
		}
		return nil
	}, func() mygo.Rectangle { return area })
	if !called {
		t.Fatal("openWindow did not call the native constructor")
	}
}

func TestSmallDisplayKeyboardScroll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		page   page
		phase  installPhase
		bottom string
		action string
	}{
		{"Welcome", pageWelcome, phaseIdle, "Confirm the disk by name; the installer does the rest.", "Get started"},
		{"System", pageImage, phaseIdle, "systemd-boot (default)", "Continue"},
		{"Storage", pageStorage, phaseIdle, "Everything on this disk will be erased", "Continue"},
		{"Security", pageSecurity, phaseIdle, "TPM with a passphrase fallback", "Continue"},
		{"Region", pageRegion, phaseIdle, "Paste one or more OpenSSH public keys, one per line, to allow root to sign in over SSH.", "Continue"},
		{"Account", pageAccount, phaseIdle, "Paste one or more OpenSSH public keys, one per line.", "Continue"},
		{"Apps", pageApps, phaseIdle, "org.example.DemoApp29", "Continue"},
		{"Review", pageReview, phaseIdle, "Show the recipe", "Install…"},
		{"Installing", pageInstall, phaseRunning, "Demo step 15", "Stop installation"},
		{"Done", pageInstall, phaseDone, "Demo step 15", "Restart"},
		{"Failed", pageInstall, phaseFailed, "Demo step 15", "Back to review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(t, Options{Kiosk: true, SecureBoot: "on"})
			ready(t, a)
			completeAnswers(a)
			// Exercise the longer versions of the page bodies.
			a.notices = []string{"The installer could not load the catalog from the installation medium."}
			a.c.advanced, a.advancedSSH, a.userSSH = true, true, true
			a.c.mok, a.c.mokPassword, a.c.mokConfirm = "enroll", "snosi", "snosi"
			for i := range 30 {
				a.c.flatpaksRaw += fmt.Sprintf("org.example.DemoApp%d\n", i)
			}
			a.goTo(tc.page)
			a.inst.phase = tc.phase
			if tc.page == pageInstall {
				for i := range 16 {
					a.inst.steps = append(a.inst.steps, progress.Step{Name: fmt.Sprintf("Demo step %d", i)})
				}
				for i := range 12 {
					a.inst.log = append(a.inst.log, logLine{text: fmt.Sprintf("Demo activity %d", i)})
				}
			}

			const width, height = 800, 562 // the content height under Cage's title bar
			tt := ui.NewTester(a.view, width, height)
			t.Cleanup(tt.Close)
			tt.Frame()
			const bodyLabel = "Page content"
			viewport := insideViewport(t, tt, bodyLabel, width, height)
			footerButton := insideViewport(t, tt, tc.action, width, height)
			bottom, ok := tt.Find(tc.bottom)
			if !ok || bottom.Y+bottom.H <= viewport.Y+viewport.H {
				t.Fatalf("expected %q below the fold, got %v (viewport %v)", tc.bottom, bottom, viewport)
			}
			for i := 0; i < 80 && !tt.Focused(bodyLabel); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(bodyLabel) {
				t.Fatal("Tab did not reach the page scroll area")
			}
			tt.Key(0, ui.KeyDown)
			tt.Advance(time.Second)
			if row, ok := tt.Find(tc.bottom); !ok || row.Y >= bottom.Y {
				t.Fatalf("Down did not scroll to %q: %v -> %v", tc.bottom, bottom, row)
			}
			tt.Key(0, ui.KeyPageDown)
			tt.Key(0, ui.KeyEnd)
			tt.Advance(time.Second)
			row := insideViewport(t, tt, tc.bottom, width, height)
			if row.Y < viewport.Y || row.Y+row.H > viewport.Y+viewport.H {
				t.Errorf("End did not bring %q into view: %v (viewport %v)", tc.bottom, row, viewport)
			}
			if tc.page == pageInstall {
				const lastLog = "Demo activity 11"
				// The fixed checklist can make the viewport too short to
				// show the ends of both columns at once. Reach the log by
				// scrolling back up from the end of the steps if needed.
				var activity ui.Rect
				var found bool
				for range 30 {
					activity, found = tt.Find(lastLog)
					if found && activity.Y >= viewport.Y && activity.Y+activity.H <= viewport.Y+viewport.H {
						break
					}
					tt.Key(0, ui.KeyUp)
					tt.Advance(time.Second)
				}
				if !found || activity.Y < viewport.Y || activity.Y+activity.H > viewport.Y+viewport.H {
					t.Errorf("could not scroll to the end of the activity log: %v (viewport %v)", activity, viewport)
				}
			}
			if after := insideViewport(t, tt, tc.action, width, height); after != footerButton {
				t.Errorf("%q moved with the page content: %v -> %v", tc.action, footerButton, after)
			}
		})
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
	const w, h = float32(windowMinWidth), float32(windowMinHeight)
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

func TestLargeTextCompletionDoesNotCrowdOutRestart(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true, SecureBoot: "on", TPM: "on"})
	a.page, a.inst.phase = pageInstall, phaseDone
	a.c.mok, a.c.encryption = "enroll", "tpm2-luks-passphrase"
	a.c.keyboard, a.c.unlockKeyboard.Layout = "de", "de"
	const w, h = 760, 520
	tt := ui.NewTester(a.view, w, h)
	t.Cleanup(tt.Close)
	tt.SetPreferences(ui.Preferences{TextScale: 1.5})
	tt.Frame()
	restart := insideViewport(t, tt, "Restart", w, h)
	const bodyLabel = "Page content"
	body := insideViewport(t, tt, bodyLabel, w, h)
	first := insideViewport(t, tt, "First restart", w, h)
	if first.Y < body.Y || first.Y+first.H > body.Y+body.H || restart.Y < body.Y+body.H {
		t.Fatalf("expected the checklist inside the scroll and Restart below it; got %v, %v, %v", first, body, restart)
	}
	for i := 0; i < 40 && !tt.Focused(bodyLabel); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(bodyLabel) {
		t.Fatal("Tab did not reach the checklist's scroll area")
	}
	tt.Key(0, ui.KeyPageDown)
	tt.Advance(time.Second)
	if scrolled, ok := tt.Find("First restart"); !ok || scrolled.Y >= first.Y {
		t.Errorf("Page Down did not scroll the checklist: %v -> %v", first, scrolled)
	}
	if after := insideViewport(t, tt, "Restart", w, h); after != restart {
		t.Errorf("Restart moved with the checklist: %v -> %v", restart, after)
	}
	if err := tt.Click("Restart"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.status, "would restart") {
		t.Errorf("Restart did not reach the demo action: %q", a.status)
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
	a.inst.recoveryKey = testRecoveryKey
	a.changed()
	tt.Frame()
	tt.Advance(time.Second)
	for _, label := range []string{usbSave, showRecoveryQR, checkRecovery} {
		insideWindow(t, tt, label)
	}
	clickRecovery(t, tt, showRecoveryQR)
	insideWindow(t, tt, backToKey)
	insideWindow(t, tt, checkRecovery)
	clickRecovery(t, tt, checkRecovery)
	insideWindow(t, tt, backToKey)
	insideWindow(t, tt, continueRecovery)
	verifyFromCopy(t, a, tt, testRecoveryKey)
	if a.keyPending() {
		t.Fatal("could not check the recovery key")
	}
	insideWindow(t, tt, "Stop installation")
}

func TestStoppedInstallShowsRebootAfterStoreUnmountFailure(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, _ := newTestApp(t, Options{Kiosk: true})
		a.page, a.inst.phase = pageInstall, phaseRunning
		a.inst.recipePath = a.session + "/recipe.toml"
		a.inst.apply(progress.Start{Steps: []progress.Step{{Name: "bootc-install", Weight: 1}}})
		a.inst.apply(progress.StepStart{Index: 0, Name: "bootc-install"})
		a.cancelInstall = func() {}
		a.cancel()
		a.inst.apply(progress.Warning{Code: progress.CodeStoreUnmountFailed, Message: "umount /var/lib/containers: target is busy"})
		a.inst.apply(progress.Error{Step: "bootc-install", Code: progress.CodeStepFailed,
			Message: "context canceled\nreboot into the live installer before trying again: target is busy"})

		tt := snapshotSized(t, a, os.Getenv("FIRN_GUI_SNAPSHOTS"), "stopped-store-busy-800x600", dark, 800, 600, nil)
		t.Cleanup(tt.Close)
		insideWindow(t, tt, "The installation was stopped")
		insideWindow(t, tt, "Reboot into the live installer before trying again.")
		insideWindow(t, tt, "Restart")
		if tt.HasText("Back to review") || tt.HasText("Reproduce this install without the wizard:") {
			t.Error("stopped install with a stuck store should not offer an in-session retry")
		}
	}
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
