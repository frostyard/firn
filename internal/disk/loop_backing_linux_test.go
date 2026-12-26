package disk

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRefusalReasonSeesSeparateLoopTree(t *testing.T) {
	t.Cleanup(SwapOpenExclusive(idleOpen))
	for _, tc := range []struct {
		backing string
		want    bool
	}{
		{"/dev/sdb2", true},
		{"/dev/sdb", true},
		{"/dev/sdb21", false},
		{"/var/tmp/disk.img", false},
	} {
		t.Run(tc.backing, func(t *testing.T) {
			t.Cleanup(SwapLoopBackingFS(fstest.MapFS{
				"loop2/loop/backing_file": {Data: []byte(tc.backing + "\n")},
				"loop3/dev":               {Data: []byte("7:3\n")}, // unconfigured loop
			}))
			// lsblk reports the mount on /dev/loop2 or its partition,
			// never as a child of /dev/sdb. Either shape must refuse sdb.
			mountedLoop := `"mountpoints":["/mnt/recovery"]`
			if tc.backing == "/dev/sdb" {
				mountedLoop = `"children":[{"path":"/dev/loop2p2","type":"part","mountpoints":["/mnt/recovery"]}]`
			}
			fixture := fmt.Sprintf(`{"blockdevices":[
				{"path":"/dev/sdb","type":"disk","children":[{"path":"/dev/sdb2","type":"part"}]},
				{"path":"/dev/loop2","type":"loop",%s}]}`, mountedLoop)
			devs, err := List(t.Context(), fakeRunner(t, fixture, "overlay"))
			if err != nil || len(devs) != 2 {
				t.Fatalf("List = %+v, %v", devs, err)
			}
			reason := RefusalReason(devs[0], "")
			if tc.want && !strings.Contains(reason, tc.backing+" is in use as the backing device for /dev/loop2") {
				t.Fatalf("RefusalReason = %q, want loop backing refusal", reason)
			}
			if !tc.want && reason != "" {
				t.Fatalf("unrelated loop prevents install: %s", reason)
			}
		})
	}
}

func TestPartitionRefusesLoopAttachedAfterPreflight(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wantWrites int
	}{
		{"before first write", 0},
		{"before forced retry", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noSleep(t)
			loops := fstest.MapFS{}
			t.Cleanup(SwapLoopBackingFS(loops))
			attach := func() {
				loops["loop2/loop/backing_file"] = &fstest.MapFile{Data: []byte("/dev/vda7\n")}
			}
			writes := 0
			rec := &recorder{diskPath: "/dev/vda", errFn: func(c call, _ int) error {
				if c.name == "sfdisk" {
					writes++
					if writes > tc.wantWrites {
						t.Fatalf("sfdisk ran on loop-backed target: %v", c.args)
					}
					attach()
					return errors.New("simulated initial sfdisk failure")
				}
				return nil
			}}
			dev, err := partitionTarget(t.Context(), rec.runner(), rec.diskPath)
			if err != nil {
				t.Fatal(err)
			}
			if reason := RefusalReason(dev, ""); reason != "" {
				t.Fatalf("idle disk refused before loop attach: %s", reason)
			}
			if tc.wantWrites == 0 {
				attach()
			}
			layout, err := PartitionSystemdBoot(t.Context(), rec.runner(), rec.diskPath, nil)
			if layout != (Layout{}) || err == nil || !strings.Contains(err.Error(), "/dev/vda7 is in use as the backing device for /dev/loop2") || writes != tc.wantWrites {
				t.Fatalf("PartitionSystemdBoot = %+v, %v, after %d writes; want loop backing refusal and %d writes", layout, err, writes, tc.wantWrites)
			}
		})
	}
}

type unavailableLoopFS struct{}

func (unavailableLoopFS) Open(string) (fs.File, error) { return nil, fs.ErrPermission }

func TestRefusalReasonFailsClosedWhenLoopInventoryUnavailable(t *testing.T) {
	t.Cleanup(SwapOpenExclusive(idleOpen))
	t.Cleanup(SwapLoopBackingFS(unavailableLoopFS{}))
	if reason := RefusalReason(Device{Path: "/dev/sdb", Type: "disk"}, ""); !strings.Contains(reason, "could not check loop backing devices") {
		t.Fatalf("RefusalReason = %q; want unavailable loop inventory refusal", reason)
	}
}

func TestRefusalReasonAllowsIdleFileBackedLoop(t *testing.T) {
	t.Cleanup(SwapOpenExclusive(idleOpen))
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{
		"loop2/loop/backing_file": {Data: []byte("/var/tmp/test.img\n")},
	}))
	dev := Device{Path: "/dev/loop2", Type: "loop", Children: []Device{{Path: "/dev/loop2p1", Type: "part"}}}
	if reason := RefusalReason(dev, ""); reason != "" {
		t.Fatalf("idle file-backed loop refused: %s", reason)
	}
}
