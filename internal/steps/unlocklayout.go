package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/frostyard/firn/internal/pipeline"
)

func runSaveUnlockLayout(ctx context.Context, env *pipeline.Env) error {
	// Do not write into a similarly named directory on the target root, or
	// into any other ESP. mount-target mounted the newly formatted partition.
	esp := filepath.Join(targetDir(env), "boot/efi")
	out, err := env.Runner.Run(ctx, "findmnt", "-nro", "SOURCE,FSTYPE", "--mountpoint", esp)
	if err != nil {
		return fmt.Errorf("checking the target EFI System Partition before saving the startup keyboard layout: %w", err)
	}
	if strings.TrimSpace(string(out)) != env.Layout.ESP+" vfat" {
		return errors.New("cannot locate the installed EFI System Partition to save the startup keyboard layout")
	}
	dir := filepath.Join(esp, "EFI/frostyard")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating startup keyboard hint directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unlock-layout"), []byte(env.Recipe.Security.UnlockLayout+"\n"), 0o644); err != nil {
		return fmt.Errorf("saving startup keyboard hint: %w", err)
	}
	return nil
}
