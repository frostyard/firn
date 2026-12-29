package installer

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

// A user who cannot see the recovery key must be able to write it down from
// speech. A screen reader says a part of it only when the
// user moves the focus to that part, never as the dialog opens: others may
// listen. The key's panel takes the focus first, and the note below it says
// how to hear the key.

// keyWords tell apart letters that sound alike in speech. The key is
// modhex (luks.GenerateRecoveryKey).
var keyWords = map[rune]string{
	'b': "bravo", 'c': "charlie", 'd': "delta", 'e': "echo",
	'f': "foxtrot", 'g': "golf", 'h': "hotel", 'i': "india",
	'j': "juliett", 'k': "kilo", 'l': "lima", 'n': "november",
	'r': "romeo", 't': "tango", 'u': "uniform", 'v': "victor",
}

// keyCharName is what a screen reader says for one character of the key.
func keyCharName(c rune) string {
	if w := keyWords[c]; w != "" {
		return string(c) + ", " + w
	}
	return string(c)
}

// keyGroupName is what a screen reader says for a group of the key: its
// characters one by one, not a word.
func keyGroupName(group string, i, n int) string {
	return fmt.Sprintf("Group %d of %d: %s", i+1, n, strings.Join(strings.Split(group, ""), ", "))
}

// keyNote is the note under the key, and keyNoteSpoken what a screen reader
// reads in its place as the dialog opens: also how to hear the key.
const (
	keyNote       = "Type it at boot in lowercase, without spaces."
	keyNoteSpoken = keyNote + " The key is read aloud only when you move to it. " +
		"Press Tab to hear the next group, and Shift+Tab to go back. " +
		"Press the right or left arrow key to hear one character at a time."
)

// keyPanelName is what a screen reader says as the user comes back to the
// panel. As the dialog opens, Orca says keyNoteSpoken but not this name.
func keyPanelName(n int) string {
	return fmt.Sprintf("Recovery key, %d groups. Press Tab to hear the next group, or the right arrow key to hear one character at a time.", n)
}

// keyReader shows the key in groups. Tab goes through the groups, and the
// arrow keys through the groups (up, down) and the characters (left, right),
// one character for each press, also from one group into the next.
//
// A group has the role of a group, not of a text: Orca reads the texts of 3
// words or more in a dialog by itself as the dialog opens. A character's name is
// shorter, so it can be a text, which Orca says without naming a role.
func (a *app) keyReader(groups []string) {
	type stop struct {
		el    ui.Element
		group bool
	}
	var stops []stop
	// move goes to the next group in the direction, or to the next character.
	move := func(by int, groups bool) {
		at := 0
		for i, st := range stops {
			if st.el.Focused() {
				at = i
			}
		}
		for i := at + by; i >= 0 && i < len(stops); i += by {
			if stops[i].group == groups {
				stops[i].el.Focus(ui.FocusOptions{FocusVisible: true})
				return
			}
		}
	}

	keys := grid(4).Style(s.GapX(10), s.GapY(8)).Unselectable().
		OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyRight:
				move(1, false)
			case ui.KeyLeft:
				move(-1, false)
			case ui.KeyDown:
				move(1, true)
			case ui.KeyUp:
				move(-1, true)
			default:
				return false
			}
			return true
		})
	var panel ui.Element
	keys.Children(func() {
		// The panel lies under the groups, and a group under its characters:
		// neither holds them. As the focus enters a named group, Orca says the
		// group again, and may leave out what the focus is on.
		under := func(name string) ui.Element {
			el := ui.Box().Style(s.Position(s.Absolute), s.Insets(0)).Role(ui.RoleGroup).Label(name).Focusable()
			stops = append(stops, stop{el, true})
			return el
		}
		panel = under(keyPanelName(len(groups)))
		for i, group := range groups {
			ui.Column().Style(s.Gap(frostui.SpaceXS), s.Align(s.Center)).Children(func() {
				under(keyGroupName(group, i, len(groups)))
				frostui.Caption(fmt.Sprintf("Group %d", i+1)).AccessHidden(true)
				ui.Row().Style(s.Justify(s.Center)).Children(func() {
					for _, c := range group {
						char := ui.Text(string(c)).Style(s.Font("monospace"), s.FontSize(frostui.TextSize(18)), s.FontWeight(600),
							s.Padding(0, 0.25), s.FontFeatures("tnum")).
							Label(keyCharName(c)).Focusable().TabStop(false)
						stops = append(stops, stop{char, false})
					}
				})
			})
		}
	})
	panel.AutoFocus()

	// The focus comes back to where it was after another dialog or window. It
	// must not read a part of the key again by itself.
	active := ui.Current().WindowActive()
	ui.Watch(func() bool {
		a.rev.Get()
		return active.Get() && !a.closeDenied
	}, func(_, _ bool) {
		if keys.FocusWithin() {
			panel.Focus()
		}
	})
}
