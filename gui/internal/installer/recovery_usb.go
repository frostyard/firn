package installer

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/frostyard/firn/internal/disk"
	"github.com/frostyard/firn/internal/runner"
)

const recoveryFilename = "firn-recovery-key.txt"

// The target identity comes from the confirmed install, never from the USB
// picker. A virtual target (e.g. a loop file backed by USB) isn't eligible
// for USB export: we can't prove separation just by comparing disk numbers.
type recoveryTarget struct {
	selection disk.Selection
	devno     string
}

type usbVolume struct {
	drive                   disk.Selection
	path, devno, driveDevno string
	fstype, label, uuid     string
	seq                     uint64 // kernel disk generation, including for a partition
}

func (v usbVolume) title() string {
	name := firstLine(strings.TrimSpace(v.label))
	if name == "" {
		name = firstLine(v.drive.Model)
	}
	if name == "" {
		name = "USB drive"
	}
	return fmt.Sprintf("%s · %s (%s)", name, v.path, humanBytes(v.drive.Size))
}

type recoveryUSB interface {
	volumes(context.Context, recoveryTarget) ([]usbVolume, error)
	save(context.Context, recoveryTarget, usbVolume, string) error
}

type localRecoveryUSB struct{ runner *runner.Runner }

var (
	errUSBIdentity       = errors.New("could not verify a separate USB drive")
	errUSBExists         = errors.New("the key file already exists")
	errUSBVerify         = errors.New("the USB copy could not be verified")
	errUSBWriteProtected = errors.New("the USB drive is write-protected")
	errUSBFull           = errors.New("the USB drive is full")
	errUSBKeyMayRemain   = errors.New("the USB drive may already hold the key")
)

// usbCandidates accepts only a USB whole disk or its direct partition with a
// supported filesystem. Refuse the entire target by path AND device number,
// and any USB disk in use (including the installer medium). There is no path
// input, fallback to a mountpoint, or traversal through stacked devices.
func usbCandidates(devices []disk.Device, target recoveryTarget) []usbVolume {
	if target.devno == "" || !slices.ContainsFunc(devices, func(d disk.Device) bool {
		return d.Type == "disk" && d.Devno == target.devno && d.Selection() == target.selection
	}) {
		return nil
	}
	var out []usbVolume
	for _, d := range devices {
		if d.Type != "disk" || d.Transport != "usb" || d.Devno == "" || sameRecoveryDisk(d, target) || !unusedUSB(d) {
			continue
		}
		parts := d.Children
		if len(parts) == 0 {
			parts = []disk.Device{d}
		}
		for _, p := range parts {
			if (p.Fstype != "vfat" && p.Fstype != "exfat") || p.Devno == target.devno || p.Path == target.selection.Path || p.Devno == "" || p.UUID == "" {
				continue
			}
			out = append(out, usbVolume{drive: d.Selection(), path: p.Path, devno: p.Devno,
				driveDevno: d.Devno, fstype: p.Fstype, label: p.Label, uuid: p.UUID})
		}
	}
	return out
}

func sameRecoveryDisk(d disk.Device, target recoveryTarget) bool {
	id := d.Selection()
	return id.Path == target.selection.Path || d.Devno == target.devno ||
		(id.WWN != "" && strings.EqualFold(id.WWN, target.selection.WWN)) ||
		(id.Serial != "" && id.Serial == target.selection.Serial && id.Model == target.selection.Model)
}

func unusedUSB(d disk.Device) bool {
	inUse := func(p disk.Device) bool {
		return p.Fstype == "iso9660" || p.Fstype == "udf" || slices.ContainsFunc(p.Mountpoints, func(m string) bool { return m != "" })
	}
	return !inUse(d) && !slices.ContainsFunc(d.Children, func(p disk.Device) bool {
		return p.Type != "part" || len(p.Children) != 0 || inUse(p)
	})
}

// sysBlock resolves a kernel device number, not a user-controlled mount path.
func sysBlock(devno string) string {
	major, minor, ok := strings.Cut(devno, ":")
	if !ok {
		return ""
	}
	for _, n := range []string{major, minor} {
		if _, err := strconv.ParseUint(n, 10, 32); err != nil {
			return ""
		}
	}
	path, err := filepath.EvalSymlinks(filepath.Join("/sys/dev/block", devno))
	if err != nil || !strings.HasPrefix(path, "/sys/devices/") || strings.HasPrefix(path, "/sys/devices/virtual/") {
		return ""
	}
	return path
}

func (v usbVolume) diskSeq() uint64 {
	drive, part := sysBlock(v.driveDevno), sysBlock(v.devno)
	if drive == "" || part == "" || (part != drive && filepath.Dir(part) != drive) {
		return 0
	}
	for _, p := range []string{drive, part} {
		if h, err := os.ReadDir(filepath.Join(p, "holders")); err != nil || len(h) != 0 {
			return 0
		}
	}
	data, err := os.ReadFile(filepath.Join(drive, "diskseq"))
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	return n
}

func (b localRecoveryUSB) volumes(ctx context.Context, target recoveryTarget) ([]usbVolume, error) {
	if sysBlock(target.devno) == "" {
		return nil, errUSBIdentity
	}
	devices, err := disk.List(ctx, b.runner)
	if err != nil {
		return nil, errUSBIdentity // no raw runner or device diagnostics in the dialog
	}
	var volumes []usbVolume
	for _, v := range usbCandidates(devices, target) {
		if v.seq = v.diskSeq(); v.seq != 0 {
			volumes = append(volumes, v)
		}
	}
	return volumes, nil
}

func (b localRecoveryUSB) save(ctx context.Context, target recoveryTarget, v usbVolume, key string) error {
	volumes, err := b.volumes(ctx, target)
	if err != nil || !slices.Contains(volumes, v) || ctx.Err() != nil {
		return errUSBIdentity
	}
	// Open the selected device without following links. Check the number and
	// generation on the opened node, not just the name in the picker.
	fd, err := unix.Open(v.path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return errUSBIdentity
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || devNumber(st.Rdev) != v.devno {
		return errUSBIdentity
	}
	if seq, err := unix.IoctlGetUint64(fd, unix.BLKGETDISKSEQ); err != nil || seq != v.seq {
		return errUSBIdentity
	}
	return v.mountAndSave(ctx, fd, key)
}

func devNumber(dev uint64) string { return fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev)) }

func (v usbVolume) mountAndSave(ctx context.Context, fd int, key string) (err error) {
	// The directory is live RAM, but never a fallback destination. Mount
	// read-only first, then prove the mount there is the selected block
	// filesystem before remounting it writable. FAT/exFAT have no symlinks,
	// and these flags also suppress access to device nodes and executables.
	place, err := os.MkdirTemp("/run", "firn-recovery-usb-")
	if err != nil {
		return errUSBVerify
	}
	defer func() { _ = os.Remove(place) }()
	source := fmt.Sprintf("/proc/self/fd/%d", fd)
	const flags = unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC
	const options = "uid=0,gid=0,fmask=0177,dmask=0077"
	if err := unix.Mount(source, place, v.fstype, flags|unix.MS_RDONLY, options); err != nil {
		return errUSBVerify
	}
	var keyCreated bool
	defer func() {
		if e := unix.Unmount(place, 0); e != nil {
			_ = unix.Unmount(place, unix.MNT_DETACH)
			if err == nil {
				err = usbWriteError(e) // never report success before a clean unmount
			}
		}
		if err != nil && keyCreated {
			err = errors.Join(err, errUSBKeyMayRemain)
		}
	}()
	dir, err := os.Open(place)
	if err != nil {
		return errUSBVerify
	}
	defer func() { _ = dir.Close() }()
	var st unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(int(dir.Fd()), &st) != nil || devNumber(st.Dev) != v.devno ||
		unix.Fstatfs(int(dir.Fd()), &fs) != nil || (fs.Type != unix.MSDOS_SUPER_MAGIC && fs.Type != unix.EXFAT_SUPER_MAGIC) ||
		v.diskSeq() != v.seq || ctx.Err() != nil {
		return errUSBIdentity
	}
	if err := unix.Mount("", place, "", flags|unix.MS_REMOUNT, options); err != nil {
		if cause := usbWriteError(err); cause != errUSBVerify {
			return cause
		}
		// A writable remount can fail with a less specific errno. Ask
		// the kernel about the verified block device, not the initial
		// read-only mount that Firn deliberately requested.
		if ro, e := unix.IoctlGetInt(fd, unix.BLKROGET); e == nil && ro == 1 {
			return errUSBWriteProtected
		}
		return errUSBVerify
	}
	if v.diskSeq() != v.seq || ctx.Err() != nil {
		return errUSBIdentity
	}
	open := func(flags int) (*os.File, error) {
		f, err := unix.Openat(int(dir.Fd()), recoveryFilename, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, err
		}
		if flags == os.O_RDONLY {
			// The write is already synced. Ask Linux to evict clean file
			// pages so the independent read does not just reuse them.
			_ = unix.Fadvise(f, 0, 0, unix.FADV_DONTNEED)
		}
		return os.NewFile(uintptr(f), recoveryFilename), nil
	}
	flush := func() error { return unix.Syncfs(int(dir.Fd())) }
	cleanup := func() {
		// Best-effort cleanup, not secure erase on flash storage.
		_ = unix.Unlinkat(int(dir.Fd()), recoveryFilename, 0)
		_ = flush()
	}
	keyCreated, err = writeAndReadKey(open, key, flush, cleanup)
	if err != nil {
		return err
	}
	if v.diskSeq() != v.seq || ctx.Err() != nil {
		return errUSBVerify
	}
	return nil
}

// usbWriteError maps only specific filesystem errors, without exposing raw
// diagnostics. If multiple write stages disagree, use the generic failure.
func usbWriteError(err error) error {
	ro, full := errors.Is(err, unix.EROFS), errors.Is(err, unix.ENOSPC)
	switch {
	case ro && !full:
		return errUSBWriteProtected
	case full && !ro:
		return errUSBFull
	default:
		return errUSBVerify
	}
}

// writeAndReadKey writes only the exact key, never overwrites, and then
// reopens the file to compare every byte (including rejecting extra bytes).
// It reports whether it created a file, even if cleanup appeared to succeed.
func writeAndReadKey(open func(int) (*os.File, error), key string, flush func() error, cleanup func()) (created bool, result error) {
	f, err := open(os.O_WRONLY | os.O_CREATE | os.O_EXCL)
	if errors.Is(err, os.ErrExist) {
		return false, errUSBExists
	}
	if err != nil {
		return false, usbWriteError(err)
	}
	defer func() {
		if result != nil {
			cleanup() // only if this attempt created the file
		}
	}()
	_, writeErr := io.WriteString(f, key)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return true, usbWriteError(err)
	}
	if err := flush(); err != nil {
		return true, usbWriteError(err)
	}
	copyFile, err := open(os.O_RDONLY)
	if err != nil {
		return true, errUSBVerify
	}
	data, readErr := io.ReadAll(io.LimitReader(copyFile, int64(len(key)+1)))
	defer clear(data)
	if err := copyFile.Close(); err != nil || readErr != nil || subtle.ConstantTimeCompare(data, []byte(key)) != 1 {
		return true, errUSBVerify
	}
	return true, nil
}
