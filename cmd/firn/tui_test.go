package firn

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"testing/synctest"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/platform"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
	"github.com/frostyard/firn/internal/tui"
)

func commandTUIRecipe(t *testing.T) ([]byte, *recipe.Loaded) {
	t.Helper()
	l, err := recipe.Parse([]byte(`
version = 2
[image]
family = "bootc"
ref = "ghcr.io/frostyard/floe:latest"
[target]
disk = "/dev/vda"
filesystem = "btrfs"
[security]
encryption = "none"
[system]
hostname = "frost01"
`))
	if err != nil {
		t.Fatal(err)
	}
	reviewed, err := recipe.Marshal(&l.Recipe)
	if err != nil {
		t.Fatal(err)
	}
	return reviewed, l
}

func TestTUIDeprecationEventsFollowStartBeforeStep(t *testing.T) {
	beforeV1End(t)
	loaded, err := recipe.Parse([]byte(`version = 1
[image]
family = "bootc"
ref = "ghcr.io/frostyard/floe:latest"
`))
	if err != nil {
		t.Fatal(err)
	}
	var events []progress.Event
	e := deprecationEmitter{Emitter: progress.EmitterFunc(func(event progress.Event) error {
		events = append(events, event)
		return nil
	}), issues: recipe.Deprecations(loaded, recipe.Env{Now: clock})}
	for _, event := range []progress.Event{progress.Start{}, progress.StepStart{}} {
		if err := e.Emit(event); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 3 || events[0].Kind() != "start" || events[2].Kind() != "step_start" {
		t.Fatalf("TUI event order: %+v", events)
	}
	w, ok := events[1].(progress.Warning)
	if !ok || w.Code != progress.CodeRecipeV1Deprecated || w.Message != recipe.Deprecations(loaded, recipe.Env{Now: clock})[0].Message {
		t.Fatalf("TUI deprecation event: %+v", events[1])
	}
}

func TestRunTUIInstallWiresRecoveryKeyWait(t *testing.T) {
	const key = "cbdefghijklnrtuvvutrnlkjihgfedbc"
	_, loaded := commandTUIRecipe(t)
	for _, action := range []string{"acknowledge", "cancel", "exit view"} {
		t.Run(action, func(t *testing.T) {
			lock := filepath.Join(t.TempDir(), "install.lock")
			synctest.Test(t, func(t *testing.T) {
				env := &pipeline.Env{InstallLockPath: lock}
				advanced := false
				p := &pipeline.Pipeline{Steps: []pipeline.Step{{
					Name: "luks-format", Weight: 1,
					Run: func(ctx context.Context, env *pipeline.Env) error {
						if err := env.Emit(progress.RecoveryKey{Key: key}); err != nil {
							return err
						}
						if err := ctx.Err(); err != nil {
							return err
						}
						advanced = true
						return nil
					},
				}}}
				sawKey := false
				view := func(viewCtx context.Context, events <-chan progress.Event, cancel context.CancelFunc, acknowledge func()) (tui.InstallResult, error) {
					for e := range events {
						switch ev := e.(type) {
						case progress.RecoveryKey:
							sawKey = true
							synctest.Wait()
							if advanced || ev.Key != key {
								t.Fatal("producer must deliver the literal key and wait before proceeding")
							}
							switch action {
							case "acknowledge":
								acknowledge()
							case "cancel":
								cancel()
								if err := viewCtx.Err(); err != nil {
									t.Fatalf("canceling the pipeline must leave the view running: %v", err)
								}
							case "exit view":
								return tui.InstallResult{}, nil
							}
						case progress.Done:
							return tui.InstallResult{Done: true}, nil
						case progress.Error:
							return tui.InstallResult{Failed: true, ErrorMessage: ev.Message}, nil
						}
					}
					t.Fatal("view did not receive a terminal event")
					return tui.InstallResult{}, nil
				}

				res, err := runTUIInstallWithView(t.Context(), env, loaded, p, view)
				if !sawKey || advanced != (action == "acknowledge") {
					t.Fatalf("key shown = %t, pipeline advanced = %t after %s", sawKey, advanced, action)
				}
				switch action {
				case "acknowledge":
					if err != nil || !res.Done {
						t.Fatalf("acknowledged install result = %+v, error = %v", res, err)
					}
				case "cancel":
					if err != nil || !res.Failed || res.ErrorMessage != "step luks-format: context canceled" {
						t.Fatalf("canceled install result = %+v, error = %v", res, err)
					}
				case "exit view":
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("leaving the view must cancel and join the pipeline; got %v", err)
					}
				}
			})
		})
	}
}

func TestRunTUIRejectsNonUEFIBeforeWizardOrPipeline(t *testing.T) {
	displayed := errors.New("displayed")
	var shown error
	wizardCalls := 0
	rt := tuiRuntime{
		holdError: func(_ context.Context, title string, err error) error {
			if title != "unsupported machine" {
				t.Fatalf("error title = %q, want unsupported machine", title)
			}
			shown = err
			return displayed
		},
		runWizard: func(context.Context, tui.WizardOpts) (*tui.WizardResult, error) {
			wizardCalls++
			return nil, nil
		},
	}

	err := runTUIWithRuntime(context.Background(), tuiOptions{
		secureBoot: "off",
		tpm:        "off",
		uefi:       "off",
	}, rt)
	if !errors.Is(err, displayed) {
		t.Fatalf("runTUIWithRuntime error = %v, want displayed sentinel", err)
	}
	if !errors.Is(shown, platform.ErrUEFIRequired) {
		t.Fatalf("displayed error = %v, want shared UEFI diagnostic", shown)
	}
	if wizardCalls != 0 {
		t.Fatalf("wizard called %d times on unsupported machine; confirmation and pipeline became reachable", wizardCalls)
	}
}

func TestRunTUISetupReachesWizardAndQuitStopsBridge(t *testing.T) {
	var got tui.WizardOpts
	root := t.TempDir()
	rt := tuiRuntime{
		holdError: func(_ context.Context, _ string, err error) error {
			t.Fatalf("unexpected held error: %v", err)
			return err
		},
		runWizard: func(_ context.Context, opts tui.WizardOpts) (*tui.WizardResult, error) {
			got = opts
			return nil, nil // interactive quit
		},
		createSession: func() (string, error) { return newTUISession(root) },
		writeRecipe: func(string, []byte, recipe.Env) (string, *recipe.Loaded, error) {
			t.Fatal("quit wizard persisted a recipe")
			return "", nil, nil
		},
		runInstall: func(context.Context, *pipeline.Env, *recipe.Loaded, <-chan os.Signal) (tui.InstallResult, error) {
			t.Fatal("quit wizard launched the engine")
			return tui.InstallResult{}, nil
		},
		stderr: new(bytes.Buffer),
	}
	err := runTUIWithRuntime(context.Background(), tuiOptions{
		secureBoot: "on", tpm: "on", uefi: "on",
	}, rt)
	if !errors.Is(err, errTUIStopped) {
		t.Fatalf("wizard quit must exit nonzero for the live kiosk to restart, got %v", err)
	}
	if !got.UEFI || !got.Machine.SecureBoot || !got.Machine.TPM || got.Runner == nil {
		t.Fatalf("wizard setup = %+v", got)
	}
	if got.Machine.ZoneinfoDir != "/usr/share/zoneinfo" || len(got.Catalog) == 0 {
		t.Fatalf("wizard missing environment/catalog setup: %+v", got)
	}
	if got.SessionDir == "" || filepath.Dir(got.SessionDir) != root {
		t.Fatalf("wizard session dir = %q, want unique child of %q", got.SessionDir, root)
	}
	if _, err := os.Stat(got.SessionDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("quit wizard retained abandoned session %q: %v", got.SessionDir, err)
	}
}

func TestTUIStopWhilePersistingRecipeDoesNotLaunchInstall(t *testing.T) {
	reviewed, _ := commandTUIRecipe(t)
	session := t.TempDir()
	stops := make(chan os.Signal, 1)
	removed := false
	removeErr := errors.New("session cleanup failed")
	err := runTUIAttempt(t.Context(), tuiOptions{secureBoot: "off", tpm: "off", uefi: "on"}, tuiRuntime{
		createSession: func() (string, error) { return session, nil },
		runWizard: func(context.Context, tui.WizardOpts) (*tui.WizardResult, error) {
			return &tui.WizardResult{Reviewed: reviewed, Disk: disk.Selection{Path: "/dev/vda"}}, nil
		},
		writeRecipe: func(dir string, data []byte, env recipe.Env) (string, *recipe.Loaded, error) {
			// The wizard has confirmed the disk, but the progress view does
			// not own the signal channel yet. The stop can reach either the
			// setup watcher or the final check at the handoff.
			stops <- syscall.SIGTERM
			return writeRecipeTo(dir, data, env)
		},
		runInstall: func(context.Context, *pipeline.Env, *recipe.Loaded, <-chan os.Signal) (tui.InstallResult, error) {
			t.Fatal("a stop during the handoff reached disk work")
			return tui.InstallResult{}, nil
		},
		removeSession: func(dir string) error {
			if dir != session {
				t.Fatalf("removing session %q, want %q", dir, session)
			}
			removed = true
			return removeErr
		},
	}, stops)
	if !removed || !errors.Is(err, context.Canceled) || !errors.Is(err, removeErr) {
		t.Fatalf("removed=%t; want cancellation and cleanup failure, got %v", removed, err)
	}
}

func TestTUIEarlyStopDropsSessionWithoutReproductionInstructions(t *testing.T) {
	reviewed, _ := commandTUIRecipe(t)
	root := t.TempDir()
	var stderr bytes.Buffer
	var saved string
	err := runTUIWithRuntime(t.Context(), tuiOptions{secureBoot: "off", tpm: "off", uefi: "on"}, tuiRuntime{
		stderr:        &stderr,
		createSession: func() (string, error) { return newTUISession(root) },
		runWizard: func(context.Context, tui.WizardOpts) (*tui.WizardResult, error) {
			return &tui.WizardResult{Reviewed: reviewed, Disk: disk.Selection{Path: "/dev/vda"}}, nil
		},
		writeRecipe: func(dir string, data []byte, env recipe.Env) (string, *recipe.Loaded, error) {
			path, loaded, err := writeRecipeTo(dir, data, env)
			saved = path
			return path, loaded, err
		},
		runInstall: func(context.Context, *pipeline.Env, *recipe.Loaded, <-chan os.Signal) (tui.InstallResult, error) {
			return tui.InstallResult{StoppedEarly: true}, nil
		},
	})
	if !errors.Is(err, errTUIStopped) || saved == "" {
		t.Fatalf("after persisting %q: got %v, want early stop", saved, err)
	}
	if _, err := os.Stat(filepath.Dir(saved)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("early stop retained the session: %v", err)
	}
	if strings.Contains(stderr.String(), saved) || strings.Contains(stderr.String(), "reproduce headless") {
		t.Fatalf("advertised the removed recipe: %s", &stderr)
	}
}

func TestRunTUISetupErrorsUseRuntimeErrorView(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts tuiOptions
		want string
	}{
		{name: "secure boot", opts: tuiOptions{secureBoot: "maybe", tpm: "off", uefi: "on"}, want: "--secure-boot"},
		{name: "TPM", opts: tuiOptions{secureBoot: "off", tpm: "maybe", uefi: "on"}, want: "--tpm"},
		{name: "UEFI", opts: tuiOptions{secureBoot: "off", tpm: "off", uefi: "maybe"}, want: "--uefi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var title string
			displayed := errors.New("displayed")
			err := runTUIWithRuntime(context.Background(), tc.opts, tuiRuntime{
				holdError: func(_ context.Context, gotTitle string, err error) error {
					title = gotTitle
					if !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("held error = %v, want %q", err, tc.want)
					}
					return displayed
				},
			})
			if !errors.Is(err, displayed) || title != "installer setup failed" {
				t.Fatalf("runTUI error = %v, title = %q", err, title)
			}
		})
	}
}

func TestWriteRecipeToPersistsExactReviewedArtifact(t *testing.T) {
	reviewed, expected := commandTUIRecipe(t)
	if !bytes.Contains(reviewed, []byte("version = 2")) {
		t.Fatalf("reviewed wizard recipe lacks version 2: %s", reviewed)
	}
	parsed, err := recipe.Parse(reviewed)
	if err != nil {
		t.Fatalf("parse reviewed TOML: %v", err)
	}
	if issues := recipe.Validate(parsed, recipe.Env{}); len(issues) != 0 {
		t.Fatalf("validate reviewed TOML: %v", issues)
	}
	dir := filepath.Join(t.TempDir(), "recipes")
	path, loaded, err := writeRecipeTo(dir, reviewed, recipe.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "recipe.toml") || !reflect.DeepEqual(&loaded.Recipe, &expected.Recipe) {
		t.Fatalf("persisted recipe path=%q recipe=%+v", path, loaded.Recipe)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(written, reviewed) {
		t.Fatalf("written recipe differs from reviewed bytes:\nreviewed:\n%s\nwritten:\n%s", reviewed, written)
	}
	reparsed, err := recipe.Load(path)
	if err != nil {
		t.Fatalf("reparse written recipe: %v", err)
	}
	if !reflect.DeepEqual(&reparsed.Recipe, &parsed.Recipe) {
		t.Fatalf("write/reparse changed recipe: reviewed=%+v written=%+v", parsed.Recipe, reparsed.Recipe)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("recipe mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("recipe dir mode = %o, want 700", got)
	}
}

func TestNewTUISessionCreatesUniquePrivateDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "firn")
	first, err := newTUISession(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := newTUISession(root)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("sequential wizard sessions reused %q", first)
	}
	for _, dir := range []string{root, first, second} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Fatalf("session path %s mode = %o, want 700", dir, got)
		}
	}
}

func TestRunTUIPropagatesInstallResults(t *testing.T) {
	reviewed, loaded := commandTUIRecipe(t)
	selected := disk.Selection{Path: "/dev/vda", Size: 1024, Model: "Demo", Serial: "original"}
	t.Cleanup(disk.SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(disk.SwapOpenExclusive(func(string) (io.Closer, error) {
		return io.NopCloser(strings.NewReader("")), nil
	}))
	target := disk.Device{Path: selected.Path, Type: "disk", Children: []disk.Device{
		{Path: "/dev/vda1", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}},
	}}
	r := runner.NewFake(nil, func(name string) (string, error) { return name, nil })
	confirmed, err := disk.PlanRelease(t.Context(), r, []disk.Device{target}, target, "")
	if err != nil || !confirmed.NeedsConsent() {
		t.Fatalf("fixture did not produce a release plan: %v", err)
	}
	uiFailure := errors.New("install view failed")
	tests := []struct {
		name    string
		result  tui.InstallResult
		uiErr   error
		wantErr string
		isErr   error
	}{
		{name: "done", result: tui.InstallResult{Done: true}},
		{name: "pipeline failure", result: tui.InstallResult{Failed: true, FailedStep: "partition", ErrorCode: progress.CodeStepFailed, ErrorMessage: "disk busy"}, wantErr: "install failed at partition [step_failed]: disk busy"},
		{name: "install lock held", result: tui.InstallResult{Failed: true, ErrorCode: progress.CodeInstallInProgress, ErrorMessage: "another installation is already running"}, wantErr: "install failed [install_in_progress]: another installation is already running"},
		{name: "disk choice changed", result: tui.InstallResult{Failed: true, FailedStep: "partition", ErrorCode: progress.CodeDiskChoiceChanged, ErrorMessage: "Choose the disk again."}, wantErr: "Choose the disk again."},
		{name: "view failure", uiErr: uiFailure, isErr: uiFailure},
		{name: "truncated progress", wantErr: "install failed [stream_truncated]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			root := t.TempDir()
			var sessionDir string
			err := runTUIWithRuntime(context.Background(), tuiOptions{
				secureBoot: "off", tpm: "off", uefi: "on",
			}, tuiRuntime{
				holdError: func(_ context.Context, _ string, err error) error { return err },
				createSession: func() (string, error) {
					var err error
					sessionDir, err = newTUISession(root)
					return sessionDir, err
				},
				runWizard: func(_ context.Context, opts tui.WizardOpts) (*tui.WizardResult, error) {
					if opts.SessionDir != sessionDir {
						t.Fatalf("wizard session = %q, want %q", opts.SessionDir, sessionDir)
					}
					return &tui.WizardResult{Reviewed: reviewed, Disk: selected, Release: &confirmed}, nil
				},
				writeRecipe: func(dir string, got []byte, _ recipe.Env) (string, *recipe.Loaded, error) {
					if dir != sessionDir {
						t.Fatalf("recipe session = %q, want %q", dir, sessionDir)
					}
					if !bytes.Equal(got, reviewed) {
						t.Fatalf("command bridge changed reviewed bytes:\ngot:\n%s\nwant:\n%s", got, reviewed)
					}
					return filepath.Join(dir, "recipe.toml"), loaded, nil
				},
				runInstall: func(_ context.Context, env *pipeline.Env, got *recipe.Loaded, _ <-chan os.Signal) (tui.InstallResult, error) {
					if env.RegistryProbe == nil {
						t.Fatal("TUI install env has no registry probe wired")
					}
					if got != loaded || env.Recipe != &loaded.Recipe {
						t.Fatalf("engine bridge received env=%+v recipe=%p", env, got)
					}
					if env.SelectedDisk == nil || *env.SelectedDisk != selected {
						t.Fatalf("wizard disk identity lost: got %+v, want %+v", env.SelectedDisk, selected)
					}
					if env.ConfirmedRelease == nil || !confirmed.Matches(*env.ConfirmedRelease) || env.AllowRelease {
						t.Fatal("pipeline did not receive the exact plan confirmed in the wizard")
					}
					return tc.result, tc.uiErr
				},
				stderr: &stderr,
			})
			switch {
			case tc.isErr != nil && !errors.Is(err, tc.isErr):
				t.Fatalf("error = %v, want sentinel %v", err, tc.isErr)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			case tc.isErr == nil && tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			}
			if !strings.Contains(stderr.String(), filepath.Join(sessionDir, "recipe.toml")) || !strings.Contains(stderr.String(), "until this installer environment reboots") {
				t.Fatalf("bridge output lost reproduction details: %q", stderr.String())
			}
			if got, want := strings.Contains(stderr.String(), "--confirm /dev/vda"), tc.result.ErrorCode != progress.CodeDiskChoiceChanged; got != want {
				t.Fatalf("headless reproduction offered = %v, want %v: %q", got, want, stderr.String())
			}
			if _, err := os.Stat(sessionDir); err != nil {
				t.Fatalf("persisted wizard session was removed: %v", err)
			}
		})
	}
}

func TestReportTUIResultIncludesReproductionDetails(t *testing.T) {
	const (
		path = "/run/firn/session-test/recipe.toml"
		disk = "/dev/vda"
	)
	var stderr bytes.Buffer

	err := reportTUIResult(&stderr, tui.InstallResult{Done: true}, nil, path, disk)
	if err != nil {
		t.Fatalf("reportTUIResult: %v", err)
	}
	got := stderr.String()
	if !strings.Contains(got, path) || !strings.Contains(got, disk) || !strings.Contains(got, "until this installer environment reboots") {
		t.Fatalf("TUI command path lost non-secret reproduction details: %q", got)
	}
}
