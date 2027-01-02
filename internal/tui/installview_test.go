package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
	"github.com/frostyard/firn/internal/steps"
)

func TestFailureMessageWrapsToTerminalWidth(t *testing.T) {
	m := newInstallModel(nil, nil)
	m.width = 32
	m.result.Failed = true
	m.result.FailedStep = "bootc-install"
	m.result.ErrorCode = progress.CodeStepFailed
	m.result.ErrorMessage = "bootcimg: image ghcr.io/frostyard/snow:latest failed while pinging container registry: i/o timeout"
	m.finished = true

	for _, line := range strings.Split(m.finalView(), "\n") {
		if got := ansi.StringWidth(line); got > m.width-1 {
			t.Errorf("failure line width = %d, want <= %d: %q", got, m.width-1, line)
		}
	}
}

func TestBusyStoreFailureFits80x24(t *testing.T) {
	const width, height = 80, 24
	model, _ := newInstallModel(nil, nil).Update(tea.WindowSizeMsg{Width: width, Height: height})
	m := model.(installModel)
	store := "umount /var/lib/containers: still busy (podman, fd /storage/db.sql (deleted))"
	mapper := "close firn-root: still in use; remaining mounts: " + strings.Repeat("/var/lib/containers /dev/mapper/firn-root; ", 12)
	m, _ = apply(t, m, progress.Warning{Code: progress.CodeStoreUnmountFailed, Message: store})
	m, _ = apply(t, m, progress.Warning{Code: progress.CodeCleanupFailed, Message: mapper})
	msg := "reboot into the live installer before trying again: " + store + "\n" + mapper
	m, _ = apply(t, m, progress.Error{Step: "bootc-install", Code: progress.CodeStepFailed, Message: msg})

	view := m.View()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Errorf("failed view used %d rows; Bubble Tea drops rows from the top at %d", len(lines), height)
	}
	// Bubble Tea shows only the last height lines of an oversized frame.
	visible := ansi.Strip(strings.Join(lines[max(0, len(lines)-height):], "\n"))
	for _, want := range []string{"install failed", "Reboot into the live installer before trying again.", "press any key"} {
		if !strings.Contains(visible, want) {
			t.Errorf("80x24 failed view missing %q:\n%s", want, visible)
		}
	}
	if m.result.ErrorMessage != msg {
		t.Error("fitting the screen must not truncate the diagnostic returned to the CLI")
	}
}

// apply pushes one pipeline event through Update and returns the
// resulting model and command, as the running Program would.
func apply(t *testing.T, m installModel, e progress.Event) (installModel, tea.Cmd) {
	t.Helper()
	nm, cmd := m.Update(eventMsg{event: e})
	return nm.(installModel), cmd
}

func key(t *testing.T, m installModel, k tea.KeyType) (installModel, tea.Cmd) {
	t.Helper()
	nm, cmd := m.Update(tea.KeyMsg{Type: k})
	return nm.(installModel), cmd
}

// requireQuit asserts cmd resolves to tea.QuitMsg. Run with a timeout
// so a regression to a blocking channel read fails instead of hanging.
func requireQuit(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected quit command, got nil")
	}
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	select {
	case msg := <-got:
		if _, ok := msg.(tea.QuitMsg); !ok {
			t.Fatalf("expected tea.QuitMsg, got %T", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("command did not resolve to quit (blocked)")
	}
}

// requireNoQuit asserts cmd is not the quit command — either nil, or a
// command that resolves to something other than tea.QuitMsg. Used where
// the view must stay up (holding the final screen for acknowledgement).
func requireNoQuit(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	select {
	case msg := <-got:
		if _, ok := msg.(tea.QuitMsg); ok {
			t.Fatal("expected the view to hold, but it quit")
		}
	case <-time.After(2 * time.Second):
		// A blocking command (e.g. a re-armed channel read) is not a quit.
	}
}

func startedModel(t *testing.T) installModel {
	t.Helper()
	m := newInstallModel(nil, nil)
	m, _ = apply(t, m, progress.Start{Protocol: progress.Protocol, Firn: "test", Steps: []progress.Step{
		{Name: "fetch", Weight: 1},
		{Name: "write", Weight: 3},
	}})
	return m
}

// A quiet pipeline must still redraw the elapsed time, not the percentage.
func TestQuietInstallShowsElapsedTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch := make(chan progress.Event, 1)
		m, cmd := apply(t, newInstallModel(ch, nil), progress.Start{Steps: []progress.Step{
			{Name: "preflight", Weight: 1},
			{Name: "bootc-install", Weight: 4},
		}})
		ch <- progress.StepStart{Index: 1, Name: "bootc-install"}
		if cmd == nil {
			t.Fatal("start did not schedule any commands")
		}
		batch, ok := cmd().(tea.BatchMsg)
		if !ok || len(batch) != 2 {
			t.Fatal("start must schedule both a progress read and an independent clock tick")
		}
		next, _ := m.Update(batch[0]())
		m = next.(installModel)
		percentLine := strings.Split(m.View(), "\n")[2]
		if !strings.Contains(percentLine, "20%") {
			t.Fatalf("test expected 20%% progress, got %q", percentLine)
		}
		cmd = batch[1]
		for _, want := range []string{"1s elapsed", "2s elapsed"} {
			if cmd == nil {
				t.Fatal("elapsed clock stopped during a quiet step")
			}
			next, cmd = m.Update(cmd())
			m = next.(installModel)
			view := m.View()
			if !strings.Contains(view, "step 2/2: bootc-install") || !strings.Contains(view, want) {
				t.Fatalf("quiet step view missing the step or %q:\n%s", want, view)
			}
			if got := strings.Split(view, "\n")[2]; got != percentLine {
				t.Errorf("clock changed the progress line: %q, want %q", got, percentLine)
			}
		}
		if cmd == nil {
			t.Fatal("second tick did not schedule the next update")
		}
		m, _ = apply(t, m, progress.Done{OK: true})
		next, pending := m.Update(cmd())
		if view := next.View(); pending != nil || strings.Contains(view, "elapsed") {
			t.Fatalf("clock must stop on the held final screen:\n%s", view)
		}
	})
}

func TestLongStepActivityShowsRealProgress(t *testing.T) {
	m := newInstallModel(nil, nil)
	m, _ = apply(t, m, progress.Start{Steps: []progress.Step{
		{Name: "partition", Weight: 20}, {Name: "bootc-install", Weight: 55}, {Name: "flatpaks", Weight: 15},
	}})
	m, _ = apply(t, m, progress.StepStart{Index: 1, Name: "bootc-install"})
	m, _ = apply(t, m, progress.StepActivity{Index: 1, Message: "Writing the system to the disk."})
	next, _ := m.Update(elapsedTickMsg(m.started.Add(16 * time.Second)))
	m = next.(installModel)
	assert := func(want ...string) {
		t.Helper()
		view := m.View()
		for _, text := range want {
			if !strings.Contains(view, text) {
				t.Errorf("missing %q:\n%s", text, view)
			}
		}
		if strings.Contains(view, "%") {
			t.Errorf("view invented a percentage:\n%s", view)
		}
	}
	assert("Installing the system image", "Writing the system to the disk.", "This can take several minutes.", "16s elapsed in this step.")
	m, _ = apply(t, m, progress.StepStart{Index: 2, Name: "flatpaks"})
	m, _ = apply(t, m, progress.StepActivity{Index: 2, Message: "Getting org.kde.okular (app 3 of 22).", Completed: 2, Total: 22})
	m, _ = apply(t, m, progress.StepActivity{Index: 1, Message: "old activity"})
	assert("Installing apps", "Getting org.kde.okular (app 3 of 22).", "App downloads tried: 2 of 22")
}

func TestWeightsToPercent(t *testing.T) {
	m := startedModel(t)
	if f := m.overallFraction(); f != 0 {
		t.Fatalf("before any step: fraction = %v, want 0", f)
	}

	m, _ = apply(t, m, progress.StepStart{Index: 0, Name: "fetch"})
	if f := m.overallFraction(); f != 0 {
		t.Fatalf("at step 0 start: fraction = %v, want 0", f)
	}

	m, _ = apply(t, m, progress.StepProgress{Index: 0, Fraction: 0.5})
	if f := m.overallFraction(); math.Abs(f-0.125) > 1e-9 {
		t.Fatalf("step 0 half done: fraction = %v, want 0.125", f)
	}
	m, _ = apply(t, m, progress.StepProgress{Index: 0, Fraction: 0})
	if f := m.overallFraction(); f != 0 {
		t.Fatalf("explicit zero fraction = %v, want 0", f)
	}
	m, _ = apply(t, m, progress.StepProgress{Index: 0, Fraction: 0.5})

	m, _ = apply(t, m, progress.StepStart{Index: 1, Name: "write"})
	if f := m.overallFraction(); math.Abs(f-0.25) > 1e-9 {
		t.Fatalf("at step 1 start: fraction = %v, want 0.25", f)
	}

	// Bytes-based progress: 50/100 of a weight-3 step.
	m, _ = apply(t, m, progress.StepProgress{Index: 1, Bytes: 50, TotalBytes: 100})
	if f := m.overallFraction(); math.Abs(f-0.625) > 1e-9 {
		t.Fatalf("step 1 half done: fraction = %v, want 0.625", f)
	}

	view := m.View()
	if !strings.Contains(view, "62%") {
		t.Errorf("view should show 62%%, got:\n%s", view)
	}
	if !strings.Contains(view, "step 2/2: write") {
		t.Errorf("view should name the current step, got:\n%s", view)
	}

	// A stale StepProgress for a finished step must not move the bar.
	m, _ = apply(t, m, progress.StepProgress{Index: 0, Fraction: 1})
	if f := m.overallFraction(); math.Abs(f-0.625) > 1e-9 {
		t.Fatalf("stale step progress moved fraction to %v", f)
	}
}

func TestRecoveryKeyGateBlocksUntilKeypress(t *testing.T) {
	const theKey = "cbdefghijklnrtuvvutrnlkjihgfedbc"
	const grouped = "cbdefghi jklnrtuv vutrnlkj ihgfedbc"
	m := startedModel(t)
	acks := 0
	m.acknowledge = func() { acks++ }

	m, _ = apply(t, m, progress.RecoveryKey{Key: theKey})
	view := m.View()
	if !strings.Contains(view, grouped) || strings.Contains(view, theKey) {
		t.Fatal("expected only the grouped key on screen")
	}
	if !strings.Contains(view, "lowercase, without spaces") {
		t.Fatal("the screen does not tell the user how to type the key")
	}
	if !strings.Contains(view, "The installer clears the key from this screen after confirmation.") {
		t.Fatal("the screen does not explain that confirmation clears the key")
	}

	m, _ = key(t, m, tea.KeySpace)
	if acks != 0 || m.recoveryKey == "" {
		t.Fatal("a non-Enter key acknowledged the recovery key")
	}

	m, cmd := key(t, m, tea.KeyEnter)
	requireNoQuit(t, cmd)
	if acks != 1 || m.recoveryKey != "" || strings.Contains(m.View(), grouped) {
		t.Fatal("Enter did not acknowledge and clear the recovery key")
	}
	m, _ = key(t, m, tea.KeyEnter)
	if acks != 1 {
		t.Fatal("the recovery key was acknowledged twice")
	}
}

func TestCancelAtRecoveryKeyShowsPipelineCancellation(t *testing.T) {
	// Run the actual LUKS step through the pipeline and the terminal model
	// without running any disk tools or launching Bubble Tea on a TTY.
	l := &recipe.Loaded{Recipe: recipe.Recipe{Security: recipe.Security{Encryption: "tpm2-luks"}}}
	p := steps.Assemble(l)
	i := slices.IndexFunc(p.Steps, func(s pipeline.Step) bool { return s.Name == "luks-format" })
	if i < 0 {
		t.Fatal("missing LUKS format step")
	}
	p.Steps = p.Steps[i : i+1]
	lock := filepath.Join(t.TempDir(), "install.lock")

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ch := progress.NewChannel(4)
		ack := make(chan struct{})
		calls := 0
		env := &pipeline.Env{
			Recipe:          &l.Recipe,
			InstallLockPath: lock,
			Emitter:         progress.WaitForKeyAcknowledgement(ctx, ch, ack),
			Runner: runner.NewFake(func(context.Context, string, ...string) ([]byte, error) {
				calls++
				return nil, errors.New("disk tools must not run after cancellation")
			}, nil),
		}
		result := make(chan error, 1)
		go func() {
			defer ch.Close()
			result <- p.Run(ctx, env, false)
		}()

		m := newInstallModel(ch.Events(), cancel)
		m.acknowledge = func() { t.Fatal("cancellation acknowledged the key") }
		sawKey := false
		for ev := range ch.Events() {
			m, _ = apply(t, m, ev)
			if _, ok := ev.(progress.RecoveryKey); ok {
				sawKey = true
				var cmd tea.Cmd
				m, cmd = key(t, m, tea.KeyCtrlC)
				requireNoQuit(t, cmd)
				if m.recoveryKey == "" || !strings.Contains(m.View(), "Stop without saving the recovery key?") || ctx.Err() != nil {
					t.Fatal("Ctrl+C did not keep the key and ask before stopping")
				}
				m, cmd = key(t, m, tea.KeyEnter)
				requireNoQuit(t, cmd)
				if !m.confirmStop || ctx.Err() != nil {
					t.Fatal("Enter decided the stop question")
				}
				next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
				requireNoQuit(t, cmd)
				m = next.(installModel)
				if m.recoveryKey != "" || !strings.Contains(m.View(), "cleaning up") {
					t.Fatal("confirmed stop did not clear the key and wait for cleanup")
				}
				// A key arriving concurrently with cancellation must not re-open the screen.
				m, _ = apply(t, m, ev)
				if m.recoveryKey != "" {
					t.Fatal("key shown after cancellation")
				}
			}
		}
		if !sawKey {
			t.Fatal("did not reach the recovery-key screen")
		}
		if err := <-result; !errors.Is(err, context.Canceled) || calls != 0 {
			t.Fatalf("must cancel before any disk tool (got error %v, calls %d)", err, calls)
		}
		// If no terminal event arrived, the program will handle the closed stream.
		if !m.finished {
			final, _ := m.Update(channelClosedMsg{})
			m = final.(installModel)
		}
		if view := m.View(); !strings.Contains(view, "code: step_failed") ||
			!strings.Contains(view, "step luks-format: context canceled") ||
			strings.Contains(view, progress.CodeStreamTruncated) {
			t.Fatalf("final screen did not show the pipeline cancellation:\n%s", view)
		}
		_, cmd := key(t, m, tea.KeyEnter)
		requireQuit(t, cmd)
	})
}

func TestWarningsAndInfoTail(t *testing.T) {
	m := startedModel(t)
	m, _ = apply(t, m, progress.StepStart{Index: 0, Name: "fetch"})
	m, _ = apply(t, m, progress.Info{Message: "copying files"})
	m, _ = apply(t, m, progress.Warning{Code: progress.CodeNoTPM, Message: "no TPM found"})

	view := m.View()
	if !strings.Contains(view, "copying files") {
		t.Errorf("info line missing from view:\n%s", view)
	}
	if !strings.Contains(view, "warning [no_tpm]: no TPM found") {
		t.Errorf("warning line missing its stable code in view:\n%s", view)
	}

	m, _ = apply(t, m, progress.Warning{Code: progress.CodeFlatpakUnreachable, Message: "org.gnome.Foo"})
	view = m.View()
	if !strings.Contains(view, "warning [flatpak_unreachable]") || !strings.Contains(view, "Flatpak org.gnome.Foo") || !strings.Contains(view, "was not installed") {
		t.Errorf("flatpak warning is not intelligible or lost its stable code:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if got := ansi.StringWidth(line); got > m.width-1 {
			t.Errorf("running-view line width = %d, want <= %d: %q", got, m.width-1, line)
		}
	}

	// Tail scrolls: only the last tailLen lines survive.
	for i := 0; i < tailLen+3; i++ {
		m, _ = apply(t, m, progress.Info{Message: "filler"})
	}
	if len(m.tail) != tailLen {
		t.Fatalf("tail length = %d, want %d", len(m.tail), tailLen)
	}
	if strings.Contains(m.View(), "copying files") {
		t.Error("oldest line should have scrolled out of the tail")
	}
}

func TestErrorProducesFailedResult(t *testing.T) {
	m := startedModel(t)
	m, _ = apply(t, m, progress.StepStart{Index: 1, Name: "write"})
	m, cmd := apply(t, m, progress.Error{Step: "write", Code: "disk_full", Message: "no space left on device"})
	// The failure screen must NOT self-quit: the kiosk restarts firn on
	// exit, so an auto-quitting failure would bounce back to page 1 before
	// it could be read (the live bug this guards).
	requireNoQuit(t, cmd)
	if !m.finished {
		t.Fatal("Error should mark the view finished")
	}

	want := InstallResult{Failed: true, FailedStep: "write", ErrorCode: "disk_full", ErrorMessage: "no space left on device"}
	if m.result.Failed != want.Failed || m.result.FailedStep != want.FailedStep || m.result.ErrorCode != want.ErrorCode || m.result.ErrorMessage != want.ErrorMessage || m.result.Done {
		t.Fatalf("result = %+v, want %+v", m.result, want)
	}
	view := m.View()
	if !strings.Contains(view, "write") || !strings.Contains(view, "code: disk_full") || !strings.Contains(view, "no space left on device") {
		t.Errorf("failure view missing step, stable code, or message:\n%s", view)
	}
	// A keypress then dismisses it and quits.
	_, cmd = key(t, m, tea.KeyEnter)
	requireQuit(t, cmd)
}

func TestDoneShowsSummary(t *testing.T) {
	m := startedModel(t)
	m, _ = apply(t, m, progress.Summary{Items: []progress.SummaryItem{
		{Code: progress.CodeNoTPM, Detail: "recovery key required at boot"},
	}})
	m, cmd := apply(t, m, progress.Done{OK: true})
	// The success screen also holds until acknowledged.
	requireNoQuit(t, cmd)

	if !m.result.Done || m.result.Failed {
		t.Fatalf("result = %+v, want Done", m.result)
	}
	if len(m.result.Summary) != 1 || m.result.Summary[0].Code != progress.CodeNoTPM {
		t.Fatalf("summary not carried into result: %+v", m.result.Summary)
	}
	if !strings.Contains(m.View(), "recovery key required at boot") {
		t.Errorf("final view missing summary detail:\n%s", m.View())
	}
	_, cmd = key(t, m, tea.KeyEnter)
	requireQuit(t, cmd)
}

func TestFinalBootInstructions(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		mok                      bool
		terminal                 progress.Event
		encryption, layout, disk string
	}{
		{"enrollment with german passphrase", true, progress.Done{OK: true}, "luks-passphrase", "de", "3. At the disk unlock prompt, type your disk passphrase with German (DE) keys."},
		{"enrollment only", true, progress.Done{OK: true}, "none", "", ""},
		{"tpm without enrollment", false, progress.Done{OK: true}, "tpm2-luks", "", "1. The TPM normally unlocks the disk automatically."},
		{"passphrase without enrollment", false, progress.Done{OK: true}, "luks-passphrase", "", "1. At the disk unlock prompt, type your disk passphrase with US keys."},
		{"neither", false, progress.Done{OK: true}, "none", "", ""},
		{"failed enrollment", true, progress.Error{Step: "mok-stage", Code: progress.CodeStepFailed}, "luks-passphrase", "de", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := startedModel(t) // 80×24
			m.boot.Encryption, m.boot.UnlockLayout = tc.encryption, tc.layout
			if tc.mok {
				m, _ = apply(t, m, progress.StepStart{Index: 2, Name: "mok-stage"})
			}
			// A long summary can push the top of the Bubble Tea frame offscreen.
			items := make([]progress.SummaryItem, 30)
			for i := range items {
				items[i] = progress.SummaryItem{Code: progress.CodeGroupMissing, Detail: "optional group was not in the image"}
			}
			m, _ = apply(t, m, progress.Summary{Items: items})
			m, cmd := apply(t, m, tc.terminal)
			requireNoQuit(t, cmd)
			lines := strings.Split(strings.TrimSuffix(ansi.Strip(m.View()), "\n"), "\n")
			visible := strings.Join(strings.Fields(strings.Join(lines[max(0, len(lines)-m.height):], " ")), " ")
			nextBoot := "Restart the computer and boot from the installed disk."
			enroll := "1. If the blue MokManager screen counts down, press a key."
			if strings.Contains(visible, nextBoot) != m.result.Done {
				t.Errorf("unexpected restart guidance: %s", visible)
			}
			if m.result.Done && tc.mok {
				for _, want := range []string{enroll, "choose Enroll MOK right away if offered, not Continue boot", "2. To finish enrolling, choose Continue, then Yes", "English (US) keys, then choose Reboot", "For a request you did not expect, choose Continue boot."} {
					if !strings.Contains(visible, want) {
						t.Errorf("visible screen lacks %q: %s", want, visible)
					}
				}
			} else if strings.Contains(visible, enroll) {
				t.Errorf("unexpected MokManager guidance: %s", visible)
			}
			if tc.disk != "" && !strings.Contains(visible, tc.disk) {
				t.Errorf("visible screen lacks %q: %s", tc.disk, visible)
			}
			if tc.disk == "" && (strings.Contains(visible, "disk passphrase") || strings.Contains(visible, "TPM")) {
				t.Errorf("unexpected disk unlock guidance: %s", visible)
			}
			if m.result.Done {
				if !strings.Contains(visible, "Press Enter to exit the installer (this does not restart the computer).") {
					t.Errorf("visible screen lacks a clear exit prompt: %s", visible)
				}
				_, cmd = key(t, m, tea.KeySpace)
				requireNoQuit(t, cmd)
			}
			_, cmd = key(t, m, tea.KeyEnter)
			requireQuit(t, cmd)
		})
	}
}

func TestSuccessKeepsAppWarningsVisibleAndScrollsDetails(t *testing.T) {
	m := startedModel(t) // 80×24
	m.boot.Encryption, m.boot.UnlockLayout = "luks-passphrase", "de"
	m, _ = apply(t, m, progress.StepStart{Index: 2, Name: "mok-stage"})
	for _, app := range []string{"org.gnome.Calendar", "org.gnome.Characters", "org.gnome.Contacts", "org.gnome.Maps", "org.gnome.Music"} {
		m, _ = apply(t, m, progress.Warning{Code: progress.CodeFlatpakUnreachable, Message: app})
	}
	items := make([]progress.SummaryItem, 30)
	for i := range items {
		items[i] = progress.SummaryItem{Code: progress.CodeGroupMissing, Detail: fmt.Sprintf("optional group %d", i)}
	}
	m, _ = apply(t, m, progress.Summary{Items: items})
	m, _ = apply(t, m, progress.Done{OK: true})
	check := func(m installModel, wants ...string) {
		t.Helper()
		view := ansi.Strip(m.View())
		if lines := len(strings.Split(view, "\n")); lines > m.height {
			t.Errorf("frame is %d lines, terminal height %d:\n%s", lines, m.height, view)
		}
		for _, want := range append(wants, "install complete", "First restart:", "German (DE) keys", "Press Enter to exit the installer") {
			if !strings.Contains(view, want) {
				t.Errorf("missing %q from screen:\n%s", want, view)
			}
		}
	}
	check(m, "org.gnome.Calendar", "org.gnome.Music", "Up/Down or PgUp/PgDn")
	m, cmd := key(t, m, tea.KeyPgDown)
	requireNoQuit(t, cmd)
	check(m, "optional group")
	m, cmd = key(t, m, tea.KeyEnd)
	requireNoQuit(t, cmd)
	check(m, "snosi-secure-boot-key.cer", "fingerprint in View key 0")
	m, cmd = key(t, m, tea.KeyHome)
	requireNoQuit(t, cmd)
	check(m, "org.gnome.Calendar")
	_, cmd = key(t, m, tea.KeyEnter)
	requireQuit(t, cmd)
}

func TestFailureShowsSummaryAndRecentWarnings(t *testing.T) {
	m := startedModel(t)
	m, _ = apply(t, m, progress.Info{Message: "ordinary narration"})
	m, _ = apply(t, m, progress.Warning{Code: progress.CodeCleanupFailed, Message: "cleanup target: device busy"})
	m, _ = apply(t, m, progress.Summary{Items: []progress.SummaryItem{
		{Code: progress.CodeFlatpakUnreachable, Detail: "org.gnome.Foo"},
	}})
	m, _ = apply(t, m, progress.Error{Step: "configure", Code: progress.CodeStepFailed, Message: "configuration failed"})

	view := m.finalView()
	for _, want := range []string{
		"recent warnings",
		"warning [cleanup_failed]: cleanup target: device busy",
		"flatpak_unreachable: org.gnome.Foo",
		"code: step_failed",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("failure view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "ordinary narration") {
		t.Errorf("failure view should show warnings, not stale info narration:\n%s", view)
	}
}

func TestCtrlCCancelsAndWaits(t *testing.T) {
	calls := 0
	m := newInstallModel(nil, func() { calls++ })
	m, _ = apply(t, m, progress.Start{Steps: []progress.Step{{Name: "fetch", Weight: 1}}})
	m, _ = apply(t, m, progress.StepStart{Index: 0, Name: "fetch"})

	m, cmd := key(t, m, tea.KeyCtrlC)
	if calls != 1 {
		t.Fatalf("cancel called %d times, want 1", calls)
	}
	if cmd != nil {
		t.Fatal("ctrl+c must not quit while the pipeline is running")
	}
	if !strings.Contains(m.View(), "cleaning up") {
		t.Errorf("cancel view missing cleaning-up notice:\n%s", m.View())
	}

	// A second ctrl+c stays patient and does not re-cancel.
	m, cmd = key(t, m, tea.KeyCtrlC)
	if calls != 1 || cmd != nil {
		t.Fatalf("second ctrl+c: calls = %d, quit = %v", calls, cmd != nil)
	}

	// The pipeline's terminal event lands the final screen (which then
	// holds for acknowledgement).
	m, cmd = apply(t, m, progress.Error{Step: "fetch", Code: "canceled", Message: "context canceled"})
	requireNoQuit(t, cmd)
	if !m.result.Failed {
		t.Fatalf("result = %+v, want Failed after canceled install", m.result)
	}
	// A keypress dismisses the screen and quits.
	_, cmd = key(t, m, tea.KeyEnter)
	requireQuit(t, cmd)
}

func TestChannelCloseWithoutTerminalEventHolds(t *testing.T) {
	m := startedModel(t)
	const theKey = "cbdefghijklnrtuvvutrnlkjihgfedbc"
	m, _ = apply(t, m, progress.RecoveryKey{Key: theKey})
	m.acknowledge = func() { t.Fatal("a closed stream acknowledged the key") }
	nm, cmd := m.Update(channelClosedMsg{})
	m = nm.(installModel)
	// A producer disappearing with no terminal event is a stream failure, not
	// user cancellation, and the failure screen still holds for acknowledgement.
	requireNoQuit(t, cmd)
	if !m.finished || m.recoveryKey != "" {
		t.Fatal("channel close should finish the view and clear the key")
	}
	if m.result.Done || !m.result.Failed || m.result.ErrorCode != progress.CodeStreamTruncated {
		t.Fatalf("result = %+v, want stream_truncated failure", m.result)
	}
	if view := m.View(); !strings.Contains(view, "install failed") || !strings.Contains(view, progress.CodeStreamTruncated) {
		t.Fatalf("truncated stream failure not rendered:\n%s", view)
	}
	_, cmd = key(t, m, tea.KeyEnter)
	requireQuit(t, cmd)
}

func TestEventLoopRearmsChannelRead(t *testing.T) {
	ch := make(chan progress.Event, 1)
	m := newInstallModel(ch, nil)

	// Init arms the first read; a delivered event yields an eventMsg.
	ch <- progress.Info{Message: "hello"}
	msg := m.Init()()
	em, ok := msg.(eventMsg)
	if !ok {
		t.Fatalf("Init cmd returned %T, want eventMsg", msg)
	}
	nm, cmd := m.Update(em)
	if _, ok := nm.(installModel); !ok {
		t.Fatalf("Update returned %T, want installModel", nm)
	}
	if cmd == nil {
		t.Fatal("non-terminal event must re-arm the channel read")
	}

	// Closing the channel turns the armed read into channelClosedMsg.
	close(ch)
	if _, ok := cmd().(channelClosedMsg); !ok {
		t.Fatal("closed channel should produce channelClosedMsg")
	}
}

// A run that could not take the install lock starts no step: the final view
// must say so instead of "install failed", and keep the stable code
// (progress protocol, install_in_progress).
func TestInstallInProgressSaysNothingWasTouched(t *testing.T) {
	m := startedModel(t)
	m, _ = apply(t, m, progress.Error{
		Code:    progress.CodeInstallInProgress,
		Message: "another installation is already running on this machine (it holds /run/firn/install.lock); no disk was touched: wait for it to finish, then try again",
	})
	view := m.View()
	if !strings.Contains(view, "install not started") {
		t.Errorf("view must head install_in_progress with \"install not started\":\n%s", view)
	}
	if strings.Contains(view, "install failed") {
		t.Errorf("a held lock is not a failed install:\n%s", view)
	}
	hint := "Another installation is already running on this machine. This install did not start and no disk was touched. Wait for the other install to finish, then try again."
	// The sentence wraps to the terminal width; compare unwrapped text.
	if flat := strings.Join(strings.Fields(ansi.Strip(view)), " "); !strings.Contains(flat, hint) {
		t.Errorf("view must carry the clear sentence:\n%s", view)
	}
	// The message wraps, so the lock path is matched without its wrapping.
	for _, want := range []string{"code: " + progress.CodeInstallInProgress, "install.lock"} {
		if !strings.Contains(view, want) {
			t.Errorf("view must contain %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "step: ") {
		t.Errorf("no step ran, so the view must show no step line:\n%s", view)
	}
}

func TestReleaseFailureOffersWizardRestartAt80x24(t *testing.T) {
	m := newInstallModel(nil, nil)
	m, _ = apply(t, m, progress.Error{Step: "release-disk", Code: progress.CodeDiskReleaseBlocked,
		Message: "could not unmount /mnt/old: " + strings.Repeat("still busy; ", 240)})
	view := ansi.Strip(m.View())
	if strings.Count(view, "\n") > 24 || !strings.Contains(view, "press r to restart the wizard") {
		t.Fatalf("release failure doesn't show an honest restart prompt in 80x24:\n%s", view)
	}
	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if !res.(installModel).result.RetryDisk {
		t.Fatal("r did not request a wizard restart")
	}
	requireQuit(t, cmd)
}
