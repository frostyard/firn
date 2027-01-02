package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"

	"github.com/frostyard/firn/internal/consolewifi"
)

func TestTerminalKeyboardSuggestionsWriteCodes(t *testing.T) {
	for _, tc := range []struct {
		name, input, completion, spec string
		next                          bool
	}{
		{"unchanged default", "", "", "us", false},
		{"german name", "german", "german [de]", "de", false},
		{"german prefix", "ger", "german [de]", "de", false},
		{"german near-exact prefix", "germa", "german [de]", "de", false},
		{"german alternate", "ger", "german (no dead keys) [de:nodeadkeys]", "de:nodeadkeys", true},
		{"german code", "de", "de — German", "de", false},
		{"french name", "french", "french [fr]", "fr", false},
		{"french prefix", "fren", "french [fr]", "fr", false},
		{"french code", "fr", "fr — French", "fr", false},
		{"english prefix", "engl", "english (US) [us]", "us", false},
		{"english name", "english", "english (US) [us]", "us", false},
		{"portuguese prefix", "portu", "portuguese [pt]", "pt", false},
		{"us international with spaces", "us intl", "us intl — English (US, international)", "us:intl", false},
		{"unlisted code", "de:T3:pc105", "", "de:T3:pc105", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &wizard{theme: huh.ThemeBase16(), c: baseChoices(bootcEntry()), keyboard: consoleKeyboard{remote: true}}
			w.c.keyboard = "us"
			w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
				pumpKeys(t, m, seq(one(keyEnter), typeKeys(tc.input))...)
				if tc.next {
					pumpKeys(t, m, tea.KeyMsg{Type: tea.KeyDown})
				}
				if tc.completion != "" && !strings.Contains(strings.ToLower(ansi.Strip(m.View())), strings.ToLower(tc.completion)) {
					t.Fatalf("did not show completion %q: %s", tc.completion, m.View())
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

func TestRemoteKeyboardRejectsMistypedName(t *testing.T) {
	w := &wizard{theme: huh.ThemeBase16(), c: baseChoices(bootcEntry()), keyboard: consoleKeyboard{remote: true}}
	w.c.keyboard = "us"
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		pumpKeys(t, m, seq(one(keyEnter), typeKeys("geerman"), one(keyEnter))...)
		if m.form.State != huh.StateNormal || !strings.Contains(m.View(), "choose a keyboard suggestion") {
			t.Fatalf("the misspelled name was not refused: %s", m.View())
		}
		pumpKeys(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
		return m, nil
	}
	if quit, err := w.welcomePage(t.Context()); !quit || err != nil || w.c.keyboard != "us" {
		t.Fatalf("Welcome = quit:%t err:%v keyboard:%q", quit, err, w.c.keyboard)
	}
}
