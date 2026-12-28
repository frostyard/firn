package installer

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMatchingTimeZones(t *testing.T) {
	zones := []string{"America/Indiana/Indianapolis", "America/Los_Angeles", "America/New_York", "UTC"}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"New York", []string{"America/New_York"}},
		{"  new   YORK ", []string{"America/New_York"}},
		{"america/los_ang", []string{"America/Los_Angeles"}},
		{"indiana/ind", []string{"America/Indiana/Indianapolis"}},
		{"America/New_York", nil},
		{"Not a city", nil},
		{"", nil},
	} {
		if got := matchingTimeZones(zones, tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("search %q: got %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestTimeZoneSearchOnRegionPage(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, _ := newTestApp(t, Options{})
		ready(t, a)
		completeAnswers(a)
		a.c.timezone = "UTC"
		a.goTo(pageRegion)
		const zone = "America/New_York"
		dir := os.Getenv("FIRN_GUI_SNAPSHOTS")
		tt := snapshotSized(t, a, dir, "region-time-zone-search", dark, 1120, 980, func(tt *ui.Tester) {
			tt.Frame()
			if control, ok := tt.AccessByRole(ui.RoleComboBox, "Time zone"); ok {
				tt.ClickAt(control.Bounds.Center())
			} else {
				t.Fatal("no time zone combobox")
			}
			tt.Key(ui.Ctrl, ui.KeyA)
			tt.Type("New York")
			if !tt.HasText(zone) {
				t.Fatalf("%q is not offered for New York: field=%q, focus=%q", zone, a.c.timezone, focusedName(tt))
			}
		})
		if dark {
			if err := tt.Click(zone); err != nil {
				t.Fatal(err)
			}
		} else {
			tt.Key(0, ui.KeyEnter)
		}
		if a.c.timezone != zone {
			t.Fatalf("dark=%v: selected %q, want %q", dark, a.c.timezone, zone)
		}
		r, err := assemble(a.c, a.machine.env.SecureBoot, pathsIn(a.session))
		if err != nil {
			t.Fatal(err)
		}
		if got := r.System.Timezone; got != zone {
			t.Fatalf("recipe time zone = %q, want %q", got, zone)
		}
	}
}

func TestTimeZoneExactIDSurvivesEnterAndTab(t *testing.T) {
	for _, zone := range []struct{ id, longer string }{
		{"America/Bahia", "America/Bahia_Banderas"},
		{"Etc/GMT+1", "Etc/GMT+10"},
	} {
		for _, key := range []struct {
			name string
			key  ui.Key
		}{{"Enter", ui.KeyEnter}, {"Tab", ui.KeyTab}} {
			t.Run(zone.id+"/"+key.name, func(t *testing.T) {
				a, _ := newTestApp(t, Options{})
				ready(t, a)
				a.c.timezone = "UTC"
				a.lists.timezones = []string{zone.id, zone.longer, "UTC"}
				a.goTo(pageRegion)
				tt := ui.NewTester(a.view, 1120, 980)
				tt.Frame()
				control, ok := tt.AccessByRole(ui.RoleComboBox, "Time zone")
				if !ok {
					t.Fatal("no time zone combobox")
				}
				tt.ClickAt(control.Bounds.Center())
				tt.Key(ui.Ctrl, ui.KeyA)
				tt.Type(zone.id)
				tt.Key(0, key.key)
				if got := a.c.timezone; got != zone.id {
					t.Fatalf("%s kept %q, want %q", key.name, got, zone.id)
				}
				if key.key == ui.KeyTab && !tt.Focused("Keyboard layout") {
					t.Errorf("Tab moved focus to %q, want Keyboard layout", focusedName(tt))
				}
			})
		}
	}
}
