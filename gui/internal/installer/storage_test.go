package installer

import (
	"fmt"
	"image/color"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/firn/internal/disk"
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
			radio, ok := tt.AccessByRole(ui.RoleRadio, refused.accessibleName())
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
			if err := tt.Click(refused.accessibleName()); err != nil {
				t.Fatal(err)
			}
			if a.diskChoice != usable.Selection() || tt.Focused(refused.accessibleName()) {
				t.Fatal("clicking the unavailable disk selected or focused it")
			}
			if err := tt.Click(other.accessibleName()); err != nil {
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
			if !tt.Focused(other.accessibleName()) {
				t.Fatal("could not focus the selected usable disk")
			}
			tt.Key(0, ui.KeyDown)
			if !tt.Focused(usable.accessibleName()) || a.diskChoice != usable.Selection() {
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

func TestDiskRadiosSpeakPathSizeAndState(t *testing.T) {
	a, _ := newTestApp(t, Options{})
	ready(t, a)
	busy := swapCandidate(t)
	idle := diskInfo{Device: disk.Device{Path: "/dev/vdb", Model: busy.Model, Size: busy.Size}}
	refused := idle
	refused.Path, refused.refused = "/dev/vdc", "it holds the running installer"
	a.setDisks([]diskInfo{busy, idle, refused}, nil)
	a.goTo(pageStorage)
	a.changed()
	tt := ui.NewTester(a.view, 1280, 800)
	tt.UseScreenReader()
	tt.Frame()
	for _, tc := range []struct {
		disk  diskInfo
		state string
	}{
		{busy, "In use or a storage member"}, {idle, "Available"}, {refused, "Can't use: it holds the running installer"},
	} {
		want := fmt.Sprintf("%s, %s, %s. %s", tc.disk.Model, tc.disk.Path, humanBytes(tc.disk.Size), tc.state)
		n, ok := tt.AccessByRole(ui.RoleRadio, want)
		if !ok || n.Disabled != (tc.disk.refused != "") {
			t.Fatalf("disk %s lacks radio with accessible name %q and correct availability: %+v", tc.disk.Path, want, n)
		}
	}
}

func TestPeerWarningOutsideLongConfirmationScrollArea(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		peerCount     int
	}{
		{1280, 800, 1}, {800, 600, 1}, {800, 562, 1}, {800, 562, 8}, {760, 520, 1}, {760, 520, 8},
	} {
		t.Run(fmt.Sprintf("%dx%d-%d-peers", tc.width, tc.height, tc.peerCount), func(t *testing.T) {
			assertLongReleaseConfirmation(t, tc.width, tc.height, tc.peerCount)
		})
	}
}

func assertLongReleaseConfirmation(t *testing.T, width, height, peerCount int) {
	t.Helper()
	a, _, _ := reviewReady(t)
	target := disk.Device{Path: a.c.disk, Type: "disk", Size: 128_000_000_000,
		Model: "Fast NVMe Enterprise Storage 9000", Serial: "00-SAMPLE-9000", WWN: "eui.0025388b21b4a4b6"}
	var peers []disk.Device
	for i := range peerCount {
		peers = append(peers, disk.Device{Path: fmt.Sprintf("/dev/nvme%dn1", i+10), Type: "disk", Fstype: "linux_raid_member", UUID: "shared-id"})
	}
	for i := range 30 {
		target.Children = append(target.Children, disk.Device{Path: fmt.Sprintf("%sp%d", a.c.disk, i+1), Type: "part",
			Fstype: peers[0].Fstype, UUID: peers[0].UUID, Label: strings.Repeat("long label ", 5)})
	}
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(string) (io.Closer, error) { return io.NopCloser(strings.NewReader("")), nil }))
	plan, err := disk.PlanRelease(t.Context(), nil, append([]disk.Device{target}, peers...), target, "")
	if err != nil {
		t.Fatal(err)
	}
	a.setDisks([]diskInfo{{Device: target, plan: plan}}, nil)
	a.setDiskChoice(target.Selection())
	a.goTo(pageReview)
	a.changed()
	w, h := float32(width), float32(height)
	tt := ui.NewTester(a.view, w, h)
	t.Cleanup(tt.Close)
	tt.UseScreenReader()
	tt.Frame()
	typeConfirmation(t, a, tt)
	warning := plan.OtherDisksWarning()
	visible := insideViewport(t, tt, warning, w, h)
	planBox := insideViewport(t, tt, "Storage release plan", w, h)
	if visible.Y+visible.H > planBox.Y {
		t.Fatalf("peer warning %v is not above the plan's scroll box %v", visible, planBox)
	}
	insideViewport(t, tt, "Type "+target.Path+" to confirm", w, h)
	cancel := insideViewport(t, tt, "Cancel", w, h)
	erase := insideViewport(t, tt, "Erase and install", w, h)
	for i := 0; i < 8 && !tt.Focused("Storage release plan"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused("Storage release plan") {
		t.Fatal("Tab did not reach the release details")
	}
	before, ok := tt.Find(plan.Details())
	if !ok {
		t.Fatal("release details not found")
	}
	tt.Key(0, ui.KeyPageDown)
	tt.Advance(time.Second)
	if after, ok := tt.Find(plan.Details()); !ok || after.Y >= before.Y {
		t.Fatalf("release details did not scroll: %v -> %v", before, after)
	}
	if after := insideViewport(t, tt, "Cancel", w, h); after != cancel {
		t.Fatalf("Cancel moved when scrolling: %v -> %v", cancel, after)
	}
	if after := insideViewport(t, tt, "Erase and install", w, h); after != erase {
		t.Fatalf("Erase and install moved when scrolling: %v -> %v", erase, after)
	}
	spoken := strings.Join(tt.Announcements(), "\n")
	peerAt, detailsAt := strings.Index(spoken, warning), strings.Index(spoken, "On the disk to be erased:")
	if peerAt < 0 || detailsAt <= peerAt {
		t.Fatalf("peer warning must be spoken before the long plan: %q", spoken)
	}
	if dir := os.Getenv("FIRN_GUI_SNAPSHOTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, dark := range []bool{false, true} {
			snapshotSized(t, a, dir, fmt.Sprintf("08e-confirm-long-shared-release-%dx%d-%d-peers", width, height, peerCount), dark, width, height, nil)
		}
	}
	if err := tt.Click("Cancel"); err != nil || a.confirmOpen || a.installing() {
		t.Fatalf("visible Cancel did not dismiss the dialog without installing: %v", err)
	}
}
