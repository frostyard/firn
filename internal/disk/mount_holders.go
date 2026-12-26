package disk

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// mountDiagnostics is best-effort: processes can exit or close fds during
// the scan and some proc entries may be unreadable. Do not stat the file
// at the reported path: an unlinked file can still pin the mount (podman
// cleanup has been observed holding db.sql (deleted)).
func mountDiagnostics(procDir, target string) string {
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	const limit = 8
	ids, mounts := mountIDs(procDir, target)
	var holders []string
	pids, _ := os.ReadDir(procDir)
	for _, entry := range pids {
		pid := entry.Name()
		if _, err := strconv.Atoi(pid); err != nil || !entry.IsDir() {
			continue
		}
		proc := filepath.Join(procDir, pid)
		if ref := procMountRef(proc, target, ids); ref != "" {
			comm, _ := os.ReadFile(filepath.Join(proc, "comm"))
			name := strings.TrimSpace(string(comm))
			if name == "" {
				name = "unknown process"
			}
			holders = append(holders, fmt.Sprintf("%q (PID %s, %s)", name, pid, ref))
			if len(holders) == limit {
				break
			}
		}
	}
	return "visible holders: " + listMountDetails(holders, limit) +
		"; remaining mounts: " + listMountDetails(mounts, limit)
}

func listMountDetails(entries []string, limit int) string {
	if len(entries) == 0 {
		return "none found in /proc"
	}
	if len(entries) >= limit {
		return strings.Join(entries[:limit], ", ") + " (limited to first " + strconv.Itoa(limit) + ")"
	}
	return strings.Join(entries, ", ")
}

func mountIDs(procDir, target string) (map[string]bool, []string) {
	data, _ := os.ReadFile(filepath.Join(procDir, "self", "mountinfo"))
	ids := make(map[string]bool)
	var mounts []string
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.SplitSeq(string(data), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, fsFields := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(fsFields) < 2 {
			continue
		}
		mnt := unescape.Replace(fields[4])
		if withinMount(mnt, target) {
			ids[fields[0]] = true
			mounts = append(mounts, fmt.Sprintf("%q (mount ID %s, source %q)", mnt, fields[0], unescape.Replace(fsFields[1])))
		}
	}
	return ids, mounts
}

func procMountRef(proc, target string, ids map[string]bool) string {
	var found string
	fds, _ := os.ReadDir(filepath.Join(proc, "fd"))
	for _, fd := range fds {
		path, err := os.Readlink(filepath.Join(proc, "fd", fd.Name()))
		if err != nil {
			continue
		}
		if !withinMount(strings.TrimSuffix(path, " (deleted)"), target) && !fdOnMount(filepath.Join(proc, "fdinfo", fd.Name()), ids) {
			continue
		}
		ref := fmt.Sprintf("fd %s %q", fd.Name(), path)
		if strings.HasSuffix(path, " (deleted)") {
			return ref
		}
		if found == "" {
			found = ref
		}
	}
	if found != "" {
		return found
	}
	for _, kind := range []string{"cwd", "root", "exe"} {
		if path, err := os.Readlink(filepath.Join(proc, kind)); err == nil && withinMount(strings.TrimSuffix(path, " (deleted)"), target) {
			return fmt.Sprintf("%s %q", kind, path)
		}
	}
	return ""
}

func fdOnMount(info string, ids map[string]bool) bool {
	if len(ids) == 0 {
		return false
	}
	f, err := os.Open(info)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if id, ok := strings.CutPrefix(s.Text(), "mnt_id:"); ok {
			return ids[strings.TrimSpace(id)]
		}
	}
	return false
}

func withinMount(path, target string) bool {
	return path == target || strings.HasPrefix(path, strings.TrimSuffix(target, "/")+"/")
}

// partitionHolders is best-effort: BLKRRPART does not identify the opener.
// Read links only; never open a process's fd or signal the process.
func partitionHolders(procDir string, dev Device) string {
	var paths []string
	walk(dev, func(d Device) bool {
		paths = append(paths, d.Path)
		return true
	})
	pids, _ := os.ReadDir(procDir)
	const limit = 8
	var holders []string
	for _, pid := range pids {
		if _, err := strconv.Atoi(pid.Name()); err != nil || !pid.IsDir() {
			continue
		}
		proc := filepath.Join(procDir, pid.Name())
		for _, path := range paths {
			if ref := procMountRef(proc, path, nil); ref != "" {
				comm, _ := os.ReadFile(filepath.Join(proc, "comm"))
				holders = append(holders, fmt.Sprintf("%q (PID %s, %s)", strings.TrimSpace(string(comm)), pid.Name(), ref))
				break
			}
		}
		if len(holders) == limit {
			break
		}
	}
	return "visible block-device openers: " + listMountDetails(holders, limit)
}
