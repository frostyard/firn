package installer

import (
	"bufio"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/recipe"
)

func fakeKeyboardSupervisor(t *testing.T) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "kb")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		active, state := "us", []byte(nil)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(conn)
			header, _ := r.ReadString('\n')
			// Match the ISO supervisor: reply only after the client half-closes.
			payload, _ := io.ReadAll(r)
			op, spec, _ := strings.Cut(strings.TrimSpace(header), " ")
			switch op {
			case "restore":
				_, _ = io.WriteString(conn, active+"\n")
				_, _ = conn.Write(state)
				state = nil
			case "ready":
				_, _ = io.WriteString(conn, "ok")
			case "check":
				if slices.Contains([]string{"de", "de:nodeadkeys", "fr", "gb", "ru"}, spec) {
					_, _ = io.WriteString(conn, "ok")
				} else {
					_, _ = io.WriteString(conn, "no")
				}
			case "switch":
				active = spec
				if spec == "gb" {
					active = "fallback-us"
				}
				state = payload
				_, _ = io.WriteString(conn, "ok")
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	t.Setenv(keyboardSocketEnv, socket)
}

func TestKioskKeyboard(t *testing.T) {
	fakeKeyboardSupervisor(t)
	start := func() *app {
		a, _ := newTestApp(t, Options{Kiosk: true, SecureBoot: "on"})
		if err := a.startKeyboard(Options{Kiosk: true}); err != nil {
			t.Fatal(err)
		}
		a.kb.canType = func(spec string) bool { return spec != "ru" }
		a.keyboardReady()
		return a
	}

	a := start()
	a.c.setEntry(a.catalog[1]) // restore must not inherit the first image's defaults
	ready(t, a)
	completeAnswers(a)
	for i := range a.c.groups {
		a.c.groups[i].On = a.c.groups[i].Name == "video"
	}
	a.c.createUser, a.c.hostnameAuto = false, false
	a.c.mok, a.c.timezone, a.c.locale = "enroll", "Europe/Berlin", "de_DE.UTF-8"
	a.c.coreFlatpaks, a.c.flatpaksRaw = false, "org.gnome.Calculator"
	a.page = pageWelcome
	a.c.keyboard = "de:nodeadkeys"
	a.chooseKeyboard()
	if a.kb.chosen != "de:nodeadkeys" || a.kb.active != "us" || a.c.password != "" || !strings.Contains(a.kb.notice, keyboardCleared) {
		t.Fatal("selecting a new layout did not clear the old passwords while still on US")
	}
	a.c.encryption = "luks-passphrase"
	a.c.passphrase, a.c.passphraseConfirm, a.c.mokPassword, a.c.mokConfirm = "disk-key", "disk-key", "mok-key", "mok-key"
	a.c.hostname = "saved-host"
	a.page = pageSecurity
	wantChoices := a.c
	a.goTo(pageAccount)
	if !a.leaving || a.page != pageSecurity || a.status != "quit app" {
		t.Fatal("Account opened before Cage was restarted")
	}
	a = start()
	if a.page != pageAccount || a.kb.active != "de:nodeadkeys" || !reflect.DeepEqual(a.c, wantChoices) {
		t.Fatal("restart changed choices (including all group choices) or opened Account with the wrong layout")
	}
	if a.diskChoice.Path == "" || !a.disksScanned || a.confirmOpen || len(a.disks) != 0 {
		t.Fatal("restart did not preserve only the disk identity pending a fresh scan")
	}
	if a.permissionsOpen {
		t.Fatal("Advanced permissions opened on the first visit to Account")
	}
	a.permissionsOpen = true
	a.c.password, a.c.passwordConfirm = "account-key", "account-key"
	a.back()
	if !a.leaving || a.page != pageAccount {
		t.Fatal("back opened Security before restarting Cage in US")
	}
	a = start()
	if a.page != pageSecurity || a.kb.active != "us" || a.c.password != "account-key" || a.c.passwordConfirm != "account-key" {
		t.Fatal("back did not restore the US Security page with its answers intact")
	}
	a.back()
	a.c.keyboard = "fr"
	a.chooseKeyboard()
	if a.c.password != "" || a.c.passphraseConfirm != "" || a.c.mokPassword != "" ||
		a.c.mokConfirm != "" || a.c.passphrase != "" || !strings.Contains(a.kb.notice, keyboardCleared) {
		t.Fatal("switching from German to French did not clear all passwords and explain why")
	}
	a.goTo(pageSecurity)
	a.c.passphrase, a.c.passphraseConfirm = "french-round-disk", "french-round-disk"
	wantChoices = a.c
	a.goTo(pageAccount)
	a = start()
	if a.page != pageAccount || a.kb.active != "fr" || !reflect.DeepEqual(a.c, wantChoices) {
		t.Fatal("second non-US layout did not resume Account with the given choices")
	}
	if !a.permissionsOpen {
		t.Fatal("keyboard restarts closed Advanced permissions")
	}
	a.back()
	a = start()
	a.back()
	a.c.keyboard = "ru"
	a.chooseKeyboard()
	if a.kb.chosen != "us" || a.c.keyboard != "us" || a.c.passphrase != "" || a.c.passphraseConfirm != "" ||
		!strings.Contains(a.kb.notice, keyboardMissingKeys) || !strings.Contains(a.kb.notice, keyboardCleared) {
		t.Fatal("layout with missing Latin keys did not fall back to US and clear passwords")
	}

	a.c.keyboard = "gb"
	a.chooseKeyboard()
	a.c.passphrase, a.c.passphraseConfirm = "new-us-key", "new-us-key"
	a.goTo(pageSecurity)
	a.goTo(pageAccount)
	a = start()
	if a.page != pageMOK || a.kb.active != "us" || a.c.keyboard != "us" || a.c.hostname != "saved-host" ||
		a.c.passphrase != "" || a.c.passphraseConfirm != "" || !strings.Contains(a.kb.notice, keyboardLaunchFallback) {
		t.Fatal("relaunch failure did not restore US and explain the change before taking passwords")
	}

	// A verified default must really be applied before the field is shown.
	// The exact digest and choice survive the handoff, not the app preview.
	a.c.keyboard = "de"
	a.chooseKeyboard()
	a.c.mokPassword, a.c.mokConfirm = "mok-us", "mok-us"
	a.c.entry.CosignPubKey = "/test/cosign.pub"
	ref := "ghcr.io/frostyard/snow@sha256:" + strings.Repeat("1", 64)
	a.preview = corePreview{ref: a.c.entry.Ref, unlockRef: ref, unlockKey: a.c.entry.CosignPubKey}
	a.goTo(pageSecurity)
	if !a.leaving || a.page != pageMOK {
		t.Fatal("the disk field opened before the verified map could be applied")
	}
	a = start()
	if a.page != pageSecurity || a.kb.active != "de" || a.c.unlockKeyboard.Ref != ref {
		t.Fatal("the verified map or image pin was lost on the compositor restart")
	}
	tt := ui.NewTester(a.view, 1120, 900)
	t.Cleanup(tt.Close)
	field, found := tt.AccessByRole(ui.RoleTextField, "Encryption passphrase")
	if !found || !strings.Contains(strings.Join(field.DescribedBy, " "), "Startup keyboard: German (DE)") ||
		strings.Contains(strings.Join(field.DescribedBy, " "), "English (US)") {
		t.Fatal("passphrase field did not describe the applied startup layout")
	}
	a.c.passphrase, a.c.passphraseConfirm = "disk-de", "disk-de"
	data, err := reviewBytes(a.c, true, a.session)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Parse(data)
	if err != nil || loaded.Recipe.Image.Ref != ref || loaded.Recipe.Image.TargetRef != a.c.entry.Ref || loaded.Recipe.Security.UnlockLayout != "de" {
		t.Fatalf("reviewed recipe lost the startup promise or update ref: %v", err)
	}
	a.back()
	a = start()
	if a.page != pageMOK || a.kb.active != "us" || a.c.passphrase != "disk-de" || a.c.mokPassword != "mok-us" {
		t.Fatal("returning to MokManager entry did not restore US and keep the original answers")
	}

}

func TestDiskConfirmationWarningSurvivesKioskKeyboardRestarts(t *testing.T) {
	fakeKeyboardSupervisor(t)
	opts := Options{Kiosk: true, SecureBoot: "off", TPM: "off"}
	start := func() (*app, *testQueue) {
		a, q := newTestApp(t, opts)
		if err := a.startKeyboard(opts); err != nil {
			t.Fatal(err)
		}
		a.kb.canType = func(string) bool { return true }
		a.keyboardReady()
		return a, q
	}
	relaunch := func(wantPage page, wantLayout string) (*app, *testQueue, *ui.Tester) {
		a, q := start()
		if a.page != wantPage || a.kb.active != wantLayout {
			t.Fatalf("restart opened page %v with %s, want page %v with %s", a.page, a.kb.active, wantPage, wantLayout)
		}
		if a.confirmOpen || a.confirmText != "" {
			t.Fatal("restart restored the dialog or its typed path")
		}
		ready(t, a) // load the startup scan and image preview
		a.changed()
		tt := ui.NewTester(a.view, 1120, 760)
		t.Cleanup(tt.Close)
		return a, q, tt
	}

	a, _ := start()
	ready(t, a)
	a.c.keyboard = "de"
	a.chooseKeyboard()
	completeAnswers(a)
	a.furthest = pageReview
	a.goTo(pageReview)
	if !a.leaving {
		t.Fatal("first Review did not request the German keyboard")
	}
	a, _, tt := relaunch(pageReview, "de")
	if tt.HasText(rescannedLine) {
		t.Fatal("keyboard restart warned on the first Review, before any confirmation")
	}
	typeConfirmation(t, a, tt)
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.Key3)
	if !a.leaving {
		t.Fatal("returning to Storage did not request the US keyboard")
	}
	a, q, tt := relaunch(pageStorage, "us")
	tt.Key(ui.Ctrl, ui.KeyR)
	if !a.disksLoading {
		t.Fatal("rescan did not start on Storage")
	}
	waitForScan(t, a, q, tt)
	tt.Key(ui.Alt, ui.Key9)
	if !a.leaving {
		t.Fatal("returning to Review did not request the German keyboard")
	}
	a, _, tt = relaunch(pageReview, "de")
	assertClosedByRescan(t, a, tt)
}

func TestReviewEditsKeyboardOnWelcome(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	ready(t, a)
	completeAnswers(a)
	// Keep the active layout US so we can inspect navigation without a
	// compositor; the nonexistent socket then simulates a failed probe.
	a.kb = keyboardSession{active: "us", chosen: "us", socket: filepath.Join(t.TempDir(), "missing")}
	a.c.keyboard = "us"
	a.goTo(pageReview)
	a.changed()
	tt := ui.NewTester(a.view, 1120, 1050)
	t.Cleanup(tt.Close)
	tt.Frame()
	if err := tt.Click("Edit Keyboard layout"); err != nil {
		t.Fatal(err)
	}
	kb, ok := tt.AccessByRole(ui.RoleComboBox, "Keyboard layout")
	if a.page != pageWelcome || !ok {
		t.Fatal("Review did not return to the keyboard picker on Welcome")
	}
	tt.ClickAt(kb.Bounds.Center())
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("de")
	tt.Key(0, ui.KeyTab)
	if err := tt.Click("Get started"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.page != pageImage || a.c.keyboard != "us" || !tt.HasText(keyboardFallback) {
		t.Fatalf("US fallback was not shown on the next page: page=%v layout=%q notice=%q", a.page, a.c.keyboard, a.kb.notice)
	}
}

func TestKeyboardCoverage(t *testing.T) {
	// Desktop test runners without the live ISO's runtime can still run
	// the transition tests with a fake probe. The real US probe must pass
	// whenever Python, libxkbcommon and the XKB rules are present.
	if err := exec.Command("/usr/bin/python3", "-I", "-c", `import ctypes, pathlib; ctypes.CDLL("libxkbcommon.so.0"); assert pathlib.Path("/usr/share/X11/xkb/rules/evdev").is_file()`).Run(); err != nil {
		t.Skip("the live ISO's XKB probe runtime is not installed")
	}
	for _, spec := range []string{"us", "de", "de:nodeadkeys", "fr", "gb", "ru", "gr", "il", "custom", "de:unknown"} {
		want := slices.Contains([]string{"us", "de", "de:nodeadkeys", "fr", "gb"}, spec)
		if got := keyboardCanType(spec); got != want {
			t.Errorf("keyboardCanType(%q) = %t, want %t", spec, got, want)
		}
	}
}

func TestExternalDesktopKeepsSelectedKeyboard(t *testing.T) {
	a, _ := newTestApp(t, Options{SecureBoot: "on"})
	ready(t, a)
	completeAnswers(a)
	a.c.keyboard = "us"
	if err := a.startKeyboard(Options{}); err != nil {
		t.Fatal(err)
	}
	a.goTo(pageWelcome)
	a.changed()
	tt := ui.NewTester(a.view, 1120, 980)
	tt.Frame()
	keyboard, ok := tt.AccessByRole(ui.RoleComboBox, "Keyboard layout")
	if !ok {
		t.Fatal("desktop must offer an editable keyboard layout")
	}
	tt.ClickAt(keyboard.Bounds.Center())
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("de:nodeadkeys")
	tt.Key(0, ui.KeyTab)
	tt.Key(ui.Alt, ui.KeyRight)
	if a.page != pageImage || a.leaving || a.kb.managed() || a.c.keyboard != "de:nodeadkeys" || a.c.password != "" {
		t.Fatalf("page=%v layout=%q chosen=%q leaving=%t managed=%t password cleared=%t refusal=%q", a.page, a.c.keyboard, a.kb.chosen, a.leaving, a.kb.managed(), a.c.password == "", a.refused.text)
	}
	a.c.encryption = "luks-passphrase"
	a.goTo(pageSecurity)
	a.changed()
	tt.Frame()
	for _, fieldCase := range []struct {
		p     page
		label string
	}{{pageSecurity, "Encryption passphrase"}, {pageMOK, "One-time MOK password"}} {
		a.goTo(fieldCase.p)
		a.changed()
		tt.Frame()
		label := fieldCase.label
		field, found := tt.AccessByRole(ui.RoleTextField, label)
		if !found || !strings.Contains(strings.Join(field.DescribedBy, " "), "reads physical keys as English (US)") {
			t.Errorf("%s did not explain English (US) at startup", label)
		}
	}
	a.goTo(pageAccount)
	a.changed()
	tt.Frame()
	if help := a.accountKeyboardHelp(); !strings.Contains(help, "active on your computer") || strings.Contains(help, "English (US)") || !tt.HasText(help) {
		t.Fatalf("Account did not show the client layout instruction: %q", help)
	}
	completeAnswers(a)
	a.c.encryption, a.c.mok = "none", "skip"
	data, err := reviewBytes(a.c, a.machine.env.SecureBoot, a.session)
	if err != nil || !strings.Contains(string(data), `keyboard = "de:nodeadkeys"`) {
		t.Fatalf("German did not reach the installed recipe: %v", err)
	}
}

func TestKioskWithoutKeyboardSupervisor(t *testing.T) {
	t.Setenv(keyboardSocketEnv, "")
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.c.keyboard = "de"
	if err := a.startKeyboard(Options{Kiosk: true}); err != nil {
		t.Fatal(err)
	}
	if a.c.keyboard != "us" || a.kb.managed() || !strings.Contains(a.kb.notice, "cannot switch layouts") {
		t.Fatal("old media did not report its US layout before password entry")
	}
}
