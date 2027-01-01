// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"errors"
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/core/boltdb"
	"github.com/runatlantis/atlantis/server/core/locking"
	lockmocks "github.com/runatlantis/atlantis/server/core/locking/mocks"
	"github.com/runatlantis/atlantis/server/core/planstore"
	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
	"go.uber.org/mock/gomock"
)

func TestDeleteLock_LockerErr(t *testing.T) {
	t.Log("If there is an error retrieving the lock, we return the error")
	logger := logging.NewNoopLogger(t)
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	l.EXPECT().Unlock("id").Return(nil, errors.New("err"))
	dlc := events.DefaultDeleteLockCommand{Locker: l}
	_, err := dlc.DeleteLock(logger, "id")
	ErrEquals(t, "err", err)
}

func TestDeleteLock_None(t *testing.T) {
	t.Log("If there is no lock at that ID we return nil")
	logger := logging.NewNoopLogger(t)
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	l.EXPECT().Unlock("id").Return(nil, nil)
	dlc := events.DefaultDeleteLockCommand{Locker: l}
	lock, err := dlc.DeleteLock(logger, "id")
	Ok(t, err)
	Assert(t, lock == nil, "lock was not nil")
}

func TestDeleteLock_Success(t *testing.T) {
	t.Log("Delete lock deletes successfully the plan file")
	logger := logging.NewNoopLogger(t)
	RegisterMockTestingT(t) // needed for pegomock WorkingDir mock
	workspace := "workspace"
	path := "path"
	projectName := ""
	pull := models.PullRequest{
		BaseRepo: models.Repo{FullName: "owner/repo"},
	}
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	l.EXPECT().Unlock("id").Return(&models.ProjectLock{
		Pull:      pull,
		Workspace: workspace,
		Project: models.Project{
			Path:         path,
			RepoFullName: pull.BaseRepo.FullName,
		},
	}, nil)
	workingDir := events.NewMockWorkingDir()
	workingDirLocker := events.NewDefaultWorkingDirLocker()
	tmp := t.TempDir()
	db, err := boltdb.New(tmp)
	t.Cleanup(func() {
		db.Close()
	})
	Ok(t, err)
	dlc := events.DefaultDeleteLockCommand{
		Locker:           l,
		Database:         db,
		WorkingDirLocker: workingDirLocker,
		WorkingDir:       workingDir,
	}
	lock, err := dlc.DeleteLock(logger, "id")
	Ok(t, err)
	Assert(t, lock != nil, "lock was nil")
	workingDir.VerifyWasCalledOnce().DeletePlan(Any[logging.SimpleLogging](), Eq(pull.BaseRepo), Eq(pull), Eq(workspace),
		Eq(path), Eq(projectName))
}

func TestDeleteLocksByPull_LockerErr(t *testing.T) {
	t.Log("If there is an error retrieving the lock, returned a failed status")
	logger := logging.NewNoopLogger(t)
	repoName := "reponame"
	pullNum := 2
	RegisterMockTestingT(t) // needed for pegomock WorkingDir mock
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	workingDir := events.NewMockWorkingDir()
	l.EXPECT().UnlockByPull(models.Repo{FullName: repoName}, pullNum).Return(nil, errors.New("err"))
	dlc := events.DefaultDeleteLockCommand{
		Locker:     l,
		WorkingDir: workingDir,
	}
	_, err := dlc.DeleteLocksByPull(logger, models.Repo{FullName: repoName}, pullNum)
	ErrEquals(t, "err", err)
	workingDir.VerifyWasCalled(Never()).DeletePlan(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](),
		Any[string](), Any[string](), Any[string]())
}

func TestDeleteLocksByPull_None(t *testing.T) {
	t.Log("If there is no lock at that ID there is no error")
	logger := logging.NewNoopLogger(t)
	repoName := "reponame"
	pullNum := 2
	RegisterMockTestingT(t) // needed for pegomock WorkingDir mock
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	workingDir := events.NewMockWorkingDir()
	l.EXPECT().UnlockByPull(models.Repo{FullName: repoName}, pullNum).Return([]models.ProjectLock{}, nil)
	dlc := events.DefaultDeleteLockCommand{
		Locker:     l,
		WorkingDir: workingDir,
	}
	_, err := dlc.DeleteLocksByPull(logger, models.Repo{FullName: repoName}, pullNum)
	Ok(t, err)
	workingDir.VerifyWasCalled(Never()).DeletePlan(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](),
		Any[string](), Any[string](), Any[string]())
}

func TestDeleteLocksByPull_SingleSuccess(t *testing.T) {
	t.Log("If a single lock is successfully deleted")
	logger := logging.NewNoopLogger(t)
	repoName := "reponame"
	pullNum := 2
	path := "."
	workspace := "default"
	projectName := "projectname"

	RegisterMockTestingT(t) // needed for pegomock WorkingDir mock
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	workingDir := events.NewMockWorkingDir()
	pull := models.PullRequest{
		BaseRepo: models.Repo{FullName: repoName},
		Num:      pullNum,
	}
	l.EXPECT().UnlockByPull(models.Repo{FullName: repoName}, pullNum).Return([]models.ProjectLock{
		{
			Pull:      pull,
			Workspace: workspace,
			Project: models.Project{
				Path:         path,
				RepoFullName: pull.BaseRepo.FullName,
				ProjectName:  projectName,
			},
		},
	}, nil,
	)
	dlc := events.DefaultDeleteLockCommand{
		Locker:     l,
		WorkingDir: workingDir,
	}
	_, err := dlc.DeleteLocksByPull(logger, models.Repo{FullName: repoName}, pullNum)
	Ok(t, err)
	workingDir.VerifyWasCalled(Once()).DeletePlan(Any[logging.SimpleLogging](), Eq(pull.BaseRepo), Eq(pull), Eq(workspace),
		Eq(path), Eq(projectName))
}

func TestDeleteLocksByPull_MultipleSuccess(t *testing.T) {
	t.Log("If multiple locks are successfully deleted")
	logger := logging.NewNoopLogger(t)
	repoName := "reponame"
	pullNum := 2
	path1 := "path1"
	path2 := "path2"
	workspace := "default"
	projectName := ""

	RegisterMockTestingT(t) // needed for pegomock WorkingDir mock
	ctrl := gomock.NewController(t)
	l := lockmocks.NewMockLocker(ctrl)
	workingDir := events.NewMockWorkingDir()
	pull := models.PullRequest{
		BaseRepo: models.Repo{FullName: repoName},
		Num:      pullNum,
	}
	l.EXPECT().UnlockByPull(models.Repo{FullName: repoName}, pullNum).Return([]models.ProjectLock{
		{
			Pull:      pull,
			Workspace: workspace,
			Project: models.Project{
				Path:         path1,
				RepoFullName: pull.BaseRepo.FullName,
			},
		},
		{
			Pull:      pull,
			Workspace: workspace,
			Project: models.Project{
				Path:         path2,
				RepoFullName: pull.BaseRepo.FullName,
			},
		},
	}, nil,
	)
	dlc := events.DefaultDeleteLockCommand{
		Locker:     l,
		WorkingDir: workingDir,
	}
	_, err := dlc.DeleteLocksByPull(logger, models.Repo{FullName: repoName}, pullNum)
	Ok(t, err)
	workingDir.VerifyWasCalled(Once()).DeletePlan(logger, pull.BaseRepo, pull, workspace, path1, projectName)
	workingDir.VerifyWasCalled(Once()).DeletePlan(logger, pull.BaseRepo, pull, workspace, path2, projectName)
}

func TestDeleteLocksByPullDiscardsExternalPlansAfterLocalCleanup(t *testing.T) {
	repo := models.Repo{FullName: "team/infra", Owner: "team", Name: "infra"}
	const pullNum = 2
	locker := lockmocks.NewMockLocker(gomock.NewController(t))
	locker.EXPECT().UnlockByPull(repo, pullNum).Return(nil, nil)
	external := &recordingExternalPlanStore{}
	localDeleted := false
	dlc := events.DefaultDeleteLockCommand{
		Locker:    locker,
		PlanStore: external,
		DeleteSavedPlans: func(r models.Repo, number int) error {
			Equals(t, repo, r)
			Equals(t, pullNum, number)
			Assert(t, external.deletedPull == 0, "external cleanup ran before local cleanup")
			localDeleted = true
			return nil
		},
	}
	_, err := dlc.DeleteLocksByPull(logging.NewNoopLogger(t), repo, pullNum)
	Ok(t, err)
	Assert(t, localDeleted, "local plans were not deleted")
	Equals(t, pullNum, external.deletedPull)
	Equals(t, repo.FullName, external.deletedRepo)
}

type recordingExternalPlanStore struct {
	planstore.PlanStore
	deletedRepo string
	deletedPull int
}

func (s *recordingExternalPlanStore) DeleteForPull(owner, repo string, pullNum int) error {
	s.deletedRepo = owner + "/" + repo
	s.deletedPull = pullNum
	return nil
}

func TestDeleteLocksByPullKeepsPlansWithoutClaim(t *testing.T) {
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { Ok(t, store.Close()) })
	repo := models.Repo{FullName: "team/infra"}
	pull := models.PullRequest{Num: 2, BaseRepo: repo}
	Ok(t, store.AcquireClaim(pull, "active-command", "plan"))
	dlc := events.DefaultDeleteLockCommand{
		Execution: &events.ExecutionCoordinator{Store: store},
		Locker:    locking.NewClient(store),
		DeleteSavedPlans: func(models.Repo, int) error {
			t.Fatal("deleted plans without owning the execution claim")
			return nil
		},
	}

	_, err = dlc.DeleteLocksByPull(logging.NewNoopLogger(t), repo, pull.Num)
	ErrContains(t, "execution claim lost", err)
}

func TestDurableDeleteLockUsesPullClaim(t *testing.T) {
	RegisterMockTestingT(t)
	store, err := sqlstore.OpenServer(t.TempDir())
	Ok(t, err)
	t.Cleanup(func() { Ok(t, store.Close()) })
	repo := models.Repo{FullName: "team/infra"}
	pull := models.PullRequest{Num: 2, BaseRepo: repo, Execution: &models.Execution{ID: "plan"}}
	project := models.NewProject(repo.FullName, ".", "infra")
	const workspace = "default"
	Ok(t, store.AcquireClaim(pull, pull.ExecutionID(), "plan"))
	locker := locking.NewClient(store)
	held, err := locker.TryLock(project, workspace, pull, models.User{})
	Ok(t, err)
	Assert(t, held.LockAcquired, "project lock was not acquired")
	Ok(t, store.ReleaseClaim(pull))

	workingDir := events.NewMockWorkingDir()
	dlc := events.DefaultDeleteLockCommand{
		Execution: &events.ExecutionCoordinator{Store: store},
		Locker:    locker, WorkingDir: workingDir,
	}
	released, err := dlc.DeleteLock(logging.NewNoopLogger(t), held.LockKey)
	Ok(t, err)
	Assert(t, released != nil, "project lock was not released")
	workingDir.VerifyWasCalled(Once()).DeletePlan(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](), Eq(workspace), Eq(project.Path), Eq(project.ProjectName))
	current, err := locker.GetLock(held.LockKey)
	Ok(t, err)
	Assert(t, current == nil, "project lock remained after unlock")
}
