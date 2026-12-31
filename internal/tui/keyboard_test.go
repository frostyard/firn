package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
)

func TestConsoleComposeDirective(t *testing.T) {
	const keymap = "keycode 26 = dead_circumflex\n"
	data, err := io.ReadAll(consoleMapInput("fr", []byte(keymap)))
	if err != nil || string(data) != keymap+"\ncompose as usual\n" {
		t.Fatalf("console keymap lacks the standard compose directive: %q, %v", data, err)
	}
}

func TestConsoleUSInputClearsExtraKeycodes(t *testing.T) {
	// The loader treats an omitted key differently from an explicit hole.
	// Check the actual input sent to loadkeys, not its default C table.
	const keymap = "keymaps 0-127\nkeycode 2 = one\n"
	const want = keymap + "\nkeycode 89 = VoidSymbol\nkeycode 124 = VoidSymbol\ncompose as usual\n"
	data, err := io.ReadAll(consoleMapInput("us", []byte(keymap)))
	if err != nil || string(data) != want {
		t.Fatalf("US map must explicitly clear the ABNT2/JIS keys: %q, %v", data, err)
	}
}

func TestConsoleComposeWithKbd(t *testing.T) {
	if _, err := exec.LookPath("ckbcomp"); err != nil {
		t.Skip("ckbcomp is not installed")
	}
	if _, err := exec.LookPath("loadkeys"); err != nil {
		t.Skip("loadkeys is not installed")
	}
	for _, layout := range []string{"de", "fr"} {
		t.Run(layout, func(t *testing.T) {
			data, err := exec.CommandContext(t.Context(), "ckbcomp", "-model", "pc105", layout).Output()
			if err != nil {
				t.Fatal(err)
			}
			// -m compiles to a C table without opening or changing a VT.
			load := exec.CommandContext(t.Context(), "loadkeys", "-u", "-m", "-")
			load.Stdin = consoleMapInput(layout, data)
			out, err := load.Output()
			if err != nil {
				t.Fatal(err)
			}
			for _, pair := range []string{`{'^', 'e', 0x00ea}`, `{'"', 'u', 0x00fc}`} {
				if !strings.Contains(string(out), pair) {
					t.Errorf("compiled %s keymap lacks compose pair %s", layout, pair)
				}
			}
		})
	}
}

func TestRegularInputDoesNotControlConsoleKeyboard(t *testing.T) {
	in, err := os.CreateTemp(t.TempDir(), "stdin-")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if kb := localKeyboard(in); !kb.remote || kb.apply != nil {
		t.Fatal("redirected input must not apply a keymap to the console")
	}
}

func TestRemoteTerminalKeepsSelectedKeyboard(t *testing.T) {
	// A PTY is a character device, but is not a Linux virtual console.
	in, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	kb := localKeyboard(in)
	if !kb.remote || kb.apply != nil {
		t.Fatal("PTY input must not apply a keymap to the console")
	}
	w := &wizard{
		theme:    huh.ThemeBase16(),
		c:        baseChoices(bootcEntry()),
		keyboard: kb,
	}
	w.c.hostname, w.c.keyboard = "frost01", "us"
	w.c.password, w.c.passphrase, w.c.mokPassword = "account", "disk", "mok"
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		pumpKeys(t, m, seq(one(keyEnter),
			one(tea.KeyMsg{Type: tea.KeyEnd}), one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys("de"), one(keyEnter))...)
		if m.form.State != huh.StateCompleted {
			t.Fatalf("client keyboard input did not complete the form: %s", m.View())
		}
		return m, nil
	}
	if quit, err := w.welcomePage(t.Context()); quit || err != nil {
		t.Fatalf("Welcome = quit:%t err:%v", quit, err)
	}
	if w.c.keyboard != "de" || w.c.password != "" || w.c.passphrase != "" || w.c.mokPassword != "" {
		t.Fatal("remote selection did not retain German and clear all passwords")
	}
	if !strings.Contains(w.accountKeyboardHelp(), "de active on your computer") || strings.Contains(w.accountKeyboardHelp(), "English (US)") {
		t.Fatal("the Account step did not explain which keyboard to activate on the client")
	}
	if !strings.Contains(w.startupKeyboardHelp("local hint"), "reads physical keys as English (US)") {
		t.Fatal("disk and MOK help did not explain the startup layout")
	}
	r, err := assembleRecipe(w.c, t.TempDir())
	if err != nil || r.System.Keyboard != "de" {
		t.Fatalf("German did not reach the installed recipe: %v", err)
	}
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		pumpKeys(t, m, keyEnter, tea.KeyMsg{Type: tea.KeyEnd}, tea.KeyMsg{Type: tea.KeyCtrlU}, keyEnter)
		if m.form.State != huh.StateCompleted {
			t.Fatal("blank keyboard choice did not complete the form")
		}
		return m, nil
	}
	if quit, err := w.welcomePage(t.Context()); quit || err != nil || w.c.keyboard != "us" {
		t.Fatalf("clearing the keyboard choice: keyboard=%q quit=%t err=%v", w.c.keyboard, quit, err)
	}
}

func TestLocalKeyboardChoice(t *testing.T) {
	for _, tc := range []struct {
		name    string
		managed bool
		keys    []tea.Msg
		want    string
	}{
		{"managed VT", true, []tea.Msg{tea.KeyMsg{Type: tea.KeyDown}, tea.KeyMsg{Type: tea.KeyDown}}, "de:nodeadkeys"},
		{"old ISO", false, nil, "us"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &wizard{theme: huh.ThemeBase16(), c: baseChoices(bootcEntry())}
			w.c.hostname, w.c.keyboard = "frost01", "us"
			w.c.password = "account"
			if tc.managed {
				w.keyboard.apply = func(context.Context, string) error {
					t.Fatal("System must not change the live map while collecting choices")
					return nil
				}
			} else {
				note, ok := w.keyboardField().(*huh.Note)
				if !ok {
					t.Fatal("old installer offered a layout choice")
				}
				view := strings.Join(strings.Fields(note.WithWidth(80).View()), " ")
				if !strings.Contains(view, "cannot switch the console layout. Sign-in will use English (US).") {
					t.Fatalf("old installer did not explain the fixed US layout: %s", view)
				}
			}
			w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
				pumpKeys(t, m, seq(one(keyEnter), tc.keys, one(keyEnter))...)
				if m.form.State != huh.StateCompleted {
					t.Fatalf("Welcome did not accept the keyboard choice: %s", m.View())
				}
				return m, nil
			}
			if quit, err := w.welcomePage(t.Context()); quit || err != nil || w.c.keyboard != tc.want {
				t.Fatalf("Welcome: keyboard=%q quit=%t err=%v; want %q", w.c.keyboard, quit, err, tc.want)
			}
			if tc.managed && (w.c.password != "" || !strings.Contains(w.keyboardNotice, consoleCleared)) {
				t.Fatal("new layout did not clear the password and explain why")
			}
			if !tc.managed && w.c.password != "account" {
				t.Fatal("keeping the same layout must preserve the password")
			}
		})
	}
}

func TestEnableConsoleWiFiOnlyOnManagedVTWithHelper(t *testing.T) {
	apply := func(context.Context, string) error { return nil }
	for _, tc := range []struct {
		name         string
		keyboard     consoleKeyboard
		helper, want bool
	}{
		{"managed VT", consoleKeyboard{apply: apply}, true, true},
		{"old ISO", consoleKeyboard{apply: apply}, false, false},
		{"serial or SSH", consoleKeyboard{remote: true}, true, false},
		{"console without map tools", consoleKeyboard{}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &wizard{keyboard: tc.keyboard}
			w.enableConsoleWiFi(func() bool { return tc.helper })
			if (w.configureWiFi != nil) != tc.want || (w.consoleWiFi != nil) != tc.want {
				t.Fatalf("helper and lock should both be enabled: %t", tc.want)
			}
		})
	}
}

func TestWelcomeWiFiUsesChosenMap(t *testing.T) {
	w := &wizard{
		theme: huh.ThemeBase16(), c: wizardChoices{keyboard: "us"},
		keyboard: consoleKeyboard{apply: func(context.Context, string) error {
			t.Fatal("Welcome changed the live map")
			return nil
		}},
	}
	page, attempts := 0, 0
	w.configureWiFi = func(_ context.Context, spec string) error {
		attempts++
		if spec != "es" || page != attempts+1 {
			t.Fatalf("Wi-Fi attempt %d: layout=%q, after page %d", attempts, spec, page)
		}
		if attempts == 1 {
			return errors.New("map failed to load")
		}
		return nil
	}
	w.runPage = func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
		page++
		down := tea.KeyMsg{Type: tea.KeyDown}
		if page == 1 {
			pumpKeys(t, m, keyEnter, down, down, down, down, down, down, keyEnter)
		} else {
			pumpKeys(t, m, tea.WindowSizeMsg{Width: 100, Height: 24})
			view := m.View()
			want := []string{"using Spanish", "Retry or plug in Ethernet", "Continue when connected"}[page-2]
			if !strings.Contains(view, want) {
				t.Fatalf("Network did not show %q: %s", want, view)
			}
			if page < 4 {
				pumpKeys(t, m, down)
			}
			pumpKeys(t, m, keyEnter)
		}
		return m, nil
	}
	if quit, err := w.welcomePage(t.Context()); quit || err != nil || w.c.keyboard != "es" || attempts != 2 {
		t.Fatalf("Welcome: keyboard=%q attempts=%d quit=%t err=%v", w.c.keyboard, attempts, quit, err)
	}
}

func TestWiFiLockProtectsLocalPasswordPages(t *testing.T) {
	for _, page := range []struct {
		name string
		run  func(*wizard, context.Context) (bool, error)
	}{{"Security", (*wizard).securityPage}, {"Account", (*wizard).userPage}} {
		t.Run(page.name, func(t *testing.T) {
			held, failMap, prompted, retries := false, false, 0, 0
			w := &wizard{
				c: wizardChoices{keyboard: "us"},
				consoleWiFi: func() (func(), error) {
					if held {
						return nil, syscall.EWOULDBLOCK
					}
					held = true
					return func() { held = false }, nil
				},
				keyboard: consoleKeyboard{apply: func(_ context.Context, spec string) error {
					if !held || spec != "us" {
						t.Fatalf("loaded %q without reserving the map", spec)
					}
					if failMap {
						return errors.New("could not load map")
					}
					return nil
				}},
				runPage: func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
					pumpKeys(t, m, tea.WindowSizeMsg{Width: 100, Height: 24})
					if view := m.View(); strings.Contains(view, "Console keyboard in use") {
						if !strings.Contains(view, "Retry") || prompted != 0 || !held {
							t.Fatalf("busy lock did not offer a safe retry: %s", view)
						}
						retries++
						held = false // the other VT quits the Wi-Fi tool
						pumpKeys(t, m, keyEnter)
						return m, nil
					}
					if !held {
						t.Fatal("password page did not retain the keymap lock")
					}
					prompted++
					return m, nil
				},
			}
			acquire := w.consoleWiFi
			w.consoleWiFi = func() (func(), error) { return nil, syscall.EACCES }
			if _, err := page.run(w, t.Context()); !errors.Is(err, syscall.EACCES) || prompted != 0 {
				t.Fatalf("broken lock: prompted=%d err=%v", prompted, err)
			}
			w.consoleWiFi = acquire
			failMap = true
			if _, err := page.run(w, t.Context()); err == nil || prompted != 0 || held {
				t.Fatalf("failed map: prompted=%d held=%t err=%v", prompted, held, err)
			}
			held, failMap = true, false
			if _, err := page.run(w, t.Context()); err != nil || retries != 1 || prompted != 1 || held {
				t.Fatalf("retried lock: retries=%d prompted=%d held=%t err=%v", retries, prompted, held, err)
			}
		})
	}
}

func TestConsoleKeyboardTransitions(t *testing.T) {
	var calls []string
	w := &wizard{
		c: wizardChoices{keyboard: "de", encryption: "luks-passphrase", password: "account", passphrase: "disk", mokPassword: "mok"},
		keyboard: consoleKeyboard{apply: func(_ context.Context, layout string) error {
			calls = append(calls, layout)
			return nil
		}},
		runPage: func(_ context.Context, m *wizardPageModel) (tea.Model, error) { return m, nil },
	}
	for _, run := range []func(context.Context) (bool, error){w.securityPage, w.userPage, w.securityPage} {
		if _, err := run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"us", "de", "us", "us"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("layout applications %v, want %v", calls, want)
	}
	w.setKeyboard("de")
	if w.c.password != "account" || w.c.passphrase != "disk" || w.c.mokPassword != "mok" {
		t.Fatal("moving between pages lost passwords without changing the chosen layout")
	}
	w.setKeyboard("fr")
	if w.c.password != "" || w.c.passphrase != "" || w.c.mokPassword != "" || !strings.Contains(w.keyboardNotice, consoleCleared) {
		t.Fatal("changing the layout did not clear all passwords and tell the user")
	}
}

func TestConsoleKeyboardFailureDoesNotOpenAccount(t *testing.T) {
	var calls []string
	w := &wizard{
		c: wizardChoices{keyboard: "fr", password: "account", passphrase: "disk"},
		keyboard: consoleKeyboard{apply: func(_ context.Context, layout string) error {
			calls = append(calls, layout)
			if layout == "fr" {
				return errors.New("keymap load failed")
			}
			return nil
		}},
	}
	if _, err := w.userPage(t.Context()); !errors.Is(err, errPageBack) {
		t.Fatalf("did not return to Security: %v", err)
	}
	if want := []string{"fr", "us"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("layout applications %v, want %v", calls, want)
	}
	if w.c.keyboard != "us" || w.c.password != "" || w.c.passphrase != "" || !strings.Contains(w.keyboardNotice, consoleFallback) {
		t.Fatal("failed keyboard switch did not fall back to US before asking for passwords")
	}
}

func TestConsoleCannotReachPasswordsWithoutWorkingMap(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*wizard, context.Context) (bool, error)
		maps []string
		want string
	}{
		{"Security", (*wizard).securityPage, []string{"us"}, "no disk passphrase was requested"},
		{"MOK", (*wizard).mokPage, []string{"us"}, "no MOK password was requested"},
		{"Account", (*wizard).userPage, []string{"de", "us"}, "no account password was requested"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var applied []string
			w := &wizard{
				c: wizardChoices{keyboard: "de"},
				keyboard: consoleKeyboard{apply: func(_ context.Context, spec string) error {
					applied = append(applied, spec)
					return errors.New("loadkeys failed")
				}},
				runPage: func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
					t.Fatal("opened a password page without knowing which map was active")
					return m, nil
				},
			}
			quit, err := tc.run(w, t.Context())
			if quit || err == nil || !strings.Contains(err.Error(), tc.want) || !reflect.DeepEqual(applied, tc.maps) {
				t.Fatalf("quit=%t err=%v maps=%v; want failure %q after %v", quit, err, applied, tc.want, tc.maps)
			}
		})
	}
}

func TestConsoleRestoresUSAfterCanceledAccount(t *testing.T) {
	for _, tc := range []struct {
		name        string
		restoreErr  error
		wantMessage string
	}{
		{"restored", nil, ""},
		{"restore failed", errors.New("loadkeys failed"), "restart the installer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var applied []string
			w := &wizard{
				c: wizardChoices{keyboard: "de"},
				keyboard: consoleKeyboard{apply: func(ctx context.Context, spec string) error {
					applied = append(applied, spec)
					if spec == "us" {
						if ctx.Err() != nil {
							t.Fatal("the canceled Account context must not prevent restoring US")
						}
						return tc.restoreErr
					}
					return nil
				}},
				runPage: func(_ context.Context, m *wizardPageModel) (tea.Model, error) {
					cancel()
					return m, nil
				},
			}
			quit, err := w.userPage(ctx)
			if quit || !reflect.DeepEqual(applied, []string{"de", "us"}) {
				t.Fatalf("Account: quit=%t, applied %v; want restore after cancel", quit, applied)
			}
			if tc.restoreErr == nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("restored Account must return cancellation, got %v", err)
			}
			if tc.restoreErr != nil && (err == nil || !strings.Contains(err.Error(), tc.wantMessage)) {
				t.Fatalf("failed restore must tell the user to restart, got %v", err)
			}
		})
	}
}
