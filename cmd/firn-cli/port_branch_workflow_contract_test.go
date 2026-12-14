package main

// Contract tests for the mygo-1.0 port branch: its pull requests run the
// Tests workflow (.github/workflows/ci.yml) like pull requests into main, but
// nothing publishes from it.

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
)

// ciWorkflow is .github/workflows/ci.yml: these tests read its triggers.
type ciWorkflow struct {
	On map[string]struct {
		Branches []string `yaml:"branches"`
	} `yaml:"on"`
}

func loadCIWorkflow(t *testing.T) ciWorkflow {
	t.Helper()
	var workflow ciWorkflow
	if err := yaml.Unmarshal(readWorkflow(t, "ci.yml"), &workflow); err != nil {
		t.Fatalf("parse ci workflow: %v", err)
	}
	return workflow
}

// TestPortBranchGetsChecksButCannotPublish lets pull requests into the
// mygo-1.0 port branch run Tests while every publishing path stays on main:
// Tests push-triggers on main only, and the snapshot publisher follows only a
// successful Tests run from a push to main.
func TestPortBranchGetsChecksButCannotPublish(t *testing.T) {
	ci := loadCIWorkflow(t)
	if got, want := ci.On["push"].Branches, []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("ci.yml push branches = %v, want %v", got, want)
	}
	if got, want := ci.On["pull_request"].Branches, []string{"main", "mygo-1.0"}; !slices.Equal(got, want) {
		t.Errorf("ci.yml pull_request branches = %v, want %v", got, want)
	}

	snapshot := loadSnapshotWorkflow(t)
	if got, want := snapshot.On["workflow_run"].Branches, []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("snapshot workflow_run branches = %v, want %v", got, want)
	}
	if guard := snapshot.Jobs["snapshot"].If; guard != snapshotGuard {
		t.Errorf("snapshot job guard = %q, want exactly %q", guard, snapshotGuard)
	}
}
