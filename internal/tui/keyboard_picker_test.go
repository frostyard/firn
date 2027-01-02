package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/frostyard/firn/internal/consolewifi"
)

func TestRemoteKeyboardKeepsTypedCodeOnEnter(t *testing.T) {
	for _, code := range []string{"ge", "custom:lab"} {
		t.Run(code, func(t *testing.T) {
			w := &wizard{theme: huh.ThemeBase16(), c: baseChoices(bootcEntry()), keyboard: consoleKeyboard{remote: true}}
			w.c.keyboard = "us"
			w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
				pumpKeys(t, m, seq(one(keyEnter), one(tea.KeyMsg{Type: tea.KeyEnd}),
					one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys(code), one(keyEnter))...)
				if m.form.State != huh.StateCompleted {
					t.Fatalf("did not accept the typed code: %s", m.View())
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
			if got := r.System.Keyboard; got != code {
				t.Fatalf("recipe keyboard = %q, want typed code %q", got, code)
			}
		})
	}
}

func TestConsoleKeyboardFilterLabels(t *testing.T) {
	for _, tc := range []struct{ query, first string }{
		{"german", "de"}, {"de", "de"}, {"french", "fr"}, {"fr", "fr"}, {"us intl", "us:intl"},
		{"international", "us:intl"}, {"us, international", "us:intl"},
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
