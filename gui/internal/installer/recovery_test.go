package installer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
)

func clickRecovery(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
}

// Verify using only focus and keyboard events, as a user would from a saved
// copy. The group numbers (not the answers) come from the prompt.
func verifyFromCopy(t *testing.T, a *app, tt *ui.Tester, copy string) {
	t.Helper()
	for i, n := range a.keySave.groups {
		label := fmt.Sprintf("Group %d of 4, hidden input", n)
		if focus := focusedName(tt); focus != label || n < 1 || n > 4 {
			t.Fatalf("focus before answer %d = %q, want %q", i+1, focus, label)
		}
		input, ok := tt.AccessByRole(ui.RoleTextField, label)
		if !ok || !input.Password {
			t.Fatalf("%s is not an accessible masked input", label)
		}
		tt.Type(copy[(n-1)*8 : n*8])
		filled, ok := tt.AccessByRole(ui.RoleTextField, label+", entry present")
		if !ok || !filled.Focused || !filled.Password || filled.Value != "" {
			t.Fatal("typing did not update the focused input's protected status")
		}
		assertKeyHidden(t, tt)
		tt.Key(0, ui.KeyEnter)
	}
}

func assertKeyHidden(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for _, n := range tt.AccessAll() {
		if tellsKey(n.Name) || tellsKey(n.Value) || tellsKey(n.Description) || n.Name == "Recovery key QR code" {
			t.Fatal("a key part or QR is exposed in the accessibility tree")
		}
	}
	for _, text := range tt.Texts() {
		if tellsKey(text) {
			t.Fatal("key text still visible")
		}
	}
}

func TestRecoveryCheckHidesTheKeyAndRequiresTwoMatchingGroups(t *testing.T) {
	a, tt := keyDialog(t)
	ack := make(chan struct{})
	a.keyAck = ack
	clickRecovery(t, tt, showRecoveryQR)
	if _, ok := tt.AccessByRole(ui.RoleImage, "Recovery key QR code"); !ok || a.keySave.qr == nil {
		t.Fatal("no accessible QR image")
	}
	if len(tt.OpenedURLs()) != 0 || tt.Clipboard() != "" {
		t.Fatal("QR opened a URL or used the clipboard")
	}
	tt.Key(0, ui.KeyTab)
	if got := focusedName(tt); got != checkRecovery {
		t.Fatalf("QR controls not keyboard reachable: %q", got)
	}
	tt.Key(0, ui.KeyEnter)
	pair := a.keySave.groups
	if pair[0] < 1 || pair[1] > 4 || pair[0] >= pair[1] || a.keySave.qr != nil {
		t.Fatalf("invalid group selection %v or retained QR", pair)
	}
	assertKeyHidden(t, tt)
	tt.Key(0, ui.KeyEscape)
	assertKeyHidden(t, tt)
	if !a.keyPending() || !tt.HasText("Check your saved copy") {
		t.Fatal("Escape changed or bypassed the check")
	}

	n := pair[0]
	tt.SetClipboard(testRecoveryKey[(n-1)*8 : n*8])
	tt.Key(ui.Ctrl, ui.KeyV)
	if a.keySave.answers[0] != "" {
		t.Fatal("pasted group was accepted")
	}
	tt.SetClipboard("untouched")
	tt.Type(testRecoveryKey[(n-1)*8 : n*8])
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Key(ui.Ctrl, ui.KeyX)
	if tt.Clipboard() != "untouched" {
		t.Fatal("the typed answer was copied or cut to the clipboard")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Type(strings.Repeat("q", 8))
	tt.Key(0, ui.KeyEnter)
	if !a.keySave.mismatch || a.keySave.answers != [2]string{} || !tt.HasText("The groups do not match.") {
		t.Fatal("wrong entry did not report the mismatch and clear both inputs")
	}
	mustHoldRecovery(t, ack)
	assertKeyHidden(t, tt)
	for _, n := range pair {
		if _, ok := tt.AccessByRole(ui.RoleTextField, fmt.Sprintf("Group %d of 4, hidden input", n)); !ok {
			t.Fatal("mismatch left a stale entry-present status")
		}
	}
	clickRecovery(t, tt, backToKey)
	if focusedName(tt) != keyPanelName(4) {
		t.Fatalf("return to key focused %q", focusedName(tt))
	}
	mustHoldRecovery(t, ack)
	clickRecovery(t, tt, checkRecovery)
	if a.keySave.groups != pair || a.keySave.mismatch || a.keySave.answers != [2]string{} {
		t.Fatal("Back reset the challenge or retained its inputs")
	}
	verifyFromCopy(t, a, tt, testRecoveryKey)
	select {
	case <-ack:
	default:
		t.Fatal("correct groups did not release the wait")
	}
	if a.keyPending() || a.keySave.answers != [2]string{} {
		t.Fatal("successful check retained recovery material")
	}
	assertKeyHidden(t, tt)
}

func TestRecoveryNavigationAnnouncesPageAndOrderedSteps(t *testing.T) {
	a, tt := keyDialog(t)
	want := func(title, steps string) {
		t.Helper()
		if n, ok := tt.AccessByRole(ui.RoleHeading, title); !ok || n.Level != 1 {
			t.Errorf("%q is not a level-one heading", title)
		}
		if _, ok := tt.AccessByRole(ui.RoleText, steps); !ok {
			t.Errorf("missing ordered recovery steps %q", steps)
		}
		for _, n := range tt.AccessAll() {
			if strings.HasPrefix(n.Name, "1  Save key") || strings.HasPrefix(n.Name, "2  Check your copy") {
				t.Error("separate step badges can be read out of order")
			}
		}
	}
	const save = "Step 1: Save key (current). Step 2: Check your copy. Install paused."
	const check = "Step 1: Save key. Step 2: Check your copy (current). Install paused."
	want("Save your recovery key", save)
	tt.Announcements() // the pause itself is tested in TestRecoveryKeyIsNotReadByItself

	clickRecovery(t, tt, showRecoveryQR)
	want("Scan to save the key", save)
	wantAnnouncements(t, tt, "Scan to save the key. Use a private offline scanner. The QR code contains the full key, not a website. You will type the key at boot, not scan it.")
	clickRecovery(t, tt, checkRecovery)
	want("Check your saved copy", check)
	wantAnnouncements(t, tt, "Check your saved copy. The key is hidden. From your copy, type the two groups below in lowercase. If you saved one line, count eight letters per group from the start.")
	tt.Type(testRecoveryKey[:8])
	a.changed()
	wantAnnouncements(t, tt)
	assertKeyHidden(t, tt)

	clickRecovery(t, tt, backToKey)
	want("Save your recovery key", save)
	wantAnnouncements(t, tt, "Save your recovery key. If automatic unlock fails, enter this key at the disk unlock prompt. Keep your copy somewhere you can reach without this computer.")
	clickRecovery(t, tt, usbSave)
	want("Save to a separate USB drive", save)
	wantAnnouncements(t, tt, "Save to a separate USB drive. The installer writes a plain-text key file and reads it back. Keep the drive private; anyone with the file can use the key. No USB drive is available in the demo.")
	a.changed()
	wantAnnouncements(t, tt)
	assertKeyHidden(t, tt)
}

func mustHoldRecovery(t *testing.T, ack <-chan struct{}) {
	t.Helper()
	select {
	case <-ack:
		t.Fatal("unchecked copy released the pipeline")
	default:
	}
}

type testRecoveryUSB struct {
	volume usbVolume
	saved  chan error
}

func (u testRecoveryUSB) volumes(context.Context, recoveryTarget) ([]usbVolume, error) {
	return []usbVolume{u.volume}, nil
}

func (u testRecoveryUSB) save(ctx context.Context, _ recoveryTarget, v usbVolume, key string) error {
	if v != u.volume || key != testRecoveryKey {
		return errors.New("wrong export request")
	}
	select {
	case err := <-u.saved:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRecoveryUSBFailureMessage(t *testing.T) {
	const warning = " The drive may already hold the key. Keep the drive safe or delete firn-recovery-key.txt."
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errUSBExists, "firn-recovery-key.txt already exists. It was not replaced. Try a different drive."},
		{errUSBIdentity, "Could not verify that USB drive. Plug it in again and scan, or use another way to save the key."},
		{errUSBWriteProtected, "The USB drive is write-protected. Try a different drive or another way to save the key."},
		{errUSBFull, "The USB drive is full. Try a different drive or another way to save the key."},
		{errors.New(testRecoveryKey), "Could not save and check the file. Try a different drive or another way to save the key."},
	} {
		if got := recoveryUSBFailure(tc.err); got != tc.want {
			t.Errorf("message = %q, want %q", got, tc.want)
		}
		if !errors.Is(tc.err, errUSBExists) && !errors.Is(tc.err, errUSBIdentity) {
			if got, want := recoveryUSBFailure(errors.Join(tc.err, errUSBKeyMayRemain)), tc.want+warning; got != want {
				t.Errorf("message after writing = %q, want %q", got, want)
			}
		}
	}
}

func TestRecoveryUSBOnlyContinuesAfterVerifiedCopy(t *testing.T) {
	a, q := newTestApp(t, Options{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.keyCtx = ctx
	a.page, a.inst.phase = pageInstall, phaseRunning
	a.inst.apply(progress.RecoveryKey{Key: testRecoveryKey})
	u := testRecoveryUSB{volume: usbVolume{path: "/dev/sdb1", label: "Backup"}, saved: make(chan error, 1)}
	a.keyUSB = u
	ack := make(chan struct{})
	a.keyAck = ack
	tt := ui.NewTester(a.view, 800, 600)
	t.Cleanup(tt.Close)
	tt.UseScreenReader()
	finishIO := func() {
		t.Helper()
		select {
		case <-a.keyUSBDone:
		case <-time.After(5 * time.Second):
			t.Fatal("USB worker did not finish")
		}
		q.drain()
		tt.Frame()
	}
	clickRecovery(t, tt, usbSave)
	finishIO()
	if !tt.HasText("The installer writes a plain-text key file and reads it back. Keep the drive private; anyone with the file can use the key.") {
		t.Fatal("USB page does not explain that the key is saved in plain text")
	}
	assertKeyHidden(t, tt)
	for i := 0; i < 4 && focusedName(tt) != u.volume.title(); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if got := focusedName(tt); got != u.volume.title() {
		t.Fatalf("USB choice not reachable by Tab, focus on %q", got)
	}
	tt.Key(0, ui.KeyEnter)
	assertKeyHidden(t, tt)
	if !a.keySave.busy {
		t.Fatal("no save in progress")
	}
	mustHoldRecovery(t, ack)
	tt.Announcements() // discard the saving status before the failure
	u.saved <- errors.Join(errUSBFull, errUSBKeyMayRemain)
	finishIO()
	const message = "The USB drive is full. Try a different drive or another way to save the key. The drive may already hold the key. Keep the drive safe or delete firn-recovery-key.txt."
	if !tt.HasText(message) {
		t.Fatal("no USB failure message with the key warning")
	}
	wantAnnouncements(t, tt, message)
	assertKeyHidden(t, tt)
	if _, ok := tt.AccessByRole(ui.RoleButton, continueRecovery); ok || a.keySave.step != recoveryPickUSB {
		t.Fatal("failed write or read-back allows continuing")
	}
	mustHoldRecovery(t, ack)

	clickRecovery(t, tt, "Scan again")
	finishIO()
	clickRecovery(t, tt, u.volume.title())
	tt.Announcements() // discard the saving status before the read-back result
	u.saved <- nil
	finishIO()
	wantAnnouncements(t, tt, "USB copy checked. The installer read back firn-recovery-key.txt and it matched. You can remove the drive now. Keep it somewhere safe.")
	wantAnnouncements(t, tt) // do not repeat on redraw
	assertKeyHidden(t, tt)
	if n, ok := tt.AccessByRole(ui.RoleHeading, "USB copy checked"); !ok || n.Level != 1 {
		t.Fatal("no USB success heading")
	}
	mustHoldRecovery(t, ack)
	tt.Key(0, ui.KeyTab)
	if got := focusedName(tt); got != continueRecovery {
		t.Fatalf("USB success can't continue by keyboard, focus on %q", got)
	}
	tt.Key(0, ui.KeyEnter)
	select {
	case <-ack:
	default:
		t.Fatal("USB read-back success did not release the wait")
	}
	if a.keyPending() || a.keySave.answers != [2]string{} {
		t.Fatal("USB success retained recovery material")
	}
}

func TestCanceledUSBResultCannotReleaseRecoveryWait(t *testing.T) {
	a, q := newTestApp(t, Options{})
	a.keyCtx, a.cancelInstall = context.WithCancel(t.Context())
	defer a.cancelInstall()
	a.inst.recoveryKey = testRecoveryKey
	a.inst.phase = phaseRunning
	a.keySave.step = recoveryPickUSB
	ack := make(chan struct{})
	a.keyAck = ack
	a.runRecoveryUSB(func(context.Context) func() {
		return func() { t.Error("applied late USB result after cancellation") }
	})
	a.cancel()
	<-a.keyUSBDone
	q.drain()
	mustHoldRecovery(t, ack)
}
