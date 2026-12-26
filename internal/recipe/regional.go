package recipe

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var (
	timezoneRe = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)
	keyboardRe = regexp.MustCompile(`^[A-Za-z0-9_-]+(:[A-Za-z0-9_-]+|:[A-Za-z0-9_-]*:[A-Za-z0-9_-]+)?$`)
)

// ValidateTimezone requires a real TZif file, including aliases that point
// to one. A successful Stat alone would also accept directories and files
// such as leapseconds.
func ValidateTimezone(zone, zoneinfoDir string) error {
	if zone == "" {
		return nil
	}
	if !timezoneRe.MatchString(zone) {
		return errors.New("must be an IANA zone name (e.g. America/Chicago)")
	}
	if zoneinfoDir == "" {
		zoneinfoDir = "/usr/share/zoneinfo"
	}
	path := filepath.Join(zoneinfoDir, zone)
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		if data, err := os.ReadFile(path); err == nil {
			if _, err := time.LoadLocationFromTZData(zone, data); err == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("%q is not a TZif zone file in zoneinfo", zone)
}

// ValidateKeyboard accepts the ASCII identifiers used by xkeyboard-config,
// including mixed case. The allowlist keeps them safe in /etc/default/keyboard
// (also read as vconsole.conf), even when read as shell assignments.
func ValidateKeyboard(spec string) error {
	if spec != "" && !keyboardRe.MatchString(spec) {
		return errors.New("must be LAYOUT[:VARIANT[:MODEL]], e.g. us or de:nodeadkeys")
	}
	return nil
}
