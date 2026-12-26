package disk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// ErrLoopBacking identifies a loop that must be detached outside firn.
var ErrLoopBacking = errors.New("loop holder must be manually unmounted and detached")

var loopBackingFS = os.DirFS("/sys/block")

// SwapLoopBackingFS replaces the sysfs view in tests. Not for production use.
func SwapLoopBackingFS(fsys fs.FS) (restore func()) {
	old := loopBackingFS
	loopBackingFS = fsys
	return func() { loopBackingFS = old }
}

// losetup can hold a block device without claiming it exclusively, and
// lsblk shows that loop as a separate tree, not below its backing device.
func checkLoopBackings(dev Device) error {
	entries, err := fs.ReadDir(loopBackingFS, ".")
	if err != nil {
		return fmt.Errorf("could not check loop backing devices: %w", err)
	}
	paths := map[string]bool{}
	walk(dev, func(d Device) bool {
		paths[d.Path] = true
		if path, err := CanonicalPath(d.Path); err == nil {
			paths[path] = true
		}
		return true
	})
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "loop") {
			continue
		}
		data, err := fs.ReadFile(loopBackingFS, name+"/loop/backing_file")
		if errors.Is(err, fs.ErrNotExist) {
			continue // unconfigured or detached while scanning
		}
		if err != nil {
			return fmt.Errorf("could not check the backing device for /dev/%s: %w", name, err)
		}
		backing := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), " (deleted)")
		if !strings.HasPrefix(backing, "/dev/") {
			continue // ordinary file-backed loops outside /dev are fine
		}
		canonical, _ := CanonicalPath(backing)
		if paths[backing] || (canonical != "" && paths[canonical]) {
			return fmt.Errorf("%s is in use as the backing device for /dev/%s: %w", backing, name, ErrLoopBacking)
		}
	}
	return nil
}
