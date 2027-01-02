package installer

// Prefills and suggestion lists for the region page. Every prefill is
// optional and changeable; an empty field keeps the image default.

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/frostyard/firn/internal/recipe"
	"github.com/frostyard/firn/internal/xkb"
)

// sessionDefaults are the running session's regional settings, used as the
// region page's initial values when they are well formed.
type sessionDefaults struct {
	locale   string
	timezone string
	keyboard string
}

// schemaAccepts reports whether the schema takes the [system] value set
// sets, by validating a minimal recipe that carries it and looking for an
// issue on field. Prefills and suggestions the schema would reject are
// dropped rather than shown as errors the user did not cause; the schema
// stays the only authority on its patterns (ADR-0021).
func schemaAccepts(field, zoneinfoDir string, set func(*recipe.System)) bool {
	r := &recipe.Recipe{
		Version:  recipe.SchemaVersion,
		Image:    recipe.Image{Family: recipe.FamilyBootc, Ref: "example.org/image:latest"},
		Target:   recipe.Target{Disk: "/dev/null", Filesystem: "btrfs"},
		Security: recipe.Security{Encryption: "none"},
		System:   recipe.System{Hostname: "example"},
	}
	set(&r.System)
	data, err := recipe.Marshal(r)
	if err != nil {
		return false
	}
	l, err := recipe.Parse(data)
	if err != nil {
		return false
	}
	for _, is := range recipe.Validate(l, recipe.Env{ZoneinfoDir: zoneinfoDir}) {
		if is.Field == field {
			return false
		}
	}
	return true
}

func acceptsLocale(v string) bool {
	return v != "" && schemaAccepts("system.locale", "", func(s *recipe.System) { s.Locale = v })
}

// detectSession reads the session's locale from the environment, its zone
// from /etc/localtime, and its keyboard from /etc/default/keyboard.
func detectSession(getenv func(string) string, zoneinfoDir, localtime, keyboardFile string) sessionDefaults {
	var s sessionDefaults
	for _, name := range []string{"LC_ALL", "LANG"} {
		if v := normalizeLocale(getenv(name)); acceptsLocale(v) {
			s.locale = v
			break
		}
	}
	if target, err := os.Readlink(localtime); err == nil {
		if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok &&
			schemaAccepts("system.timezone", zoneinfoDir, func(s *recipe.System) { s.Timezone = zone }) {
			s.timezone = zone
		}
	}
	if kb := readXKB(keyboardFile); kb != "" &&
		schemaAccepts("system.keyboard", "", func(s *recipe.System) { s.Keyboard = kb }) {
		s.keyboard = kb
	}
	return s
}

// normalizeLocale spells the common "utf8" codeset the way the image's
// locale list does.
func normalizeLocale(v string) string {
	if lang, enc, ok := strings.Cut(v, "."); ok && strings.EqualFold(strings.ReplaceAll(enc, "-", ""), "utf8") {
		return lang + ".UTF-8"
	}
	return v
}

// readXKB returns LAYOUT[:VARIANT] from a Debian-style keyboard file, taking
// the first layout when several are configured.
func readXKB(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		vals[k] = strings.Trim(v, `"'`)
	}
	layout, _, _ := strings.Cut(vals["XKBLAYOUT"], ",")
	variant, _, _ := strings.Cut(vals["XKBVARIANT"], ",")
	if layout == "" {
		return ""
	}
	if variant != "" {
		return layout + ":" + variant
	}
	return layout
}

// regionLists are the region page's suggestions.
type regionLists struct {
	locales   []string
	timezones []string
	keyboards []string
	// keyboardNames maps a LAYOUT[:VARIANT] to its human name.
	keyboardNames map[string]string
}

func loadRegionLists(zoneinfoDir, supportedLocales, xkbRules string) regionLists {
	l := regionLists{
		locales:   readLocales(supportedLocales),
		timezones: timezoneSuggestions(zoneinfoDir),
	}
	l.keyboards, l.keyboardNames = readKeyboards(xkbRules)
	return l
}

// readLocales lists the UTF-8 locales glibc supports, falling back to a
// common list.
func readLocales(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return commonLocales
	}
	defer func() { _ = f.Close() }()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, _, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if !strings.HasSuffix(name, ".UTF-8") || seen[name] || !acceptsLocale(name) {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return commonLocales
	}
	sort.Strings(out)
	return out
}

// readKeyboards lists XKB layouts and variants from an evdev/base.lst rules
// file, falling back to a common list.
func readKeyboards(path string) ([]string, map[string]string) {
	names := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return fallbackKeyboards()
	}
	defer func() { _ = f.Close() }()
	var out []string
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "!") {
			section = strings.TrimSpace(strings.TrimPrefix(line, "!"))
			continue
		}
		code, desc, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		desc = strings.TrimSpace(desc)
		switch section {
		case "layout":
			if code == "custom" {
				continue // placeholder, not a keymap shipped by xkeyboard-config
			}
			names[code] = desc
			out = append(out, code)
		case "variant":
			// "nodeadkeys      de: German (no dead keys)"
			layout, name, ok := strings.Cut(desc, ":")
			if !ok {
				continue
			}
			layout = strings.TrimSpace(layout)
			if layout == "custom" {
				continue
			}
			key := layout + ":" + code
			names[key] = strings.TrimSpace(name)
			out = append(out, key)
		}
	}
	if len(out) == 0 {
		return fallbackKeyboards()
	}
	sort.Strings(out)
	return out, names
}

// timezoneSuggestions lists zone names from zoneinfoDir (up to three
// levels, e.g. America/Argentina/Buenos_Aires), falling back to a small
// common list when the dir is empty or unreadable. It mirrors the TUI's.
func timezoneSuggestions(zoneinfoDir string) []string {
	if zoneinfoDir == "" {
		return commonTimezones
	}
	skip := map[string]bool{
		"posix": true, "right": true, "SECURITY": true, "leapseconds": true,
		"leap-seconds.list": true, "zone.tab": true, "zone1970.tab": true,
		"iso3166.tab": true, "tzdata.zi": true,
	}
	var zones []string
	var collect func(rel string, depth int)
	collect = func(rel string, depth int) {
		entries, err := os.ReadDir(filepath.Join(zoneinfoDir, rel))
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if rel == "" {
				if skip[name] || strings.Contains(name, ".") {
					continue
				}
				if r := rune(name[0]); !unicode.IsUpper(r) {
					continue // localtime, posixrules, and friends
				}
			}
			full := name
			if rel != "" {
				full = rel + "/" + name
			}
			if e.IsDir() {
				if depth < 3 {
					collect(full, depth+1)
				}
				continue
			}
			zones = append(zones, full)
		}
	}
	collect("", 1)
	if len(zones) == 0 {
		return commonTimezones
	}
	sort.Strings(zones)
	return zones
}

var commonTimezones = []string{
	"UTC",
	"America/Chicago", "America/Denver", "America/Los_Angeles", "America/New_York",
	"Asia/Shanghai", "Asia/Tokyo", "Australia/Sydney",
	"Europe/Amsterdam", "Europe/Berlin", "Europe/London", "Europe/Paris",
}

var commonLocales = []string{
	"en_US.UTF-8", "en_GB.UTF-8", "de_DE.UTF-8", "fr_FR.UTF-8", "es_ES.UTF-8",
	"it_IT.UTF-8", "pt_BR.UTF-8", "nl_NL.UTF-8", "pl_PL.UTF-8", "sv_SE.UTF-8",
	"da_DK.UTF-8", "fi_FI.UTF-8", "nb_NO.UTF-8", "cs_CZ.UTF-8", "ru_RU.UTF-8",
	"ja_JP.UTF-8", "ko_KR.UTF-8", "zh_CN.UTF-8",
}

func fallbackKeyboards() ([]string, map[string]string) {
	var codes []string
	names := map[string]string{}
	for _, layout := range xkb.Common() {
		codes = append(codes, layout.Spec)
		names[layout.Spec] = layout.Name
	}
	return codes, names
}
