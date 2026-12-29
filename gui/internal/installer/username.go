package installer

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/frostyard/firn/internal/recipe"
)

// suggestUsername folds the first usable name part to lowercase ASCII. It
// does not transliterate other scripts or guess a name when none is usable.
func suggestUsername(fullname string) string {
	for part := range strings.FieldsSeq(fullname) {
		var name strings.Builder
		for _, r := range norm.NFD.String(part) {
			letters := latinASCII(unicode.ToLower(r))
			if name.Len()+len(letters) > 32 {
				break
			}
			name.WriteString(letters)
		}
		if name.Len() == 0 {
			continue
		}
		if s := name.String(); recipe.ValidateUsername(s) == nil {
			return s
		}
		// A short name may be reserved for a system user or group.
		if s := name.String() + "-user"; recipe.ValidateUsername(s) == nil {
			return s
		}
	}
	return ""
}

// NFD decomposes accents into marks, which we drop. It leaves a few
// common Latin letters intact, so fold those here before dropping the rest.
func latinASCII(r rune) string {
	if r >= 'a' && r <= 'z' {
		return string(r)
	}
	switch r {
	case 'æ':
		return "ae"
	case 'ð', 'đ':
		return "d"
	case 'ı':
		return "i"
	case 'ł':
		return "l"
	case 'ø':
		return "o"
	case 'œ':
		return "oe"
	case 'ß':
		return "ss"
	case 'þ':
		return "th"
	default:
		return ""
	}
}
