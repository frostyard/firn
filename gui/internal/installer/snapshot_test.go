package installer

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/progress"
)

// TestSnapshots renders every page at desktop and 800×600 sizes, in both
// appearances, into the directory FIRN_GUI_SNAPSHOTS names. Without it the
// pages still render, which catches build-lifetime and layout panics.
// FIRN_GUI_SNAPSHOT_FILTER optionally limits the PNG files written to a glob
// (for example, 04d-security-tpm-default-dark.png for the guide).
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
func TestSnapshotsLongStepActivity(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, _ := newTestApp(t, Options{Kiosk: true})
		ready(t, a)
		completeAnswers(a)
		a.page, a.inst.phase = pageInstall, phaseRunning
		a.inst.apply(progress.Start{Steps: []progress.Step{
			{Name: "partition", Weight: 20}, {Name: "bootc-install", Weight: 55}, {Name: "flatpaks", Weight: 15},
		}})
		a.inst.apply(progress.StepStart{Index: 1, Name: "bootc-install"})
		a.inst.stepStarted = time.Now().Add(-2 * time.Minute)
		const image = "Getting the system image. Parts started: 2."
		a.inst.apply(progress.StepActivity{Index: 1, Message: image})
		dir := os.Getenv("FIRN_GUI_SNAPSHOTS")
		tt := snapshotSized(t, a, dir, "09f-image-activity-800x600", dark, 800, 600, nil)
		t.Cleanup(tt.Close)
		insideWindow(t, tt, image)
		if tt.HasText("22%") || tt.HasText("Overall progress") {
			t.Fatal("the image activity must not show a whole-install percentage")
		}

		a.inst.apply(progress.StepStart{Index: 2, Name: "flatpaks"})
		const appText = "Getting org.kde.okular (app 3 of 22)."
		a.inst.apply(progress.StepActivity{Index: 2, Message: appText, Completed: 2, Total: 22})
		a.inst.apply(progress.StepActivity{Index: 1, Message: image}) // stale
		tt = snapshotSized(t, a, dir, "09g-app-activity-800x600", dark, 800, 600, nil)
		t.Cleanup(tt.Close)
		insideWindow(t, tt, appText)
		insideWindow(t, tt, "App downloads tried: 2 of 22")
		if tt.HasText("83%") || tt.HasText(image) {
			t.Fatal("the app activity must not show a whole-install percentage or stale image activity")
		}
	}
}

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
	snap := func(a *app, name string) {
		t.Helper()
		snapshot(t, a, dir, name, dark, nil)
		snapshotSized(t, a, dir, name+"-800x600", dark, 800, 600, nil)
	}
	{
		a, _ := newTestApp(t, Options{SecureBoot: "on"})
		ready(t, a)
		snap(a, "01-welcome")
		for _, pg := range []page{pageImage, pageStorage, pageSecurity, pageMOK, pageRegion, pageAccount, pageApps} {
			a.goTo(pg)
			snap(a, pageFile(pg))
			snapshotSized(t, a, dir, pageFile(pg)+"-full", dark, 1120, 1300, nil)
		}
		// Smaller, focused pictures of the security choice: the normal
		// graphical defaults with and without a detected TPM 2.0.
		for _, tc := range []struct {
			tpm, name string
		}{
			{"on", "04d-security-tpm-default"},
			{"off", "04e-security-no-tpm"},
		} {
			security, _ := newTestApp(t, Options{TPM: tc.tpm})
			ready(t, security)
			security.goTo(pageSecurity)
			snap(security, tc.name)
		}

		localized, _ := newTestApp(t, Options{TPM: "on"})
		ready(t, localized)
		localized.c.encryption, localized.c.keyboard = "luks-passphrase", "de"
		localized.kb.active, localized.kb.chosen = "de", "de"
		localized.c.unlockKeyboard = bootcimg.UnlockKeyboard{Ref: "fixture", Layout: "de"}
		localized.goTo(pageSecurity)
		localized.changed()
		snap(localized, "04f-security-disk-passphrase-de")
		snapshotSized(t, localized, dir, "04f-security-disk-passphrase-de-full", dark, 1120, 1300, nil)

		a.c.encryption = "tpm2-luks-passphrase"
		a.c.passphrase, a.c.passphraseConfirm = "hunter22", "hunter2"
		a.goTo(pageSecurity)
		a.attempted[pageSecurity] = true
		snap(a, "04b-security-errors")

		a.c.passphraseConfirm = a.c.passphrase
		a.c.mokPassword, a.c.mokConfirm = "snosi", "snosi"
		snapshotSized(t, a, dir, "04c-security-matched", dark, 1120, 1300, nil)
		completeAnswers(a)
		a.c.flatpaksRaw = "org.mozilla.firefox"
		a.goTo(pageReview)
		snap(a, "08-review")
		a.recipeOpen = true
		snapshotSized(t, a, dir, "08b-review-full", dark, 1120, 1700, nil)
		a.recipeOpen = false

		a.openConfirm()
		a.confirmText = "/dev/nvme"
		snap(a, "08c-confirm")
		a.confirmOpen = false
		originalDisks, originalChoice := a.disks, a.diskChoice
		candidate := swapCandidate(t)
		a.setDisks([]diskInfo{candidate}, nil)
		a.setDiskChoice(candidate.Selection())
		a.diskNotice = ""
		a.goTo(pageStorage)
		snap(a, "03b-storage-release")
		a.goTo(pageReview)
		a.openConfirm()
		snap(a, "08d-confirm-release")
		a.confirmOpen = false
		a.setDisks(originalDisks, nil)
		a.setDiskChoice(originalChoice)
		a.goTo(pageReview)

		a.showHelp = true
		snap(a, "10-shortcuts")
		a.showHelp = false

		events := recordEvents(t, a)
		a.page = pageInstall
		a.inst = newInstallState()
		a.inst.phase = phaseRunning
		a.inst.recipePath = a.session + "/recipe.toml"
		for _, e := range events[:len(events)*3/5] {
			a.inst.apply(e)
		}
		snap(a, "09-installing")
		for _, e := range events[len(events)*3/5:] {
			a.inst.apply(e)
		}
		snap(a, "09b-done")
		snapshotSized(t, a, dir, "09b-done-full", dark, 1120, 1300, nil)

		// Installer media: the end screens without Close, and the help list.
		a.kiosk = true
		snap(a, "09d-kiosk-done")
		a.inst.phase, a.inst.errCode, a.inst.errMessage = phaseFailed, progress.CodeStepFailed, "bootc install failed: exit status 1"
		snap(a, "09e-kiosk-failed")
		a.inst = newInstallState() // idle again: the pages before the install
		a.page = pageImage
		snap(a, "02b-kiosk-image")
		a.page = pageWelcome
		snap(a, "01b-kiosk-welcome")
		a.networkRef, a.network = "ghcr.io/frostyard/snow:latest", networkOffline
		a.changed()
		snap(a, "01c-kiosk-offline")
		a.screenReaderBoot = true
		a.changed()
		snapshotSized(t, a, dir, "01e-kiosk-offline-speech-760x520", dark, 760, 520, nil)
		a.screenReaderBoot = false
		a.network = networkNoProblem
		a.changed()
		snap(a, "01d-kiosk-online")
		snapshotSized(t, a, dir, "01f-kiosk-online-760x520", dark, 760, 520, nil)
		a.networkRef = ""
		a.changed()
		a.showHelp = true
		snap(a, "10b-kiosk-shortcuts")
		a.showHelp = false
		a.page, a.kiosk = pageInstall, false

		a.c.encryption = "tpm2-luks"
		a.inst = newInstallState()
		a.inst.phase = phaseRunning
		for _, e := range recordEvents(t, a) {
			a.inst.apply(e)
			if a.keyPending() {
				// The demo pipeline supplies a fixed sample, never a live key.
				snap(a, "09c-recovery-key")
				a.showRecoveryQR()
				snap(a, "09c-recovery-key-qr")
				a.keySave = recoverySave{step: recoveryCheckGroups, groups: [2]int{2, 4}}
				snap(a, "09c-recovery-key-check")
				a.keySave = recoverySave{step: recoveryPickUSB, usbStatus: "Choose the USB drive to save the key on.",
					volumes: []usbVolume{{path: "/dev/sdb1", label: "BACKUP", drive: disk.Selection{Size: 16_000_000_000}}}}
				snap(a, "09c-recovery-key-usb")
				a.keySave.volumes = nil
				a.keySave.usbStatus = recoveryUSBFailure(errors.Join(errUSBVerify, errUSBKeyMayRemain))
				a.changed()
				snap(a, "09c-recovery-key-usb-failed")
				break
			}
		}
	}
}

func pageFile(p page) string {
	names := map[page]string{
		pageImage: "02-image", pageStorage: "03-storage", pageSecurity: "04-security", pageMOK: "04-mok",
		pageRegion: "05-region", pageAccount: "06-account", pageApps: "07-apps",
	}
	return names[p]
}
