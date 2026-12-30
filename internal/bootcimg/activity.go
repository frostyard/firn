package bootcimg

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/frostyard/firn/internal/runner"
)

// Podman 5.4.2 (containers/image copy/printCopyInfo) reports the start
// of each layer in non-TTY mode, not its bytes or the number still to go.
// bootc 1.17.5's install to-filesystem does not take --progress-fd; its
// stdout marks the start and end of deployment, including composefs.
var copyingLayer = regexp.MustCompile(`^Copying blob (sha256:[0-9a-f]{64})$`)

func runInstall(ctx context.Context, r *runner.Runner, activity func(string), tool string, args []string) error {
	if activity == nil {
		_, err := r.Run(ctx, tool, args...)
		return err
	}
	seenLayers := make(map[string]bool)
	var deploying bool
	_, err := r.RunObserved(runner.WithCLocale(ctx), func(stderr bool, line string) {
		switch {
		case !stderr && strings.HasPrefix(line, "Installing image: "):
			deploying = true
			activity("Writing the system to the disk.")
		case !stderr && line == "Installation complete!":
			deploying = true
			activity("The system is on the disk. Finishing this step.")
		case stderr && tool == "podman" && !deploying:
			if m := copyingLayer.FindStringSubmatch(line); m != nil && !seenLayers[m[1]] {
				seenLayers[m[1]] = true
				activity(fmt.Sprintf("Getting the system image. Parts started: %d.", len(seenLayers)))
			}
		}
	}, tool, args...)
	return err
}
