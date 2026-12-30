// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"testing"

	"github.com/google/uuid"

	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
)

func TestPlanArtifactsRequireClaimAndReplace(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	project := models.NewProject(p.BaseRepo.FullName, "env/dev", "")
	ErrContains(t, "claim", s.SavePlanArtifact(p, project, "default", artifacts.PlanArtifact{Content: []byte("plan")}))

	p = claimed(t, s, p)
	saveTestPlan(t, s, p, project, "default", artifacts.PlanArtifact{Content: []byte("first")})
	second := saveTestPlan(t, s, p, project, "default", artifacts.PlanArtifact{Content: []byte("second")})
	got, err := s.PlanArtifact(p, project, "default")
	Ok(t, err)
	Equals(t, "second", string(got.Content))
	Equals(t, "revision", got.Revision)

	other := models.NewProject(p.BaseRepo.FullName, "env/prod", "")
	saveTestPlan(t, s, p, other, "staging", artifacts.PlanArtifact{Content: []byte("prod")})
	all, err := s.PendingPlanArtifacts(p.BaseRepo, p.Num, nil)
	Ok(t, err)
	Equals(t, 2, len(all))
	Equals(t, "default", all[0].Workspace)
	Equals(t, "env/prod", all[1].Directory)

	p.BaseRepo.Execution = p.Execution
	var row planArtifact
	Ok(t, s.db.Where("job_id = ?", second).Take(&row).Error)
	Ok(t, s.DeletePlanArtifact(p.BaseRepo, p.Num, project, "default"))
	got, err = s.PlanArtifact(p, project, "default")
	Ok(t, err)
	Assert(t, got == nil, "deleted plan still present")
	Ok(t, s.DiscardPlansForReplan(p.BaseRepo, p.Num))
	all, err = s.PendingPlanArtifacts(p.BaseRepo, p.Num, nil)
	Ok(t, err)
	Equals(t, 0, len(all))
}

func TestGlobalReplanPreservesApprovalsAndAppliedProjects(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	_, err := s.UpdatePullWithResults(p, []command.ProjectResult{
		{Command: command.Plan, RepoRelDir: "a", Workspace: "default", PlanSuccess: &models.PlanSuccess{PlanHash: "old"}},
		{Command: command.Apply, RepoRelDir: "b", Workspace: "default"},
	})
	Ok(t, err)
	approved := command.ProjectResult{
		Command: command.ApprovePolicies, RepoRelDir: "a", Workspace: "default",
		PolicyCheckResults: &models.PolicyCheckResults{PolicySetResults: []models.PolicySetResult{{
			PolicySetName: "security", Approvals: []models.PolicySetApproval{{Approver: "alice"}},
		}}},
	}
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{approved})
	Ok(t, err)
	Ok(t, s.DiscardPlansForReplan(p.BaseRepo, p.Num))
	status, err := s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, models.DiscardedPlanStatus, status.Projects[0].Status)
	Equals(t, "", status.Projects[0].PlanHash)
	Equals(t, approved.PolicyStatus(), status.Projects[0].PolicyStatus)
	Equals(t, models.AppliedPlanStatus, status.Projects[1].Status)

	Ok(t, s.DiscardPlans(p))
	status, err = s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, 0, len(status.Projects[0].PolicyStatus))
}

func TestPendingPlanArtifactsForRevision(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	save := func(dir string) {
		t.Helper()
		project := models.NewProject(p.BaseRepo.FullName, dir, "")
		saveTestPlan(t, s, p, project, "default", artifacts.PlanArtifact{Content: []byte("plan")})
	}
	save("old-head")
	p.HeadCommit = "next"
	save("old-base")
	p.BaseBranch = "release"
	save("current")

	plans, err := s.PendingPlanArtifacts(p.BaseRepo, p.Num, &p)
	Ok(t, err)
	Equals(t, 1, len(plans))
	Equals(t, "current", plans[0].Directory)
	Assert(t, plans[0].Content == nil, "discovery loaded plan content")

	all, err := s.PendingPlanArtifacts(p.BaseRepo, p.Num, nil)
	Ok(t, err)
	Equals(t, 3, len(all))
}

func saveTestPlan(t *testing.T, s *Store, p models.PullRequest, project models.Project, workspace string, artifact artifacts.PlanArtifact) string {
	t.Helper()
	j := claimJob(p, uuid.NewString())
	j.Project, j.Workspace, j.Revision = project, workspace, p.HeadCommit
	Ok(t, s.StartJob(j))
	artifact.PlanJobID = j.ID
	Ok(t, s.SavePlanArtifact(p, project, workspace, artifact))
	Ok(t, s.FinishJob(j.ID, p.ExecutionID(), "succeeded", ""))
	return j.ID
}

func TestPlanArtifactRequiresSuccessfulJob(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	j := claimJob(p, uuid.NewString())
	j.Revision = p.HeadCommit
	Ok(t, s.StartJob(j))
	Ok(t, s.SavePlanArtifact(p, j.Project, j.Workspace, artifacts.PlanArtifact{PlanJobID: j.ID, Content: []byte("plan")}))
	Ok(t, s.FinishJob(j.ID, p.ExecutionID(), "failed", "failed"))
	got, err := s.PlanArtifact(p, j.Project, j.Workspace)
	Ok(t, err)
	Assert(t, got == nil, "returned a failed job's plan")
	plans, err := s.PendingPlanArtifacts(p.BaseRepo, p.Num, &p)
	Ok(t, err)
	Equals(t, 0, len(plans))
}

func TestPlanArchiveContentIsNullableButRequiredOnSave(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	j := claimJob(p, "plan")
	previous := saveTestPlan(t, s, p, j.Project, j.Workspace, artifacts.PlanArtifact{Content: []byte("plan")})
	Ok(t, s.StartJob(j))
	ErrContains(t, "missing plan archive content", s.SavePlanArtifact(p, j.Project, j.Workspace, artifacts.PlanArtifact{PlanJobID: j.ID}))
	got, err := s.PlanArtifact(p, j.Project, j.Workspace)
	Ok(t, err)
	Equals(t, "plan", string(got.Content))

	Ok(t, s.db.Exec("UPDATE plan_artifacts SET content = NULL WHERE job_id = ?", previous).Error)
	got, err = s.PlanArtifact(p, j.Project, j.Workspace)
	Ok(t, err)
	Assert(t, got != nil && got.Content == nil, "expected a saved plan with NULL content")
}

func TestJobsKeepPlanJobAfterReplacement(t *testing.T) {
	s := conformanceStore(t)
	p := claimed(t, s, claimPull())
	j := claimJob(p, "policy")
	saved := artifacts.PlanArtifact{Content: []byte("plan")}
	first := saveTestPlan(t, s, p, j.Project, j.Workspace, saved)
	j.Command = "policy_check"
	Ok(t, s.StartJob(j))
	Ok(t, s.FinishJob(j.ID, p.ExecutionID(), "succeeded", ""))
	second := saveTestPlan(t, s, p, j.Project, j.Workspace, saved)
	// A failed apply keeps the plan, so its retry links to the same job.
	j.ID, j.Command = "failed-apply", "apply"
	Ok(t, s.StartJob(j))
	Ok(t, s.FinishJob(j.ID, p.ExecutionID(), "failed", "command failed"))
	j.ID = "apply"
	Ok(t, s.StartJob(j))
	Ok(t, s.FinishJob(j.ID, p.ExecutionID(), "succeeded", ""))
	Ok(t, s.DeletePlanArtifact(p.BaseRepo, p.Num, j.Project, j.Workspace))
	for id, want := range map[string]string{"policy": first, "failed-apply": second, "apply": second} {
		var got job
		Ok(t, s.db.Where("id = ?", id).Take(&got).Error)
		Equals(t, &want, got.PlanJobID)
	}
}
