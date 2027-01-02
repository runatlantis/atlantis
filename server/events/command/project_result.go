// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"time"

	"github.com/runatlantis/atlantis/server/events/models"
)

// ProjectResult is the result of executing a plan/policy_check/apply for a specific project.
type ProjectResult struct {
	ProjectCommandOutput
	Command           Name
	SubCommand        string
	RepoRelDir        string
	Workspace         string
	ProjectName       string
	SilencePRComments []string
	ExecutionTime     time.Duration `json:"-"`
}

// ProjectCommandOutput is the output of a plan/policy_check/apply for a specific project.
type ProjectCommandOutput struct {
	// JobID is emitted only for durable executions.
	JobID              string `json:"job_id,omitempty"`
	Error              error
	Failure            string
	PlanSuccess        *models.PlanSuccess
	PolicyCheckResults *models.PolicyCheckResults
	ApplySuccess       string
	ApplySuccessURL    string `json:"-"`
	VersionSuccess     string
	ImportSuccess      *models.ImportSuccess
	OutputSuccess      *models.OutputSuccess
	StateListSuccess   *models.StateListSuccess
	StateShowSuccess   *models.StateShowSuccess
	StateRmSuccess     *models.StateRmSuccess
}

// CommitStatus returns the vcs commit status of this project result.
func (p ProjectResult) CommitStatus() models.CommitStatus {
	if p.Error != nil {
		return models.FailedCommitStatus
	}
	if p.Failure != "" {
		return models.FailedCommitStatus
	}
	return models.SuccessCommitStatus
}

// PolicyStatus returns the approval status of policy sets of this project result.
func (p ProjectResult) PolicyStatus() []models.PolicySetStatus {
	var policyStatuses []models.PolicySetStatus
	if p.PolicyCheckResults != nil {
		for _, policySet := range p.PolicyCheckResults.PolicySetResults {
			policyStatus := models.PolicySetStatus{
				PolicySetName:   policySet.PolicySetName,
				Passed:          policySet.Passed,
				Approvals:       policySet.Approvals,
				Hashes:          policySet.Hashes,
				PolicyItemRegex: policySet.PolicyItemRegex,
			}
			policyStatuses = append(policyStatuses, policyStatus)
		}
	}
	return policyStatuses
}

// PlanStatus returns the plan status.
func (p ProjectResult) PlanStatus() models.ProjectPlanStatus {
	switch p.Command {

	case Plan:
		if p.Error != nil {
			return models.ErroredPlanStatus
		} else if p.Failure != "" {
			return models.ErroredPlanStatus
		} else if p.PlanSuccess.NoChanges() {
			return models.PlannedNoChangesPlanStatus
		}
		return models.PlannedPlanStatus
	case PolicyCheck, ApprovePolicies:
		if p.Error != nil {
			return models.ErroredPolicyCheckStatus
		} else if p.Failure != "" {
			return models.ErroredPolicyCheckStatus
		}
		return models.PassedPolicyCheckStatus
	case Apply:
		if p.Error != nil {
			return models.ErroredApplyStatus
		} else if p.Failure != "" {
			return models.ErroredApplyStatus
		}
		return models.AppliedPlanStatus
	case Import, State:
		if p.Error != nil {
			return models.ErroredPlanStatus
		} else if p.Failure != "" {
			return models.ErroredPlanStatus
		}
		return models.DiscardedPlanStatus
	}

	panic("PlanStatus() missing a combination")
}

// PlanHashAfterMerge returns the plan hash a project's stored status should
// carry once this result is merged into it. A plan result replaces the
// previous hash with the hash of the plan file it produced, which is empty
// when the plan failed or the workflow manages its own plan file. Any other
// result keeps the previous hash while the project can still be applied, so a
// policy check or a failed apply does not unbind the reviewed plan, and drops
// it once the plan has been applied or discarded.
func (p ProjectResult) PlanHashAfterMerge(existing string) string {
	if p.Command == Plan {
		if p.PlanSuccess == nil || p.Error != nil || p.Failure != "" {
			return ""
		}
		return p.PlanSuccess.PlanHash
	}
	switch p.PlanStatus() {
	case models.PassedPolicyCheckStatus, models.ErroredPolicyCheckStatus, models.ErroredApplyStatus:
		return existing
	default:
		return ""
	}
}

// IsSuccessful returns true if this project result had no errors.
func (p ProjectResult) IsSuccessful() bool {
	return ((p.OutputSuccess != nil || p.StateListSuccess != nil || p.StateShowSuccess != nil) && p.Error == nil && p.Failure == "") || p.PlanSuccess != nil || (p.PolicyCheckResults != nil && p.Error == nil && p.Failure == "") || p.ApplySuccess != ""
}
