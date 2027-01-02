package installer

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/catalog"
)

func TestSystemPickerKeepsReferencesInAdvancedOptions(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	a.catalog = catalog.Builtin()
	a.catalog[0].Description = "GNOME desktop with newer Debian kernel"
	a.c.setEntry(a.catalog[0])
	a.goTo(pageImage)
	a.changed()
	tt := ui.NewTester(a.view, 1120, 980)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !tt.HasText("GNOME desktop for most computers") || !tt.HasText(catalog.SystemChoiceHint) {
		t.Fatalf("system choice guidance is missing: %q", tt.Texts())
	}
	if tt.HasText("signed") {
		t.Fatal("the system picker shows a signed pill")
	}
	assertRefs := func(visible bool) {
		t.Helper()
		for _, e := range a.catalog {
			if tt.HasText(e.Ref) != visible {
				t.Errorf("reference %s visible = %t, want %t", e.Ref, !visible, visible)
			}
		}
	}
	assertRefs(false)
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, "Advanced options")
	if !ok {
		t.Fatal("Advanced options switch is missing")
	}
	tt.ClickAt(toggle.Bounds.Center())
	tt.Frame()
	assertRefs(true)
	tt.ClickAt(toggle.Bounds.Center())
	tt.Frame()
	assertRefs(false)
}
