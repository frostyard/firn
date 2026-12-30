// Package tui is firn's only frontend (ADR-0007,
// docs/adr/0007-tui-only-frontend-single-binary.md): a terminal wizard
// and install view built on the Charm stack, serving displays and
// serial consoles with the same code. It consumes pipeline progress
// events in-process over a channel (internal/progress) and must stay
// legible at 80×24 — ANSI-safe adaptive colors only, never
// truecolor-only styling.
package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	pbar "github.com/charmbracelet/bubbles/progress"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/frostyard/firn/internal/luks"
	"github.com/frostyard/firn/internal/progress"
)

// InstallResult is what the install view learned from the event
// stream by the time it exited.
type InstallResult struct {
	Done         bool
	Failed       bool
	RetryDisk    bool
	StoppedEarly bool
	FailedStep   string
	ErrorCode    string
	ErrorMessage string
	Summary      []progress.SummaryItem
}

// RunInstall renders a running install from events until a terminal
// event (Done/Error) arrives or the channel closes. Process signals and
// parent context cancellation are stop requests, not abrupt Tea exits.
// The view can ask about a pending key and wait for pipeline cleanup.
// preflight is the number of leading read-only checks in the pipeline;
// after it, work (starting with any storage release) may touch the disk.
func RunInstall(ctx context.Context, events <-chan progress.Event, cancel context.CancelFunc, acknowledge func(), stops <-chan os.Signal, preflight int) (InstallResult, error) {
	m := newInstallModel(events, cancel)
	m.acknowledge = acknowledge
	m.preflight = preflight
	p := tea.NewProgram(m, tea.WithoutSignalHandler())
	viewDone := make(chan struct{})
	defer close(viewDone)
	go func() {
		parentDone := ctx.Done()
		for {
			select {
			case <-viewDone:
				return
			case <-parentDone:
				parentDone = nil // deliver cancellation only once
			case <-stops:
			}
			p.Send(stopInstallMsg{})
		}
	}()
	final, err := p.Run()
	m, ok := final.(installModel)
	if !ok {
		return InstallResult{}, err
	}
	return m.result, err
}

// ANSI-safe styles: indexed colors 0–15 and terminal attributes only,
// so serial consoles and 16-color terminals render them faithfully.
var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	dimStyle   = lipgloss.NewStyle().Faint(true)
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "3", Dark: "11"})
	errStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "1", Dark: "9"})
	okStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "2", Dark: "10"})
)

// tailLen is how many recent Info/Warning lines the view keeps.
const tailLen = 5

type tailLine struct {
	warning bool
	code    string
	text    string
}

// eventMsg delivers one pipeline event into the bubbletea loop.
type eventMsg struct{ event progress.Event }

type stopInstallMsg struct{}

// channelClosedMsg reports the event channel closing (pipeline gone).
type channelClosedMsg struct{}

// elapsedTickMsg refreshes the clock without changing pipeline progress.
type elapsedTickMsg time.Time

func tickElapsed() tea.Cmd {
	return tea.Tick(time.Second, func(now time.Time) tea.Msg { return elapsedTickMsg(now) })
}

// waitForEvent blocks on the channel and hands the next event (or its
// closing) to Update; each delivery re-arms the read.
func waitForEvent(ch <-chan progress.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return channelClosedMsg{}
		}
		return eventMsg{event: e}
	}
}

type installModel struct {
	events      <-chan progress.Event
	cancel      context.CancelFunc
	acknowledge func()

	bar         pbar.Model
	width       int
	height      int
	steps       []progress.Step
	totalWeight int
	// currentIndex is -1 until the first StepStart.
	currentIndex int
	currentName  string
	stepFraction float64
	stepStarted  time.Duration
	activity     progress.StepActivity
	started      time.Time
	elapsed      time.Duration
	tail         []tailLine
	// Deprecations must survive the rolling activity tail so they remain
	// visible on the held completion/failure screen.
	deprecations []tailLine
	// Keep the reboot requirement even if the warning rolls out of the tail.
	storeUnmountFailed bool
	cleanupFailed      bool
	mokStageRan        bool // offer guidance only if the enrollment step ran

	recoveryKey   string // held only in the view, never in InstallResult
	confirmStop   bool   // a key is visible; require an explicit stop decision
	exitAfterStop bool   // an external stop must not wait on the outcome screen
	preflight     int
	canceling     bool // waiting for the pipeline to stop
	finished      bool // terminal event seen, or a truncated channel detected
	result        InstallResult
}

func newInstallModel(events <-chan progress.Event, cancel context.CancelFunc) installModel {
	bar := pbar.New(pbar.WithSolidFill("6"), pbar.WithoutPercentage())
	bar.Width = 60
	return installModel{
		events:       events,
		cancel:       cancel,
		bar:          bar,
		width:        80,
		height:       24,
		currentIndex: -1,
	}
}

func (m installModel) Init() tea.Cmd { return waitForEvent(m.events) }

func (m installModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.bar.Width = min(msg.Width-10, 60)
		if m.bar.Width < 10 {
			m.bar.Width = 10
		}
		return m, nil

	case stopInstallMsg:
		m.exitAfterStop = true
		if m.finished {
			return m, tea.Quit
		}
		return m.stop()

	case tea.KeyMsg:
		// On the ISO, failed exits restart the kiosk; successful exits
		// do not, and the service clears its VT. Keep the first-boot
		// instructions visible until the user deliberately presses Enter.
		if m.finished && m.recoveryKey == "" {
			if m.result.Done && msg.Type != tea.KeyEnter {
				return m, nil
			}
			m.result.RetryDisk = m.result.ErrorCode == progress.CodeDiskReleaseBlocked && msg.String() == "r"
			return m, tea.Quit
		}
		if m.confirmStop {
			switch msg.String() {
			case "y", "Y":
				m.recoveryKey = ""
				m.confirmStop = false
				return m.stop()
			case "n", "N":
				m.confirmStop = false
				m.exitAfterStop = false
			}
			return m, nil
		}
		// A serial read can split an arrow sequence and deliver Esc by
		// itself. Esc may open a question while paused at the key, but
		// must never directly cancel a running pipeline.
		if msg.Type == tea.KeyCtrlC || (msg.Type == tea.KeyEsc && m.recoveryKey != "") {
			return m.stop()
		}
		if m.recoveryKey != "" && msg.Type == tea.KeyEnter {
			m.recoveryKey = ""
			if m.acknowledge != nil {
				m.acknowledge()
			}
		}
		return m, nil

	case eventMsg:
		return m.handleEvent(msg.event)

	case elapsedTickMsg:
		if m.finished {
			return m, nil
		}
		m.elapsed = time.Time(msg).Sub(m.started).Truncate(time.Second)
		return m, tickElapsed()

	case channelClosedMsg:
		m.recoveryKey = ""
		if !m.result.Done && !m.result.Failed {
			m.result.Failed = true
			m.result.FailedStep = m.currentName
			m.result.ErrorCode = progress.CodeStreamTruncated
			m.result.ErrorMessage = "progress stream closed before a terminal event"
		}
		return m.finish()
	}
	return m, nil
}

func (m installModel) stop() (tea.Model, tea.Cmd) {
	if m.recoveryKey != "" {
		m.confirmStop = true
		return m, nil
	}
	// Abort the pipeline but never orphan it: wait for a terminal event
	// or channel close, even for a stop during preflight.
	if !m.canceling {
		m.canceling = true
		if m.cancel != nil {
			m.cancel()
		}
	}
	return m, nil
}

func (m installModel) handleEvent(e progress.Event) (tea.Model, tea.Cmd) {
	switch e := e.(type) {
	case progress.Start:
		m.steps = e.Steps
		m.totalWeight = 0
		for _, s := range e.Steps {
			m.totalWeight += s.Weight
		}
		m.started = time.Now()
		return m, tea.Batch(waitForEvent(m.events), tickElapsed())

	case progress.StepStart:
		m.currentIndex = e.Index
		m.currentName = e.Name
		if e.Name == "mok-stage" {
			m.mokStageRan = true
		}
		m.stepFraction = 0
		m.stepStarted = time.Since(m.started).Truncate(time.Second)
		m.activity = progress.StepActivity{}

	case progress.StepActivity:
		if e.Index == m.currentIndex {
			m.activity = e
		}

	case progress.StepProgress:
		if e.Index == m.currentIndex {
			if e.TotalBytes > 0 {
				m.stepFraction = min(float64(e.Bytes)/float64(e.TotalBytes), 1)
			} else {
				m.stepFraction = min(max(e.Fraction, 0), 1)
			}
		}

	case progress.Info:
		m.tail = pushTail(m.tail, tailLine{text: e.Message})

	case progress.Warning:
		line := tailLine{warning: true, code: e.Code, text: e.Message}
		m.tail = pushTail(m.tail, line)
		if e.Code == progress.CodeRecipeV1Deprecated {
			m.deprecations = append(m.deprecations, line)
		}
		if e.Code == progress.CodeStoreUnmountFailed {
			m.storeUnmountFailed = true
		}
		if e.Code == progress.CodeCleanupFailed {
			m.cleanupFailed = true
		}

	case progress.Summary:
		m.result.Summary = e.Items

	case progress.RecoveryKey:
		if !m.canceling {
			m.recoveryKey = e.Key
		}

	case progress.Done:
		m.result.Done = true
		return m.finish()

	case progress.Error:
		m.recoveryKey = ""
		m.result.Failed = true
		m.result.FailedStep = e.Step
		m.result.ErrorCode = e.Code
		m.result.ErrorMessage = e.Message
		return m.finish()
	}
	return m, waitForEvent(m.events)
}

// finish marks the install finished so the result stays on screen until the
// user dismisses it.
func (m installModel) finish() (tea.Model, tea.Cmd) {
	m.finished = true
	m.confirmStop = false
	// A StepStart is sent before any work for that step: count the first
	// non-preflight step as potentially writing even if it was a no-op.
	m.result.StoppedEarly = m.canceling && m.currentIndex < m.preflight &&
		!m.cleanupFailed && m.result.ErrorCode != progress.CodeStreamTruncated
	if m.result.StoppedEarly || m.exitAfterStop {
		return m, tea.Quit
	}
	return m, nil
}

func pushTail(tail []tailLine, l tailLine) []tailLine {
	tail = append(tail, l)
	if len(tail) > tailLen {
		tail = tail[len(tail)-tailLen:]
	}
	return tail
}

// overallFraction folds Start's step weights with the current step's
// fine-grained fraction into one overall completion figure.
func (m installModel) overallFraction() float64 {
	if m.result.Done {
		return 1
	}
	if m.totalWeight == 0 || m.currentIndex < 0 {
		return 0
	}
	done := 0
	for i, s := range m.steps {
		if i >= m.currentIndex {
			break
		}
		done += s.Weight
	}
	current := 0.0
	if m.currentIndex < len(m.steps) {
		current = m.stepFraction * float64(m.steps[m.currentIndex].Weight)
	}
	return (float64(done) + current) / float64(m.totalWeight)
}

func (m installModel) View() string {
	if m.recoveryKey != "" {
		return m.recoveryView()
	}
	if m.finished {
		if m.result.StoppedEarly {
			return "" // the command prints a restart hint after Tea restores the tty
		}
		return m.finalView()
	}
	return m.runningView()
}

func (m installModel) runningView() string {
	var b strings.Builder
	textWidth := max(10, m.width-1)
	b.WriteString(titleStyle.Render("Installation in progress"))
	b.WriteString("\n\n")

	if m.activity.Message != "" && !m.canceling {
		fmt.Fprintf(&b, "step %d/%d: %s\n", m.currentIndex+1, len(m.steps), progress.ActivityTitle(m.currentName))
		b.WriteString(ansi.Wrap(m.activity.Message, textWidth, "/:.-"))
		b.WriteString("\n")
		elapsed := max(0, m.elapsed-m.stepStarted)
		wait := fmt.Sprintf("%s %s elapsed in this step.", progress.LongStepWait, elapsed)
		b.WriteString(ansi.Wrap(wait, textWidth, ""))
		b.WriteString("\n")
		if m.activity.Total > 0 {
			fmt.Fprintf(&b, "App downloads tried: %d of %d\n", m.activity.Completed, m.activity.Total)
			b.WriteString(m.bar.ViewAs(float64(m.activity.Completed) / float64(m.activity.Total)))
			b.WriteString("\n")
		}
	} else {
		f := m.overallFraction()
		fmt.Fprintf(&b, "%s %3.0f%%\n", m.bar.ViewAs(f), f*100)
		if m.currentIndex >= 0 {
			line := fmt.Sprintf("step %d/%d: %s (%s elapsed)", m.currentIndex+1, len(m.steps), m.currentName, m.elapsed)
			b.WriteString(ansi.Wrap(line, textWidth, "/:.-"))
		} else {
			b.WriteString(dimStyle.Render("waiting for pipeline…"))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")

	for _, l := range m.tail {
		if l.warning {
			b.WriteString(warnStyle.Render(ansi.Wrap(formatWarning(l.code, l.text), textWidth, "/:.-")))
		} else {
			b.WriteString(dimStyle.Render(ansi.Wrap(l.text, textWidth, "/:.-")))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")

	if m.canceling {
		b.WriteString(warnStyle.Render("cancelled — cleaning up… (waiting for the install to stop safely)"))
	} else {
		b.WriteString(dimStyle.Render("Ctrl+C to stop"))
	}
	b.WriteString("\n")
	return b.String()
}

// recoveryView blocks everything else. The key itself is printed
// completely unstyled — no color, no borders — so a serial console
// can never garble it.
func (m installModel) recoveryView() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("RECOVERY KEY — WRITE THIS DOWN"))
	b.WriteString("\n\n\n")
	b.WriteString("    " + strings.Join(luks.RecoveryKeyGroups(m.recoveryKey), " ") + "\n\n\n")
	b.WriteString("The install is paused. Save the key somewhere other than this disk.\n")
	b.WriteString("At the disk unlock prompt, type the key in lowercase, without spaces.\n")
	b.WriteString("The installer clears the key from this screen after confirmation.\n\n")
	if m.confirmStop {
		b.WriteString(titleStyle.Render("Stop without saving the recovery key?"))
		b.WriteString("\nY: stop installation   N: keep this key on screen\n")
	} else {
		b.WriteString(titleStyle.Render("Press Enter to confirm: I have saved it"))
		b.WriteString("\nEsc or Ctrl+C to ask about stopping\n")
	}
	return b.String()
}

func (m installModel) finalView() string {
	var b strings.Builder
	// Leave one column unused: writing in the terminal's final column can
	// trigger an automatic wrap plus Bubble Tea cursor movement, producing
	// a blank line or clipped redraw on physical consoles.
	textWidth := max(10, m.width-1)
	if m.result.Failed {
		if m.result.ErrorCode == progress.CodeInstallInProgress {
			b.WriteString(errStyle.Render("install not started"))
			b.WriteString("\n\n")
			b.WriteString(ansi.Wrap("Another installation is already running on this machine. This install did not start and no disk was touched. Wait for the other install to finish, then try again.", textWidth, "/:.-"))
			b.WriteString("\n\n")
		} else {
			b.WriteString(errStyle.Render("install failed"))
			b.WriteString("\n\n")
		}
		if m.storeUnmountFailed {
			b.WriteString(warnStyle.Render(ansi.Wrap(progress.StoreUnmountRebootHint, textWidth, "")))
			b.WriteString("\n\n")
		}
		if m.result.FailedStep != "" {
			b.WriteString(ansi.Wrap("step: "+m.result.FailedStep, textWidth, "/:.-"))
			b.WriteString("\n")
		}
		if m.result.ErrorCode != "" {
			b.WriteString(ansi.Wrap("code: "+m.result.ErrorCode, textWidth, "/:.-"))
			b.WriteString("\n")
		}
		b.WriteString(ansi.Wrap(m.result.ErrorMessage, textWidth, "/:.-"))
		b.WriteString("\n")
		if warnings := m.finalWarnings(); len(warnings) > 0 {
			b.WriteString("\n")
			b.WriteString(warnStyle.Render("recent warnings"))
			b.WriteString("\n")
			for _, warning := range warnings {
				b.WriteString(warnStyle.Render(ansi.Wrap("  "+formatWarning(warning.code, warning.text), textWidth, "/:.-")))
				b.WriteString("\n")
			}
		}
	} else if m.result.Done {
		b.WriteString(okStyle.Render("install complete"))
		b.WriteString("\n")
		for _, warning := range m.finalWarnings() {
			b.WriteString(warnStyle.Render(ansi.Wrap(formatWarning(warning.code, warning.text), textWidth, "/:.-")))
			b.WriteString("\n")
		}
	}
	if len(m.result.Summary) > 0 {
		b.WriteString("\n")
		for _, it := range m.result.Summary {
			line := fmt.Sprintf("  %s: %s", it.Code, it.Detail)
			b.WriteString(ansi.Wrap(line, textWidth, "/:.-"))
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	prompt := "press any key to exit"
	switch {
	case m.exitAfterStop:
		prompt = "Closing the installer."
	case m.result.Failed && m.storeUnmountFailed:
		prompt = "press any key to dismiss"
	case m.result.ErrorCode == progress.CodeDiskReleaseBlocked:
		prompt = "press r to restart the wizard and choose the disk again; any other key exits"
	case m.result.Failed:
		prompt = "press any key to return to the installer"
	case m.result.Done:
		prompt = "Press Enter to exit the installer (this does not restart the computer)."
	}
	footer := dimStyle.Render(ansi.Wrap(prompt, textWidth, "")) + "\n"
	if m.result.Done {
		// Put the next-boot instructions with the footer so they remain
		// on screen even when a long summary scrolls out of view.
		next := "Restart the computer and boot from the installed disk."
		if m.mokStageRan {
			// mokutil can succeed with no new request (e.g. key already
			// enrolled). Do not promise a menu or approve unexpected keys.
			next += "\nIf the blue MokManager menu appears, answer it right away. For the enrollment you expect, choose Enroll MOK, then Continue and Yes. Enter the one-time MokManager password, then choose Reboot. Otherwise, choose Continue boot."
		}
		footer = ansi.Wrap(next, textWidth, "") + "\n\n" + footer
	}
	view := b.String() + footer
	if m.result.Failed && (m.storeUnmountFailed || m.result.ErrorCode == progress.CodeDiskReleaseBlocked) {
		// Bubble Tea clips oversized frames from the top. Keep the restart
		// instruction when needed, show what fits of the diagnostics,
		// and reserve the footer. The CLI still receives the full error after dismissal.
		lines := strings.Split(view, "\n")
		if keep := m.height - strings.Count(footer, "\n") - 2; keep > 0 && len(lines) > m.height {
			return strings.Join(lines[:keep], "\n") + "\n…\n" + footer
		}
	}
	return view
}

func formatWarning(code, message string) string {
	if code == progress.CodeFlatpakUnreachable {
		message = fmt.Sprintf("Flatpak %s could not be reached and was not installed", message)
	}
	if code == "" {
		return "warning: " + message
	}
	return fmt.Sprintf("warning [%s]: %s", code, message)
}

func warningTail(tail []tailLine) []tailLine {
	warnings := make([]tailLine, 0, len(tail))
	for _, line := range tail {
		if line.warning {
			warnings = append(warnings, line)
		}
	}
	return warnings
}

// finalWarnings combines retained deprecations with recent warnings without
// printing a deprecation twice when it is still in the rolling tail.
func (m installModel) finalWarnings() []tailLine {
	warnings := append([]tailLine(nil), m.deprecations...)
	for _, line := range warningTail(m.tail) {
		if line.code == progress.CodeRecipeV1Deprecated {
			continue
		}
		warnings = append(warnings, line)
	}
	return warnings
}
