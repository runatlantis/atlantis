// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package command_test

import (
	"testing"

	version "github.com/hashicorp/go-version"
	tally "github.com/uber-go/tally/v4"

	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
)

// Test PolicyCleared and PolicySummary
func TestPolicyCheckResults_PolicyFuncs(t *testing.T) {
	cases := []struct {
		description      string
		policySetsConfig valid.PolicySets
		policySetStatus  []models.PolicySetStatus
		policyClearedExp bool
	}{
		{
			description: "single policy set, not passed",
			policySetsConfig: valid.PolicySets{
				PolicySets: []valid.PolicySet{
					{
						Name:         "policy1",
						ApproveCount: 1,
					},
				},
			},
			policySetStatus: []models.PolicySetStatus{
				{
					PolicySetName: "policy1",
					Passed:        false,
					Approvals:     nil,
				},
			},
			policyClearedExp: false,
		},
		{
			description: "single policy set, passed",
			policySetsConfig: valid.PolicySets{
				PolicySets: []valid.PolicySet{
					{
						Name:         "policy1",
						ApproveCount: 1,
					},
				},
			},
			policySetStatus: []models.PolicySetStatus{
				{
					PolicySetName: "policy1",
					Passed:        true,
					Approvals:     nil,
				},
			},
			policyClearedExp: true,
		},
		{
			description: "single policy set, fully approved",
			policySetsConfig: valid.PolicySets{
				PolicySets: []valid.PolicySet{
					{
						Name:         "policy1",
						ApproveCount: 1,
					},
				},
			},
			policySetStatus: []models.PolicySetStatus{
				{
					PolicySetName: "policy1",
					Passed:        false,
					Approvals:     []models.PolicySetApproval{{Approver: "approver1"}},
				},
			},
			policyClearedExp: true,
		},
		{
			description: "multiple policy sets, different states.",
			policySetsConfig: valid.PolicySets{
				PolicySets: []valid.PolicySet{
					{
						Name:         "policy1",
						ApproveCount: 2,
					},
					{
						Name:         "policy2",
						ApproveCount: 1,
					},
					{
						Name:         "policy3",
						ApproveCount: 1,
					},
				},
			},
			policySetStatus: []models.PolicySetStatus{
				{
					PolicySetName: "policy1",
					Passed:        false,
					Approvals:     nil,
				},
				{
					PolicySetName: "policy2",
					Passed:        false,
					Approvals:     []models.PolicySetApproval{{Approver: "approver1"}},
				},
				{
					PolicySetName: "policy3",
					Passed:        true,
					Approvals:     nil,
				},
			},
			policyClearedExp: false,
		},
		{
			description: "multiple policy sets, all cleared.",
			policySetsConfig: valid.PolicySets{
				PolicySets: []valid.PolicySet{
					{
						Name:         "policy1",
						ApproveCount: 2,
					},
					{
						Name:         "policy2",
						ApproveCount: 1,
					},
					{
						Name:         "policy3",
						ApproveCount: 1,
					},
				},
			},
			policySetStatus: []models.PolicySetStatus{
				{
					PolicySetName: "policy1",
					Passed:        false,
					Approvals:     []models.PolicySetApproval{{Approver: "approver1"}, {Approver: "approver2"}},
				},
				{
					PolicySetName: "policy2",
					Passed:        false,
					Approvals:     []models.PolicySetApproval{{Approver: "approver1"}},
				},
				{
					PolicySetName: "policy3",
					Passed:        true,
					Approvals:     nil,
				},
			},
			policyClearedExp: true,
		},
	}
	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			pcs := command.ProjectContext{
				ProjectPolicyStatus: c.policySetStatus,
				PolicySets:          c.policySetsConfig,
			}
			Equals(t, c.policyClearedExp, pcs.PolicyCleared())
		})
	}
}

func TestProjectContext_SetProjectScopeTags(t *testing.T) {
	dist := "opentofu"
	ver, err := version.NewVersion("1.9.0")
	Ok(t, err)
	ctx := command.ProjectContext{
		BaseRepo:              models.Repo{FullName: "owner/repo"},
		Pull:                  models.PullRequest{Num: 3},
		ProjectName:           "proj",
		RepoRelDir:            "dir",
		Workspace:             "ws",
		TerraformVersion:      ver,
		TerraformDistribution: &dist,
	}
	scope := tally.NewTestScope("", nil)
	ctx.SetProjectScopeTags(scope).Counter("c").Inc(1)

	counters := scope.Snapshot().Counters()
	Equals(t, 1, len(counters))
	for _, c := range counters {
		Equals(t, map[string]string{
			"base_repo":              "owner/repo",
			"pr_number":              "3",
			"project":                "proj",
			"project_path":           "dir",
			"terraform_distribution": "opentofu",
			"terraform_version":      "1.9.0",
			"workspace":              "ws",
		}, c.Tags())
	}
}
