package installer

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

// The installer draws frostyard's look with frostui (ADR-0022): the kit's
// Frostyard and Frostyard light themes, set in Inter, and its cards, pills,
// keys and buttons. What a wizard needs and the kit has no component for
// (choice cards, titled notes, the strength meter) is built here from the
// kit's colors and metrics, so it changes when the kit's look does.

// At small widths give the page's controls the space taken by the rail and
// gutters at desktop widths. Style bindings resize without rebuilding forms.
const compactWizardWidth = 1000

func wizardLayout(regular, compact s.Attr) s.Attr {
	size := ui.Current().Size()
	return s.Dynamic(func() s.Attr {
		if size.Get().Width < compactWizardWidth {
			return compact
		}
		return regular
	})
}

func wizardPadding(top, bottom float32) s.Attr {
	return wizardLayout(s.Padding(top, 40, bottom), s.Padding(top, frostui.SpaceL, bottom))
}

// themed is a color the theme decides, which the element follows as the
// theme changes: pick reads the window's theme each time it is asked.
func themed(pick func(t *ui.Theme) s.Color) func() s.Color {
	c := ui.Current()
	return func() s.Color { return pick(c.Theme()) }
}

// toned is tone's foreground color in the window's theme.
func toned(tone frostui.Tone) func() s.Color {
	return themed(func(t *ui.Theme) s.Color { return frostui.ToneColor(t, tone) })
}

// cardHeader titles a card with an icon tile and returns the title element.
func cardHeader(icon, title, subtitle string) ui.Element {
	var heading ui.Element
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
		frostui.IconTile(icon, frostui.Accent, 36).Style(s.NoShrink(true))
		ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1)).Children(func() {
			heading = frostui.Heading(title)
			if subtitle != "" {
				frostui.Muted(subtitle)
			}
		})
	})
	return heading
}

// cardHeaderWith is cardHeader with a control at its end, as a switch.
func cardHeaderWith(icon string, tone frostui.Tone, title, subtitle string, end func()) {
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
		frostui.IconTile(icon, tone, 36).Style(s.NoShrink(true))
		ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1)).Children(func() {
			frostui.Heading(title)
			frostui.Muted(subtitle)
		})
		end()
	})
}

// chosenFace is the face of a choice card or filesystem card: the selected
// fill inside an accent hairline while chosen, the panel otherwise, with an
// accent hairline under the pointer.
func chosenFace(chosen func() bool) s.Attr {
	return s.Of(
		s.Radius(frostui.RadiusCard), s.BorderWidth(1), s.Cursor(s.CursorPointer),
		s.Background(themed(func(t *ui.Theme) s.Color {
			k := frostui.ColorsOf(t)
			if chosen() {
				return k.SelectedFill.Over(k.Panel)
			}
			return k.Panel
		})),
		s.BorderColor(themed(func(t *ui.Theme) s.Color {
			if chosen() {
				return t.Accent
			}
			return t.Border
		})),
		s.Hover(s.BorderColor(s.Palette.Accent)),
	)
}

// chosenTitle is a choice's title, in the selected text while chosen.
func chosenTitle(title string, chosen func() bool) ui.Element {
	return frostui.Heading(title).Style(s.TextColor(themed(func(t *ui.Theme) s.Color {
		if chosen() {
			return frostui.ColorsOf(t).SelectedText
		}
		return t.Text
	})))
}

// choiceCard is a selectable card on a radio base: the arrows move among the
// cards of its radio group, and Space or a click chooses one. The chosen
// card takes the selected fill inside an accent hairline.
func choiceCard[T comparable](selected *ui.Signal[T], value T, icon, title, body string, extra func()) ui.Element {
	chosen := func() bool { return selected.Get() == value }
	return ui.RadioBase(selected, value).Style(s.Padding(14, 16), s.Gap(14), s.Align(s.Start), chosenFace(chosen)).
		Label(title).Children(func() {
		ui.Box().Style(s.NoShrink(true)).Children(func() {
			ui.Show(chosen,
				func() { frostui.IconTile(icon, frostui.Accent, 36) },
				func() { frostui.IconTile(icon, frostui.Neutral, 36) })
		})
		ui.Column().Style(s.Gap(4), s.Grow(1), s.Shrink(1)).Children(func() {
			chosenTitle(title, chosen)
			if body != "" {
				frostui.Muted(body)
			}
			if extra != nil {
				extra()
			}
		})
		radioMark(chosen)
	})
}

// radioMark is the round mark at a choice card's end.
func radioMark(on func() bool) {
	ui.Row().Style(s.Size(20, 20), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.BorderWidth(func() float32 {
			if on() {
				return 0
			}
			return 1.5
		}),
		s.BorderColor(themed(func(t *ui.Theme) s.Color { return frostui.ToneLine(t, frostui.Neutral) })),
		s.Background(func() s.Color {
			if on() {
				return s.Palette.Accent
			}
			return s.Transparent
		})).Children(func() {
		ui.Show(on, func() {
			frostui.Icon(iconCheck).Style(s.FontSize(13), s.TextColor(s.Palette.AccentText))
		})
	})
}

// toneIcon is the icon a note in tone leads with.
func toneIcon(tone frostui.Tone) string {
	switch tone {
	case frostui.Warning:
		return iconWarning
	case frostui.Danger:
		return iconError
	case frostui.Success:
		return iconSuccess
	}
	return iconInfo
}

// toneFace is the soft face and hairline of a note in tone.
func toneFace(tone frostui.Tone) s.Attr {
	return s.Of(s.BorderWidth(1),
		s.Background(themed(func(t *ui.Theme) s.Color { return frostui.ToneFill(t, tone) })),
		s.BorderColor(themed(func(t *ui.Theme) s.Color { return frostui.ToneLine(t, tone) })))
}

// callout is a note in a tone: the kit's banner, with a title over its text.
func callout(tone frostui.Tone, title, body string) ui.Element {
	return ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(frostui.SpaceM, frostui.SpaceL), s.Radius(frostui.RadiusChip),
		toneFace(tone), s.Align(s.Start)).Children(func() {
		frostui.Icon(toneIcon(tone)).Style(s.FontSize(frostui.TextSize(17)), s.TextColor(toned(tone)), s.NoShrink(true))
		ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1)).Children(func() {
			if title != "" {
				frostui.Strong(title).Style(s.TextColor(toned(tone)))
			}
			if body != "" {
				frostui.Body(body).Style(s.FontSize(frostui.TextSize(13)))
			}
		})
	})
}

// tag is a small outlined name that keeps its case, as an image reference,
// a partition label or a Flatpak ID: frostui.Pill sets its text in capitals,
// which suits a status but would misquote a name.
func tag(text string, tone frostui.Tone, mono bool) ui.Element {
	color := themed(func(t *ui.Theme) s.Color {
		if tone == frostui.Neutral {
			return frostui.ColorsOf(t).TagText
		}
		return frostui.ToneColor(t, tone)
	})
	el := ui.Text(text).Style(s.FontSize(frostui.TextSize(12)), s.TextColor(color), s.SingleLine(true),
		s.Padding(2, 7), s.Radius(frostui.RadiusChip), s.BorderWidth(1),
		s.BorderColor(themed(func(t *ui.Theme) s.Color { return frostui.ToneLine(t, tone) })))
	if mono {
		el = el.Style(s.Font("monospace"))
	}
	return el
}

// gradientButton is the kit's primary button, on the brand gradient, with
// its icon after the label: a step forward. frostui.LabeledButton puts the
// icon first.
func gradientButton(label, icon string) ui.Element {
	return ui.PrimaryButton("").Label(label).
		Style(brandFill(), s.TextColor(themed(func(t *ui.Theme) s.Color { return frostui.ColorsOf(t).OnGradient }))).
		Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(s.SingleLine(true), s.FontWeight(600))
				frostui.Icon(icon)
			})
		})
}

// brandFill is the kit's brand gradient, at 135 degrees, following the
// window's theme: high contrast moves its end.
func brandFill() s.Attr {
	c := ui.Current()
	return s.Dynamic(func() s.Attr { return gradientFill(frostui.ColorsOf(c.Theme())) })
}

// gradientFills holds each brand gradient made, since a style compares a
// gradient as the value given and gradients are to be made once.
var gradientFills = struct {
	sync.Mutex
	m map[[2]s.Color]s.Attr
}{m: map[[2]s.Color]s.Attr{}}

func gradientFill(k frostui.ThemeColors) s.Attr {
	gradientFills.Lock()
	defer gradientFills.Unlock()
	key := [2]s.Color{k.GradientFrom, k.GradientTo}
	fill, ok := gradientFills.m[key]
	if !ok {
		fill = ui.GradientFill(ui.LinearGradient{From: k.GradientFrom, To: k.GradientTo, Angle: 135})
		gradientFills.m[key] = fill
	}
	return fill
}

// dangerButton keeps the danger fill on hover and press, with a stronger
// outline as feedback. A primary accent fill makes the danger ink hard to read.
func dangerButton(label, icon string) ui.Element {
	c := ui.Current()
	feedback := s.Dynamic(func() s.Attr {
		fill := s.Background(frostui.ToneFill(c.Theme(), frostui.Danger))
		line := s.BorderColor(s.Palette.Danger)
		return s.Of(s.Hover(fill, line), s.Pressed(fill, line))
	})
	return ui.Button("").Label(label).Style(toneFace(frostui.Danger), s.TextColor(s.Palette.Danger), feedback).
		Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if icon != "" {
					frostui.Icon(icon)
				}
				ui.Text(label).Style(s.SingleLine(true), s.FontWeight(600))
			})
		})
}

// dialogPanel draws a dialog's backdrop and panel as the kit draws what
// floats over the window: the panel face inside a strong hairline, square
// and without a shadow.
func dialogPanel(backdrop, panel ui.Element, width float32, label string) {
	backdrop.Style(s.Background(s.RGBA(2, 8, 15, 0.6)))
	panel.Style(s.Width(width), s.Padding(24), s.Gap(frostui.SpaceL), s.Radius(frostui.RadiusCard), s.Align(s.Stretch),
		s.Background(themed(frostui.Panel)), s.BorderWidth(1),
		s.BorderColor(themed(func(t *ui.Theme) s.Color { return frostui.ColorsOf(t).LineStrong }))).
		Role(ui.RoleAlertDialog).Label(label)
}

// codeFace is the face of monospace text: the kit's code color in a
// hairline.
func codeFace() s.Attr {
	return s.Of(s.Radius(frostui.RadiusChip), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Background(themed(func(t *ui.Theme) s.Color { return frostui.ColorsOf(t).Code })))
}

// codeBlock shows monospace text that can be selected and copied. Long
// lines scroll sideways rather than wrap, so what is shown is byte-exact.
func codeBlock(text string) ui.Element {
	return ui.Column().Style(codeFace(), s.Overflow(s.Clip)).Children(func() {
		ui.Box().Style(s.Overflow(s.ScrollX), s.Padding(12, 14)).Selectable().Children(func() {
			ui.Text(text).Style(s.Font("monospace"), s.FontSize(frostui.TextSize(12.5)), s.LineHeight(1.5), s.NoWrap(true))
		})
	})
}

// strength rates a password from 0 (empty) to 4 (strong), as guidance only:
// the schema sets no rule.
func strength(pw string) int {
	if pw == "" {
		return 0
	}
	var lower, upper, digit, other bool
	for _, r := range pw {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		default:
			other = true
		}
	}
	classes := 0
	for _, b := range []bool{lower, upper, digit, other} {
		if b {
			classes++
		}
	}
	n := len([]rune(pw))
	switch {
	case n >= 16 || (n >= 12 && classes >= 3):
		return 4
	case n >= 10 && classes >= 2:
		return 3
	case n >= 8:
		return 2
	default:
		return 1
	}
}

// strengthMeter shows the strength of what pw holds as four segments and a
// word, following it as it is typed.
func strengthMeter(pw *ui.Signal[string]) {
	labels := []string{"", "Weak", "Fair", "Good", "Strong"}
	tones := []frostui.Tone{frostui.Neutral, frostui.Danger, frostui.Warning, frostui.Accent, frostui.Success}
	level := func() int { return strength(pw.Get()) }
	color := themed(func(t *ui.Theme) s.Color { return frostui.ToneColor(t, tones[level()]) })
	ui.Show(func() bool { return level() > 0 }, func() {
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(frostui.SpaceXS), s.Grow(1)).Children(func() {
				for i := 1; i <= 4; i++ {
					ui.Box().Style(s.Height(4), s.Grow(1), s.Radius(frostui.RadiusChip),
						s.Background(themed(func(t *ui.Theme) s.Color {
							if i <= level() {
								return frostui.ToneColor(t, tones[level()])
							}
							return frostui.ToneFill(t, frostui.Neutral)
						})))
				}
			})
			ui.Text(func() string { return labels[level()] }).Style(s.FontSize(frostui.TextSize(12)), s.FontWeight(600),
				s.TextColor(color), s.Width(52), s.TextAlign(s.End))
		})
	})
}

// ghostButton is a secondary button as the kit draws one: a hairline and no
// face until the pointer is over it.
func ghostButton(label string) ui.Element {
	return ui.Button(label).Style(s.Background(s.Transparent), s.Hover(s.Background(s.Palette.SurfaceHover)))
}
