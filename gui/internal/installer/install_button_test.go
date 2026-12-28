package installer

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestInstallButtonRetainsDangerFill(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, _ := newTestApp(t, Options{})
		ready(t, a)
		completeAnswers(a)
		a.goTo(pageReview)
		dir := os.Getenv("FIRN_GUI_SNAPSHOTS")
		tt := snapshot(t, a, dir, "review-install-hover", dark, func(tt *ui.Tester) {
			tt.Frame()
			button, ok := tt.AccessByRole(ui.RoleButton, "Install…")
			if !ok {
				t.Fatal("no Install button on Review")
			}
			r := button.Bounds
			x, y := int(r.X)+5, int(r.Y+r.H/2) // inside the face, clear of the label and outline
			tt.Advance(time.Second)
			face := tt.Image().RGBAAt(x, y)
			tt.PressButton(r.Center(), 0, 1)
			tt.Advance(time.Second)
			if got := tt.Image().RGBAAt(x, y); got != face {
				t.Errorf("dark=%v: pressed Install face = %v, want the resting danger fill %v", dark, got, face)
			}
			// Release outside the button so the install confirmation does not open.
			tt.ReleaseButton(ui.Point{X: 8, Y: 8}, 0)
			tt.MoveTo(r.Center())
			tt.Advance(time.Second)
			if got := tt.Image().RGBAAt(x, y); got != face {
				t.Errorf("dark=%v: hovered Install face = %v, want the resting danger fill %v", dark, got, face)
			}
		})
		if a.confirmOpen {
			t.Error("hovering opened confirmation")
		}
		if err := tt.Click("Install…"); err != nil || !a.confirmOpen {
			t.Fatalf("click did not open confirmation: %v", err)
		}
	}
}
