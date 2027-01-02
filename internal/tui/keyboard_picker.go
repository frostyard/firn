package tui

import (
	"strings"

	"github.com/frostyard/firn/internal/consolewifi"
	"github.com/frostyard/firn/internal/xkb"
)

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

func consoleKeyboardLabel(layout consolewifi.Layout) string {
	name := layout.Name
	// The console's filter matches literal substrings of the label.
	if layout.Spec == "us:intl" {
		name = "English (US intl.)"
	}
	return name + " [" + layout.Spec + "]"
}
