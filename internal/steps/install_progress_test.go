package steps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/firn/internal/flatpak"
	"github.com/frostyard/firn/internal/pipeline"
	"github.com/frostyard/firn/internal/progress"
	"github.com/frostyard/firn/internal/runner"
)

func TestLongInstallStepsReportProgress(t *testing.T) {
	l := load(t, strings.Replace(bootcBase, "%s", "none", 1)+
		`flatpaks = ["org.mozilla.firefox", "org.kde.okular"]`+"\n")
	assembled := Assemble(l)
	t.Run("bootc-install", func(t *testing.T) {
		var events []progress.Event
		fake := runner.NewFake(func(ctx context.Context, tool string, _ ...string) ([]byte, error) {
			if tool != "podman" {
				t.Fatalf("expected the live ISO's Podman path, got %s", tool)
			}
			stdout, stderr, ok := runner.ObservedOutput(ctx)
			if !ok {
				t.Fatal("Podman is running without a live output observer")
			}
			layer := "Copying blob sha256:" + strings.Repeat("a", 64) + "\n"
			_, _ = io.WriteString(stderr, layer[:25])
			_, _ = io.WriteString(stderr, layer[25:]+layer+"unrecognized output\n")
			_, _ = io.WriteString(stderr, "Copying blob sha256:"+strings.Repeat("b", 64)+"\n")
			_, _ = io.WriteString(stdout, "Installing image: example.test/image:latest\n")
			// The two streams can be drained out of order. A delayed pull
			// message must not move the installer back out of deployment.
			_, _ = io.WriteString(stderr, "Copying blob sha256:"+strings.Repeat("c", 64)+"\n")
			want := []string{"Getting the system image ready.", "Getting the system image. Parts started: 1.",
				"Getting the system image. Parts started: 2.", "Writing the system to the disk."}
			if got := activityMessages(t, events); !slices.Equal(got, want) {
				t.Fatalf("activity before Podman exits = %q, want %q", got, want)
			}
			_, _ = io.WriteString(stdout, "Installation complete!\n")
			return nil, nil
		}, bootcFixtureLookPath)
		index := slices.IndexFunc(assembled.Steps, func(s pipeline.Step) bool { return s.Name == "bootc-install" })
		env := &pipeline.Env{Recipe: &l.Recipe, Runner: fake, CurrentStep: index,
			TargetDir: t.TempDir(), ScratchDir: t.TempDir(), BootcSourceRef: l.Recipe.Image.Ref,
			Emitter: progress.EmitterFunc(func(e progress.Event) error { events = append(events, e); return nil })}
		// Skip only tmpfs redirection, which has separate tests.
		if err := runBootcInstallWithRedirect(t.Context(), env, nil); err != nil {
			t.Fatal(err)
		}
		last := events[len(events)-1].(progress.StepActivity)
		if last.Index != index || last.Total != 0 || last.Message != "The system is on the disk. Finishing this step." {
			t.Fatalf("last activity = %+v", last)
		}
	})

	t.Run("flatpaks", func(t *testing.T) {
		var events []progress.Event
		var downloads int
		wantIDs := []string{"org.mozilla.firefox", "org.kde.okular"}
		wantNames := []string{"org.mozilla.firefox", "Okular"}
		fake := runner.NewFake(func(ctx context.Context, tool string, args ...string) ([]byte, error) {
			if tool == "du" {
				return []byte("0\t/x\n"), nil
			}
			if tool != "env" || !slices.Contains(args, "install") {
				return nil, nil
			}
			app := args[len(args)-1]
			if downloads >= len(wantIDs) || app != wantIDs[downloads] {
				t.Fatalf("unexpected app ID in download %d: %q", downloads+1, app)
			}
			name := wantNames[downloads]
			downloads++
			last, ok := events[len(events)-1].(progress.StepActivity)
			want := fmt.Sprintf("Getting %s (app %d of 2).", name, downloads)
			if !ok || last.Message != want || last.Completed != downloads-1 || last.Total != 2 {
				t.Fatalf("activity before %s runs = %+v, want %q", app, last, want)
			}
			stdout, stderr, ok := runner.ObservedOutput(ctx)
			if !ok || !slices.Contains(args, "--noninteractive") {
				t.Fatal("Flatpak must be observed without enabling prompts")
			}
			_, _ = io.WriteString(stderr, "Installing app/"+app+"/x86_64/stable\n") // wrong stream
			_, _ = io.WriteString(stdout, "Installing runtime/org.gnome.Platform/x86_64/49\n")
			_, _ = io.WriteString(stdout, "Installing app/"+app+"/x86_64/stable\n")
			want = fmt.Sprintf("Installing %s (app %d of 2).", name, downloads)
			if got := activityMessages(t, events); got[len(got)-1] != want || len(got) != 2+3*downloads {
				t.Fatalf("activity during %s = %q, want last %q", app, got, want)
			}
			if downloads == 1 {
				return nil, errors.New("download failed")
			}
			return nil, nil
		}, bootcFixtureLookPath)
		index := slices.IndexFunc(assembled.Steps, func(s pipeline.Step) bool { return s.Name == "flatpaks" })
		env := &pipeline.Env{Recipe: &l.Recipe, Runner: fake, CurrentStep: index, TargetDir: t.TempDir(),
			CoreFlatpaks: []flatpak.CoreApp{{ID: "org.kde.okular", Name: "Okular"}},
			Emitter:      progress.EmitterFunc(func(e progress.Event) error { events = append(events, e); return nil })}
		if err := assembled.Steps[index].Run(t.Context(), env); err != nil {
			t.Fatal(err)
		}
		last, ok := events[len(events)-2].(progress.StepActivity)
		if downloads != 2 || !ok || last.Index != index || last.Completed != 2 || last.Total != 2 {
			t.Fatalf("want both downloads attempted, got %d downloads and %+v", downloads, events)
		}
		if got := events[len(events)-1]; got != (progress.Warning{Code: progress.CodeFlatpakUnreachable, Message: "org.mozilla.firefox"}) {
			t.Fatalf("failed download was not reported: %+v", got)
		}
	})
}

func activityMessages(t *testing.T, events []progress.Event) []string {
	t.Helper()
	msgs := make([]string, 0, len(events))
	for _, event := range events {
		a, ok := event.(progress.StepActivity)
		if !ok {
			t.Fatalf("expected activity, not whole-step fractions or raw output: %+v", event)
		}
		msgs = append(msgs, a.Message)
	}
	return msgs
}
