package installer

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/catalog"
)

func TestConfigureWelcomeNetworkEnablesWiFiHelperOnlyInLiveKiosk(t *testing.T) {
	for _, tc := range []struct {
		name            string
		o               Options
		available, want bool
	}{
		{"live kiosk", Options{Kiosk: true}, true, true},
		{"older ISO", Options{Kiosk: true}, false, false},
		{"demo kiosk", Options{Kiosk: true, Demo: true}, true, false},
		{"separate desktop", Options{}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &app{catalog: catalog.Builtin()}
			a.configureWelcomeNetwork(tc.o, func() bool { return tc.available })
			if a.consoleWiFi != tc.want {
				t.Fatalf("Wi-Fi helper enabled=%t, want %t", a.consoleWiFi, tc.want)
			}
		})
	}
}

func TestWelcomeChecksNetworkBeforeDiskScan(t *testing.T) {
	a, q := newTestApp(t, Options{Kiosk: true})
	a.networkRef = stockRegistryRef(catalog.Builtin())
	results := make(chan error, 2)
	a.networkProbe = func(ctx context.Context, ref string) error {
		if ref != a.networkRef {
			t.Errorf("check ref = %q, want %q", ref, a.networkRef)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("network check has no deadline")
		}
		select {
		case result := <-results:
			return result
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	a.act(a.checkNetwork)()
	tt := ui.NewTester(a.view, 800, 600)
	tt.Key(0, ui.KeyEnter)
	if a.page != pageWelcome || a.disksLoading || a.disksScanned {
		t.Fatal("advanced or scanned disks before the first network verdict")
	}

	results <- fmt.Errorf("registry connection refused: %w", bootcimg.ErrNoNetwork)
	waitForNetwork(t, a, q, networkOffline)
	tt.Frame()
	for _, text := range []string{"No network connection detected yet.", networkRequired + " The installer checks again automatically.", "Plug in an Ethernet cable, or connect to Wi-Fi:", "The Wi-Fi console uses the English (US) keyboard layout. Enter the network password if needed.", "Check again"} {
		if !tt.HasText(text) {
			t.Errorf("offline Welcome does not show %q: %q", text, tt.Texts())
		}
	}
	if tt.HasText("registry connection refused") {
		t.Error("offline Welcome exposed the raw probe error")
	}
	tt.Key(0, ui.KeyEnter)
	if a.page != pageWelcome {
		t.Fatal("Enter skipped a confirmed offline result")
	}
	a.furthest = pageImage // already visited before a later offline recheck
	a.act(func() { a.jump(pageImage) })()
	if a.page != pageWelcome {
		t.Fatal("jump skipped a confirmed offline result")
	}

	if err := tt.Click("Check again"); err != nil {
		t.Fatal(err)
	}
	results <- nil
	waitForNetwork(t, a, q, networkNoProblem)
	tt.Frame()
	if err := tt.Focus("Get started"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if a.page != pageImage {
		t.Fatal("a successful recheck did not let Enter proceed to the System page")
	}
}

func TestWelcomeWiFiUsesPickerBeforeNetwork(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.consoleWiFi = true
	a.networkRef, a.network = stockRegistryRef(catalog.Builtin()), networkOffline
	tt := ui.NewTester(a.view, 1120, 1000)
	t.Cleanup(tt.Close)
	tt.Frame()
	kb, ok := tt.AccessByRole(ui.RoleComboBox, "Keyboard layout")
	if !ok {
		t.Fatal("offline Welcome has no keyboard picker")
	}
	tt.ClickAt(kb.Bounds.Center())
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("de:nodeadkeys")
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.HasText("Run firn-wifi de:nodeadkeys") || a.page != pageWelcome {
		t.Fatalf("offline Wi-Fi instructions did not follow the picker: %q", tt.Texts())
	}
	a.c.keyboard = "us:intl"
	a.changed()
	tt.Frame()
	if !tt.HasText("The Wi-Fi console cannot use that layout") || tt.HasText("Run firn-wifi") {
		t.Fatal("an unsupported console map did not offer another layout or Ethernet")
	}
	a.goTo(pageRegion)
	a.changed()
	tt.Frame()
	if _, found := tt.AccessByRole(ui.RoleComboBox, "Keyboard layout"); found {
		t.Fatal("Region still has a second keyboard picker")
	}
}

func TestWelcomeAutomaticallyRechecksUntilNetworkArrives(t *testing.T) {
	a, q := newTestApp(t, Options{Kiosk: true})
	a.networkRef = stockRegistryRef(catalog.Builtin())
	results := make(chan error, 3)
	results <- bootcimg.ErrNoNetwork
	results <- bootcimg.ErrNoNetwork
	results <- nil // the cable had been plugged in all along; DHCP completed
	a.networkProbe = func(ctx context.Context, _ string) error {
		select {
		case err := <-results:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	a.act(a.checkNetwork)()
	waitForNetwork(t, a, q, networkOffline)
	tt := ui.NewTester(a.view, 760, 520)
	t.Cleanup(tt.Close)
	tt.Frame()
	if err := tt.Focus("Check again"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []networkState{networkOffline, networkNoProblem} {
		tt.Advance(networkRetryDelay)
		if !a.networkBusy || a.network != networkOffline {
			t.Fatal("did not start the next check while keeping the offline message")
		}
		tt.Frame()
		if !tt.Focused("Check again") {
			t.Fatal("automatic recheck stole focus from Check again")
		}
		tt.Key(0, ui.KeyTab)
		if !tt.Focused("Use the console installer") {
			t.Fatal("Tab did not move from Check again to the console action during a recheck")
		}
		tt.Key(ui.Shift, ui.KeyTab)
		if !tt.Focused("Check again") {
			t.Fatal("Check again was not focusable during a recheck")
		}
		waitForNetwork(t, a, q, want)
		tt.Frame()
		if !tt.Focused("Check again") {
			t.Fatal("the result of the automatic recheck stole focus")
		}
	}
	tt.Advance(2 * networkRetryDelay)
	if a.networkBusy {
		t.Fatal("automatic checks continued after the network came up")
	}
	tt.Key(ui.Alt, ui.KeyRight)
	if a.page != pageImage {
		t.Fatal("Welcome stayed blocked after DHCP completed")
	}
}

func TestOfflineWelcomeFooterAndSpeechAtMinimumSize(t *testing.T) {
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.screenReaderBoot = true
	a.networkRef, a.network = stockRegistryRef(catalog.Builtin()), networkOffline
	a.changed()
	const width, height = 760, 520
	tt := ui.NewTester(a.view, width, height)
	t.Cleanup(tt.Close)
	tt.Frame()
	for _, label := range []string{"Get started", "Check again", "Use the console installer"} {
		insideViewport(t, tt, label, width, height)
	}
	if !tt.HasText("The text console does not speak. Use Ethernet if you need speech, or ask for help connecting to Wi-Fi.") {
		t.Fatal("speech boot did not warn that Wi-Fi setup switches to a non-speaking console")
	}
}

func TestWelcomeEnterHintAtMinimumSize(t *testing.T) {
	for _, mode := range []string{"desktop", "kiosk", "network kiosk"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := newTestApp(t, Options{Kiosk: mode != "desktop"})
			if mode == "network kiosk" {
				a.networkRef, a.network = stockRegistryRef(catalog.Builtin()), networkNoProblem
				a.changed()
			}
			const width, height = 760, 520
			tt := ui.NewTester(a.view, width, height)
			t.Cleanup(tt.Close)
			tt.Frame()
			insideViewport(t, tt, "or press", width, height)
			insideViewport(t, tt, "Enter", width, height)
			insideViewport(t, tt, "Get started", width, height)
			if a.kiosk {
				insideViewport(t, tt, "Use the console installer", width, height)
			}
			if a.networkRef != "" {
				insideViewport(t, tt, "Check again", width, height)
			}
		})
	}
}

func TestWelcomeRegistryFailureWithNetworkIsAdvisory(t *testing.T) {
	a, q := newTestApp(t, Options{Kiosk: true})
	a.networkRef = stockRegistryRef(catalog.Builtin())
	a.networkProbe = func(context.Context, string) error { return errors.New("DNS failure") }
	a.checkNetwork()
	waitForNetwork(t, a, q, networkRegistryUnavailable)
	tt := ui.NewTester(a.view, 1120, 760)
	tt.Frame()
	if !tt.HasText("Could not reach the download server.") || tt.HasText("No network connection detected yet.") {
		t.Fatalf("wrong warning when only registry reachability failed: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if a.page != pageImage {
		t.Fatal("an advisory registry failure blocked an install that might use a mirror")
	}
}

func TestStockRegistryRef(t *testing.T) {
	entries := catalog.Builtin()
	if ref := stockRegistryRef(entries); ref != entries[0].Ref {
		t.Fatalf("stock catalog ref = %q, want %q", ref, entries[0].Ref)
	}
	for _, ref := range []string{"containers-storage:ghcr.io/frostyard/snow:latest", "registry.example/snow:latest"} {
		entries[1].Ref = ref
		if got := stockRegistryRef(entries); got != "" {
			t.Errorf("custom catalog with %s would probe %s", ref, got)
		}
	}
	entries = catalog.Builtin()
	entries[0].CosignPubKey = ""
	if got := stockRegistryRef(entries); got != "" {
		t.Errorf("unsigned catalog would probe %s", got)
	}
}

func waitForNetwork(t *testing.T, a *app, q *testQueue, want networkState) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		q.drain()
		if a.network == want && !a.networkBusy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("network state = %v, want %v", a.network, want)
}
