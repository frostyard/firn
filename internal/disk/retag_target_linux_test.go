package disk

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureRetagTargetRejectsMissingAndRegularFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-device")
	ctx := context.Background()
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := CaptureRetagTarget(ctx, path); err == nil ||
			!strings.Contains(err.Error(), "changed or could not be verified") {
			t.Errorf("regular file exists=%v: expected refusal, got %v", exists, err)
		}
	}
}
