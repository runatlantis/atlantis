// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"fmt"
	"testing"

	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
	"gorm.io/gorm"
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

// Same-revision checkpoints must update only affected project rows. Rewriting
// the whole set makes wide plans quadratic in SQL writes.
func TestSameRevisionStatusUpdatesDoNotDeletePriorProjects(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "delta-status"}
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	first := command.ProjectResult{RepoRelDir: "first", Workspace: "default", PlanSuccess: &models.PlanSuccess{}}
	second := command.ProjectResult{RepoRelDir: "second", Workspace: "default", PlanSuccess: &models.PlanSuccess{}}
	_, err := s.UpdatePullWithResults(p, []command.ProjectResult{first})
	Ok(t, err)
	Ok(t, s.db.Exec("CREATE TRIGGER reject_status_rewrite BEFORE DELETE ON project_statuses BEGIN SELECT RAISE(ABORT, 'full status rewrite'); END").Error)
	Ok(t, s.db.Exec("CREATE TRIGGER reject_unchanged_project_update BEFORE UPDATE ON project_statuses WHEN OLD.position = 0 BEGIN SELECT RAISE(ABORT, 'untouched project updated'); END").Error)
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{second})
	Ok(t, err)
	Ok(t, s.db.Exec("DROP TRIGGER reject_unchanged_project_update").Error)
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{first})
	Ok(t, err)
	got, err := s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, 2, len(got.Projects))
	Equals(t, "first", got.Projects[0].RepoRelDir)
	Equals(t, "second", got.Projects[1].RepoRelDir)
}

func TestSameRevisionStatusUpdatesAreAtomic(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "atomic-status"}
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	first := command.ProjectResult{RepoRelDir: "first", Workspace: "default", PlanSuccess: &models.PlanSuccess{}}
	second := command.ProjectResult{RepoRelDir: "second", Workspace: "default", PlanSuccess: &models.PlanSuccess{}}
	_, err := s.UpdatePullWithResults(p, []command.ProjectResult{first})
	Ok(t, err)
	Ok(t, s.db.Exec("CREATE TRIGGER reject_second_status BEFORE INSERT ON project_statuses WHEN NEW.position = 1 BEGIN SELECT RAISE(ABORT, 'disk write failed'); END").Error)
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{second})
	Assert(t, err != nil, "failed checkpoint must not be reported durable")
	stored, err := s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, 1, len(stored.Projects))
	Equals(t, "first", stored.Projects[0].RepoRelDir)
	Ok(t, s.db.Exec("DROP TRIGGER reject_second_status").Error)
	_, err = s.UpdatePullWithResults(p, []command.ProjectResult{second})
	Ok(t, err)
	stored, err = s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, 2, len(stored.Projects))
	Equals(t, "first", stored.Projects[0].RepoRelDir)
	Equals(t, "second", stored.Projects[1].RepoRelDir)
}

func TestWideStatusReadUsesBoundedQueries(t *testing.T) {
	s := conformanceStore(t)
	p := claimPull()
	p.Execution = &models.Execution{ID: "wide-status"}
	Ok(t, s.AcquireClaim(p, p.ExecutionID(), "plan"))
	var results []command.ProjectResult
	for i := range 40 {
		results = append(results, command.ProjectResult{RepoRelDir: fmt.Sprintf("project-%d", i), Workspace: "default", PlanSuccess: &models.PlanSuccess{}})
	}
	_, err := s.UpdatePullWithResults(p, results)
	Ok(t, err)
	queries := 0
	Ok(t, s.db.Callback().Query().Before("gorm:query").Register("count_status_reads", func(*gorm.DB) { queries++ }))
	got, err := s.GetPullStatus(p)
	Ok(t, err)
	Equals(t, 40, len(got.Projects))
	Assert(t, queries <= 10, "status read used %d SQL queries for 40 projects", queries)
}

func BenchmarkSequentialPlanCheckpoints1571(b *testing.B) {
	for range b.N {
		s, err := OpenServer(b.TempDir())
		if err != nil {
			b.Fatal(err)
		}
		p := claimPull()
		p.Execution = &models.Execution{ID: "wide-plan-benchmark"}
		if err := s.AcquireClaim(p, p.ExecutionID(), "plan"); err != nil {
			b.Fatal(err)
		}
		if err := s.db.Exec("CREATE TRIGGER reject_status_rewrite BEFORE DELETE ON project_statuses BEGIN SELECT RAISE(ABORT, 'full status rewrite'); END").Error; err != nil {
			b.Fatal(err)
		}
		for i := range 1571 {
			result := command.ProjectResult{RepoRelDir: fmt.Sprintf("project-%d", i), Workspace: "default", PlanSuccess: &models.PlanSuccess{}}
			if _, err := s.UpdatePullWithResults(p, []command.ProjectResult{result}); err != nil {
				b.Fatal(err)
			}
		}
		var count int64
		if err := s.db.Model(&projectStatus{}).Count(&count).Error; err != nil || count != 1571 {
			b.Fatalf("stored %d project statuses: %v", count, err)
		}
		if err := s.Close(); err != nil {
			b.Fatal(err)
		}
	}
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
