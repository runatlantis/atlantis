// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package raw

import (
	validation "github.com/go-ozzo/ozzo-validation/v4"
	version "github.com/hashicorp/go-version"
	"github.com/runatlantis/atlantis/server/core/config/valid"
)

// PolicySets is the raw schema for repo-level atlantis.yaml config.
type PolicySets struct {
	Version         *string      `yaml:"conftest_version,omitempty" json:"conftest_version,omitempty"`
	Owners          PolicyOwners `yaml:"owners" json:"owners"`
	PolicySets      []PolicySet  `yaml:"policy_sets" json:"policy_sets"`
	StickyApprovals bool         `yaml:"sticky_policy_approvals,omitempty" json:"sticky_policy_approvals,omitempty"`
	PolicyItemRegex *string      `yaml:"policy_item_regex,omitempty" json:"policy_item_regex,omitempty"`
	ApproveCount    int          `yaml:"approve_count,omitempty" json:"approve_count,omitempty"`
}

func (p PolicySets) Validate() error {
	return validation.ValidateStruct(&p,
		validation.Field(&p.Version, validation.By(VersionValidator)),
		validation.Field(&p.PolicySets, validation.Required.Error("cannot be empty; Declare policies that you would like to enforce")),
		validation.Field(&p.PolicyItemRegex, validation.By(RegexValidator)),
	)
}

func (p PolicySets) ToValid() valid.PolicySets {
	policySets := valid.PolicySets{}

	if p.Version != nil {
		policySets.Version, _ = version.NewVersion(*p.Version)
	}

	// Default number of required reviews for all policy sets should be 1.
	// Negative numbers are automatically set to 1.
	policySets.ApproveCount = p.ApproveCount
	if policySets.ApproveCount <= 0 {
		policySets.ApproveCount = 1
	}

	policySets.StickyApprovals = p.StickyApprovals
	policySets.PolicyItemRegex = valid.DefaultPolicyItemRegex
	if p.PolicyItemRegex != nil {
		policySets.PolicyItemRegex = *p.PolicyItemRegex
	}

	policySets.Owners = p.Owners.ToValid()

	validPolicySets := make([]valid.PolicySet, 0)
	for _, rawPolicySet := range p.PolicySets {
		// Default to top-level review count if not specified.
		// Negative numbers are automatically set to the default.
		if rawPolicySet.ApproveCount <= 0 {
			rawPolicySet.ApproveCount = policySets.ApproveCount
		}
		stickyApprovals := policySets.StickyApprovals
		if rawPolicySet.StickyApprovals != nil {
			stickyApprovals = *rawPolicySet.StickyApprovals
		}
		if rawPolicySet.PolicyItemRegex == nil {
			rawPolicySet.PolicyItemRegex = &policySets.PolicyItemRegex
		}
		validPolicySets = append(validPolicySets, rawPolicySet.ToValid(stickyApprovals))
	}
	policySets.PolicySets = validPolicySets

	return policySets
}

type PolicyOwners struct {
	Users []string `yaml:"users,omitempty" json:"users,omitempty"`
	Teams []string `yaml:"teams,omitempty" json:"teams,omitempty"`
}

func (o PolicyOwners) ToValid() valid.PolicyOwners {
	var policyOwners valid.PolicyOwners

	if len(o.Users) > 0 {
		policyOwners.Users = o.Users
	}

	if len(o.Teams) > 0 {
		policyOwners.Teams = o.Teams
	}
	return policyOwners
}

type PolicySet struct {
	Path               string       `yaml:"path" json:"path"`
	Source             string       `yaml:"source" json:"source"`
	Name               string       `yaml:"name" json:"name"`
	Owners             PolicyOwners `yaml:"owners" json:"owners"`
	ApproveCount       int          `yaml:"approve_count,omitempty" json:"approve_count,omitempty"`
	StickyApprovals    *bool        `yaml:"sticky_policy_approvals,omitempty" json:"sticky_policy_approvals,omitempty"`
	PolicyItemRegex    *string      `yaml:"policy_item_regex,omitempty" json:"policy_item_regex,omitempty"`
	PreventSelfApprove bool         `yaml:"prevent_self_approve,omitempty" json:"prevent_self_approve,omitempty"`
}

func (p PolicySet) Validate() error {
	return validation.ValidateStruct(&p,
		validation.Field(&p.Name, validation.Required.Error("is required")),
		validation.Field(&p.Owners),
		validation.Field(&p.ApproveCount),
		validation.Field(&p.Path, validation.Required.Error("is required")),
		validation.Field(&p.Source, validation.In(valid.LocalPolicySet, valid.GithubPolicySet).Error("only 'local' and 'github' source types are supported")),
		validation.Field(&p.PolicyItemRegex, validation.By(RegexValidator)),
	)
}

func (p PolicySet) ToValid(stickyApprovals bool) valid.PolicySet {
	var policySet valid.PolicySet

	policySet.Name = p.Name
	policySet.Path = p.Path
	policySet.Source = p.Source
	policySet.ApproveCount = p.ApproveCount
	policySet.StickyApprovals = stickyApprovals
	policySet.PreventSelfApprove = p.PreventSelfApprove
	policySet.Owners = p.Owners.ToValid()
	if p.PolicyItemRegex != nil {
		policySet.PolicyItemRegex = *p.PolicyItemRegex
	}

	return policySet
}
