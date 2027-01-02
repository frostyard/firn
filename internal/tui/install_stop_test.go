package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/frostyard/firn/internal/progress"
)

func TestExternalStopAtKeyCanBeDeclinedThenConfirmed(t *testing.T) {
	cancelled, acknowledged := 0, 0
	m := newInstallModel(nil, func() { cancelled++ })
	m.acknowledge = func() { acknowledged++ }
	m, _ = apply(t, m, progress.StepStart{Index: 0, Name: "luks-format"})
	m, _ = apply(t, m, progress.RecoveryKey{Key: "cbdefghijklnrtuvvutrnlkjihgfedbc"})
	// Set this independently of the renderer's grouping implementation.
	const grouped = "cbdefghi jklnrtuv vutrnlkj ihgfedbc"
	for i := 0; i < 2; i++ {
		next, cmd := m.Update(stopInstallMsg{})
		requireNoQuit(t, cmd)
		m = next.(installModel)
		if !strings.Contains(m.View(), "Stop without saving the recovery key?") ||
			!strings.Contains(m.View(), grouped) || cancelled != 0 {
			t.Fatalf("external request hid the key or stopped without asking: %s", m.View())
		}
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	requireNoQuit(t, cmd)
	m = next.(installModel)
	if !strings.Contains(m.View(), "I have saved it") || m.exitAfterStop || m.recoveryKey == "" {
		t.Fatal("declining the stop did not return to the key")
	}
	next, _ = m.Update(stopInstallMsg{})
	m = next.(installModel)
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	requireNoQuit(t, cmd)
	m = next.(installModel)
	if cancelled != 1 || acknowledged != 0 || m.recoveryKey != "" || !strings.Contains(m.View(), "cleaning up") {
		t.Fatal("confirming the stop did not cancel and wait for cleanup")
	}
	m, cmd = apply(t, m, progress.Error{Code: progress.CodeStepFailed, Message: "context canceled"})
	requireQuit(t, cmd)
	if m.result.StoppedEarly || strings.Contains(m.View(), grouped) || !strings.Contains(m.View(), "Closing the installer.") {
		t.Fatal("stop after writes was classified as early, leaked the key, or lacked the closing hint")
	}
}

func TestSystemStopDismissesCompletedOutcomeWithoutCanceling(t *testing.T) {
	m := newInstallModel(nil, func() { t.Error("canceled an already completed pipeline") })
	items := make([]progress.SummaryItem, 30) // more than the 24-row screen can show
	for i := range items {
		items[i] = progress.SummaryItem{Code: progress.CodeGroupMissing, Detail: "optional group was not in the image"}
	}
	m, _ = apply(t, m, progress.Summary{Items: items})
	m, cmd := apply(t, m, progress.Done{OK: true})
	requireNoQuit(t, cmd)
	const scrollHint = "to scroll warnings and details"
	if view := m.View(); !strings.Contains(view, scrollHint) {
		t.Fatalf("test requires details that overflow the screen:\n%s", view)
	}

	next, cmd := m.Update(stopInstallMsg{})
	requireQuit(t, cmd)
	got := next.(installModel)
	if !got.result.Done || got.result.StoppedEarly {
		t.Fatalf("stop changed the completed result: %+v", got.result)
	}
	view := got.View()
	if !strings.Contains(view, "Closing the installer.") {
		t.Errorf("success after system stop lacks the closing notice:\n%s", view)
	}
	for _, hint := range []string{"Press Enter to exit the installer", scrollHint} {
		if strings.Contains(view, hint) {
			t.Errorf("success after system stop still offers %q:\n%s", hint, view)
		}
	}
}

func TestKeyboardStopBeforeWritesExitsAfterPreflightUnwinds(t *testing.T) {
	for _, tc := range []struct {
		step string
		idx  int
		quit bool
	}{
		{step: "preflight-image", idx: 0, quit: true},
		{step: "release-disk", idx: 1},
	} {
		t.Run(tc.step, func(t *testing.T) {
			cancelled := false
			m := newInstallModel(nil, func() { cancelled = true })
			m.preflight = 1
			m, _ = apply(t, m, progress.StepStart{Index: tc.idx, Name: tc.step})
			m, cmd := key(t, m, tea.KeyCtrlC)
			requireNoQuit(t, cmd)
			if !cancelled {
				t.Fatal("Ctrl+C did not request cancellation")
			}
			m, cmd = apply(t, m, progress.Error{Code: progress.CodeStepFailed, Message: "context canceled"})
			if tc.quit {
				requireQuit(t, cmd)
				if view := m.View(); view != "" {
					t.Fatalf("early stop should leave the terminal clear for the restart hint, got %q", view)
				}
			} else {
				requireNoQuit(t, cmd)
			}
			if m.result.StoppedEarly != tc.quit {
				t.Fatalf("StoppedEarly = %v, want %v", m.result.StoppedEarly, tc.quit)
			}
		})
	}
}
