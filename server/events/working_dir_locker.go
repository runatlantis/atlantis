// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package events

import (
	"fmt"
	"strings"
	"sync"

	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
)

//go:generate go tool pegomock generate --package mocks -o mocks/mock_working_dir_locker.go WorkingDirLocker

// WorkingDirLocker is used to prevent multiple commands from executing
// at the same time for a single repo, pull, and workspace. We need to prevent
// this from happening because a specific repo/pull/workspace has a single workspace
// on disk and we haven't written Atlantis (yet) to handle concurrent execution
// within this workspace.
type WorkingDirLockMetadata struct {
	HeadCommit string
	CommitURL  string
	JobURL     string
}

type workingDirLockError struct {
	message      string
	metadata     WorkingDirLockMetadata
	multipleJobs bool
}

func (e *workingDirLockError) Error() string {
	return e.message
}

type workingDirLock struct {
	Command command.Name
	WorkingDirLockMetadata
}

type WorkingDirLocker interface {
	// TryLockPull tries to acquire a pull-level lock for a command. It is used to
	// coordinate commands that can make pull-wide plan state inconsistent.
	TryLockPull(repoFullName string, pullNum int, cmdName command.Name, metadata WorkingDirLockMetadata) (func(), error)
	// TryLock tries to acquire a lock for this repo, pull, workspace, and path.
	// It returns a function that should be used to unlock the workspace and
	// an error if the workspace is already locked. The error is expected to
	// be printed to the pull request.
	TryLock(repoFullName string, pullNum int, workspace string, path string, projectName string, cmdName command.Name, metadata WorkingDirLockMetadata) (func(), error)
	// HasCommandLock reports whether this pull request has an active lock for cmdName.
	HasCommandLock(repoFullName string, pullNum int, cmdName command.Name) bool
	// UnlockByPull unlocks all workspaces for a specific pull request
	UnlockByPull(repoFullName string, pullNum int)
}

// DefaultWorkingDirLocker implements WorkingDirLocker.
type DefaultWorkingDirLocker struct {
	// mutex prevents against multiple threads calling functions on this struct
	// concurrently. It's only used for entry/exit to each function.
	mutex sync.Mutex
	// locks is a map of workspaces and their owning command metadata.
	locks lockTable
}

// NewDefaultWorkingDirLocker is a constructor.
func NewDefaultWorkingDirLocker() *DefaultWorkingDirLocker {
	return &DefaultWorkingDirLocker{locks: make(lockTable)}
}

func (d *DefaultWorkingDirLocker) TryLock(repoFullName string, pullNum int, workspace string, path string, projectName string, cmdName command.Name, metadata WorkingDirLockMetadata) (func(), error) {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	workspaceKey := workingDirWorkspaceKey(repoFullName, pullNum, workspace, path, projectName)
	if err := d.locks.workspaceConflict(workspaceKey, workspace, path, cmdName); err != nil {
		return func() {}, err
	}
	d.locks[workspaceKey] = workingDirLock{Command: cmdName, WorkingDirLockMetadata: metadata}
	return func() {
		d.unlock(repoFullName, pullNum, workspace, path, projectName)
	}, nil
}

func (d *DefaultWorkingDirLocker) TryLockPull(repoFullName string, pullNum int, cmdName command.Name, metadata WorkingDirLockMetadata) (func(), error) {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	if err := d.locks.pullConflict(repoFullName, pullNum, cmdName, metadata); err != nil {
		return func() {}, err
	}
	d.locks[workingDirPullKey(repoFullName, pullNum)] = workingDirLock{Command: cmdName, WorkingDirLockMetadata: metadata}
	return func() {
		d.unlockPull(repoFullName, pullNum)
	}, nil
}

func (d *DefaultWorkingDirLocker) HasCommandLock(repoFullName string, pullNum int, cmdName command.Name) bool {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	_, exists := d.locks.findCommandLock(repoFullName, pullNum, cmdName, "")
	return exists
}

// lockTable maps lock keys (see workingDirWorkspaceKey and workingDirPullKey)
// to the command holding them. It holds the conflict rules shared by every
// WorkingDirLocker implementation, so the in-memory and the Redis-backed
// lockers make the same decisions and return the same errors.
type lockTable map[string]workingDirLock

// workspaceConflict returns the error to show on the pull request when
// workspaceKey is already locked, or nil when it is free.
func (t lockTable) workspaceConflict(workspaceKey string, workspace string, path string, cmdName command.Name) error {
	currentLock, exists := t[workspaceKey]
	if !exists {
		return nil
	}
	return &workingDirLockError{
		message: fmt.Sprintf("cannot run %q: the %s workspace at path %s is currently locked for this pull request by %q%s.\n"+
			"Wait until the previous command is complete and try again", cmdName, workspace, path, currentLock.Command, formatCommitSuffix(currentLock)),
		metadata: currentLock.WorkingDirLockMetadata,
	}
}

// pullConflict returns the error to show on the pull request when a
// pull-level lock for cmdName cannot be taken, or nil when it can.
func (t lockTable) pullConflict(repoFullName string, pullNum int, cmdName command.Name, metadata WorkingDirLockMetadata) error {
	if currentLock, exists := t[workingDirPullKey(repoFullName, pullNum)]; exists {
		return t.pullLockError(repoFullName, pullNum, cmdName, currentLock)
	}
	currentLock, exists := t.findCommandLock(repoFullName, pullNum, command.Plan, metadata.HeadCommit)
	if !exists && metadata.HeadCommit != "" {
		currentLock, exists = t.findCommandLock(repoFullName, pullNum, command.Plan, "")
	}
	if exists {
		return t.pullLockError(repoFullName, pullNum, cmdName, currentLock)
	}
	return nil
}

func (t lockTable) findCommandLock(repoFullName string, pullNum int, cmdName command.Name, headCommit string) (workingDirLock, bool) {
	prefix := workingDirPullLockPrefix(repoFullName, pullNum)
	var match workingDirLock
	var matchKey string
	for key, currentLock := range t {
		if strings.HasPrefix(key, prefix) && currentLock.Command == cmdName && (headCommit == "" || currentLock.HeadCommit == headCommit) && (matchKey == "" || key < matchKey) {
			match = currentLock
			matchKey = key
		}
	}
	return match, matchKey != ""
}

func (t lockTable) pullLockError(repoFullName string, pullNum int, cmdName command.Name, currentLock workingDirLock) error {
	metadata := currentLock.WorkingDirLockMetadata
	metadata.JobURL = ""
	jobURLs := make(map[string]struct{})
	prefix := workingDirPullLockPrefix(repoFullName, pullNum)
	pullKey := workingDirPullKey(repoFullName, pullNum)
	for key, lock := range t {
		if key != pullKey && strings.HasPrefix(key, prefix) && lock.Command == currentLock.Command && lock.HeadCommit == currentLock.HeadCommit && lock.JobURL != "" {
			jobURLs[lock.JobURL] = struct{}{}
		}
	}

	multipleJobs := len(jobURLs) > 1
	if len(jobURLs) == 1 {
		for jobURL := range jobURLs {
			metadata.JobURL = jobURL
		}
	}
	message := fmt.Sprintf("cannot run %q: pull request %d is currently locked by %q%s.\n"+
		"Wait until the previous command is complete and try again", cmdName, pullNum, currentLock.Command, formatCommitSuffix(currentLock))
	return &workingDirLockError{message: message, metadata: metadata, multipleJobs: multipleJobs}
}

func formatCommitSuffix(lock workingDirLock) string {
	if lock.HeadCommit == "" {
		return ""
	}
	return " for commit " + shortSHA(lock.HeadCommit)
}

func WorkingDirLockMetadataForPull(pull models.PullRequest) WorkingDirLockMetadata {
	metadata := WorkingDirLockMetadata{HeadCommit: pull.HeadCommit}
	if pull.HeadCommit == "" || pull.URL == "" {
		return metadata
	}

	pullURL := strings.TrimRight(pull.URL, "/")
	switch pull.BaseRepo.VCSHost.Type {
	case models.Github, models.Gitea:
		metadata.CommitURL = pullURL + "/commits/" + pull.HeadCommit
	case models.Gitlab:
		metadata.CommitURL = pullURL + "/diffs?commit_id=" + pull.HeadCommit
	}
	return metadata
}

func WorkingDirLockMetadataForProject(ctx command.ProjectContext, jobURL string) WorkingDirLockMetadata {
	metadata := WorkingDirLockMetadataForPull(ctx.Pull)
	metadata.JobURL = jobURL
	return metadata
}

// UnlockByPull unlocks all workspaces for a specific pull request
func (d *DefaultWorkingDirLocker) UnlockByPull(repoFullName string, pullNum int) {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	// Find and remove all locks for this pull request
	prefix := workingDirPullLockPrefix(repoFullName, pullNum)
	for key := range d.locks {
		if strings.HasPrefix(key, prefix) {
			delete(d.locks, key)
		}
	}
}

// Unlock unlocks the workspace for this pull.
func (d *DefaultWorkingDirLocker) unlock(repoFullName string, pullNum int, workspace string, path string, projectName string) {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	delete(d.locks, workingDirWorkspaceKey(repoFullName, pullNum, workspace, path, projectName))
}

func (d *DefaultWorkingDirLocker) unlockPull(repoFullName string, pullNum int) {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	delete(d.locks, workingDirPullKey(repoFullName, pullNum))
}

func workingDirWorkspaceKey(repo string, pull int, workspace string, path string, projectName string) string {
	return strings.TrimRight(fmt.Sprintf("%s%s/%s/%s", workingDirPullLockPrefix(repo, pull), workspace, path, projectName), "/")
}

func workingDirPullKey(repo string, pull int) string {
	return workingDirPullLockPrefix(repo, pull) + ".pull"
}

func workingDirPullLockPrefix(repo string, pull int) string {
	return fmt.Sprintf("%d:%s/%d/", len(repo), repo, pull)
}
