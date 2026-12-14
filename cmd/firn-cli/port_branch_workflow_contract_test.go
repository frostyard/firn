package main

// Contract tests for the mygo-1.0 port branch: its pull requests run the
// Tests workflow (.github/workflows/ci.yml) like pull requests into main, but
// nothing publishes from it.

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// ciWorkflow is .github/workflows/ci.yml: these tests read its triggers and
// the conditions and scripts of its jobs.
type ciWorkflow struct {
	On map[string]struct {
		Branches []string `yaml:"branches"`
	} `yaml:"on"`
	Jobs map[string]struct {
		If    string `yaml:"if"`
		Steps []struct {
			Name string `yaml:"name"`
			If   string `yaml:"if"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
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

// TestPortBranchAcceptsAHeadNamedMain keeps Tests from refusing a pull
// request by its head branch. Syncing main into mygo-1.0 opens a pull request
// whose head is main; it gets the same checks as any other, and publishing
// is kept off it by the snapshot guard above (an event of push), not by a
// step that fails the run. A job or step that reads the head branch is how
// such a refusal comes back, so none may.
func TestPortBranchAcceptsAHeadNamedMain(t *testing.T) {
	ci := loadCIWorkflow(t)
	if len(ci.Jobs) == 0 {
		t.Fatal("ci.yml has no jobs")
	}
	readsHead := func(s string) bool {
		return strings.Contains(s, "head_ref") || strings.Contains(s, "pull_request.head.")
	}
	for name, job := range ci.Jobs {
		if readsHead(job.If) {
			t.Errorf("ci.yml job %s is conditioned on the head branch: %q", name, job.If)
		}
		for _, step := range job.Steps {
			if readsHead(step.If) || readsHead(step.Run) {
				t.Errorf("ci.yml job %s step %q reads the head branch; a pull request into mygo-1.0 from main must get the same checks", name, step.Name)
			}
		}
	}
}
