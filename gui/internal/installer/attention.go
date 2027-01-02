package installer

import (
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"
)

// When a page refuses to continue, the user must learn why without seeing the
// screen: refuse, shared by every page, moves the focus to the first field
// that needs attention and has a screen reader say its name and its problem.

// formFields names the fields that can keep a page from continuing, each
// page's in the order the page shows them. The names are the ones on the page.
var formFields = []struct{ id, name string }{
	{fieldUEFI, "This computer cannot run snosi"},
	{"system.keyboard", "Keyboard layout"},
	{fieldNetwork, "Network"},

	{"image.ref", "System image"},
	{"image.cosign_pub_key", "System image"},
	{"image.target_ref", "Update reference"},
	{"target.bootloader", "Bootloader"},

	{fieldDisk, "Target disk"},
	{"target.disk", "Target disk"},
	{"target.filesystem", "Filesystem"},
	{"target.btrfs_subvolumes", "Create subvolumes"},

	{"security.encryption", "Disk encryption"},
	{fieldPassphrase, "Encryption passphrase"},
	{fieldPassphraseConfirm, "Confirm encryption passphrase"},
	{"security.mok", "MOK enrollment"},
	{fieldMokPassword, "One-time MOK password"},
	{fieldMokConfirm, "Confirm one-time mok password"},

	{"system.hostname", "Hostname"},
	{"system.locale", "Language and formats"},
	{"system.timezone", "Time zone"},
	{fieldRootSSHKey, "Authorized SSH keys"},

	{"system.user.fullname", "Full name"},
	{"system.user.name", "Username"},
	{fieldPassword, "Password"},
	{fieldPasswordConfirm, "Confirm password"},
	{fieldUserGroups, "Additional groups"},
	{fieldUserSSHKey, "Authorized SSH keys"},

	{"system.flatpaks", "Application IDs"},
	{"system.core_flatpaks", "Core apps"},
	// Last, though it shows first: it has no control, and loads by itself.
	{fieldCorePreview, "Core apps"},
}

// These fields sit in sections that can be closed over an invalid entry.
const (
	fieldRootSSHKey = "system.root_ssh_authorized_key"
	fieldUserGroups = "system.user.groups"
	fieldUserSSHKey = "system.user.ssh_authorized_key"
)

// fieldConfirm is the typed disk path of the confirmation. It is on no page.
const fieldConfirm = "gui.confirm"

// secretFields hold what a refusal must hide (hideSecrets).
var secretFields = []string{
	fieldPassphrase, fieldPassphraseConfirm, fieldMokPassword, fieldMokConfirm, fieldPassword, fieldPasswordConfirm,
}

// refusal is what a screen reader says about a refused attempt to continue.
// count tells a repeated attempt from the one before, so it is said again.
type refusal struct {
	count int
	text  string
}

// first returns the first field of p that needs attention, and what to say
// about it. p must have one.
func (errs fieldErrors) first(p page) (id, text string) {
	left := errs.onPage(p)
	for _, f := range formFields {
		if e, ok := left[f.id]; ok {
			return f.id, f.name + ": " + e.msg
		}
	}
	id = slices.Min(slices.Collect(maps.Keys(left)))
	return id, id + ": " + left[id].msg
}

// refuse handles an attempt to continue that p's errors stop. Its messages
// name fields and rules; they never hold what was typed into a secret.
func (a *app) refuse(p page) {
	a.attempted[p] = true
	id, text := a.errs.first(p)
	a.refuseField(id, text)
}

// refuseThrough is the check behind every Continue and Install: when p or a
// page before it has a problem, it goes to the first such page, refuses there
// and reports true. An earlier page can get a problem after the user left it:
// a disk scan can still run, fail or lose the disk.
func (a *app) refuseThrough(p page) bool {
	for q := pageWelcome; q <= p; q++ {
		if a.pageValid(q) {
			continue
		}
		a.confirmOpen = false
		if q != a.page {
			a.goTo(q)
		}
		a.refuse(q)
		return true
	}
	return false
}

// refuseField says text and moves the focus to the field id.
func (a *app) refuseField(id, text string) {
	a.sayRefused(text)
	switch id {
	case fieldRootSSHKey:
		a.advancedSSH = true
	case fieldUserGroups:
		// Scroll to the error in the expanded layout, not mid-animation.
		ui.Current().DisableAnimations()
		if !a.permissionsOpen {
			delete(a.controls, id) // the old input may still be folding away
			a.permissionsOpen = true
		}
	case fieldUserSSHKey:
		a.userSSH = true
	}
	a.focusWanted = ""
	if el := a.controls[id]; el.Valid() {
		a.refusing = true
		el.Focus()
		a.refusing = false
		if id == fieldUserGroups {
			a.groupsField.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
		return
	}
	a.focusWanted = id // its page or section is about to be made
}

func (a *app) sayRefused(text string) {
	a.hideSecrets()
	a.refused = refusal{a.refused.count + 1, text}
}

// hideSecrets turns Show passwords off, so that the focus never lands on or
// beside a password a screen reader can read. Its inputs are made again
// (secretPair), so the focus waits for the new ones.
func (a *app) hideSecrets() {
	if !a.showSecret {
		return
	}
	a.showSecret = false
	for _, id := range secretFields {
		delete(a.controls, id)
	}
}

// control makes el the control that refuse focuses for the fields ids.
func (a *app) control(el ui.Element, ids ...string) {
	for _, id := range ids {
		a.controls[id] = el
		if id == a.focusWanted {
			a.focusWanted = ""
			el.AutoFocus()
		}
	}
}

// field shows id's error under f and has refuse focus its control.
func (a *app) field(id string, f *ui.FieldElement) {
	f.Error(a.errOf(id))
	if id == fieldUserGroups {
		a.groupsField = f.Element
		if a.focusWanted == id {
			f.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	a.control(f.Control(), id)
}
