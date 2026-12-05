package luks

import (
	"os"
	"path/filepath"
	"strings"
)

// Test seams for the final busy-close diagnostic. Tests replace them and
// restore the originals in t.Cleanup, so the tests in this package must stay
// serial: never add t.Parallel to a test that swaps these (or stat in
// luks.go), because a parallel test could read a seam another test installed
// or one that its cleanup already restored.
var (
	evalSymlinks = filepath.EvalSymlinks
	readDir      = os.ReadDir
	readFile     = os.ReadFile
)

func closeDiagnostics(mapper string) (holders, mounts string) {
	mapperPath := MapperPath(mapper)
	dmPath, err := evalSymlinks(mapperPath)
	holders = "unknown"
	if err != nil {
		dmPath = ""
	} else {
		holders = holderNames(filepath.Base(dmPath))
	}
	return holders, matchingMounts(mapperPath, dmPath)
}

func holderNames(device string) string {
	entries, err := readDir(filepath.Join("/sys/block", device, "holders"))
	if err != nil {
		return "unknown"
	}
	if len(entries) == 0 {
		return "none"
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return strings.Join(names, ", ")
}

func matchingMounts(mapperPath, dmPath string) string {
	data, err := readFile("/proc/self/mountinfo")
	if err != nil {
		return "unknown"
	}
	matches := []string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		for field := range strings.FieldsSeq(line) {
			if field == mapperPath || field == dmPath {
				matches = append(matches, strings.TrimSpace(line))
				break
			}
		}
	}
	if len(matches) == 0 {
		return "none"
	}
	return strings.Join(matches, " | ")
}
