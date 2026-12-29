package installer

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
	"github.com/skip2/go-qrcode"

	"github.com/frostyard/firn/internal/luks"
)

type recoveryStep int

const (
	recoverySaveKey recoveryStep = iota
	recoveryShowQR
	recoveryPickUSB
	recoveryCheckGroups
	recoveryUSBVerified
)

const (
	usbSave          = "Save to USB…"
	showRecoveryQR   = "Show QR code"
	checkRecovery    = "Check my copy"
	backToKey        = "Back to key"
	continueRecovery = "Continue installation"
	recoveryPaused   = "Install paused"
)

// heading is shared between the visible page and its announcement. It must
// not include the key, QR payload, or anything typed into the check fields.
func (step recoveryStep) heading() (string, string) {
	switch step {
	case recoveryShowQR:
		return "Scan to save the key", "Use a private offline scanner. The QR code contains the full key, not a website. You will type the key at boot, not scan it."
	case recoveryPickUSB:
		return "Save to a separate USB drive", "The installer writes a plain-text key file and reads it back. Keep the drive private; anyone with the file can use the key."
	case recoveryCheckGroups:
		return "Check your saved copy", "The key is hidden. From your copy, type the two groups below in lowercase. If you saved one line, count eight letters per group from the start."
	case recoveryUSBVerified:
		return "USB copy checked", "The installer read back " + recoveryFilename + " and it matched. You can remove the drive now. Keep it somewhere safe."
	default:
		return "Save your recovery key", "If automatic unlock fails, enter this key at the disk unlock prompt. Keep your copy somewhere you can reach without this computer."
	}
}

func recoveryHeading(step recoveryStep, icon string) {
	title, detail := step.heading()
	cardHeader(icon, title, detail).Role(ui.RoleHeading).Level(1)
}

type recoverySave struct {
	step      recoveryStep
	groups    [2]int // one-based, fixed for this pause, zero when not yet chosen
	answers   [2]string
	mismatch  bool
	qr        *ui.Bitmap
	volumes   []usbVolume
	busy      bool
	usbStatus string
}

func (a *app) forgetRecoveryKey() {
	a.inst.recoveryKey = ""
	a.keySave = recoverySave{}
}

// Only the two successful check paths call this. Neither a write attempt nor
// leaving a dialog may release the producer waiting in progress.Emit.
func (a *app) resumeWithCheckedKey() {
	if !a.keyPending() || a.inst.canceling || a.keySave.busy {
		return
	}
	a.forgetRecoveryKey()
	if a.keyAck != nil {
		close(a.keyAck)
		a.keyAck = nil
	}
}

func (a *app) beginRecoveryCheck() {
	if !a.keyPending() || (a.keySave.step != recoverySaveKey && a.keySave.step != recoveryShowQR) {
		return
	}
	if len(a.inst.recoveryKey) != 32 {
		a.sayRefused("The key has an unexpected length and cannot be checked.")
		return
	}
	if a.keySave.groups[0] == 0 {
		// Pick two distinct positions uniformly. This checks transcription,
		// not authentication, so the pair is not a secret.
		i, j := rand.IntN(4), rand.IntN(3)
		if j >= i {
			j++
		}
		a.keySave.groups = [2]int{min(i, j) + 1, max(i, j) + 1}
	}
	a.keySave.qr = nil
	a.keySave.step = recoveryCheckGroups
}

func (a *app) verifyRecoveryGroups() {
	st := &a.keySave
	if !a.keyPending() || st.step != recoveryCheckGroups {
		return
	}
	groups := luks.RecoveryKeyGroups(a.inst.recoveryKey)
	match := 1
	for i, n := range st.groups {
		if n < 1 || n > len(groups) || len(groups[n-1]) != 8 {
			return
		}
		match &= subtle.ConstantTimeCompare([]byte(st.answers[i]), []byte(groups[n-1]))
	}
	if match == 1 && st.groups[0] != st.groups[1] {
		a.resumeWithCheckedKey()
		return
	}
	st.answers = [2]string{}
	st.mismatch = true
	a.sayRefused("The groups do not match. Try again from your saved copy, or go back to the key.")
}

func (a *app) backToRecoveryKey() {
	if a.keySave.busy {
		return
	}
	groups := a.keySave.groups
	a.keySave = recoverySave{groups: groups}
}

// No command, network API, or temporary image file ever receives the key.
// QR images keep the standard white quiet zone even in dark appearance.
func recoveryQR(key string) (*ui.Bitmap, error) {
	code, err := qrcode.New(key, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(code.Image(-6)).Pixelated(), nil
}

func (a *app) showRecoveryQR() {
	qr, err := recoveryQR(a.inst.recoveryKey)
	if err != nil {
		a.sayRefused("Could not show a QR code. Write the key down or save it to USB instead.")
		return
	}
	a.keySave.qr, a.keySave.step = qr, recoveryShowQR
}

// The slow device operations do not block the UI thread. Discard a late
// result after cancellation or a changed pause, rather than accepting it for
// a new key. The quit path waits for any temporary mount to unwind.
func (a *app) runRecoveryUSB(work func(context.Context) func()) {
	ctx, ack := a.keyCtx, a.keyAck
	if ctx == nil {
		ctx = a.ctx
	}
	a.keySave.busy = true
	done := make(chan struct{})
	a.keyUSBDone = done
	go func() {
		defer close(done)
		apply := work(ctx)
		a.post(func() {
			if ctx.Err() == nil && a.keyPending() && a.keyAck == ack && a.keyUSBDone == done && a.keySave.step == recoveryPickUSB && !a.inst.canceling {
				a.keySave.busy = false
				apply()
			}
		})
	}()
}

func (a *app) scanRecoveryUSB() {
	if !a.keyPending() || a.keySave.busy {
		return
	}
	st := &a.keySave
	st.step, st.volumes, st.usbStatus = recoveryPickUSB, nil, "Looking for USB drives…"
	usb, target := a.keyUSB, a.keyTarget
	if usb == nil {
		st.usbStatus = "No USB drive is available in the demo."
		return
	}
	a.runRecoveryUSB(func(ctx context.Context) func() {
		volumes, err := usb.volumes(ctx, target)
		return func() {
			switch {
			case err != nil:
				st.usbStatus = "Could not verify a separate USB drive. Use another way to save the key."
			case len(volumes) == 0:
				st.usbStatus = "No suitable drive found. Insert an unmounted FAT32 or exFAT USB drive and scan again."
			default:
				st.volumes, st.usbStatus = volumes, "Choose the USB drive to save the key on."
			}
		}
	})
}

func (a *app) saveRecoveryUSB(v usbVolume) {
	st := &a.keySave
	if !a.keyPending() || st.step != recoveryPickUSB || st.busy || a.keyUSB == nil || !slices.Contains(st.volumes, v) {
		return
	}
	usb, target, key := a.keyUSB, a.keyTarget, a.inst.recoveryKey
	st.volumes, st.usbStatus = nil, "Saving and checking the file. Leave the USB drive plugged in…"
	a.runRecoveryUSB(func(ctx context.Context) func() {
		err := usb.save(ctx, target, v, key)
		return func() {
			if err == nil {
				st.step, st.usbStatus = recoveryUSBVerified, ""
			} else {
				st.usbStatus = recoveryUSBFailure(err)
			}
		}
	})
}

func recoveryUSBFailure(err error) string {
	var message string
	switch {
	case errors.Is(err, errUSBExists):
		message = recoveryFilename + " already exists. It was not replaced. Try a different drive."
	case errors.Is(err, errUSBIdentity):
		message = "Could not verify that USB drive. Plug it in again and scan, or use another way to save the key."
	case errors.Is(err, errUSBWriteProtected):
		message = "The USB drive is write-protected. Try a different drive or another way to save the key."
	case errors.Is(err, errUSBFull):
		message = "The USB drive is full. Try a different drive or another way to save the key."
	default:
		message = "Could not save and check the file. Try a different drive or another way to save the key."
	}
	if errors.Is(err, errUSBKeyMayRemain) {
		message += " The drive may already hold the key. Keep the drive safe or delete " + recoveryFilename + "."
	}
	return message
}

func (a *app) recoveryKeyDialog() {
	// Escape or a press outside cannot dismiss this pause. Switching steps
	// removes the old subtree, including key text, QR and accessibility nodes.
	open := ui.NewSignal(false)
	ui.Watch(a.shows(a.keyPending), func(on, _ bool) { open.Set(on) })
	ui.Watch(open.Get, func(on, _ bool) {
		if !on && a.keyPending() {
			open.Set(true)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		dialogPanel(backdrop, panel, 660, "Recovery key")
		backdrop.Style(s.Padding(frostui.SpaceM))
		panel.Style(s.MaxHeight(s.Percent(100)), s.Gap(0))
		ui.ScrollView().Style(s.MinHeight(0), s.Align(s.Stretch), s.Padding(0, frostui.SpaceXS, 0, 0)).Children(func() {
			ui.Column().Style(s.Gap(frostui.SpaceM), s.Align(s.Stretch)).Children(func() {
				ui.DynamicOn(func() recoveryStep { a.rev.Get(); return a.keySave.step }, func(step recoveryStep) {
					keySteps(step == recoveryCheckGroups || step == recoveryUSBVerified)
					switch step {
					case recoverySaveKey:
						a.recoveryKeySavePage()
					case recoveryShowQR:
						a.recoveryQRPage()
					case recoveryPickUSB:
						a.recoveryUSBPage()
					case recoveryCheckGroups:
						a.recoveryCheckPage()
					case recoveryUSBVerified:
						a.recoveryUSBVerifiedPage()
					}
				})
			})
		})
	})
}

func keySteps(check bool) {
	const save, verify = "Save key", "Check your copy"
	first, second := "Step 1: "+save, "Step 2: "+verify
	if check {
		second += " (current)"
	} else {
		first += " (current)"
	}
	// Present the steps as one text. Orca can read the pill and the plain
	// caption out of visual order when they are separate nodes.
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center), s.Wrap(true)).
		Role(ui.RoleText).Label(first + ". " + second + ". " + recoveryPaused + ".").Children(func() {
		if check {
			frostui.Caption("1  " + save).AccessHidden(true)
			frostui.Pill("2  "+verify, frostui.Accent).AccessHidden(true)
		} else {
			frostui.Pill("1  "+save, frostui.Accent).AccessHidden(true)
			frostui.Caption("2  " + verify).AccessHidden(true)
		}
		ui.Spacer()
		frostui.Pill(recoveryPaused, frostui.Warning).AccessHidden(true)
	})
}

func (a *app) recoveryKeySavePage() {
	recoveryHeading(recoverySaveKey, iconKey)
	groups := luks.RecoveryKeyGroups(a.inst.recoveryKey)
	ui.Column().Style(s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceM), codeFace()).Unselectable().Children(func() {
		a.keyReader(groups)
		frostui.Caption(keyNote).Label(keyNoteSpoken).Style(s.TextAlign(s.Center))
	})
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Wrap(true)).Children(func() {
		ghostButton(usbSave).OnClick(a.act(a.scanRecoveryUSB))
		ghostButton(showRecoveryQR).OnClick(a.act(a.showRecoveryQR))
	})
	frostui.Body("Or write it down. Keep all four groups in order.")
	callout(frostui.Warning, "Never save the key on the disk it unlocks.", "")
	ui.Divider()
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Column().Style(s.Gap(frostui.SpaceXS), s.Grow(1), s.Shrink(1)).Children(func() {
			frostui.Strong("Next: check your saved copy")
			frostui.Muted("The installer hides the key and asks for two of the four groups.")
		})
		gradientButton(checkRecovery, iconArrowRight).OnClick(a.act(a.beginRecoveryCheck))
	})
}

func (a *app) recoveryQRPage() {
	recoveryHeading(recoveryShowQR, iconKey)
	ui.Image(a.keySave.qr).Label("Recovery key QR code").Style(s.AlignSelf(s.Center))
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Justify(s.End)).Children(func() {
		ghostButton(backToKey).AutoFocus().OnClick(a.act(a.backToRecoveryKey))
		gradientButton(checkRecovery, iconArrowRight).OnClick(a.act(a.beginRecoveryCheck))
	})
}

func (a *app) recoveryUSBPage() {
	recoveryHeading(recoveryPickUSB, iconKey)
	ui.Text(a.live(func() string { return a.keySave.usbStatus }))
	a.follow(func() {
		for _, v := range a.keySave.volumes {
			ui.Button(v.title()).OnClick(a.act(func() { a.saveRecoveryUSB(v) }))
		}
	})
	busy := a.shows(func() bool { return a.keySave.busy })
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Justify(s.End)).Children(func() {
		ghostButton(backToKey).Disabled(busy).OnClick(a.act(a.backToRecoveryKey))
		ghostButton("Scan again").Disabled(busy).OnClick(a.act(a.scanRecoveryUSB))
	})
}

func (a *app) recoveryUSBVerifiedPage() {
	recoveryHeading(recoveryUSBVerified, iconCheck)
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Justify(s.End)).Children(func() {
		ghostButton(backToKey).AutoFocus().OnClick(a.act(a.backToRecoveryKey))
		gradientButton(continueRecovery, iconArrowRight).OnClick(a.act(func() {
			if a.keySave.step == recoveryUSBVerified {
				a.resumeWithCheckedKey()
			}
		}))
	})
}

func (a *app) recoveryCheckPage() {
	recoveryHeading(recoveryCheckGroups, iconKey)
	st := &a.keySave
	var fields [2]ui.Element
	submit := a.act(a.verifyRecoveryGroups)
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Start)).Children(func() {
		for i, n := range st.groups {
			label := fmt.Sprintf("Group %d of 4", n)
			answer := a.text(&st.answers[i])
			ui.Field(label, func() {
				fields[i] = ui.TextInput(answer).Password(true).MaxLength(9).Placeholder("8 letters").
					OnPaste(func(string) bool { return true }).OnSubmit(func() {
					if i == 0 {
						fields[1].Focus(ui.FocusOptions{FocusVisible: true})
						return
					}
					submit()
					if a.keyPending() {
						fields[0].Focus(ui.FocusOptions{FocusVisible: true})
					}
				}).Element
				if i == 0 {
					fields[i].AutoFocus()
				}
			}).Style(s.MinWidth(0), s.Grow(1), s.Shrink(1))
			// Set this after Field supplies its visual label. MyGo's GTK
			// bridge reads a masked input as an ordinary entry with no text.
			// Report presence only, never the value or its length.
			fields[i].Label(func() string {
				name := label + ", hidden input"
				if answer.Get() != "" {
					name += ", entry present"
				}
				return name
			})
		}
	})
	ui.Show(a.shows(func() bool { return st.mismatch }), func() {
		callout(frostui.Danger, "The groups do not match.", "Try again from your saved copy, or go back to the key.")
	})
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Justify(s.End)).Children(func() {
		ghostButton(backToKey).OnClick(a.act(a.backToRecoveryKey))
		gradientButton(continueRecovery, iconArrowRight).Disabled(a.shows(func() bool {
			return st.answers[0] == "" || st.answers[1] == ""
		})).OnClick(submit)
	})
}
