package installer

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMatchingKeyboards(t *testing.T) {
	lists := regionLists{
		keyboards: []string{"be", "de", "de:T3", "fr", "fr:oss", "us", "us:intl"},
		keyboardNames: map[string]string{
			"be": "Belgian (French)", "de": "German", "de:T3": "German (T3)",
			"fr": "French", "fr:oss": "French (alt.)", "us": "English (US)", "us:intl": "English (US, intl.)",
		},
	}
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"german name", "German", []string{"de", "de:T3"}},
		{"german code", "de", []string{"de", "de:T3"}},
		{"french name", "french", []string{"fr", "fr:oss", "be"}},
		{"french code", "fr", []string{"fr", "fr:oss", "be"}},
		{"us international with spaces", "  US  intl ", []string{"us:intl"}},
		{"mixed case variant", "de:t3", []string{"de:T3"}},
		{"unknown code", "custom:lab", nil},
		{"empty query", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := lists.matchingKeyboards(tc.query); !slices.Equal(got, tc.want) {
				t.Errorf("search %q = %v, want %v", tc.query, got, tc.want)
			}
		})
	}
}

func TestKeyboardPickerWritesCode(t *testing.T) {
	for _, tc := range []struct {
		name, query, option, spec string
		dark, click               bool
	}{
		{"name with enter", "german", "German [de]", "de", false, false},
		{"german prefix", "ger", "German [de]", "de", false, false},
		{"german longer prefix", "germ", "German [de]", "de", false, false},
		{"german near-exact prefix", "germa", "German [de]", "de", false, false},
		{"french prefix", "fren", "French [fr]", "fr", false, false},
		{"english prefix", "engl", "English (US) [us]", "us", false, false},
		{"portuguese prefix", "portu", "Portuguese [pt]", "pt", false, false},
		{"code with click", "de", "German [de]", "de", true, true},
		{"unlisted code", "custom:lab", "", "custom:lab", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(t, Options{})
			ready(t, a)
			a.lists.keyboards = []string{"at", "au", "br", "ca", "de", "de:T3", "fr", "gb", "pt", "us"}
			a.lists.keyboardNames = map[string]string{
				"at": "German (Austria)", "au": "English (Australia)", "br": "Portuguese (Brazil)",
				"ca": "French (Canada)", "de": "German", "de:T3": "German (T3)", "fr": "French",
				"gb": "English (UK)", "pt": "Portuguese", "us": "English (US)",
			}
			a.c.keyboard = "us"
			a.changed()
			tt := snapshot(t, a, os.Getenv("FIRN_GUI_SNAPSHOTS"), "welcome-keyboard-"+tc.query, tc.dark, func(tt *ui.Tester) {
				tt.Frame()
				control, ok := tt.AccessByRole(ui.RoleComboBox, "Keyboard layout")
				if !ok {
					t.Fatal("no keyboard combobox")
				}
				tt.ClickAt(control.Bounds.Center())
				for _, r := range tc.query {
					tt.Type(string(r))
					tt.Frame()
				}
			})
			if tc.option != "" && !tt.HasText(tc.option) {
				t.Fatalf("missing option %q", tc.option)
			}
			if tc.click {
				if err := tt.Click(tc.option); err != nil {
					t.Fatal(err)
				}
			} else {
				tt.Key(0, ui.KeyEnter)
			}
			r, err := assemble(a.c, a.machine.env.SecureBoot, pathsIn(a.session))
			if err != nil {
				t.Fatal(err)
			}
			if got := r.System.Keyboard; got != tc.spec {
				t.Fatalf("recipe keyboard = %q, want %q", got, tc.spec)
			}
		})
	}
}
