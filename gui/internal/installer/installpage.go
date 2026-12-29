package installer

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"

	"github.com/frostyard/firn/internal/progress"
)

// installHeadline is the install page's title and subtitle for its phase.
func (a *app) installHeadline() (string, string) {
	name := displayName(a.c.entry.Name)
	switch a.inst.phase {
	case phaseDone:
		return name + " is installed", "Remove the installation media, then restart into your new system."
	case phaseFailed:
		if a.inst.stoppedByUser() {
			return "Installation stopped", "The install was stopped before it finished."
		}
		if a.inst.errCode == progress.CodeDiskReleaseBlocked {
			return "Disk not released", "No install data was written."
		}
		if a.inst.errCode == progress.CodeInstallInProgress {
			return "Installation not started", "Another install is running on this machine. No disk was touched."
		}
		return "Installation failed", "Nothing more will be written to the disk."
	}
	if a.inst.canceling {
		return "Stopping…", "Undoing mounts and closing the disk. This can take a moment."
	}
	return "Installing " + name, fmt.Sprintf("to %s with %s. This usually takes several minutes.", a.c.disk, a.c.filesystem)
}

// installPage shows the install as it runs and how it ended. Its parts
// follow the app's state, and the elapsed time the ticker too.
func (a *app) installPage() {
	a.follow(func() {
		switch a.inst.phase {
		case phaseDone:
			a.outcome(frostui.Success)
		case phaseFailed:
			a.outcome(frostui.Danger)
		}
	})

	frostui.Card().Children(func() {
		a.follow(a.progressPanel)
	})

	ui.Box().Style(s.Columns(s.Tracks(s.Fr(1), s.Fr(1.3))), s.Gap(frostui.SpaceM), s.Align(s.Start)).Children(func() {
		frostui.Card().Style(s.Gap(4)).Children(func() {
			frostui.Heading("Steps").Style(s.Padding(0, 0, 8))
			a.follow(func() {
				for i, step := range a.inst.steps {
					a.stepRow(i, stepTitle(step.Name))
				}
				if len(a.inst.steps) == 0 {
					frostui.Loading("Preparing…")
				}
			})
		})
		frostui.Card().Children(func() {
			frostui.Heading("Activity")
			ui.Column().Style(s.Gap(6), s.Padding(12, 14), codeFace(), s.MinHeight(180)).Selectable().Children(func() {
				a.follow(func() {
					lines := a.inst.log
					if len(lines) > 12 {
						lines = lines[len(lines)-12:]
					}
					if len(lines) == 0 {
						frostui.Mono("Waiting for the first step…").Style(s.TextColor(s.Palette.TextMuted))
					}
					for _, l := range lines {
						line := frostui.Mono(l.text).Style(s.LineHeight(1.4))
						if l.warning {
							line.Style(s.TextColor(s.Palette.Warning))
							frostui.Mono("["+l.code+"]").Style(s.FontSize(frostui.TextSize(11.5)), s.TextColor(s.Palette.TextMuted))
						}
					}
				})
			})
		})
	})
}

// progressPanel is the current step, the elapsed time and the overall
// progress.
func (a *app) progressPanel() {
	a.tick.Get() // the elapsed time moves each second
	st := &a.inst
	ui.Row().Style(s.Gap(frostui.SpaceL), s.Align(s.End)).Children(func() {
		ui.Column().Style(s.Gap(4), s.Grow(1), s.Shrink(1)).Children(func() {
			label := stepTitle(st.currentName())
			switch {
			case st.phase == phaseDone:
				label = "Complete"
			case st.phase == phaseFailed:
				label = failedStepLabel(st.errCode, st.failedStep)
			case st.current < 0:
				label = "Starting…"
			}
			frostui.Heading(label).Style(s.FontSize(frostui.TextSize(16)))
			detail := ""
			if st.stepTotal > 0 && st.phase == phaseRunning {
				detail = humanBytes(st.stepBytes) + " of " + humanBytes(st.stepTotal)
			}
			if !st.started.IsZero() {
				end := time.Now()
				if !st.finished.IsZero() {
					end = st.finished
				}
				if detail != "" {
					detail += "  ·  "
				}
				detail += humanDuration(end.Sub(st.started)) + " elapsed"
			}
			frostui.Muted(detail).Style(s.FontFeatures("tnum"))
		})
		size := frostui.TextSize(32)
		ui.Text(fmt.Sprintf("%d%%", int(st.overall()*100+0.5))).Style(s.FontSize(size), s.FontWeight(s.Bold),
			s.LetterSpacing(-0.05*size), s.FontFeatures("tnum"), s.TextColor(s.Palette.Accent))
	})
	bar := ui.ProgressBar(st.overall()).Label("Overall progress")
	if st.phase == phaseFailed {
		bar.Style(s.TextColor(s.Palette.Danger))
	}
}

func (a *app) stepRow(i int, title string) {
	st := &a.inst
	done := i < st.current || st.phase == phaseDone
	active := i == st.current && st.phase == phaseRunning
	failed := st.phase == phaseFailed && i == st.current
	ui.Row().Key(i).Style(s.Gap(10), s.Padding(5, 4), s.Align(s.Center)).Children(func() {
		box := ui.Row().Style(s.Size(20, 20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
		switch {
		case failed:
			box.Children(func() { frostui.Icon(iconError).Style(s.FontSize(18), s.TextColor(s.Palette.Danger)) })
		case done:
			box.Style(s.Radius(frostui.RadiusChip), s.Background(themed(func(t *ui.Theme) s.Color { return frostui.ToneFill(t, frostui.Success) }))).
				Children(func() {
					frostui.Icon(iconCheck).Style(s.FontSize(13), s.TextColor(s.Palette.Success))
				})
		case active:
			box.Children(func() { ui.Spinner().Style(s.Size(16, 16)) })
		default:
			box.Children(func() {
				ui.Box().Style(s.Size(6, 6), s.Radius(3), s.Background(themed(func(t *ui.Theme) s.Color { return frostui.ToneLine(t, frostui.Neutral) })))
			})
		}
		label := frostui.Body(title).Style(s.Grow(1), s.SingleLine(true))
		switch {
		case active:
			label.Style(s.FontWeight(600))
		case failed:
			label.Style(s.TextColor(s.Palette.Danger), s.FontWeight(600))
		case !done:
			label.Style(s.TextColor(s.Palette.TextMuted))
		}
		if active && st.stepFraction > 0 {
			frostui.Caption(fmt.Sprintf("%d%%", int(st.stepFraction*100))).Style(s.FontFeatures("tnum"))
		}
	})
}

// startupNotes is what the new system asks for as it starts the first time.
func (a *app) startupNotes() []string {
	var notes []string
	switch a.c.encryption {
	case "luks-passphrase":
		notes = append(notes, "At startup you will be asked for your disk passphrase.")
	case "tpm2-luks", "tpm2-luks-passphrase":
		notes = append(notes, "The TPM unlocks the disk automatically at startup.")
	}
	if a.machine.env.SecureBoot && a.c.mok == "enroll" {
		// Conditional: firn cannot tell whether the screen will appear, or what
		// it offers. The steps are those of the Secure Boot guide.
		// mokutil skips a key that is already in a pending request, which then
		// keeps the password of the install that made it.
		// The menu opens on Continue boot, which gives up the request, so a
		// key press is right only for the countdown. MokManager deletes the
		// request before it shows the menu, so a restart there loses it too: a
		// test VM restarted after about 5 minutes. The way back is the key file
		// on the ESP (secureboot.KeyFile). Anyone with root can replace that
		// file, so the fingerprint check stays in front of Continue; the guide
		// has the fingerprint, because it depends on the image.
		notes = append(notes,
			"If a blue MOK management screen appears at startup, press a key only if it counts down. If it offers Enroll MOK, choose it, then Continue and Yes, enter your one-time password, then reboot. If the password is refused, try the one from an earlier install.",
			"Answer the menu right away. If it is left alone, the machine may restart (a test machine did after about 5 minutes). The enrollment request is then lost, and startup stops at a Security Violation.",
			"The way back is the key file on the EFI partition: choose OK, and press a key if it counts down. Choose Enroll key from disk, EFI-SYSTEM, snosi-secure-boot-key.cer, then View key 0. Check the fingerprint as the Secure Boot guide at frostyard.github.io/firn says. Only if it matches, press a key to go back, then choose Continue, Yes and Reboot.",
		)
	}
	return notes
}

// outcome is the success or failure panel above the progress, in tone.
func (a *app) outcome(tone frostui.Tone) {
	st := &a.inst
	ui.Column().Style(s.Padding(20), s.Gap(14), s.Radius(frostui.RadiusCard), s.Align(s.Stretch), toneFace(tone)).Children(func() {
		ui.Row().Style(s.Gap(14), s.Align(s.Start)).Children(func() {
			frostui.Icon(toneIcon(tone)).Style(s.FontSize(32), s.TextColor(toned(tone)), s.NoShrink(true))
			ui.Column().Style(s.Gap(3), s.Grow(1), s.Shrink(1)).Children(func() {
				headline := func(text string) ui.Element {
					return ui.Text(text).Style(s.FontSize(frostui.TextSize(18)), s.FontWeight(s.Bold))
				}
				switch {
				case tone == frostui.Success:
					headline("Your new system is ready")
					next := a.startupNotes()
					if !strings.Contains(a.c.encryption, "luks") {
						next = append([]string{"Restart when you are ready."}, next...)
					}
					ui.Column().Style(s.Gap(frostui.SpaceS)).Children(func() {
						for _, note := range next {
							frostui.Body(note)
						}
					})
				case st.stoppedByUser():
					headline("The installation was stopped")
					if st.currentName() == "release-disk" || strings.HasPrefix(st.currentName(), "preflight-") {
						frostui.Body("Partitioning did not start. Storage already closed stays closed.")
					} else {
						frostui.Body("If partitioning started, the disk may not boot until you install again.")
					}
					if st.storeUnmountFailed {
						frostui.Body(progress.StoreUnmountRebootHint)
					}
				default:
					ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
						headline(failureTitle(st.errCode))
						if st.errCode != "" {
							tag(st.errCode, frostui.Danger, true)
						}
					})
					if hint := failureHint(st.errCode); hint != "" {
						frostui.Body(hint)
					}
					frostui.Body(st.errMessage).Selectable()
				}
			})
		})
		for _, item := range st.summary {
			callout(frostui.Warning, summaryTitle(item.Code), item.Detail)
		}
		if st.recipePath != "" && st.errCode != progress.CodeDiskChoiceChanged && st.errCode != progress.CodeDiskReleaseBlocked && !st.storeUnmountFailed {
			ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
				frostui.Muted("Reproduce this install without the wizard:")
				codeBlock(reproduceCommand(a.c.disk, st.recipePath))
				if !a.machine.demo {
					frostui.Caption("The recipe and its secret files remain until this environment restarts.")
				}
			})
		}
		if a.status != "" {
			frostui.Muted(a.status)
		}
	})
}

func (a *app) installFooter() {
	st := &a.inst
	switch st.phase {
	case phaseRunning:
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Grow(1), s.Shrink(1), s.Align(s.Center)).Children(func() {
			frostui.Icon(iconPower).Style(s.TextColor(s.Palette.TextMuted))
			frostui.Muted("Keep the computer plugged in and awake until the install finishes.").Style(s.SingleLine(true))
		})
		ghostButton("Stop installation").Disabled(st.canceling).OnClick(a.act(func() { a.askCancel = true }))
	case phaseDone:
		if a.kiosk {
			a.kioskFooter()
			return
		}
		ui.Spacer()
		ghostButton("Close").OnClick(a.act(a.quit))
		frostui.LabeledButton(iconPower, "Restart now", true).OnClick(a.act(a.reboot))
	case phaseFailed:
		if a.kiosk {
			a.kioskFooter()
			return
		}
		ui.Spacer()
		ghostButton("Close").OnClick(a.act(a.quit))
		a.retryButton()
	}
}

// kioskFooter is the end screen's actions on installer media, where Close
// does nothing: the console installer, power off and restart. The primary
// action is Restart unless an in-session retry is available.
func (a *app) kioskFooter() {
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(10), s.Justify(s.End), s.Align(s.Center)).Children(func() {
		failed := a.inst.phase == phaseFailed
		ghostButton("Use the console installer").Tooltip("Use the console installer (Ctrl+Shift+T)").OnClick(a.act(a.useConsole))
		if failed {
			a.retryButton()
		}
		frostui.LabeledButton(iconPower, "Power off", false).Tooltip("Power off (Ctrl+Shift+P)").OnClick(a.act(a.powerOff))
		frostui.LabeledButton(iconRefresh, "Restart", !failed || a.inst.storeUnmountFailed).Tooltip("Restart (Ctrl+Shift+R)").OnClick(a.act(a.reboot))
	})
}

func (a *app) retryButton() {
	if a.inst.storeUnmountFailed {
		return
	}
	label := "Back to review"
	switch a.inst.errCode {
	case progress.CodeDiskChoiceChanged:
		label = "Choose disk again"
	case progress.CodeDiskReleaseBlocked:
		label = "Try again"
	}
	frostui.LabeledButton(iconArrowLeft, label, true).OnClick(a.act(a.retry))
}

// confirmMatches reports whether the typed path confirms the current disk.
func (a *app) confirmMatches(text string) bool {
	d, ok := a.chosenDisk()
	return ok && a.confirmOpen && text == d.Path
}

// confirmDialog is the typed confirmation: the user must type the exact
// disk path, the rule headless installs enforce with --confirm. Both ways to
// go on, Enter in the field and the button, check the typed text again as
// they run, so a disabled button is never the only guard. Neither goes on
// while a disk scan runs, and a finished scan closes the dialog (setDisks).
func (a *app) confirmDialog() {
	typed := a.text(&a.confirmText)
	// confirmed takes what the field holds and reports whether it names the
	// chosen disk while the dialog is open and no scan runs.
	confirmed := func() bool {
		a.confirmText = typed.Peek()
		return a.confirmMatches(a.confirmText)
	}
	install := a.act(func() {
		ok := confirmed()
		if a.refuseThrough(pageReview) {
			return
		}
		if ok {
			a.startInstall()
			return
		}
		// Never repeat what was typed: it can be anything.
		a.refuseField(fieldConfirm, "Type "+a.c.disk+" to confirm: The path does not match.")
	})
	ui.DialogBase(a.flag(&a.confirmOpen), func(backdrop, panel ui.Element) {
		target := a.c.disk
		dialogPanel(backdrop, panel, 500, "Confirm install")
		backdrop.Style(s.Padding(frostui.SpaceM))
		panel.Style(s.MaxHeight(s.Percent(100)))
		// The disk's description follows the scan rather than being taken
		// once, so it can never name a disk other than the chosen one.
		a.follow(func() {
			d, _ := a.chosenDisk()
			ui.Row().Style(s.Gap(14), s.Align(s.Start)).Children(func() {
				frostui.IconTile(iconWarning, frostui.Danger, 44).Style(s.NoShrink(true))
				ui.Column().Style(s.Gap(6), s.Grow(1), s.Shrink(1)).Children(func() {
					ui.Text("Erase "+d.title()+" and install "+displayName(a.c.entry.Name)+"?").
						Style(s.FontSize(frostui.TextSize(17)), s.FontWeight(s.Bold))
					frostui.Body(fmt.Sprintf("Everything on %s (%s) will be permanently destroyed. This cannot be undone.", d.Path, humanBytes(d.Size))).
						Style(s.TextColor(s.Palette.TextMuted))
				})
			})
			if warning := d.plan.OtherDisksWarning(); warning != "" {
				frostui.Toned(warning, frostui.Warning)
			}
			if desc := d.plan.Details(); desc != "" {
				// Give the viewport, not the warning or the controls, the
				// contraction needed to fit a small installer display.
				ui.ScrollView().Style(s.MinHeight(0), s.MaxHeight(210), s.Shrink(1), s.Align(s.Stretch), s.Padding(0, frostui.SpaceS, 0, 0)).
					KeepScrollbars(true).Label("Storage release plan").Focusable().Children(func() {
					frostui.Body(desc)
				})
			}
			if ids := diskIdentity(d); ids != "" {
				frostui.Mono(ids).Style(s.TextColor(s.Palette.TextMuted), s.Padding(10, 12), codeFace()).Selectable()
			}
		})
		ui.Field("Type "+target+" to confirm", func() {
			input := ui.TextInput(typed).Placeholder(target).OnSubmit(install)
			a.control(input.Style(s.Font("monospace")).AutoFocus(), fieldConfirm)
		}).Description("Erase and install becomes available when the path matches.")
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Justify(s.End)).Children(func() {
			ghostButton("Cancel").OnClick(a.act(func() { a.confirmOpen = false }))
			dangerButton("Erase and install", "").Disabled(func() bool { return typed.Get() != target }).OnClick(install)
		})
	})
}

// keyGroups splits a recovery key into groups of n characters for reading.
func keyGroups(key string, n int) []string {
	var out []string
	for len(key) > n {
		out = append(out, key[:n])
		key = key[n:]
	}
	if key != "" {
		out = append(out, key)
	}
	return out
}

func (a *app) acknowledgeRecoveryKey() {
	if !a.keyPending() || !a.keySaved {
		return
	}
	a.inst.recoveryKey = ""
	if a.keyAck != nil {
		close(a.keyAck)
		a.keyAck = nil
	}
}

// recoveryKeyDialog shows a generated recovery key until the user says it
// is stored, then forgets it (progress protocol, recovery-key disclosure).
func (a *app) recoveryKeyDialog() {
	// The dialog shows while a key waits. Escape and a press outside close
	// nothing: the watch sets it open again while the key is pending.
	open := ui.NewSignal(false)
	ui.Watch(a.shows(a.keyPending), func(on, _ bool) { open.Set(on) })
	ui.Watch(open.Get, func(on, _ bool) {
		if !on && a.keyPending() {
			open.Set(true)
		}
	})
	saved := a.flag(&a.keySaved)
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		dialogPanel(backdrop, panel, 540, "Recovery key")
		ui.Row().Style(s.Gap(14), s.Align(s.Start)).Children(func() {
			frostui.IconTile(iconKey, frostui.Warning, 44).Style(s.NoShrink(true))
			ui.Column().Style(s.Gap(6), s.Grow(1), s.Shrink(1)).Children(func() {
				ui.Text("Save your recovery key").Style(s.FontSize(frostui.TextSize(17)), s.FontWeight(s.Bold))
				frostui.Body("The install is paused. Write it down or photograph it, and keep it somewhere other than this disk. You will need the key if the TPM cannot unlock the disk. It will not be shown again.").
					Style(s.TextColor(s.Palette.TextMuted))
			})
		})
		groups := keyGroups(a.inst.recoveryKey, 8)
		ui.Column().Style(s.Gap(10), s.Padding(16), codeFace()).Unselectable().Children(func() {
			a.keyReader(groups)
			frostui.Caption(keyNote).Label(keyNoteSpoken).Style(s.TextAlign(s.Center))
		})
		// No Copy button and no text selection: the clipboard outlives the
		// installer (mygo hands it to the clipboard manager on quit), and the
		// key must stay in-process (progress protocol, recovery-key
		// disclosure). The window cannot close until the key is acknowledged.
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Checkbox(saved, fmt.Sprintf("I wrote down or photographed all %d key groups", len(groups)))
			ui.Spacer()
			gradientButton("Continue", iconArrowRight).Disabled(func() bool { return !saved.Get() }).OnClick(a.act(a.acknowledgeRecoveryKey))
		})
	})
}
