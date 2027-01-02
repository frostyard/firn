package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/catalog"
	"github.com/frostyard/firn/internal/consolewifi"
	"github.com/frostyard/firn/internal/disk"
)

// Each page is made as it opens. What it shows of the app's state follows
// it: conditions through shows, messages through live, and the parts
// without text inputs through follow.

// live is a text that follows the app's state.
func (a *app) live(fn func() string) func() string {
	return func() string {
		a.rev.Get()
		return fn()
	}
}

// errOf is the message to show under field, following the app's state.
func (a *app) errOf(field string) func() string {
	return a.live(func() string { return a.errText(field) })
}

// switchLabeled is a switch named for assistive technology, with no text of
// its own: the row it ends shows the text.
func switchLabeled(on *ui.Signal[bool], label string) ui.Element {
	return ui.Switch(on, "").Label(label)
}

// grid lays its children out in n columns of equal width.
func grid(n int) ui.Element {
	return ui.Box().Style(s.Columns(s.Repeat(n, s.Fr(1))))
}

// --- welcome ---

const welcomeTitle = "Install an operating system"

func (a *app) welcomePage() {
	ui.Shortcut(0, ui.KeyEnter, a.act(func() {
		if a.page == pageWelcome {
			a.next()
		}
	}))
	ui.Column().Style(wizardLayout(s.Padding(48, 56, 40), s.Padding(28, frostui.SpaceL, 32)), s.Gap(frostui.SpaceXL), s.MaxWidth(860), s.Align(s.Stretch)).Children(func() {
		frostui.Hero(frostui.HeroIcon{Logo: logo}, welcomeTitle,
			"Answer a few questions, review every choice, and only then does anything touch your disk. Defaults are filled in for you; change whatever you like.")

		if a.kb.canChoose() || a.kb.demo {
			frostui.Card().Children(func() {
				a.field("system.keyboard", ui.Field("Keyboard layout", func() {
					keyboardInput(a.text(&a.c.keyboard), a.lists).Placeholder("English (US)")
				}).Description(a.live(a.keyboardDescription)))
				a.follow(func() {
					if a.kb.notice != "" {
						callout(frostui.Warning, "Keyboard layout", a.kb.notice)
					}
				})
			})
		}
		if a.networkRef != "" {
			a.retryNetworkWhileOffline()
			a.follow(a.welcomeNetwork)
		}

		frostui.Card().Children(func() {
			cardHeader(iconChip, "This computer", "What the installer detected")
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Wrap(true)).Children(func() {
				m := a.machine
				capability := func(icon, yes, no string, ok bool) {
					text, tone := no, frostui.Neutral
					if ok {
						text, tone = yes, frostui.Success
					}
					frostui.IconPill(icon, text, tone)
				}
				capability(iconChip, "UEFI firmware", "No UEFI firmware", m.uefi)
				capability(iconShield, "Secure Boot on", "Secure Boot off", m.env.SecureBoot)
				capability(iconKey, "TPM 2.0 present", "No TPM 2.0", m.env.TPM)
			})
			if !a.machine.uefi {
				callout(frostui.Danger, "This computer cannot run snosi", a.errs[fieldUEFI].msg)
			}
			for _, n := range a.notices {
				callout(frostui.Warning, "Image list", n)
			}
		})

		grid(3).Style(s.Gap(frostui.SpaceM)).Children(func() {
			steps := []struct {
				icon, title, body string
			}{
				{iconList, "Choose", "Pick an image, a disk, security and your account."},
				{iconEye, "Review", "See every choice and the exact recipe the installer will run."},
				{iconDownload, "Install", "Confirm the disk by name; the installer does the rest."},
			}
			for i, st := range steps {
				frostui.Card().Key(i).Style(s.Gap(10)).Children(func() {
					ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
						frostui.IconTile(st.icon, frostui.Accent, 32)
						frostui.Label(fmt.Sprintf("%d", i+1))
					})
					frostui.Heading(st.title)
					frostui.Muted(st.body)
				})
			}
		})
	})
}

func (a *app) welcomeFooter() {
	size := ui.Current().Size()
	// At the minimum width there is room for three actions, but not for
	// the Enter hint beside them. Put it under Get started in that case.
	compactCheck := func() bool { return a.networkRef != "" && size.Get().Width < compactWizardWidth }
	enterHint := func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			frostui.Caption("or press")
			frostui.Shortcut("Enter")
		})
	}
	footerRow().Children(func() {
		ui.Column().Style(s.Gap(4), s.Align(s.Start)).Children(func() {
			gradientButton("Get started", iconArrowRight).Style(s.Padding(10, 20)).
				Disabled(a.shows(func() bool { return !a.machine.uefi || a.networkBlocker() != "" })).OnClick(a.act(a.next))
			ui.Show(a.shows(func() bool { return compactCheck() && a.networkBlocker() == "" }), enterHint)
		})
		if a.networkRef != "" {
			// Leave this control focusable during a background check.
			// checkNetwork already ignores overlapping requests.
			a.control(ghostButton("Check again").OnClick(a.act(a.checkNetwork)), fieldNetwork)
		}
		ui.Show(a.shows(func() bool { return !compactCheck() && a.networkBlocker() == "" }), enterHint)
		ui.Spacer()
		if a.kiosk {
			ghostButton("Use the console installer").Tooltip("Use the console installer (Ctrl+Shift+T)").OnClick(a.act(a.useConsole))
		}
		ui.Show(func() bool { return size.Get().Width >= compactWizardWidth }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				frostui.Shortcut("F1")
				frostui.Caption("keyboard shortcuts")
			})
		})
	})
}

func (a *app) welcomeNetwork() {
	switch a.network {
	case networkUnchecked:
		frostui.Loading(a.networkMessage())
	case networkOffline, networkRegistryUnavailable:
		detail := networkRequired
		if a.network == networkOffline {
			detail += " The installer checks again automatically."
		}
		callout(frostui.Warning, a.networkMessage(), detail)
		frostui.Card().Children(func() {
			cardHeader(iconGlobe, "Connect to the internet", "Plug in an Ethernet cable, or connect to Wi-Fi:")
			if a.screenReaderBoot {
				frostui.Body("The text console does not speak. Use Ethernet if you need speech, or ask for help connecting to Wi-Fi.")
			}
			if a.consoleWiFi {
				frostui.Body(a.live(func() string { return consolewifi.Instructions(a.c.keyboard) }))
			} else {
				frostui.Body("Press Ctrl+Alt+F2 and log in as root. Run nmtui and choose Activate a connection. Choose your Wi-Fi network. The Wi-Fi console uses the English (US) keyboard layout. Enter the network password if needed.")
				frostui.Body("Quit nmtui and run chvt 1 to return here. Choose Check again to retry now.")
			}
		})
	default:
		callout(frostui.Neutral, a.networkMessage(), "The installer needs internet access to download the system.")
	}
}

// --- system image ---

func (a *app) imagePage() {
	cards := make([]ui.Element, len(a.catalog))
	// An image's problem is fixed at the card chosen.
	chosen := func(i int) { a.control(cards[i], "image.ref", "image.cosign_pub_key") }
	sel := bind(a, func() int { return max(indexOf(a.catalog, a.c.entry), 0) }, func(i int) {
		a.c.setEntry(a.catalog[i])
		chosen(i)
	})
	ui.RadioGroup(func() {
		for i, e := range a.catalog {
			cards[i] = choiceCard(sel, i, imageIcon(e), displayName(e.Name), e.PickerDescription(), nil).Key(e.Name)
		}
	}).Style(s.Gap(10)).Label("System")
	chosen(sel.Peek())
	a.follow(func() {
		if msg := a.errText("image.ref"); msg != "" {
			callout(frostui.Danger, "This image cannot be installed", msg)
		}
		if msg := a.errText("image.cosign_pub_key"); msg != "" {
			callout(frostui.Danger, "The image's signing key is missing", msg)
		}
	})

	frostui.Card().Children(func() {
		cardHeaderWith(iconSparkle, frostui.Neutral, "Advanced options", "Most people can leave these alone.", func() {
			switchLabeled(a.flag(&a.c.advanced), "Advanced options")
		})
		ui.Show(a.shows(func() bool { return a.c.advanced }), func() {
			frostui.Heading("Install references")
			refs := make([]frostui.KeyValue, 0, len(a.catalog))
			for _, e := range a.catalog {
				refs = append(refs, frostui.KeyValue{Key: displayName(e.Name), Value: e.Ref, Mono: true})
			}
			frostui.KeyValues(refs)
			a.field("image.target_ref", ui.Field("Update reference", func() {
				ui.TextInput(a.text(&a.c.targetRef)).Placeholder(a.live(func() string { return a.c.entry.Ref })).Style(s.Font("monospace"))
			}).Description(a.live(func() string {
				return "Where the installed system looks for updates. Leave empty to follow " + a.c.entry.Ref + "."
			})))
			desc := "GRUB 2 is available because Secure Boot is off."
			if a.machine.env.SecureBoot {
				desc = "Secure Boot is on, so systemd-boot is required: the installer's key enrollment stages a signed systemd-boot chain."
			}
			ui.Field("Bootloader", func() {
				boot := a.text(&a.c.bootloader)
				ui.RadioGroup(func() {
					a.control(ui.Radio(boot, "systemd", "systemd-boot (default)"), "target.bootloader")
					ui.Radio(boot, "grub2", "GRUB 2").Disabled(a.machine.env.SecureBoot)
				}).Style(s.Direction(s.Horizontal), s.Gap(20))
			}).Description(desc).Error(a.errOf("target.bootloader"))
		})
	})
}

func indexOf(entries []catalog.Entry, e catalog.Entry) int {
	for i, x := range entries {
		if x.Name == e.Name && x.Ref == e.Ref {
			return i
		}
	}
	return -1
}

func imageIcon(e catalog.Entry) string {
	d := strings.ToLower(e.Description)
	switch {
	case strings.Contains(d, "server") || strings.Contains(d, "headless"):
		return iconServer
	case strings.Contains(d, "surface") || strings.Contains(d, "tablet"):
		return iconTablet
	}
	return iconMonitor
}

// displayName capitalizes an image name for headings.
func displayName(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	if r == utf8.RuneError {
		return name
	}
	return string(unicode.ToUpper(r)) + name[size:]
}

// --- storage ---

func (a *app) storagePage() {
	chosen := bind(a, func() disk.Selection { return a.diskChoice }, func(choice disk.Selection) {
		if a.disksLoading || a.disksErr != "" {
			return
		}
		for _, d := range a.disks {
			if choice == d.Selection() && d.refused == "" {
				a.setDiskChoice(choice)
				return
			}
		}
	})
	frostui.Card().Children(func() {
		cardHeaderWith(iconDrive, frostui.Accent, "Disk", "The whole disk is used. Partitions are created for you.", func() {
			frostui.LabeledButton(iconRefresh, "Rescan", false).Tooltip("Rescan disks (Ctrl+R)").
				Disabled(a.shows(func() bool { return a.disksLoading })).OnClick(a.act(a.rescan))
		})
		// The list takes the focus itself while it has no disk to choose; it
		// stays as scans come and go.
		list := ui.Column().Role(ui.RoleGroup).TabStop(false).Style(s.Align(s.Stretch)).Label(a.live(func() string {
			if a.diskUsable() {
				return ""
			}
			return "Target disk"
		}))
		list.Children(func() {
			// Made again when a scan changes it, not when the choice moves
			// among its cards.
			ui.DynamicOn(a.live(a.scanKey), func(string) {
				target := list
				defer func() { a.control(target, fieldDisk, "target.disk") }()
				switch {
				case a.disksLoading && len(a.disks) == 0:
					frostui.Loading("Looking for disks…")
				case a.disksErr != "":
					callout(frostui.Danger, "Could not list disks", a.disksErr)
				case len(a.disks) == 0:
					callout(frostui.Accent, "No disks found", "Connect a disk, then rescan.")
				default:
					ui.RadioGroup(func() {
						for _, d := range a.disks {
							card := a.diskCard(chosen, d)
							if d.refused == "" && target == list {
								target = card
							}
						}
					}).Style(s.Gap(frostui.SpaceS)).Label("Target disk")
				}
			})
		})
		a.follow(func() {
			if a.diskNotice != "" {
				callout(frostui.Warning, "Your disk choice was cleared", a.diskNotice)
			}
			if msg := a.errText(fieldDisk); msg != "" {
				frostui.Problem(msg)
			}
		})
	})

	frostui.Card().Children(func() {
		cardHeader(iconFile, "Filesystem", "How the system partition is formatted.")
		fs := a.text(&a.c.filesystem)
		ui.RadioGroup(func() {
			grid(3).Style(s.Gap(frostui.SpaceS)).Children(func() {
				fsCard(fs, "btrfs", "Btrfs", "Checksums and snapshots. Recommended.")
				fsCard(fs, "xfs", "XFS", "Fast and proven, great with large files.")
				fsCard(fs, "ext4", "ext4", "The classic Linux filesystem.")
			})
		}).Label("Filesystem")
		ui.Show(func() bool { return fs.Get() == "btrfs" }, func() {
			ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(4, 2, 0), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Gap(2), s.Grow(1), s.Shrink(1)).Children(func() {
					frostui.Strong("Create subvolumes")
					frostui.Muted("Top-level @, @home and @snapshots, for snapshot tools such as Snapper.")
				})
				switchLabeled(a.flag(&a.c.btrfsSubvolumes), "Create subvolumes")
			})
		})
	})

	a.follow(func() {
		if d, ok := a.chosenDisk(); ok {
			callout(frostui.Warning, "Everything on this disk will be erased",
				fmt.Sprintf("%s (%s, %s) is wiped when you install. Make sure anything you need from it is backed up.", d.title(), d.Path, humanBytes(d.Size)))
		}
	})
}

// scanKey changes whenever a scan changes what the disk list shows.
func (a *app) scanKey() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t\x00%s", a.disksLoading && len(a.disks) == 0, a.disksErr)
	for _, d := range a.disks {
		b.WriteString("\x00" + diskKey(d))
	}
	return b.String()
}

// diskKey covers everything the page shows about one disk: when a rescan
// changes any of it, the key changes. It includes the partition labels, which
// the disk card lists.
func diskKey(d diskInfo) string {
	return fmt.Sprintf("%q %q %d %q %q %q %q %q", d.Path, d.title(), d.Size, d.Transport, d.Serial, d.WWN, d.refused, append(disk.Labels(d.Device), d.plan.Description()))
}

// diskIdentity is the hardware identity the TUI's disk picker shows beside
// vendor and model: the serial number and WWN, which tell apart two disks of
// the same model.
func diskIdentity(d diskInfo) string {
	var parts []string
	if serial := strings.TrimSpace(d.Serial); serial != "" {
		parts = append(parts, "serial "+serial)
	}
	if w := strings.TrimSpace(d.WWN); w != "" {
		parts = append(parts, "wwn "+w)
	}
	return strings.Join(parts, "  ·  ")
}

// chosenDisk is the disk to install to. There is none while a scan runs or
// after it failed: a.c.disk only remembers the choice for the next good scan.
func (a *app) chosenDisk() (diskInfo, bool) {
	if a.disksLoading || a.disksErr != "" {
		return diskInfo{}, false
	}
	for _, d := range a.disks {
		if d.Path == a.c.disk && d.Selection() == a.diskChoice && d.refused == "" {
			return d, true
		}
	}
	return diskInfo{}, false
}

func (d diskInfo) accessibleName() string {
	state := "Available"
	switch {
	case d.refused != "":
		state = "Can't use: " + d.refused
	case d.plan.NeedsConsent():
		state = "In use or a storage member"
	}
	return fmt.Sprintf("%s, %s, %s. %s", d.title(), d.Path, humanBytes(d.Size), state)
}

func (a *app) diskCard(chosen *ui.Signal[disk.Selection], d diskInfo) ui.Element {
	icon := iconDrive
	if d.Transport == "usb" {
		icon = iconUSB
	}
	parts := []string{d.Path, humanBytes(d.Size)}
	if d.Transport != "" {
		parts = append(parts, strings.ToUpper(d.Transport))
	}
	body := strings.Join(parts, "  ·  ")
	card := choiceCard(chosen, d.Selection(), icon, d.title(), body, func() {
		if ids := diskIdentity(d); ids != "" {
			frostui.Mono(ids).Style(s.FontSize(frostui.TextSize(11.5)), s.TextColor(s.Palette.TextMuted))
		}
		labels := disk.Labels(d.Device)
		if len(labels) == 0 && d.refused == "" {
			frostui.Caption("No labeled partitions")
		}
		if len(labels) > 0 {
			ui.Row().Style(s.Gap(6), s.Wrap(true), s.Padding(2, 0, 0)).Children(func() {
				for _, l := range labels {
					tag(l, frostui.Neutral, false)
				}
			})
		}
		if d.refused == "" && d.plan.NeedsConsent() {
			frostui.Toned("In use or a storage member", frostui.Warning)
			frostui.Body(d.plan.Description())
		}
		if d.refused != "" {
			ui.Row().Style(s.Gap(6), s.Padding(2, 0, 0), s.Align(s.Start)).Children(func() {
				frostui.Icon(iconWarning).Style(s.FontSize(frostui.TextSize(13)), s.TextColor(s.Palette.Warning), s.NoShrink(true))
				frostui.Toned("Can't use: "+d.refused, frostui.Warning).Style(s.Grow(1), s.Shrink(1))
			})
		}
	}).Key(d.Path).Label(d.accessibleName())
	if d.refused != "" {
		// Keep the identity and warning readable; only the radio's input is disabled.
		card.Disabled(true).DimDisabled(false).
			Style(s.Disabled(s.Cursor(s.CursorDefault), s.BorderColor(s.Palette.Border)))
	}
	return card
}

func fsCard(fs *ui.Signal[string], value, title, body string) {
	chosen := func() bool { return fs.Get() == value }
	ui.RadioBase(fs, value).Key(value).Label(title).
		Style(s.Direction(s.Vertical), s.Padding(12, 14), s.Gap(6), s.Align(s.Stretch), chosenFace(chosen)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			chosenTitle(title, chosen).Style(s.Grow(1))
			radioMark(chosen)
		})
		frostui.Muted(body)
	})
}

// --- security ---

func (a *app) securityPage() {
	m := a.machine
	frostui.Card().Children(func() {
		hint := "No TPM 2.0 detected. Encryption is off by default. Choose Passphrase to encrypt without a TPM."
		if m.env.TPM {
			hint = "TPM 2.0 detected. Encryption is on by default. Choose No encryption to turn it off."
		}
		cardHeader(iconLock, "Disk encryption", hint)
		noTPM := "Needs a TPM 2.0 chip, and none was found."
		enc := a.text(&a.c.encryption)
		ui.RadioGroup(func() {
			a.control(choiceCard(enc, "none", iconUnlock, "No encryption",
				"Turn disk encryption off. Anyone with physical access to the disk can read it.", nil), "security.encryption")
			choiceCard(enc, "luks-passphrase", iconLock, "Passphrase",
				"LUKS2 encryption. Type the passphrase each time the computer starts.", nil)
			needsTPM := func() {
				if !m.env.TPM {
					frostui.Toned(noTPM, frostui.Warning)
				}
			}
			choiceCard(enc, "tpm2-luks", iconChip, "Automatic unlock with the TPM",
				"This computer's TPM unlocks the disk at boot. You get a recovery key to store safely.", needsTPM).Disabled(!m.env.TPM)
			choiceCard(enc, "tpm2-luks-passphrase", iconShield, "TPM with a passphrase fallback",
				"The TPM unlocks automatically; the passphrase opens the disk if it cannot.", needsTPM).Disabled(!m.env.TPM)
		}).Style(s.Gap(frostui.SpaceS)).Label("Disk encryption")
		a.follow(func() {
			if msg := a.errText("security.encryption"); msg != "" {
				frostui.Problem(msg)
			}
		})
		ui.Show(func() bool { return needsPassphrase(enc.Get()) }, func() {
			frostui.RowDivider().Style(s.Margin(4, 0))
			a.secretPair("Encryption passphrase", &a.c.passphrase, &a.c.passphraseConfirm,
				fieldPassphrase, fieldPassphraseConfirm, "A lost passphrase cannot be recovered.")
		})
	})
}

func (a *app) mokPage() {
	m := a.machine
	frostui.Card().Children(func() {
		cardHeader(iconShield, "Secure Boot", "")
		if !m.env.SecureBoot {
			frostui.Body("Secure Boot is off on this computer, so no key needs enrolling. You can turn Secure Boot on later from the firmware settings.").
				Style(s.TextColor(s.Palette.TextMuted))
			return
		}
		frostui.Body("Secure Boot is on. snosi's bootloader is signed with snosi's Machine Owner Key (MOK), which the firmware must trust.").
			Style(s.TextColor(s.Palette.TextMuted))
		mok := a.text(&a.c.mok)
		ui.RadioGroup(func() {
			a.control(choiceCard(mok, "enroll", iconKey, "Enroll snosi's key",
				"If MokManager offers enrollment at the next boot, use a one-time password to trust the key. Recommended.", nil), "security.mok")
			choiceCard(mok, "skip", iconSparkle, "Skip enrollment",
				"For people who manage Secure Boot keys themselves.", nil)
		}).Style(s.Gap(frostui.SpaceS)).Label("MOK enrollment")
		ui.Show(func() bool { return mok.Get() == "enroll" }, func() {
			frostui.RowDivider().Style(s.Margin(4, 0))
			a.secretPair("One-time MOK password", &a.c.mokPassword, &a.c.mokConfirm,
				fieldMokPassword, fieldMokConfirm, "Use printable ASCII only. Type it with the English (US) layout here and in MokManager at the next boot.")
		})
	})
}

// secretPair asks for a secret twice, with a show/hide toggle and a
// strength meter.
func (a *app) secretPair(label string, secret, confirm *string, field, confirmField, help string) {
	first, second := a.text(secret), a.text(confirm)
	matchHint := a.live(func() string {
		if strings.TrimSpace(*secret) == "" || *secret != *confirm {
			return ""
		}
		if field == fieldPassphrase {
			return "Passphrases match."
		}
		return "Passwords match."
	})
	announceOnLeave := a.announceSecretConfirmation(confirmField, matchHint)
	// Hiding makes the inputs again: hiding the text of one in place tells
	// assistive technology that its text, the password, was removed.
	ui.DynamicOn(a.shows(func() bool { return a.screenReaderBoot || !a.showSecret }), func(hidden bool) {
		grid(2).Style(s.GapX(14), s.GapY(4)).Children(func() {
			input := ui.Field(label, func() {
				ui.TextInput(first).Password(hidden).Label(label)
			})
			us := field == fieldPassphrase || field == fieldMokPassword
			if field == fieldPassphrase && a.c.unlockKeyboard.Layout != "" {
				input.Description(bootcimg.UnlockKeyboardHelp(a.c.unlockKeyboard.Layout))
			} else if us {
				if a.kb.external {
					input.Description("The startup prompt reads physical keys as English (US). Switch your computer to English (US) for this password, or use characters you know how to type on that layout.")
				} else {
					input.Description("Type with the English (US) layout. Use the same keys at startup.")
				}
			}
			a.field(field, input)
			a.field(confirmField, ui.Field("Confirm", func() {
				ui.TextInput(second).Password(hidden).Label("Confirm " + strings.ToLower(label)).OnFocusLeave(announceOnLeave)
			}).Description(func() string {
				if us && (field != fieldPassphrase || a.c.unlockKeyboard.Layout == "") {
					if a.kb.external {
						return strings.TrimSpace("Confirm the same characters you can type on English (US) at startup. " + matchHint())
					}
					return strings.TrimSpace("Confirm with the English (US) layout. " + matchHint())
				}
				return matchHint()
			}))
		})
	})
	strengthMeter(first)
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		frostui.Muted(help).Style(s.Grow(1), s.Shrink(1))
		if a.screenReaderBoot {
			return
		}
		a.follow(func() {
			eye, word := iconEye, "Show"
			if a.showSecret {
				eye, word = iconEyeOff, "Hide"
			}
			frostui.LabeledButton(eye, word, false).Label(word + " passwords").
				OnClick(a.act(func() { a.showSecret = !a.showSecret }))
		})
	})
}

// --- region ---

func (a *app) regionPage() {
	frostui.Card().Children(func() {
		cardHeader(iconMonitor, "Computer name", "")
		hostname := bind(a, func() string { return a.c.hostname }, func(v string) {
			a.c.hostname = v
			a.c.hostnameAuto = false
		})
		a.field("system.hostname", ui.Field("Hostname", func() {
			ui.TextInput(hostname).Placeholder("snow")
		}).Description("How this computer appears on the network: letters, digits and hyphens."))
	})

	frostui.Card().Children(func() {
		cardHeader(iconGlobe, "Language and region", "Leave language or time zone empty to keep the image's default.")
		a.field("system.locale", ui.Field("Language and formats", func() {
			ui.Autocomplete(a.text(&a.c.locale), a.lists.locales).Placeholder("Image default")
		}).Description("A glibc locale such as en_US.UTF-8."))
		a.field("system.timezone", ui.Field("Time zone", func() {
			timeZoneInput(a.text(&a.c.timezone), a.lists.timezones).Placeholder("Image default")
		}).Description(a.live(a.zoneDescription)))
	})

	frostui.Card().Children(func() {
		ui.Collapsible("Remote access for root (SSH)", a.flag(&a.advancedSSH), func() {
			a.field(fieldRootSSHKey, ui.Field("Authorized SSH keys", func() {
				ui.TextArea(a.text(&a.c.rootSSHKey)).Lines(3, 6).Placeholder("ssh-ed25519 AAAA… you@laptop").Style(s.Font("monospace"))
			}).Description("Paste one or more OpenSSH public keys, one per line, to allow root to sign in over SSH."))
		})
	})
}

func (a *app) zoneDescription() string {
	const hint = "Type a city name and select a time zone, or enter an IANA zone such as America/Chicago."
	tz := strings.TrimSpace(a.c.timezone)
	if tz != "" {
		if loc, err := loadZone(a.machine.env.ZoneinfoDir, tz); err == nil {
			return hint + " It is " + time.Now().In(loc).Format("15:04 on Monday") + " there."
		}
	}
	return hint
}

func loadZone(dir, name string) (*time.Location, error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	return time.LoadLocationFromTZData(name, data)
}

func (a *app) keyboardDescription() string {
	name := a.lists.keyboardNames[strings.TrimSpace(a.c.keyboard)]
	if name == "" {
		name = "Type a language, such as German, or a code, such as de"
	}
	if a.kb.external {
		return name + ". Choose the sign-in layout and make it active on this desktop before typing the account password. The installer cannot switch this desktop for you."
	}
	return name + ". Continue to save it for your account password and sign-in. The disk passphrase field names its own layout. MokManager uses English (US)."
}

// --- account ---

func (a *app) accountPage() {
	createUser := a.shows(func() bool { return a.c.createUser })
	frostui.Card().Children(func() {
		cardHeaderWith(iconUser, frostui.Accent, "User account", "Recommended. You can add more accounts after installing.", func() {
			switchLabeled(a.flag(&a.c.createUser), "Create a user account")
		})
		ui.Show(createUser, func() {
			grid(2).Style(s.GapX(14), s.GapY(12)).Children(func() {
				fullname := bind(a, func() string { return a.c.fullname }, func(v string) {
					a.c.fullname = v
					if !a.c.usernameEdited {
						a.c.username = suggestUsername(v)
					}
				})
				a.field("system.user.fullname", ui.Field("Full name", func() {
					ui.TextInput(fullname).Placeholder("Ada Lovelace").AutoFocus()
				}).Description("Optional; shown on the sign-in screen."))
				username := bind(a, func() string { return a.c.username }, func(v string) {
					a.c.username = v
					a.c.usernameEdited = true
				})
				a.field("system.user.name", ui.Field("Username", func() {
					ui.TextInput(username)
				}).Description("Suggested until edited. Use lowercase letters, digits, - and _."))
			})
			frostui.RowDivider().Style(s.Margin(2, 0))
			a.secretPair("Password", &a.c.password, &a.c.passwordConfirm, fieldPassword, fieldPasswordConfirm,
				a.accountKeyboardHelp())
		}, func() {
			callout(frostui.Warning, "No user account", "Only root can sign in, and only over SSH with a key added on the Region step.")
		})
	})

	ui.Show(createUser, func() {
		frostui.Card().Children(func() {
			frostui.Muted("You can keep the groups preselected for " + displayName(a.c.entry.Name) + ".")
			ui.Collapsible("Advanced permissions", a.flag(&a.permissionsOpen), func() {
				frostui.Muted("Groups the image lacks are skipped at install.")
				grid(2).Style(s.GapX(16), s.GapY(10)).Children(func() {
					for i := range a.c.groups {
						g := &a.c.groups[i]
						on := bind(a, func() bool { return g.On }, func(v bool) { g.On = v })
						ui.Row().Key(g.Name).Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Checkbox(on, g.Name)
							if g.Description != "" {
								frostui.Muted("— "+g.Description).Style(s.SingleLine(true), s.Shrink(1))
							}
						})
					}
				})
				a.field(fieldUserGroups, ui.Field("Additional groups", func() {
					ui.TextInput(a.text(&a.c.extraGroups)).Placeholder("wheel, games")
				}).Description("Comma- or space-separated."))
			})
		})

		frostui.Card().Children(func() {
			open := a.flag(&a.userSSH)
			keys := a.text(&a.c.userSSHKey)
			// The title names the user, so it is made again when the
			// username changes; the keys' text is kept in its signal.
			ui.DynamicOn(a.live(func() string { return a.c.username }), func(who string) {
				if who == "" {
					who = "this user"
				}
				ui.Collapsible("Remote access for "+who+" (SSH)", open, func() {
					a.field(fieldUserSSHKey, ui.Field("Authorized SSH keys", func() {
						ui.TextArea(keys).Lines(3, 6).Placeholder("ssh-ed25519 AAAA… you@laptop").Style(s.Font("monospace"))
					}).Description("Paste one or more OpenSSH public keys, one per line."))
				})
			})
		})
	})
}

// --- apps ---

func (a *app) appsPage() {
	name := displayName(a.c.entry.Name)
	frostui.Card().Children(func() {
		cardHeader(iconPackage, name+"'s core apps", "The everyday apps this image is designed around, as Flatpaks.")
		a.follow(func() {
			if a.preview.ref != a.c.entry.Ref {
				frostui.Loading("Reading " + name + "'s app list…")
				return
			}
			toggle := func(title string) {
				ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
					frostui.Strong(title).Style(s.Grow(1))
					switchLabeled(a.flag(&a.c.coreFlatpaks), title)
				})
			}
			switch a.preview.state {
			case corePreviewAvailable:
				toggle(fmt.Sprintf("Install %d core apps", len(a.preview.apps)))
				opacity := float32(0.5)
				if a.c.coreFlatpaks {
					opacity = 1
				}
				ui.Row().Style(s.Gap(6), s.Wrap(true), s.Opacity(opacity)).Children(func() {
					for _, app := range a.preview.apps {
						tag(app.Name, frostui.Neutral, false)
					}
				})
			case corePreviewNone:
				callout(frostui.Accent, "No core app set", name+" publishes no core apps.")
			case corePreviewInvalid:
				callout(frostui.Warning, "Core app set unavailable", "This image's app list is malformed, so it cannot be installed. "+a.preview.detail)
			default:
				toggle("Install the core apps")
				detail := "The list could not be read right now; if this stays on, it is read again during the install."
				if a.preview.detail != "" {
					detail += " (" + a.preview.detail + ")"
				}
				frostui.Muted(detail)
			}
		})
	})

	frostui.Card().Children(func() {
		cardHeader(iconDownload, "More apps", "Any Flatpak from Flathub, by application ID.")
		a.field("system.flatpaks", ui.Field("Application IDs", func() {
			ui.TextArea(a.text(&a.c.flatpaksRaw)).Lines(3, 8).Placeholder("org.mozilla.firefox\nio.github.celluloid_player.Celluloid").Style(s.Font("monospace"))
		}).Description("Separate IDs with spaces, commas or new lines."))
		a.follow(func() {
			if ids := splitList(a.c.flatpaksRaw); len(ids) > 0 {
				ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
					for _, id := range ids {
						tag(id, frostui.Accent, true)
					}
				})
			}
		})
	})
}

// --- review ---

func (a *app) reviewPage() {
	a.follow(a.reviewSummary)
	if a.reviewed != nil {
		frostui.Card().Children(func() {
			ui.Collapsible("Show the recipe", a.flag(&a.recipeOpen), func() {
				frostui.Muted("This exact TOML is saved and installed. Secrets are referenced as private files under " + a.session + ", never written inline.")
				codeBlock(strings.TrimRight(string(a.reviewed), "\n"))
			})
		})
	}
}

// scanRunning says why the review does not install yet.
const scanRunning = "Install waits for the disk scan to finish."

// reviewSummary is the review's warnings and a card for each page's
// answers.
func (a *app) reviewSummary() {
	if a.installErr != "" {
		callout(frostui.Danger, "Could not start the install", a.installErr)
	}
	if errs := a.errs.onPage(pageReview); len(errs) > 0 {
		var msgs []string
		for field, e := range errs {
			msgs = append(msgs, field+": "+e.msg)
		}
		callout(frostui.Danger, "The recipe has problems (a wizard bug — please report it)", strings.Join(msgs, "\n"))
	}
	switch {
	case a.disksLoading:
		callout(frostui.Warning, "", scanRunning)
	case a.diskNotice != "":
		callout(frostui.Warning, "Your disk choice was cleared", a.diskNotice)
	case a.confirmInvalidated:
		callout(frostui.Warning, "", "The disks were rescanned. Check the disk, then confirm again.")
	}
	if d, ok := a.chosenDisk(); ok {
		callout(frostui.Danger, "Installing erases "+d.title(),
			fmt.Sprintf("All data on %s (%s) will be destroyed. You will confirm by typing the disk's path.", d.Path, humanBytes(d.Size)))
	}

	grid(2).Style(s.Gap(frostui.SpaceM)).Children(func() {
		a.summary(pageWelcome, []frostui.KeyValue{{Key: "Layout", Value: orDefault(a.c.keyboard)}})
		e := a.c.entry
		source := e.Ref
		if needsPassphrase(a.c.encryption) && a.c.unlockKeyboard.Ref != "" {
			source = a.c.unlockKeyboard.Ref
		}
		a.summary(pageImage, []frostui.KeyValue{
			{Key: "Image", Value: displayName(e.Name)},
			{Key: "Source", Value: source, Mono: true},
			{Key: "Updates from", Value: a.updateRef(), Mono: a.updateRef() != sameAsSource},
			{Key: "Bootloader", Value: a.bootloaderName()},
		})
		storage := []frostui.KeyValue{{Key: "Disk", Value: a.c.disk, Mono: true}}
		if d, ok := a.chosenDisk(); ok {
			storage = []frostui.KeyValue{{Key: "Disk", Value: d.title()}, {Key: "Device", Value: d.Path + " · " + humanBytes(d.Size)}}
			if ids := diskIdentity(d); ids != "" {
				storage = append(storage, frostui.KeyValue{Key: "Identity", Value: ids, Mono: true})
			}
		}
		fs := a.c.filesystem
		if fs == "btrfs" && a.c.btrfsSubvolumes {
			fs += " with subvolumes"
		}
		a.summary(pageStorage, append(storage, frostui.KeyValue{Key: "Filesystem", Value: fs}))
		a.summary(pageSecurity, []frostui.KeyValue{{Key: "Encryption", Value: encryptionName(a.c.encryption)}})
		var sec []frostui.KeyValue
		if a.machine.env.SecureBoot {
			sec = append(sec, frostui.KeyValue{Key: "Secure Boot key", Value: map[string]string{"enroll": "Enroll at next boot", "skip": "Not enrolled"}[a.c.mok]})
		} else {
			sec = append(sec, frostui.KeyValue{Key: "Secure Boot", Value: "Off"})
		}
		a.summary(pageMOK, sec)
		a.summary(pageRegion, []frostui.KeyValue{
			{Key: "Hostname", Value: a.c.hostname},
			{Key: "Language", Value: orDefault(a.c.locale)},
			{Key: "Time zone", Value: orDefault(a.c.timezone)},
			{Key: "Root SSH", Value: keyCount(a.c.rootSSHKey)},
		})
		acct := []frostui.KeyValue{{Key: "User", Value: "None"}}
		if a.c.createUser {
			who := a.c.username
			if a.c.fullname != "" {
				who = a.c.fullname + " (" + a.c.username + ")"
			}
			acct = []frostui.KeyValue{{Key: "User", Value: who}, {Key: "Groups", Value: strings.Join(a.c.selectedGroups(), ", ")}, {Key: "SSH", Value: keyCount(a.c.userSSHKey)}}
		}
		a.summary(pageAccount, acct)
		core := "Off"
		switch {
		case a.preview.state == corePreviewNone || a.preview.state == corePreviewInvalid:
			core = "None offered"
		case a.c.coreFlatpaks && a.preview.state == corePreviewAvailable:
			core = fmt.Sprintf("%d apps", len(a.preview.apps))
		case a.c.coreFlatpaks:
			core = "On (read at install)"
		}
		extra := "None"
		if ids := splitList(a.c.flatpaksRaw); len(ids) > 0 {
			extra = strings.Join(ids, ", ")
		}
		a.summary(pageApps, []frostui.KeyValue{{Key: "Core apps", Value: core}, {Key: "More apps", Value: extra}})
	})
}

// summary is one review card: a page's answers with a way back to it.
func (a *app) summary(pg page, rows []frostui.KeyValue) {
	frostui.Card().Key(pg).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			title, icon := pageMeta[pg].nav, pageMeta[pg].icon
			if pg == pageWelcome {
				title, icon = "Keyboard layout", iconKeyboard
			}
			frostui.IconTile(icon, frostui.Accent, 28).Style(s.NoShrink(true))
			frostui.Heading(title).Style(s.Grow(1))
			if pg != pageWelcome || a.kb.canChoose() || a.kb.demo {
				frostui.LabeledButton(iconPencil, "Edit", false).Label("Edit " + title).
					Tooltip(fmt.Sprintf("Edit (Alt+%d)", int(pg)+1)).OnClick(a.act(func() {
					a.jump(pg)
					if pg == pageWelcome && a.page == pageWelcome {
						a.focusWanted = "system.keyboard"
					}
				}))
			}
		})
		frostui.KeyValues(rows, frostui.KeyValuesStyle{KeyWidth: 104})
	})
}

// sameAsSource is what the review says when updates come from the image's
// own reference.
const sameAsSource = "Same as source"

func (a *app) updateRef() string {
	if a.c.advanced && strings.TrimSpace(a.c.targetRef) != "" {
		return strings.TrimSpace(a.c.targetRef)
	}
	if needsPassphrase(a.c.encryption) && a.c.unlockKeyboard.Ref != "" {
		return a.c.entry.Ref
	}
	return sameAsSource
}

func (a *app) bootloaderName() string {
	if a.c.advanced && a.c.bootloader == "grub2" {
		return "GRUB 2"
	}
	return "systemd-boot"
}

func encryptionName(e string) string {
	switch e {
	case "none":
		return "None"
	case "luks-passphrase":
		return "Passphrase (LUKS2)"
	case "tpm2-luks":
		return "TPM automatic unlock"
	case "tpm2-luks-passphrase":
		return "TPM with passphrase fallback"
	}
	return e
}

func orDefault(v string) string {
	if strings.TrimSpace(v) == "" {
		return "Image default"
	}
	return strings.TrimSpace(v)
}

func keyCount(keys string) string {
	n := 0
	for _, line := range strings.Split(keys, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	switch n {
	case 0:
		return "No keys"
	case 1:
		return "1 key"
	}
	return fmt.Sprintf("%d keys", n)
}
