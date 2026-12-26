package steps

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/frostyard/firn/internal/bootcimg"
	"github.com/frostyard/firn/internal/runner"
)

// checkImageUsername looks at an already cached image, without running any
// image code or pulling layers into the live installer's RAM-backed store.
// When the image isn't locally readable, recipe validation's Debian fixed
// names are the fallback. Use the selected install reference, never its tag
// when preflight pinned a digest.
func checkImageUsername(ctx context.Context, r *runner.Runner, ref, name string) (err error) {
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "docker://"), "containers-storage:")
	if !bootcimg.IsRegistryRef(ref) {
		return nil // podman image mount only opens containers-storage images
	}
	out, mountErr := r.Run(ctx, "podman", "image", "mount", "--", ref)
	if mountErr != nil || len(out) == 0 {
		return ctx.Err()
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, e := r.Run(cleanup, "podman", "image", "unmount", "--", ref); e != nil {
			err = errors.Join(err, fmt.Errorf("unmounting image after account-name check: %w", e))
		}
	}()
	path := strings.TrimSpace(string(out))
	if !filepath.IsAbs(path) {
		return errors.New("podman did not return an absolute image mount path")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil // local image could not be read
	}
	defer root.Close()
	for _, db := range []string{"etc/passwd", "etc/group"} {
		if err := checkImageAccountDB(root, db, name); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func checkImageAccountDB(root *os.Root, db, name string) error {
	if fi, err := root.Stat(db); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := root.Open(db)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if login, _, ok := strings.Cut(sc.Text(), ":"); ok && login == name {
			return fmt.Errorf("system.user.name: %q already exists in the image's /%s; choose a different username", name, db)
		}
	}
	return sc.Err()
}
