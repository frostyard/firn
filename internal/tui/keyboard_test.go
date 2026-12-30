package tui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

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
