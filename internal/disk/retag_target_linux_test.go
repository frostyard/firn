package disk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCaptureRetagTargetRejectsMissingAndRegularFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-device")
	ctx := context.Background()
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := CaptureRetagTarget(ctx, path); err == nil ||
			!strings.Contains(err.Error(), "changed or could not be verified") {
			t.Errorf("regular file exists=%v: expected refusal, got %v", exists, err)
		}
	}
}

// fakeDiskSequenceFile models just the operations on the opened descriptor;
// these tests don't need a device node or any block access.
type fakeDiskSequenceFile struct {
	mode    os.FileMode
	statErr error
	closed  bool
}

func (f *fakeDiskSequenceFile) Stat() (os.FileInfo, error) {
	if f.statErr != nil {
		return nil, f.statErr
	}
	return diskSequenceInfo{mode: f.mode}, nil
}

func (f *fakeDiskSequenceFile) Fd() uintptr { return 123 }

func (f *fakeDiskSequenceFile) Close() error {
	f.closed = true
	return nil
}

type diskSequenceInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (i diskSequenceInfo) Mode() os.FileMode { return i.mode }

func TestDiskSequenceFromOpenDevice(t *testing.T) {
	const path = "/dev/disk-fixture"
	const sequence = 1<<33 + 17 // BLKGETDISKSEQ returns a 64-bit value.
	for _, tc := range []struct {
		name      string
		mode      os.FileMode
		statErr   error
		ioctlErr  syscall.Errno
		wantIOCTL bool
	}{
		{name: "block-device", mode: os.ModeDevice, wantIOCTL: true},
		{name: "ioctl-unsupported", mode: os.ModeDevice, ioctlErr: syscall.ENOTTY, wantIOCTL: true},
		{name: "stat-failed", statErr: os.ErrPermission},
		{name: "character-device", mode: os.ModeDevice | os.ModeCharDevice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := &fakeDiskSequenceFile{mode: tc.mode, statErr: tc.statErr}
			calls := 0
			got, err := diskSequenceFrom(path, func(name string) (diskSequenceFile, error) {
				if name != path {
					t.Errorf("opened %q, want %q", name, path)
				}
				return file, nil
			}, func(fd uintptr, seq *uint64) syscall.Errno {
				calls++
				if fd != file.Fd() || file.closed {
					t.Errorf("ioctl didn't use the live opened descriptor: fd=%d closed=%v", fd, file.closed)
				}
				*seq = sequence
				return tc.ioctlErr
			})
			if !file.closed || calls > 1 || (calls == 1) != tc.wantIOCTL {
				t.Errorf("ioctl calls = %d, want called=%v; closed=%v, want true", calls, tc.wantIOCTL, file.closed)
			}
			switch {
			case tc.statErr != nil:
				if got != 0 || !errors.Is(err, tc.statErr) {
					t.Errorf("got (%d, %v), want (0, %v)", got, err, tc.statErr)
				}
			case tc.ioctlErr != 0:
				if got != 0 || !errors.Is(err, tc.ioctlErr) {
					t.Errorf("got (%d, %v), want (0, %v)", got, err, tc.ioctlErr)
				}
			case !tc.wantIOCTL:
				if got != 0 || err == nil || !strings.Contains(err.Error(), "not a block device") {
					t.Errorf("got (%d, %v), want character device refusal", got, err)
				}
			default:
				if got != sequence || err != nil {
					t.Errorf("got (%d, %v), want (%d, nil)", got, err, sequence)
				}
			}
		})
	}
}

func TestDiskSequenceIOCTLRejectsRegularFile(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "regular-file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var sequence uint64
	if errno := getDiskSequence(file.Fd(), &sequence); errno != syscall.ENOTTY {
		t.Errorf("BLKGETDISKSEQ on a regular file returned %v, want ENOTTY", errno)
	}
}

func TestSetPartitionTypeAtWriteBoundary(t *testing.T) {
	const path = "/dev/disk-fixture"
	const original = 41
	writeErr := errors.New("sfdisk: unable to re-read partition table")
	for _, tc := range []struct {
		name      string
		sequence  uint64
		probeErr  error
		writeErr  error
		cancelAt  string
		wantErr   error
		wantWrite bool
	}{
		{name: "stable", sequence: original, wantWrite: true},
		{name: "replaced", sequence: original + 1, wantErr: ErrRetagDiskUnverified},
		{name: "zero-sequence", wantErr: ErrRetagDiskUnverified},
		{name: "disappeared", probeErr: os.ErrNotExist, wantErr: ErrRetagDiskUnverified},
		{name: "canceled-before-check", cancelAt: "before-check", wantErr: context.Canceled},
		{name: "canceled-during-check", cancelAt: "probe", probeErr: os.ErrPermission, wantErr: context.Canceled},
		{name: "sfdisk-failed", sequence: original, writeErr: writeErr, wantErr: writeErr, wantWrite: true},
		{name: "sfdisk-canceled", sequence: original, writeErr: writeErr, cancelAt: "write", wantErr: context.Canceled, wantWrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probes := 0
			t.Cleanup(SwapReadDiskSequence(func(name string) (uint64, error) {
				if name != path {
					t.Errorf("probing %q, want %q", name, path)
				}
				probes++
				if probes == 1 {
					return original, nil
				}
				if tc.cancelAt == "probe" {
					cancel()
				}
				return tc.sequence, tc.probeErr
			}))
			target, err := CaptureRetagTarget(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			wantProbes := 2
			if tc.cancelAt == "before-check" {
				cancel()
				wantProbes = 1
			}
			rec := &recorder{errFn: func(c call, _ int) error {
				if c.name == "sfdisk" {
					if probes != 2 {
						t.Errorf("sfdisk ran after %d probes, want 2", probes)
					}
					if tc.cancelAt == "write" {
						cancel()
					}
					return tc.writeErr
				}
				return nil
			}}
			err = SetPartitionType(ctx, rec.runner(), target, 2, LinuxRootX8664GUID)
			if !errors.Is(err, tc.wantErr) || probes != wantProbes {
				t.Errorf("got error=%v, probes=%d; want error=%v, probes=%d", err, probes, tc.wantErr, wantProbes)
			}
			wantCalls := 0
			if tc.wantWrite {
				wantCalls++
				assertCall(t, rec, 0, "sfdisk", "--part-type", path, "2", LinuxRootX8664GUID)
				if tc.wantErr == nil {
					wantCalls++
					assertCall(t, rec, 1, "udevadm", "settle")
				}
			}
			if len(rec.calls) != wantCalls {
				t.Errorf("got %v, want %d calls", rec.calls, wantCalls)
			}
		})
	}
}
