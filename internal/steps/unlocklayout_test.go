package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
)

// Use the assembled pipeline, not a direct call to the hint writer. A lost
// promise must never reach the first non-preflight step, even on a retry.
func TestUnlockLayoutPipeline(t *testing.T) {
	const tag = "ghcr.io/frostyard/snow:latest"
	pinned := "ghcr.io/frostyard/snow@" + verifiedBootcDigest
	for _, tc := range []struct {
		name, layout, label, mount, want, wantErr string
		wrongDigest, blockedPath                  bool
		rejectBeforeWrites                        bool
	}{
		{name: "us", layout: "us", label: "1", want: "us\n"},
		{name: "german", layout: "de", label: "1", want: "de\n"},
		{name: "french", layout: "fr", label: "1", want: "fr\n"},
		{name: "older image after us guidance"},
		{name: "image gained support after us guidance", label: "1"},
		{name: "promise lost", layout: "de", rejectBeforeWrites: true, wantErr: "cannot confirm the startup keyboard"},
		{name: "unexpected label version", layout: "de", label: "2", rejectBeforeWrites: true, wantErr: "cannot confirm the startup keyboard"},
		{name: "metadata from another digest", layout: "de", label: "1", wrongDigest: true, rejectBeforeWrites: true, wantErr: "cannot confirm the startup keyboard"},
		{name: "wrong esp mount", layout: "de", label: "1", mount: "/dev/vdb1 vfat", wantErr: "cannot locate the installed EFI System Partition"},
		{name: "cannot save the record", layout: "de", label: "1", blockedPath: true, wantErr: "saving startup keyboard hint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := bootcFixtureTarget(t)
			hint := filepath.Join(target, "boot/efi/EFI/frostyard/unlock-layout")
			if tc.blockedPath {
				if err := os.MkdirAll(hint, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			key := filepath.Join(t.TempDir(), "cosign.pub")
			if err := os.WriteFile(key, []byte("public key"), 0o644); err != nil {
				t.Fatal(err)
			}
			image := tag
			layoutField := ""
			if tc.layout != "" {
				image = pinned
				layoutField = fmt.Sprintf("unlock_layout = %q", tc.layout)
			}
			keyboard := tc.layout
			if keyboard == "" {
				keyboard = "de" // sign-in layout does not imply a startup hint
			}
			l := load(t, fmt.Sprintf(`
version = 2
[image]
family = "bootc"
ref = %q
cosign_pub_key = %q
target_ref = %q
[target]
disk = "/dev/vda"
filesystem = "ext4"
[security]
encryption = "luks-passphrase"
passphrase = "fake passphrase"
%s
[system]
hostname = "frost01"
keyboard = %q
`, image, key, tag, layoutField, keyboard))
			checkedMount := false
			verified := false
			fake := runner.NewFake(func(ctx context.Context, name string, args ...string) ([]byte, error) {
				switch name {
				case "skopeo":
					if args[1] != "docker://"+image && args[1] != "containers-storage:"+image {
						t.Fatalf("inspected %v, want only %s", args, image)
					}
					digest := verifiedBootcDigest
					if tc.wrongDigest {
						digest = "sha256:" + strings.Repeat("0", 64)
					}
					return fmt.Appendf(nil, `{"Digest":%q,"Labels":{%q:%q}}`, digest, bootcimg.UnlockLayoutLabel, tc.label), nil
				case "cosign":
					verified = slices.Equal(args, []string{"verify", "--key", key, pinned})
				case "findmnt":
					if slices.Contains(args, "--mountpoint") {
						checkedMount = slices.Equal(args, []string{"-nro", "SOURCE,FSTYPE", "--mountpoint", filepath.Join(target, "boot/efi")})
						if tc.mount != "" {
							return []byte(tc.mount + "\n"), nil
						}
						return []byte("/dev/vda1 vfat\n"), nil
					}
				}
				return bootcFixtureExec(ctx, name, args...)
			}, bootcFixtureLookPath)
			var partitioned bool
			env := &pipeline.Env{
				Recipe: &l.Recipe, Runner: fake, UEFI: true, TargetDir: target,
				InstallLockPath: lockPath(t), ScratchDir: t.TempDir(),
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					if start, ok := e.(progress.StepStart); ok && !strings.HasPrefix(start.Name, "preflight-") {
						partitioned = true
					}
					return nil
				}),
			}
			err := Assemble(l).Run(t.Context(), env, false)
			if !verified || partitioned == tc.rejectBeforeWrites {
				t.Fatalf("signature checked=%t, work started=%t, err=%v", verified, partitioned, err)
			}
			if (err == nil) != (tc.wantErr == "") || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("pipeline error = %v, want %q", err, tc.wantErr)
			}
			if checkedMount != (tc.layout != "" && !tc.rejectBeforeWrites) {
				t.Fatalf("checked the target ESP = %t", checkedMount)
			}
			if tc.blockedPath {
				return // pipeline must report this obstruction, not success
			}
			data, err := os.ReadFile(hint)
			if tc.want == "" && !errors.Is(err, os.ErrNotExist) || tc.want != "" && (err != nil || string(data) != tc.want) {
				t.Fatalf("ESP record = %q (%v), want %q", data, err, tc.want)
			}
		})
	}
}
