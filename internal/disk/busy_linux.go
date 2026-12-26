package disk

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"syscall"
)

var openExclusive = openExclusiveBlockDevice

// SwapOpenExclusive lets tests simulate block-device claims without opening
// real disk nodes. Not for production use.
func SwapOpenExclusive(fn func(string) (io.Closer, error)) (restore func()) {
	old := openExclusive
	openExclusive = fn
	return func() { openExclusive = old }
}

func openExclusiveBlockDevice(path string) (io.Closer, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|os.O_EXCL|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && info.Mode()&(os.ModeDevice|os.ModeCharDevice) != os.ModeDevice {
		err = errors.New("not a block device")
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// claimIdle checks every partition, then claims the whole disk. The Linux
// block layer excludes competing claims on either the disk or its partitions
// while the whole-disk claim is held. Unlike lsblk's mountpoints, these
// claims cover other mount namespaces and open but unmounted LUKS mappings.
// The caller must close the returned handle.
func claimIdle(dev Device) (io.Closer, error) {
	var err error
	walk(dev, func(d Device) bool {
		if d.Type == "part" {
			var part io.Closer
			part, err = claimDevice(d.Path)
			if err == nil {
				err = releaseClaim(part, d.Path)
			}
		}
		return err == nil
	})
	if err != nil {
		return nil, err
	}
	claim, err := claimDevice(dev.Path)
	if err != nil {
		return nil, err
	}
	if err := checkLoopBackings(dev); err != nil {
		_ = claim.Close()
		return nil, err
	}
	return claim, nil
}

func claimDevice(path string) (io.Closer, error) {
	f, err := openExclusive(path)
	switch {
	case errors.Is(err, syscall.EBUSY):
		return nil, fmt.Errorf("%s is in use; unmount filesystems, turn off swap and close active storage mappings on the target first: %w", path, err)
	case errors.Is(err, fs.ErrPermission):
		return nil, fmt.Errorf("could not check whether %s is in use; run firn as root in the live installer: %w", path, err)
	case err != nil:
		return nil, fmt.Errorf("could not check whether %s is in use: %w", path, err)
	default:
		return f, nil
	}
}

func releaseClaim(f io.Closer, path string) error {
	if err := f.Close(); err != nil {
		return fmt.Errorf("could not release the exclusive disk check on %s: %w", path, err)
	}
	return nil
}

// BLKRRPART (_IO(0x12, 95)) asks Linux to reload the on-disk partition
// table without writing it. Unlike O_EXCL, it can also fail with EBUSY
// when a partition is held open without an exclusive claim.
const blkRereadPart = 0x125f

var rereadPartitionTable = linuxRereadPartitionTable

// SwapRereadPartitionTable simulates the kernel reread in pipeline tests.
// Not for production use.
func SwapRereadPartitionTable(fn func(io.Closer) error) (restore func()) {
	old := rereadPartitionTable
	rereadPartitionTable = fn
	return func() { rereadPartitionTable = old }
}

func linuxRereadPartitionTable(claim io.Closer) error {
	f, ok := claim.(*os.File)
	if !ok {
		return errors.New("missing block device file for BLKRRPART")
	}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blkRereadPart, 0)
	runtime.KeepAlive(f)
	if errno != 0 {
		return errno
	}
	return nil
}
