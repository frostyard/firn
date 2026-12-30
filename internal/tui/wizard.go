package tui

// The wizard is a recipe generator (ADR-0005/ADR-0007): it collects
// choices page by page and assembles a recipe.Recipe. The wizard marshals it
// once for review and returns those exact bytes for persistence and install.
// Spec rule 5 (recipe-schema) is enforced by round-tripping the reviewed bytes
// through recipe.Parse + recipe.Validate before returning them.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/consolewifi"
	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/platform"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

// WizardOpts carries what the wizard needs from the caller.
type WizardOpts struct {
	Runner     *runner.Runner
	Machine    recipe.Env
	UEFI       bool
	Catalog    []CatalogEntry
	Notices    []string
	SessionDir string
}

// WizardResult keeps the exact reviewed TOML and the selected disk's
// identity together. The identity travels separately from the recipe.
type WizardResult struct {
	Reviewed []byte
	Disk     disk.Selection
	Release  *disk.ReleasePlan
}

// RunWizard walks the user through building and confirming a recipe. A nil
// result means the user quit or aborted.
func RunWizard(ctx context.Context, o WizardOpts) (*WizardResult, error) {
	if err := platform.RequireUEFI(o.UEFI); err != nil {
		return nil, err
	}
	catalog := o.Catalog
	if len(catalog) == 0 {
		var warn error
		catalog, warn = LoadCatalog()
		if warn != nil {
			// Built-ins are returned alongside the warning. Put the
			// problem on the welcome page because stderr is journal-only
			// on the installer kiosk.
			o.Notices = append(o.Notices, warn.Error())
		}
	}
	if err := checkCatalog(catalog); err != nil {
		return nil, fmt.Errorf("tui: image catalog: %w", err)
	}
	if o.SessionDir == "" {
		return nil, errors.New("tui: wizard session directory is required")
	}
	w := &wizard{
		opts:       o,
		catalog:    catalog,
		theme:      huh.ThemeBase16(), // ANSI 16-color: safe on consoles and serial terminals
		secretsDir: o.SessionDir,
		keyboard:   localKeyboard(os.Stdin),
		c:          wizardChoices{keyboard: "us"},

		showProgress: showInspecting,
	}
	w.enableConsoleWiFi(consolewifi.Available)
	return w.run(ctx)
}

// wizard holds the flow state for one RunWizard call.
type wizard struct {
	opts           WizardOpts
	catalog        []CatalogEntry
	theme          *huh.Theme
	secretsDir     string
	c              wizardChoices
	keyboard       consoleKeyboard
	consoleWiFi    func() (unlock func(), err error)
	configureWiFi  func(context.Context, string) error
	keyboardChoice string
	keyboardNotice string
	// preview is the chosen image's core Flatpak set as last inspected by
	// the flatpaks page; it is display-only and never enters the recipe.
	preview corePreview
	// showProgress draws progress while the preview inspection runs; nil
	// (as in unit tests) runs the inspection inline.
	showProgress progressFunc
	// runPage drives the real page model with simulated input in tests.
	// Nil uses the interactive terminal.
	runPage func(context.Context, *wizardPageModel) (tea.Model, error)
	// backward is true while the user is navigating backward (Shift-Tab);
	// validators wrapped by skipWhenBacking then pass. It is set and cleared
	// by wizardPageModel.
	backward bool
}

// skipWhenBacking makes a live validator permissive during backward
// navigation: huh refuses to leave a group while any of its fields holds a
// validation error, which stranded users on a bad value (e.g. a password
// confirmation mismatch) with no way back to fix it. Forward navigation
// (Enter) still runs the real validator.
func (w *wizard) skipWhenBacking(fn func(string) error) func(string) error {
	return func(s string) error {
		if w.backward {
			return nil
		}
		return fn(s)
	}
}

type wizardPage int

const (
	pageWelcome wizardPage = iota
	pageImage
	pageAdvancedImage
	pageDisk
	pageFilesystem
	pageSystem
	pageMOK
	pageSecurity
	pageUser
	pageFlatpaks
	pageReview
)

var (
	errPageBack = errors.New("tui: previous page")
	errRetryMOK = errors.New("tui: re-enter the mok password after changing the keyboard")
)

// wizardChoices is everything the pages collect, kept apart from
// recipe.Recipe so assembly (choices -> recipe + secret files) is a pure
// function tests drive directly.
type wizardChoices struct {
	entry CatalogEntry
	// Advanced image/target fields. When advancedImage is false these are
	// ignored, so disabling the page after a revisit restores catalog/default
	// behavior without destroying the prior answers.
	advancedImage bool
	targetRef     string
	bootloader    string

	disk          string
	diskSelection disk.Selection
	diskPlan      disk.ReleasePlan

	// bootc filesystem choices.
	filesystem      string
	btrfsSubvolumes bool

	encryption     string
	passphrase     string // secret; never enters the recipe inline
	unlockKeyboard bootcimg.UnlockKeyboard
	mok            string // "", "enroll", or "skip" (Secure Boot only)
	mokPassword    string // secret

	hostname   string
	locale     string
	timezone   string
	keyboard   string
	rootSSHKey string

	createUser      bool
	userInitialized bool
	username        string
	fullname        string
	password        string // secret
	groups          []string
	extraGroups     string
	userSSHKey      string

	coreFlatpaks bool
	// coreFlatpaksInitialized marks the flatpaks page's initial selection
	// as applied; setEntry clears it when the image ref changes.
	coreFlatpaksInitialized bool
	flatpaksRaw             string
}

// run drives the page flow: welcome, then a collection pass (image, advanced
// image options, disk, filesystem, system, MOK (if Secure Boot), security, user, flatpaks), then
// the review / typed-confirmation / validation loop.
func (w *wizard) run(ctx context.Context) (*WizardResult, error) {
	if len(w.catalog) == 0 {
		return nil, errors.New("tui: image catalog is empty")
	}

	current := pageWelcome
	for {
		var quit bool
		var err error
		switch current {
		case pageWelcome:
			quit, err = w.welcomePage(ctx)
		case pageImage:
			quit, err = w.imagePage(ctx)
		case pageAdvancedImage:
			quit, err = w.page(ctx, w.advancedImageForm())
		case pageDisk:
			quit, err = w.diskPage(ctx)
		case pageFilesystem:
			quit, err = w.page(ctx, w.filesystemForm())
		case pageSystem:
			quit, err = w.page(ctx, w.systemForm())
		case pageMOK:
			if w.opts.Machine.SecureBoot {
				quit, err = w.mokPage(ctx)
			}
		case pageSecurity:
			quit, err = w.securityPage(ctx)
		case pageUser:
			quit, err = w.userPage(ctx)
		case pageFlatpaks:
			if quit, err = w.refreshCorePreview(ctx); !quit && err == nil {
				quit, err = w.page(ctx, w.flatpaksForm())
			}
		case pageReview:
			var action string
			var reviewed []byte
			action, reviewed, err = w.reviewLoop(ctx)
			if err == nil && reviewed != nil {
				choice := &WizardResult{Reviewed: reviewed, Disk: w.c.diskSelection}
				if w.c.diskPlan.NeedsConsent() {
					choice.Release = &w.c.diskPlan
				}
				return choice, nil
			}
			if err == nil {
				switch action {
				case actionStartOver:
					w.c = wizardChoices{keyboard: "us"}
					w.keyboardNotice = ""
				case actionEditKeyboard:
					// Keep the other answers; Welcome clears passwords only if
					// the user commits a different keyboard.
				default:
					return nil, nil
				}
				current = pageWelcome
				continue
			}
		}

		if quit {
			return nil, nil
		}
		if errors.Is(err, errRetryMOK) {
			current = pageMOK
			continue
		}
		if errors.Is(err, errPageBack) {
			current = previousPage(current)
			if current == pageMOK && !w.opts.Machine.SecureBoot {
				current = pageSystem
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		current++
	}
}

func previousPage(current wizardPage) wizardPage {
	if current <= pageWelcome {
		return pageWelcome
	}
	return current - 1
}

// reviewLoop shows the assembled recipe, requires the typed disk-path
// confirmation, and validates the result. A validation issue at this
// point is a wizard bug: it is displayed on a second review pass, and if
// it persists the issues are returned as an error (spec rule 5 says this
// must be unreachable).
func (w *wizard) reviewLoop(ctx context.Context) (next string, result []byte, err error) {
	defer func() {
		if result != nil {
			return
		}
		if cleanupErr := cleanupSecretFiles(w.secretsDir); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	var issues []recipe.Issue
	retried := false
	for {
		rec, err := assembleRecipe(w.c, w.secretsDir)
		if err != nil {
			return "", nil, err
		}
		reviewed, err := marshalAssembled(rec)
		if err != nil {
			return "", nil, err
		}
		action := actionInstall
		quit, err := w.page(ctx, w.reviewForm(string(reviewed), issues, &action))
		if quit || err != nil {
			return "", nil, err
		}
		if action != actionInstall {
			return action, nil, nil
		}
		if quit, err := w.runForm(ctx, w.confirmForm(), &releaseReview{plan: w.c.diskPlan, width: 80, height: 24}); quit || err != nil {
			if errors.Is(err, errPageBack) {
				continue
			}
			return "", nil, err
		}
		issues = validateAssembled(reviewed, w.opts.Machine)
		if len(issues) == 0 {
			return "", reviewed, nil
		}
		if retried {
			return "", nil, issuesError(issues)
		}
		retried = true // loop back to review with the issues displayed
	}
}

const (
	passphraseSecretName = "passphrase"
	mokSecretName        = "mok-password"
	userSecretName       = "user-password"
)

var generatedSecretNames = []string{passphraseSecretName, mokSecretName, userSecretName}

func cleanupSecretFiles(dir string) error {
	var errs []error
	for _, name := range generatedSecretNames {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("tui: removing abandoned secret %s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}

// page runs one huh form, translating a user abort (Ctrl+C) into
// quit=true and a context cancellation into its error.
func (w *wizard) page(ctx context.Context, f *huh.Form) (bool, error) {
	return w.runForm(ctx, f, nil)
}

func (w *wizard) runForm(ctx context.Context, f *huh.Form, review *releaseReview) (quit bool, err error) {
	// huh renders to os.Stderr by default (huh form.go: tea.WithOutput
	// (os.Stderr)). On the installer kiosk, systemd routes the unit's
	// stderr to the journal while the TTY is stdout — so the wizard was
	// invisible on every console and fully present in the journal
	// (root-caused on the incus VGA demo, 2026-08-12: /dev/vcs1 blank,
	// journal full of frames). Render to the TTY explicitly.
	// Leave Esc to the fields (for example, a select's clear-filter key).
	f.WithTheme(w.theme)
	f.SubmitCmd = tea.Quit
	f.CancelCmd = tea.Quit // StateAborted distinguishes a stop from submission.
	m := &wizardPageModel{form: f, backward: &w.backward, review: review}
	var result tea.Model
	if w.runPage != nil {
		result, err = w.runPage(ctx, m)
	} else {
		result, err = tea.NewProgram(m,
			tea.WithContext(ctx),
			tea.WithoutSignalHandler(), // the command owns SIGINT/SIGTERM
			tea.WithInput(os.Stdin),
			tea.WithOutput(os.Stdout),
			tea.WithReportFocus(),
		).Run()
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, tea.ErrInterrupted) {
		return true, nil
	}
	if errors.Is(err, tea.ErrProgramKilled) {
		return false, huh.ErrTimeout
	}
	if err != nil {
		return false, fmt.Errorf("huh: %w", err)
	}
	finished, ok := result.(*wizardPageModel)
	if !ok {
		return false, fmt.Errorf("tui: unexpected wizard form model %T", result)
	}
	if finished.back {
		return false, errPageBack
	}
	if f.State == huh.StateAborted {
		return true, nil
	}
	return false, nil
}

type wizardPageModel struct {
	form   *huh.Form
	first  huh.Field
	back   bool
	review *releaseReview
	// backward is shared with the validators (wizard.skipWhenBacking); nil
	// when the form has no backward-aware validators.
	backward *bool
}

func (m *wizardPageModel) Init() tea.Cmd {
	return m.form.Init()
}

func (m *wizardPageModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	focused := m.form.GetFocusedField()
	if m.first == nil && focused != nil && !focused.Skip() {
		m.first = focused
	}
	if m.review != nil && m.review.update(msg, m.form.View()) {
		return m, nil
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		backward := key.Type == tea.KeyShiftTab
		if backward && m.first != nil && focused == m.first {
			m.back = true
			return m, tea.Quit
		}
		if m.backward != nil {
			*m.backward = backward
		}
	}
	updated, cmd := m.form.Update(msg)
	m.form = updated.(*huh.Form)
	return m, cmd
}

func (m *wizardPageModel) View() string {
	form := m.form.View()
	if m.review == nil || m.form.State != huh.StateNormal {
		return form
	}
	return m.review.view(form)
}

// releaseReview scrolls only the details. The peer warning and typed form
// always stay on screen together; pager keys never consume typed letters.
type releaseReview struct {
	plan                  disk.ReleasePlan
	width, height, offset int
}

func (r *releaseReview) layout(form string) (fixed string, lines []string, rows int) {
	const maxWarningLines = 3
	fixed = strings.TrimRight(form, "\n")
	details := r.plan.Details()
	if warning := r.plan.OtherDisksWarning(); warning != "" {
		wrapped := ansi.Wrap(warning, r.width, "")
		if strings.Count(wrapped, "\n") >= maxWarningLines {
			details = warning + "\n\n" + details
			wrapped = ansi.Wrap("Other disks affected: their shared storage can stop working. See all affected paths in the release plan below.", r.width, "")
		}
		fixed += "\n" + wrapped
	}
	if details == "" {
		return fixed, nil, 0
	}
	lines = strings.Split(ansi.Wrap(details, r.width, "/:.-"), "\n")
	// Reserve one separator and one line for the pager hint after the form.
	rows = max(0, r.height-strings.Count(fixed, "\n")-3)
	return fixed, lines, rows
}

func (r *releaseReview) view(form string) string {
	fixed, lines, rows := r.layout(form)
	if rows == 0 || len(lines) == 0 {
		return fixed
	}
	start := min(r.offset, max(0, len(lines)-rows))
	end := min(start+rows, len(lines))
	hint := "Release plan"
	if len(lines) > rows {
		hint = fmt.Sprintf("Release plan (%d-%d of %d; Up/Down or PgUp/PgDn)", start+1, end, len(lines))
	}
	return fixed + "\n\n" + hint + "\n" + strings.Join(lines[start:end], "\n")
}

func (r *releaseReview) update(msg tea.Msg, form string) (handled bool) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		r.width, r.height = max(1, msg.Width), msg.Height
	case tea.KeyMsg:
		if r.plan.Details() == "" {
			break
		}
		_, lines, rows := r.layout(form)
		var delta int
		switch msg.Type {
		case tea.KeyUp:
			delta = -1
		case tea.KeyDown:
			delta = 1
		case tea.KeyPgUp:
			delta = -rows
		case tea.KeyPgDown:
			delta = rows
		default:
			return false
		}
		limit := max(0, len(lines)-rows)
		r.offset = max(0, min(min(r.offset, limit)+delta, limit))
		return true
	}
	return false
}

// --- assembly (pure: choices -> recipe + secret files) ---

// assembleRecipe turns collected choices into a recipe, writing every
// secret to a 0600 file under secretsDir (created 0700) and carrying
// only the *_file paths (spec rule 6).
func assembleRecipe(c wizardChoices, secretsDir string) (*recipe.Recipe, error) {
	r := &recipe.Recipe{Version: recipe.SchemaVersion}
	r.Image.Family = c.entry.Family
	r.Target.Disk = c.disk

	switch c.entry.Family {
	case recipe.FamilyBootc:
		r.Image.Ref = c.entry.Ref
		r.Image.CosignPubKey = c.entry.CosignPubKey
		r.Target.Filesystem = c.filesystem
		r.Target.BtrfsSubvolumes = c.btrfsSubvolumes && c.filesystem == "btrfs"
		if c.advancedImage {
			r.Image.TargetRef = strings.TrimSpace(c.targetRef)
			r.Target.Bootloader = c.bootloader
		}
	default:
		return nil, fmt.Errorf("tui: catalog entry %q has unknown family %q", c.entry.Name, c.entry.Family)
	}

	r.Security.Encryption = c.encryption
	if needsPassphrase(c.encryption) {
		if strings.TrimSpace(c.passphrase) == "" {
			return nil, fmt.Errorf("tui: encryption %q selected without a passphrase (wizard bug)", c.encryption)
		}
		p, err := writeSecretFile(secretsDir, passphraseSecretName, c.passphrase)
		if err != nil {
			return nil, err
		}
		r.Security.PassphraseFile = p
		r.SetUnlockKeyboard(c.unlockKeyboard)
	}
	// MOK enrollment uses the one-time MokManager password (ADR-0014).
	if c.mok != "" {
		r.Security.Mok = c.mok
		if c.mok == "enroll" {
			if strings.TrimSpace(c.mokPassword) == "" {
				return nil, errors.New("tui: MOK enrollment selected without a MOK password (wizard bug)")
			}
			p, err := writeSecretFile(secretsDir, mokSecretName, c.mokPassword)
			if err != nil {
				return nil, err
			}
			r.Security.MokPasswordFile = p
		}
	}

	r.System.Hostname = strings.TrimSpace(c.hostname)
	r.System.Locale = strings.TrimSpace(c.locale)
	r.System.Timezone = strings.TrimSpace(c.timezone)
	r.System.Keyboard = strings.TrimSpace(c.keyboard)
	r.System.RootSSHAuthorizedKey = strings.TrimSpace(c.rootSSHKey)
	// The wizard deliberately uses inline SSH-key fields: users paste keys
	// into the current TTY instead of naming paths whose contents belong to
	// the ephemeral installer environment. The *_file variants remain
	// available to headless recipes.
	r.System.CoreFlatpaks = c.coreFlatpaks
	r.System.Flatpaks = splitList(c.flatpaksRaw)

	if c.createUser {
		u := &recipe.User{
			Name:             strings.TrimSpace(c.username),
			Fullname:         strings.TrimSpace(c.fullname),
			Groups:           mergeGroups(c.groups, c.extraGroups),
			SSHAuthorizedKey: strings.TrimSpace(c.userSSHKey),
		}
		// The wizard collects a password and writes its own private 0600 file;
		// password_hash is intentionally a headless-only automation surface.
		if strings.TrimSpace(c.password) == "" {
			return nil, errors.New("tui: user creation selected without a password (wizard bug)")
		}
		p, err := writeSecretFile(secretsDir, userSecretName, c.password)
		if err != nil {
			return nil, err
		}
		u.PasswordFile = p
		r.System.User = u
	}
	return r, nil
}

// writeSecretFile writes content to dir/name with 0600 permissions
// (dir created 0700), returning the path for the recipe's *_file field.
func writeSecretFile(dir, name, content string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("tui: creating secrets dir: %w", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return "", fmt.Errorf("tui: writing secret file: %w", err)
	}
	// WriteFile keeps existing permissions on overwrite; pin them.
	if err := os.Chmod(path, 0o600); err != nil {
		return "", fmt.Errorf("tui: securing secret file: %w", err)
	}
	return path, nil
}

// marshalAssembled is the wizard's sole serialization boundary. Its returned
// bytes are shown on review, validated, persisted, and installed unchanged.
func marshalAssembled(r *recipe.Recipe) ([]byte, error) {
	data, err := recipe.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("tui: cannot marshal assembled recipe (wizard bug): %w", err)
	}
	return data, nil
}

// validateAssembled parses the reviewed bytes with the canonical loader and
// validates against the machine environment — exactly what headless
// `firn install` will do.
func validateAssembled(reviewed []byte, env recipe.Env) []recipe.Issue {
	l, err := recipe.Parse(reviewed)
	if err != nil {
		return []recipe.Issue{{Code: "render", Field: "recipe", Message: err.Error()}}
	}
	return recipe.Validate(l, env)
}

func issuesError(issues []recipe.Issue) error {
	msgs := make([]string, len(issues))
	for i, is := range issues {
		msgs[i] = is.Error()
	}
	return fmt.Errorf("tui: assembled recipe failed validation (wizard bug): %s", strings.Join(msgs, "; "))
}

// renderIssues formats validation issues for the review page.
func renderIssues(issues []recipe.Issue) string {
	if len(issues) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("VALIDATION ISSUES (this is a wizard bug — please report it):\n")
	for _, is := range issues {
		fmt.Fprintf(&b, "  - %s\n", is.Error())
	}
	return b.String()
}

// --- small pure helpers the pages and assembly share ---

// needsPassphrase reports whether a bootc encryption mode requires a
// user-supplied passphrase.
func needsPassphrase(encryption string) bool {
	return encryption == "luks-passphrase" || encryption == "tpm2-luks-passphrase"
}

// splitList splits a free-form comma/whitespace-separated entry into a
// deduplicated list, preserving first-seen order. Empty input yields nil.
func splitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	var out []string
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// mergeGroups combines the multi-select choices with the free-add entry,
// deduplicated in order.
func mergeGroups(selected []string, extra string) []string {
	return splitList(strings.Join(selected, ",") + "," + extra)
}

// --- live input validation ---
//
// These mirror internal/recipe/validate.go so users hear about bad input
// on the field, not at the end. Keep the patterns in sync; the assembled
// recipe is still round-tripped through recipe.Validate, which remains
// the only authority (spec rule 5).

var (
	hostnameLabelInputRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$`)
	localeInputRe        = regexp.MustCompile(`^[a-z]{2,3}_[A-Z]{2}(\.[A-Za-z0-9-]+)?$`)
	usernameInputRe      = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)
)

func validateHostnameInput(h string) error {
	h = strings.TrimSpace(h)
	if h == "" {
		return errors.New("hostname is required")
	}
	if len(h) > 253 {
		return errors.New("hostname must be at most 253 characters")
	}
	for label := range strings.SplitSeq(h, ".") {
		if len(label) == 0 || len(label) > 63 || !hostnameLabelInputRe.MatchString(label) {
			return errors.New("must be RFC 1123 host label(s), e.g. frost01")
		}
	}
	return nil
}

func validateUsernameInput(name string) error {
	return recipe.ValidateUsername(strings.TrimSpace(name))
}

func validateFullnameInput(fullname string) error {
	return recipe.ValidateFullname(strings.TrimSpace(fullname))
}

func validateLocaleInput(locale string) error {
	locale = strings.TrimSpace(locale)
	if locale != "" && !localeInputRe.MatchString(locale) {
		return errors.New("must look like ll_CC or ll_CC.ENC, e.g. en_US.UTF-8")
	}
	return nil
}

func validateTimezoneInput(zoneinfoDir string) func(string) error {
	return func(tz string) error {
		return recipe.ValidateTimezone(strings.TrimSpace(tz), zoneinfoDir)
	}
}

func validateKeyboardInput(kb string) error {
	return recipe.ValidateKeyboard(strings.TrimSpace(kb))
}

func validateSSHKeyInput(key string) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	return recipe.ValidateSSHAuthorizedKeys(key)
}

func validateTargetRefInput(ref string) error {
	ref = strings.TrimSpace(ref)
	if ref != "" && strings.ContainsAny(ref, " \t\r\n") {
		return errors.New("must be an OCI image reference without whitespace")
	}
	return nil
}

func validateGroupListInput(raw string) error {
	for _, g := range splitList(raw) {
		if !usernameInputRe.MatchString(g) {
			return fmt.Errorf("invalid group name %q", g)
		}
	}
	return nil
}

// timezoneSuggestions lists zone names from zoneinfoDir (up to three
// levels, e.g. America/Argentina/Buenos_Aires), falling back to a small
// common list when the dir is empty or unreadable.
func timezoneSuggestions(zoneinfoDir string) []string {
	if zoneinfoDir == "" {
		return commonTimezones
	}
	skip := map[string]bool{
		"posix": true, "right": true, "SECURITY": true, "leapseconds": true,
		"leap-seconds.list": true, "zone.tab": true, "zone1970.tab": true,
		"iso3166.tab": true, "tzdata.zi": true,
	}
	var zones []string
	var collect func(rel string, depth int)
	collect = func(rel string, depth int) {
		entries, err := os.ReadDir(filepath.Join(zoneinfoDir, rel))
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if rel == "" {
				if skip[name] || strings.Contains(name, ".") {
					continue
				}
				if r := rune(name[0]); !unicode.IsUpper(r) {
					continue // localtime, posixrules, and friends
				}
			}
			full := name
			if rel != "" {
				full = rel + "/" + name
			}
			if e.IsDir() {
				if depth < 3 {
					collect(full, depth+1)
				}
				continue
			}
			zones = append(zones, full)
		}
	}
	collect("", 1)
	if len(zones) == 0 {
		return commonTimezones
	}
	sort.Strings(zones)
	return zones
}

var commonTimezones = []string{
	"UTC",
	"America/Chicago", "America/Denver", "America/Los_Angeles", "America/New_York",
	"Asia/Shanghai", "Asia/Tokyo", "Australia/Sydney",
	"Europe/Amsterdam", "Europe/Berlin", "Europe/London", "Europe/Paris",
}

var commonLocales = []string{
	"en_US.UTF-8", "en_GB.UTF-8", "de_DE.UTF-8", "fr_FR.UTF-8", "es_ES.UTF-8",
	"it_IT.UTF-8", "pt_BR.UTF-8", "nl_NL.UTF-8", "pl_PL.UTF-8", "sv_SE.UTF-8",
	"da_DK.UTF-8", "fi_FI.UTF-8", "nb_NO.UTF-8", "cs_CZ.UTF-8", "ru_RU.UTF-8",
	"ja_JP.UTF-8", "ko_KR.UTF-8", "zh_CN.UTF-8",
}
