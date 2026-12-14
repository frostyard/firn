//go:build !mygo1pending

package installer

import "github.com/frostyard/frostui"

// The window and its steps have moved to MyGo 1.0; the install page has
// not yet. Until it does, the install page shows a notice, and its footer
// and both dialogs are absent, so this build cannot start an install from
// the window. The port of the install page deletes these stand-ins.

func (a *app) installPage() {
	callout(frostui.Warning, "Not ported yet",
		"This step is being moved to MyGo 1.0. Use the console installer.")
}

func (a *app) installHeadline() (string, string) { return "Install", "" }
func (a *app) installFooter()                    {}
func (a *app) confirmDialog()                    {}
func (a *app) recoveryKeyDialog()                {}
