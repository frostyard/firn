package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/frostyard/firn/internal/consolewifi"
	"github.com/frostyard/firn/internal/xkb"
)

// remoteKeyboardInput accepts the same completion on Enter as Ctrl+E.
// Feed the input's existing completion key first so this also takes the
// suggestion shown after cycling, not just the first prefix match.
type remoteKeyboardInput struct {
	*huh.Input
	replacePrefill bool
}

func (i *remoteKeyboardInput) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	send := func(msg tea.Msg) {
		_, cmd := i.Input.Update(msg)
		cmds = append(cmds, cmd)
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		if i.replacePrefill && key.Type == tea.KeyRunes {
			send(tea.KeyMsg{Type: tea.KeyEnd})
			send(tea.KeyMsg{Type: tea.KeyCtrlU})
		}
		i.replacePrefill = false
		if key.Type == tea.KeyEnter {
			send(tea.KeyMsg{Type: tea.KeyCtrlE})
		}
	}
	send(msg)
	return i, tea.Batch(cmds...)
}

// Huh completes prefixes, so offer both the name and the code as starting
// points for each layout. The displayed completion is not a recipe value.
func terminalKeyboardSuggestions() []string {
	var suggestions []string
	for _, layout := range xkb.Common() {
		suggestions = append(suggestions, keyboardCompletions(layout)...)
	}
	return suggestions
}

func keyboardCompletions(layout xkb.Layout) []string {
	entries := []string{layout.Spec + " — " + layout.Name, layout.Name + " [" + layout.Spec + "]"}
	if alias := strings.ReplaceAll(layout.Spec, ":", " "); alias != layout.Spec {
		entries = append(entries, alias+" — "+layout.Name)
	}
	return entries
}

func terminalKeyboardSpec(input string) string {
	input = strings.TrimSpace(input)
	for _, layout := range xkb.Common() {
		alias := strings.ReplaceAll(layout.Spec, ":", " ")
		if strings.EqualFold(input, layout.Name) || (alias != layout.Spec && strings.EqualFold(input, alias)) {
			return layout.Spec
		}
		for _, entry := range keyboardCompletions(layout) {
			if strings.EqualFold(input, entry) {
				return layout.Spec
			}
		}
	}
	return input // client-controlled terminals may enter an unlisted XKB code
}

// A bare word with no completion might be a mistyped name. Accept it only
// if it names a known layout. Explicit layout:variant[:model] codes keep
// the existing syntax validation, including codes not in the suggestions.
func validateRemoteKeyboardInput(input string) error {
	spec := terminalKeyboardSpec(input)
	if err := validateKeyboardInput(spec); err != nil {
		return err
	}
	if spec == "" || strings.Contains(spec, ":") {
		return nil
	}
	for _, layout := range xkb.Common() {
		if spec == layout.Spec {
			return nil
		}
	}
	if info, err := os.Stat(filepath.Join("/usr/share/X11/xkb/symbols", spec)); err == nil && info.Mode().IsRegular() {
		return nil
	}
	return errors.New("choose a keyboard suggestion or enter an XKB layout code")
}

func consoleKeyboardLabel(layout consolewifi.Layout) string {
	code := layout.Spec
	// The console's filter matches literal substrings of the label.
	if code == "us:intl" {
		code += "; us intl"
	}
	return layout.Name + " [" + code + "]"
}
