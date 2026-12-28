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
	for _, text := range []string{"No network connection detected yet.", networkRequired + " The installer checks again automatically.", "Plug in an Ethernet cable, or connect to Wi-Fi:", "Check again"} {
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
	tt.Key(0, ui.KeyEnter)
	if a.page != pageImage {
		t.Fatal("a successful recheck did not let Enter proceed to the System page")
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
	for _, want := range []networkState{networkOffline, networkNoProblem} {
		tt.Advance(networkRetryDelay)
		if !a.networkBusy || a.network != networkOffline {
			t.Fatal("did not start the next check while keeping the offline message")
		}
		waitForNetwork(t, a, q, want)
		tt.Frame()
	}
	tt.Advance(2 * networkRetryDelay)
	if a.networkBusy {
		t.Fatal("automatic checks continued after the network came up")
	}
	tt.Key(0, ui.KeyEnter)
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
