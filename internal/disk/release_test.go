package disk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	"github.com/frostyard/firn/internal/runner"
)

func releaseFixture(t *testing.T, mounts string, sys fstest.MapFS) {
	t.Helper()
	oldSys, oldMount := releaseSys, releaseMountinfo
	releaseSys = sys
	releaseMountinfo = func() ([]byte, error) { return []byte(mounts), nil }
	t.Cleanup(func() { releaseSys, releaseMountinfo = oldSys, oldMount })
	t.Cleanup(SwapLoopBackingFS(fstest.MapFS{}))
	t.Cleanup(SwapOpenExclusive(idleOpen))
}

func tools(t *testing.T, missing ...string) *runner.Runner {
	t.Helper()
	return runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
		t.Fatalf("planning invoked %s %v", name, args)
		return nil, nil
	}, func(name string) (string, error) {
		if slices.Contains(missing, name) {
			return "", os.ErrNotExist
		}
		return "/bin/" + name, nil
	})
}

func TestPlanMountSwapAndLockedLUKS(t *testing.T) {
	releaseFixture(t, `32 23 253:1 / /mnt/old rw - ext4 /dev/dm-1 rw
33 32 253:1 /nested /mnt/old/nested rw - ext4 /dev/dm-1 rw`, fstest.MapFS{
		"dev/block/253:1/dm/uuid": {Data: []byte("CRYPT-LUKS2-abcdef-old\n")},
		"dev/block/253:1/dm/name": {Data: []byte("old\n")},
	})
	crypt := Device{Path: "/dev/dm-1", Type: "crypt", Devno: "253:1", Fstype: "ext4", Mountpoints: []string{"/mnt/old", "/mnt/old/nested"}}
	d := Device{Path: "/dev/vdb", Type: "disk", Children: []Device{
		{Path: "/dev/vdb1", Type: "part", Fstype: "crypto_LUKS", Children: []Device{crypt}},
		{Path: "/dev/vdb2", Type: "part", Fstype: "swap", Mountpoints: []string{"[SWAP]"}},
		{Path: "/dev/vdb3", Type: "part", Fstype: "crypto_LUKS"}, // no mapping to close
	}}
	t.Cleanup(SwapOpenExclusive(func(string) (io.Closer, error) { return nil, syscall.EBUSY }))
	p, err := PlanRelease(t.Context(), tools(t), []Device{d}, d, "")
	if err != nil || !p.NeedsConsent() {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	assertActions(t, p, []string{
		"umount --internal-only --no-canonicalize -- /mnt/old/nested",
		"umount --internal-only --no-canonicalize -- /mnt/old",
		"swapoff -- /dev/vdb2", "cryptsetup close -- old",
	})
	if _, err := PlanRelease(t.Context(), tools(t, "cryptsetup"), []Device{d}, d, ""); err == nil || !strings.Contains(err.Error(), "tool cryptsetup is missing") {
		t.Fatalf("want missing tool refusal, got %v", err)
	}
}

func assertActions(t *testing.T, p ReleasePlan, want []string) {
	t.Helper()
	var got []string
	for _, a := range p.actions {
		got = append(got, a.tool+" "+strings.Join(a.argv(), " "))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
}

func TestPlanSharedRAIDAndIdleMembers(t *testing.T) {
	releaseFixture(t, "", fstest.MapFS{
		"dev/block/9:127/slaves/vdb1/dev": {Data: []byte("8:17\n")},
		"dev/block/9:127/slaves/vdc1/dev": {Data: []byte("8:33\n")},
	})
	md := Device{Path: "/dev/md127", Type: "raid1", Devno: "9:127"}
	member := Device{Path: "/dev/vdb1", Type: "part", Devno: "8:17", Fstype: "linux_raid_member", Label: "old:0", UUID: "raid-uuid", Children: []Device{md}}
	d := Device{Path: "/dev/vdb", Type: "disk", Children: []Device{member}}
	member.Path, member.Devno = "/dev/vdc1", "8:33"
	other := Device{Path: "/dev/vdc", Type: "disk", Children: []Device{member}}
	plan, err := PlanRelease(t.Context(), tools(t), []Device{d, other}, d, "")
	if err != nil || !strings.Contains(plan.Description(), "Other disks affected: /dev/vdc") {
		t.Fatalf("shared array plan = %q, %v", plan.Description(), err)
	}
	assertActions(t, plan, []string{"mdadm --stop /dev/md127"})
	if _, err := PlanRelease(t.Context(), tools(t, "mdadm"), []Device{d, other}, d, ""); err == nil || !strings.Contains(err.Error(), "installer tool mdadm is missing") {
		t.Fatalf("active md without mdadm = %v", err)
	}
	if _, err := PlanRelease(t.Context(), tools(t), []Device{d}, d, ""); err == nil || !strings.Contains(err.Error(), "all members") {
		t.Fatalf("unverified array members = %v", err)
	}
	d.Children[0].Children, other.Children[0].Children = nil, nil
	plan, err = PlanRelease(t.Context(), tools(t, "mdadm"), []Device{d, other}, d, "")
	if err != nil || !plan.NeedsConsent() || !strings.Contains(plan.Description(), "RAID member") || !strings.Contains(plan.Description(), "Other disks affected: /dev/vdc") {
		t.Fatalf("idle member plan = %q, %v", plan.Description(), err)
	}
	assertActions(t, plan, nil)
}

func TestPlanLVMVolumesNotOnTargetAndMissingTools(t *testing.T) {
	releaseFixture(t, "32 23 253:1 / /mnt/old rw - ext4 /dev/dm-1 rw", fstest.MapFS{
		"dev/block/253:1/dm/uuid": {Data: []byte("LVM-vgAAAAlvBBBB\n")},
	})
	pv := Device{Path: "/dev/vdb1", Type: "part", Fstype: "LVM2_member"}
	d := Device{Path: "/dev/vdb", Type: "disk", Children: []Device{pv}}
	other := Device{Path: "/dev/vdc", Type: "disk", Children: []Device{{Path: "/dev/vdc1", Type: "part", Fstype: "LVM2_member", Children: []Device{
		{Path: "/dev/dm-1", Type: "lvm", Devno: "253:1", Fstype: "ext4", Mountpoints: []string{"/mnt/old"}},
	}}}}
	r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "pvs" || !slices.Equal(args, []string{"--readonly", "--reportformat", "json", "-o", "pv_name,pv_uuid,vg_name,vg_uuid"}) {
			t.Fatalf("unexpected command %s %v", name, args)
		}
		return []byte(`{"report":[{"pv":[{"pv_name":"/dev/vdb1","pv_uuid":"pv-ONE","vg_name":"old","vg_uuid":"vg-AAAA"},{"pv_name":"/dev/vdc1","pv_uuid":"pv-TWO","vg_name":"old","vg_uuid":"vg-AAAA"}]}]}`), nil
	}, func(name string) (string, error) { return name, nil })
	plan, err := PlanRelease(t.Context(), r, []Device{d, other}, d, "")
	if err != nil || !strings.Contains(plan.Description(), `LVM volume group "old"`) || !strings.Contains(plan.Description(), "Other disks affected: /dev/vdc") {
		t.Fatalf("shared LVM plan = %q, %v", plan.Description(), err)
	}
	assertActions(t, plan, []string{"umount --internal-only --no-canonicalize -- /mnt/old", "vgchange --activate n --select vg_uuid=vg-AAAA"})
	if _, err := PlanRelease(t.Context(), r, []Device{d, other}, d, "/dev/dm-1"); err == nil || !strings.Contains(err.Error(), "system is running from") {
		t.Fatalf("shared VG with root alias = %v", err)
	}
	plan, err = PlanRelease(t.Context(), tools(t, "pvs"), []Device{d}, d, "")
	if err != nil || !plan.NeedsConsent() || !strings.Contains(plan.Description(), "lvm2 is not available") {
		t.Fatalf("idle PV without tools = %q, %v", plan.Description(), err)
	}
	assertActions(t, plan, nil)
	if _, err := PlanRelease(t.Context(), tools(t, "pvs"), []Device{other}, other, ""); err == nil || !strings.Contains(err.Error(), "active LVM") {
		t.Fatalf("active LVM without tools = %v", err)
	}
}

func TestPlanReleaseRefusesProtectedAndUnverifiedStorage(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		dev        Device
	}{
		{"root", "system is running from", Device{Type: "crypt", Mountpoints: []string{"/"}}},
		{"installer", "installer medium", Device{Type: "part", Label: "SNOSI_INSTALLER_TEST", Mountpoints: []string{"/mnt/media"}}},
		{"zfs", "Export the pool", Device{Type: "part", Fstype: "zfs_member"}},
		{"unknown mapper", "unsupported holder", Device{Type: "dm"}},
		{"changed mount", "stacked or changed mount", Device{Type: "part", Devno: "8:17", Mountpoints: []string{"/mnt/old"}}},
		{"unverified btrfs", "unverified or multiple devices", Device{Type: "part", Fstype: "btrfs", Mountpoints: []string{"/mnt/old"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			releaseFixture(t, "32 23 8:33 / /mnt/old rw - ext4 /dev/vdc1 rw", fstest.MapFS{})
			tc.dev.Path = "/dev/vdb1"
			d := Device{Path: "/dev/vdb", Type: "disk", Children: []Device{tc.dev}}
			if _, err := PlanRelease(t.Context(), tools(t), []Device{d}, d, ""); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("PlanRelease = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestReleaseStopsOnFailureChangeAndCancel(t *testing.T) {
	a, b := releaseAction{"swapoff", "/dev/vdb1", "turn off first swap", "1"}, releaseAction{"swapoff", "/dev/vdb2", "turn off second swap", "2"}
	for _, tc := range []struct {
		name         string
		plans        []ReleasePlan
		want         []string
		fail, cancel bool
		wantErr      error
	}{
		{name: "success", plans: []ReleasePlan{{actions: []releaseAction{a, b}}, {actions: []releaseAction{b}}, {idle: true}}, want: []string{a.operand, b.operand}},
		{name: "half release", plans: []ReleasePlan{{actions: []releaseAction{a, b}}, {actions: []releaseAction{b}}}, want: []string{a.operand, b.operand}, fail: true, wantErr: ErrReleaseBlocked},
		{name: "cancel", plans: []ReleasePlan{{actions: []releaseAction{a, b}}}, cancel: true, wantErr: context.Canceled},
		{name: "changed before execution", plans: []ReleasePlan{{actions: []releaseAction{a}}}, wantErr: ErrReleaseChanged},
		{name: "new holder", plans: []ReleasePlan{{actions: []releaseAction{a, b}}, {actions: []releaseAction{{"swapoff", "/dev/vdb3", "not confirmed", "3"}}}}, want: []string{a.operand}, wantErr: ErrReleaseChanged},
		{name: "holder persisted", plans: []ReleasePlan{{actions: []releaseAction{a, b}}, {actions: []releaseAction{a, b}}}, want: []string{a.operand}, wantErr: ErrReleaseBlocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
				switch name {
				case "swapoff":
					got = append(got, args[1])
					if tc.fail && args[1] == b.operand {
						return nil, fmt.Errorf("pinned swap")
					}
				case "udevadm":
				default:
					t.Fatalf("unexpected command %s %v", name, args)
				}
				return nil, nil
			}, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := release(ctx, r, ReleasePlan{actions: []releaseAction{a, b}}, func(_ lvmWatch) (ReleasePlan, error) {
				if len(tc.plans) == 0 {
					t.Fatal("unexpected scan")
				}
				plan := tc.plans[0]
				tc.plans = tc.plans[1:]
				return plan, nil
			}, func(string) error {
				if tc.cancel {
					cancel()
				}
				return nil
			})
			if !errors.Is(err, tc.wantErr) || !slices.Equal(got, tc.want) {
				t.Fatalf("release = %v, actions %v; want %v and %v", err, got, tc.wantErr, tc.want)
			}
		})
	}
}

// A whole VG must be closed before any of its PVs, but only after the
// holders above all its LVs. The first PV's subtree ends before lsblk's
// traversal reaches the second LV in each of these layouts.
func TestPlanClosesVGAboveAllItsBackingDevices(t *testing.T) {
	for _, topology := range []string{"two LUKS partitions", "LUKS across disks", "RAID and plain partition"} {
		t.Run(topology, func(t *testing.T) {
			sys := fstest.MapFS{
				"dev/block/253:1/dm/uuid":         {Data: []byte("LVM-vgAAAAlvONE")},
				"dev/block/253:2/dm/uuid":         {Data: []byte("LVM-vgAAAAlvTWO")},
				"dev/block/253:3/dm/uuid":         {Data: []byte("CRYPT-LUKS2-id-pv1")},
				"dev/block/253:3/dm/name":         {Data: []byte("pv1")},
				"dev/block/253:4/dm/uuid":         {Data: []byte("CRYPT-LUKS2-id-pv2")},
				"dev/block/253:4/dm/name":         {Data: []byte("pv2")},
				"dev/block/253:5/dm/uuid":         {Data: []byte("CRYPT-LUKS2-id-above-lv")},
				"dev/block/253:5/dm/name":         {Data: []byte("above-lv")},
				"dev/block/9:127/slaves/vdb1/dev": {Data: []byte("8:17")},
				"dev/block/9:127/slaves/vdc1/dev": {Data: []byte("8:33")},
			}
			releaseFixture(t, "", sys)
			upper := Device{Path: "/dev/mapper/above-lv", Type: "crypt", Devno: "253:5"}
			lv1 := Device{Path: "/dev/mapper/test-lv1", Type: "lvm", Devno: "253:1"}
			lv2 := Device{Path: "/dev/mapper/test-lv2", Type: "lvm", Devno: "253:2", Children: []Device{upper}}
			pv1 := Device{Path: "/dev/mapper/pv1", Type: "crypt", Devno: "253:3", Fstype: "LVM2_member", Children: []Device{lv1}}
			pv2 := Device{Path: "/dev/mapper/pv2", Type: "crypt", Devno: "253:4", Fstype: "LVM2_member", Children: []Device{lv2}}
			part1 := Device{Path: "/dev/vdb1", Type: "part", Devno: "8:17", Children: []Device{pv1}}
			part2 := Device{Path: "/dev/vdb2", Type: "part", Devno: "8:18", Children: []Device{pv2}}
			target := Device{Path: "/dev/vdb", Type: "disk", Children: []Device{part1, part2}}
			peer := Device{Path: "/dev/vdc", Type: "disk"}
			want := []string{"cryptsetup close -- above-lv", "vgchange --activate n --select vg_uuid=vg-AAAA"}
			switch topology {
			case "two LUKS partitions":
				want = append(want, "cryptsetup close -- pv1", "cryptsetup close -- pv2")
			case "LUKS across disks":
				part2.Path, part2.Devno = "/dev/vdc1", "8:33"
				target.Children, peer.Children = []Device{part1}, []Device{part2}
				want = append(want, "cryptsetup close -- pv1") // peer mapping stays open
			case "RAID and plain partition":
				pv1.Path, pv1.Type, pv1.Devno = "/dev/md127", "raid1", "9:127"
				pv2.Path, pv2.Type, pv2.Devno = part2.Path, "part", part2.Devno
				part1.Children[0], target.Children[1] = pv1, pv2
				part1.Path, part1.Devno = "/dev/vdc1", "8:33"
				peer.Children = []Device{part1}
				want = append(want, "mdadm --stop /dev/md127")
			}
			r := runner.NewFake(func(_ context.Context, name string, _ ...string) ([]byte, error) {
				if name != "pvs" {
					t.Fatalf("unexpected command: %s", name)
				}
				return fmt.Appendf(nil, `{"report":[{"pv":[{"pv_name":%q,"pv_uuid":"pv-ONE","vg_name":"test","vg_uuid":"vg-AAAA"},{"pv_name":%q,"pv_uuid":"pv-TWO","vg_name":"test","vg_uuid":"vg-AAAA"}]}]}`, pv1.Path, pv2.Path), nil
			}, func(name string) (string, error) { return name, nil })
			p, err := PlanRelease(t.Context(), r, []Device{target, peer}, target, "")
			if err != nil {
				t.Fatal(err)
			}
			assertActions(t, p, want)
		})
	}
}

func TestReleaseReprobesAfterRemovingAnEncryptedPV(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mappings  int
		inactive  bool
		peerPV    bool
		failClose int // one-based; zero means no command failure
		change    string
	}{
		{name: "complete active release", mappings: 2},
		{name: "VG reactivates", mappings: 2, change: "reactivate"},
		{name: "retry with one mapping left", mappings: 2, failClose: 2},
		{name: "retry with two mappings left", mappings: 3, failClose: 2},
		{name: "retry with three mappings left", mappings: 4, failClose: 2},
		{name: "retry after the first close fails", mappings: 2, failClose: 1},
		{name: "inactive from the start", mappings: 3, inactive: true},
		{name: "different PV went missing too", mappings: 3, inactive: true, change: "lose PV"},
		{name: "PV swapped at same path", mappings: 3, inactive: true, change: "replace PV"},
		{name: "missing PV record removed", mappings: 3, inactive: true, change: "remove PV record"},
		{name: "different missing PV substituted", mappings: 3, inactive: true, change: "replace missing PV"},
		{name: "peer remains connected", mappings: 1, inactive: true, peerPV: true},
		{name: "peer replaced after last target PV closed", mappings: 1, inactive: true, peerPV: true, change: "replace peer"},
		{name: "closed PV reappears in a different VG", mappings: 1, inactive: true, change: "move PV"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const missing = "[unknown]"
			sys := fstest.MapFS{"dev/block/253:1/dm/uuid": {Data: []byte("LVM-vgAAAAlvONE")}}
			lv := Device{Path: "/dev/mapper/test-lv1", Type: "lvm", Devno: "253:1"}
			d := Device{Path: "/dev/vdb", Type: "disk"}
			peer := Device{Path: "/dev/vdc", Type: "disk"}
			var closeNames []string
			paths := make([]string, tc.mappings)
			for i := range paths {
				name, devno := fmt.Sprintf("pv%d", i+1), fmt.Sprintf("253:%d", i+2)
				paths[i] = "/dev/mapper/" + name
				closeNames = append(closeNames, name)
				sys["dev/block/"+devno+"/dm/uuid"] = &fstest.MapFile{Data: []byte("CRYPT-LUKS2-id-" + name)}
				sys["dev/block/"+devno+"/dm/name"] = &fstest.MapFile{Data: []byte(name)}
				mapping := Device{Path: paths[i], Type: "crypt", Devno: devno, Fstype: "LVM2_member"}
				if i == 0 && !tc.inactive {
					mapping.Children = []Device{lv}
				}
				d.Children = append(d.Children, Device{Path: fmt.Sprintf("/dev/vdb%d", i+1), Type: "part", Children: []Device{mapping}})
			}
			if tc.peerPV {
				peer.Fstype = "LVM2_member"
			}
			releaseFixture(t, "", sys)
			var calls []string
			failClose := tc.failClose
			unknownPath := missing
			r := runner.NewFake(func(_ context.Context, name string, args ...string) ([]byte, error) {
				switch name {
				case "pvs":
					appendPV := func(rows []string, path, id string) []string {
						return append(rows, fmt.Sprintf(`{"pv_name":%q,"pv_uuid":%q,"vg_name":"test","vg_uuid":"vg-AAAA"}`, path, id))
					}
					var rows []string
					visible := peer.Fstype != ""
					for i, path := range paths {
						id := fmt.Sprintf("pv-ID%d", i+1)
						if len(d.Children[i].Children) == 0 {
							if tc.change == "remove PV record" {
								continue
							}
							path = unknownPath
							if tc.change == "replace missing PV" {
								id = "pv-OTHER"
							}
						} else {
							visible = true
							if i == 1 && len(calls) > 0 && tc.change == "replace PV" {
								id = "pv-OTHER"
							}
						}
						rows = appendPV(rows, path, id)
					}
					if peer.Fstype != "" {
						id := "pv-PEER"
						if len(calls) > 0 && tc.change == "replace peer" {
							id = "pv-OTHER"
						}
						rows = appendPV(rows, peer.Path, id)
					}
					if !visible {
						rows = nil // no surviving PV can describe this group
						if tc.change == "move PV" {
							rows = []string{`{"pv_name":"/dev/vdc","pv_uuid":"pv-ID1","vg_name":"other","vg_uuid":"vg-BBBB"}`}
						}
					}
					return fmt.Appendf(nil, `{"report":[{"pv":[%s]}]}`, strings.Join(rows, ",")), nil
				case "vgchange":
					calls = append(calls, name)
					d.Children[0].Children[0].Children = nil
					if tc.change == "reactivate" {
						peer.Children = []Device{lv}
					}
				case "cryptsetup":
					i := slices.Index(closeNames, args[2])
					if i < 0 {
						t.Fatalf("unknown mapping: %v", args)
					}
					calls = append(calls, args[2])
					if i+1 == failClose {
						return nil, errors.New("mapping is pinned")
					}
					d.Children[i].Children = nil
					if tc.change == "lose PV" {
						d.Children[1].Children = nil
					}
				case "udevadm":
				default:
					t.Fatalf("unexpected command: %s %v", name, args)
				}
				return nil, nil
			}, func(name string) (string, error) { return name, nil })
			inventory := func() ([]Device, Device, string, error) { return []Device{d, peer}, d, "", nil }
			plan := func() (ReleasePlan, error) { return PlanRelease(t.Context(), r, []Device{d, peer}, d, "") }
			p, err := plan()
			if err != nil {
				t.Fatal(err)
			}
			announce := func(string) error { return nil }
			err = Release(t.Context(), r, p, inventory, announce)
			switch {
			case tc.change == "reactivate":
				if !errors.Is(err, ErrReleaseBlocked) || !slices.Equal(calls, []string{"vgchange"}) {
					t.Fatalf("release continued after reactivation: %v (%v)", err, calls)
				}
			case tc.change == "lose PV" || tc.change == "remove PV record":
				// A disappearance isn't new authorization. In both cases
				// any still-present mapping remains eligible for release.
				want := closeNames
				if tc.change == "lose PV" {
					want = []string{"pv1", "pv3"}
				}
				if err != nil || !slices.Equal(calls, want) {
					t.Fatalf("disappearing storage blocked release: %v (%v), want %v", err, calls, want)
				}
			case tc.change != "":
				if !errors.Is(err, ErrReleaseChanged) || !slices.Equal(calls, closeNames[:1]) {
					t.Fatalf("release did not stop after an unexpected membership change: %v (%v)", err, calls)
				}
			case failClose != 0:
				want := append([]string{"vgchange"}, closeNames[:failClose]...)
				if !errors.Is(err, ErrReleaseBlocked) || !strings.Contains(err.Error(), "mapping is pinned") || !slices.Equal(calls, want) {
					t.Fatalf("did not reach and fail the expected close: %v (%v)", err, calls)
				}
				if failClose > 1 {
					peer.Children = []Device{lv}
					if _, err := plan(); err == nil {
						t.Fatal("planned release of incomplete VG with an active peer LV")
					}
					peer.Children = nil
					unknownPath = "/dev/vdz2"
					if _, err := plan(); err == nil {
						t.Fatal("accepted a named but unverified PV path")
					}
					unknownPath = missing
				}
				fresh, err := plan()
				if err != nil || (failClose > 1 && !strings.Contains(fresh.Details(), "missing physical volume")) {
					t.Fatalf("could not plan a fresh retry: %v (%q)", err, fresh.Details())
				}
				want = closeNames[failClose-1:]
				calls, failClose = nil, 0
				if err := Release(t.Context(), r, fresh, inventory, announce); err != nil || !slices.Equal(calls, want) {
					t.Fatalf("fresh release did not close the remaining mappings: %v (%v), want %v", err, calls, want)
				}
			default:
				want := closeNames
				if !tc.inactive {
					want = append([]string{"vgchange"}, want...)
				}
				if err != nil || !slices.Equal(calls, want) {
					t.Fatalf("release couldn't finish after its own PV removal: %v (%v), want %v", err, calls, want)
				}
			}
		})
	}
}
