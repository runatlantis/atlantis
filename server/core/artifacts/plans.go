// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package artifacts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
)

// PlanArtifact is one project's completed plan. Content holds the ZIP archive.
// PlanHash is empty when the workflow wrote no plan file to the archive.
type PlanArtifact struct {
	Directory, ProjectName, Workspace string
	Revision, BaseBranch, BaseCommit  string
	BuiltInPlan                       bool
	PlanHash                          string
	PlanJobID, ArchiveHash            string
	Content                           []byte
}

// PlanRecords stores saved plans.
type PlanRecords interface {
	SavePlanArtifact(models.PullRequest, models.Project, string, PlanArtifact) error
	PlanArtifact(models.PullRequest, models.Project, string) (*PlanArtifact, error)
	PendingPlanArtifacts(models.Repo, int, *models.PullRequest) ([]PlanArtifact, error)
	DiscardPlansForReplan(models.Repo, int) error
	DeletePlanArtifact(models.Repo, int, models.Project, string) error
}

// PlanService saves completed plans for durable storage. Workflow steps still
// read and write local files. The project runner saves the plan at the end of
// the plan stage and restores it before apply.
type PlanService struct {
	Records PlanRecords
}

// Save captures only the producing job's artifact directory.
func (s *PlanService) Save(ctx command.ProjectContext, planPath, hash string) error {
	dir, name := filepath.Dir(planPath), filepath.Base(planPath)
	content, err := packArtifacts(dir, name, hash)
	if err != nil {
		return err
	}
	return s.Records.SavePlanArtifact(ctx.Pull, ctxProject(ctx), ctx.Workspace, PlanArtifact{
		Revision: ctx.Pull.HeadCommit, BaseBranch: ctx.Pull.BaseBranch, BaseCommit: ctx.PlanBaseCommit,
		BuiltInPlan: ctx.BuiltInPlan, PlanJobID: ctx.JobID,
		PlanHash: hash, Content: content, ArchiveHash: sha256Hex(content),
	})
}

// RestorePlan replaces the local artifact directory with the saved plan. A nil
// artifact means no plan is saved, which leaves the directory empty.
func RestorePlan(ctx command.ProjectContext, artifact *PlanArtifact, planPath string) error {
	dir, name := filepath.Dir(planPath), filepath.Base(planPath)
	if ctx.ArtifactsDir == "" || dir != ctx.ArtifactsDir {
		return errors.New("unexpected plan directory")
	}
	info, err := os.Lstat(dir)
	if err == nil && !info.IsDir() {
		return errors.New("invalid artifact directory")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if artifact == nil {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		// Custom apply steps can still write here, for example to $SHOWFILE.
		return os.Mkdir(dir, 0700)
	}
	if artifact.Revision != ctx.Pull.HeadCommit || artifact.BaseBranch != ctx.Pull.BaseBranch {
		return errors.New("saved plan is from another commit; run `atlantis plan` again")
	}
	if sha256Hex(artifact.Content) != artifact.ArchiveHash {
		return errors.New("saved archive does not match its recorded hash; run `atlantis plan` again")
	}
	project := filepath.Dir(dir)
	stage, err := os.MkdirTemp(project, ".atlantis-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := unpackArtifacts(artifact.Content, stage); err != nil {
		return fmt.Errorf("restoring plan artifacts: %w", err)
	}
	if artifact.PlanHash != "" {
		plan, err := readPlanFile(stage, name)
		if err != nil {
			return err
		}
		if sha256Hex(plan) != artifact.PlanHash {
			return errors.New("saved plan does not match its recorded hash; run `atlantis plan` again")
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(stage, dir)
}

// Discard deletes the project's saved plan. Local files are left in place.
func (s *PlanService) Discard(ctx command.ProjectContext) error {
	repo := ctx.Pull.BaseRepo
	repo.Execution = ctx.Pull.Execution
	return s.Records.DeletePlanArtifact(repo, ctx.Pull.Num, ctxProject(ctx), ctx.Workspace)
}

func ctxProject(ctx command.ProjectContext) models.Project {
	return models.NewProject(ctx.BaseRepo.FullName, ctx.RepoRelDir, ctx.ProjectName)
}

func sha256Hex(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

func readPlanFile(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxArchiveBytes {
		return nil, errors.New("plan exceeds archive size limit")
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", name)
	}
	return root.ReadFile(name)
}
