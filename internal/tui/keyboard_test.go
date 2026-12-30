package tui

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestConsoleComposeDirective(t *testing.T) {
	const keymap = "keycode 26 = dead_circumflex\n"
	data, err := io.ReadAll(withConsoleCompose([]byte(keymap)))
	if err != nil || string(data) != keymap+"\ncompose as usual\n" {
		t.Fatalf("console keymap lacks the standard compose directive: %q, %v", data, err)
	}
}

func TestConsoleComposeWithKbd(t *testing.T) {
	if _, err := exec.LookPath("ckbcomp"); err != nil {
		t.Skip("ckbcomp is not installed")
	}
	if _, err := exec.LookPath("loadkeys"); err != nil {
		t.Skip("loadkeys is not installed")
	}
	for _, layout := range []string{"de", "fr"} {
		t.Run(layout, func(t *testing.T) {
			data, err := exec.CommandContext(t.Context(), "ckbcomp", "-model", "pc105", layout).Output()
			if err != nil {
				t.Fatal(err)
			}
			// -m compiles to a C table without opening or changing a VT.
			load := exec.CommandContext(t.Context(), "loadkeys", "-u", "-m", "-")
			load.Stdin = withConsoleCompose(data)
			out, err := load.Output()
			if err != nil {
				t.Fatal(err)
			}
			for _, pair := range []string{`{'^', 'e', 0x00ea}`, `{'"', 'u', 0x00fc}`} {
				if !strings.Contains(string(out), pair) {
					t.Errorf("compiled %s keymap lacks compose pair %s", layout, pair)
				}
			}
		})
	}
}

func TestConsoleKeyboardTransitions(t *testing.T) {
	var calls []string
	w := &wizard{
		c: wizardChoices{keyboard: "de", encryption: "luks-passphrase", password: "account", passphrase: "disk", mokPassword: "mok"},
		keyboard: consoleKeyboard{apply: func(_ context.Context, layout string) error {
			calls = append(calls, layout)
			return nil
		}},
		runPage: func(_ context.Context, m *wizardPageModel) (tea.Model, error) { return m, nil },
	}
	for _, run := range []func(context.Context) (bool, error){w.securityPage, w.userPage, w.securityPage} {
		if _, err := run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"us", "de", "us", "us"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("layout applications %v, want %v", calls, want)
	}
	if w.c.password != "account" || w.c.passphrase != "disk" || w.c.mokPassword != "mok" {
		t.Fatal("moving between pages lost passwords without changing the chosen layout")
	}
	w.setKeyboard("fr")
	if w.c.password != "" || w.c.passphrase != "" || w.c.mokPassword != "" || !strings.Contains(w.keyboardNotice, consoleCleared) {
		t.Fatal("changing the layout did not clear all passwords and tell the user")
	}
}

func TestConsoleKeyboardFailureDoesNotOpenAccount(t *testing.T) {
	var calls []string
	w := &wizard{
		c: wizardChoices{keyboard: "fr", password: "account", passphrase: "disk"},
		keyboard: consoleKeyboard{apply: func(_ context.Context, layout string) error {
			calls = append(calls, layout)
			if layout == "fr" {
				return errors.New("keymap load failed")
			}
			return nil
		}},
	}
	if _, err := w.userPage(t.Context()); !errors.Is(err, errPageBack) {
		t.Fatalf("did not return to Security: %v", err)
	}
	if want := []string{"fr", "us"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("layout applications %v, want %v", calls, want)
	}
	if w.c.keyboard != "us" || w.c.password != "" || w.c.passphrase != "" || !strings.Contains(w.keyboardNotice, consoleFallback) {
		t.Fatal("failed keyboard switch did not fall back to US before asking for passwords")
	}
}
