// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.
//
// Package db defines the database interface for Atlantis.
package db

import (
	"errors"
	"fmt"
	"time"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
)

//go:generate go tool mockgen -package mocks -destination mocks/mock_database.go . Database

// Database is an implementation of the database API we require.
type Database interface {
	TryLock(lock models.ProjectLock) (bool, models.ProjectLock, error)
	Unlock(project models.Project, workspace string) (*models.ProjectLock, error)
	UnlockIfOwnedByPull(project models.Project, workspace string, pullNum int) (*models.ProjectLock, error)
	List() ([]models.ProjectLock, error)
	GetLock(project models.Project, workspace string) (*models.ProjectLock, error)
	UnlockByPull(repoFullName string, pullNum int) ([]models.ProjectLock, error)
	UpdateProjectStatus(pull models.PullRequest, workspace string, repoRelDir string, newStatus models.ProjectPlanStatus) error
	GetPullStatus(pull models.PullRequest) (*models.PullStatus, error)
	DeletePullStatus(pull models.PullRequest) error
	UpdatePullWithResults(pull models.PullRequest, newResults []command.ProjectResult) (models.PullStatus, error)

	LockCommand(cmdName command.Name, lockTime time.Time) (*command.Lock, error)
	UnlockCommand(cmdName command.Name) error
	CheckCommandLock(cmdName command.Name) (*command.Lock, error)

	// Ping checks the database connection health.
	Ping() error
	Close() error
}

// LockKeyCodec provides opaque keys for stores with instance-scoped identities.
// Legacy stores keep their existing externally visible lock keys.
type LockKeyCodec interface {
	LockKey(models.Repo, models.Project, string) string
	ParseLockKey(string) (models.Repo, models.Project, string, error)
}

// RepoScopedLocks is implemented by stores that key locks by repository
// identity, including the VCS host, instead of the repository full name alone.
// Callers type-assert for it and fall back to the Database methods, which
// receive repo.FullName, when a store does not implement it.
type RepoScopedLocks interface {
	GetLockInRepo(repo models.Repo, project models.Project, workspace string) (*models.ProjectLock, error)
	UnlockInRepo(repo models.Repo, project models.Project, workspace string) (*models.ProjectLock, error)
	UnlockInRepoIfOwnedByPull(repo models.Repo, project models.Project, workspace string, pullNum int) (*models.ProjectLock, error)
	UnlockByPullInRepo(repo models.Repo, pullNum int) ([]models.ProjectLock, error)
}

var ErrExecutionClaimLost = errors.New("execution claim lost")

// ErrExecutionBusy rejects a claim that another execution owns or left uncertain.
// Stores return it as an *ExecutionBusyError that names the holder.
var ErrExecutionBusy = errors.New("pull request is locked by another command")

// ExecutionBusyError names the command holding a pull request's claim, in the
// wording of the legacy working-directory lock error.
type ExecutionBusyError struct {
	Requested, Holder, Revision string
	Pull                        int
	// Uncertain is set when the holder did not finish cleanly.
	Uncertain bool
}

func (e *ExecutionBusyError) Error() string {
	msg := fmt.Sprintf("cannot run %q: pull request %d is currently locked by %q", e.Requested, e.Pull, e.Holder)
	if e.Revision != "" {
		msg += " for commit " + e.Revision[:min(len(e.Revision), 7)]
	}
	if e.Uncertain {
		return msg + ", which did not finish cleanly.\nVerify that its Terraform and workflow processes have stopped, then run `atlantis unlock --confirm-stopped`"
	}
	return msg + ".\nWait until the previous command is complete and try again"
}

func (e *ExecutionBusyError) Unwrap() error { return ErrExecutionBusy }

// ErrClosePending keeps a claim held until its holder runs deferred close cleanup.
var ErrClosePending = errors.New("close cleanup is pending")

// ErrSyntheticPullCollision rejects reuse of a historical API identity.
var ErrSyntheticPullCollision = errors.New("synthetic API pull number already reserved")

// ExecutionStore fences mutations while work owns a pull execution claim.
type ExecutionStore interface {
	AcquireClaim(p models.PullRequest, executionID, commandName string) error
	AcquireCloseClaim(p models.PullRequest, executionID string) error
	CheckClaim(models.PullRequest) error
	CheckExecutionStopped(models.PullRequest) error
	DiscardPlans(models.PullRequest) error
	MarkUncertain(models.PullRequest) error
	ReleaseClaim(models.PullRequest) error
	FinishCloseCleanup(models.PullRequest) error
	CancelPull(models.PullRequest) error
	IsCancelled(models.PullRequest) (bool, error)
}

type JobReader interface {
	Job(string) (*models.Job, error)
}

type JobStore interface {
	JobReader
	AppendLogChunk(jobID string, content []byte) error
	ReadLogJournal(jobID string, offset, limit int64) (*models.LogStream, []byte, error)
	OpenPullJobs() ([]models.JobSummary, error)
	StartJob(models.Job) error
	FinishJob(id, executionID, state, message string) error
}
