package installer

import (
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

// Only the XKB code goes into the input when an option is picked. The
// popup can show its name without putting display text in the recipe.
func keyboardInput(value *ui.Signal[string], lists regionLists) *ui.TextInputElement {
	combo := ui.ComboboxBase(value)
	combo.Input.AutoComplete(ui.AutoCompleteList).Style(
		s.Padding(6, 10), s.MinHeight(28), s.Radius(frostui.RadiusChip), s.Overflow(s.Clip),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Cursor(s.CursorText), s.Hover(s.BorderColor(s.Palette.BorderStrong)),
		s.Focused(s.BorderColor(s.Palette.Accent)), s.Invalid(s.BorderColor(s.Palette.Danger)))
	// Select the saved value on entry, including the first pointer click
	// (which can place the caret after the focus event).
	var prefill string
	selectPrefill := func() { combo.Input.SetTextSelection(0, utf8.RuneCountInString(prefill)) }
	combo.Input.OnFocus(func(on bool) {
		if on {
			prefill = value.Peek()
			selectPrefill()
		} else {
			combo.Close()
		}
	})
	combo.Input.OnClick(func() {
		if prefill != "" && prefill == value.Peek() {
			selectPrefill()
		}
		prefill = ""
		if !combo.Open() {
			combo.SetOpen(true)
		}
	})
	combo.Popup(func(panel ui.Element) {
		panel.Style(s.MaxHeight(240), s.Overflow(s.Scroll), s.Padding(frostui.SpaceS),
			s.Background(themed(frostui.Panel)), s.BorderWidth(1), s.BorderColor(s.Palette.BorderStrong),
			s.Radius(frostui.RadiusChip))
		matches := ui.NewMemoFunc(func() []string { return lists.matchingKeyboards(combo.Filter()) }, slices.Equal)
		row := func(id string) {
			label := lists.keyboardNames[id] + " [" + id + "]"
			combo.Item(id).Label(label).Style(s.Padding(frostui.SpaceS),
				s.Checked(s.Background(s.Palette.SurfaceHover))).Children(func() { ui.Text(label) })
		}
		// Replacing the first row updates MyGo's highlight even when a
		// newly exact match moves ahead of the same set of options.
		ui.DynamicOn(func() string {
			if ids := matches.Get(); len(ids) > 0 {
				return ids[0]
			}
			return ""
		}, func(id string) {
			if id != "" {
				row(id)
			}
		})
		ui.For(func() []string {
			if ids := matches.Get(); len(ids) > 1 {
				return ids[1:]
			}
			return nil
		}, func(id string) string { return id }, row)
	})
	return combo.Input
}

func (l regionLists) matchingKeyboards(query string) []string {
	q := strings.ToLower(strings.Join(strings.Fields(query), " "))
	if q == "" {
		return nil
	}
	var exactCode, exactName, plain, starts, contains []string
	for _, id := range l.keyboards {
		code := strings.ToLower(id)
		alias := strings.ReplaceAll(code, ":", " ")
		name := strings.ToLower(l.keyboardNames[id])
		switch {
		case code == q || alias == q:
			exactCode = append(exactCode, id)
		case name == q:
			exactName = append(exactName, id)
		// Prefer unqualified language names to country-specific layouts
		// and variants. XKB qualifies every English layout, so use US as
		// the installer's default English result.
		case strings.HasPrefix(name, q) && (code == keyboardUS || (!strings.Contains(code, ":") && !strings.Contains(name, " ("))):
			plain = append(plain, id)
		case strings.HasPrefix(code, q) || strings.HasPrefix(alias, q) || strings.HasPrefix(name, q):
			starts = append(starts, id)
		case strings.Contains(name, q) || strings.Contains(code, q):
			contains = append(contains, id)
		}
	}
	return slices.Concat(exactCode, exactName, plain, starts, contains)
}
