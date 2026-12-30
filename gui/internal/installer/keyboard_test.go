package installer

import (
	"bufio"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestKioskKeyboard(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "kb")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		active, state := "us", []byte(nil)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(conn)
			header, _ := r.ReadString('\n')
			op, spec, _ := strings.Cut(strings.TrimSpace(header), " ")
			switch op {
			case "restore":
				_, _ = io.WriteString(conn, active+"\n")
				_, _ = conn.Write(state)
				state = nil
			case "ready":
				_, _ = io.WriteString(conn, "ok")
			case "check":
				if spec == "de:nodeadkeys" || spec == "fr" {
					_, _ = io.WriteString(conn, "ok")
				} else {
					_, _ = io.WriteString(conn, "no")
				}
			case "switch":
				active = spec
				if spec == "fr" {
					active = "fallback-us"
				}
				state, _ = io.ReadAll(r)
				_, _ = io.WriteString(conn, "ok")
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	t.Setenv(keyboardSocketEnv, socket)
	start := func() *app {
		a, _ := newTestApp(t, Options{Kiosk: true, SecureBoot: "on"})
		if err := a.startKeyboard(Options{Kiosk: true}); err != nil {
			t.Fatal(err)
		}
		a.keyboardReady()
		return a
	}

	a := start()
	ready(t, a)
	completeAnswers(a)
	a.page = pageRegion
	a.c.keyboard = "de:nodeadkeys"
	a.chooseKeyboard()
	if a.kb.chosen != "de:nodeadkeys" || a.kb.active != "us" || a.c.password != "" || !strings.Contains(a.kb.notice, keyboardCleared) {
		t.Fatal("selecting a new layout did not clear the old passwords while still on US")
	}
	a.c.encryption = "luks-passphrase"
	a.c.passphrase, a.c.passphraseConfirm, a.c.mokPassword, a.c.mokConfirm = "disk-key", "disk-key", "mok-key", "mok-key"
	a.c.hostname = "saved-host"
	a.page = pageSecurity
	a.goTo(pageAccount)
	if !a.leaving || a.page != pageSecurity || a.status != "quit app" {
		t.Fatal("Account opened before Cage was restarted")
	}
	a = start()
	if a.page != pageAccount || a.kb.active != "de:nodeadkeys" || a.c.hostname != "saved-host" ||
		a.c.passphrase != "disk-key" || a.c.passphraseConfirm != "disk-key" || a.c.mokPassword != "mok-key" || a.c.mokConfirm != "mok-key" {
		t.Fatal("restart lost answers or opened Account with the wrong layout")
	}
	if a.diskChoice.Path == "" || !a.disksScanned || a.confirmOpen || len(a.disks) != 0 {
		t.Fatal("restart did not preserve only the disk identity pending a fresh scan")
	}
	a.c.password, a.c.passwordConfirm = "account-key", "account-key"
	a.back()
	if !a.leaving || a.page != pageAccount {
		t.Fatal("back opened Security before restarting Cage in US")
	}
	a = start()
	if a.page != pageSecurity || a.kb.active != "us" || a.c.password != "account-key" || a.c.passwordConfirm != "account-key" {
		t.Fatal("back did not restore the US Security page with its answers intact")
	}
	a.back()
	a.c.keyboard = "custom"
	a.chooseKeyboard()
	if a.kb.chosen != "us" || a.c.keyboard != "us" || a.c.password != "" || a.c.mokPassword != "" ||
		a.c.passphraseConfirm != "" || !strings.Contains(a.kb.notice, keyboardFallback) || !strings.Contains(a.kb.notice, keyboardCleared) {
		t.Fatal("unusable layout did not fall back to US and clear passwords")
	}

	a.c.keyboard = "fr"
	a.chooseKeyboard()
	a.c.passphrase, a.c.passphraseConfirm = "new-us-key", "new-us-key"
	a.goTo(pageSecurity)
	a.goTo(pageAccount)
	a = start()
	if a.page != pageSecurity || a.kb.active != "us" || a.c.keyboard != "us" || a.c.hostname != "saved-host" ||
		a.c.passphrase != "" || a.c.passphraseConfirm != "" || !strings.Contains(a.kb.notice, keyboardLaunchFallback) {
		t.Fatal("relaunch failure did not restore US and explain the change before taking passwords")
	}
}

func TestKioskWithoutKeyboardSupervisor(t *testing.T) {
	t.Setenv(keyboardSocketEnv, "")
	a, _ := newTestApp(t, Options{Kiosk: true})
	a.c.keyboard = "de"
	if err := a.startKeyboard(Options{Kiosk: true}); err != nil {
		t.Fatal(err)
	}
	if a.c.keyboard != "us" || a.kb.managed() || !strings.Contains(a.kb.notice, "cannot switch layouts") {
		t.Fatal("old media did not report its US layout before password entry")
	}
}
