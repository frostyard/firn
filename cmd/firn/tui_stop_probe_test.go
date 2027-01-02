package firn

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/firstboot"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/tui"
)

// TestTUIStopProbe is the child process of the stop regression test. The
// installer follows its actual command and Tea lifecycles, but no step can
// run a real disk command.
func TestTUIStopProbe(t *testing.T) {
	phase := os.Getenv("FIRN_TEST_STOP_PHASE")
	if phase == "" {
		return
	}
	root := t.TempDir()
	rt := tuiRuntime{createSession: func() (string, error) { return newTUISession(root) }}
	if phase != "wizard" && phase != "setup-error" {
		reviewed, _ := commandTUIRecipe(t)
		rt.runWizard = func(context.Context, tui.WizardOpts) (*tui.WizardResult, error) {
			return &tui.WizardResult{Reviewed: reviewed, Disk: disk.Selection{Path: "/dev/vda"}}, nil
		}
		rt.runInstall = func(ctx context.Context, env *pipeline.Env, _ *recipe.Loaded, stops <-chan os.Signal) (tui.InstallResult, error) {
			env.InstallLockPath = filepath.Join(root, "install.lock")
			p := &pipeline.Pipeline{Steps: []pipeline.Step{{
				Name: "luks-format", Weight: 1, Destructive: true,
				Run: func(ctx context.Context, env *pipeline.Env) error {
					if err := env.Emit(progress.RecoveryKey{Key: "cbdefghijklnrtuvvutrnlkjihgfedbc"}); err != nil {
						return err
					}
					return ctx.Err()
				},
			}}}
			switch phase {
			case "preflight", "writing":
				p.Steps = []pipeline.Step{{
					Name: "stop-probe-" + phase, Weight: 1, Preflight: phase == "preflight",
					Run: func(ctx context.Context, _ *pipeline.Env) error {
						<-ctx.Done()
						if phase == "preflight" {
							return nil // even a check that passed must not start the writer
						}
						time.Sleep(150 * time.Millisecond) // represent a safely stopping write
						return ctx.Err()
					},
				}, {
					Name: "unexpected-step", Weight: 1, Destructive: true,
					Run: func(context.Context, *pipeline.Env) error {
						t.Error("work started after stop")
						return nil
					},
				}}
			}
			return runTUIInstallWithView(ctx, env, p, installView(p, stops, firstboot.Options{}))
		}
	}
	o := tuiOptions{secureBoot: "off", tpm: "off", uefi: "on"}
	if phase == "setup-error" {
		o.uefi = "off"
	}
	err := runTUIWithRuntime(t.Context(), o, rt)
	fmt.Printf("FIRN-EXIT: %v\n", err)
	// The production main exits 1 when the command returns an error.
	// Match that status in the probe and let the test runner clean TempDir.
	if err != nil {
		t.Fail()
	}
}
