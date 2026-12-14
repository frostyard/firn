package main

// Contract test for the concurrency guard of .github/workflows/snapshot.yml
// (frostyard/core#317): it must stay at workflow level with a group that puts
// publishing runs in the shared group and skipped runs in one-off groups, so a
// matching run whose job is then skipped cannot cancel or replace a nightly
// publish in progress.

import (
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"
)

const snapshotConcurrencyGroup = "${{ (github.event.workflow_run.conclusion == 'success' && github.event.workflow_run.event == 'push') && 'goreleaser-nightly' || format('snapshot-skipped-{0}', github.run_id) }}"

type snapshotConcurrencyJob struct {
	Concurrency yaml.Node `yaml:"concurrency"`
}

type snapshotConcurrencyWorkflow struct {
	Concurrency yaml.Node                         `yaml:"concurrency"`
	Jobs        map[string]snapshotConcurrencyJob `yaml:"jobs"`
}

type snapshotConcurrency struct {
	Group            string `yaml:"group"`
	CancelInProgress string `yaml:"cancel-in-progress"`
}

// TestSnapshotWorkflowConcurrencyStaysAtTopLevel pins the nightly publish
// guard: the workflow holds the exact concurrency group expression that puts
// publishing runs in goreleaser-nightly and skipped runs in one-off groups,
// cancel-in-progress is true, and the snapshot job has no concurrency block of
// its own.
func TestSnapshotWorkflowConcurrencyStaysAtTopLevel(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "snapshot.yml"))
	if err != nil {
		t.Fatalf("read snapshot workflow: %v", err)
	}
	var workflow snapshotConcurrencyWorkflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("parse snapshot workflow: %v", err)
	}

	if workflow.Concurrency.Kind == 0 {
		t.Fatal("snapshot workflow has no top-level concurrency block; keep group goreleaser-nightly at workflow level")
	}
	if workflow.Concurrency.Kind != yaml.MappingNode {
		t.Fatalf("snapshot workflow top-level concurrency is not a mapping (kind %d)", workflow.Concurrency.Kind)
	}
	var got snapshotConcurrency
	if err := workflow.Concurrency.Decode(&got); err != nil {
		t.Fatalf("decode snapshot workflow concurrency: %v", err)
	}
	if got.Group != snapshotConcurrencyGroup {
		t.Errorf("snapshot workflow concurrency group = %q, want %q", got.Group, snapshotConcurrencyGroup)
	}
	if got.CancelInProgress != "true" {
		t.Errorf("snapshot workflow concurrency cancel-in-progress = %q, want %q", got.CancelInProgress, "true")
	}

	for name := range workflow.Jobs {
		if name != "snapshot" {
			t.Errorf("snapshot workflow has unexpected job %q; this contract checks only the snapshot job", name)
		}
	}
	job, ok := workflow.Jobs["snapshot"]
	if !ok {
		t.Fatal("snapshot workflow is missing snapshot job")
	}
	if job.Concurrency.Kind != 0 {
		t.Errorf("snapshot job has its own concurrency block at line %d; keep concurrency at workflow level only", job.Concurrency.Line)
	}
}
