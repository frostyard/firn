package runner

import (
	"strings"
	"testing"
)

func TestRunInputFeedsChildStdin(t *testing.T) {
	// Installers use stdin for chpasswd and cryptsetup, not argv (recipe
	// schema rule 6). Preserve spaces and don't append a newline.
	const input = "  first line\nsecond line  "
	out, err := New().RunInput(t.Context(), input, "cat")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != input {
		t.Fatal("cat did not receive the exact stdin payload")
	}
}

func TestRunErrorIncludesChildStderrWithoutArguments(t *testing.T) {
	// mokutil's hash-generation command must pass the password on argv,
	// but the runner must not add those arguments to a diagnostic.
	const arg = "firn-test-secret-argv-marker"
	const diagnostic = "child diagnostic"
	_, err := New().Run(t.Context(), "sh", "-c", "printf 'child %s\\n' diagnostic >&2; exit 7", "sh", arg)
	if err == nil {
		t.Fatal("child failure disappeared")
	}
	if strings.Contains(err.Error(), arg) {
		t.Error("runner leaked its argument into the error")
	}
	if !strings.Contains(err.Error(), diagnostic) {
		t.Error("runner omitted the child's stderr diagnostic")
	}
}
