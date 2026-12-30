package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
)

func TestConsoleComposeDirective(t *testing.T) {
	const keymap = "keycode 26 = dead_circumflex\n"
	data, err := io.ReadAll(withConsoleCompose([]byte(keymap)))
	if err != nil || string(data) != keymap+"\ncompose as usual\n" {
		t.Fatalf("console keymap lacks the standard compose directive: %q, %v", data, err)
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
			load.Stdin = withConsoleCompose(data)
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
		pumpKeys(t, m, seq(one(keyEnter), one(keyEnter), one(keyEnter),
			one(tea.KeyMsg{Type: tea.KeyEnd}), one(tea.KeyMsg{Type: tea.KeyCtrlU}), typeKeys("de"),
			one(keyEnter), one(keyEnter))...)
		if m.form.State != huh.StateCompleted {
			t.Fatalf("client keyboard input did not complete the form: %s", m.View())
		}
		return m, nil
	}
	if quit, err := w.systemPage(t.Context()); quit || err != nil {
		t.Fatalf("system page = quit:%t err:%v", quit, err)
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
		pumpKeys(t, m, keyEnter, keyEnter, keyEnter, tea.KeyMsg{Type: tea.KeyEnd},
			tea.KeyMsg{Type: tea.KeyCtrlU}, keyEnter, keyEnter)
		if m.form.State != huh.StateCompleted {
			t.Fatal("blank keyboard choice did not complete the form")
		}
		return m, nil
	}
	if quit, err := w.systemPage(t.Context()); quit || err != nil || w.c.keyboard != "us" {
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
				pumpKeys(t, m, seq([]tea.Msg{keyEnter, keyEnter, keyEnter}, tc.keys, []tea.Msg{keyEnter, keyEnter})...)
				if m.form.State != huh.StateCompleted {
					t.Fatalf("System did not accept the keyboard choice: %s", m.View())
				}
				return m, nil
			}
			if quit, err := w.systemPage(t.Context()); quit || err != nil || w.c.keyboard != tc.want {
				t.Fatalf("System: keyboard=%q quit=%t err=%v; want %q", w.c.keyboard, quit, err, tc.want)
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
		{"Security", (*wizard).securityPage, []string{"us"}, "no disk or MOK password was requested"},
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
