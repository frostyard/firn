package steps

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/runner"
)

func TestCachedImageUsernameCollisionStopsBeforePartition(t *testing.T) {
	for db, entry := range map[string]string{
		"passwd": "imageadmin:x:1000:1000::/home/imageadmin:/bin/bash\n",
		"group":  "imageadmin:x:1000:\n",
	} {
		t.Run(db, func(t *testing.T) {
			imageRoot := t.TempDir()
			if err := os.Mkdir(filepath.Join(imageRoot, "etc"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(imageRoot, "etc", db), []byte(entry), 0o644); err != nil {
				t.Fatal(err)
			}
			l := coreRecipe(t, false)
			l.Recipe.System.User = &recipe.User{Name: "imageadmin", PasswordHash: "$6$example"}
			const wantRef = "ghcr.io/frostyard/snow@" + verifiedBootcDigest
			var calls []string
			fake := runner.NewFake(func(_ context.Context, cmd string, args ...string) ([]byte, error) {
				switch cmd {
				case "skopeo":
					return []byte(`{"Digest":"` + verifiedBootcDigest + `"}`), nil
				case "podman":
					if len(args) != 4 || !slices.Equal(args, []string{"image", args[1], "--", wantRef}) {
						t.Fatalf("image account check used the wrong source: %v", args)
					}
					calls = append(calls, args[1])
					if args[1] == "mount" {
						return []byte(imageRoot + "\n"), nil
					}
					return nil, nil
				default:
					t.Fatalf("%s %v reached after image preflight should have failed", cmd, args)
					return nil, nil
				}
			}, func(name string) (string, error) { return name, nil })
			var terminal progress.Error
			env := &pipeline.Env{Recipe: &l.Recipe, Runner: fake, UEFI: true, InstallLockPath: lockPath(t),
				Emitter: progress.EmitterFunc(func(e progress.Event) error {
					if failure, ok := e.(progress.Error); ok {
						terminal = failure
					}
					return nil
				})}
			if err := Assemble(l).Run(t.Context(), env, false); err == nil || terminal.Step != "preflight-image" ||
				!strings.Contains(terminal.Message, "already exists in the image's /etc/"+db) {
				t.Fatalf("want collision during image preflight, got %v (%+v)", err, terminal)
			}
			if !slices.Equal(calls, []string{"mount", "unmount"}) {
				t.Fatalf("image mount not cleaned up: %v", calls)
			}
		})
	}
}
