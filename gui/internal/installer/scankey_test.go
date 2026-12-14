package installer

import (
	"testing"

	"github.com/frostyard/firn/internal/disk"
)

// The storage page rebuilds its disk list only when scanKey changes, so a
// rescan that changes anything a disk card shows must change the key, or the
// page keeps showing the old disk.
func TestScanKeyChangesWithEveryShownDiskField(t *testing.T) {
	base := func() diskInfo {
		return diskInfo{Device: disk.Device{
			Path: "/dev/vda", Type: "disk", Size: 64 << 30, Vendor: "Acme", Model: "Fast SSD",
			Serial: "S1", WWN: "0x5000c500a1b2c3d4", Transport: "nvme",
			Children: []disk.Device{{Path: "/dev/vda1", Type: "part", Label: "old-root"}},
		}}
	}
	cases := map[string]func(*diskInfo){
		"path":            func(d *diskInfo) { d.Path = "/dev/vdb" },
		"vendor":          func(d *diskInfo) { d.Vendor = "Other" },
		"model":           func(d *diskInfo) { d.Model = "Slow HDD" },
		"size":            func(d *diskInfo) { d.Size = 128 << 30 },
		"transport":       func(d *diskInfo) { d.Transport = "usb" },
		"serial":          func(d *diskInfo) { d.Serial = "S2" },
		"wwn":             func(d *diskInfo) { d.WWN = "0x5000c500ffffffff" },
		"refused":         func(d *diskInfo) { d.refused = "it holds the running system" },
		"partition label": func(d *diskInfo) { d.Children[0].Label = "new-root" },
		"labels removed":  func(d *diskInfo) { d.Children = nil },
		"label added": func(d *diskInfo) {
			d.Children = append(d.Children, disk.Device{Path: "/dev/vda2", Type: "part", Label: "home"})
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			a := &app{disks: []diskInfo{base()}}
			before := a.scanKey()
			d := base()
			change(&d)
			a.disks = []diskInfo{d}
			if a.scanKey() == before {
				t.Fatalf("a rescan that changes the disk's %s leaves scanKey unchanged, so the disk list keeps the old card", name)
			}
		})
	}
}

// A rescan that finds the same disks must not rebuild the list, or each
// rescan would reset the list for nothing.
func TestScanKeyStableForTheSameScan(t *testing.T) {
	scan := func() []diskInfo {
		return []diskInfo{{Device: disk.Device{
			Path: "/dev/vda", Type: "disk", Size: 64 << 30, Model: "Fast SSD",
			Children: []disk.Device{{Path: "/dev/vda1", Type: "part", Label: "root"}},
		}}}
	}
	a := &app{disks: scan()}
	before := a.scanKey()
	a.disks = scan()
	if a.scanKey() != before {
		t.Fatal("scanKey changed for an identical scan")
	}
}
