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
	return fmt.Sprintf("Group %d of 8: %s", i+1, strings.Join(strings.Split(testRecoveryKey[i*8:i*8+8], ""), ", "))
}

func TestRecoveryKeyIsNotReadByItself(t *testing.T) {
	_, tt := keyDialog(t)
	focus := focusedName(tt)
	if !strings.HasPrefix(focus, "Recovery key, 8 groups. ") {
		t.Fatalf("focus on %q, want the panel of the key", focus)
	}
	if tellsKey(focus) {
		t.Errorf("the focus reads the key: %q", focus)
	}
	for _, said := range append(tt.Announcements(), tt.Alerts()...) {
		t.Errorf("said over the dialog: %q", said)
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
			written = written || strings.Contains(n.Name, "Write it down")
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
	const ack = "I wrote down or photographed all 8 key groups"
	want := func(name string) {
		t.Helper()
		if got := focusedName(tt); got != name {
			t.Fatalf("focus reads %q, want %q", got, name)
		}
	}
	for range 2 { // Tab goes round, as often as the user wants.
		for i := range 8 {
			tt.Key(0, ui.KeyTab)
			want(spelled(i))
		}
		tt.Key(0, ui.KeyTab)
		want(ack)
		tt.Key(0, ui.KeyTab)
		want(keyPanelName(8))
	}
	tt.Key(ui.Shift, ui.KeyTab)
	want(ack)
	tt.Key(ui.Shift, ui.KeyTab)
	want(spelled(7))
	tt.Key(0, ui.KeyUp)
	want(spelled(6))
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown) // the last one
	want(spelled(7))
	for range 7 {
		tt.Key(0, ui.KeyUp)
	}
	want(spelled(0))

	// The characters, and on into the next group.
	for _, name := range []string{"9", "f, foxtrot", "8", "6", "d, delta", "0", "8", "1", spelled(1), "8"} {
		tt.Key(0, ui.KeyRight)
		want(name)
	}
	tt.Key(0, ui.KeyLeft)
	want(spelled(1))
	tt.Key(0, ui.KeyLeft)
	want("1")
	tt.Key(0, ui.KeyTab)
	want(spelled(1))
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
	if got := focusedName(tt); got != keyPanelName(8) {
		t.Errorf("back in the window, the focus reads %q", got)
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyRight)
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
	if got := focusedName(tt); got != keyPanelName(8) {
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
	button, found := tt.AccessByRole(ui.RoleButton, "Continue")
	if !ok || !found {
		t.Fatal("no recovery key dialog")
	}
	if button.Bounds.X+button.Bounds.W > panel.Bounds.X+panel.Bounds.W {
		t.Errorf("Continue at %v leaves the dialog at %v", button.Bounds, panel.Bounds)
	}
}

// The finish screen's instructions for the first start are spoken too.
func TestAnnounceFirstStartInstructions(t *testing.T) {
	const mok = "MokManager will ask for your one-time password: choose Enroll MOK."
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
		if tc.want != "" && !tt.HasText(strings.TrimSpace(tc.want)) && !tt.HasText("Restart when you are ready."+tc.want) {
			t.Errorf("%+v: not shown: %q", tc, tt.Texts())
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
		{"mid-wizard", func(a *app) { a.goTo(pageStorage) }, speech + " " + answersLost},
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
