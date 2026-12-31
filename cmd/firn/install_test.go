package firn

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frostyard/clix"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
)

func commandRecipeFile(t *testing.T, version int, family string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recipe.toml")
	data := fmt.Sprintf("version = %d\n[image]\nfamily = %q\n", version, family)
	if family == "bootc" {
		data += "ref = \"ghcr.io/frostyard/floe:latest\"\n"
	} else {
		data += "product = \"floe-ab\"\n"
	}
	data += "[target]\ndisk = \"/dev/vda\"\nfilesystem = \"btrfs\"\n[security]\nencryption = \"none\"\n[system]\nhostname = \"frost01\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runFirnTest(t *testing.T, args ...string) error {
	t.Helper()
	clix.DryRun = false
	t.Cleanup(func() { clix.DryRun = false })

	root := NewRootCmd()
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.SetArgs(args)
	return (&clix.App{Version: "test"}).Run(root)
}

func TestInstallWiresRegistryProbe(t *testing.T) {
	old := assembleInstall
	t.Cleanup(func() { assembleInstall = old })
	var wired bool
	assembleInstall = func(*recipe.Loaded) *pipeline.Pipeline {
		return &pipeline.Pipeline{Steps: []pipeline.Step{{Name: "fake", Preflight: true, Run: func(_ context.Context, env *pipeline.Env) error {
			wired = env.RegistryProbe != nil
			return nil
		}}}}
	}
	if err := runFirnTest(t, "install", "--secure-boot=off", "--tpm=off", "--uefi=on", "--dry-run", commandRecipeFile(t, 2, "bootc")); err != nil {
		t.Fatal(err)
	}
	if !wired {
		t.Fatal("install env has no registry probe wired")
	}
}

func TestInstallTypedConfirmation(t *testing.T) {
	path := commandRecipeFile(t, 2, "bootc")
	for _, tc := range []struct {
		name       string
		flags      []string
		wantCalled bool
	}{
		{name: "missing"},
		{name: "empty", flags: []string{"--confirm", ""}},
		{name: "prefix", flags: []string{"--confirm", "/dev/vd"}},
		{name: "longer", flags: []string{"--confirm", "/dev/vda1"}},
		{name: "trailing slash", flags: []string{"--confirm", "/dev/vda/"}},
		{name: "case", flags: []string{"--confirm", "/dev/VDA"}},
		{name: "leading space", flags: []string{"--confirm", " /dev/vda"}},
		{name: "other disk", flags: []string{"--confirm", "/dev/sda"}},
		{name: "exact", flags: []string{"--confirm", "/dev/vda"}, wantCalled: true},
		{name: "dry run without confirmation", flags: []string{"--dry-run"}, wantCalled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := assembleInstall
			t.Cleanup(func() { assembleInstall = old })
			called := false
			assembleInstall = func(*recipe.Loaded) *pipeline.Pipeline {
				called = true
				return &pipeline.Pipeline{Steps: []pipeline.Step{{Name: "fake", Preflight: true, Run: func(_ context.Context, _ *pipeline.Env) error { return nil }}}}
			}
			args := []string{"install", "--secure-boot=off", "--tpm=off", "--uefi=on"}
			args = append(args, tc.flags...)
			args = append(args, path)
			err := runFirnTest(t, args...)
			if tc.wantCalled {
				// The real pipeline may fail to acquire its machine-wide lock
				// without privileges; this test checks the earlier confirmation gate.
				if err != nil && strings.Contains(err.Error(), "requires --confirm") {
					t.Errorf("install confirmation unexpectedly refused: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "requires --confirm /dev/vda") {
				t.Errorf("install error = %v, want typed confirmation refusal", err)
			}
			if called != tc.wantCalled {
				t.Errorf("assembleInstall called = %v, want %v", called, tc.wantCalled)
			}
		})
	}
}

func TestInstallABRejectsBeforeAssemble(t *testing.T) {
	old := assembleInstall
	t.Cleanup(func() { assembleInstall = old })
	assembleInstall = func(*recipe.Loaded) *pipeline.Pipeline { t.Fatal("assembled A/B recipe"); return nil }
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = f
	t.Cleanup(func() { os.Stderr = stderr })
	if err := runFirnTest(t, "install", "--secure-boot=off", "--tpm=off", "--uefi=on", "--dry-run", commandRecipeFile(t, 1, "ab")); err == nil || !strings.Contains(err.Error(), "recipe is invalid") {
		t.Fatalf("A/B install error: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "A/B version 1 is unsupported") || !strings.Contains(string(data), "no conversion was performed") {
		t.Fatalf("missing A/B diagnostic: %s", data)
	}
}

func TestInstallPubringUnknown(t *testing.T) {
	cmd := newInstallCmd()
	cmd.SetArgs([]string{"--pubring", "/tmp/key"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "unknown flag: --pubring") {
		t.Fatalf("--pubring error: %v", err)
	}
}

func TestCommandsRejectBootcV1(t *testing.T) {
	old := assembleInstall
	t.Cleanup(func() { assembleInstall = old })
	assembleInstall = func(*recipe.Loaded) *pipeline.Pipeline {
		t.Fatal("assembled a version-1 bootc recipe")
		return nil
	}
	path := commandRecipeFile(t, 1, "bootc")
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{name: "validate"},
		{name: "install", flags: []string{"--uefi=on", "--dry-run", "--json-progress"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := os.CreateTemp(t.TempDir(), "stdout")
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			diagnostic, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			defer diagnostic.Close()
			stdout, stderr := os.Stdout, os.Stderr
			os.Stdout, os.Stderr = out, diagnostic
			defer func() { os.Stdout, os.Stderr = stdout, stderr }()

			args := append([]string{tc.name, "--secure-boot=off", "--tpm=off"}, tc.flags...)
			if err := runFirnTest(t, append(args, path)...); err == nil || err.Error() != "recipe is invalid (1 issue(s))" {
				t.Fatalf("version-1 recipe error: %v", err)
			}
			data, err := os.ReadFile(diagnostic.Name())
			if err != nil {
				t.Fatal(err)
			}
			const want = "version: Replace version = 1 with version = 2 after checking the recipe against the bootc schema. (expired-version)\n" +
				"recipe is invalid (1 issue(s))\n"
			if string(data) != want {
				t.Fatalf("stderr = %q, want %q", data, want)
			}
			data, err = os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			if len(data) != 0 {
				t.Fatalf("rejected recipe wrote to stdout: %q", data)
			}
		})
	}
}

func TestValidateInstallMode(t *testing.T) {
	tests := []struct {
		name         string
		hasRecipe    bool
		dryRun       bool
		confirm      string
		jsonProgress bool
		want         string
	}{
		{name: "wizard default"},
		{name: "wizard dry run", dryRun: true, want: "--dry-run requires a recipe path"},
		{name: "wizard confirm", confirm: "/dev/vda", want: "--confirm applies to headless installs"},
		{name: "wizard JSON", jsonProgress: true, want: "--json-progress requires a recipe path"},
		{
			name: "headless accepts all headless flags", hasRecipe: true,
			dryRun: true, confirm: "/dev/vda", jsonProgress: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateInstallMode(tt.hasRecipe, tt.dryRun, tt.confirm, tt.jsonProgress)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("validateInstallMode: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("validateInstallMode error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestPrintEventRendersStepProgress(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event progress.StepProgress
		want  string
	}{
		{name: "fraction including zero", event: progress.StepProgress{Index: 1, Fraction: 0}, want: "progress: 0%"},
		{name: "fraction", event: progress.StepProgress{Index: 1, Fraction: 0.25}, want: "progress: 25%"},
		{name: "bytes", event: progress.StepProgress{Index: 1, Bytes: 512, TotalBytes: 1024}, want: "progress: 512/1024 bytes (50%)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			printEventTo(&out, tc.event)
			if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("printEventTo() = %q, want containing %q", out.String(), tc.want)
			}
		})
	}
}

func TestInstallCommandRejectsWizardJSONProgressBeforeLaunchingTUI(t *testing.T) {
	cmd := newInstallCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--json-progress"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--json-progress requires a recipe path") {
		t.Fatalf("install --json-progress error = %v", err)
	}
}

func TestInstallCommandAllowsHeadlessJSONProgress(t *testing.T) {
	cmd := newInstallCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	missingRecipe := filepath.Join(t.TempDir(), "missing.toml")
	cmd.SetArgs([]string{"--json-progress", missingRecipe})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("install --json-progress with a recipe path unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), "--json-progress requires a recipe path") {
		t.Fatalf("headless install rejected --json-progress: %v", err)
	}
	if !strings.Contains(err.Error(), missingRecipe) {
		t.Fatalf("headless install did not reach recipe loading: %v", err)
	}
}

func TestREADMEHeadlessInstallConfirmationExample(t *testing.T) {
	const documented = "firn install --confirm /dev/nvme0n1 recipe.toml"

	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	if !strings.Contains(string(readme), documented) {
		t.Fatalf("README.md does not contain complete destructive install example %q", documented)
	}

	cmd := newInstallCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--confirm", "/dev/nvme0n1", "recipe.toml"})

	err = cmd.Execute()
	if err == nil {
		t.Fatal("documented command with missing recipe unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "recipe.toml") {
		t.Fatalf("documented command did not parse --confirm value and reach recipe loading: %v", err)
	}
}

func TestReleaseDiskFlagRequiresRecipeAndKeepsDefaultStrict(t *testing.T) {
	if err := runFirnTest(t, "install", "--release-disk"); err == nil || !strings.Contains(err.Error(), "requires a recipe path") {
		t.Fatalf("release disk without a recipe = %v", err)
	}
	path := commandRecipeFile(t, 2, "bootc")
	old := assembleInstall
	t.Cleanup(func() { assembleInstall = old })
	var observed []bool
	assembleInstall = func(*recipe.Loaded) *pipeline.Pipeline {
		return &pipeline.Pipeline{Steps: []pipeline.Step{{Name: "probe", Preflight: true, Run: func(_ context.Context, env *pipeline.Env) error {
			observed = append(observed, env.AllowRelease)
			return nil
		}}}}
	}
	for _, args := range [][]string{{"install", "--dry-run", "--uefi=on", path}, {"install", "--dry-run", "--uefi=on", "--release-disk", path}} {
		if err := runFirnTest(t, args...); err != nil {
			t.Fatal(err)
		}
	}
	if len(observed) != 2 || observed[0] || !observed[1] {
		t.Fatalf("AllowRelease observed %v; want [false true]", observed)
	}
}

func TestPrintEventDisclosesLiteralRecoveryKey(t *testing.T) {
	// The progress protocol makes headless human stderr an intentional
	// disclosure surface. The user must be able to copy the complete key.
	const key = "cbdefghijklnrtuvvutrnlkjihgfedbc"
	var out bytes.Buffer
	printEventTo(&out, progress.RecoveryKey{Key: key})
	if out.String() != "RECOVERY KEY (store it safely): "+key+"\n" {
		t.Fatal("headless human output did not print the exact key on its own line")
	}
}
