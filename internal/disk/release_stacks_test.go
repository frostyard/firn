package disk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/frostyard/firn/internal/runner"
)

func TestReleaseStackRetriesAtEveryClose(t *testing.T) {
	const (
		vg     = "vgchange --activate n --select vg_uuid=vg-AAAA"
		md     = "mdadm --stop /dev/md127"
		local  = "cryptsetup close -- local"
		onRAID = "cryptsetup close -- on-raid"
		second = "cryptsetup close -- second"
	)
	for _, tc := range []struct {
		name                                             string
		array, raidCrypt, localCrypt, active, unassigned bool
		soleLV                                           string // location of the only LV, if the first PV is empty
		want                                             []string
	}{
		{name: "active VG on partitioned RAID", array: true, active: true, want: []string{vg, md}},
		{name: "inactive VG on partitioned RAID", array: true, want: []string{md}},
		{name: "LUKS group plus unassigned PV", localCrypt: true, unassigned: true, want: []string{local}},
		{name: "LUKS on partitioned RAID", array: true, raidCrypt: true, want: []string{onRAID, md}},
		{name: "VG over LUKS, RAID LUKS and plain PV", array: true, raidCrypt: true, localCrypt: true, active: true, unassigned: true,
			want: []string{vg, local, onRAID, md}},
		{name: "empty LUKS PV with sole LV on target", localCrypt: true, active: true, soleLV: "target", want: []string{vg, local, second}},
		{name: "empty LUKS PV with sole LV on peer", localCrypt: true, active: true, soleLV: "peer", want: []string{vg, local}},
		{name: "empty RAID PV with sole LV on target", array: true, active: true, soleLV: "target", want: []string{vg, md, second}},
		{name: "empty RAID PV with sole LV on peer", array: true, active: true, soleLV: "peer", want: []string{vg, md}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Include one run without failure as well as a fresh retry after
			// each command, including failures before anything is closed.
			for failed := -1; failed < len(tc.want); failed++ {
				t.Run(fmt.Sprintf("fail-at-%d", failed), func(t *testing.T) {
					failAt := failed
					sys := fstest.MapFS{}
					target := Device{Path: "/dev/vdb", Devno: "8:16", Type: "disk"}
					peer := Device{Path: "/dev/vdc", Devno: "8:32", Type: "disk"}
					closed := make(map[string]bool)
					closePaths := make(map[string]string)
					var pvs []pvReport
					volume := Device{Path: "/dev/mapper/old-lv", Devno: "253:1", Type: "lvm"}
					if tc.active {
						sys["dev/block/253:1/dm/uuid"] = &fstest.MapFile{Data: []byte("LVM-vgAAAAlvONE")}
						closePaths[vg] = volume.Path
					}
					addPV := func(d *Device, group bool) {
						d.Fstype = "LVM2_member"
						d.UUID = fmt.Sprintf("pv-ID%d", len(pvs)+1)
						row := pvReport{PVPath: d.Path, PVID: d.UUID}
						if group {
							row.VGName, row.VGID = "old", "vg-AAAA"
							if tc.active && tc.soleLV == "" {
								d.Children = append(d.Children, volume)
							}
						}
						pvs = append(pvs, row)
					}
					crypt := func(name, devno, command string) Device {
						path := "/dev/mapper/" + name
						sys["dev/block/"+devno+"/dm/uuid"] = &fstest.MapFile{Data: []byte("CRYPT-LUKS2-UUID-" + name)}
						sys["dev/block/"+devno+"/dm/name"] = &fstest.MapFile{Data: []byte(name)}
						closePaths[command] = path
						return Device{Path: path, Devno: devno, Type: "crypt"}
					}
					if tc.localCrypt {
						mapping := crypt("local", "253:2", local)
						addPV(&mapping, true)
						target.Children = append(target.Children, Device{Path: "/dev/vdb1", Devno: "8:17", Type: "part", Fstype: "crypto_LUKS", Children: []Device{mapping}})
					}
					if tc.array {
						part := Device{Path: "/dev/md127p1", Devno: "259:1", Type: "part"}
						if tc.raidCrypt {
							mapping := crypt("on-raid", "253:3", onRAID)
							mapping.Fstype, mapping.UUID = "ext4", "fs-UUID"
							if tc.active {
								addPV(&mapping, true)
							}
							part.Fstype, part.Children = "crypto_LUKS", []Device{mapping}
						} else {
							addPV(&part, true)
						}
						array := Device{Path: "/dev/md127", Devno: "9:127", Type: "raid1", Children: []Device{part}}
						closePaths[md] = array.Path
						left := Device{Path: "/dev/vdb2", Devno: "8:18", Type: "part", Fstype: "linux_raid_member", UUID: "raid-UUID", Children: []Device{array}}
						right := left
						right.Path, right.Devno = "/dev/vdc1", "8:33"
						target.Children, peer.Children = append(target.Children, left), []Device{right}
						sys["dev/block/9:127/slaves/vdb2/dev"] = &fstest.MapFile{Data: []byte(left.Devno)}
						sys["dev/block/9:127/slaves/vdc1/dev"] = &fstest.MapFile{Data: []byte(right.Devno)}
					}
					if tc.unassigned {
						part := Device{Path: "/dev/vdb3", Devno: "8:19", Type: "part"}
						addPV(&part, false)
						target.Children = append(target.Children, part)
					}
					if tc.soleLV != "" {
						mapping := crypt("second", "253:4", second)
						addPV(&mapping, true)
						mapping.Children = []Device{volume}
						part := Device{Path: "/dev/vdb3", Devno: "8:19", Type: "part", Fstype: "crypto_LUKS", Children: []Device{mapping}}
						if tc.soleLV == "peer" {
							part.Path, part.Devno = "/dev/vdc2", "8:34"
							peer.Children = append(peer.Children, part)
						} else {
							target.Children = append(target.Children, part)
						}
					}
					if tc.active && tc.localCrypt && tc.soleLV == "" {
						part := Device{Path: "/dev/vdb4", Devno: "8:20", Type: "part"}
						addPV(&part, true)
						target.Children = append(target.Children, part)
					}
					releaseFixture(t, "", sys)
					var snapshot func(Device) Device
					snapshot = func(d Device) Device {
						kids := d.Children
						d.Children = nil
						for _, child := range kids {
							if !closed[child.Path] {
								d.Children = append(d.Children, snapshot(child))
							}
						}
						return d
					}
					inventory := func() ([]Device, Device, string, error) {
						current := snapshot(target)
						return []Device{current, snapshot(peer)}, current, "", nil
					}
					var calls []string
					pinned := errors.New("injected holder failure")
					r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
						switch name {
						case "pvs":
							visible := make(map[string]bool)
							disks, _, _, _ := inventory()
							for _, d := range disks {
								walk(d, func(d Device) bool { visible[d.Path] = true; return true })
							}
							var rows []pvReport
							for _, pv := range pvs {
								if !visible[pv.PVPath] {
									if pv.VGID == "" || !slices.ContainsFunc(pvs, func(other pvReport) bool {
										return other.VGID == pv.VGID && visible[other.PVPath]
									}) {
										continue
									}
									pv.PVPath = "[unknown]"
								}
								rows = append(rows, pv)
							}
							return json.Marshal(map[string][]map[string][]pvReport{"report": {{"pv": rows}}})
						case "udevadm":
							return nil, nil
						default:
							command := name + " " + strings.Join(args, " ")
							path, ok := closePaths[command]
							if !ok || closed[path] {
								t.Fatalf("unexpected or repeated action %q", command)
							}
							calls = append(calls, command)
							if len(calls)-1 == failAt {
								return nil, pinned
							}
							closed[path] = true
							return nil, nil
						}
					}, func(name string) (string, error) { return name, nil })
					plan := func(want []string) ReleasePlan {
						disks, d, root, _ := inventory()
						p, err := PlanRelease(t.Context(), r, disks, d, root)
						if err != nil {
							t.Fatal(err)
						}
						assertActions(t, p, want)
						return p
					}
					p := plan(tc.want)
					announce := func(string) error { return nil }
					err := Release(t.Context(), r, p, inventory, announce)
					want := tc.want
					if failAt >= 0 {
						if !errors.Is(err, ErrReleaseBlocked) || !errors.Is(err, pinned) || !slices.Equal(calls, tc.want[:failAt+1]) {
							t.Fatalf("release did not stop at injected failure: %v (%v)", err, calls)
						}
						want = want[failAt:]
						calls, failAt = nil, -1
						err = Release(t.Context(), r, plan(want), inventory, announce)
					}
					if err != nil || !slices.Equal(calls, want) {
						t.Fatalf("release = %v, actions %v; want %v", err, calls, want)
					}
					if tc.soleLV == "peer" && (!closed[volume.Path] || closed[closePaths[second]]) {
						t.Fatal("release must deactivate the peer-only LV without closing its backing mapping")
					}
					if tc.unassigned && !strings.Contains(p.Details(), "unassigned LVM physical volume /dev/vdb3") {
						t.Fatalf("original plan omitted the unassigned PV: %s", p.Details())
					}
				})
			}
		})
	}
}

func TestReleaseRescanOnlyRejectsNewIdentities(t *testing.T) {
	for _, name := range []string{"label changes", "filesystem UUID disappears", "new block device", "reused device path", "new filesystem UUID", "new swap holder", "new RAID peer"} {
		t.Run(name, func(t *testing.T) {
			releaseFixture(t, "", fstest.MapFS{})
			d := Device{Path: "/dev/vdb", Devno: "8:16", Type: "disk", Children: []Device{
				{Path: "/dev/vdb1", Devno: "8:17", Type: "part", Fstype: "swap", UUID: "confirmed-swap", Mountpoints: []string{"[SWAP]"}},
				{Path: "/dev/vdb2", Devno: "8:18", Type: "part", Fstype: "ext4", UUID: "confirmed-filesystem"},
				{Path: "/dev/vdb3", Devno: "8:19", Type: "part", Fstype: "linux_raid_member", UUID: "confirmed-raid"},
			}}
			var peer []Device
			inventory := func() ([]Device, Device, string, error) { return append([]Device{d}, peer...), d, "", nil }
			calls := 0
			r := runner.NewFake(func(_ context.Context, cmd string, args ...string) ([]byte, error) {
				if cmd == "udevadm" {
					return nil, nil
				}
				if cmd != "swapoff" || !slices.Equal(args, []string{"--", "/dev/vdb1"}) || calls != 0 {
					t.Fatalf("unexpected command %s %v", cmd, args)
				}
				calls++
				d.Children[0].Mountpoints = nil
				switch name {
				case "label changes":
					d.Children[1].Label, d.Children[2].Label = "renamed filesystem", "renamed RAID label"
				case "filesystem UUID disappears":
					d.Children[1].UUID = ""
				case "new block device":
					d.Children = append(d.Children, Device{Path: "/dev/vdb4", Devno: "8:20", Type: "part"})
				case "reused device path":
					d.Children[1].Devno = "8:24"
				case "new filesystem UUID":
					d.Children[1].UUID = "new-filesystem"
				case "new swap holder":
					d.Children[1].Mountpoints = []string{"[SWAP]"}
				case "new RAID peer":
					peer = []Device{{Path: "/dev/vdc", Devno: "8:32", Type: "disk", Fstype: "linux_raid_member", UUID: d.Children[2].UUID}}
				}
				return nil, nil
			}, func(name string) (string, error) { return name, nil })
			p, err := PlanRelease(t.Context(), r, []Device{d}, d, "")
			if err != nil {
				t.Fatal(err)
			}
			var want error
			if name != "label changes" && name != "filesystem UUID disappears" {
				want = ErrReleaseChanged
			}
			if err := Release(t.Context(), r, p, inventory, func(string) error { return nil }); !errors.Is(err, want) || calls != 1 {
				t.Fatalf("release = %v after %d closes, want %v after one", err, calls, want)
			}
		})
	}
}
