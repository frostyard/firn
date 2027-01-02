package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/frostyard/firn/internal/consolewifi"
)

func TestTerminalKeyboardSuggestionsWriteCodes(t *testing.T) {
	for _, tc := range []struct {
		name, input, completion, spec string
	}{
		{"german name", "german", "german [de]", "de"},
		{"german code", "de", "de — German", "de"},
		{"french name", "french", "french [fr]", "fr"},
		{"french code", "fr", "fr — French", "fr"},
		{"us international with spaces", "us intl", "us intl — English (US, international)", "us:intl"},
		{"unlisted code", "de:T3:pc105", "", "de:T3:pc105"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &wizard{theme: huh.ThemeBase16(), c: baseChoices(bootcEntry()), keyboard: consoleKeyboard{remote: true}}
			w.c.keyboard = "us"
			w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
				pumpKeys(t, m, seq(one(keyEnter), one(tea.KeyMsg{Type: tea.KeyEnd}), one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys(tc.input))...)
				if tc.completion != "" {
					pumpKeys(t, m, tea.KeyMsg{Type: tea.KeyCtrlE})
					if w.keyboardChoice != tc.completion {
						t.Fatalf("first completion = %q, want %q", w.keyboardChoice, tc.completion)
					}
				}
				pumpKeys(t, m, keyEnter)
				if m.form.State != huh.StateCompleted {
					t.Fatalf("did not accept the keyboard: %s", m.View())
				}
				return m, nil
			}
			if quit, err := w.welcomePage(t.Context()); quit || err != nil {
				t.Fatalf("Welcome = quit:%t err:%v", quit, err)
			}
			r, err := assembleRecipe(w.c, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if got := r.System.Keyboard; got != tc.spec {
				t.Fatalf("recipe keyboard = %q, want %q", got, tc.spec)
			}
		})
	}
}

func TestConsoleKeyboardFilterLabels(t *testing.T) {
	for _, tc := range []struct{ query, first string }{
		{"german", "de"}, {"de", "de"}, {"french", "fr"}, {"fr", "fr"}, {"us intl", "us:intl"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			// Huh's select filter compares a case-insensitive literal substring.
			for _, layout := range consolewifi.Layouts() {
				if strings.Contains(strings.ToLower(consoleKeyboardLabel(layout)), tc.query) {
					if layout.Spec != tc.first {
						t.Errorf("first match = %q, want %q", layout.Spec, tc.first)
					}
					return
				}
			}
			t.Errorf("no match for %q", tc.query)
		})
	}
}
