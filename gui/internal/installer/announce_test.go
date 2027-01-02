package installer

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
)

func wantAnnouncements(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	tt.Frame()
	if got := tt.Announcements(); !slices.Equal(got, want) {
		t.Fatalf("announcements = %q, want %q", got, want)
	}
}

func TestAnnouncePageChanges(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	wantAnnouncements(t, tt)
	for p := pageImage; p <= pageReview; p++ {
		if p == pageImage {
			tt.Key(0, ui.KeyEnter)
		} else {
			tt.Key(ui.Alt, ui.KeyRight)
		}
		wantAnnouncements(t, tt, fmt.Sprintf("Step %d of 8: %s", p, pageMeta[p].title))
		a.changed() // same page, new revision
		wantAnnouncements(t, tt)
	}
	tt.Key(ui.Alt, ui.Key4)
	wantAnnouncements(t, tt, "Step 3 of 8: Name and region")
	tt.Key(ui.Alt, ui.Key1)
	wantAnnouncements(t, tt, "Welcome")
}

func TestAnnounceKeyboardNotice(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	a.page = pageRegion
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	wantAnnouncements(t, tt)
	a.page, a.kb.notice = pageSecurity, keyboardMissingKeys+" "+keyboardCleared
	a.changed()
	wantAnnouncements(t, tt, "Step 5 of 8: Protect your data", a.kb.notice)
	a.changed() // redraw with the same message
	wantAnnouncements(t, tt)
}

func TestAnnounceLongStepWaitOnce(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	a.page, a.inst.phase = pageInstall, phaseRunning
	a.inst.apply(progress.Start{Steps: []progress.Step{{Name: "bootc-install", Weight: 2}, {Name: "flatpaks", Weight: 1}}})
	a.inst.apply(progress.StepStart{Index: 0, Name: "bootc-install"})
	a.changed()
	wantAnnouncements(t, tt, "Installing the system image")
	a.inst.apply(progress.StepActivity{Index: 0, Message: "Getting the system image ready."})
	a.changed()
	wantAnnouncements(t, tt, "This can take several minutes.")
	a.inst.apply(progress.StepActivity{Index: 0, Message: "Writing the system to the disk."})
	a.changed()
	tt.Advance(2 * time.Second)
	wantAnnouncements(t, tt)

	a.inst.apply(progress.StepStart{Index: 1, Name: "flatpaks"})
	a.inst.apply(progress.StepActivity{Index: 1, Message: "Getting org.kde.okular (app 1 of 2).", Total: 2})
	a.changed()
	wantAnnouncements(t, tt, "Installing apps", "25 percent", "50 percent", "This can take several minutes.")
	a.inst.apply(progress.StepActivity{Index: 1, Message: "Getting org.mozilla.firefox (app 2 of 2).", Completed: 1, Total: 2})
	a.changed()
	tt.Advance(2 * time.Second)
	wantAnnouncements(t, tt)
}

func TestAnnounceDemoInstall(t *testing.T) {
	a, _, tt := reviewReady(t)
	a.c.encryption = "none" // uninterrupted install; key announcements have their own tests
	events := recordEvents(t, a)
	tt.UseScreenReader()
	a.page, a.inst.phase = pageInstall, phaseRunning
	a.changed()
	wantAnnouncements(t, tt)
	tt.Advance(time.Second)
	if a.tick.Peek() == 0 {
		t.Fatal("the test did not run the elapsed-time ticker")
	}
	wantAnnouncements(t, tt)

	var wantSteps []string
	for _, e := range events {
		a.inst.apply(e)
		a.changed()
		if ev, ok := e.(progress.StepStart); ok {
			wantSteps = append(wantSteps, stepTitle(ev.Name))
		}
	}
	tt.Frame()
	var steps, milestones []string
	got := tt.Announcements()
	success := displayName(a.c.entry.Name) + " is installed. Remove the installation media, then restart into your new system."
	if len(got) == 0 || got[len(got)-1] != success {
		t.Fatalf("success must be the last announcement, got %q", got)
	}
	for _, msg := range got[:len(got)-1] {
		if strings.HasSuffix(msg, " percent") {
			milestones = append(milestones, msg)
		} else {
			steps = append(steps, msg)
		}
	}
	if !slices.Equal(steps, wantSteps) {
		t.Errorf("steps = %q, want %q", steps, wantSteps)
	}
	if !slices.Equal(milestones, []string{"25 percent", "50 percent", "75 percent"}) {
		t.Errorf("milestones = %q, want 25, 50, 75 percent once each", milestones)
	}
	a.inst.finish(nil)
	a.changed()
	wantAnnouncements(t, tt)
}

func TestAnnounceFailedAndStoppedInstallOnRetry(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	start := func() {
		a.page, a.inst.phase = pageInstall, phaseRunning
		a.inst.apply(progress.Start{Steps: []progress.Step{{Name: "bootc-install", Weight: 1}}})
		a.inst.apply(progress.StepStart{Index: 0, Name: "bootc-install"})
		a.changed()
		wantAnnouncements(t, tt, "Installing the system image")
		// A jump crosses two milestones. Falling back must not replay either.
		for _, p := range []struct {
			fraction float64
			want     []string
		}{
			{0.6, []string{"25 percent", "50 percent"}},
			{0.1, nil},
			{0.8, []string{"75 percent"}},
		} {
			a.inst.apply(progress.StepProgress{Index: 0, Fraction: p.fraction})
			a.changed()
			wantAnnouncements(t, tt, p.want...)
		}
	}
	fail := func(msg string) {
		a.inst.apply(progress.Error{Step: "bootc-install", Code: progress.CodeStepFailed, Message: msg})
		a.changed()
	}
	start()
	for range 2 {
		fail("Demo failure")
		const outcome = "Installation failed. Nothing more will be written to the disk. Stopped at: Installing the system image. Demo failure"
		wantAnnouncements(t, tt, outcome)
		a.changed()
		wantAnnouncements(t, tt)
		a.act(a.retry)()
		wantAnnouncements(t, tt, "Step 8 of 8: Ready to install")
		start()
	}
	a.cancelInstall = func() {}
	a.act(a.cancel)()
	wantAnnouncements(t, tt, "Stopping…")
	tt.Advance(time.Second)
	wantAnnouncements(t, tt)
	fail("Demo canceled")
	wantAnnouncements(t, tt, "Installation stopped. The install was stopped before it finished. Stopped at: Installing the system image. Demo canceled")
	a.changed()
	wantAnnouncements(t, tt)
}

func TestAnnounceMatchingDiskPath(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	if !a.confirmOpen {
		t.Fatal("confirmation did not open")
	}
	label := "Type " + a.c.disk + " to confirm"
	const description = "Erase and install becomes available when the path matches."
	found := false
	for _, n := range tt.Access().Nodes {
		if n.Role == ui.RoleTextField && n.Label == label {
			found = true
			if n.Placeholder != "" || n.Value != "" {
				t.Errorf("confirmation field looks filled: placeholder %q, value %q", n.Placeholder, n.Value)
			}
			if n.Description != description {
				t.Errorf("confirmation field description = %q, want %q", n.Description, description)
			}
		}
	}
	if !found {
		t.Fatal("confirmation field was not in the accessibility tree")
	}
	wantAnnouncements(t, tt)
	if n, ok := tt.AccessByRole(ui.RoleButton, "Erase and install"); !ok || !n.Disabled {
		t.Fatal("empty path did not disable Erase and install")
	}
	tt.Key(0, ui.KeyEnter)
	if !a.confirmOpen || a.installing() {
		t.Fatal("empty path let the install proceed")
	}
	wantAnnouncements(t, tt, label+": The path does not match.")
	tt.Type("/dev/sda")
	if n, ok := tt.AccessByRole(ui.RoleButton, "Erase and install"); !ok || !n.Disabled {
		t.Fatal("wrong path did not disable Erase and install")
	}
	for range 2 { // said every time, without what was typed
		tt.Key(0, ui.KeyEnter)
		if !a.confirmOpen || a.installing() {
			t.Fatal("wrong path let the install proceed")
		}
		wantAnnouncements(t, tt, label+": The path does not match.")
		if got := focusedName(tt); got != label {
			t.Fatalf("focus on %q, want %q", got, label)
		}
	}
	a.confirmText = ""
	a.changed()
	tt.Frame()
	tt.Type(a.c.disk)
	wantAnnouncements(t, tt, "Erase and install is now available")
	if n, ok := tt.AccessByRole(ui.RoleButton, "Erase and install"); !ok || n.Disabled {
		t.Fatal("matching path did not enable Erase and install")
	}
	a.changed()
	wantAnnouncements(t, tt)
}

func TestSpeechBootAnnouncesPasswordConfirmation(t *testing.T) {
	t.Setenv("FIRN_SCREEN_READER", "1")
	a, _ := newTestApp(t, Options{SecureBoot: "on", Kiosk: true})
	ready(t, a)
	completeAnswers(a)
	const secret, wrong = "demo1234", "demo1235"
	a.c.encryption = "luks-passphrase"
	a.c.passphrase, a.c.mokPassword, a.c.password = secret, secret, secret
	a.c.passwordConfirm = ""
	a.page = pageSecurity
	a.showSecret = true // speech mode must override even a stale reveal state
	tt := ui.NewTester(a.view, 1120, 1300)
	tt.UseScreenReader()
	for _, pair := range []struct {
		page                   page
		label, match, mismatch string
	}{
		{pageSecurity, "Encryption passphrase", "Passphrases match.", "Passphrases do not match."},
		{pageMOK, "One-time MOK password", "Passwords match.", "Passwords do not match."},
		{pageAccount, "Password", "Passwords match.", "Passwords do not match."},
	} {
		t.Run(pair.label, func(t *testing.T) {
			if a.page != pair.page {
				a.goTo(pair.page)
				a.changed()
				wantAnnouncements(t, tt, fmt.Sprintf("Step %d of 8: %s", pair.page, pageMeta[pair.page].title))
			}
			confirmLabel := "Confirm " + strings.ToLower(pair.label)
			for _, label := range []string{"Show passwords", "Hide passwords"} {
				if _, ok := tt.AccessByRole(ui.RoleButton, label); ok {
					t.Errorf("speech boot exposes %q", label)
				}
			}
			for _, value := range []string{secret, wrong} {
				if err := tt.Focus(confirmLabel); err != nil {
					t.Fatal(err)
				}
				tt.Key(ui.Ctrl, ui.KeyA)
				tt.Key(0, ui.KeyBackspace)
				wantAnnouncements(t, tt)
				for i, ch := range value {
					tt.Type(string(ch))
					switch {
					case i == 0:
						wantAnnouncements(t, tt, pair.mismatch)
					case value == secret && i == len(value)-1:
						wantAnnouncements(t, tt, pair.match)
					default:
						wantAnnouncements(t, tt)
					}
				}
				for _, label := range []string{pair.label, confirmLabel} {
					if n, ok := tt.AccessByRole(ui.RoleTextField, label); !ok || !n.Password || n.Value != "" {
						t.Errorf("%q is missing or not masked for assistive technology", label)
					}
				}
				if tt.HasText(pair.match) != (value == secret) {
					t.Errorf("visible match hint does not reflect whether the values match")
				}
				a.changed()
				wantAnnouncements(t, tt)
				tt.Key(0, ui.KeyTab)
				if n, ok := tt.AccessByRole(ui.RoleTextField, confirmLabel); !ok || n.Focused {
					t.Fatal("Tab did not move focus out of the confirmation field")
				}
				if value == secret {
					wantAnnouncements(t, tt)
				} else {
					wantAnnouncements(t, tt, pair.mismatch)
				}
			}
		})
	}
}

func TestRegularBootCanRevealPasswords(t *testing.T) {
	t.Setenv("FIRN_SCREEN_READER", "")
	a, _ := newTestApp(t, Options{Kiosk: true})
	completeAnswers(a)
	a.page = pageAccount
	tt := ui.NewTester(a.view, 1120, 760)
	if err := tt.Click("Show passwords"); err != nil {
		t.Fatal(err)
	}
	if n, ok := tt.AccessByRole(ui.RoleTextField, "Password"); !ok || n.Password || n.Value != a.c.password {
		t.Error("Show passwords did not reveal the account password")
	}
}
