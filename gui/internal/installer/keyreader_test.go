package installer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
)

// What a screen reader gets from the recovery key dialog: the accessibility
// tree, the focus, and the announcements. What Orca makes of them, only Orca
// can show.

func keyDialog(t *testing.T) (*app, *ui.Tester) {
	t.Helper()
	a, _, tt := reviewReady(t)
	t.Cleanup(tt.Close)
	tt.UseScreenReader()
	a.page, a.inst.phase = pageInstall, phaseRunning
	a.inst.apply(progress.Start{Steps: []progress.Step{{Name: "encrypt", Weight: 1}, {Name: "bootc-install", Weight: 9}}})
	a.inst.apply(progress.StepStart{Index: 0, Name: "encrypt"})
	a.changed()
	tt.Frame()
	tt.Announcements()
	a.inst.apply(progress.RecoveryKey{Key: testRecoveryKey})
	a.changed()
	tt.Frame()
	return a, tt
}

// tellsKey reports whether text holds a run of 3 characters of the key,
// written together or one by one.
func tellsKey(text string) bool {
	flat := strings.NewReplacer(",", "", " ", "").Replace(text)
	for i := range len(testRecoveryKey) - 2 {
		if strings.Contains(flat, testRecoveryKey[i:i+3]) {
			return true
		}
	}
	return false
}

func spelled(i int) string {
	return fmt.Sprintf("Group %d of 4: %s", i+1, strings.Join(strings.Split(testRecoveryKey[i*8:i*8+8], ""), ", "))
}

func TestRecoveryKeyIsNotReadByItself(t *testing.T) {
	_, tt := keyDialog(t)
	focus := focusedName(tt)
	if !strings.HasPrefix(focus, "Recovery key, 4 groups. ") {
		t.Fatalf("focus on %q, want the panel of the key", focus)
	}
	if tellsKey(focus) {
		t.Errorf("the focus reads the key: %q", focus)
	}
	wantAnnouncements(t, tt, "Install paused. Save your recovery key. If automatic unlock fails, enter this key at the disk unlock prompt. Keep your copy somewhere you can reach without this computer.")
	if got := tt.Alerts(); len(got) != 0 {
		t.Errorf("alerts interrupt the recovery dialog: %q", got)
	}
	written, how := false, false
	for _, n := range tt.AccessAll() {
		// Orca reads the name and description of a dialog, and its texts of 3
		// words or more, as it opens.
		switch n.Role {
		case ui.RoleText:
			if len(strings.Fields(n.Name)) >= 3 && tellsKey(n.Name) {
				t.Errorf("a text reads the key as the dialog opens: %q", n.Name)
			}
			written = written || strings.Contains(n.Name, "write it down")
			how = how || strings.Contains(n.Name, "Press Tab to hear the next group")
		case ui.RoleGroup:
		default:
			if tellsKey(n.Name) || tellsKey(n.Description) {
				t.Errorf("a %v reads the key: %q, %q", n.Role, n.Name, n.Description)
			}
		}
	}
	if !written || !how {
		t.Errorf("no text says that the key must be written down (%v) and how to hear it (%v)", written, how)
	}
}

func TestRecoveryKeyCanBeWrittenDownFromSpeech(t *testing.T) {
	_, tt := keyDialog(t)
	want := func(name string) {
		t.Helper()
		if got := focusedName(tt); got != name {
			t.Fatalf("focus reads %q, want %q", got, name)
		}
	}
	for range 2 { // Tab goes round, as often as the user wants.
		for i := range 4 {
			tt.Key(0, ui.KeyTab)
			want(spelled(i))
		}
		for _, name := range []string{usbSave, showRecoveryQR, checkRecovery, keyPanelName(4)} {
			tt.Key(0, ui.KeyTab)
			want(name)
		}
	}
	for _, name := range []string{checkRecovery, showRecoveryQR, usbSave, spelled(3)} {
		tt.Key(ui.Shift, ui.KeyTab)
		want(name)
	}
	tt.Key(0, ui.KeyUp)
	want(spelled(2))
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown) // the last one
	want(spelled(3))
	for range 3 {
		tt.Key(0, ui.KeyUp)
	}
	want(spelled(0))

	// One press, one character, also from one group into the next.
	for _, name := range []string{"c, charlie", "b, bravo", "d, delta", "e, echo", "f, foxtrot", "g, golf", "h, hotel", "i, india", "j, juliett", "k, kilo", "l, lima", "n, november"} {
		tt.Key(0, ui.KeyRight)
		want(name)
	}
	for _, name := range []string{"l, lima", "k, kilo", "j, juliett", "i, india", "h, hotel"} {
		tt.Key(0, ui.KeyLeft)
		want(name)
	}
	tt.Key(0, ui.KeyTab)
	want(spelled(1))
	tt.Key(0, ui.KeyRight)
	want("j, juliett")
	tt.Key(ui.Shift, ui.KeyTab)
	want(spelled(1))
	tt.Key(0, ui.KeyLeft)
	want("i, india")
}

// Orca says a named group again as the focus enters it, so the key's groups
// and characters may not be inside one.
func TestRecoveryKeyPartsAreNotInsideANamedGroup(t *testing.T) {
	_, tt := keyDialog(t)
	nodes := tt.Access().Nodes
	parts := 0
	for _, n := range nodes {
		_, group := strings.CutPrefix(n.Label, "Group ")
		if !group && (n.Role != ui.RoleText || len(strings.Split(n.Label, ",")[0]) != 1) {
			continue
		}
		parts++
		for p := n.Parent; p >= 0; p = nodes[p].Parent {
			if nodes[p].Role == ui.RoleGroup && nodes[p].Label != "" {
				t.Errorf("%q is inside %q", n.Label, nodes[p].Label)
			}
		}
	}
	if parts != 4+32 {
		t.Errorf("found %d groups and characters, want 36", parts)
	}
}

// The focus comes back to where it was when the window is active again, or
// another dialog closes. It must not read the key then.
func TestRecoveryKeyIsNotReadAsTheFocusComesBack(t *testing.T) {
	a, tt := keyDialog(t)
	tt.Key(0, ui.KeyTab)
	for _, on := range []bool{false, true} {
		tt.SetWindowActive(on)
		tt.SetFocused(on)
		tt.Frame()
	}
	if got := focusedName(tt); got != keyPanelName(4) {
		t.Errorf("back in the window, the focus reads %q", got)
	}
	for range 4 {
		tt.Key(0, ui.KeyTab)
	}
	tt.Key(0, ui.KeyTab)
	box := focusedName(tt)
	for _, on := range []bool{false, true} {
		tt.SetWindowActive(on)
		tt.SetFocused(on)
		tt.Frame()
	}
	if got := focusedName(tt); got != box || tellsKey(got) {
		t.Errorf("left from %q, back on %q", box, got)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyLeft)
	a.inst.phase = phaseDone
	a.act(a.onSignal)()
	tt.Frame()
	if !a.closeDenied {
		t.Fatal("the signal was not refused")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.closeDenied {
		t.Fatal("the dialog is still open")
	}
	if got := focusedName(tt); got != keyPanelName(4) {
		t.Errorf("after the other dialog, the focus reads %q", got)
	}
}

// Nothing else is said while the key is read out. How the install ended, which
// asks for a restart, waits for it.
func TestInstallIsQuietWhileTheRecoveryKeyWaits(t *testing.T) {
	a, tt := keyDialog(t)
	tt.Announcements()
	a.inst.apply(progress.StepStart{Index: 1, Name: "bootc-install"})
	a.inst.apply(progress.StepProgress{Index: 1, Fraction: 0.6})
	a.changed()
	wantAnnouncements(t, tt)
	a.inst.recoveryKey = ""
	a.changed()
	wantAnnouncements(t, tt, "Installing the system image", "50 percent")

	a.inst.recoveryKey = testRecoveryKey
	a.changed()
	tt.Frame()
	tt.Announcements() // discard the new pause announcement
	a.inst.phase = phaseDone
	a.changed()
	wantAnnouncements(t, tt)
	a.inst.recoveryKey = ""
	a.changed()
	tt.Frame()
	if got := tt.Announcements(); len(got) != 1 || !strings.Contains(got[0], "is installed.") {
		t.Errorf("announcements = %q, want how the install ended", got)
	}
}

func TestRecoveryKeyDialogFits(t *testing.T) {
	_, tt := keyDialog(t)
	panel, ok := tt.AccessByRole(ui.RoleAlertDialog, "Recovery key")
	button, found := tt.AccessByRole(ui.RoleButton, checkRecovery)
	if !ok || !found {
		t.Fatal("no recovery key dialog")
	}
	if button.Bounds.X+button.Bounds.W > panel.Bounds.X+panel.Bounds.W {
		t.Errorf("%s at %v leaves the dialog at %v", checkRecovery, button.Bounds, panel.Bounds)
	}
}

// The finish screen's instructions for the first start are spoken too.
func TestAnnounceFirstStartInstructions(t *testing.T) {
	mokNotes := []string{
		"If a blue MOK management screen appears at startup, press a key only if it counts down. If it offers Enroll MOK, choose it, then Continue and Yes, enter your one-time password, then reboot. If the password is refused, try the one from an earlier install.",
		"Answer the menu right away. If it is left alone, the machine may restart (a test machine did after about 5 minutes). The enrollment request is then lost, and startup stops at a Security Violation.",
		"The way back is the key file on the EFI partition: choose OK, and press a key if it counts down. Choose Enroll key from disk, EFI-SYSTEM, snosi-secure-boot-key.cer, then View key 0. Check the fingerprint as the Secure Boot guide at frostyard.github.io/firn says. Only if it matches, press a key to go back, then choose Continue, Yes and Reboot.",
	}
	mok := strings.Join(mokNotes, " ")
	for _, tc := range []struct {
		encryption, mok string
		secureBoot      bool
		want            string
	}{
		{"none", "enroll", true, " " + mok},
		{"tpm2-luks", "enroll", true, " The TPM unlocks the disk automatically at startup. " + mok},
		{"luks-passphrase", "skip", true, " At startup you will be asked for your disk passphrase."},
		{"none", "enroll", false, ""},
	} {
		a, _, tt := reviewReady(t)
		tt.UseScreenReader()
		a.c.encryption, a.c.mok, a.machine.env.SecureBoot = tc.encryption, tc.mok, tc.secureBoot
		a.page, a.inst.phase = pageInstall, phaseRunning
		a.changed()
		tt.Frame()
		tt.Announcements()
		a.inst.phase = phaseDone
		a.changed()
		wantAnnouncements(t, tt, displayName(a.c.entry.Name)+" is installed. Remove the installation media, then restart into your new system."+tc.want)
		for _, note := range a.startupNotes() {
			if !tt.HasText(note) {
				t.Errorf("%+v: not shown: %q in %q", tc, note, tt.Texts())
			}
		}
		tt.Close()
	}
}

// The console installer has no speech: in the speech boot entry the user hears
// so before choosing it, wherever they are.
func TestConsoleInstallerWarnsThatSpeechStops(t *testing.T) {
	const speech = "Speech will stop. The console installer has no speech."
	for _, tc := range []struct {
		where string
		set   func(*app)
		want  string
	}{
		{"welcome", func(*app) {}, speech},
		{"mid-wizard", func(a *app) { a.goTo(pageStorage) }, speech + " Nothing has been written to disk. Your answers will be lost."},
		{"failed", func(a *app) { a.furthest = pageReview; setOutcome(a, "failed") }, speech},
	} {
		a := kioskApp(t)
		a.screenReaderBoot = true
		tc.set(a)
		tt := ui.NewTester(a.view, 1120, 760)
		tt.UseScreenReader()
		tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
		if a.leaving || !a.askConsole {
			t.Fatalf("%s: left without asking", tc.where)
		}
		d, ok := tt.AccessByRole(ui.RoleAlertDialog, "Use the console installer?")
		if !ok || d.Description != tc.want {
			t.Errorf("%s: the dialog reads %q, want %q", tc.where, d.Description, tc.want)
		}
		if err := tt.Click("Use the console installer"); err != nil {
			t.Fatal(err)
		}
		if !a.leaving {
			t.Errorf("%s: did not leave", tc.where)
		}
		tt.Close()
	}
}

// Back in the wizard after a failed install, nothing may say that the disk is
// untouched once a step after the checks started.
func TestDiskClaimAfterAFailedInstall(t *testing.T) {
	const untouched, touched = "Nothing has been written to disk.", "An earlier install attempt may already have changed a disk."
	for _, tc := range []struct{ step, want string }{
		{"preflight-disk", untouched}, {"release-disk", touched}, {"partition", touched}, {"bootc-install", touched},
	} {
		a := kioskApp(t)
		completeAnswers(a)
		a.furthest = pageReview
		a.goTo(pageReview)
		tt := ui.NewTester(a.view, 1120, 760)
		fail := func(step string) {
			a.page, a.inst.phase = pageInstall, phaseRunning
			a.inst.apply(progress.Start{Steps: []progress.Step{{Name: step, Weight: 1}}})
			a.inst.apply(progress.StepStart{Index: 0, Name: step})
			a.inst.apply(progress.Error{Step: step, Code: progress.CodeStepFailed, Message: "failed"})
			a.act(a.retry)()
			tt.Frame()
		}
		check := func(when string) {
			t.Helper()
			if a.page != pageReview || !tt.HasText("Check your choices. "+tc.want) {
				t.Errorf("%s, %s: the review lacks %q: %q", tc.step, when, tc.want, tt.Texts())
			}
			tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
			if d, _ := tt.AccessByRole(ui.RoleAlertDialog, "Use the console installer?"); d.Description != tc.want+" Your answers will be lost." {
				t.Errorf("%s, %s: the console dialog reads %q", tc.step, when, d.Description)
			}
			tt.Key(0, ui.KeyEscape)
			a.askQuit = true
			a.changed()
			tt.Frame()
			if d, _ := tt.AccessByRole(ui.RoleAlertDialog, "Quit the installer?"); d.Description != tc.want+" Your answers will be lost." {
				t.Errorf("%s, %s: the quit dialog reads %q", tc.step, when, d.Description)
			}
			tt.Key(0, ui.KeyEscape)
		}
		fail(tc.step)
		check("after the failure")
		fail("preflight-disk") // a later attempt does not make it untouched
		check("after a second failure")
		tt.Close()
	}
}

// Try again after a blocked release goes back to Storage. Closing storage can
// write to the disk, so the dialog may not say that nothing was written.
func TestDiskClaimAfterABlockedRelease(t *testing.T) {
	a := kioskApp(t)
	completeAnswers(a)
	a.furthest = pageReview
	a.page, a.inst.phase = pageInstall, phaseRunning
	a.inst.apply(progress.Start{Steps: []progress.Step{{Name: "release-disk", Weight: 1}, {Name: "partition", Weight: 5}}})
	a.inst.apply(progress.StepStart{Index: 0, Name: "release-disk"})
	a.inst.apply(progress.Error{Step: "release-disk", Code: progress.CodeDiskReleaseBlocked, Message: "still in use"})
	tt := ui.NewTester(a.view, 1120, 760)
	t.Cleanup(tt.Close)
	if err := tt.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	if a.page != pageStorage {
		t.Fatalf("on page %d, want Storage", a.page)
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyT)
	d, ok := tt.AccessByRole(ui.RoleAlertDialog, "Use the console installer?")
	if want := "An earlier install attempt may already have changed a disk. Your answers will be lost."; !ok || d.Description != want {
		t.Errorf("the dialog reads %q, want %q", d.Description, want)
	}
	if tt.HasText("Nothing has been written") {
		t.Errorf("still says that nothing was written: %q", tt.Texts())
	}
}
