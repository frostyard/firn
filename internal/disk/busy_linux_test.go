package disk

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
)

type closeFunc func() error

func (f closeFunc) Close() error { return f() }

func idleOpen(string) (io.Closer, error) { return closeFunc(func() error { return nil }), nil }

func TestRefusalReasonProbesKernelClaims(t *testing.T) {
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{}))
	for _, tc := range []struct {
		name, failingPath, want string
		err                     error
	}{
		{"mounted only in another namespace", "/dev/vda", "/dev/vda is in use", syscall.EBUSY},
		{"open unmounted LUKS partition", "/dev/vda1", "/dev/vda1 is in use", syscall.EBUSY},
		{"not allowed to probe partition", "/dev/vda1", "run firn as root", syscall.EACCES},
		{"device vanished", "/dev/vda", "could not check whether /dev/vda is in use", syscall.ENOENT},
		{"idle", "", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dev := Device{Path: "/dev/vda", Type: "disk", Children: []Device{{
				Path: "/dev/vda1", Type: "part", Fstype: "crypto_LUKS",
			}}}
			t.Cleanup(SwapOpenExclusive(func(path string) (io.Closer, error) {
				if path == tc.failingPath {
					return nil, &os.PathError{Op: "open", Path: path, Err: tc.err}
				}
				return idleOpen(path)
			}))
			if reason := RefusalReason(dev, ""); (tc.want == "" && reason != "") || !strings.Contains(reason, tc.want) {
				t.Fatalf("RefusalReason = %q, want %q", reason, tc.want)
			}
		})
	}
}

func TestOpenExclusiveRejectsNonBlockNodes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "regular-file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, "/dev/null"} {
		claim, err := openExclusiveBlockDevice(path)
		if err == nil {
			claim.Close()
			t.Fatalf("accepted non-block node %s", path)
		}
		if !strings.Contains(err.Error(), "not a block device") {
			t.Fatalf("unexpected result for %s: %v", path, err)
		}
	}
}
