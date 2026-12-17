package luks

import (
	"os"
	"path/filepath"
	"strings"
)

// Shared functions for the final busy-close diagnostic. Like stat in luks.go,
// they are package variables. A test that replaces one, or that runs code that
// calls one, must run serially (no t.Parallel): a parallel test could call
// another test's replacement or race with the write that installs or restores
// it. A test that replaces one restores the original in t.Cleanup, which runs
// even when the test fails, so the next test starts with the real function.
var (
	// evalSymlinks resolves the mapper path to its /dev/dm-N node.
	evalSymlinks = filepath.EvalSymlinks
	// readDir lists the device's holders in /sys/block.
	readDir = os.ReadDir
	// readFile reads /proc/self/mountinfo.
	readFile = os.ReadFile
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
