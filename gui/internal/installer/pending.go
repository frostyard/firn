//go:build !mygo1pending

// Package installer is firn's graphical installer (ADR-0021).
//
// The installer is being moved to MyGo 1.0. Until that port lands, the
// window, its pages and their tests build only with the mygo1pending tag,
// and this stand-in keeps the module, firn-gui and the recipe, session and
// validation code building and tested. The port deletes this file.
package installer

import "errors"

// Options configures one run of the installer.
type Options struct {
	// Demo simulates the machine and the install: nothing is probed and no
	// disk is touched.
	Demo bool
	// SecureBoot, TPM and UEFI override detection: auto, on or off.
	SecureBoot, TPM, UEFI string
	// Appearance is "light" or "dark"; empty follows the desktop.
	Appearance string
	// Version is firn's version, for the progress protocol's start event.
	Version string
	// Kiosk is installer media mode: Close and Ctrl+Q do nothing, and the
	// end screen offers restart, power off or the console installer.
	Kiosk bool
}

// errPending is what Run returns until the port lands.
var errPending = errors.New("the graphical installer is being moved to MyGo 1.0 and cannot open a window in this build; use the console installer")

// Run refuses to start: the window is not ported yet.
func Run(Options) error { return errPending }

type page int

const (
	pageWelcome page = iota
	pageImage
	pageStorage
	pageSecurity
	pageRegion
	pageAccount
	pageApps
	pageReview
	pageInstall
	pageCount
)
