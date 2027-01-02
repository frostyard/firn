package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/disk"
)

// focusedName is the accessible name of what a screen reader has the focus on.
func focusedName(tt *ui.Tester) string {
	for _, n := range tt.AccessAll() {
		if n.Focused {
			return n.Name
		}
	}
	return ""
}

// Every page with fields: a refused "next" focuses the first field that needs
// attention and says its name and problem, each time and from anywhere.
func TestRefusedNextSaysWhy(t *testing.T) {
	const secret, wrong = "demo1234", "demo1235"
	for _, tc := range []struct {
		name    string
		page    page
		opts    Options
		set     func(a *app)
		focus   string // the accessible name of the field focused
		say     string
		invalid bool // the field itself is marked invalid, with its message
	}{
		{name: "image reference", page: pageImage, set: func(a *app) { a.c.entry.Ref = "not a ref" },
			focus: "*", say: "System image: "},
		{name: "update reference", page: pageImage, set: func(a *app) { a.c.advanced, a.c.targetRef = true, "not a ref" },
			focus: "Update reference", say: "Update reference: ", invalid: true},
		{name: "no disk", page: pageStorage, set: func(a *app) { a.setDiskChoice(diskInfo{}.Selection()) },
			focus: "*", say: "Target disk: Choose the disk to install to."},
		{name: "empty passphrase", page: pageSecurity, set: func(a *app) { a.c.encryption = "luks-passphrase" },
			focus: "Encryption passphrase", say: "Encryption passphrase: Enter an encryption passphrase.", invalid: true},
		{name: "unconfirmed passphrase", page: pageSecurity,
			set:   func(a *app) { a.c.encryption, a.c.passphrase = "luks-passphrase", secret },
			focus: "Confirm encryption passphrase", say: "Confirm encryption passphrase: Type it again to confirm.", invalid: true},
		{name: "empty MOK password with TPM", page: pageMOK, opts: Options{SecureBoot: "on"},
			set: func(a *app) {
				a.machine.env.TPM = true
				a.c.encryption, a.c.mok = "tpm2-luks", "enroll"
				a.c.mokPassword, a.c.mokConfirm = "", ""
			},
			focus: "One-time MOK password", say: "One-time MOK password: Enter a MOK enrollment password.", invalid: true},
		{name: "wrong MOK confirmation", page: pageMOK, opts: Options{SecureBoot: "on"},
			set:   func(a *app) { a.c.mok, a.c.mokPassword, a.c.mokConfirm = "enroll", secret, wrong },
			focus: "Confirm one-time mok password", say: "Confirm one-time mok password: Passwords do not match.", invalid: true},
		{name: "empty hostname", page: pageRegion, set: func(a *app) { a.c.hostname = "" },
			focus: "Hostname", say: "Hostname: Enter a hostname.", invalid: true},
		{name: "wrong hostname", page: pageRegion, set: func(a *app) { a.c.hostname = "bad_host!" },
			focus: "Hostname", say: "Hostname: ", invalid: true},
		{name: "wrong locale", page: pageRegion, set: func(a *app) { a.c.locale = "!" },
			focus: "Language and formats", say: "Language and formats: ", invalid: true},
		{name: "wrong time zone", page: pageRegion, set: func(a *app) { a.c.timezone = "Nowhere/None" },
			focus: "Time zone", say: "Time zone: ", invalid: true},
		{name: "wrong keyboard", page: pageWelcome, set: func(a *app) { a.c.keyboard = "!" },
			focus: "Keyboard layout", say: "Keyboard layout: ", invalid: true},
		{name: "wrong root key in a closed section", page: pageRegion, set: func(a *app) { a.c.rootSSHKey = "nonsense" },
			focus: "Authorized SSH keys", say: "Authorized SSH keys: ", invalid: true},
		{name: "empty account", page: pageAccount, set: func(a *app) { a.c.username, a.c.password, a.c.passwordConfirm = "", "", "" },
			focus: "Username", say: "Username: Choose a username.", invalid: true},
		{name: "wrong username", page: pageAccount, set: func(a *app) { a.c.username = "Ada!" },
			focus: "Username", say: "Username: ", invalid: true},
		{name: "wrong full name", page: pageAccount, set: func(a *app) { a.c.fullname = "Ada:Lovelace" },
			focus: "Full name", say: "Full name: ", invalid: true},
		{name: "empty password", page: pageAccount, set: func(a *app) { a.c.password, a.c.passwordConfirm = "", "" },
			focus: "Password", say: "Password: Enter a password.", invalid: true},
		{name: "wrong password confirmation", page: pageAccount, set: func(a *app) { a.c.password, a.c.passwordConfirm = secret, wrong },
			focus: "Confirm password", say: "Confirm password: Passwords do not match.", invalid: true},
		{name: "wrong group in a closed section", page: pageAccount, set: func(a *app) { a.c.extraGroups = "Bad!" },
			focus: "Additional groups", say: "Additional groups: ", invalid: true},
		{name: "wrong user key in a closed section", page: pageAccount, set: func(a *app) { a.c.userSSHKey = "nonsense" },
			focus: "Authorized SSH keys", say: "Authorized SSH keys: ", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(t, tc.opts)
			ready(t, a)
			completeAnswers(a)
			tc.set(a)
			a.preview.ref = a.c.entry.Ref
			a.page = tc.page
			a.changed()
			tt := ui.NewTester(a.view, 1120, 760)
			tt.UseScreenReader()
			wantAnnouncements(t, tt)

			refused := func(when string, press func()) {
				t.Helper()
				press()
				tt.Frame()
				got := tt.Announcements()
				if a.page != tc.page {
					t.Fatalf("%s: went to page %d", when, a.page)
				}
				if len(got) != 1 || !strings.HasPrefix(got[0], tc.say) {
					t.Fatalf("%s: announcements = %q, want one starting %q", when, got, tc.say)
				}
				if strings.TrimSpace(strings.SplitN(got[0], ": ", 2)[1]) == "" {
					t.Errorf("%s: %q gives no reason", when, got[0])
				}
				if strings.Contains(got[0], "demo123") {
					t.Errorf("%s: a secret was announced", when)
				}
				for _, n := range tt.AccessAll() {
					if !n.Focused {
						continue
					}
					if tc.focus != "*" && n.Name != tc.focus {
						t.Errorf("%s: focus on %q, want %q", when, n.Name, tc.focus)
					}
					if tc.focus == "*" && n.Role != ui.RoleRadio {
						t.Errorf("%s: focus on %q, want a choice", when, n.Name)
					}
					if n.Invalid != tc.invalid {
						t.Errorf("%s: %q invalid = %v, want %v", when, n.Name, n.Invalid, tc.invalid)
					}
					if n.Offscreen {
						t.Errorf("%s: %q was not scrolled into view", when, n.Name)
					}
					return
				}
				t.Errorf("%s: nothing has the focus", when)
			}
			next := func() { tt.Key(ui.Alt, ui.KeyRight) }
			refused("first attempt", next)
			refused("same field again", next)
			tt.Key(ui.Shift, ui.KeyTab)
			tt.Frame()
			tt.Announcements() // leaving a confirmation repeats its mismatch
			refused("from another control", next)
			refused("Ctrl+Enter", func() { tt.Key(ui.Ctrl, ui.KeyEnter) })
			a.changed()
			wantAnnouncements(t, tt) // a redraw is not an attempt
		})
	}
}

func TestClickedContinueReopensAdvancedPermissions(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.page = pageAccount
	a.changed()
	tt := ui.NewTester(a.view, 1120, 970)
	t.Cleanup(tt.Close)

	const section, field = "Advanced permissions", "Additional groups"
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	closed := func() {
		t.Helper()
		if _, ok := tt.AccessByRole(ui.RoleTextField, field); ok {
			t.Fatalf("%s is available with %s closed", field, section)
		}
	}
	closed()
	click(section)
	tt.Advance(time.Second)
	click(field)
	tt.Type("Bad!")
	click(section)
	closed()
	tt.Resize(800, 600)
	click("Continue")
	if n, ok := tt.AccessByRole(ui.RoleTextField, field); !ok || !n.Focused || n.Offscreen || !n.Invalid || n.Value != "Bad!" {
		t.Fatalf("%s after refusal: want visible, focused, invalid and holding Bad!; got %+v", field, n)
	}
	if n, ok := tt.AccessNamed(`Invalid group name "Bad!".`); !ok || n.Offscreen {
		t.Fatalf("the error message is not visible: %+v", n)
	}
}

// The schema refuses no application ID today, so the problem is made up.
func TestRefusedAppIDsFocusField(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.page = pageApps
	a.changed()
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	a.errs = fieldErrors{"system.flatpaks": {msg: "Demo problem."}, fieldCorePreview: {msg: "Loading."}}
	a.refuse(pageApps)
	a.changed()
	wantAnnouncements(t, tt, "Application IDs: Demo problem.")
	if got := focusedName(tt); got != "Application IDs" {
		t.Errorf("focus on %q, want Application IDs", got)
	}
}

// Leaving a wrong confirmation because of a refusal must not talk over it.
func TestRefusedNextSpeaksOnceFromConfirmation(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.c.username, a.c.passwordConfirm = "", "different"
	a.page = pageAccount
	a.changed()
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	if err := tt.Focus("Confirm password"); err != nil {
		t.Fatal(err)
	}
	wantAnnouncements(t, tt)
	tt.Key(ui.Alt, ui.KeyRight)
	wantAnnouncements(t, tt, "Username: Choose a username.")
	if got := focusedName(tt); got != "Username" {
		t.Errorf("focus on %q", got)
	}
}

// Fixing what was announced, then continuing, says only the new page.
func TestNextAfterRefusalOnlyAnnouncesPage(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.c.hostname = ""
	a.page = pageRegion
	a.changed()
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	tt.Key(ui.Alt, ui.KeyRight)
	wantAnnouncements(t, tt, "Hostname: Enter a hostname.")
	tt.Type("frost01") // the focus is already there
	wantAnnouncements(t, tt)
	tt.Key(ui.Alt, ui.KeyRight)
	wantAnnouncements(t, tt, "Step 4 of 8: Trust the boot key")
	tt.Key(ui.Alt, ui.KeyRight)
	wantAnnouncements(t, tt, fmt.Sprintf("Step %d of 8: %s", pageSecurity, pageMeta[pageSecurity].title))
	tt.Key(ui.Alt, ui.KeyRight)
	wantAnnouncements(t, tt, fmt.Sprintf("Step %d of 8: %s", pageAccount, pageMeta[pageAccount].title))
	if got := focusedName(tt); got != "Full name" {
		t.Errorf("focus on %q, want the page's own first field", got)
	}
}

// Pages without a field to focus still say why they refuse.
func TestRefusedNextWithoutField(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	refused := func(want string) {
		t.Helper()
		for range 2 {
			tt.Key(ui.Ctrl, ui.KeyEnter)
			tt.Frame()
			got := tt.Announcements()
			if len(got) != 1 || !strings.HasPrefix(got[0], want) {
				t.Fatalf("announcements = %q, want one starting %q", got, want)
			}
		}
	}
	a.machine.uefi = false
	a.changed()
	refused("This computer cannot run snosi: ")
	a.machine.uefi = true

	a.page, a.preview.ref = pageApps, ""
	a.changed()
	tt.Frame()
	tt.Announcements()
	refused("Core apps: Reading this image's app list…")
	a.preview.ref = a.c.entry.Ref

	a.goTo(pageReview)
	a.reviewed, a.installErr = nil, "demo failure"
	a.changed()
	tt.Frame()
	tt.Announcements()
	refused("Could not start the install: demo failure")
	if a.confirmOpen {
		t.Error("the confirmation opened")
	}
}

// The review sends the user back to the page with the problem: its own field
// takes the focus, not the one the page starts at.
func TestReviewRefusalFocusesField(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	a.c.password, a.c.passwordConfirm = "", ""
	a.changed()
	tt.Frame()
	tt.Announcements()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	wantAnnouncements(t, tt, "Step 6 of 8: Create your account", "Password: Enter a password.")
	if got := focusedName(tt); got != "Password" {
		t.Errorf("focus on %q, want Password", got)
	}
}

// Clicking Continue from a wrong confirmation says only the first problem: the
// press itself must not make the confirmation speak.
func TestClickedContinueSpeaksOnceFromConfirmation(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	completeAnswers(a)
	a.c.username, a.c.passwordConfirm = "", "different"
	a.page = pageAccount
	a.changed()
	tt := ui.NewTester(a.view, 1120, 760)
	tt.UseScreenReader()
	for range 2 {
		if err := tt.Focus("Confirm password"); err != nil {
			t.Fatal(err)
		}
		wantAnnouncements(t, tt)
		if err := tt.Click("Continue"); err != nil {
			t.Fatal(err)
		}
		wantAnnouncements(t, tt, "Username: Choose a username.")
		if got := focusedName(tt); got != "Username" {
			t.Errorf("focus on %q, want Username", got)
		}
	}
}

// Without a disk to choose, a refusal says what became of the scan, and the
// focus goes to the disk list, which every state of a scan has.
func TestRefusedWithoutDisksSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(a *app)
		say  string
	}{
		{"scanning", func(a *app) { a.disksLoading = true },
			"Target disk: Still looking for disks. Wait for the scan to finish."},
		{"scan failed", func(a *app) { a.setDisks(nil, errors.New("lsblk: demo failure")) },
			"Target disk: Could not list disks: Lsblk: demo failure. Rescan to try again."},
		{"scanning after a failure", func(a *app) { a.setDisks(nil, errors.New("demo")); a.disksLoading = true },
			"Target disk: Still looking for disks. Wait for the scan to finish."},
		{"none", func(a *app) { a.setDisks(nil, nil) },
			"Target disk: No disks found. Connect a disk, then rescan."},
		{"none usable", func(a *app) { a.setDisks([]diskInfo{{Device: disk.Device{Path: "/dev/sda"}, refused: "in use"}}, nil) },
			"Target disk: None of these disks can be used. Connect another disk, then rescan."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(t, Options{})
			completeAnswers(a)
			tc.set(a)
			a.page = pageStorage
			a.changed()
			tt := ui.NewTester(a.view, 1120, 760)
			tt.UseScreenReader()
			tt.Key(ui.Shift, ui.KeyTab)
			if got := focusedName(tt); got == "" || got == "Target disk" {
				t.Fatalf("focus on %q, want another control first", got)
			}
			for range 2 {
				tt.Key(ui.Alt, ui.KeyRight)
				wantAnnouncements(t, tt, tc.say)
				if got := focusedName(tt); got != "Target disk" {
					t.Fatalf("focus on %q, want the disk list", got)
				}
			}
			// The scan that finds a disk leaves the keyboard where it was.
			ready(t, a)
			a.setDiskChoice(diskInfo{}.Selection())
			a.changed()
			wantAnnouncements(t, tt)
			tt.Key(ui.Alt, ui.KeyRight)
			wantAnnouncements(t, tt, "Target disk: Choose the disk to install to.")
			if n, ok := tt.AccessNamed(focusedName(tt)); !ok || n.Role != ui.RoleRadio {
				t.Errorf("focus on %q, want a disk", focusedName(tt))
			}
		})
	}
}

// A failed rescan keeps the chosen disk but cannot show it: Install goes back
// to the disk list and says that the scan failed, and Storage does not let the
// user go on until a scan finds the disk again.
func TestInstallAfterFailedRescanSaysWhy(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	for range 2 {
		a.goTo(pageReview)
		a.setDisks(nil, errors.New("demo failure"))
		a.changed()
		tt.Frame()
		tt.Announcements()
		tt.Key(ui.Ctrl, ui.KeyEnter)
		wantAnnouncements(t, tt, "Step 2 of 8: Where should it go?",
			"Target disk: Could not list disks: Demo failure. Rescan to try again.")
		if a.page != pageStorage || a.confirmOpen {
			t.Fatalf("page %d, confirmation open %v", a.page, a.confirmOpen)
		}
		for range 2 {
			if got := focusedName(tt); got != "Target disk" {
				t.Errorf("focus on %q, want the disk list", got)
			}
			tt.Key(ui.Alt, ui.KeyRight)
			wantAnnouncements(t, tt, "Target disk: Could not list disks: Demo failure. Rescan to try again.")
			if a.page != pageStorage {
				t.Fatalf("went on to page %d without a usable disk", a.page)
			}
		}
		chosen := a.c.disk
		ready(t, a)
		a.changed()
		tt.Key(ui.Alt, ui.KeyRight)
		wantAnnouncements(t, tt, "Step 3 of 8: Name and region")
		if a.c.disk != chosen {
			t.Errorf("disk %q, want the choice kept: %q", a.c.disk, chosen)
		}
	}
}

// A confirmed install that cannot write its recipe says so, every time.
func TestInstallThatCannotStartSaysWhy(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	if err := os.Mkdir(filepath.Join(a.session, "recipe.toml"), 0o700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		typeConfirmation(t, a, tt)
		tt.Announcements()
		tt.Key(0, ui.KeyEnter)
		if a.installing() || a.page != pageReview || a.installErr == "" {
			t.Fatalf("installing %v on page %d, error %q", a.installing(), a.page, a.installErr)
		}
		wantAnnouncements(t, tt, "Could not start the install: "+a.installErr)
	}
}

// The confirmation goes away and says why when a scan runs behind it.
func TestConfirmationDuringScanSaysWhy(t *testing.T) {
	a, _, tt := reviewReady(t)
	tt.UseScreenReader()
	typeConfirmation(t, a, tt)
	a.disksLoading = true
	a.changed()
	tt.Frame()
	tt.Announcements()
	tt.Key(0, ui.KeyEnter)
	wantAnnouncements(t, tt, "Step 2 of 8: Where should it go?",
		"Target disk: Still looking for disks. Wait for the scan to finish.")
	if a.installing() || a.confirmOpen || a.page != pageStorage {
		t.Fatalf("installing %v, confirmation open %v, page %d", a.installing(), a.confirmOpen, a.page)
	}
	if n, ok := tt.AccessNamed(focusedName(tt)); !ok || n.Role != ui.RoleRadio {
		t.Errorf("focus on %q, want a disk", focusedName(tt))
	}
}

// failingScan is a machine whose disks cannot be listed.
type failingScan struct{ backend }

func (failingScan) Disks(context.Context) ([]diskInfo, error) {
	return nil, errors.New("demo failure")
}

// A rescan can still run, fail or lose the disk after the user left Storage.
// Every later Continue, and Install, then goes back there and says why.
func TestLaterPagesNeedAUsableDisk(t *testing.T) {
	for _, tc := range []struct {
		name string
		scan func(t *testing.T, a *app, q *testQueue, tt *ui.Tester)
		say  string
	}{
		{"running", func(*testing.T, *app, *testQueue, *ui.Tester) {},
			"Target disk: Still looking for disks. Wait for the scan to finish."},
		{"failed", waitForScan,
			"Target disk: Could not list disks: Demo failure. Rescan to try again."},
		{"disk gone", func(_ *testing.T, a *app, _ *testQueue, _ *ui.Tester) {
			a.setDisks(slices.DeleteFunc(slices.Clone(a.disks), func(d diskInfo) bool { return d.Path == a.c.disk }), nil)
			a.changed()
		}, "Target disk: "},
	} {
		for p := pageSecurity; p <= pageReview; p++ {
			t.Run(fmt.Sprintf("%s/%s", tc.name, pageMeta[p].nav), func(t *testing.T) {
				a, q, tt := reviewReady(t)
				tt.UseScreenReader()
				a.be = failingScan{a.be}
				a.goTo(pageStorage)
				a.changed()
				tt.Frame()
				tt.Key(ui.Ctrl, ui.KeyR)
				if !a.disksLoading {
					t.Fatal("Ctrl+R did not start a scan")
				}
				a.goTo(p) // left while the scan runs
				a.changed()
				tt.Frame()
				tc.scan(t, a, q, tt)
				tt.Frame()
				tt.Announcements()

				tt.Key(ui.Alt, ui.KeyRight)
				tt.Frame()
				if a.page != pageStorage || a.confirmOpen {
					t.Fatalf("on page %d, confirmation open %v, want Storage", a.page, a.confirmOpen)
				}
				said := tt.Announcements()
				if len(said) != 2 || said[0] != "Step 2 of 8: Where should it go?" || !strings.HasPrefix(said[1], tc.say) {
					t.Errorf("announcements = %q, want the page and %q", said, tc.say)
				}
				if focusedName(tt) == "" {
					t.Error("nothing has the focus")
				}
			})
		}
	}
}

// With Show passwords on, a refusal hides them before the focus moves. The
// shown inputs must go, not turn into hidden ones: on Linux a text that goes
// from an input that stays is read out as removed.
func TestRefusalHidesShownPasswords(t *testing.T) {
	const secret, wrong = "demo1234", "demo1235"
	account := func(username, confirm string) func(a *app) {
		return func(a *app) { a.c.username, a.c.password, a.c.passwordConfirm = username, secret, confirm }
	}
	next := func(tt *ui.Tester) error { tt.Key(ui.Alt, ui.KeyRight); return nil }
	click := func(tt *ui.Tester) error { return tt.Click("Continue") }
	for _, tc := range []struct {
		name   string
		page   page
		set    func(a *app)
		next   func(tt *ui.Tester) error
		from   string
		focus  string
		review bool
	}{
		{name: "account confirmation", page: pageAccount, set: account("ada", wrong), next: next, from: "Full name", focus: "Confirm password"},
		{name: "focus already there", page: pageAccount, set: account("ada", wrong), next: next, from: "Confirm password", focus: "Confirm password"},
		{name: "click", page: pageAccount, set: account("ada", wrong), next: click, from: "Confirm password", focus: "Confirm password"},
		{name: "another field", page: pageAccount, set: account("", wrong), next: next, from: "Confirm password", focus: "Username"},
		{name: "passphrase", page: pageSecurity, next: next, from: "Encryption passphrase", focus: "Confirm encryption passphrase",
			set: func(a *app) { a.c.encryption, a.c.passphrase, a.c.passphraseConfirm = "luks-passphrase", secret, wrong }},
		{name: "MOK password", page: pageMOK, next: next, from: "One-time MOK password", focus: "Confirm one-time mok password",
			set: func(a *app) { a.c.mok, a.c.mokPassword, a.c.mokConfirm = "enroll", secret, wrong }},
		{name: "sent back by the review", page: pageAccount, set: account("ada", wrong), review: true, focus: "Confirm password",
			next: func(tt *ui.Tester) error { tt.Key(ui.Ctrl, ui.KeyEnter); return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FIRN_SCREEN_READER", "")
			a, _ := newTestApp(t, Options{SecureBoot: "on"})
			ready(t, a)
			completeAnswers(a)
			a.c.mok = "skip"
			tc.set(a)
			a.showSecret = true
			a.page = tc.page
			if tc.review {
				a.page = pageReview
			}
			a.changed()
			tt := ui.NewTester(a.view, 1120, 1300)
			tt.UseScreenReader()
			tt.Frame()
			shown := map[uint64]bool{}
			for _, n := range tt.Access().Nodes {
				if strings.Contains(n.Value, "demo123") {
					shown[n.ID] = true
				}
			}
			if len(shown) == 0 && !tc.review {
				t.Fatal("Show passwords shows none: the test proves nothing")
			}
			if tc.from != "" {
				if err := tt.Focus(tc.from); err != nil {
					t.Fatal(err)
				}
			}
			tt.Announcements()
			before := a.c
			if err := tc.next(tt); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			said := tt.Announcements()
			if len(said) == 0 || !strings.HasPrefix(said[len(said)-1], tc.focus+": ") {
				t.Errorf("announcements = %q, want the last about %q", said, tc.focus)
			}
			if strings.Contains(strings.Join(said, " "), "demo123") {
				t.Error("a password was announced")
			}
			if got := focusedName(tt); got != tc.focus {
				t.Errorf("focus on %q, want %q", got, tc.focus)
			}
			for _, n := range tt.Access().Nodes {
				if shown[n.ID] {
					t.Errorf("%q still has the element that showed a password", n.Label)
				}
				if strings.Contains(fmt.Sprintf("%+v", n), "demo123") {
					t.Errorf("%q gives a password to assistive technology", n.Label)
				}
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Show passwords"); !ok {
				t.Error("the button does not offer to show passwords again")
			}
			if now := a.c; now.password != before.password || now.passwordConfirm != before.passwordConfirm ||
				now.passphrase != before.passphrase || now.passphraseConfirm != before.passphraseConfirm ||
				now.mokPassword != before.mokPassword || now.mokConfirm != before.mokConfirm {
				t.Error("hiding changed what was typed")
			}
		})
	}
}
