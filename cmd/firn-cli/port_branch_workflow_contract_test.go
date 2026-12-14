package main

// Contract tests for the mygo-1.0 port branch: its pull requests run the
// Tests workflow (.github/workflows/ci.yml) like pull requests into main, but
// nothing publishes from it, and a pull request whose head branch is named
// main is refused, because snapshot.yml's workflow_run filter matches the
// head branch of the Tests run.

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// portBranchStep is one step of a ci.yml job, with the fields these tests read.
type portBranchStep struct {
	Name            string    `yaml:"name"`
	If              string    `yaml:"if"`
	Uses            string    `yaml:"uses"`
	Run             string    `yaml:"run"`
	ContinueOnError yaml.Node `yaml:"continue-on-error"`
}

// ciWorkflow is .github/workflows/ci.yml: these tests read its triggers and
// the steps of its jobs.
type ciWorkflow struct {
	On map[string]struct {
		Branches []string `yaml:"branches"`
	} `yaml:"on"`
	Jobs map[string]struct {
		If    string           `yaml:"if"`
		Steps []portBranchStep `yaml:"steps"`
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

// mainHeadGuard is the condition of the gate step that fails a pull request
// into mygo-1.0 whose head branch is named main.
const mainHeadGuard = "${{ github.base_ref == 'mygo-1.0' && github.head_ref == 'main' }}"

// TestPortBranchRefusesAHeadNamedMain pins the Repository gate step that
// fails, rather than skips, a pull request into mygo-1.0 from a branch named
// main. Such a run counts as a Tests run on main, and main's snapshot
// publisher would follow a successful one. The step must come first in the
// gate job, run on every such pull request, exit non-zero, and not be
// allowed to fail quietly.
func TestPortBranchRefusesAHeadNamedMain(t *testing.T) {
	ci := loadCIWorkflow(t)
	gate, ok := ci.Jobs["gate"]
	if !ok {
		t.Fatal("ci.yml is missing the gate job")
	}
	if gate.If != "" {
		t.Errorf("gate job has guard %q; it must run on every pull request", gate.If)
	}
	var refuse []portBranchStep
	for _, job := range ci.Jobs {
		for _, step := range job.Steps {
			if strings.Contains(step.If, "head_ref") {
				refuse = append(refuse, step)
			}
		}
	}
	if len(refuse) != 1 {
		t.Fatalf("ci.yml has %d steps guarded on head_ref, want 1", len(refuse))
	}
	if len(gate.Steps) == 0 || gate.Steps[0].If != mainHeadGuard {
		t.Fatalf("the first gate step is not guarded by exactly %q", mainHeadGuard)
	}
	step := gate.Steps[0]
	if step.Uses != "" {
		t.Errorf("refusing step uses %q, want a run step", step.Uses)
	}
	if !strings.Contains(step.Run, "exit 1") {
		t.Errorf("refusing step run = %q, want it to exit 1", step.Run)
	}
	if !step.ContinueOnError.IsZero() {
		t.Errorf("refusing step sets continue-on-error %q; a failure must fail the run", step.ContinueOnError.Value)
	}
}
