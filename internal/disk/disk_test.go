package disk

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/frostyard/firn/internal/runner"
)

const lsblkFixture = `{
  "blockdevices": [
    {"path": "/dev/sda", "type": "disk", "size": 500107862016,
     "vendor": "ATA", "model": "System SSD", "serial": "SYSTEM01", "wwn": "0x500-system", "tran": "sata",
     "fstype": null, "label": null,
     "mountpoints": [null],
     "children": [
       {"path": "/dev/sda1", "type": "part", "size": 536870912, "fstype": "vfat", "label": null, "mountpoints": ["/boot/efi"]},
       {"path": "/dev/sda2", "type": "part", "size": 499569000000, "fstype": "ext4", "label": null, "mountpoints": ["/"]}
     ]},
    {"path": "/dev/sdb", "type": "disk", "size": 1000204886016,
     "vendor": "WDC", "model": "WD_BLACK SN850X 2000GB", "serial": "WD-KEEP01", "wwn": "eui.keep01", "tran": "nvme",
     "fstype": null, "label": null,
     "mountpoints": [null],
     "children": [
       {"path": "/dev/sdb1", "type": "part", "size": 1000203000000, "fstype": "linux_raid_member", "label": "backups", "mountpoints": [null]}
     ]},
    {"path": "/dev/sdc", "type": "disk", "size": 256060514304, "fstype": null, "label": null, "mountpoints": [null]},
    {"path": "/dev/sdd", "type": "disk", "size": 16008609792, "fstype": null, "label": null, "mountpoints": [null],
     "children": [{"path": "/dev/sdd1", "type": "part", "fstype": "iso9660", "label": "SNOSI_INSTALLER_20260801120000", "mountpoints": [null]}]},
    {"path": "/dev/loop0", "type": "loop", "size": 4096, "fstype": null, "label": null, "mountpoints": [null]}
  ]
}`

// lsblkDeepFixture holds device trees deeper than one level, the shape
// LUKS produces: disk → part (crypto_LUKS) → crypt → lvm. The refusal
// rules must see every descendant, not just the disk's own children.
const lsblkDeepFixture = `{
  "blockdevices": [
    {"path": "/dev/sde", "type": "disk", "size": 500107862016, "fstype": null, "label": null,
     "mountpoints": [null],
     "children": [
       {"path": "/dev/sde1", "type": "part", "size": 499569000000, "fstype": "crypto_LUKS", "label": null,
        "mountpoints": [null],
        "children": [
          {"path": "/dev/mapper/cryptroot", "type": "crypt", "size": 499560000000, "fstype": "ext4", "label": null, "mountpoints": ["/"]}
        ]}
     ]},
    {"path": "/dev/sdf", "type": "disk", "size": 1000204886016, "fstype": null, "label": null,
     "mountpoints": [null],
     "children": [
       {"path": "/dev/sdf1", "type": "part", "size": 1000203000000, "fstype": "crypto_LUKS", "label": null,
        "mountpoints": [null],
        "children": [
          {"path": "/dev/mapper/vault", "type": "crypt", "size": 1000200000000, "fstype": null, "label": null,
           "mountpoints": [null],
           "children": [
             {"path": "/dev/mapper/vault-data", "type": "lvm", "size": 900000000000, "fstype": "xfs", "label": null, "mountpoints": ["/data"]}
           ]}
        ]}
     ]},
    {"path": "/dev/sdg", "type": "disk", "size": 256060514304, "fstype": null, "label": null,
     "mountpoints": [null],
     "children": [
       {"path": "/dev/sdg1", "type": "part", "size": 256000000000, "fstype": "crypto_LUKS", "label": null, "mountpoints": [null]}
     ]}
  ]
}`

func fakeRunner(t *testing.T, lsblkJSON, rootSource string) *runner.Runner {
	t.Helper()
	return runner.NewFake(
		func(_ context.Context, name string, args ...string) ([]byte, error) {
			switch name {
			case "lsblk":
				return []byte(lsblkJSON), nil
			case "findmnt":
				return []byte(rootSource + "\n"), nil
			}
			return nil, errors.New("unexpected command " + name)
		},
		func(name string) (string, error) { return "/usr/bin/" + name, nil },
	)
}

func TestListReturnsWholeDisksAndLoops(t *testing.T) {
	devices, err := List(context.Background(), fakeRunner(t, lsblkFixture, "/dev/sda2"))
	if err != nil {
		t.Fatal(err)
	}
	// Whole disks plus loop devices (valid E2E targets); partitions
	// never appear as top-level devices.
	if len(devices) != 5 {
		t.Fatalf("got %d devices, want 5", len(devices))
	}
	if _, ok := Find(devices, "/dev/loop0"); !ok {
		t.Error("loop device should be listed as a target candidate")
	}
	wd, ok := Find(devices, "/dev/sdb")
	if !ok {
		t.Fatal("/dev/sdb not found")
	}
	if wd.Vendor != "WDC" || wd.Model != "WD_BLACK SN850X 2000GB" || wd.Serial != "WD-KEEP01" || wd.WWN != "eui.keep01" || wd.Transport != "nvme" {
		t.Errorf("disk identity metadata was not decoded: %+v", wd)
	}
	if got := Labels(wd); len(got) != 1 || got[0] != "backups" {
		t.Errorf("Labels(/dev/sdb) = %v, want [backups]", got)
	}
}

func TestRefusalReasons(t *testing.T) {
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(SwapOpenExclusive(idleOpen))
	devices, err := List(context.Background(), fakeRunner(t, lsblkFixture, "/dev/sda2"))
	if err != nil {
		t.Fatal(err)
	}
	rootDev := "/dev/sda2"

	cases := []struct {
		path    string
		refused bool
	}{
		{"/dev/sda", true},  // running system's own disk (also mounted)
		{"/dev/sdb", true},  // RAID member
		{"/dev/sdc", false}, // clean disk
		{"/dev/sdd", true},  // installer medium label
	}
	for _, tc := range cases {
		dev, ok := Find(devices, tc.path)
		if !ok {
			t.Fatalf("%s not found", tc.path)
		}
		reason := RefusalReason(dev, rootDev)
		if tc.refused && reason == "" {
			t.Errorf("%s: expected refusal", tc.path)
		}
		if !tc.refused && reason != "" {
			t.Errorf("%s: unexpected refusal: %s", tc.path, reason)
		}
	}
}

func TestRefusalReasonReportsSwapNotMount(t *testing.T) {
	dev := Device{Path: "/dev/vdb", Type: "disk", Children: []Device{{
		Path: "/dev/vdb2", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"},
	}}}
	reason := RefusalReason(dev, "")
	if !strings.Contains(reason, "used as swap") || strings.Contains(reason, "unmount") {
		t.Fatalf("RefusalReason = %q; want swap-specific refusal", reason)
	}
}

func TestRefusalReasonIdentifiesEncryptedRootFromMountpoint(t *testing.T) {
	// findmnt's name may not resolve; in that case prefer the mapper's
	// mount at / to the first mounted partition (the ESP).
	dev := Device{Path: "/dev/sda", Type: "disk", Children: []Device{
		{Path: "/dev/sda1", Type: "part", Mountpoints: []string{"/boot/efi"}},
		{Path: "/dev/sda2", Type: "part", Children: []Device{{
			Path: "/dev/mapper/cryptroot", Type: "crypt", Mountpoints: []string{"/sysroot", "/"},
		}}},
	}}
	for _, rootDev := range []string{"", "/dev/root"} {
		if reason := RefusalReason(dev, rootDev); !strings.Contains(reason, "this system is running from") {
			t.Errorf("root source %q: got %q, want running system refusal", rootDev, reason)
		}
	}
}

// The encrypted running root shares no path prefix with its backing
// disk. Identify it by traversing the device tree.
func TestRefusalReasonRefusesMountedGrandchild(t *testing.T) {
	devices, err := List(context.Background(), fakeRunner(t, lsblkDeepFixture, "/dev/mapper/cryptroot"))
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := Find(devices, "/dev/sde")
	if !ok {
		t.Fatal("/dev/sde not found")
	}
	reason := RefusalReason(dev, "/dev/mapper/cryptroot")
	if reason == "" {
		t.Fatal("disk with an encrypted root mounted on a crypt child must be refused")
	}
	if !strings.Contains(reason, "this system is running from") {
		t.Errorf("refusal reason %q does not identify the backing disk", reason)
	}
}

// The walk must be fully recursive, not merely one level deeper: only
// the depth-3 lvm device is mounted here, and nothing above it carries
// a member fstype or a label.
func TestRefusalReasonRefusesMountedGreatGrandchild(t *testing.T) {
	devices, err := List(context.Background(), fakeRunner(t, lsblkDeepFixture, ""))
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := Find(devices, "/dev/sdf")
	if !ok {
		t.Fatal("/dev/sdf not found")
	}
	reason := RefusalReason(dev, "")
	if reason == "" {
		t.Fatal("disk with a mounted depth-3 lvm descendant must be refused")
	}
	if !strings.Contains(reason, "/data") {
		t.Errorf("refusal reason %q does not report the depth-3 mountpoint %q", reason, "/data")
	}
}

// No regression: a locked, unmounted LUKS partition is not a refusal.
// Reinstalling over a previously encrypted disk stays permitted.
func TestRefusalReasonAllowsUnmountedLUKSDisk(t *testing.T) {
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(SwapOpenExclusive(idleOpen))
	devices, err := List(context.Background(), fakeRunner(t, lsblkDeepFixture, ""))
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := Find(devices, "/dev/sdg")
	if !ok {
		t.Fatal("/dev/sdg not found")
	}
	if reason := RefusalReason(dev, ""); reason != "" {
		t.Errorf("unmounted crypto_LUKS partition must not refuse the disk, got %q", reason)
	}
}

func TestRootDevice(t *testing.T) {
	if got := RootDevice(context.Background(), fakeRunner(t, lsblkFixture, "/dev/sda2")); got != "/dev/sda2" {
		t.Errorf("RootDevice = %q", got)
	}
	// Live environments: rootfs/overlay sources are not block devices.
	if got := RootDevice(context.Background(), fakeRunner(t, lsblkFixture, "overlay")); got != "" {
		t.Errorf("RootDevice for overlay = %q, want empty", got)
	}
}

// Captured on dev with util-linux 2.41.5; serial values redacted.
// -I 259 restricted capture to the host's NVMe disks. The production
// command does not filter by major, so it still lists loop devices.
func TestListRequiresTreeAndParsesCapturedLSBLK(t *testing.T) {
	out, err := os.ReadFile("testdata/lsblk-tree.json")
	if err != nil {
		t.Fatal(err)
	}
	r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
		want := []string{"-b", "-J", "--tree", "-o", "PATH,TYPE,SIZE,VENDOR,MODEL,SERIAL,WWN,TRAN,FSTYPE,LABEL,UUID,MAJ:MIN,MOUNTPOINTS"}
		if name != "lsblk" || !slices.Equal(args, want) {
			t.Fatalf("command = %s %v, want lsblk %v", name, args, want)
		}
		return out, nil
	}, nil)
	devices, err := List(t.Context(), r)
	if err != nil || len(devices) != 2 {
		t.Fatalf("List = %+v, %v; want two disks", devices, err)
	}
	dev := devices[0]
	if dev.Path != "/dev/nvme1n1" || len(dev.Children) != 2 || dev.Children[1].Path != "/dev/nvme1n1p2" {
		t.Fatalf("lost partitions in recorded lsblk tree: %+v", dev)
	}
}

func TestRefusalReasonInstallerLabelOnUSBPartition(t *testing.T) {
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(SwapOpenExclusive(idleOpen))
	devices, err := List(t.Context(), fakeRunner(t, lsblkFixture, "overlay"))
	if err != nil {
		t.Fatal(err)
	}
	dev, _ := Find(devices, "/dev/sdd")
	const label = "SNOSI_INSTALLER_20260801120000"
	if dev.Label != "" || !slices.Equal(Labels(dev), []string{label}) {
		t.Fatalf("expected installer label only on the partition: %+v", dev)
	}
	if reason := RefusalReason(dev, ""); !strings.Contains(reason, "installer medium (label "+label+")") {
		t.Fatalf("USB stick offered in a RAM-booted installer: %q", reason)
	}
}

func TestRefusalReasonRootThroughMapperAlias(t *testing.T) {
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(SwapOpenExclusive(idleOpen))
	t.Cleanup(SwapEvalSymlinks(func(path string) (string, error) {
		if path == "/dev/mapper/system-root" {
			return "/dev/dm-0", nil
		}
		return path, nil
	}))
	// Even without mountpoints, the LVM root's alias identifies the
	// whole disk through the logical volume and partition ancestors.
	dev := Device{Path: "/dev/sda", Type: "disk", Children: []Device{{
		Path: "/dev/sda2", Type: "part", Fstype: "LVM2_member", Children: []Device{{Path: "/dev/dm-0", Type: "lvm"}},
	}}}
	if reason := RefusalReason(dev, "/dev/mapper/system-root"); !strings.Contains(reason, "this system is running from") {
		t.Fatalf("LVM root not identified: %q", reason)
	}
}
