package installer

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/catalog"
)

type networkState int

const (
	networkUnchecked networkState = iota
	networkChecking
	networkNoProblem
	networkOffline
	networkRegistryUnavailable
)

// stockRegistryRef returns a ref for the shared registry of the signed
// Frostyard catalog. Do not impose an internet check on a custom catalog,
// which may have local images or more than one registry.
func stockRegistryRef(entries []catalog.Entry) string {
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Ref, "ghcr.io/frostyard/") || entry.CosignPubKey != catalog.BuiltinCosignPubKey {
			return ""
		}
	}
	if len(entries) == 0 {
		return ""
	}
	return entries[0].Ref
}

const networkCheckTimeout = 5 * time.Second

const networkRequired = "An internet connection is needed to download the system."

func (a *app) checkNetwork() {
	if a.networkRef == "" || a.network == networkChecking {
		return
	}
	first := a.network == networkUnchecked
	a.network = networkChecking
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, networkCheckTimeout)
		defer cancel()
		state := networkNoProblem
		switch err := a.networkProbe(ctx, a.networkRef); {
		case errors.Is(err, bootcimg.ErrNoNetwork):
			state = networkOffline
		case err != nil:
			state = networkRegistryUnavailable
		}
		a.post(func() {
			a.network = state
			if first {
				a.rescan()
			}
		})
	}()
}

func (a *app) networkMessage() string {
	switch a.network {
	case networkUnchecked, networkChecking:
		return "Checking the connection…"
	case networkOffline:
		return "No network connection detected."
	case networkRegistryUnavailable:
		return "Could not reach the download server."
	default:
		return "No connection problem detected."
	}
}

func (a *app) networkBlocker() string {
	if a.networkRef == "" {
		return ""
	}
	switch a.network {
	case networkUnchecked, networkChecking:
		return a.networkMessage()
	case networkOffline:
		return networkRequired + " Connect, then choose Check again."
	default:
		// The direct check does not know about Skopeo registry mirrors.
		return ""
	}
}
