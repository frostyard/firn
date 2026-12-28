package installer

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

// timeZoneInput keeps IANA IDs as option values, but compares spaces and
// underscores alike when filtering. Free text still goes through recipe validation.
func timeZoneInput(value *ui.Signal[string], zones []string) *ui.TextInputElement {
	combo := ui.ComboboxBase(value)
	combo.Input.AutoComplete(ui.AutoCompleteList).Style(
		s.Padding(6, 10), s.MinHeight(28), s.Radius(frostui.RadiusChip), s.Overflow(s.Clip),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Cursor(s.CursorText), s.Hover(s.BorderColor(s.Palette.BorderStrong)),
		s.Focused(s.BorderColor(s.Palette.Accent)), s.Invalid(s.BorderColor(s.Palette.Danger)))
	combo.Popup(func(panel ui.Element) {
		panel.Style(s.MaxHeight(240), s.Overflow(s.Scroll), s.Padding(frostui.SpaceS),
			s.Background(themed(frostui.Panel)), s.BorderWidth(1), s.BorderColor(s.Palette.BorderStrong),
			s.Radius(frostui.RadiusChip))
		ui.For(func() []string { return matchingTimeZones(zones, combo.Filter()) }, func(id string) string { return id }, func(id string) {
			combo.Item(id).Label(id).Style(s.Padding(frostui.SpaceS),
				s.Checked(s.Background(s.Palette.SurfaceHover))).Children(func() { ui.Text(id) })
		})
	})
	return combo.Input
}

func matchingTimeZones(zones []string, query string) []string {
	fold := func(text string) string {
		return strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(text, "_", " ")), " "))
	}
	q := fold(query)
	// An exact ID is already a choice. Do not highlight a longer ID for Enter.
	if q == "" || slices.Contains(zones, strings.TrimSpace(query)) {
		return nil
	}
	var matches []string
	for _, id := range zones {
		if strings.Contains(fold(id), q) {
			matches = append(matches, id)
		}
	}
	return matches
}
