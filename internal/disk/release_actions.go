package disk

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

func (g *releaseGraph) collectActions(p *ReleasePlan) error {
	var uses, closes []releaseAction
	vgLast := make(map[string]int)
	vgVolumes := make(map[string][]string)
	for i, path := range g.order {
		if vg := g.groups[path]; vg.VGID != "" {
			vgLast[vg.VGID] = i
			vgVolumes[vg.VGID] = append(vgVolumes[vg.VGID], path+" ("+g.nodes[path].Devno+")")
		}
	}
	for i, path := range g.order {
		d := g.nodes[path]
		for _, mp := range d.Mountpoints {
			if mp == "" {
				continue
			}
			a, err := useAction(d, mp)
			if err != nil {
				return err
			}
			uses = append(uses, a)
		}
		a, err := g.closeAction(d, i, vgLast, vgVolumes)
		if err != nil {
			return err
		}
		if a.tool != "" {
			closes = append(closes, a)
		}
	}
	// First unmount nested mounts on the selected storage, never recursively
	// unmount an unrelated filesystem mounted below it. Then turn off raw
	// device swap, and finally close the block storage stack in dependency order.
	slices.SortFunc(uses, func(a, b releaseAction) int {
		if (a.tool == "umount") != (b.tool == "umount") {
			if a.tool == "umount" {
				return -1
			}
			return 1
		}
		if n := strings.Count(b.operand, "/") - strings.Count(a.operand, "/"); n != 0 {
			return n
		}
		return strings.Compare(a.operand, b.operand)
	})
	p.actions = append(slices.Compact(uses), closes...)
	return nil
}

func (g *releaseGraph) closeAction(d Device, i int, vgLast map[string]int, vgVolumes map[string][]string) (releaseAction, error) {
	switch {
	case d.Type == "part", d.Type == "disk", d.Type == "loop":
		return releaseAction{}, nil
	case d.Type == "crypt":
		return cryptAction(d)
	case d.Type == "lvm":
		vg := g.groups[d.Path]
		if vg.VGID == "" {
			return releaseAction{}, fmt.Errorf("cannot identify the volume group for %s; deactivate it first and try again", d.Path)
		}
		if i != vgLast[vg.VGID] {
			return releaseAction{}, nil
		}
		volumes := vgVolumes[vg.VGID]
		slices.Sort(volumes)
		detail := fmt.Sprintf("deactivate LVM volume group %q (UUID %s), including %s", vg.VGName, vg.VGID, strings.Join(volumes, ", "))
		return releaseAction{"vgchange", vg.VGID, detail, strings.Join(volumes, "\x00")}, nil
	case d.Type == "md", strings.HasPrefix(d.Type, "raid"):
		if err := g.verifyArrayParents(d); err != nil {
			return releaseAction{}, err
		}
		return releaseAction{"mdadm", d.Path, "stop RAID array " + describeDevice(d), d.Devno}, nil
	default:
		return releaseAction{}, fmt.Errorf("unsupported holder %s (%s); close it manually and try again", d.Path, d.Type)
	}
}

func cryptAction(d Device) (releaseAction, error) {
	uuid, err := readDM(d, "uuid")
	if err != nil {
		return releaseAction{}, err
	}
	if !strings.HasPrefix(uuid, "CRYPT-LUKS") {
		return releaseAction{}, fmt.Errorf("%s is not a verified LUKS mapping; close it manually and try again", d.Path)
	}
	name, err := readDM(d, "name")
	if err != nil {
		return releaseAction{}, err
	}
	if name == "" || strings.ContainsAny(name, "/\x00\r\n") {
		return releaseAction{}, fmt.Errorf("invalid LUKS mapping name for %s", d.Path)
	}
	return releaseAction{"cryptsetup", name, "close LUKS mapping " + fmt.Sprintf("%q (%s)", name, d.Path), d.Devno + ":" + uuid}, nil
}

func (g *releaseGraph) verifyArrayParents(d Device) error {
	// lsblk trees are filtered to whole disks. Do not stop a shared array
	// if part of its kernel backing graph wasn't visible in that inventory.
	if !strings.Contains(d.Devno, ":") || strings.Trim(d.Devno, "0123456789:") != "" {
		return fmt.Errorf("could not verify device number for RAID array %s", d.Path)
	}
	dir := "dev/block/" + d.Devno + "/slaves"
	slaves, err := fs.ReadDir(releaseSys, dir)
	if err != nil {
		return fmt.Errorf("could not identify members of RAID array %s: %w", d.Path, err)
	}
	var parents []string
	for path, children := range g.edges {
		if slices.Contains(children, d.Path) {
			parents = append(parents, g.nodes[path].Devno)
		}
	}
	if len(slaves) == 0 || len(parents) != len(slaves) {
		return fmt.Errorf("could not verify all members of RAID array %s; stop it manually and try again", d.Path)
	}
	for _, slave := range slaves {
		data, err := fs.ReadFile(releaseSys, dir+"/"+slave.Name()+"/dev")
		if err != nil || !slices.Contains(parents, strings.TrimSpace(string(data))) {
			return fmt.Errorf("could not verify member %s of RAID array %s; stop it manually and try again", slave.Name(), d.Path)
		}
	}
	return nil
}

func useAction(d Device, mp string) (releaseAction, error) {
	if mp == "[SWAP]" {
		return releaseAction{"swapoff", d.Path, "turn off swap on " + d.Path, d.Devno + ":" + d.UUID}, nil
	}
	if !filepath.IsAbs(mp) || filepath.Clean(mp) != mp || strings.ContainsAny(mp, "\x00\r\n") {
		return releaseAction{}, fmt.Errorf("cannot verify mountpoint %q on %s", mp, d.Path)
	}
	for _, critical := range []string{"/", "/usr", "/boot", "/etc", "/var", "/run", "/dev", "/sys", "/proc"} {
		if mp == critical {
			return releaseAction{}, fmt.Errorf("%s is mounted at system path %s; boot into the live installer and try again", d.Path, mp)
		}
	}
	if mp == "/boot/efi" || strings.HasPrefix(mp, "/usr/") || strings.HasPrefix(mp, "/boot/") {
		return releaseAction{}, fmt.Errorf("%s is mounted at system path %s; boot into the live installer and try again", d.Path, mp)
	}
	if d.Fstype == "btrfs" && !btrfsSingleDevice(d) {
		return releaseAction{}, fmt.Errorf("cannot safely release a mounted Btrfs filesystem with unverified or multiple devices (%s); unmount it manually and try again", d.Path)
	}
	id, err := mountIdentity(d, mp)
	if err != nil {
		return releaseAction{}, err
	}
	return releaseAction{"umount", mp, fmt.Sprintf("unmount %q (%s)", mp, d.Path), id}, nil
}

func mountIdentity(d Device, target string) (string, error) {
	data, err := releaseMountinfo()
	if err != nil {
		return "", fmt.Errorf("could not verify mounts: %w", err)
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var id string
	for line := range strings.SplitSeq(string(data), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, source := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(source) < 2 || unescape.Replace(fields[4]) != target {
			continue
		}
		// Btrfs uses an anonymous device number in mountinfo. In that case
		// require a matching block source path and the single-device check.
		matched := d.Devno != "" && fields[2] == d.Devno
		if d.Fstype == "btrfs" {
			canonical, err := CanonicalPath(unescape.Replace(source[1]))
			devPath, devErr := CanonicalPath(d.Path)
			matched = err == nil && devErr == nil && canonical == devPath
		}
		if id != "" || !matched {
			return "", fmt.Errorf("stacked or changed mount at %q; unmount it manually and try again", target)
		}
		id = fields[0] + ":" + fields[2] + ":" + fields[3]
	}
	if id == "" {
		return "", fmt.Errorf("could not verify the mount at %q on %s; rescan and try again", target, d.Path)
	}
	return id, nil
}
