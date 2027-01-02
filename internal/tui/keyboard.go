package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/charmbracelet/huh"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/consolewifi"
	"github.com/frostyard/firn/internal/recipe"
)

// Client-controlled terminals retain the original XKB suggestions and allow
// a layout to be entered by name; Firn does not apply it to the client.
var terminalKeyboardSuggestions = []string{
	"us", "us:intl", "gb", "de", "de:nodeadkeys", "fr", "es", "it", "pt",
	"br", "nl", "pl", "se", "no", "dk", "fi", "cz", "jp", "ru",
}

const (
	consoleFallback = "This console cannot use that layout. English (US) will be used for installation and sign-in."
	consoleCleared  = "The keyboard layout changed. For safety, enter your passwords again."
)

type consoleKeyboard struct {
	// apply is nil on an old ISO or a terminal controlled by another system.
	apply  func(context.Context, string) error
	remote bool
}

func localKeyboard(in *os.File) consoleKeyboard {
	info, err := in.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return consoleKeyboard{remote: true}
	}
	// Linux virtual terminals are /dev/tty[1-63] (major 4). Never change
	// the kernel map from a PTY or serial session: it does not map its keys.
	dev := info.Sys().(*syscall.Stat_t).Rdev
	if dev < 0x401 || dev > 0x43f {
		return consoleKeyboard{remote: true}
	}
	if _, err := os.Stat("/usr/bin/ckbcomp"); err != nil {
		return consoleKeyboard{}
	}
	tty := fmt.Sprintf("/dev/tty%d", dev-0x400)
	return consoleKeyboard{apply: func(ctx context.Context, spec string) error {
		data, err := exec.CommandContext(ctx, "/usr/bin/ckbcomp", consoleKeymapArgs(spec)...).Output()
		if err != nil {
			return err
		}
		load := exec.CommandContext(ctx, "/usr/bin/loadkeys", "-C", tty, "-u", "-c", "-")
		load.Stdin = consoleMapInput(spec, data)
		return load.Run()
	}}
}

func consoleKeymapArgs(spec string) []string {
	layout, variant, _ := strings.Cut(spec, ":")
	args := []string{"-model", "pc105", layout}
	if variant != "" {
		args = append(args, variant)
	}
	return args
}

func consoleMapInput(spec string, keymap []byte) io.Reader {
	suffix := "\n"
	switch spec {
	case "us":
		// loadkeys leaves omitted keycodes intact in each loaded table.
		// Clear the ABNT2/JIS keys at every modifier level. Keep this
		// reset in sync with snosi's firn-wifi helper.
		suffix += "keycode 89 = VoidSymbol\nkeycode 124 = VoidSymbol\n"
	// ckbcomp deliberately converts XKB's spacing acute to an apostrophe.
	// Override only the affected Linux keycode and modifier level so the
	// keys match graphical sign-in without changing apostrophes or dead keys.
	case "de:nodeadkeys":
		suffix += "plain keycode 13 = U+00B4\n"
	case "br":
		suffix += "altgr keycode 26 = U+00B4\n"
	case "se":
		suffix += "altgr keycode 43 = U+00B4\n"
	}

	// UTF-8 ckbcomp output contains dead keys but no compose table.
	// Supply kbd's standard Latin-1 pairs (including French and German
	// accents) on each switch rather than clearing the table with -c alone
	// or inheriting whatever a previous program happened to leave behind.
	return io.MultiReader(bytes.NewReader(keymap), strings.NewReader(suffix+"compose as usual\n"))
}

func (w *wizard) setKeyboard(spec string) {
	if spec == w.c.keyboard {
		return
	}
	if w.c.passphrase != "" || w.c.mokPassword != "" || w.c.password != "" {
		w.keyboardNotice = strings.TrimSpace(w.keyboardNotice + " " + consoleCleared)
	}
	w.c.keyboard = spec
	w.c.passphrase, w.c.mokPassword, w.c.password = "", "", ""
	w.c.unlockKeyboard = bootcimg.UnlockKeyboard{}
}

func (w *wizard) enableConsoleWiFi(available func() bool) {
	if w.keyboard.apply != nil && available() {
		w.consoleWiFi = consolewifi.Lock
		w.configureWiFi = consolewifi.Configure
	}
}

func (w *wizard) lockPasswordKeyboard(ctx context.Context) (unlock func(), quit bool, err error) {
	if w.consoleWiFi == nil {
		return func() {}, false, nil
	}
	for {
		unlock, err := w.consoleWiFi()
		if err == nil {
			return unlock, false, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, fmt.Errorf("could not reserve the console keyboard: %w", err)
		}
		quit, err := w.page(ctx, busyKeyboardForm())
		if quit || err != nil {
			return nil, quit, err
		}
	}
}

func busyKeyboardForm() *huh.Form {
	return huh.NewForm(huh.NewGroup(huh.NewNote().Title("Console keyboard in use").
		Description("Quit the Wi-Fi tool on the other console, then press Enter to retry. No password has been requested.").
		Next(true).NextLabel("Retry")))
}

func (w *wizard) setUnlockKeyboard(k bootcimg.UnlockKeyboard) {
	if k != w.c.unlockKeyboard && w.c.passphrase != "" {
		w.c.passphrase = ""
		w.keyboardNotice = strings.TrimSpace(w.keyboardNotice + " " + consoleCleared)
	}
	w.c.unlockKeyboard = k
}

func (w *wizard) securityPage(ctx context.Context) (quit bool, err error) {
	var keyboard bootcimg.UnlockKeyboard
	bootloader := ""
	if w.c.advancedImage {
		bootloader = w.c.bootloader
	}
	if layout := bootcimg.StartupLayout(bootloader, w.c.keyboard); layout != "" &&
		w.keyboard.apply != nil && w.c.entry.CosignPubKey != "" {
		if quit, err := w.refreshCorePreview(ctx); quit || err != nil {
			return quit, err
		}
		if w.preview.ref == w.c.entry.Ref && w.preview.unlockRef != "" {
			keyboard = bootcimg.UnlockKeyboard{Ref: w.preview.unlockRef, Layout: layout}
		}
	}
	unlock, quit, err := w.lockPasswordKeyboard(ctx)
	if quit || err != nil {
		return quit, err
	}
	defer unlock()
	if w.keyboard.apply != nil {
		if keyboard.Layout != "" && keyboard.Layout != "us" {
			if err := w.keyboard.apply(ctx, keyboard.Layout); err != nil {
				keyboard = bootcimg.UnlockKeyboard{}
				w.keyboardNotice = "Could not switch the console for the disk passphrase. Use English (US)."
			} else {
				defer func() {
					if restoreErr := w.keyboard.apply(context.WithoutCancel(ctx), "us"); restoreErr != nil {
						quit, err = false, errors.New("could not restore the console to English (US); restart the installer")
					}
				}()
			}
		}
		if keyboard.Layout == "" || keyboard.Layout == "us" {
			if err := w.keyboard.apply(context.WithoutCancel(ctx), "us"); err != nil {
				return false, errors.New("could not switch this console to English (US); no disk passphrase was requested")
			}
		}
	}
	w.setUnlockKeyboard(keyboard)
	return w.page(ctx, w.securityForm())
}

func (w *wizard) mokPage(ctx context.Context) (bool, error) {
	unlock, quit, err := w.lockPasswordKeyboard(ctx)
	if quit || err != nil {
		return quit, err
	}
	defer unlock()
	if w.keyboard.apply != nil {
		if err := w.keyboard.apply(ctx, "us"); err != nil {
			return false, errors.New("could not switch this console to English (US); no MOK password was requested")
		}
	}
	return w.page(ctx, w.mokForm())
}

func (w *wizard) userPage(ctx context.Context) (quit bool, err error) {
	unlock, quit, err := w.lockPasswordKeyboard(ctx)
	if quit || err != nil {
		return quit, err
	}
	defer unlock()
	if w.consoleWiFi != nil && w.c.keyboard == "us" {
		// A Wi-Fi attempt between pages may have failed to restore the map.
		if err := w.keyboard.apply(ctx, "us"); err != nil {
			return false, errors.New("could not restore English (US); no account password was requested")
		}
	}
	if w.keyboard.apply != nil && w.c.keyboard != "us" {
		// loadkeys can fail after setting some keys. Reload the entire US
		// map before offering any password field on the failure path.
		if err := w.keyboard.apply(ctx, w.c.keyboard); err != nil {
			if restoreErr := w.keyboard.apply(context.WithoutCancel(ctx), "us"); restoreErr != nil {
				return false, errors.New("could not restore English (US); no account password was requested")
			}
			w.keyboardNotice = consoleFallback
			w.setKeyboard("us")
			// Collect any cleared MOK and disk passwords before Account.
			if w.opts.Machine.SecureBoot {
				return false, errRetryMOK
			}
			return false, errPageBack
		}
		defer func() {
			if restoreErr := w.keyboard.apply(context.WithoutCancel(ctx), "us"); restoreErr != nil {
				err = errors.New("could not restore the console to English (US); restart the installer")
				quit = false
			}
		}()
	}
	return w.page(ctx, w.userForm())
}

func consoleKeyboardLabel(layout consolewifi.Layout) string {
	code := layout.Spec
	// The console's filter matches literal substrings of the label.
	if code == "us:intl" {
		code += "; us intl"
	}
	return layout.Name + " [" + code + "]"
}

func (w *wizard) keyboardField() huh.Field {
	if w.keyboard.remote {
		return huh.NewInput().Title("Keyboard layout").
			Description("Choose the sign-in layout (XKB, e.g. de or us:intl). Type the account password with that layout active on your computer.").
			Placeholder("us").Suggestions(terminalKeyboardSuggestions).Value(&w.keyboardChoice).
			Validate(w.skipWhenBacking(validateKeyboardInput))
	}
	if w.keyboard.apply == nil {
		return huh.NewNote().Title("Keyboard layout").
			Description("This installer cannot switch the console layout. Sign-in will use English (US).").Next(true)
	}
	layouts := consolewifi.Layouts()
	options := make([]huh.Option[string], 0, len(layouts))
	for _, layout := range layouts {
		options = append(options, huh.NewOption(consoleKeyboardLabel(layout), layout.Spec))
	}
	return huh.NewSelect[string]().Title("Keyboard layout").
		Description("Used for your account password and sign-in. The disk passphrase field names its own layout. MokManager uses English (US). " + w.keyboardNotice).
		Options(options...).Value(&w.keyboardChoice)
}

func consoleLayoutName(spec string) string {
	if layout, ok := consolewifi.LookupLayout(spec); ok {
		return layout.Name
	}
	return "English (US)"
}

func (w *wizard) startupKeyboardHelp(local string) string {
	if w.keyboard.remote {
		return "The startup prompt reads physical keys as English (US). Switch your computer to English (US) for this password, or use characters you know how to type on that layout."
	}
	return local
}

func (w *wizard) accountKeyboardHelp() string {
	if w.keyboard.remote {
		return "Type with " + w.c.keyboard + " active on your computer, as you will at sign-in. " + w.keyboardNotice
	}
	return "Use the same keys here and at sign-in. Layout: " + consoleLayoutName(w.c.keyboard) + ". Use characters you can type directly; some dead-key combinations differ at sign-in. " + w.keyboardNotice
}

func (w *wizard) welcomePage(ctx context.Context) (bool, error) {
	w.keyboardChoice = w.c.keyboard
	quit, err := w.page(ctx, w.welcomeForm())
	if quit || err != nil {
		return quit, err
	}
	spec := strings.TrimSpace(w.keyboardChoice)
	if spec == "" {
		spec = "us"
	}
	_, consoleSupported := consolewifi.LookupLayout(spec)
	if (w.keyboard.remote && recipe.ValidateKeyboard(spec) == nil) ||
		(w.keyboard.apply != nil && consoleSupported) {
		if spec != w.c.keyboard {
			w.keyboardNotice = ""
		}
		w.setKeyboard(spec)
	}
	if w.configureWiFi == nil {
		return false, nil
	}
	result := ""
	for {
		connect := false
		quit, err := w.page(ctx, w.networkForm(&connect, result))
		if quit || err != nil || !connect {
			return quit, err
		}
		// The network form has exited and released the VT. Never pass it
		// any password; nmtui has direct terminal input and output.
		if err := w.configureWiFi(ctx, w.c.keyboard); ctx.Err() != nil {
			return false, ctx.Err()
		} else if err != nil {
			result = "Wi-Fi did not finish. Retry or plug in Ethernet."
		} else {
			result = "Continue when connected, or open Wi-Fi again."
		}
	}
}
