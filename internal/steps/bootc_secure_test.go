package steps

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
	"github.com/frostyard/firn/internal/secureboot"
)

// ADR-0014: staging both the ESP chain and the MOK import is required for a
// successful Secure Boot install. Exercise the assembled steps, not helpers.
func TestBootcSecureBootPipeline(t *testing.T) {
	const (
		shim        = "test signed shim"
		secondStage = "test MOK-signed systemd-boot"
		mokManager  = "test signed MokManager"
		certificate = "test image certificate (PEM)"
		der         = "test image certificate (DER)"
		password    = " test mok password "
		hash        = "test mok password hash\n"
	)
	// Schema-1 contract from frostyard/snosi@07fcb0525f11812ff27ca4089ee098ae1d549288,
	// shared/bootc-secure/tree/usr/lib/snosi/bootc-secure.json (MIT; see
	// testdata/snosi-LICENSE).
	// The other tar entries are sentinels, not actual binaries or certificates.
	contract, err := os.ReadFile("testdata/bootc-secure.json")
	if err != nil {
		t.Fatal(err)
	}
	imageTar := secureFixtureTar(t, map[string]string{
		"usr/lib/snosi/bootc-secure.json":         string(contract),
		"usr/lib/snosi/mok.crt":                   certificate,
		"usr/lib/shim/shimx64.efi.signed":         shim,
		"usr/lib/shim/mmx64.efi.signed":           mokManager,
		"usr/lib/snosi/bootc/systemd-bootx64.efi": secondStage,
	})
	refused := errors.New("test mokutil import refused")
	for _, tc := range []struct {
		name       string
		encryption string
		importErr  error
	}{
		{name: "stages ESP and imports MOK", encryption: "tpm2-luks"},
		{name: "import failure stops the install", encryption: "none", importErr: refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := bootcFixtureTarget(t)
			esp := filepath.Join(target, "boot/efi/EFI/BOOT")
			if err := os.MkdirAll(esp, 0o755); err != nil {
				t.Fatal(err)
			}
			// Represent the plain EFI entry left behind by bootc install.
			if err := os.WriteFile(filepath.Join(esp, "BOOTX64.EFI"), []byte("plain systemd-boot"), 0o644); err != nil {
				t.Fatal(err)
			}
			passwordFile := filepath.Join(t.TempDir(), "mok-password")
			if err := os.WriteFile(passwordFile, []byte(password+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			src := strings.Replace(bootcBase, `encryption = "%s"`, fmt.Sprintf("encryption = %q\nmok = \"enroll\"\nmok_password_file = %q", tc.encryption, passwordFile), 1)
			l := load(t, src)
			p := Assemble(l)
			var step string
			for i, s := range p.Steps {
				p.Steps[i].Run = func(ctx context.Context, env *pipeline.Env) error {
					step = s.Name
					defer func() { step = "" }() // don't attribute pipeline cleanup to the last step
					return s.Run(ctx, env)
				}
			}
			var imports int
			var waits bool
			commands := make(map[string][]string)
			checkedTools := make(map[string]bool)
			fake := runner.NewFake(func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if !slices.Contains(commands[step], name) {
					commands[step] = append(commands[step], name)
				}
				switch name {
				case "podman":
					if slices.Contains(args, "tar") {
						return imageTar, nil
					}
				case "sbverify":
					// Synthetic successful signature-list marker; the ESP bytes
					// are sentinels, so no verification tool is run.
					return []byte("image signature issuers:\n"), nil
				case "openssl":
					if len(args) != 7 || args[0] != "x509" || args[1] != "-in" || args[3] != "-outform" || args[4] != "DER" || args[5] != "-out" {
						return nil, errors.New("expected x509 PEM-to-DER conversion")
					}
					if b, err := os.ReadFile(args[2]); err != nil || string(b) != certificate {
						return nil, errors.New("conversion did not use the image's certificate")
					}
					return nil, os.WriteFile(args[6], []byte(der), 0o600)
				case "mokutil":
					switch {
					case slices.Equal(args, []string{"--generate-hash=" + password}):
						return []byte(hash), nil
					case len(args) == 4 && args[0] == "--import" && args[2] == "--hash-file":
						imports++
						if b, err := os.ReadFile(args[1]); err != nil || string(b) != der {
							return nil, errors.New("MOK import did not use the converted image certificate")
						}
						if b, err := os.ReadFile(args[3]); err != nil || string(b) != hash {
							return nil, errors.New("MOK import did not use the requested password hash")
						}
						return nil, tc.importErr
					case slices.Equal(args, []string{"--list-new"}):
						return []byte("[key 1]\n"), nil
					case slices.Equal(args, []string{"--timeout", "-1"}):
						waits = true
						return nil, nil
					default:
						return nil, errors.New("unexpected mokutil invocation")
					}
				}
				return bootcFixtureExec(ctx, name, args...)
			}, func(name string) (string, error) {
				if step == "preflight-tools" {
					checkedTools[name] = true
				}
				return bootcFixtureLookPath(name)
			})
			var events []progress.Event
			env := &pipeline.Env{
				Recipe: &l.Recipe, Runner: fake, UEFI: true, Version: "test",
				InstallLockPath: lockPath(t), TargetDir: target, ScratchDir: t.TempDir(),
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					events = append(events, e)
					return nil
				}),
			}
			env.Machine.SecureBoot = true
			env.Machine.TPM = tc.encryption == "tpm2-luks"
			err := p.Run(t.Context(), env, false)
			if imports != 1 {
				t.Errorf("mokutil --import ran %d times, want once", imports)
			}
			if len(events) == 0 {
				t.Fatalf("pipeline emitted no events: %v", err)
			}
			last := events[len(events)-1]
			if tc.importErr != nil {
				if !errors.Is(err, tc.importErr) {
					t.Errorf("pipeline error = %v, want the mokutil import failure", err)
				}
				if e, ok := last.(progress.Error); !ok || e.Step != "mok-stage" {
					t.Errorf("terminal event = %#v, want an error at mok-stage", last)
				}
				return
			}
			if err != nil || last.Kind() != "done" {
				t.Fatalf("secure installation did not complete: %v; terminal event = %#v", err, last)
			}
			if !waits {
				t.Error("MokManager keeps its countdown, which discards the request")
			}
			// Preflight promises to check required host tools before any disk
			// writes (architecture.md, "Preflight"). Check the commands the
			// late, optional TPM and Secure Boot steps actually ran.
			for _, name := range []string{"tpm-enroll", "esp-stage", "mok-stage"} {
				s := stepNamed(t, p, name)
				if len(commands[name]) == 0 {
					t.Errorf("%s ran no host tools; fixture did not exercise the step", name)
				}
				for _, tool := range commands[name] {
					if !slices.Contains(s.Tools, tool) || !checkedTools[tool] {
						t.Errorf("%s ran %s: declared by step = %t, checked before disk writes = %t", name, tool, slices.Contains(s.Tools, tool), checkedTools[tool])
					}
				}
			}
			for name, want := range map[string]string{
				"BOOTX64.EFI": shim, "grubx64.efi": secondStage, "mmx64.efi": mokManager,
			} {
				data, err := os.ReadFile(filepath.Join(esp, name))
				if err != nil || string(data) != want {
					t.Errorf("ESP %s = %q, %v; want its image artifact %q", name, data, err, want)
				}
			}
			if data, err := os.ReadFile(filepath.Join(target, "boot/efi", secureboot.KeyFile)); err != nil || string(data) != der {
				t.Errorf("ESP %s = %q, %v; want the certificate as DER", secureboot.KeyFile, data, err)
			}
		})
	}
}

func secureFixtureTar(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for name, data := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
