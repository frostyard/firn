package installer

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/recipe"
)

const (
	keyboardSocketEnv      = "FIRN_KEYBOARD_SOCKET_V1"
	keyboardMaxState       = 1024 * 1024
	keyboardUS             = "us"
	keyboardCleared        = "The keyboard layout changed. For safety, enter your passwords again."
	keyboardFallback       = "That layout could not be used. English (US) will be used for the account password and sign-in."
	keyboardMissingKeys    = "That layout could not be confirmed to type all the letters, numbers and symbols needed by this installer. English (US) will be used for the account password and sign-in."
	keyboardLaunchFallback = "Could not switch keyboard layout. English (US) is active and will be installed. Type your account password using English (US)."
)

// The ISO supervisor is the only component that sets Cage's environment.
// The socket address is public to the session; its parent directory is 0700.
// The state goes directly between processes and is never put in a file,
// command line, environment variable, or diagnostic.
type keyboardSession struct {
	socket string
	active string
	chosen string
	notice string
	demo   bool
	// external marks a desktop that controls its own input. We can write
	// the chosen target layout there but cannot apply it to the live seat.
	external bool
	canType  func(string) bool
}

//go:embed keyboard-coverage.py
var keyboardCoverage string

// The supervisor checks that Cage can compile the keymap. Before committing
// an answer, Firn also checks that the map can type its required fields.
func keyboardCanType(spec string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", "-c", keyboardCoverage, spec).Run() == nil
}

func (k keyboardSession) managed() bool   { return k.socket != "" }
func (k keyboardSession) canChoose() bool { return k.managed() || k.external }

func (k keyboardSession) exchange(header string, state []byte) ([]byte, error) {
	c, err := net.DialTimeout("unix", k.socket, time.Second)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := io.WriteString(c, header+"\n"); err != nil {
		return nil, err
	}
	if _, err := c.Write(state); err != nil {
		return nil, err
	}
	if err := c.(*net.UnixConn).CloseWrite(); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(c, keyboardMaxState+257))
}

// Both frontends start from US. Only a negotiated compositor restart lets
// the live kiosk say it can type with another layout.
func (a *app) startKeyboard(o Options) error {
	a.kb = keyboardSession{active: keyboardUS, chosen: keyboardUS, demo: o.Demo, canType: keyboardCanType}
	if o.Demo {
		return nil
	}
	if !o.Kiosk {
		a.kb.external = true
		if a.c.keyboard == "" {
			a.c.keyboard = keyboardUS
		}
		a.kb.chosen = a.c.keyboard
		return nil
	}
	a.c.keyboard = keyboardUS
	a.kb.socket = os.Getenv(keyboardSocketEnv)
	if !a.kb.managed() {
		a.kb.notice = "This installer cannot switch layouts. English (US) is used here and at sign-in."
		return nil
	}
	response, err := a.kb.exchange("restore", nil)
	if err != nil {
		return errors.New("the installer could not contact the keyboard session")
	}
	layout, state, ok := bytes.Cut(response, []byte{'\n'})
	fallback := string(layout) == "fallback-us"
	if fallback {
		layout = []byte(keyboardUS)
	}
	if !ok || len(layout) == 0 || recipe.ValidateKeyboard(string(layout)) != nil || len(state) > keyboardMaxState {
		return errors.New("the keyboard session returned an invalid response")
	}
	a.kb.active = string(layout)
	if len(state) > 0 {
		if !a.decodeKeyboardState(state) || (!fallback && a.layoutFor(a.page) != a.kb.active) {
			return errors.New("the installer could not restore the keyboard session")
		}
		if fallback {
			a.kb.notice = keyboardLaunchFallback
			if a.clearPasswords() {
				a.kb.notice += " " + keyboardCleared
			}
			a.c.keyboard, a.kb.chosen = keyboardUS, keyboardUS
			// Collect cleared disk/MOK passwords again before Account.
			a.page = a.firstBootPasswordPage()
			if a.page == pageMOK {
				a.focusWanted = "security.mok"
			} else {
				a.focusWanted = "security.encryption"
			}
		}
		return nil
	}
	if fallback || a.kb.active != keyboardUS {
		return errors.New("the installer did not start with its English (US) layout")
	}
	return nil
}

func (a *app) keyboardReady() {
	if !a.kb.managed() {
		return
	}
	if response, err := a.kb.exchange("ready", nil); err != nil || string(response) != "ok" {
		a.kb.notice = strings.TrimSpace(a.kb.notice + " The installer could not confirm the keyboard session. Restart the installer if switching fails.")
	}
}

func (a *app) clearPasswords() bool {
	c := &a.c
	hadSecrets := c.passphrase != "" || c.passphraseConfirm != "" || c.mokPassword != "" ||
		c.mokConfirm != "" || c.password != "" || c.passwordConfirm != ""
	c.passphrase, c.passphraseConfirm = "", ""
	c.unlockKeyboard = bootcimg.UnlockKeyboard{}
	c.mokPassword, c.mokConfirm = "", ""
	c.password, c.passwordConfirm = "", ""
	a.hideSecrets()
	a.confirmOpen, a.confirmText, a.reviewed = false, "", nil
	return hadSecrets
}

func (a *app) chooseKeyboard() {
	if !a.kb.canChoose() {
		return
	}
	spec := strings.TrimSpace(a.c.keyboard)
	if spec == "" {
		spec = keyboardUS
	}
	if spec == a.kb.chosen {
		a.c.keyboard = spec
		return
	}
	a.kb.notice = ""
	switch {
	case recipe.ValidateKeyboard(spec) != nil:
		spec, a.kb.notice = keyboardUS, keyboardFallback
	case a.kb.external || spec == keyboardUS:
		// The desktop controls its own input, or Cage already started in US.
	default:
		if response, err := a.kb.exchange("check "+spec, nil); err != nil || string(response) != "ok" {
			spec, a.kb.notice = keyboardUS, keyboardFallback
		} else if !a.kb.canType(spec) {
			spec, a.kb.notice = keyboardUS, keyboardMissingKeys
		}
	}
	if spec != a.kb.chosen && a.clearPasswords() {
		a.kb.notice = strings.TrimSpace(a.kb.notice + " " + keyboardCleared)
	}
	a.c.keyboard, a.kb.chosen = spec, spec
}

func (a *app) keyboardNotice() string {
	if a.page > pageWelcome && a.page < pageInstall {
		return a.kb.notice
	}
	return ""
}

func (a *app) accountKeyboardHelp() string {
	if a.kb.demo {
		return "Keyboard: controlled by the desktop (demo)."
	}
	spec := a.kb.active
	if a.kb.external {
		spec = a.kb.chosen
	}
	name := a.lists.keyboardNames[spec]
	if spec == keyboardUS {
		name = "English (US)"
	} else if name == "" {
		name = spec
	}
	if a.kb.external {
		return "Type with " + name + " active on your computer, as you will at sign-in."
	}
	return "Use the same keys here and at sign-in. Keyboard: " + name + "."
}

func (c *choices) startupLayout() string {
	bootloader := ""
	if c.advanced {
		bootloader = c.bootloader
	}
	return bootcimg.StartupLayout(bootloader, c.keyboard)
}

func (c *choices) setUnlockKeyboard(k bootcimg.UnlockKeyboard) {
	if k != c.unlockKeyboard {
		c.passphrase, c.passphraseConfirm = "", ""
		c.unlockKeyboard = k
	}
}

func (c *choices) checkUnlockKeyboard() {
	if c.unlockKeyboard.Layout != "" && c.unlockKeyboard.Layout != c.startupLayout() {
		c.setUnlockKeyboard(bootcimg.UnlockKeyboard{})
	}
}

func (a *app) prepareUnlockKeyboard() {
	// Freeze the promise before asking Cage to switch, not when an async
	// preview arrives. An existing promise (also across a Cage restart)
	// is bound to its digest, not the current registry tag.
	a.c.checkUnlockKeyboard()
	if a.c.unlockKeyboard.Ref != "" || !a.kb.managed() || a.c.keyboard != a.kb.chosen ||
		a.c.entry.CosignPubKey == "" || a.preview.ref != a.c.entry.Ref || a.preview.unlockKey != a.c.entry.CosignPubKey || a.preview.unlockRef == "" {
		return
	}
	if layout := a.c.startupLayout(); layout != "" {
		if a.c.passphrase != "" || a.c.passphraseConfirm != "" {
			a.kb.notice = strings.TrimSpace(a.kb.notice + " " + keyboardCleared)
		}
		a.c.setUnlockKeyboard(bootcimg.UnlockKeyboard{Ref: a.preview.unlockRef, Layout: layout})
	}
}

// MokManager stays US. Disk passphrase entry can use a verified startup
// layout; Account, Apps and Review use the selected sign-in layout.
func (a *app) layoutFor(p page) string {
	if p == pageSecurity && a.c.unlockKeyboard.Layout != "" {
		return a.c.unlockKeyboard.Layout
	}
	if p >= pageAccount {
		return a.kb.chosen
	}
	return keyboardUS
}

func (a *app) switchKeyboard(p page) bool {
	if !a.kb.managed() || a.kb.active == a.layoutFor(p) {
		return false
	}
	if a.leaving {
		return true
	}
	var state bytes.Buffer
	enc := gob.NewEncoder(&state)
	for _, field := range a.keyboardFields(&p) {
		if err := enc.Encode(field); err != nil {
			a.kb.notice = "Could not save your choices for a keyboard switch. The layout has not changed."
			return true
		}
	}
	if response, err := a.kb.exchange("switch "+a.layoutFor(p), state.Bytes()); err == nil && string(response) == "ok" {
		a.leaving = true
		a.quitApp()
		return true
	}
	if a.kb.active != keyboardUS {
		// Do not show password fields if the active map could not be switched.
		a.kb.notice = "Could not switch the keyboard layout. The layout has not changed. Restart the installer if this continues."
		return true
	}
	a.kb.notice = keyboardFallback
	if a.clearPasswords() {
		a.kb.notice += " " + keyboardCleared
	}
	a.c.keyboard, a.kb.chosen = keyboardUS, keyboardUS
	// Now safe to advance with US, after returning to any cleared fields.
	a.goTo(a.firstBootPasswordPage())
	return true
}

func (a *app) firstBootPasswordPage() page {
	if a.machine.env.SecureBoot && a.c.mok == "enroll" {
		return pageMOK
	}
	return pageSecurity
}

// Keep the list in one place so encode/decode have the same shape. Preserve
// whether to ask for a fresh confirmation, not the dialog or typed path.
// No preview or install state is restored. The new process scans the disks
// before trusting the saved disk identity.
func (a *app) keyboardFields(destination *page) []any {
	c := &a.c
	return []any{destination, &a.furthest, &a.diskChoice, &a.disksScanned,
		&a.diskTouched, &a.themeMode, &a.advancedSSH, &a.permissionsOpen, &a.userSSH, &a.kb.chosen, &a.kb.notice,
		&c.entry, &c.advanced, &c.targetRef, &c.bootloader, &c.disk, &c.filesystem, &c.btrfsSubvolumes,
		&c.encryption, &c.unlockKeyboard, &c.passphrase, &c.passphraseConfirm, &c.mok, &c.mokPassword, &c.mokConfirm,
		&c.hostname, &c.hostnameAuto, &c.locale, &c.timezone, &c.keyboard, &c.rootSSHKey,
		&c.createUser, &c.fullname, &c.username, &c.usernameEdited, &c.password, &c.passwordConfirm,
		&c.groups, &c.extraGroups, &c.userSSHKey, &c.coreFlatpaks, &c.coreRef, &c.flatpaksRaw,
		&a.confirmStarted, &a.confirmInvalidated}
}

func (a *app) decodeKeyboardState(state []byte) bool {
	// Gob merges structs (including structs in slices) into the target and
	// omits zero fields. Never restore into defaults: an unchecked group
	// could otherwise pick up a default admin grant from the new process.
	a.c, a.diskChoice = choices{}, disk.Selection{}
	dec := gob.NewDecoder(bytes.NewReader(state))
	for _, field := range a.keyboardFields(&a.page) {
		if err := dec.Decode(field); err != nil {
			return false
		}
	}
	a.furthest = max(a.page, a.furthest)
	switch a.page {
	case pageMOK:
		a.focusWanted = "security.mok"
	case pageSecurity:
		a.focusWanted = "security.encryption"
	case pageWelcome:
		a.focusWanted = "system.keyboard"
	case pageStorage:
		a.focusWanted = fieldDisk
	}
	return a.page >= pageWelcome && a.furthest < pageInstall && a.c.keyboard == a.kb.chosen
}
