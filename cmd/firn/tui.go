// TUI entry point: bare `firn` (or `firn install` with no recipe path)
// runs the wizard, writes its recipe and secrets to one private session
// under /run/firn, and drives the install pipeline in-process with progress
// over a Go channel (ADR-0007 — no subprocess seam, one binary).
package firn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/firstboot"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/platform"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
	"github.com/frostyard/firn/internal/steps"
	"github.com/frostyard/firn/internal/tui"
)

// tuiOptions carries CLI overrides into the TUI flow. Bare `firn` uses
// all-auto; `firn install` with no recipe path passes its flags through
// so the same overrides work on both spellings.
type tuiOptions struct {
	secureBoot string // tristate: auto|on|off
	tpm        string
	uefi       string
}

type tuiRuntime struct {
	holdError     func(context.Context, string, error) error
	createSession func() (string, error)
	removeSession func(string) error
	runWizard     func(context.Context, tui.WizardOpts) (*tui.WizardResult, error)
	writeRecipe   func(string, []byte, recipe.Env) (string, *recipe.Loaded, error)
	runInstall    func(context.Context, *pipeline.Env, *recipe.Loaded, <-chan os.Signal) (tui.InstallResult, error)
	stderr        io.Writer
}

// recipeDir owns the wizard's unique session directories. Under /run so no
// recipe or plaintext secret survives a reboot of the installer environment.
const recipeDir = "/run/firn"

func runTUI(parent context.Context, o tuiOptions) error {
	return runTUIWithRuntime(parent, o, tuiRuntime{
		holdError:     tui.HoldError,
		createSession: createTUISession,
		removeSession: os.RemoveAll,
		runWizard:     tui.RunWizard,
		writeRecipe:   writeRecipeTo,
		runInstall:    runTUIInstall,
		stderr:        os.Stderr,
	})
}

func (rt tuiRuntime) withDefaults() tuiRuntime {
	if rt.holdError == nil {
		rt.holdError = tui.HoldError
	}
	if rt.createSession == nil {
		rt.createSession = createTUISession
	}
	if rt.removeSession == nil {
		rt.removeSession = os.RemoveAll
	}
	if rt.runWizard == nil {
		rt.runWizard = tui.RunWizard
	}
	if rt.writeRecipe == nil {
		rt.writeRecipe = writeRecipeTo
	}
	if rt.runInstall == nil {
		rt.runInstall = runTUIInstall
	}
	if rt.stderr == nil {
		rt.stderr = os.Stderr
	}
	return rt
}

var errRetryDisk = errors.New("retry disk release")

func runTUIWithRuntime(parent context.Context, o tuiOptions, rt tuiRuntime) error {
	if parent == nil {
		parent = context.Background()
	}
	// One owner across all screens, including the handoff to progress. Tea's
	// own signal handler can deadlock if it sends a quit after the context
	// has already ended Tea's event loop.
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stops)
	for {
		err := runTUIAttempt(parent, o, rt, stops)
		if !errors.Is(err, errRetryDisk) {
			return err
		}
	}
}

func runTUIAttempt(parent context.Context, o tuiOptions, rt tuiRuntime, stops <-chan os.Signal) (retErr error) {
	rt = rt.withDefaults()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	setupDone, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-stops:
			cancel()
		case <-ctx.Done():
		case <-setupDone:
		}
	}()
	finishSetup := sync.OnceFunc(func() {
		close(setupDone)
		<-joined
	})
	setup := true
	var removeErr error
	defer func() {
		finishSetup()
		if setup && ctx.Err() != nil && errors.Is(retErr, ctx.Err()) {
			printTUIStopHint()
		}
		if removeErr != nil {
			retErr = errors.Join(retErr, removeErr)
		}
	}()

	env := &pipeline.Env{
		Machine:       recipe.Env{ZoneinfoDir: "/usr/share/zoneinfo"},
		Runner:        runner.New(),
		Version:       Version,
		RegistryProbe: bootcimg.HTTPRegistryProbe,
	}
	var err error
	if env.Machine.SecureBoot, err = tristate(o.secureBoot, platform.SecureBoot); err != nil {
		return rt.holdError(ctx, "installer setup failed", fmt.Errorf("--secure-boot: %w", err))
	}
	if env.Machine.TPM, err = tristate(o.tpm, platform.TPM); err != nil {
		return rt.holdError(ctx, "installer setup failed", fmt.Errorf("--tpm: %w", err))
	}
	if env.UEFI, err = tristate(o.uefi, platform.UEFI); err != nil {
		return rt.holdError(ctx, "installer setup failed", fmt.Errorf("--uefi: %w", err))
	}
	if err := platform.RequireUEFI(env.UEFI); err != nil {
		return rt.holdError(ctx, "unsupported machine", err)
	}

	// The catalog is a convenience, not a gate: a load problem is a
	// note on stderr and the wizard falls back to built-ins.
	catalog, warn := tui.LoadCatalog()
	var notices []string
	if warn != nil {
		fmt.Fprintf(rt.stderr, "firn: note: %v\n", warn)
		notices = append(notices, warn.Error())
	}
	sessionDir, err := rt.createSession()
	if err != nil {
		return rt.holdError(ctx, "installer setup failed", fmt.Errorf("create wizard session: %w", err))
	}
	keepSession := false
	// snosi-install uses a unique mktemp workdir and an EXIT trap that always
	// removes it. Firn mirrors that cleanup before persistence, but deliberately
	// retains a successful session because its UI promises a reproducible
	// headless recipe until reboot; Go's lexical defer also avoids the parent's
	// documented shell trap-scope failure (snosi-install main, 2026-07-15).
	defer func() {
		if keepSession {
			return
		}
		if err := rt.removeSession(sessionDir); err != nil {
			removeErr = fmt.Errorf("remove abandoned wizard session %s: %w", sessionDir, err)
		}
	}()

	confirmed, err := rt.runWizard(ctx, tui.WizardOpts{
		Runner:     env.Runner,
		Machine:    env.Machine,
		UEFI:       env.UEFI,
		Catalog:    catalog,
		Notices:    notices,
		SessionDir: sessionDir,
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return rt.holdError(ctx, "installer setup failed", err)
	}
	if confirmed == nil {
		printTUIStopHint() // Tea has restored the terminal.
		return errTUIStopped
	}

	path, l, err := rt.writeRecipe(sessionDir, confirmed.Reviewed, env.Machine)
	if err != nil {
		return rt.holdError(ctx, "could not prepare the install", err)
	}
	// A persisted recipe owns this session from here through installer reboot,
	// including when the install itself fails and the reproduction artifact is
	// most useful.
	env.Recipe = &l.Recipe
	env.SelectedDisk = &confirmed.Disk
	env.ConfirmedRelease = confirmed.Release

	// No typed --confirm on this path: the wizard's typed-confirmation
	// page already made the user type the exact target disk path — the
	// same rule the install command enforces via --confirm for headless
	// runs (docs/design/architecture.md, Operational notes).

	// A signal before the handoff cancels setup. A subsequent signal is
	// read by the install view so it can wait for cleanup or ask about a key.
	finishSetup()
	select {
	case <-stops:
		cancel() // a request queued during the handoff still precedes install
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	setup = false
	res, uiErr := rt.runInstall(parent, env, l, stops)
	keepSession = !res.StoppedEarly
	if res.RetryDisk && uiErr == nil && parent.Err() == nil {
		return errRetryDisk
	}
	return reportTUIResult(rt.stderr, res, uiErr, path, l.Recipe.Target.Disk)
}

// runTUIInstall bridges the assembled engine to the in-process TUI progress
// consumer.
func runTUIInstall(ctx context.Context, env *pipeline.Env, l *recipe.Loaded, stops <-chan os.Signal) (tui.InstallResult, error) {
	p := steps.Assemble(l)
	boot := firstboot.Options{Encryption: l.Recipe.Security.Encryption, UnlockLayout: l.Recipe.Security.UnlockLayout}
	return runTUIInstallWithView(ctx, env, p, installView(p, stops, boot))
}

func installView(p *pipeline.Pipeline, stops <-chan os.Signal, boot firstboot.Options) func(context.Context, <-chan progress.Event, context.CancelFunc, func()) (tui.InstallResult, error) {
	preflight := 0
	for _, step := range p.Steps {
		if !step.Preflight {
			break
		}
		preflight++
	}
	return func(ctx context.Context, events <-chan progress.Event, cancel context.CancelFunc, acknowledge func()) (tui.InstallResult, error) {
		return tui.RunInstall(ctx, events, cancel, acknowledge, stops, preflight, boot)
	}
}

// runTUIInstallWithView lets tests exercise the bridge without a TTY or disks.
func runTUIInstallWithView(ctx context.Context, env *pipeline.Env, p *pipeline.Pipeline,
	runView func(context.Context, <-chan progress.Event, context.CancelFunc, func()) (tui.InstallResult, error),
) (tui.InstallResult, error) {
	// The in-process channel is the interactive flow's only progress consumer
	// (ADR-0007). NDJSON is headless-only because the TUI owns stdout.
	ch := progress.NewChannel(64)
	// The view, not the command's context, decides when it is safe to
	// cancel (in particular, a pending key needs a decision first).
	ictx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	ack := make(chan struct{})
	env.Emitter = progress.WaitForKeyAcknowledgement(ictx, ch, ack)

	pipeDone := make(chan error, 1)
	go func() {
		defer ch.Close()
		pipeDone <- p.Run(ictx, env, false)
	}()

	res, uiErr := runView(ctx, ch.Events(), cancel, func() { close(ack) })
	// If the view has gone away, it can no longer acknowledge the key.
	// Stop the pipeline (a no-op after its terminal event) before joining it.
	cancel()
	// Drain any events emitted after the view stopped consuming, then
	// wait for the pipeline's cleanup unwind to finish.
	go func() {
		for range ch.Events() {
		}
	}()
	pipeErr := <-pipeDone
	if uiErr == nil && pipeErr != nil && !res.Failed {
		uiErr = pipeErr
	}
	return res, uiErr
}

// reportTUIResult emits only non-secret diagnostics after Bubble Tea has
// restored the terminal. Recovery keys are deliberately confined to the
// gated install view; unlike the headless renderer, this path never repeats
// them into stderr, console scrollback, or journal-directed logs.
func reportTUIResult(stderr io.Writer, res tui.InstallResult, uiErr error, path, disk string) error {
	if res.StoppedEarly && uiErr == nil {
		printTUIStopHint()
		return errTUIStopped
	}
	var runErr error
	switch {
	case uiErr != nil:
		runErr = uiErr
	case res.Done:
	case res.Failed:
		where := "install failed"
		if res.FailedStep != "" {
			where += " at " + res.FailedStep
		}
		if res.ErrorCode == "" {
			runErr = fmt.Errorf("%s: %s", where, res.ErrorMessage)
		} else {
			runErr = fmt.Errorf("%s [%s]: %s", where, res.ErrorCode, res.ErrorMessage)
		}
	default:
		runErr = fmt.Errorf("install failed [%s]: progress stream closed before a terminal event", progress.CodeStreamTruncated)
	}
	fmt.Fprintf(stderr, "firn: generated recipe saved at %s\n", path)
	if res.ErrorCode != progress.CodeDiskChoiceChanged && res.ErrorCode != progress.CodeDiskReleaseBlocked {
		fmt.Fprintf(stderr, "firn: reproduce headless with: firn install --confirm %s %s\n", disk, path)
	}
	fmt.Fprintln(stderr, "firn: recipe and secret files remain available until this installer environment reboots")
	return runErr
}

// writeRecipe persists the wizard's recipe and re-validates the FILE:
// the written artifact is what must validate (recipe-schema spec rule
// 5), and it is exactly what the printed reproduce-headless command
// will consume. Any failure here is a firn bug — the wizard generated
// something the schema rejects — never a user error.
func createTUISession() (string, error) {
	return newTUISession(recipeDir)
}

func newTUISession(root string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "session-")
}

func writeRecipeTo(dir string, reviewed []byte, machine recipe.Env) (string, *recipe.Loaded, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", nil, err
	}
	path := filepath.Join(dir, "recipe.toml")
	if err := os.WriteFile(path, reviewed, 0o600); err != nil {
		return "", nil, err
	}
	l, err := recipe.Load(path)
	if err != nil {
		return "", nil, fmt.Errorf("BUG: the wizard wrote an unloadable recipe: %w", err)
	}
	if issues := recipe.Validate(l, machine); len(issues) > 0 {
		for _, is := range issues {
			fmt.Fprintf(os.Stderr, "%v\n", is)
		}
		return "", nil, fmt.Errorf("BUG: the wizard generated an invalid recipe (%d issue(s))", len(issues))
	}
	return path, l, nil
}
