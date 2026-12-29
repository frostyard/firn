package installer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/frostyard/firn/internal/disk"
)

func TestRecoveryUSBCandidatesAreSeparateDirectUnusedVolumes(t *testing.T) {
	part := func(path, devno, fs string, children ...disk.Device) disk.Device {
		return disk.Device{Path: path, Devno: devno, Fstype: fs, Type: "part", UUID: "filesystem-uuid", Children: children}
	}
	usb := func(path, devno string, children ...disk.Device) disk.Device {
		return disk.Device{Path: path, Devno: devno, Transport: "usb", Type: "disk", Children: children}
	}
	mapper := disk.Device{Type: "crypt", Path: "/dev/mapper/root", Devno: "253:0", Fstype: "exfat"}
	target := usb("/dev/sda", "8:0", part("/dev/sda1", "8:1", "vfat"), part("/dev/sda2", "8:2", "crypto_LUKS", mapper))
	alias := usb("/dev/disk/by-id/target", "8:0", part("/dev/disk/by-id/target-part1", "8:1", "vfat"))
	otherPath := usb("/dev/sdf", "8:80", part("/dev/sdf1", "8:81", "vfat"))
	target.WWN, otherPath.WWN = "0x123456", "0x123456"
	stacked := usb("/dev/sdb", "8:16", part("/dev/sdb1", "8:17", "vfat", mapper))
	valid := usb("/dev/sdc", "8:32", part("/dev/sdc1", "8:33", "exfat"))
	live := usb("/dev/sdd", "8:48", part("/dev/sdd1", "8:49", "vfat"), part("/dev/sdd2", "8:50", "iso9660"))
	mounted := usb("/dev/sde", "8:64", part("/dev/sde1", "8:65", "vfat"))
	mounted.Children[0].Mountpoints = []string{"/run/media/mounted"}
	internal := disk.Device{Type: "disk", Path: "/dev/nvme0n1", Devno: "259:0", Children: []disk.Device{part("/dev/nvme0n1p1", "259:1", "vfat")}}
	volatile := disk.Device{Type: "loop", Path: "/dev/loop1", Devno: "7:1", Transport: "usb", UUID: "tmp", Fstype: "vfat"}
	devices := []disk.Device{target, alias, otherPath, stacked, valid, live, mounted, internal, volatile}
	got := usbCandidates(devices, recoveryTarget{target.Selection(), target.Devno})
	if len(got) != 1 || got[0].path != "/dev/sdc1" || got[0].devno != "8:33" || got[0].driveDevno != "8:32" {
		t.Fatalf("unsafe or missing volume: %+v", got)
	}
	for _, refused := range []recoveryTarget{
		{}, {target.Selection(), "8:80"}, {volatile.Selection(), volatile.Devno},
	} {
		if got := usbCandidates(devices, refused); len(got) != 0 {
			t.Fatalf("unknown or virtual install target admits USB export: %+v", got)
		}
	}
}

func TestRecoveryUSBWritesAndReopensExactBytesWithoutReplacing(t *testing.T) {
	path := filepath.Join(t.TempDir(), recoveryFilename)
	var calls []int
	open := func(flags int) (*os.File, error) {
		calls = append(calls, flags)
		return os.OpenFile(path, flags, 0o600)
	}
	flushes := 0
	flush := func() error { flushes++; return nil }
	cleanup := func() { t.Error("unexpected file removal") }
	if created, err := writeAndReadKey(open, testRecoveryKey, flush, cleanup); err != nil || !created {
		t.Fatalf("save returned created=%v, err=%v", created, err)
	}
	if len(calls) != 2 || calls[0]&os.O_EXCL == 0 || calls[1] != os.O_RDONLY || flushes != 1 {
		t.Fatalf("not an exclusive create, sync and separate read-back: %v, %d flushes", calls, flushes)
	}
	if created, err := writeAndReadKey(open, "replacement", flush, cleanup); !errors.Is(err, errUSBExists) || created {
		t.Fatalf("existing file did not prevent a write: created=%v, err=%v", created, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != testRecoveryKey {
		t.Fatal("key file does not contain exactly the key, without separators or newline")
	}
}

func TestRecoveryUSBCreateFailureDoesNotReportAKeyFile(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err, want error
	}{
		{name: "read-only", err: unix.EROFS, want: errUSBWriteProtected},
		{name: "full", err: unix.ENOSPC, want: errUSBFull},
		{name: "permission", err: unix.EACCES, want: errUSBVerify},
		{name: "ambiguous", err: errors.Join(unix.EROFS, unix.ENOSPC), want: errUSBVerify},
		{name: "opaque text", err: errors.New("no space left on device"), want: errUSBVerify},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := func(int) (*os.File, error) {
				return nil, &os.PathError{Op: "open", Path: recoveryFilename, Err: tc.err}
			}
			created, err := writeAndReadKey(open, testRecoveryKey, nil, func() { t.Error("unexpected cleanup") })
			if created || !errors.Is(err, tc.want) {
				t.Fatalf("failed create returned created=%v, err=%v; want false, %v", created, err, tc.want)
			}
		})
	}
}

func TestRecoveryUSBReadBackFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, bytes string
		flushErr    error
		openFail    bool
		want        error
	}{
		{name: "short", bytes: testRecoveryKey[:31], want: errUSBVerify},
		{name: "extra", bytes: testRecoveryKey + "\n", want: errUSBVerify},
		{name: "bad byte", bytes: "v" + testRecoveryKey[1:], want: errUSBVerify},
		{name: "flush permission error", flushErr: os.ErrPermission, want: errUSBVerify},
		{name: "flush read-only", flushErr: unix.EROFS, want: errUSBWriteProtected},
		{name: "flush full", flushErr: unix.ENOSPC, want: errUSBFull},
		{name: "read open error", openFail: true, want: errUSBVerify},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			open := func(flags int) (*os.File, error) {
				if flags != os.O_RDONLY {
					return os.OpenFile(filepath.Join(dir, recoveryFilename), flags, 0o600)
				}
				if tc.openFail {
					return nil, os.ErrNotExist
				}
				copy := filepath.Join(dir, "readback")
				if err := os.WriteFile(copy, []byte(tc.bytes), 0o600); err != nil {
					return nil, err
				}
				return os.Open(copy)
			}
			flush := func() error { return tc.flushErr }
			cleaned := false
			created, err := writeAndReadKey(open, testRecoveryKey, flush, func() { cleaned = true })
			if !errors.Is(err, tc.want) || !created || !cleaned {
				t.Fatalf("failed verification returned created=%v, err=%v, cleaned=%v; want true, %v, true", created, err, cleaned, tc.want)
			}
		})
	}
}
