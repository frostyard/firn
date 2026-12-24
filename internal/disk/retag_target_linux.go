package disk

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// ErrRetagDiskUnverified marks a sequence mismatch or an unreadable sequence
// before the retag, not cancellation or an sfdisk command failure.
var ErrRetagDiskUnverified = errors.New("changed or could not be verified; stopped before retagging the root partition")

// RetagTarget is the identity of the whole-disk device opened at the start
// of retag-root, before unmounting the target or closing its LUKS mapper.
type RetagTarget struct {
	path     string
	sequence uint64
}

// CaptureRetagTarget snapshots the Linux disk sequence from an open device,
// not from a path-based inventory. Retagging needs this even without a wizard
// choice. A disk sequence distinguishes replacements that reuse a device
// node, including otherwise indistinguishable disks.
func CaptureRetagTarget(ctx context.Context, path string) (RetagTarget, error) {
	target := RetagTarget{path: path}
	sequence, err := target.readSequence(ctx)
	if err != nil {
		return RetagTarget{}, err
	}
	target.sequence = sequence
	return target, nil
}

func (t RetagTarget) verify(ctx context.Context) error {
	sequence, err := t.readSequence(ctx)
	if err != nil {
		return err
	}
	if sequence != t.sequence {
		return t.unverified()
	}
	return nil
}

func (t RetagTarget) readSequence(ctx context.Context) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	sequence, err := readDiskSequence(t.path)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	if err != nil || sequence == 0 {
		return 0, t.unverified()
	}
	return sequence, nil
}

func (t RetagTarget) unverified() error {
	return fmt.Errorf("the disk at %s %w", t.path, ErrRetagDiskUnverified)
}

// SwapReadDiskSequence lets pipeline tests simulate the identity reported by
// an opened device without touching real disks. Not for production use.
func SwapReadDiskSequence(fn func(string) (uint64, error)) (restore func()) {
	old := readDiskSequence
	readDiskSequence = fn
	return func() { readDiskSequence = old }
}

var readDiskSequence = linuxDiskSequence

// Linux BLKGETDISKSEQ = _IOR(0x12, 128, __u64) on the supported amd64/arm64
// architectures. It reads the sequence from the block device this fd refers
// to, so a second lookup in sysfs cannot accidentally sample another disk.
const blkGetDiskSeq = 0x80081280

func linuxDiskSequence(path string) (uint64, error) {
	return diskSequenceFrom(path, func(name string) (diskSequenceFile, error) {
		return os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	}, getDiskSequence)
}

func getDiskSequence(fd uintptr, sequence *uint64) syscall.Errno {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, blkGetDiskSeq, uintptr(unsafe.Pointer(sequence)))
	return errno
}

// Keep the open file, rather than its path, as the source of stat and ioctl.
// The small interface lets tests exercise the Linux read flow with no device.
type diskSequenceFile interface {
	Stat() (os.FileInfo, error)
	Fd() uintptr
	Close() error
}

func diskSequenceFrom(path string, open func(string) (diskSequenceFile, error), ioctl func(uintptr, *uint64) syscall.Errno) (uint64, error) {
	f, err := open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if info.Mode()&(os.ModeDevice|os.ModeCharDevice) != os.ModeDevice {
		return 0, fmt.Errorf("%s is not a block device", path)
	}
	var sequence uint64
	if errno := ioctl(f.Fd(), &sequence); errno != 0 {
		return 0, errno
	}
	return sequence, nil
}
