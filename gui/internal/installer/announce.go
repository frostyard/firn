package installer

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/firn/internal/progress"
)

// watchChange takes the value at mount as the baseline, not news to announce.
func watchChange[T comparable](get func() T, changed func(now, prev T)) {
	mounted := false
	ui.Watch(get, func(now, prev T) {
		if mounted {
			changed(now, prev)
		}
		mounted = true
	})
}

// announceChanges follows what changes, not every redraw or elapsed-time tick.
// MyGo only delivers these announcements while assistive technology reads the window.
func (a *app) announceChanges(c *ui.Context) {
	watchChange(func() page {
		a.rev.Get()
		return a.page
	}, func(p, _ page) {
		switch p {
		case pageWelcome:
			c.Announce(pageMeta[p].title)
		case pageInstall:
			// The progress and outcome watches speak for this page.
		default:
			c.Announce(fmt.Sprintf("Step %d of %d: %s", p, pageReview, pageMeta[p].title))
		}
	})

	// After the page's own announcement, as the review can send the user back.
	watchChange(func() refusal {
		a.rev.Get()
		return a.refused
	}, func(r, _ refusal) { c.Announce(r.text) })

	watchChange(a.shows(func() bool { return a.confirmMatches(a.confirmText) }), func(ready, _ bool) {
		if ready {
			c.Announce("Erase and install is now available")
		}
	})

	watchChange(a.live(func() string {
		if !a.confirmOpen {
			return ""
		}
		d, ok := a.chosenDisk()
		if !ok || d.plan.Description() == "" {
			return ""
		}
		parts := []string{fmt.Sprintf("Everything on %s will be erased.", d.Path)}
		if warning := d.plan.OtherDisksWarning(); warning != "" {
			parts = append(parts, warning)
		}
		if details := d.plan.Details(); details != "" {
			parts = append(parts, details)
		}
		return strings.Join(append(parts, "Type the disk path to confirm."), " ")
	}), func(text, _ string) {
		if text != "" {
			c.Announce(text)
		}
	})
	watchChange(a.live(func() string {
		if a.page != pageStorage {
			return ""
		}
		d, _ := a.chosenDisk()
		if d.plan.NeedsConsent() {
			return d.plan.Description()
		}
		return ""
	}), func(text, _ string) {
		if text != "" {
			c.Announce(text)
		}
	})

	watchChange(a.live(func() string {
		if a.page != pageWelcome || a.networkRef == "" {
			return ""
		}
		return a.networkMessage()
	}), func(text, _ string) {
		if text != "" {
			c.Announce(text)
		}
	})

	watchChange(a.live(a.keyboardNotice), func(text, _ string) {
		if text != "" {
			c.Announce(text)
		}
	})

	a.announceRecovery(c)
	a.announceInstall(c)
}

// announceRecovery speaks the page's instructions even when focus moves
// inside an already open dialog. Only public copy and USB status go here.
func (a *app) announceRecovery(c *ui.Context) {
	type recoveryView struct {
		pending bool
		step    recoveryStep
		status  string
	}
	watchChange(func() recoveryView {
		a.rev.Get()
		return recoveryView{a.keyPending(), a.keySave.step, a.keySave.usbStatus}
	}, func(now, prev recoveryView) {
		if !now.pending {
			return
		}
		var parts []string
		if !prev.pending {
			parts = append(parts, recoveryPaused+".")
		}
		if !prev.pending || now.step != prev.step {
			title, detail := now.step.heading()
			parts = append(parts, title+".", detail)
		}
		if now.step == recoveryPickUSB && now.status != "" && now.status != prev.status {
			parts = append(parts, now.status)
		}
		c.Announce(strings.Join(parts, " "))
	})
}

// announceSecretConfirmation speaks each change in the result once. A mismatch
// can start on the first character, so repeat it when the user leaves the field
// if they still need to fix the confirmation.
func (a *app) announceSecretConfirmation(field string, matchHint func() string) func() {
	c := ui.Current()
	watchChange(a.live(func() string {
		// During typing, skip guidance for an empty field.
		if e := a.errs[field]; !e.required && e.msg != "" {
			return e.msg
		}
		return matchHint()
	}), func(msg, _ string) { c.Announce(msg) })
	return func() {
		if a.page == pageOf(field) && !a.refusing { // refuse says what to fix first
			c.Announce(a.errs[field].msg)
		}
	}
}

func (a *app) announceInstall(c *ui.Context) {
	type runningStatus struct {
		step, quarters int
		stopping       bool
		waiting        bool
	}
	highest := 0
	watchChange(func() runningStatus {
		a.rev.Get()
		// Numbers and steps must not mix with a recovery key being read out.
		if !a.installing() || a.keyPending() {
			return runningStatus{step: -1}
		}
		return runningStatus{
			step: a.inst.current, quarters: min(3, int(a.inst.overall()*4)), stopping: a.inst.canceling,
			waiting: !a.inst.canceling && a.inst.activity.Message != "",
		}
	}, func(now, prev runningStatus) {
		if !a.installing() {
			highest = 0 // the next attempt can announce every milestone again
			return
		}
		if a.keyPending() {
			highest = max(highest, prev.quarters)
			return
		}
		if now.step != prev.step {
			c.Announce(stepTitle(a.inst.currentName()))
		}
		// Progress can jump forward or fall back as estimates change.
		highest = max(highest, prev.quarters)
		if prev.step < 0 { // after a recovery key, only the last one passed
			highest = max(highest, now.quarters-1)
		}
		for highest < now.quarters {
			highest++
			c.Announce(fmt.Sprintf("%d percent", highest*25))
		}
		// Say why a long step can be quiet once, not as its clock,
		// current app or download count changes.
		if now.waiting && (!prev.waiting || now.step != prev.step) {
			c.Announce(progress.LongStepWait)
		}
		if now.stopping && !prev.stopping {
			c.Announce("Stopping…")
		}
	})

	watchChange(a.live(func() string {
		if !a.installing() || len(a.inst.log) == 0 {
			return ""
		}
		msg := a.inst.log[len(a.inst.log)-1].text
		if strings.HasPrefix(msg, "Releasing storage: ") {
			return msg
		}
		return ""
	}), func(text, _ string) {
		if text != "" {
			c.Announce(text)
		}
	})

	watchChange(func() installPhase {
		a.rev.Get()
		// The next key press would cut it off while the recovery key is read
		// out, and it tells the user to restart: it waits for the key.
		if a.keyPending() {
			return phaseRunning
		}
		return a.inst.phase
	}, func(phase, _ installPhase) {
		if phase != phaseDone && phase != phaseFailed {
			return
		}
		title, subtitle := a.installHeadline()
		parts := []string{title + ".", subtitle}
		if phase == phaseDone {
			options := a.firstBootOptions()
			parts = append(parts, options.Steps()...)
			parts = append(parts, options.Recovery()...)
		}
		if phase == phaseFailed {
			if a.inst.failedStep != "" {
				parts = append(parts, failedStepLabel(a.inst.errCode, a.inst.failedStep)+".")
			}
			if a.inst.errMessage != "" {
				parts = append(parts, a.inst.errMessage)
			}
		}
		c.Announce(strings.Join(parts, " "))
	})
}
