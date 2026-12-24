package installer

import (
	"bytes"
	"os"
	"testing"

	"github.com/frostyard/firn/internal/progress"
)

// TestSnapshots renders every page, in both appearances, into the directory
// FIRN_GUI_SNAPSHOTS names, for reviewing the look. Without it the pages
// still render, which catches build-lifetime and layout panics.
func TestSnapshots(t *testing.T) {
	dir := os.Getenv("FIRN_GUI_SNAPSHOTS")
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Every page in light and dark, then again with the desktop's high
	// contrast on (files named *-hc), so a kit upgrade that changes the
	// high-contrast look is seen as well.
	defer func() { snapshotHighContrast = false }()
	for _, hc := range []bool{false, true} {
		snapshotHighContrast = hc
		for _, dark := range []bool{false, true} {
			snapshotPages(t, dir, dark)
		}
	}
}

// TestSnapshotsHighContrast checks that the desktop's high contrast reaches
// the render: the same page differs from the normal one in both appearances.
func TestSnapshotsHighContrast(t *testing.T) {
	defer func() { snapshotHighContrast = false }()
	for _, dark := range []bool{false, true} {
		render := func(hc bool) []byte {
			snapshotHighContrast = hc
			a, _ := newTestApp(t, Options{SecureBoot: "on"})
			ready(t, a)
			tt := snapshot(t, a, "", "01-welcome", dark, nil)
			return tt.Image().Pix
		}
		if bytes.Equal(render(false), render(true)) {
			t.Errorf("dark=%v: high contrast did not change the render", dark)
		}
	}
}

func snapshotPages(t *testing.T, dir string, dark bool) {
	t.Helper()
	{
		a, _ := newTestApp(t, Options{SecureBoot: "on"})
		ready(t, a)
		snapshot(t, a, dir, "01-welcome", dark, nil)
		for _, pg := range []page{pageImage, pageStorage, pageSecurity, pageRegion, pageAccount, pageApps} {
			a.goTo(pg)
			snapshot(t, a, dir, pageFile(pg), dark, nil)
			snapshotSized(t, a, dir, pageFile(pg)+"-full", dark, 1300, nil)
		}
		a.c.encryption = "tpm2-luks-passphrase"
		a.c.passphrase, a.c.passphraseConfirm = "hunter22", "hunter2"
		a.goTo(pageSecurity)
		a.attempted[pageSecurity] = true
		snapshot(t, a, dir, "04b-security-errors", dark, nil)

		a.c.passphraseConfirm = a.c.passphrase
		a.c.mokPassword, a.c.mokConfirm = "snosi", "snosi"
		completeAnswers(a)
		a.c.flatpaksRaw = "org.mozilla.firefox"
		a.goTo(pageReview)
		snapshot(t, a, dir, "08-review", dark, nil)
		a.recipeOpen = true
		snapshotSized(t, a, dir, "08b-review-full", dark, 1700, nil)
		a.recipeOpen = false

		a.openConfirm()
		a.confirmText = "/dev/nvme"
		snapshot(t, a, dir, "08c-confirm", dark, nil)
		a.confirmOpen = false

		a.showHelp = true
		snapshot(t, a, dir, "10-shortcuts", dark, nil)
		a.showHelp = false

		events := recordEvents(t, a)
		a.page = pageInstall
		a.inst = newInstallState()
		a.inst.phase = phaseRunning
		a.inst.recipePath = a.session + "/recipe.toml"
		for _, e := range events[:len(events)*3/5] {
			a.inst.apply(e)
		}
		snapshot(t, a, dir, "09-installing", dark, nil)
		for _, e := range events[len(events)*3/5:] {
			a.inst.apply(e)
		}
		snapshot(t, a, dir, "09b-done", dark, nil)
		snapshotSized(t, a, dir, "09b-done-full", dark, 1300, nil)

		// Installer media: the end screens without Close, and the help list.
		a.kiosk = true
		snapshot(t, a, dir, "09d-kiosk-done", dark, nil)
		a.inst.phase, a.inst.errCode, a.inst.errMessage = phaseFailed, progress.CodeStepFailed, "bootc install failed: exit status 1"
		snapshot(t, a, dir, "09e-kiosk-failed", dark, nil)
		a.inst = newInstallState() // idle again: the pages before the install
		a.page = pageImage
		snapshot(t, a, dir, "02b-kiosk-image", dark, nil)
		a.page = pageWelcome
		snapshot(t, a, dir, "01b-kiosk-welcome", dark, nil)
		a.showHelp = true
		snapshot(t, a, dir, "10b-kiosk-shortcuts", dark, nil)
		a.showHelp = false
		a.page, a.kiosk = pageInstall, false

		a.inst = newInstallState()
		a.inst.phase = phaseRunning
		for _, e := range events[:5] {
			a.inst.apply(e)
		}
		a.inst.recoveryKey = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
		snapshot(t, a, dir, "09c-recovery-key", dark, nil)
	}
}

func pageFile(p page) string {
	names := map[page]string{
		pageImage: "02-image", pageStorage: "03-storage", pageSecurity: "04-security",
		pageRegion: "05-region", pageAccount: "06-account", pageApps: "07-apps",
	}
	return names[p]
}
