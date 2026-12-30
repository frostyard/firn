package tui

import (
	"context"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"testing"
	"time"
)

var (
	consoleTable = regexp.MustCompile(`(\w+)_map\[NR_KEYS\] = \{([^}]+)\}`)
	consoleEntry = regexp.MustCompile(`0x[0-9a-f]+`)
)

// loadkeys -m uses the kernel's generated C table representation: Latin
// and Letter entries have 0xf0 and 0xfb tags; other printable Unicode
// entries are literal codepoints. Dead and function keys keep their tags.
func consoleValue(entry uint16) rune {
	if entry>>8 == 0xf0 || entry>>8 == 0xfb {
		return rune(entry & 0xff)
	}
	return rune(entry)
}

func TestAddedConsoleLayoutKeymaps(t *testing.T) {
	requireConsoleTools(t)

	// Linux input keycodes, not US characters or XKB's keycodes (+8).
	// Check keys which differ from US, not just character set membership.
	type probe struct {
		level string
		key   int
		want  rune
	}
	const plain, shift, altgr, shiftAltgr = "plain", "shift", "altgr", "shift_altgr"
	checks := []struct {
		spec   string
		probes []probe
	}{
		{"us:intl", []probe{{plain, 40, 0xf401}, {altgr, 40, '\''}, {shiftAltgr, 40, '"'}, {shiftAltgr, 41, '~'}}},
		{"es", []probe{{plain, 39, 'ñ'}, {altgr, 3, '@'}, {plain, 26, 0xf400}}},
		{"it", []probe{{plain, 41, '\\'}, {shift, 13, '^'}, {altgr, 39, '@'}, {altgr, 40, '#'}}},
		{"pt", []probe{{plain, 41, '\\'}, {plain, 43, 0xf403}, {shift, 43, 0xf402}, {altgr, 3, '@'}}},
		{"br", []probe{{plain, 39, 'ç'}, {shift, 89, '?'}, {altgr, 17, '?'}, {shiftAltgr, 26, '`'}}},
		{"nl", []probe{{plain, 41, '@'}, {shift, 86, '['}, {altgr, 26, '~'}}},
		{"pl", []probe{{shift, 3, '@'}, {altgr, 38, 'ł'}, {shiftAltgr, 38, 'Ł'}}},
		{"se", []probe{{plain, 26, 'å'}, {shift, 27, 0xf402}, {altgr, 3, '@'}}},
		{"no", []probe{{plain, 39, 'ø'}, {plain, 41, '|'}, {plain, 13, '\\'}, {shift, 13, 0xf400}}},
		{"dk", []probe{{plain, 39, 'æ'}, {shift, 27, 0xf402}, {altgr, 13, '|'}, {altgr, 86, '\\'}}},
		{"fi", []probe{{plain, 26, 'å'}, {shift, 27, 0xf402}, {altgr, 3, '@'}, {shiftAltgr, 23, '|'}}},
		{"cz", []probe{{plain, 21, 'z'}, {shift, 44, 'Y'}, {shift, 3, '2'}, {altgr, 3, '@'}}},
		{"jp", []probe{{plain, 26, '@'}, {shift, 26, '`'}, {shift, 89, '_'}, {shift, 124, '|'}}},
	}
	for _, tc := range checks {
		t.Run(tc.spec, func(t *testing.T) {
			maps := compiledConsoleTables(t, consoleMapInput(tc.spec, rawConsoleMap(t, tc.spec)))
			if maps[plain][42] != 0xf700 {
				t.Fatal("Shift does not reach the expected level")
			}
			hasAltGr := maps[plain][100] == 0xf701
			for _, p := range tc.probes {
				if (p.level == altgr || p.level == shiftAltgr) && !hasAltGr {
					t.Fatal("right Alt does not reach the expected levels")
				}
				if got := consoleValue(maps[p.level][p.key]); got != p.want {
					t.Errorf("%s keycode %d encodes %#U, want %#U", p.level, p.key, got, p.want)
				}
			}

			// Count only real typing keys on the supported keyboards.
			// A Linux VT emits these ASCII dead accents literally on space.
			dead := map[uint16]rune{0xf400: '`', 0xf402: '^', 0xf403: '~'}
			seen := map[rune]bool{}
			for _, level := range []string{plain, shift, altgr, shiftAltgr} {
				if (level == altgr || level == shiftAltgr) && !hasAltGr {
					continue
				}
				for key, entry := range maps[level] {
					if !consoleTypingKey(key) {
						continue
					}
					seen[consoleValue(entry)] = true
					if accent, ok := dead[entry]; ok && consoleValue(maps[plain][57]) == ' ' {
						seen[accent] = true
					}
				}
			}
			for r := ' '; r <= '~'; r++ {
				if !seen[r] {
					t.Errorf("compiled map cannot type printable ASCII %q", r)
				}
			}
		})
	}
}

func consoleTypingKey(key int) bool {
	return (key >= 2 && key <= 13) || (key >= 16 && key <= 27) ||
		(key >= 30 && key <= 41) || (key >= 43 && key <= 53) ||
		key == 57 || key == 86 || key == 89 || key == 124
}

func TestConsoleUSRestoreOverlaysABNT2AndJIS(t *testing.T) {
	requireConsoleTools(t)
	us := rawConsoleMap(t, "us")
	const void = 0xf200 // kernel K_HOLE
	for _, spec := range []string{"br", "jp"} {
		t.Run(spec, func(t *testing.T) {
			prior := rawConsoleMap(t, spec)
			// The raw US output omits both rows. Overlaying it alone
			// is the negative control: a foreign key must survive.
			uncleared := compiledConsoleTables(t, io.MultiReader(
				consoleMapInput(spec, prior), consoleMapInput(spec, us)))
			if uncleared["plain"][89] == void || (spec == "jp" && uncleared["plain"][124] == void) {
				t.Fatal("test must start with a foreign key that raw US leaves behind")
			}

			restored := compiledConsoleTables(t, io.MultiReader(
				consoleMapInput(spec, prior), consoleMapInput("us", us)))
			if len(restored) != 128 {
				t.Fatalf("expected all 128 modifier tables, got %d", len(restored))
			}
			for table, keys := range restored {
				if len(keys) <= 124 || keys[89] != void || keys[124] != void {
					t.Errorf("%s: US did not clear both extra keys", table)
				}
			}
		})
	}
}

func requireConsoleTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"ckbcomp", "loadkeys"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func rawConsoleMap(t *testing.T, spec string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "ckbcomp", consoleKeymapArgs(spec)...).Output()
	if err != nil {
		t.Fatalf("ckbcomp: %v", err)
	}
	return data
}

func compiledConsoleTables(t *testing.T, input io.Reader) map[string][]uint16 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// -m uses the real loadkeys parser without opening a VT.
	load := exec.CommandContext(ctx, "loadkeys", "-u", "-c", "-m", "-")
	load.Stdin = input
	out, err := load.Output()
	if err != nil {
		t.Fatalf("loadkeys: %v", err)
	}
	maps := map[string][]uint16{}
	for _, m := range consoleTable.FindAllStringSubmatch(string(out), -1) {
		for _, word := range consoleEntry.FindAllString(m[2], -1) {
			value, err := strconv.ParseUint(word[2:], 16, 16)
			if err != nil {
				t.Fatal(err)
			}
			maps[m[1]] = append(maps[m[1]], uint16(value))
		}
	}
	for _, name := range []string{"plain", "shift", "altgr", "shift_altgr"} {
		if len(maps[name]) < 125 {
			t.Fatalf("compiled map is missing %s entries", name)
		}
	}
	return maps
}
