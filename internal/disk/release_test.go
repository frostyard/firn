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
	assertActions(t, plan, []string{"mdadm --stop -- /dev/md127"})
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
		if name != "pvs" || !slices.Equal(args, []string{"--readonly", "--reportformat", "json", "-o", "pv_name,vg_name,vg_uuid"}) {
			t.Fatalf("unexpected command %s %v", name, args)
		}
		return []byte(`{"report":[{"pv":[{"pv_name":"/dev/vdb1","vg_name":"old","vg_uuid":"vg-AAAA"},{"pv_name":"/dev/vdc1","vg_name":"old","vg_uuid":"vg-AAAA"}]}]}`), nil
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
			err := Release(ctx, r, ReleasePlan{actions: []releaseAction{a, b}}, func() (ReleasePlan, error) {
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
