// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"errors"

	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/events/models"
	"gorm.io/gorm"
)

var _ artifacts.PlanRecords = (*Store)(nil)

type planArtifact struct {
	JobID        string `gorm:"primaryKey;autoIncrement:false"`
	PullID       string
	ProjectID    string
	RepositoryID string
	Revision     string
	BaseBranch   string
	BaseCommit   string
	BuiltInPlan  bool
	PlanHash     string
	ArchiveHash  string
	Content      []byte
}

// SavePlanArtifact replaces the project's saved plan. Like status writes, it
// requires the live execution claim.
func (s *Store) SavePlanArtifact(p models.PullRequest, project models.Project, workspace string, saved artifacts.PlanArtifact) error {
	if len(saved.Content) == 0 {
		return errors.New("missing plan archive content")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.guard(tx, p); err != nil {
			return err
		}
		row, err := savePull(tx, p)
		if err != nil {
			return err
		}
		target, err := saveProject(tx, row.RepositoryID, project.Path, project.ProjectName, workspace)
		if err != nil {
			return err
		}
		var producer job
		if err := tx.Select("id").
			Where("id = ? AND execution_id = ? AND pull_id = ? AND project_id = ?", saved.PlanJobID, p.ExecutionID(), row.ID, target.ID).
			Where("command = ? AND state = ? AND revision = ?", "plan", "running", p.HeadCommit).
			Take(&producer).Error; err != nil {
			return err
		}
		artifact := planArtifact{
			PullID: row.ID, ProjectID: target.ID, RepositoryID: row.RepositoryID,
			Revision: p.HeadCommit, BaseBranch: p.BaseBranch, JobID: producer.ID,
			BaseCommit: saved.BaseCommit, BuiltInPlan: saved.BuiltInPlan,
			PlanHash: saved.PlanHash, ArchiveHash: saved.ArchiveHash, Content: saved.Content,
		}
		if err := tx.Where("pull_id = ? AND project_id = ?", row.ID, target.ID).Delete(&planArtifact{}).Error; err != nil {
			return err
		}
		return tx.Create(&artifact).Error
	})
}

// PlanArtifact returns the project's saved plan, or nil when there is none.
func (s *Store) PlanArtifact(p models.PullRequest, project models.Project, workspace string) (*artifacts.PlanArtifact, error) {
	var row planArtifact
	err := projectPlanArtifact(s.db, p.BaseRepo, p.Num, project, workspace).
		Where("EXISTS (SELECT 1 FROM jobs WHERE jobs.id = plan_artifacts.job_id AND jobs.state = ?)", "succeeded").
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &artifacts.PlanArtifact{
		Directory: project.Path, ProjectName: project.ProjectName, Workspace: workspace,
		Revision: row.Revision, BaseBranch: row.BaseBranch, BaseCommit: row.BaseCommit,
		BuiltInPlan: row.BuiltInPlan, PlanHash: row.PlanHash, ArchiveHash: row.ArchiveHash, Content: row.Content,
	}, nil
}

// PendingPlanArtifacts lists plan metadata for the given head and base branch.
// A nil revision includes all revisions for cleanup.
func (s *Store) PendingPlanArtifacts(repo models.Repo, number int, revision *models.PullRequest) ([]artifacts.PlanArtifact, error) {
	query := s.db.Table("plan_artifacts").
		Select("projects.directory, projects.name AS project_name, projects.workspace, plan_artifacts.revision, plan_artifacts.base_branch, plan_artifacts.plan_hash").
		Joins("JOIN projects ON projects.id = plan_artifacts.project_id").
		Where("plan_artifacts.pull_id IN (?)", pullIDs(s.db, repo, number))
	if revision != nil {
		query = query.Joins("JOIN jobs ON jobs.id = plan_artifacts.job_id AND jobs.state = ?", "succeeded").
			Where("plan_artifacts.revision = ? AND plan_artifacts.base_branch = ?", revision.HeadCommit, revision.BaseBranch)
	}
	var plans []artifacts.PlanArtifact
	err := query.Order("projects.workspace, projects.directory, projects.name").Scan(&plans).Error
	return plans, err
}

// DiscardPlansForReplan discards unapplied plans and retains approvals for the next policy check.
func (s *Store) DiscardPlansForReplan(repo models.Repo, number int) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.guard(tx, models.PullRequest{BaseRepo: repo, Num: number, Execution: repo.Execution}); err != nil {
			return err
		}
		return discardPlans(tx, pullIDs(tx, repo, number), false)
	})
}

func discardSupersededPlans(tx *gorm.DB, pullID any, p models.PullRequest) error {
	return tx.Where("pull_id IN (?) AND (revision <> ? OR (? <> '' AND base_branch <> ?))",
		pullID, p.HeadCommit, p.BaseBranch, p.BaseBranch).Delete(&planArtifact{}).Error
}

func deletePlanArtifacts(tx *gorm.DB, pullID any) error {
	return tx.Where("pull_id IN (?)", pullID).Delete(&planArtifact{}).Error
}

// DeletePlanArtifact discards one project's saved plan.
func (s *Store) DeletePlanArtifact(repo models.Repo, number int, project models.Project, workspace string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.guard(tx, models.PullRequest{BaseRepo: repo, Num: number, Execution: repo.Execution}); err != nil {
			return err
		}
		return projectPlanArtifact(tx, repo, number, project, workspace).Delete(&planArtifact{}).Error
	})
}

func projectPlanArtifact(tx *gorm.DB, repo models.Repo, number int, project models.Project, workspace string) *gorm.DB {
	return tx.Where("pull_id IN (?) AND project_id IN (?)", pullIDs(tx, repo, number), projectIDs(tx, repo, project, workspace))
}
