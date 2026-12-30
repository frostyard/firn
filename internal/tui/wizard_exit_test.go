package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
)

func TestWizardCtrlCQuitsWithoutInterruptingTea(t *testing.T) {
	w := &wizard{theme: huh.ThemeBase16()}
	w.runPage = func(ctx context.Context, m *wizardPageModel) (tea.Model, error) {
		model, err := tea.NewProgram(ctrlCAfterInit{m}, tea.WithContext(ctx),
			tea.WithInput(nil), tea.WithoutRenderer()).Run()
		if err != nil {
			t.Errorf("Tea did not shut down normally: %v", err)
		}
		return model, err
	}
	// Run the actual wrapper and model, injecting the terminal key message.
	quit, err := w.page(t.Context(), w.welcomeForm())
	if !quit || err != nil {
		t.Fatalf("page stop = (%v, %v), want (true, nil)", quit, err)
	}
}

func TestWizardEscClearsFilterInsteadOfQuitting(t *testing.T) {
	w := &wizard{theme: huh.ThemeBase16()}
	form := huh.NewForm(huh.NewGroup(huh.NewSelect[string]().Options(
		huh.NewOption("First entry", "first"), huh.NewOption("Second entry", "second"),
	)))
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		// / enters filtering. The first Esc accepts that filter; the second
		// clears it. Neither must be sent to the form's global quit handler.
		esc := tea.KeyMsg{Type: tea.KeyEsc}
		pumpKeys(t, m, seq(typeKeys("/Second"), one(esc))...)
		if form.State != huh.StateNormal || strings.Contains(m.View(), "First entry") || !strings.Contains(m.View(), "Second entry") {
			t.Fatalf("first Esc did not accept the filter:\n%s", m.View())
		}
		pumpKeys(t, m, esc)
		if form.State != huh.StateNormal || !strings.Contains(m.View(), "First entry") {
			t.Fatalf("second Esc did not clear the filter:\n%s", m.View())
		}
		return m, nil
	}
	if quit, err := w.page(t.Context(), form); quit || err != nil {
		t.Fatalf("clearing the filter exited the form: (%v, %v)", quit, err)
	}
}

type ctrlCAfterInit struct{ *wizardPageModel }

func (m ctrlCAfterInit) Init() tea.Cmd {
	return tea.Sequence(m.wizardPageModel.Init(), func() tea.Msg {
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	}, tea.Quit) // bound failure on a form that ignores Ctrl+C
}
