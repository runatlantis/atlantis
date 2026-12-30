// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"testing"

	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
)

func TestRevisionAndTargetChangesReplaceProjects(t *testing.T) {
	approved := []models.PolicySetStatus{{PolicySetName: "security", Passed: true}}
	p := models.PullRequest{HeadCommit: "first", BaseBranch: "main"}
	prior := &models.PullStatus{Pull: p, Projects: []models.ProjectStatus{
		{RepoRelDir: ".", ProjectName: "keep", Workspace: "default", PolicyStatus: approved},
		{RepoRelDir: "removed", Workspace: "default"},
	}}
	results := []command.ProjectResult{{RepoRelDir: ".", ProjectName: "keep", Workspace: "default"}}
	for _, changed := range []models.PullRequest{{HeadCommit: "second", BaseBranch: "main"}, {HeadCommit: "first", BaseBranch: "release"}} {
		got := mergeStatus(prior, changed, results)
		Equals(t, 1, len(got.Projects))
		Equals(t, approved, got.Projects[0].PolicyStatus)
	}
	got := mergeStatus(prior, p, results)
	Equals(t, 2, len(got.Projects))
}

func TestStatusRelationshipsAndCascade(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "first"}
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	result := command.ProjectResult{RepoRelDir: ".", Workspace: "default"}
	_, err := s.UpdatePullWithResults(p, []command.ProjectResult{result})
	Ok(t, err)
	var first projectStatus
	Ok(t, s.db.Where("pull_id IN (?)", pullIDs(s.db, p.BaseRepo, p.Num)).Take(&first).Error)

	other := p
	other.BaseRepo.FullName = "team/other"
	other.Execution = &models.Execution{ID: "other-repository"}
	Ok(t, s.AcquireClaim(other, other.ExecutionID(), "plan"))
	_, err = s.UpdatePullWithResults(other, []command.ProjectResult{result})
	Ok(t, err)
	var second projectStatus
	Ok(t, s.db.Where("pull_id IN (?)", pullIDs(s.db, other.BaseRepo, other.Num)).Take(&second).Error)
	ErrContains(t, "FOREIGN KEY constraint failed", s.db.Exec("UPDATE project_statuses SET repository_id = ? WHERE pull_id = ?", second.RepositoryID, first.PullID).Error)
	ErrContains(t, "FOREIGN KEY constraint failed", s.db.Exec("UPDATE project_statuses SET repository_id = ?, project_id = ? WHERE pull_id = ?", second.RepositoryID, second.ProjectID, first.PullID).Error)
	ErrContains(t, "FOREIGN KEY constraint failed", s.db.Exec("UPDATE project_statuses SET project_id = ? WHERE pull_id = ?", second.ProjectID, first.PullID).Error)

	withoutStatus := p
	withoutStatus.Num++
	withoutStatus.Execution = &models.Execution{ID: "no-status"}
	Ok(t, s.AcquireClaim(withoutStatus, withoutStatus.ExecutionID(), "plan"))
	var stored pull
	Ok(t, s.db.Where("id IN (?)", pullIDs(s.db, withoutStatus.BaseRepo, withoutStatus.Num)).Take(&stored).Error)
	ErrContains(t, "FOREIGN KEY constraint failed", s.db.Exec("UPDATE project_statuses SET pull_id = ? WHERE pull_id = ?", stored.ID, first.PullID).Error)

	Ok(t, s.DeletePullStatus(p))
	var count int64
	Ok(t, s.db.Model(&projectStatus{}).Where("pull_id = ?", first.PullID).Count(&count).Error)
	Equals(t, int64(0), count)
	Ok(t, s.db.Model(&pull{}).Where("id = ?", first.PullID).Count(&count).Error)
	Equals(t, int64(1), count)
	Ok(t, s.db.Model(&projectStatus{}).Where("pull_id = ?", second.PullID).Count(&count).Error)
	Equals(t, int64(1), count)
}

// A status write at a new head commit drops plans from older commits, so apply
// never finds a plan that has no matching status.
func TestStatusAtNewCommitDropsOlderPlans(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	moved := models.NewProject(p.BaseRepo.FullName, "moved", "")
	saveTestPlan(t, s, p, moved, "default", artifacts.PlanArtifact{Content: []byte("old")})

	p.HeadCommit = "next"
	kept := models.NewProject(p.BaseRepo.FullName, "kept", "")
	saveTestPlan(t, s, p, kept, "default", artifacts.PlanArtifact{Content: []byte("new")})
	_, err := s.UpdatePullWithResults(p, []command.ProjectResult{{
		Command: command.Plan, RepoRelDir: "kept", Workspace: "default", PlanSuccess: &models.PlanSuccess{},
	}})
	Ok(t, err)

	all, err := s.PendingPlanArtifacts(p.BaseRepo, p.Num, nil)
	Ok(t, err)
	Equals(t, 1, len(all))
	Equals(t, "kept", all[0].Directory)
	Equals(t, "next", all[0].Revision)
}

func TestPendingPlanSurvivesPolicyAndApplyFailure(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	project := models.NewProject(p.BaseRepo.FullName, "env/dev", "")
	save := artifacts.PlanArtifact{PlanHash: "reviewed", Content: []byte("plan")}
	saveTestPlan(t, s, p, project, "default", save)
	_, err := s.UpdatePullWithResults(p, []command.ProjectResult{{
		Command: command.Plan, RepoRelDir: project.Path, Workspace: "default",
		PlanSuccess: &models.PlanSuccess{PlanHash: save.PlanHash, TerraformOutput: "Plan: 1 to add, 0 to change, 0 to destroy."},
	}})
	Ok(t, err)
	for _, outcome := range []struct {
		command command.Name
		failure string
	}{
		{command.PolicyCheck, "approval required"},
		{command.ApprovePolicies, ""},
		{command.Apply, "retryable failure"},
	} {
		_, err = s.UpdatePullWithResults(p, []command.ProjectResult{{
			Command: outcome.command, RepoRelDir: project.Path, Workspace: "default", Failure: outcome.failure,
		}})
		Ok(t, err)
		got, err := s.PlanArtifact(p, project, "default")
		Ok(t, err)
		Assert(t, got != nil && got.PlanHash == save.PlanHash, "outcome %v discarded the reviewed plan", outcome)
	}
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{{Command: command.Apply, RepoRelDir: project.Path, Workspace: "default"}})
	Ok(t, err)
	got, err := s.PlanArtifact(p, project, "default")
	Ok(t, err)
	Assert(t, got == nil, "applied plan is still present")
}
