package disk

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/frostyard/firn/internal/runner"
)

var releaseSys = os.DirFS("/sys")
var releaseMountinfo = func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }

// order is post-order (holders before their backing devices). A repeated
// lsblk node, e.g. an md device below two members, is acted on just once.
type releaseGraph struct {
	nodes  map[string]Device
	edges  map[string][]string
	owners map[string]map[string]bool
	seen   map[string]bool
	order  []string
	groups map[string]pvReport // active LV path -> VG
	impact map[string]bool
}

func releaseGraphFor(disks []Device) *releaseGraph {
	g := &releaseGraph{
		nodes: make(map[string]Device), edges: make(map[string][]string), owners: make(map[string]map[string]bool),
		seen: make(map[string]bool), groups: make(map[string]pvReport), impact: make(map[string]bool),
	}
	for _, disk := range disks {
		walk(disk, func(d Device) bool {
			g.nodes[d.Path] = d
			if g.owners[d.Path] == nil {
				g.owners[d.Path] = make(map[string]bool)
			}
			g.owners[d.Path][disk.Path] = true
			for _, child := range d.Children {
				if !slices.Contains(g.edges[d.Path], child.Path) {
					g.edges[d.Path] = append(g.edges[d.Path], child.Path)
				}
			}
			return true
		})
	}
	return g
}

func (g *releaseGraph) include(path string) error {
	if complete, visited := g.seen[path]; visited {
		if !complete {
			return fmt.Errorf("cyclic block device tree at %s", path)
		}
		return nil
	}
	if _, ok := g.nodes[path]; !ok || !devicePath(path) {
		return fmt.Errorf("cannot verify block device %q", path)
	}
	g.seen[path] = false
	for _, child := range g.edges[path] {
		if err := g.include(child); err != nil {
			return err
		}
	}
	g.order = append(g.order, path)
	g.seen[path] = true
	return nil
}

type pvReport struct {
	PVPath string `json:"pv_name"`
	VGName string `json:"vg_name"`
	VGID   string `json:"vg_uuid"`
}

func (g *releaseGraph) includeGroups(ctx context.Context, r *runner.Runner, p *ReleasePlan) error {
	var hasPV, hasLV bool
	for _, path := range g.order {
		d := g.nodes[path]
		hasPV = hasPV || d.Fstype == "LVM2_member"
		hasLV = hasLV || d.Type == "lvm"
	}
	if !hasPV && !hasLV {
		return nil
	}
	_, pvsErr := r.LookPath("pvs")
	if pvsErr != nil {
		if hasLV {
			return fmt.Errorf("active LVM on %s needs lvm2 (pvs and vgchange); deactivate its volume group on a system with LVM and try again", g.order[len(g.order)-1])
		}
		p.members = append(p.members, "LVM physical volume; lvm2 is not available to identify its volume group or other members")
		return nil
	}
	pvs, err := readPVs(ctx, r)
	if err != nil {
		return err
	}
	vgSeen := make(map[string]bool)
	for changed := true; changed; {
		changed = false
		for _, pv := range pvs {
			if !g.seen[g.findPV(pv.PVPath)] || pv.VGID == "" || vgSeen[pv.VGID] {
				continue
			}
			if !validID(pv.VGID) || pv.VGName == "" {
				return fmt.Errorf("could not verify the volume group for %s", pv.PVPath)
			}
			vgSeen[pv.VGID], changed = true, true
			if err := g.includeVG(p, pv, pvs); err != nil {
				return err
			}
		}
	}
	slices.Sort(p.members)
	if hasPV && len(vgSeen) == 0 {
		p.members = append(p.members, "LVM physical volume (no volume group identified)")
	}
	return nil
}

func readPVs(ctx context.Context, r *runner.Runner) ([]pvReport, error) {
	out, err := r.Run(ctx, "pvs", "--readonly", "--reportformat", "json", "-o", "pv_name,vg_name,vg_uuid")
	if err != nil {
		return nil, fmt.Errorf("could not identify LVM volume groups: %w", err)
	}
	var report struct {
		Report []struct {
			PVs []pvReport `json:"pv"`
		} `json:"report"`
	}
	if err := json.Unmarshal(out, &report); err != nil {
		return nil, fmt.Errorf("could not parse LVM physical volumes: %w", err)
	}
	var pvs []pvReport
	for _, block := range report.Report {
		for _, pv := range block.PVs {
			pv.PVPath = strings.TrimSpace(pv.PVPath)
			pvs = append(pvs, pv)
		}
	}
	slices.SortFunc(pvs, func(a, b pvReport) int { return strings.Compare(a.PVPath, b.PVPath) })
	return pvs, nil
}

func (g *releaseGraph) includeVG(p *ReleasePlan, vg pvReport, pvs []pvReport) error {
	var paths []string
	for _, member := range pvs {
		if member.VGID != vg.VGID {
			continue
		}
		path := g.findPV(member.PVPath)
		if len(g.owners[path]) == 0 {
			return fmt.Errorf("cannot verify all disks in LVM volume group %q: member %q is not in the disk inventory", vg.VGName, member.PVPath)
		}
		paths = append(paths, path)
		for owner := range g.owners[path] {
			g.impact[owner] = true
		}
	}
	p.members = append(p.members, fmt.Sprintf("LVM volume group %q (UUID %s): %s", vg.VGName, vg.VGID, strings.Join(paths, ", ")))

	var lvs []string
	for path, d := range g.nodes {
		if d.Type == "lvm" {
			uuid, err := readDM(d, "uuid")
			if err != nil {
				return err // vgchange must not close a volume we couldn't identify
			}
			if strings.HasPrefix(uuid, "LVM-"+strings.ReplaceAll(vg.VGID, "-", "")) {
				lvs = append(lvs, path)
				g.groups[path] = vg
			}
		}
	}
	for _, path := range lvs {
		if len(g.owners[path]) == 0 {
			return fmt.Errorf("could not identify disks backing LVM volume %s", path)
		}
	}
	slices.Sort(lvs)
	for _, path := range lvs {
		if err := g.include(path); err != nil {
			return err
		}
	}
	return nil
}

func (g *releaseGraph) findPV(path string) string {
	if _, ok := g.nodes[path]; ok {
		return path
	}
	canonical, err := CanonicalPath(path)
	if err == nil && devicePath(canonical) {
		for candidate := range g.nodes {
			if resolved, err := CanonicalPath(candidate); err == nil && resolved == canonical {
				return candidate
			}
		}
	}
	return ""
}

func readDM(d Device, key string) (string, error) {
	if !strings.Contains(d.Devno, ":") || strings.Trim(d.Devno, "0123456789:") != "" {
		return "", fmt.Errorf("could not verify device number for %s", d.Path)
	}
	data, err := fs.ReadFile(releaseSys, "dev/block/"+d.Devno+"/dm/"+key)
	if err != nil {
		return "", fmt.Errorf("could not identify storage mapping %s: %w", d.Path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func validID(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-", r)
	}) == -1
}

func (g *releaseGraph) recordImpact(p *ReleasePlan, disks []Device, target Device, root string) error {
	for _, path := range g.order {
		for owner := range g.owners[path] {
			g.impact[owner] = true
		}
		d := g.nodes[path]
		if d.Fstype != "linux_raid_member" {
			continue
		}
		p.members = append(p.members, "Linux RAID member: "+describeDevice(d))
		for other, member := range g.nodes {
			if d.UUID != "" && member.Fstype == d.Fstype && member.UUID == d.UUID {
				for owner := range g.owners[other] {
					g.impact[owner] = true
				}
			}
		}
	}
	for _, d := range disks {
		if d.Path == target.Path || !g.impact[d.Path] {
			continue
		}
		if reason := protectedReason(d, root); reason != "" {
			return fmt.Errorf("the shared storage also uses %s: %s", d.Path, reason)
		}
		p.others = append(p.others, diskImpact{d.Selection(), d.Devno})
	}
	slices.SortFunc(p.others, func(a, b diskImpact) int { return strings.Compare(a.selection.Path, b.selection.Path) })
	return nil
}

func btrfsSingleDevice(d Device) bool {
	if !validID(d.UUID) {
		return false
	}
	devices, err := fs.ReadDir(releaseSys, filepath.Join("fs/btrfs", d.UUID, "devices"))
	return err == nil && len(devices) == 1
}
