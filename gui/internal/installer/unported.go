//go:build !mygo1pending

package installer

import "github.com/frostyard/frostui"

// The window has moved to MyGo 1.0; the steps below have not yet. Until
// they do, each one shows a notice, and the install page, its footer and
// both dialogs are absent, so this build cannot start an install from the
// window. The port of the pages deletes these stand-ins.

func (a *app) unported() {
	callout(frostui.Warning, "Not ported yet",
		"This step is being moved to MyGo 1.0. Use the console installer.")
}

func (a *app) welcomePage()  { a.unported() }
func (a *app) imagePage()    { a.unported() }
func (a *app) storagePage()  { a.unported() }
func (a *app) securityPage() { a.unported() }
func (a *app) regionPage()   { a.unported() }
func (a *app) accountPage()  { a.unported() }
func (a *app) appsPage()     { a.unported() }
func (a *app) reviewPage()   { a.unported() }
func (a *app) installPage()  { a.unported() }

func (a *app) installHeadline() (string, string) { return "Install", "" }
func (a *app) installFooter()                    {}
func (a *app) confirmDialog()                    {}
func (a *app) recoveryKeyDialog()                {}
