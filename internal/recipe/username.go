package recipe

import (
	"errors"
	"strings"
)

// Union of passwd.master and group.master from Debian base-passwd 3.6.7.
// The login gets a private group, so either kind of existing name collides.
const debianFixedNames = "root daemon bin sys sync games man lp mail news uucp proxy www-data backup list irc _apt nobody " +
	"adm tty disk kmem dialout fax voice cdrom floppy tape sudo audio dip operator src shadow utmp video sasl plugdev staff users nogroup"

// ValidateUsername checks syntax and Debian's fixed names even when an
// image's account database is not available (e.g. standalone validate).
func ValidateUsername(name string) error {
	if name == "" {
		return errors.New("username is required")
	}
	if !usernameRe.MatchString(name) || len(name) > 32 {
		return errors.New("must match [a-z_][a-z0-9_-]* and be at most 32 chars")
	}
	for reserved := range strings.FieldsSeq(debianFixedNames) {
		if name == reserved {
			return errors.New("name is reserved for a Debian system user or group; choose a different username")
		}
	}
	return nil
}
