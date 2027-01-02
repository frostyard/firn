// Package installer is firn's graphical installer (ADR-0021): a mouse- and
// keyboard-driven wizard drawn with mygo's native UI. Like the TUI it is a
// recipe generator that runs firn's pipeline in-process; it adds no
// contract of its own.
package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/catalog"
	"github.com/frostyard/firn/internal/consolewifi"
	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/platform"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

// Options configures one run of the installer.
type Options struct {
	// Demo simulates the machine and the install: nothing is probed and no
	// disk is touched.
	Demo bool
	// SecureBoot, TPM and UEFI override detection: auto, on or off.
	SecureBoot, TPM, UEFI string
	// Appearance is "light" or "dark"; empty follows the desktop.
	Appearance string
	// Version is firn's version, for the progress protocol's start event.
	Version string
	// Kiosk is installer media mode: Close and Ctrl+Q do nothing, and the
	// end screen offers restart, power off or the console installer.
	Kiosk bool
}

// recipeRoot owns real sessions: under /run, so no recipe or plaintext
// secret survives a reboot of the installer environment.
const recipeRoot = "/run/firn"

type page int

const (
	pageWelcome page = iota
	pageImage
	pageStorage
	pageRegion
	pageMOK
	pageSecurity
	pageAccount
	pageApps
	pageReview
	pageInstall
	pageCount
)

// pageMeta is how a page presents itself in the sidebar and header.
var pageMeta = [pageCount]struct {
	nav, title, subtitle, icon string
}{
	pageWelcome:  {"Welcome", "Welcome", "", iconHome},
	pageImage:    {"System", "Choose your system", catalog.SystemChoiceHint, iconMonitor},
	pageStorage:  {"Storage", "Where should it go?", "Choose the disk to install to and how to format it.", iconDrive},
	pageMOK:      {"Secure Boot", "Trust the boot key", "Choose how to trust the key that starts this system.", iconShield},
	pageSecurity: {"Security", "Protect your data", "Encrypt the disk so its contents stay private if the computer is lost or stolen.", iconLock},
	pageRegion:   {"Region", "Name and region", "Name this computer and set its language and time zone.", iconGlobe},
	pageAccount:  {"Account", "Create your account", "This is the account you will sign in with.", iconUser},
	pageApps:     {"Apps", "Choose your apps", "Install Flatpak apps along with the system.", iconPackage},
	pageReview:   {"Review", "Ready to install", "Check your choices.", iconList},
	pageInstall:  {"Install", "Installing", "", iconDownload},
}

// app is the installer's state. The view reads it on the main thread; other
// goroutines change it only through post. After a change the view follows
// rev (changed).
type app struct {
	be      backend
	machine machineInfo
	catalog []catalog.Entry
	notices []string
	lists   regionLists
	kb      keyboardSession

	session     string
	placeholder string
	// oldSessions are earlier sessions kept for inspection (a failed
	// attempt's recipe) and, in the demo, removed on exit.
	oldSessions []string
	// persisted is set once recipe.toml is written: the session then stays
	// for the printed headless command until the environment reboots.
	persisted bool

	page      page
	furthest  page
	attempted [pageCount]bool
	c         choices
	errs      fieldErrors
	// refused is the last attempt to continue that a page refused (refuse).
	refused refusal
	// controls are the controls of the fields made so far, by field.
	controls map[string]ui.Element
	// groupsField includes the error below the input, so both can scroll into view.
	groupsField     ui.Element
	permissionsOpen bool

	// focusWanted is the field to focus as its control is made, or "".
	focusWanted string
	// refusing is set while refuse moves the focus.
	refusing bool

	networkRef   string
	network      networkState
	networkBusy  bool
	networkProbe bootcimg.Prober
	consoleWiFi  bool

	disks        []diskInfo
	disksErr     string
	disksLoading bool
	// disksScanned is set after the first scan, the only one that may
	// choose a disk by itself; later scans never switch the user's choice.
	disksScanned bool
	diskChoice   disk.Selection
	// diskNotice says why the chosen disk was cleared.
	diskNotice string

	preview        corePreview
	previewLoading string // the ref being inspected, or ""

	reviewed   []byte
	installErr string

	inst          installState
	cancelInstall context.CancelFunc
	// pipelineDone is closed once the install's pipeline has returned,
	// its cleanups unwound.
	pipelineDone chan struct{}
	// quitWhenDone quits once a running install, canceled by a signal or
	// a quit request, has finished unwinding.
	quitWhenDone bool
	// forceQuit lets a signal close the window while a recovery key is pending.
	forceQuit bool
	signals   int
	// kiosk is installer media mode (Options.Kiosk): the window closes only
	// when leaving is set or a signal forces it.
	kiosk bool
	// leaving is set just before the app's own "Use the console installer"
	// quits, the one kiosk exit that closes the window.
	leaving bool
	// The speech boot entry keeps passwords masked so Orca cannot read them aloud.
	screenReaderBoot bool

	themeMode   int // 0 follows the desktop, 1 light, 2 dark
	showHelp    bool
	confirmOpen bool
	confirmText string
	// A confirmation attempt stays tied to this disk even if the person
	// closes the dialog to go back and rescan.
	confirmStarted bool
	// The review asks for a fresh confirmation after a scan invalidates an attempt.
	confirmInvalidated bool
	// diskTouched says that an earlier install attempt may have changed a disk.
	diskTouched bool
	askQuit     bool
	askConsole  bool
	askCancel   bool
	closeDenied bool
	keySave     recoverySave
	keyAck      chan struct{} // closed on the UI thread after a successful check
	keyCtx      context.Context
	keyTarget   recoveryTarget
	keyUSB      recoveryUSB
	keyUSBDone  chan struct{} // closed after a scan or temporary mount has finished
	showSecret  bool
	advancedSSH bool
	userSSH     bool
	recipeOpen  bool
	status      string

	ctx  context.Context
	post func(func())
	// quit closes the window, asking OnClose; quitApp quits the whole
	// application, asking OnBeforeQuit. Tests replace both.
	quit    func()
	quitApp func()
	// t is the window's theme, Frostyard or Frostyard light.
	t *ui.Theme
	// rev is the state's revision, which changed bumps; tick moves on each
	// second while an install runs.
	rev, tick *ui.Signal[int]
}

// Run probes the machine, opens the installer window and returns when it
// closes.
func Run(o Options) error {
	a, err := newApp(o)
	if err != nil {
		return err
	}
	defer a.cleanup()
	mygo.App.WhenReady(func() { a.startWindow() })
	err = mygo.App.Run()
	a.shutdown()
	return err
}

const (
	windowMinWidth  = 760
	windowMinHeight = 520
)

// openWindow passes the requested size and limits to the native constructor.
func (a *app) openWindow(create func(mygo.WindowOptions) *mygo.Window, workArea func() mygo.Rectangle) *mygo.Window {
	// Ask for a size that fits before the window manager places the window.
	// On X11, the requested (not the later clamped) size sets its position.
	width, height := 1120, 760
	if area := workArea(); area.Width > 0 && area.Height > 0 {
		width, height = min(width, area.Width), min(height, area.Height)
	}
	return create(mygo.WindowOptions{
		Title:  welcomeTitle,
		Width:  width,
		Height: height,
		// Leave space for window decorations and desktop panels at 800×600.
		MinWidth:  windowMinWidth,
		MinHeight: windowMinHeight,
		Content:   ui.View(a.view),
	})
}

// startWindow shows the installer and starts its first connection or disk check.
// It runs on the main thread once the application is ready.
func (a *app) startWindow() *mygo.Window {
	win := a.openWindow(mygo.NewWindow, func() mygo.Rectangle { return mygo.Screen.PrimaryDisplay().WorkArea })
	a.post = func(fn func()) {
		win.Update(func() {
			fn()
			a.changed()
		})
	}
	a.quit = win.Close
	// The window stays while an install runs, including its recovery-key
	// check: closing the window would lose the pending key.
	win.OnClose(func(e *mygo.CloseEvent) {
		if !a.closeAllowed() {
			e.PreventDefault()
			a.changed()
		}
	})
	// Any other quit cancels a running install and waits for its cleanups;
	// in kiosk mode it does nothing.
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if a.beforeQuitPrevented() {
			e.PreventDefault()
			a.changed()
		}
	})
	a.takeSignals()
	a.keyboardReady()
	if a.networkRef != "" {
		a.checkNetwork()
		a.changed()
	} else {
		a.rescan()
	}
	if a.page > pageImage {
		a.refreshPreview()
	}
	return win
}

// takeSignals replaces mygo's SIGINT and SIGTERM handling, which quits at
// once and exits outright on a second signal. An installer must instead
// cancel a running install and quit only after its cleanups have closed
// the mounts and encrypted volumes it opened.
func (a *app) takeSignals() {
	var sigs []os.Signal
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM} {
		// Keep signals the parent ignores ignored, as mygo does.
		if !signal.Ignored(sig) {
			sigs = append(sigs, sig)
		}
	}
	if len(sigs) == 0 {
		return
	}
	signal.Reset(sigs...)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	post := a.post
	go func() {
		for range ch {
			post(a.onSignal)
		}
	}()
}

// onSignal handles SIGINT or SIGTERM on the main thread.
func (a *app) onSignal() {
	a.signals++
	switch {
	case a.keyPending() && a.signals == 1:
		a.closeDenied = true // a second signal quits after cancel and cleanup
	case a.installing():
		a.quitWhenDone = true
		a.cancel()
	default:
		a.forceQuit = true
		a.quitApp()
	}
}

// shutdown makes sure no install outlives the window: if the event loop
// ended with the pipeline still running, cancel it and wait for its
// cleanups to unwind, as the TUI does.
func (a *app) shutdown() {
	if a.cancelInstall != nil && a.pipelineDone != nil {
		a.cancelInstall()
		<-a.pipelineDone
	}
	if a.keyUSBDone != nil {
		<-a.keyUSBDone
	}
}

func (a *app) keyPending() bool { return a.inst.recoveryKey != "" }

// closeAllowed decides a request to close the window. In kiosk mode it is
// refused without a word, unless the app is leaving for the console installer
// or a signal forces the quit. Otherwise it is refused, with an explanation,
// while an install runs or a recovery key waits to be checked, unless a
// signal forces the quit.
func (a *app) closeAllowed() bool {
	if a.kioskHolds() {
		return false
	}
	if a.installing() || (a.keyPending() && !a.forceQuit) {
		a.closeDenied = true
		return false
	}
	return true
}

// kioskHolds reports whether kiosk mode refuses a close or quit request: it
// always does, but for the app's own exit to the console installer and the
// quit a signal forces.
func (a *app) kioskHolds() bool { return a.kiosk && !a.leaving && !a.forceQuit }

// beforeQuitPrevented decides a quit of the whole application. Kiosk mode
// refuses ordinary quit requests silently. Outside kiosk mode a pending key
// holds an ordinary quit; otherwise a running install is canceled and the
// quit waits until its cleanups have unwound.
func (a *app) beforeQuitPrevented() bool {
	if a.kioskHolds() {
		return true
	}
	if a.keyPending() && !a.forceQuit {
		a.closeDenied = true
		return true
	}
	if a.installing() {
		a.quitWhenDone = true
		a.cancel()
		return true
	}
	return false
}

func newApp(o Options) (*app, error) {
	m, err := probeMachine(o)
	if err != nil {
		return nil, err
	}
	useIcons()
	entries, warn := catalog.Load()
	a := &app{
		machine: m,
		catalog: entries,
		ctx:     context.Background(),
		inst:    newInstallState(),
		post:    func(fn func()) { fn() },
		quit:    func() {},
		quitApp: mygo.App.Quit,
		kiosk:   o.Kiosk,

		controls: map[string]ui.Element{},

		rev:  ui.NewSignal(0),
		tick: ui.NewSignal(0),

		screenReaderBoot: os.Getenv("FIRN_SCREEN_READER") != "",
	}
	a.configureWelcomeNetwork(o, consolewifi.Available)
	if warn != nil {
		a.notices = append(a.notices, warn.Error())
	}
	switch o.Appearance {
	case "", "auto":
	case "light":
		a.themeMode = 1
	case "dark":
		a.themeMode = 2
	default:
		return nil, fmt.Errorf("--appearance must be light or dark; got %q", o.Appearance)
	}
	if o.Demo {
		a.be = newDemoBackend(m)
	} else {
		r := runner.New()
		a.be = &realBackend{machine: m, runner: r}
		a.keyUSB = localRecoveryUSB{runner: r}
	}
	if err := a.openSession(); err != nil {
		return nil, err
	}
	if o.Demo {
		// The demo machine has no installer medium, so its catalog's
		// signing key is a stand-in that keeps the recipe valid.
		if err := a.useDemoKey(); err != nil {
			return nil, err
		}
	}
	zoneinfo := m.env.ZoneinfoDir
	sess := detectSession(os.Getenv, zoneinfo, "/etc/localtime", "/etc/default/keyboard")
	a.lists = loadRegionLists(zoneinfo, "/usr/share/i18n/SUPPORTED", "/usr/share/X11/xkb/rules/base.lst")
	a.c = defaultChoices(a.catalog[0], sess, m.env.TPM)
	if err := a.startKeyboard(o); err != nil {
		a.cleanup()
		return nil, err
	}
	return a, nil
}

func (a *app) configureWelcomeNetwork(o Options, wifiAvailable func() bool) {
	if o.Kiosk && !o.Demo {
		a.networkRef = stockRegistryRef(a.catalog)
		a.networkProbe = bootcimg.HTTPRegistryProbe
		a.consoleWiFi = wifiAvailable()
	}
}

// probeMachine resolves the machine facts, honoring overrides. The demo
// machine is UEFI with a TPM and Secure Boot off unless overridden.
func probeMachine(o Options) (machineInfo, error) {
	m := machineInfo{
		env:     recipe.Env{ZoneinfoDir: "/usr/share/zoneinfo"},
		version: o.Version,
		demo:    o.Demo,
	}
	probe := func(name, v string, real func() bool, demo bool) (bool, error) {
		switch v {
		case "", "auto":
			if o.Demo {
				return demo, nil
			}
			return real(), nil
		case "on":
			return true, nil
		case "off":
			return false, nil
		}
		return false, fmt.Errorf("--%s must be auto, on, or off; got %q", name, v)
	}
	var err error
	if m.env.SecureBoot, err = probe("secure-boot", o.SecureBoot, platform.SecureBoot, false); err != nil {
		return m, err
	}
	if m.env.TPM, err = probe("tpm", o.TPM, platform.TPM2, true); err != nil {
		return m, err
	}
	if m.uefi, err = probe("uefi", o.UEFI, platform.UEFI, true); err != nil {
		return m, err
	}
	return m, nil
}

func newSession(root string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "gui-session-")
}

func (a *app) useDemoKey() error {
	dir, err := os.MkdirTemp("", "firn-gui-demo-key-")
	if err != nil {
		return err
	}
	a.oldSessions = append(a.oldSessions, dir)
	key := filepath.Join(dir, "cosign.pub")
	if err := os.WriteFile(key, []byte("-----BEGIN PUBLIC KEY-----\ndemo\n-----END PUBLIC KEY-----\n"), 0o644); err != nil {
		return err
	}
	for i := range a.catalog {
		if a.catalog[i].CosignPubKey != "" {
			a.catalog[i].CosignPubKey = key
		}
	}
	return nil
}

// cleanup removes abandoned sessions. A persisted real session stays for
// the headless reproduction command, as the TUI's does; the demo leaves
// nothing behind.
func (a *app) cleanup() {
	if a.machine.demo {
		for _, dir := range append(a.oldSessions, a.session) {
			_ = os.RemoveAll(dir)
		}
		return
	}
	if !a.persisted && a.session != "" {
		_ = os.RemoveAll(a.session)
	}
}

func (a *app) installing() bool { return a.inst.phase == phaseRunning }

// --- background work ---

// rescan lists disks in the background, keeping the choice only if the
// same disk is still usable.
func (a *app) rescan() {
	if a.disksLoading {
		return
	}
	a.disksLoading = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		disks, err := a.be.Disks(ctx)
		a.post(func() { a.setDisks(disks, err) })
	}()
}

// setDisks records a scan. Only the first scan chooses a disk by itself,
// the first usable one; a later scan never moves the choice to another
// disk. When the chosen disk is gone, changed or refused, the choice is cleared with
// a notice, so the user picks the target again.
func (a *app) setDisks(disks []diskInfo, err error) {
	// Any rescan closes the confirmation and forgets the typed path, changed
	// disk or not, so a typed path never confirms a disk the dialog did not
	// show. Only warn if someone already opened the confirmation.
	a.confirmOpen, a.confirmText = false, ""
	a.confirmInvalidated = a.confirmInvalidated || a.confirmStarted
	a.confirmStarted = false
	a.disksLoading = false
	a.disks, a.disksErr = disks, ""
	if err != nil {
		a.disksErr = err.Error()
		return
	}
	first := !a.disksScanned
	a.disksScanned = true
	if prev := a.c.disk; prev != "" {
		for _, d := range disks {
			if d.Path != prev {
				continue
			}
			switch {
			case d.Selection() != a.diskChoice:
				a.setDiskChoice(disk.Selection{})
				a.diskNotice = disk.ChoiceChangedMessage(prev)
			case d.refused != "":
				a.setDiskChoice(disk.Selection{})
				a.diskNotice = fmt.Sprintf("%s can no longer be used (%s). Choose the disk to install to.", prev, d.refused)
			}
			return
		}
		a.setDiskChoice(disk.Selection{})
		a.diskNotice = prev + " is no longer present. Choose the disk to install to."
		return
	}
	if !first {
		return
	}
	for _, d := range disks {
		if d.refused == "" && !d.plan.NeedsConsent() {
			a.setDiskChoice(d.Selection())
			return
		}
	}
}

// setDiskChoice updates both the reviewed recipe path and its in-memory
// identity. It only takes a snapshot from a disk the picker actually shows.
func (a *app) setDiskChoice(choice disk.Selection) {
	if a.diskChoice != choice {
		a.confirmStarted, a.confirmInvalidated = false, false
	}
	a.diskChoice = choice
	a.c.disk = choice.Path
}

func (a *app) refusedDisks() map[string]string {
	out := make(map[string]string, len(a.disks))
	for _, d := range a.disks {
		if d.refused != "" {
			out[d.Path] = d.refused
		}
	}
	return out
}

// refreshPreview inspects the chosen image's core Flatpak set when the
// preview describes another image and no inspection of it is running.
func (a *app) refreshPreview() {
	ref, key := a.c.entry.Ref, a.c.entry.CosignPubKey
	if a.preview.ref == ref || a.previewLoading == ref {
		return
	}
	a.previewLoading = ref
	go func() {
		p := a.be.InspectCore(a.ctx, ref, key)
		a.post(func() { a.setPreview(p) })
	}()
}

// setPreview records an inspection and applies the image's initial
// core-flatpaks selection once (ADR-0019): on whenever the toggle is
// offered, off when there is no set to offer.
func (a *app) setPreview(p corePreview) {
	if a.previewLoading == p.ref {
		a.previewLoading = ""
	}
	if p.ref != a.c.entry.Ref {
		return // the user chose another image meanwhile
	}
	a.preview = p
	switch p.state {
	case corePreviewNone, corePreviewInvalid:
		a.c.coreFlatpaks = false
	default:
		if a.c.coreRef != p.ref {
			a.c.coreFlatpaks = true
		}
	}
	a.c.coreRef = p.ref
	if a.page == pageReview {
		a.prepareReview()
	}
}

// --- validation and navigation ---

// validate recomputes every field problem for the current choices, adding
// what only the app knows: whether the chosen image's app list has been read
// (its initial selection depends on it) and whether the machine is UEFI.
func (a *app) validate() fieldErrors {
	errs := validateChoices(a.c, a.machine.env, a.placeholder, a.refusedDisks())
	// A running or failed scan leaves no disk to install to (chosenDisk).
	if _, ok := a.chosenDisk(); !ok && a.refusedDisks()[a.c.disk] == "" {
		errs[fieldDisk] = fieldError{msg: a.noDiskReason(), required: true}
	}
	if a.preview.ref != a.c.entry.Ref {
		errs[fieldCorePreview] = fieldError{msg: "Reading this image's app list…", required: true}
	}
	if !a.machine.uefi {
		errs[fieldUEFI] = fieldError{msg: sentence(platform.RequireUEFI(false).Error())}
	}
	if msg := a.networkBlocker(); msg != "" {
		errs[fieldNetwork] = fieldError{msg: msg}
	}
	return errs
}

// noDiskReason says why there is no disk to install to, and what to do.
func (a *app) noDiskReason() string {
	switch {
	case a.disksLoading:
		return "Still looking for disks. Wait for the scan to finish."
	case a.disksErr != "":
		return "Could not list disks: " + sentence(a.disksErr) + " Rescan to try again."
	case len(a.disks) == 0:
		return "No disks found. Connect a disk, then rescan."
	case !a.diskUsable():
		return "None of these disks can be used. Connect another disk, then rescan."
	}
	return chooseDisk
}

// diskUsable reports whether the disk list has a disk that can be chosen.
func (a *app) diskUsable() bool {
	return slices.ContainsFunc(a.disks, func(d diskInfo) bool { return d.refused == "" })
}

// errText is the message to show under field: a wrong value at once, a
// missing one after the user tried to leave the page.
func (a *app) errText(field string) string {
	e, ok := a.errs[field]
	if !ok || (e.required && !a.attempted[pageOf(field)]) {
		return ""
	}
	return e.msg
}

func (a *app) pageValid(p page) bool { return len(a.errs.onPage(p)) == 0 }

// canReach reports whether the sidebar or Alt+number may jump to p: a page
// already visited, with every page before it complete.
func (a *app) canReach(p page) bool {
	if a.page == pageInstall || p >= pageInstall || p > a.furthest {
		return false
	}
	if p > pageWelcome && a.kb.canChoose() && a.c.keyboard != a.kb.chosen {
		return false // Continue on Welcome first to commit the new layout.
	}
	for q := pageWelcome; q < p; q++ {
		if !a.pageValid(q) {
			return false
		}
	}
	return true
}

func (a *app) goTo(p page) {
	if p == pageSecurity && a.page != pageSecurity {
		a.prepareUnlockKeyboard()
	}
	if a.switchKeyboard(p) {
		return
	}
	if p > pageImage && p < pageInstall {
		a.refreshPreview() // past the image page, its app list is needed
	}
	if p == pageReview {
		a.prepareReview()
	}
	a.page = p
	a.focusWanted = ""
	if p > a.furthest {
		a.furthest = p
	}
}

// next advances when the page is complete, and otherwise shows its errors and
// takes the user to the first (refuse).
func (a *app) next() {
	switch a.page {
	case pageInstall:
		return
	case pageReview:
		a.openConfirm()
		return
	}
	if a.refuseThrough(a.page) {
		return
	}
	if a.page == pageWelcome {
		a.chooseKeyboard()
	}
	a.goTo(a.page + 1)
}

func (a *app) back() {
	if a.page > pageWelcome && a.page < pageInstall {
		a.goTo(a.page - 1)
	}
}

func (a *app) jump(p page) {
	if a.canReach(p) {
		a.goTo(p)
	}
}

func (a *app) prepareReview() {
	a.installErr = ""
	data, err := reviewBytes(a.c, a.machine.env.SecureBoot, a.session)
	if err != nil {
		a.reviewed = nil
		a.installErr = err.Error()
		return
	}
	a.reviewed = data
}

// cannotStart introduces an error of preparing the install.
const cannotStart = "Could not start the install: "

func (a *app) openConfirm() {
	if a.refuseThrough(pageReview) {
		return
	}
	if a.reviewed == nil {
		a.sayRefused(cannotStart + a.installErr)
		return
	}
	a.confirmText = ""
	a.confirmInvalidated = false
	a.confirmOpen, a.confirmStarted = true, true
}

// --- install ---

func (a *app) startInstall() {
	a.confirmOpen = false
	if a.installing() || a.cancelInstall != nil {
		return // one install at a time: Enter and a click can land together
	}
	d, ok := a.chosenDisk()
	if !ok {
		return
	}
	selected := a.diskChoice
	var plan *disk.ReleasePlan
	if d.plan.NeedsConsent() {
		plan = &d.plan
	}
	path, l, err := persist(a.c, a.machine.env, a.session, a.reviewed)
	if err != nil {
		a.installErr = err.Error()
		if cerr := cleanupSecretFiles(a.session); cerr != nil {
			a.installErr += "; " + cerr.Error()
		}
		a.sayRefused(cannotStart + a.installErr)
		return
	}
	a.persisted = true
	a.inst = newInstallState()
	a.inst.phase = phaseRunning
	a.inst.recipePath = path
	a.inst.started = time.Now()
	a.keySave = recoverySave{}
	a.keyTarget = recoveryTarget{selection: selected, devno: d.Devno}
	a.page = pageInstall

	ctx, cancel := context.WithCancel(a.ctx)
	a.keyCtx = ctx
	a.cancelInstall = cancel
	done := make(chan struct{})
	a.pipelineDone = done
	ch := progress.NewChannel(64)
	ack := make(chan struct{})
	a.keyAck = ack
	emit := progress.WaitForKeyAcknowledgement(ctx, ch, ack)
	var pipeErr error
	go func() {
		defer close(done)
		defer func() { _ = ch.Close() }()
		pipeErr = a.be.Install(ctx, l, selected, plan, emit)
	}()
	// The consumer keeps draining after the window is gone (posts are then
	// dropped), so the pipeline never blocks on a full channel.
	go func() {
		for e := range ch.Events() {
			a.post(func() {
				if _, ok := e.(progress.RecoveryKey); ok {
					if a.inst.canceling {
						return // don't reveal a key for an already canceled install
					}
					a.askCancel = false // show the key, not a stale stop prompt
				}
				a.inst.apply(e)
			})
		}
		<-done
		err := pipeErr
		a.post(func() {
			a.inst.finish(err)
			cancel()
			a.cancelInstall = nil
			a.keyCtx = nil
			a.keyAck = nil
			a.forgetRecoveryKey()
			if a.quitWhenDone {
				a.forceQuit = true
				a.quitApp()
			}
		})
	}()
}

func (a *app) cancel() {
	a.askCancel = false
	if a.cancelInstall != nil && a.installing() {
		a.inst.canceling = true
		a.cancelInstall()
	}
}

// retry returns to the review after a failure, or to the disk picker when
// the selected identity could not be verified. The next attempt persists
// into a fresh session.
func (a *app) retry() {
	if err := a.openSession(); err != nil {
		a.installErr = err.Error()
	}
	diskChanged := a.inst.errCode == progress.CodeDiskChoiceChanged
	releaseBlocked := a.inst.errCode == progress.CodeDiskReleaseBlocked
	a.diskTouched = a.diskTouched || a.inst.diskTouched
	a.inst = newInstallState()
	a.persisted = false
	if diskChanged {
		a.diskNotice = disk.ChoiceChangedMessage(a.c.disk)
		a.setDiskChoice(disk.Selection{})
		a.disks = nil // do not offer the stale scan for reselection
		a.goTo(pageStorage)
		a.rescan()
		return
	}
	if releaseBlocked {
		a.goTo(pageStorage)
		a.rescan()
		return
	}
	a.goTo(pageReview)
}

// openSession starts a private session directory with the placeholder file
// live validation points every secret at.
func (a *app) openSession() error {
	var dir string
	var err error
	if a.machine.demo {
		dir, err = os.MkdirTemp("", "firn-gui-demo-")
	} else {
		dir, err = newSession(recipeRoot)
	}
	if err != nil {
		return fmt.Errorf("create installer session: %w", err)
	}
	placeholder, err := writeSecretFile(dir, ".placeholder", "placeholder")
	if err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	if a.session != "" {
		a.oldSessions = append(a.oldSessions, a.session)
	}
	a.session, a.placeholder = dir, placeholder
	return nil
}

// exitHeld refuses a restart, a power off or an exit while an install runs or
// a recovery key waits to be checked (progress protocol, recovery-key
// disclosure), and shows why.
func (a *app) exitHeld() bool {
	if a.installing() || a.keyPending() {
		a.closeDenied = true
		return true
	}
	return false
}

func (a *app) reboot() {
	if a.exitHeld() {
		return
	}
	if a.machine.demo {
		a.status = "Demo mode: this is where the computer would restart."
		return
	}
	if err := a.be.Reboot(); err != nil {
		a.status = "Could not restart: " + err.Error()
	}
}

// powerOff turns the computer off, as reboot restarts it.
func (a *app) powerOff() {
	if a.exitHeld() {
		return
	}
	if a.machine.demo {
		a.status = "Demo mode: this is where the computer would power off."
		return
	}
	if err := a.be.PowerOff(); err != nil {
		a.status = "Could not power off: " + err.Error()
	}
}

// useConsole leaves for the console installer, kiosk mode's way out:
// firn-gui exits 0 and the installer medium's firn-gui.service starts the
// TUI on the console. Mid-wizard it asks first, as the answers would be lost,
// and in the speech boot entry always, as speech would stop.
func (a *app) useConsole() {
	switch {
	case !a.kiosk:
	case a.exitHeld():
	case !a.screenReaderBoot && (a.page == pageWelcome || a.inst.phase != phaseIdle):
		a.leaveForConsole()
	default:
		a.askConsole = true
	}
}

// diskState says what happened to the disks before this install.
func (a *app) diskState() string {
	if a.diskTouched {
		return "An earlier install attempt may already have changed a disk."
	}
	return "Nothing has been written to disk."
}

// answersLost is what leaving in the middle of the wizard costs.
func (a *app) answersLost() string { return a.diskState() + " Your answers will be lost." }

// consoleWarning says what leaving for the console installer costs.
func (a *app) consoleWarning() string {
	var costs []string
	if a.screenReaderBoot {
		costs = append(costs, "Speech will stop. The console installer has no speech.")
	}
	if a.inst.phase == phaseIdle && a.furthest > pageWelcome {
		costs = append(costs, a.answersLost())
	}
	return strings.Join(costs, " ")
}

// leaveForConsole closes the window, which the kiosk lets through.
func (a *app) leaveForConsole() {
	if a.exitHeld() {
		return
	}
	a.leaving = true
	a.quit()
}

func (a *app) requestQuit() {
	switch {
	case a.installing(), a.keyPending():
		a.closeDenied = true
	case a.page == pageWelcome || a.inst.phase != phaseIdle:
		a.quit()
	default:
		a.askQuit = true
	}
}

// --- the view ---

// The view is built once and follows the app's state through rev, its
// revision: changed bumps it after every change, from a handler, a key or
// the work a post brings back, and the parts that show state follow it.
// The app's state stays plain Go; signals only connect it to the controls
// that edit it (bind).

// changed applies what follows from the state, revalidates it and has the
// view follow it. Call it after changing the app's state outside a handler
// made with act.
func (a *app) changed() {
	if a.c.advanced && a.machine.env.SecureBoot {
		// firn's key enrollment stages a signed systemd-boot chain.
		a.c.bootloader = "systemd"
	}
	a.c.checkUnlockKeyboard()
	if a.c.disk != "" {
		a.diskNotice = "" // the user chose again
	}
	a.errs = a.validate()
	a.rev.Set(a.rev.Peek() + 1)
}

// act makes a handler of fn: it decides on fresh errors, and the view
// follows what it changed.
func (a *app) act(fn func()) func() {
	return func() {
		if a.leaving {
			return
		}
		a.errs = a.validate()
		fn()
		a.changed()
	}
}

// follow makes what fn makes again whenever the app's state changes. Keep
// text inputs out of it: they bind their own signals (bind), and remaking
// them on every keystroke would lose the caret and the input method's text.
func (a *app) follow(fn func()) {
	ui.Dynamic(func() {
		a.rev.Get()
		fn()
	})
}

// shows reports cond, following the app's state: for ui.Show.
func (a *app) shows(cond func() bool) func() bool {
	return func() bool {
		a.rev.Get()
		return cond()
	}
}

// bind connects a control to a value of the app's state: the signal it
// returns follows get, and what the control writes to it goes through set.
// It lasts as long as the component calling it.
func bind[T comparable](a *app, get func() T, set func(T)) *ui.Signal[T] {
	sig := ui.NewSignal(get())
	ui.Watch(func() T {
		a.rev.Get()
		return get()
	}, func(v, _ T) { sig.Set(v) })
	ui.Watch(sig.Get, func(v, _ T) {
		if v == get() {
			return
		}
		set(v)
		a.changed()
		if now := get(); now != v {
			sig.Set(now) // set refused or changed it
		}
	})
	return sig
}

// flag binds a boolean of the app's state.
func (a *app) flag(p *bool) *ui.Signal[bool] {
	return bind(a, func() bool { return *p }, func(v bool) { *p = v })
}

// text binds a string of the app's state.
func (a *app) text(p *string) *ui.Signal[string] {
	return bind(a, func() string { return *p }, func(v string) { *p = v })
}

func (a *app) view() {
	c := ui.Current()
	// A chosen appearance is set before the kit adapts, so that the kit
	// keeps it and only adds what high contrast asks for.
	type look struct {
		mode int
		p    ui.Preferences
	}
	ui.Watch(func() look {
		a.rev.Get()
		return look{a.themeMode, c.Preferences()}
	}, func(l, _ look) {
		if l.mode == 0 {
			return
		}
		p := l.p
		p.Accent = s.Color{}
		c.SetTheme(frostui.FrostyardTheme(l.mode == 2).WithPreferences(p))
	})
	frostui.Adapt()
	ui.Watch(c.Theme, func(t, _ *ui.Theme) { a.t = t })
	a.errs = a.validate()
	a.announceChanges(c)
	a.shortcuts()
	a.ticker()

	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(s.Palette.Background)).Children(func() {
		a.follow(a.sidebar)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
			ui.DynamicOn(func() page {
				a.rev.Get()
				return a.page
			}, a.wizardPage)
		})
	})
	a.dialogs()
}

// Every page puts its content in the same Tab stop, including pages whose
// content has no focusable controls. Its action bar stays outside the scroll.
func (a *app) wizardPage(p page) {
	if p != pageWelcome {
		a.follow(a.header)
	}
	ui.ScrollView().Style(s.Grow(1)).Label("Page content").Focusable().Children(func() {
		if p == pageWelcome {
			a.welcomePage()
			return
		}
		ui.Column().Style(wizardPadding(4, 32), s.Gap(frostui.SpaceL), s.MaxWidth(880), s.Align(s.Stretch)).Children(func() {
			a.pageBody(p)
		})
	})
	if p == pageWelcome {
		a.welcomeFooter()
	} else {
		a.follow(a.footer)
	}
}

// ticker moves the install page's elapsed time on each second while an
// install runs.
func (a *app) ticker() {
	c := ui.Current()
	var stop func()
	var tick func()
	tick = func() {
		a.tick.Set(a.tick.Peek() + 1)
		stop = nil
		if a.installing() {
			stop = c.After(time.Second, tick)
		}
	}
	ui.Watch(a.shows(a.installing), func(on, _ bool) {
		if stop != nil {
			stop()
			stop = nil
		}
		if on {
			stop = c.After(time.Second, tick)
		}
	})
	ui.OnCleanup(func() {
		if stop != nil {
			stop()
		}
	})
}

func (a *app) pageBody(p page) {
	switch p {
	case pageImage:
		a.imagePage()
	case pageStorage:
		a.storagePage()
	case pageMOK:
		a.mokPage()
	case pageSecurity:
		a.securityPage()
	case pageRegion:
		a.regionPage()
	case pageAccount:
		a.accountPage()
	case pageApps:
		a.appsPage()
	case pageReview:
		a.reviewPage()
	case pageInstall:
		a.installPage()
	}
}

// sidebar is the window's rail, on the kit's chrome: the brand, the steps
// and the window's tools.
func (a *app) sidebar() {
	t := ui.Current().Theme()
	k := frostui.ColorsOf(t)
	ui.Column().Style(wizardLayout(s.Width(frostui.RailWidth), s.Width(184)), s.NoShrink(true), s.Padding(frostui.SpaceL, frostui.SpaceS), s.Gap(2), s.Align(s.Stretch),
		s.Background(k.Chrome), s.BorderWidth(0, 1, 0, 0), s.BorderColor(t.Border)).Children(func() {
		ui.Row().Style(s.Gap(10), s.Padding(frostui.SpaceXS, 10, frostui.SpaceXL), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Row().Style(s.Size(36, 36), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				gradientFill(k)).Children(func() {
				ui.Icon(logo).Style(s.FontSize(22), s.TextColor(k.OnGradient))
			})
			ui.Column().Children(func() {
				systemChosen := a.furthest >= pageStorage
				title := "Installer"
				if systemChosen {
					title = "snosi"
				}
				size := frostui.TextSize(17)
				ui.Text(title).Style(s.FontSize(size), s.FontWeight(720), s.LetterSpacing(-0.04*size), s.SingleLine(true))
				if systemChosen {
					frostui.Caption("Installer").Style(s.SingleLine(true))
				}
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Align(s.Stretch), s.Gap(2)).Children(func() {
			frostui.Label("Steps").Style(s.Padding(frostui.SpaceXS, 10, 6)).Role(ui.RoleHeading)
			for pg := pageWelcome; pg < pageCount; pg++ {
				a.stepItem(t, pg)
			}
		})
		if a.machine.demo {
			ui.Row().Style(s.Gap(10), s.Padding(10, 12), s.Radius(frostui.RadiusChip), s.Align(s.Start), s.NoShrink(true), toneFace(frostui.Warning)).Children(func() {
				frostui.Icon(iconSparkle).Style(s.TextColor(t.Warning), s.NoShrink(true))
				ui.Column().Style(s.Gap(1), s.Shrink(1)).Children(func() {
					frostui.Strong("Demo mode").Style(s.TextColor(t.Warning))
					frostui.Caption("Nothing is written to disk.")
				})
			})
		}
		ui.Row().Style(s.Gap(frostui.SpaceXS), s.Padding(10, 2, 0), s.Align(s.Center), s.NoShrink(true), s.Wrap(true)).Children(func() {
			frostui.IconButton(iconKeyboard, "Keyboard shortcuts (F1)").OnClick(a.act(func() { a.showHelp = true }))
			themeIcon, themeTip := iconMoon, "Dark appearance (Ctrl+Shift+L)"
			if t.Dark {
				themeIcon, themeTip = iconSun, "Light appearance (Ctrl+Shift+L)"
			}
			frostui.IconButton(themeIcon, themeTip).OnClick(a.act(a.toggleTheme))
			if a.kiosk && a.inst.phase == phaseIdle {
				frostui.IconButton(iconTerminal, "Use the console installer (Ctrl+Shift+T)").OnClick(a.act(a.useConsole))
			}
			ui.Spacer()
			v := a.machine.version
			if v == "" {
				v = "dev"
			}
			frostui.Caption("firn " + v).Style(s.SingleLine(true))
		})
	})
}

func (a *app) toggleTheme() {
	if a.t != nil && a.t.Dark {
		a.themeMode = 1
	} else {
		a.themeMode = 2
	}
}

// stepItem is one step of the rail: done, current, or ahead. The current
// step is the kit's selected row: the selected fill, an accent rule on its
// leading edge and the selected text.
func (a *app) stepItem(t *ui.Theme, pg page) {
	k := frostui.ColorsOf(t)
	current := pg == a.page
	done := (pg < a.page && a.pageValid(pg)) || (pg == pageInstall && a.inst.phase == phaseDone)
	reachable := a.canReach(pg) && !current
	// Only steps the user can jump to are buttons; the rest are labels, so
	// Tab skips them and they keep full contrast.
	var row ui.Element
	if reachable {
		row = ui.ButtonBase().Label(pageMeta[pg].nav).
			Tooltip(fmt.Sprintf("Go to %s (Alt+%d)", pageMeta[pg].nav, int(pg)+1)).
			Style(s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover))).
			OnClick(a.act(func() { a.jump(pg) }))
	} else {
		row = ui.Row()
	}
	// Every row has the rule's width, so the current one does not shift.
	row = row.Key(pg).Style(s.Gap(10), s.Padding(7, 10), s.Radius(0), s.Align(s.Center), s.Justify(s.Start),
		s.BorderWidth(0, 0, 0, 1), s.BorderColor(s.Transparent))
	color := t.Text
	switch {
	case current:
		row = row.Style(s.Background(k.SelectedFill), s.BorderColor(t.Accent))
		color = k.SelectedText
	case !done:
		color = t.TextMuted
	}
	row.Children(func() {
		frostui.Icon(pageMeta[pg].icon).Style(s.TextColor(color), s.NoShrink(true))
		label := ui.Text(pageMeta[pg].nav).Style(s.FontSize(frostui.TextSize(13.5)), s.TextColor(color), s.Grow(1), s.SingleLine(true))
		if current {
			label.Style(s.FontWeight(600))
		}
		if done {
			frostui.Icon(iconCheck).Style(s.TextColor(t.Success)).Label("Done")
		}
	})
}

func (a *app) header() {
	meta := pageMeta[a.page]
	ui.Column().Style(wizardPadding(28, 18), s.Gap(6), s.MaxWidth(880), s.NoShrink(true)).Children(func() {
		if a.page < pageInstall {
			frostui.Label(fmt.Sprintf("Step %d of %d", int(a.page), int(pageReview)))
		}
		title, subtitle := meta.title, meta.subtitle
		if a.page == pageInstall {
			title, subtitle = a.installHeadline()
		}
		if a.page == pageReview {
			subtitle += " " + a.diskState()
		}
		frostui.Title(title).Role(ui.RoleHeading)
		if subtitle != "" {
			frostui.Muted(subtitle).Style(s.FontSize(frostui.TextSize(13.5)))
		}
		if notice := a.keyboardNotice(); notice != "" {
			frostui.Toned(notice, frostui.Warning)
		}
	})
}

// footerRow styles the fixed action bar shared by Welcome and the other pages.
func footerRow() ui.Element {
	return ui.Row().Style(wizardPadding(12, 12), s.Gap(10), s.Align(s.Center), s.NoShrink(true),
		s.Background(themed(frostui.Chrome)), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))
}

// footer holds the page's actions and their keyboard hints.
func (a *app) footer() {
	if a.page == pageInstall && a.inst.phase == phaseDone {
		c := ui.Current()
		ui.Show(func() bool { return pinRestartChecklist(c) }, a.fixedRestartChecklist)
	}
	footerRow().Children(func() {
		if a.page == pageInstall {
			a.installFooter()
			return
		}
		size := ui.Current().Size()
		ui.Show(func() bool { return size.Get().Width >= compactWizardWidth }, func() {
			ui.Row().Style(s.Gap(14), s.Align(s.Center)).Children(func() {
				hint := func(label string, combo ...string) {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						frostui.Shortcut(combo...)
						frostui.Caption(label).Style(s.SingleLine(true))
					})
				}
				hint("Back", "Alt", "←")
				hint("Continue", "Alt", "→")
				hint("Shortcuts", "F1")
			})
		})
		ui.Spacer()
		if msg := a.blockedHint(); msg != "" {
			frostui.Toned(msg, frostui.Danger)
		}
		frostui.LabeledButton(iconArrowLeft, "Back", false).OnClick(a.act(a.back))
		if a.page == pageReview {
			dangerButton("Install…", iconDownload).Tooltip("Erase the disk and install (Ctrl+Enter)").OnClick(a.act(a.next))
		} else {
			// A press leaves the focus where it is: next decides where it goes,
			// and what is said, once it knows whether the page can continue.
			gradientButton("Continue", iconArrowRight).Tooltip("Continue (Alt+→ or Ctrl+Enter)").KeepFocus().OnClick(a.act(a.next))
		}
	})
}

// blockedHint explains, after a failed attempt to continue, how many fields
// need attention.
func (a *app) blockedHint() string {
	if !a.attempted[a.page] {
		return ""
	}
	if n := len(a.errs.onPage(a.page)); n > 0 {
		if n == 1 {
			return "1 field needs attention"
		}
		return fmt.Sprintf("%d fields need attention", n)
	}
	return ""
}

// shortcuts binds the window's keyboard shortcuts, once: each decides by
// the state when its key is pressed. Text inputs leave Alt with the arrows
// and the function keys alone, so these work while typing.
func (a *app) shortcuts() {
	key := func(mods ui.Modifiers, k ui.Key, fn func()) { ui.Shortcut(mods, k, a.act(fn)) }
	help := func() { a.showHelp = true }
	key(0, ui.KeyF1, help)
	key(ui.Ctrl, ui.KeySlash, help)
	key(ui.Ctrl|ui.Shift, ui.KeySlash, help)
	key(ui.Ctrl|ui.Shift, ui.KeyL, a.toggleTheme)
	if a.kiosk {
		a.kioskShortcuts(key)
	} else {
		key(ui.Ctrl, ui.KeyQ, a.requestQuit)
	}
	onPages := func(fn func()) func() {
		return func() {
			if a.page != pageInstall {
				fn()
			}
		}
	}
	key(ui.Alt, ui.KeyRight, onPages(a.next))
	key(0, ui.KeyForward, onPages(a.next))
	key(ui.Ctrl, ui.KeyEnter, onPages(a.next))
	key(ui.Alt, ui.KeyLeft, onPages(a.back))
	key(0, ui.KeyBack, onPages(a.back))
	digits := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, k := range digits {
		key(ui.Alt, k, onPages(func() { a.jump(page(i)) }))
	}
	rescan := func() {
		if a.page == pageStorage {
			a.rescan()
		}
	}
	key(ui.Ctrl, ui.KeyR, rescan)
	key(0, ui.KeyF5, rescan)
}

// kioskShortcuts binds the shortcuts of kiosk mode. The console installer is
// open to every page; restarting and powering off only to an outcome screen.
func (a *app) kioskShortcuts(key func(ui.Modifiers, ui.Key, func())) {
	key(ui.Ctrl|ui.Shift, ui.KeyT, a.useConsole)
	key(ui.Ctrl|ui.Shift, ui.KeyR, func() {
		if a.outcomeShown() {
			a.reboot()
		}
	})
	key(ui.Ctrl|ui.Shift, ui.KeyP, func() {
		if a.outcomeShown() {
			a.powerOff()
		}
	})
}

// outcomeShown reports whether the install page shows how the install ended.
func (a *app) outcomeShown() bool {
	return a.page == pageInstall && a.inst.phase != phaseIdle && a.inst.phase != phaseRunning
}

// helpShortcuts lists every shortcut, for the help overlay. Kiosk mode has no
// Ctrl+Q, and adds its own.
func helpShortcuts(kiosk bool) []frostui.ShortcutEntry {
	if !kiosk {
		return shortcutList
	}
	var out []frostui.ShortcutEntry
	for _, e := range shortcutList {
		if e.Title != quitTitle {
			out = append(out, e)
		}
	}
	return append(out,
		frostui.ShortcutEntry{Group: "Window", Title: "Use the console installer", Keys: []string{"Ctrl", "Shift", "T"}},
		frostui.ShortcutEntry{Group: "Window", Title: "Restart (when the install has ended)", Keys: []string{"Ctrl", "Shift", "R"}},
		frostui.ShortcutEntry{Group: "Window", Title: "Power off (when the install has ended)", Keys: []string{"Ctrl", "Shift", "P"}},
	)
}

const quitTitle = "Quit the installer"

// shortcutList is every shortcut outside kiosk mode.
var shortcutList = []frostui.ShortcutEntry{
	{Group: "Steps", Title: "Continue to the next step", Keys: []string{"Alt", "→"}},
	{Group: "Steps", Title: "Continue, or install from the review", Keys: []string{"Ctrl", "Enter"}},
	{Group: "Steps", Title: "Go back a step", Keys: []string{"Alt", "←"}},
	{Group: "Steps", Title: "Jump to a step you have reached", Keys: []string{"Alt", fmt.Sprintf("1…%d", pageReview+1)}},
	{Group: "On a page", Title: "Move to the next control (Shift+Tab: previous)", Keys: []string{"Tab"}},
	{Group: "On a page", Title: "Choose among cards and options", Keys: []string{"↑", "↓"}},
	{Group: "On a page", Title: "Select a card, toggle a switch or check box", Keys: []string{"Space"}},
	{Group: "On a page", Title: "Rescan disks (Storage step; also F5)", Keys: []string{"Ctrl", "R"}},
	{Group: "Window", Title: "Switch between light and dark", Keys: []string{"Ctrl", "Shift", "L"}},
	{Group: "Window", Title: "Show this list (also Ctrl+/)", Keys: []string{"F1"}},
	{Group: "Window", Title: "Close a dialog, this one included", Keys: []string{"Esc"}},
	{Group: "Window", Title: quitTitle, Keys: []string{"Ctrl", "Q"}},
}

func (a *app) dialogs() {
	// Keep the title and Close in view, and scroll only the shortcut list.
	// MyGo's dialog otherwise grows to the natural height of its contents.
	ui.Dialog(a.flag(&a.showHelp), func(panel ui.Element) {
		panel.Style(s.Width(520), s.MaxWidth(s.Percent(100)), s.MinHeight(0), s.MaxHeight(s.Percent(100)), s.Gap(frostui.SpaceM), s.Align(s.Stretch)).Role(ui.RoleDialog).Label("Keyboard shortcuts")
		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			frostui.Icon(iconKeyboard).Style(s.TextColor(s.Palette.Accent))
			ui.Text("Keyboard shortcuts").Style(s.FontSize(frostui.TextSize(18)), s.FontWeight(s.Bold), s.Grow(1))
			ghostButton("").Label("Close").OnClick(a.act(func() { a.showHelp = false })).Children(func() {
				frostui.Icon(iconClose)
			})
		})
		// The overlay scrollbar must not cover the right-aligned keycaps.
		ui.ScrollView().Style(s.MinHeight(0), s.Gap(frostui.SpaceM), s.Align(s.Stretch), s.Padding(0, frostui.SpaceM, 0, 0)).
			Label("Shortcut list").Focusable().Children(frostui.ShortcutsBody(helpShortcuts(a.kiosk)))
	})

	a.confirmDialog()
	a.recoveryKeyDialog()

	ui.AlertDialog(a.flag(&a.askQuit), "Quit the installer?", a.live(a.answersLost),
		ui.AlertButton{Label: "Keep going"},
		ui.AlertButton{Label: "Quit", OnClick: a.act(func() { a.quit() })})
	ui.AlertDialog(a.flag(&a.askConsole), "Use the console installer?", a.live(a.consoleWarning),
		ui.AlertButton{Label: "Keep going"},
		ui.AlertButton{Label: "Use the console installer", OnClick: a.act(a.leaveForConsole)})
	ui.AlertDialog(a.flag(&a.askCancel), "Stop the installation?", "If partitioning has started, the disk may not boot. Storage that the installer already closed will stay closed.",
		ui.AlertButton{Label: "Keep installing"},
		ui.AlertButton{Label: "Stop", OnClick: a.act(a.cancel)})
	keyFirst := func() bool {
		a.rev.Get()
		return a.keyPending()
	}
	ui.AlertDialog(a.flag(&a.closeDenied),
		func() string {
			if keyFirst() {
				return "Save the recovery key first"
			}
			return "Installation in progress"
		},
		func() string {
			if keyFirst() {
				if a.installing() {
					return "Save and check a copy of the recovery key before continuing. Wait for the installation to finish before leaving the installer."
				}
				then := "close the installer"
				if a.kiosk {
					then = "restart, power off or use the console installer"
				}
				return "Save and check a copy of the recovery key before you " + then + "."
			}
			return "Wait for the installation to finish, or stop it first."
		},
		ui.AlertButton{Label: "OK"})
}
