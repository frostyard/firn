package firn

import (
	"errors"
	"fmt"
	"os"
)

// An early stop must still exit nonzero. The live installer's getty
// replacements use Restart=on-failure; status 0 would leave neither the
// installer nor a login prompt on their consoles.
var errTUIStopped = errors.New("installer stopped")

func printTUIStopHint() {
	// stderr goes to the journal in the installer kiosk. Only suggest the
	// command when a shell is available; the kiosk has no shell prompt.
	fmt.Fprintln(os.Stdout, "Installer stopped. From a shell, run firn to start it again.")
}
