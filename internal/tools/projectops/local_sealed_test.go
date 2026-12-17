package projectops

import (
	"context"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/jobs"
	"mcpshka/internal/localartifact"
	"mcpshka/internal/pipeline"
	"mcpshka/internal/pipelineartifact"
)

// TestLocalSealedBuildAdmitsOnlyPassedPackage covers MCP-381's project_build
// local=true path without running a sealed job.
func TestLocalSealedBuildAdmitsOnlyPassedPackage(t *testing.T) {
	old := localartifact.Base
	localartifact.Base = t.TempDir()
	t.Cleanup(func() { localartifact.Base = old })
	root, head, tree := "/root/repos/lane", strings.Repeat("a", 40), strings.Repeat("b", 40)
	if _, err := localSealedBuild(context.Background(), Deps{}, ProjectBuildInput{Path: root}, "owner"); err == nil {
		t.Fatal("missing sealed pipeline accepted")
	}
	running, err := localSealedBuild(context.Background(), Deps{Pipeline: func(context.Context, pipeline.Input) (pipeline.Result, error) {
		return pipeline.Result{State: "RUNNING", Job: &jobs.Snapshot{}}, nil
	}}, ProjectBuildInput{Path: root}, "owner")
	if err != nil || running.Plan.Kind != "local-sealed" || running.Job.ID != "" {
		t.Fatalf("running plan: %+v %v", running, err)
	}
	evidence := pipeline.PipelineEvidence{PipelineManifest: pipeline.PipelineManifest{Project: root, HEAD: head, Tree: tree, JobID: "job-381", Stage: "package", State: "PASS",
		FinishedAt: time.Now().UTC(), Artifacts: []pipelineartifact.Artifact{{Path: "out/distributed/lane-go", SHA256: strings.Repeat("c", 64), Bytes: 7}}}}
	passed, err := localSealedBuild(context.Background(), Deps{Pipeline: func(_ context.Context, in pipeline.Input) (pipeline.Result, error) {
		if !in.Local || len(in.Stages) != 1 || in.Stages[0] != "package" {
			t.Fatalf("fallback input: %+v", in)
		}
		return pipeline.Result{State: "PASS", Evidence: []pipeline.PipelineEvidence{evidence}}, nil
	}}, ProjectBuildInput{Path: root}, "owner")
	if err != nil || !strings.Contains(passed.Plan.Reason, "admitted sealed H96 artifact") || !strings.Contains(passed.Plan.Reason, "local_artifact=true") {
		t.Fatalf("passed plan: %+v %v", passed, err)
	}
	bad := evidence
	bad.Artifacts = []pipelineartifact.Artifact{{Path: "../lane-go", SHA256: strings.Repeat("c", 64), Bytes: 7}}
	if _, err := localSealedBuild(context.Background(), Deps{Pipeline: func(context.Context, pipeline.Input) (pipeline.Result, error) {
		return pipeline.Result{State: "PASS", Evidence: []pipeline.PipelineEvidence{bad}}, nil
	}}, ProjectBuildInput{Path: root}, "owner"); err == nil {
		t.Fatal("unsafe artifact admitted")
	}
}
