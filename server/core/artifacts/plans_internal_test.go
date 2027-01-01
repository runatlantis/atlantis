// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package artifacts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
)

type recordingPlanRecords struct {
	PlanRecords
	saved PlanArtifact
}

func (r *recordingPlanRecords) SavePlanArtifact(_ models.PullRequest, _ models.Project, _ string, artifact PlanArtifact) error {
	r.saved = artifact
	return nil
}

func TestPlanServiceSavesCompletedPlan(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "default.tfplan")
	ctx := command.ProjectContext{Pull: models.PullRequest{HeadCommit: "head", BaseBranch: "main"}}
	Ok(t, os.WriteFile(plan, []byte("plan"), 0o600))
	hash := sha256Hex([]byte("plan"))

	records := &recordingPlanRecords{}
	service := &PlanService{Records: records}
	ctx.JobID, ctx.ArtifactsDir = "producer", dir
	extra := filepath.Join(dir, "lambda.zip")
	Ok(t, os.WriteFile(extra, []byte("input"), 0600))
	Ok(t, service.Save(ctx, plan, hash))
	Equals(t, hash, records.saved.PlanHash)
	Ok(t, os.WriteFile(extra, []byte("changed"), 0600))
	Ok(t, RestorePlan(ctx, &records.saved, plan))
	got, err := os.ReadFile(extra)
	Ok(t, err)
	Equals(t, "input", string(got))
	records.saved.PlanHash = "wrong"
	ErrContains(t, "recorded hash", RestorePlan(ctx, &records.saved, plan))
	records.saved.PlanHash = hash
	records.saved.Content[0] ^= 1
	ErrContains(t, "recorded hash", RestorePlan(ctx, &records.saved, plan))
	records.saved.Content = nil
	ErrContains(t, "recorded hash", RestorePlan(ctx, &records.saved, plan))
}

// A workflow that writes no plan file still saves and restores its artifacts.
func TestPlanServiceSavesArtifactsWithoutPlanFile(t *testing.T) {
	for _, files := range []map[string]string{{}, {"own.plan": "plan", "lambda.zip": "input"}} {
		dir := t.TempDir()
		for name, content := range files {
			Ok(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600))
		}
		records := &recordingPlanRecords{}
		service := &PlanService{Records: records}
		ctx := command.ProjectContext{Pull: models.PullRequest{HeadCommit: "head", BaseBranch: "main"}, JobID: "producer", ArtifactsDir: dir, PlanBaseCommit: "base"}
		plan := filepath.Join(dir, "default.tfplan")
		Ok(t, service.Save(ctx, plan, ""))
		Equals(t, "", records.saved.PlanHash)
		Equals(t, "base", records.saved.BaseCommit)
		Assert(t, len(records.saved.Content) > 0, "missing archive")

		Ok(t, os.WriteFile(filepath.Join(dir, "leftover"), []byte("stale"), 0600))
		Ok(t, RestorePlan(ctx, &records.saved, plan))
		entries, err := os.ReadDir(dir)
		Ok(t, err)
		Equals(t, len(files), len(entries))
		for name, content := range files {
			got, err := os.ReadFile(filepath.Join(dir, name))
			Ok(t, err)
			Equals(t, content, string(got))
		}
	}
}

func TestPlanServiceRestoresRemotePlan(t *testing.T) {
	plan := filepath.Join(t.TempDir(), "default.tfplan")
	output := []byte("Atlantis: this plan was created by remote ops\nPlan: 1 to add")
	Ok(t, os.WriteFile(plan, output, 0o600))
	records := &recordingPlanRecords{}
	service := &PlanService{Records: records}
	ctx := command.ProjectContext{Steps: valid.DefaultDurableApplyStage.Steps, ArtifactsDir: filepath.Dir(plan)}
	Ok(t, service.Save(ctx, plan, sha256Hex(output)))
	Equals(t, sha256Hex(output), records.saved.PlanHash)
	Assert(t, len(records.saved.Content) > 0, "missing remote output")
	Ok(t, RestorePlan(ctx, &records.saved, plan))
	Ok(t, os.Remove(plan))
	Ok(t, RestorePlan(ctx, &records.saved, plan))
	got, err := os.ReadFile(plan)
	Ok(t, err)
	Equals(t, output, got)
}

func TestRestorePlanRejectsInvalidPlanBeforeWriting(t *testing.T) {
	ctx := command.ProjectContext{
		Pull:      models.PullRequest{HeadCommit: "head", BaseBranch: "main"},
		Workspace: "staging", Steps: valid.DefaultDurableApplyStage.Steps,
	}
	for _, tc := range []struct{ revision, base, hash, want string }{
		{"old", "main", sha256Hex([]byte("plan")), "another commit"},
		{"head", "release", sha256Hex([]byte("plan")), "another commit"},
		{"head", "main", "wrong", "does not match its recorded hash"},
	} {
		dir := t.TempDir()
		ctx.ArtifactsDir = dir
		records := &recordingPlanRecords{saved: PlanArtifact{
			Revision: tc.revision, BaseBranch: tc.base, PlanHash: tc.hash, Content: []byte("plan"),
		}}
		ErrContains(t, tc.want, RestorePlan(ctx, &records.saved, filepath.Join(dir, "staging.tfplan")))
		entries, err := os.ReadDir(dir)
		Ok(t, err)
		Equals(t, 0, len(entries))
	}
}

func TestRestorePlanRefusesLinkedArtifactDirectory(t *testing.T) {
	target := t.TempDir()
	dir := filepath.Join(t.TempDir(), ".atlantis-default")
	Ok(t, os.Symlink(target, dir))
	ctx := command.ProjectContext{ArtifactsDir: dir}
	ErrContains(t, "invalid artifact directory", RestorePlan(ctx, &PlanArtifact{}, filepath.Join(dir, "default.tfplan")))
}

func TestPlanServiceRejectsLinkedPlan(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "actual")
	plan := filepath.Join(dir, "default.tfplan")
	Ok(t, os.WriteFile(target, []byte("plan"), 0o600))
	Ok(t, os.Symlink(target, plan))
	service := &PlanService{Records: &recordingPlanRecords{}}
	ErrContains(t, "not a regular file", service.Save(command.ProjectContext{}, plan, "hash"))
}
