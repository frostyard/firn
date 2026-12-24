package installer

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUnavailableDiskHighContrast(t *testing.T) {
	const reason = "Can't use: it holds the running installer"
	for _, tc := range []struct {
		name          string
		dark          bool
		width, height float32
	}{
		{"desktop/light", false, 1120, 760},
		{"desktop/dark", true, 1120, 760},
		{"compact/light", false, 800, 600},
		{"compact/dark", true, 800, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(t, Options{SecureBoot: "on"})
			ready(t, a)
			a.goTo(pageStorage)
			usable, other, refused := a.disks[0], a.disks[1], a.disks[2]
			tt := ui.NewTester(a.view, tc.width, tc.height)
			tt.SetPreferences(ui.Preferences{HighContrast: true})
			tt.SetDark(tc.dark)
			tt.Frame()
			tt.Advance(time.Second)

			text := insideViewport(t, tt, reason, tc.width, tc.height)
			radio, ok := tt.AccessByRole(ui.RoleRadio, refused.title())
			if !ok || !radio.Disabled || radio.Checked {
				t.Fatalf("unavailable disk is not an unchecked disabled radio: %+v", radio)
			}
			r := radio.Bounds
			if text.X < r.X || text.Y < r.Y || text.X+text.W > r.X+r.W || text.Y+text.H > r.Y+r.H {
				t.Fatalf("reason %v not fully visible in its disk card %v", text, r)
			}

			// The text box has a flat panel behind it. Its most common color
			// is that panel; the most contrasting pixels are the solid ink,
			// rather than the antialiased edges of the glyphs.
			im := tt.Image()
			counts := make(map[color.RGBA]int)
			for y := int(math.Ceil(float64(text.Y))); y < int(text.Y+text.H); y++ {
				for x := int(math.Ceil(float64(text.X))); x < int(text.X+text.W); x++ {
					counts[im.RGBAAt(x, y)]++
				}
			}
			var bg color.RGBA
			for c, n := range counts {
				if n > counts[bg] {
					bg = c
				}
			}
			var contrast float64
			for fg := range counts {
				lo, hi := wcagLuminance(bg), wcagLuminance(fg)
				contrast = max(contrast, (max(lo, hi)+0.05)/(min(lo, hi)+0.05))
			}
			if contrast < 4.5 {
				t.Errorf("refusal text contrast %.2f:1; want at least 4.5:1", contrast)
			}
			t.Logf("refusal text contrast %.2f:1", contrast)

			if a.diskChoice != usable.Selection() {
				t.Fatal("expected the first usable disk to be selected initially")
			}
			if err := tt.Click(refused.title()); err != nil {
				t.Fatal(err)
			}
			if a.diskChoice != usable.Selection() || tt.Focused(refused.title()) {
				t.Fatal("clicking the unavailable disk selected or focused it")
			}
			if err := tt.Click(other.title()); err != nil {
				t.Fatal(err)
			}
			if a.diskChoice != other.Selection() {
				t.Fatal("clicking the other usable disk did not select it")
			}

			// Reach the selected radio by Tab, then move beyond it in the
			// group. The arrows skip the unavailable disk and wrap.
			if err := tt.Focus("Rescan"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyTab)
			if !tt.Focused(other.title()) {
				t.Fatal("could not focus the selected usable disk")
			}
			tt.Key(0, ui.KeyDown)
			if !tt.Focused(usable.title()) || a.diskChoice != usable.Selection() {
				t.Fatal("Down did not skip the unavailable disk and select the first usable one")
			}
		})
	}
}

// wcagLuminance is the relative luminance of an opaque sRGB pixel.
func wcagLuminance(c color.RGBA) float64 {
	linear := func(byteValue uint8) float64 {
		v := float64(byteValue) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}
