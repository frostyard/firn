package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"github.com/charmbracelet/huh"

	"github.com/frostyard/firn/internal/recipe"
)

// Only offer mappings we intend to support on the Linux console. XKB has
// many more layouts than can be expressed as a kernel console keymap.
var consoleLayouts = []string{"us", "de", "de:nodeadkeys", "fr", "gb"}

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
		layout, variant, _ := strings.Cut(spec, ":")
		args := []string{"-model", "pc105", layout}
		if variant != "" {
			args = append(args, variant)
		}
		data, err := exec.CommandContext(ctx, "/usr/bin/ckbcomp", args...).Output()
		if err != nil {
			return err
		}
		load := exec.CommandContext(ctx, "/usr/bin/loadkeys", "-C", tty, "-u", "-c", "-")
		load.Stdin = withConsoleCompose(data)
		return load.Run()
	}}
}

func withConsoleCompose(keymap []byte) io.Reader {
	// UTF-8 ckbcomp output contains dead keys but no compose table.
	// Supply kbd's standard Latin-1 pairs (including French and German
	// accents) on each switch rather than clearing the table with -c alone
	// or inheriting whatever a previous program happened to leave behind.
	return io.MultiReader(bytes.NewReader(keymap), strings.NewReader("\ncompose as usual\n"))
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
}

func (w *wizard) securityPage(ctx context.Context) (bool, error) {
	if w.keyboard.apply != nil {
		if err := w.keyboard.apply(ctx, "us"); err != nil {
			return false, errors.New("could not switch this console to English (US); no disk or MOK password was requested")
		}
	}
	return w.page(ctx, w.securityForm())
}

func (w *wizard) userPage(ctx context.Context) (quit bool, err error) {
	if w.keyboard.apply != nil && w.c.keyboard != "us" {
		// loadkeys can fail after setting some keys. Reload the entire US
		// map before offering any password field on the failure path.
		if err := w.keyboard.apply(ctx, w.c.keyboard); err != nil {
			if restoreErr := w.keyboard.apply(context.WithoutCancel(ctx), "us"); restoreErr != nil {
				return false, errors.New("could not restore English (US); no account password was requested")
			}
			w.keyboardNotice = consoleFallback
			w.setKeyboard("us")
			// Revisit Security before Account so the cleared passwords are
			// collected again, even if going forward was the original intent.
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
	options := make([]huh.Option[string], 0, len(consoleLayouts))
	for _, spec := range consoleLayouts {
		options = append(options, huh.NewOption(consoleLayoutName(spec), spec))
	}
	return huh.NewSelect[string]().Title("Keyboard layout").
		Description("Used for your account password and sign-in. Disk unlock and MokManager use English (US). " + w.keyboardNotice).
		Options(options...).Value(&w.keyboardChoice)
}

func consoleLayoutName(spec string) string {
	switch spec {
	case "de":
		return "German"
	case "de:nodeadkeys":
		return "German (no dead keys)"
	case "fr":
		return "French"
	case "gb":
		return "English (UK)"
	default:
		return "English (US)"
	}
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

func (w *wizard) systemPage(ctx context.Context) (bool, error) {
	w.keyboardChoice = w.c.keyboard
	quit, err := w.page(ctx, w.systemForm())
	if quit || err != nil {
		return quit, err
	}
	spec := strings.TrimSpace(w.keyboardChoice)
	if spec == "" {
		spec = "us"
	}
	if (w.keyboard.remote && recipe.ValidateKeyboard(spec) == nil) ||
		(w.keyboard.apply != nil && slices.Contains(consoleLayouts, spec)) {
		if spec != w.c.keyboard {
			w.keyboardNotice = ""
		}
		w.setKeyboard(spec)
	}
	return false, nil
}
