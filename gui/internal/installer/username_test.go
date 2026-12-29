package installer

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/recipe"
)

func TestSuggestUsername(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"  Ada Lovelace", "ada"},
		{"Élodie Martin", "elodie"},
		{"E\u0301lodie Martin", "elodie"},
		{"Łukasz Żółć", "lukasz"},
		{"Işıl Aksoy", "isil"},
		{"Anne-Marie", "annemarie"},
		{"Bin Li", "bin-user"},
		{"123 !!! 李 Zoë", "zoe"},
		{"李 小龍", ""},
		{"Αλέξανδρος", ""},
		{"123 -_!", ""},
		{"", ""},
		{strings.Repeat("É", 40), strings.Repeat("e", 32)},
	} {
		if got := suggestUsername(tc.name); got != tc.want {
			t.Errorf("suggestUsername(%q) = %q, want %q", tc.name, got, tc.want)
		} else if got != "" {
			if err := recipe.ValidateUsername(got); err != nil {
				t.Errorf("invalid suggestion %q: %v", got, err)
			}
		}
	}
}

func TestUsernameSuggestionOnAccountPage(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	a.goTo(pageAccount)
	tt := ui.NewTester(a.view, 1120, 760)
	set := func(label, value string) {
		t.Helper()
		setAccountText(t, tt, label, value)
	}
	want := func(want string) {
		t.Helper()
		field, ok := tt.AccessByRole(ui.RoleTextField, "Username")
		if !ok || field.Value != want || a.c.username != want {
			t.Fatalf("Username: form = %q, state = %q, want %q", field.Value, a.c.username, want)
		}
	}
	set("Full name", "李 小龍")
	want("")
	set("Full name", "Élodie Martin")
	want("elodie")
	set("Full name", "李 小龍")
	want("")
	set("Full name", "Ada Lovelace")
	want("ada")
	set("Username", "countess")
	set("Full name", "Ada Byron")
	want("countess")

	a.goTo(pageRegion)
	a.changed()
	tt.Frame()
	a.goTo(pageAccount)
	a.changed()
	tt.Frame()
	set("Full name", "Élodie Martin")
	want("countess")
	set("Username", "")
	set("Full name", "Ada Lovelace")
	want("")
}

func TestSnapshotsUsername(t *testing.T) {
	dir := os.Getenv("FIRN_GUI_SNAPSHOTS")
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dark := range []bool{false, true} {
		a, _ := newTestApp(t, Options{})
		ready(t, a)
		a.goTo(pageAccount)
		snapshot(t, a, dir, "06b-account-username-suggested", dark, func(tt *ui.Tester) {
			setAccountText(t, tt, "Full name", "Élodie Martin")
		})
		snapshot(t, a, dir, "06c-account-username-edited", dark, func(tt *ui.Tester) {
			setAccountText(t, tt, "Username", "elo_m")
			setAccountText(t, tt, "Full name", "Zoë Ångström")
		})
	}
}

func setAccountText(t *testing.T, tt *ui.Tester, label, value string) {
	t.Helper()
	tt.Frame()
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no %s text field", label)
	}
	tt.ClickAt(field.Bounds.Center())
	tt.Key(ui.Ctrl, ui.KeyA)
	if value == "" {
		tt.Key(0, ui.KeyBackspace)
	} else {
		tt.Type(value)
	}
}
