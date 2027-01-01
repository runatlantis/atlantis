// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package sqlstore

import (
	"errors"
	"fmt"

	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/events/models"
	"gorm.io/gorm"
)

var _ db.JobStore = (*Store)(nil)

func (s *Store) StartJob(want models.Job) error {
	if want.Kind == "" {
		want.Kind = models.CommandJob
	}
	if want.Kind != models.CommandJob {
		return fmt.Errorf("invalid job kind")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		p, err := savePull(tx, want.Pull)
		if err != nil {
			return err
		}
		project, err := saveProject(tx, p.RepositoryID, want.Project.Path, want.Project.ProjectName, want.Workspace)
		if err != nil {
			return err
		}
		if err := s.guard(tx, want.Pull); err != nil {
			return err
		}
		// Serialize admission with cancellation.
		var stopped struct {
			Cancelled bool
		}
		if err := tx.Table("pulls").Select("cancelled").Where("id = ?", p.ID).Take(&stopped).Error; err != nil {
			return err
		}
		if stopped.Cancelled {
			return fmt.Errorf("execution cancelled")
		}
		startedAt := databaseTime(want.StartedAt)
		if want.StartedAt.IsZero() {
			startedAt, err = databaseNow(tx)
			if err != nil {
				return err
			}
		}
		row := job{Kind: want.Kind, ExecutionID: want.Pull.ExecutionID(), ID: want.ID, RepositoryID: p.RepositoryID, PullID: p.ID, ProjectID: &project.ID, Command: want.Command, SubCommand: want.SubCommand,
			Arguments: want.Arguments, Steps: want.Steps, Issuer: want.Issuer.Username, IssuerTeams: want.Issuer.Teams, Trigger: want.Trigger, Revision: want.Revision,
			State: "running", Private: want.Private, StartedAt: startedAt}
		if want.Command == "apply" || want.Command == "policy_check" {
			var producer string
			err := tx.Table("plan_artifacts AS a").Select("a.job_id").
				Joins("JOIN jobs AS j ON j.id = a.job_id").
				Where("a.pull_id = ? AND a.project_id = ? AND a.revision = ? AND a.base_branch = ? AND j.state = ?", p.ID, project.ID, want.Pull.HeadCommit, want.Pull.BaseBranch, "succeeded").
				Scan(&producer).Error
			if err != nil {
				return err
			}
			if producer != "" {
				row.PlanJobID = &producer
			}
		}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("creating job: %w", err)
		}
		return nil
	})
}

func (s *Store) FinishJob(id, executionID, state, message string) error {
	if state != "succeeded" && state != "failed" && state != "cancelled" && state != "interrupted" {
		return fmt.Errorf("invalid terminal job state %q", state)
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row job
		if err := tx.Where("id = ? AND execution_id = ?", id, executionID).Take(&row).Error; err != nil {
			return err
		}
		claim, err := lockClaim(tx, row.PullID)
		if err := checkExecutionClaim(claim, row.ExecutionID, err); err != nil {
			return err
		}
		now, err := databaseNow(tx)
		if err != nil {
			return err
		}
		result := tx.Model(&job{}).Where("id = ? AND state = ?", id, "running").Updates(map[string]any{"state": state, "error": message, "finished_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("job %q is no longer running", id)
		}
		return nil
	})
}

func loadJob(tx *gorm.DB, row job) (models.Job, error) {
	p, err := loadPull(tx, row.PullID)
	if err != nil {
		return models.Job{}, err
	}
	p.HeadCommit = row.Revision
	var selectedProject models.Project
	workspace := ""
	if row.ProjectID != nil {
		var project project
		if err := tx.Where("id = ?", *row.ProjectID).Take(&project).Error; err != nil {
			return models.Job{}, err
		}
		selectedProject = models.NewProject(p.BaseRepo.FullName, project.Directory, project.Name)
		workspace = project.Workspace
	}
	return models.Job{Kind: row.Kind, ID: row.ID, ExecutionID: row.ExecutionID, Pull: p, Project: selectedProject, Workspace: workspace,
		Command: row.Command, SubCommand: row.SubCommand, Arguments: row.Arguments, Steps: row.Steps, Issuer: models.User{Username: row.Issuer, Teams: row.IssuerTeams},
		Trigger: row.Trigger, Revision: row.Revision, State: row.State, Error: row.Error, Private: row.Private, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt}, nil
}
func (s *Store) Job(id string) (*models.Job, error) {
	var result models.Job
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var row job
		if err := tx.Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		var err error
		result, err = loadJob(tx, row)
		return err
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &result, err
}
