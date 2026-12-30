package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/frostyard/firn/internal/recipe"
)

func TestConsoleUnlockKeyboard(t *testing.T) {
	entry := bootcEntry()
	entry.CosignPubKey = "/keys/cosign.pub"
	ref := "ghcr.io/frostyard/snow@sha256:" + strings.Repeat("1", 64)
	for _, tc := range []struct {
		name, spec, pinned, loader, wantLayout, wantHelp string
		remote, failMap                                  bool
		maps                                             []string
	}{
		{name: "german", spec: "de", pinned: ref, wantLayout: "de", maps: []string{"de", "us"}, wantHelp: "Startup keyboard: German (DE)"},
		{name: "french", spec: "fr", pinned: ref, wantLayout: "fr", maps: []string{"fr", "us"}, wantHelp: "Startup keyboard: French (FR)"},
		{name: "old image", spec: "de", maps: []string{"us"}, wantHelp: "Type it as English (US) here and at startup"},
		{name: "variant", spec: "de:nodeadkeys", pinned: ref, maps: []string{"us"}, wantHelp: "Type it as English (US) here and at startup"},
		{name: "grub", spec: "de", loader: "grub2", pinned: ref, maps: []string{"us"}, wantHelp: "Type it as English (US) here and at startup"},
		{name: "failed map load", spec: "de", pinned: ref, failMap: true, maps: []string{"de", "us"}, wantHelp: "Type it as English (US) here and at startup"},
		{name: "remote client", spec: "de", pinned: ref, remote: true, wantHelp: "reads physical keys as English (US)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var maps []string
			w := &wizard{
				c: wizardChoices{entry: entry, disk: "/dev/vda", hostname: "frost01", keyboard: tc.spec,
					encryption: "luks-passphrase", passphrase: "entered-before", advancedImage: tc.loader != "", bootloader: tc.loader},
				preview: corePreview{ref: entry.Ref, unlockRef: tc.pinned},
				keyboard: consoleKeyboard{apply: func(_ context.Context, spec string) error {
					maps = append(maps, spec)
					if tc.failMap && spec != "us" {
						return errors.New("loadkeys failed")
					}
					return nil
				}},
			}
			if tc.remote {
				w.keyboard = consoleKeyboard{remote: true}
			}
			w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
				pumpKeys(t, m, tea.WindowSizeMsg{Width: 100, Height: 32}, keyEnter)
				if !strings.Contains(m.View(), tc.wantHelp) {
					t.Errorf("disk field does not advertise %q", tc.wantHelp)
				}
				if tc.wantLayout != "" && (w.c.passphrase != "" || strings.Contains(m.View(), "Type it as English (US) here and at startup")) {
					t.Fatal("carried a US password or warning into localized passphrase entry")
				}
				active := tc.wantLayout
				if active == "" {
					active = "us"
				}
				if !tc.remote && (len(maps) == 0 || maps[len(maps)-1] != active) {
					t.Fatalf("disk field opened with maps %q for promise %+v", maps, w.c.unlockKeyboard)
				}
				w.c.passphrase = "entered-on-this-page"
				return m, nil
			}
			if quit, err := w.securityPage(t.Context()); quit || err != nil || !slices.Equal(maps, tc.maps) {
				t.Fatalf("disk page quit=%t err=%v applied=%q; want %q", quit, err, maps, tc.maps)
			}
			r, err := assembleRecipe(w.c, t.TempDir())
			if err != nil || r.Security.UnlockLayout != tc.wantLayout || r.System.Keyboard != tc.spec {
				t.Fatalf("layout and account keyboard did not reach the recipe: %v", err)
			}
			if tc.wantLayout != "" && (r.Image.Ref != ref || r.Image.TargetRef != entry.Ref) {
				t.Fatal("did not preserve the promised install digest and original update ref")
			}
			if tc.wantLayout == "" && r.Image.Ref != entry.Ref {
				t.Fatal("US fallback unnecessarily changed the image reference")
			}
			if tc.remote {
				return
			}
			w.opts.Machine = recipe.Env{SecureBoot: true}
			w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
				pumpKeys(t, m, tea.WindowSizeMsg{Width: 100, Height: 32}, keyEnter)
				if maps[len(maps)-1] != "us" || !strings.Contains(m.View(), "Type it as English (US) here and in MokManager") {
					t.Fatal("MOK entry did not use US independently of the disk layout")
				}
				return m, nil
			}
			if _, err := w.mokPage(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
