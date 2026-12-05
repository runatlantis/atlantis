// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package bitbucketcloud

const (
	PullCreatedHeader        = "pullrequest:created"
	PullUpdatedHeader        = "pullrequest:updated"
	PullFulfilledHeader      = "pullrequest:fulfilled"
	PullRejectedHeader       = "pullrequest:rejected"
	PullCommentCreatedHeader = "pullrequest:comment_created"
)

type CommentEvent struct {
	CommonEventData
	Comment *Comment `json:"comment,omitempty" validate:"required"`
}

type PullRequestEvent struct {
	CommonEventData
}

type CommonEventData struct {
	Actor       *Actor       `json:"actor,omitempty" validate:"required"`
	Repository  *Repository  `json:"repository,omitempty" validate:"required"`
	PullRequest *PullRequest `json:"pullrequest,omitempty" validate:"required"`
}

type DiffStat struct {
	Values []DiffStatValue `json:"values,omitempty" validate:"required"`
	Next   *string         `json:"next,omitempty"`
}
type DiffStatValue struct {
	Status *string `json:"status,omitempty" validate:"required"`
	// Old is the old file, this can be null.
	Old *DiffStatFile `json:"old,omitempty"`
	// New is the new file, this can be null.
	New *DiffStatFile `json:"new,omitempty"`
}
type DiffStatFile struct {
	Path *string `json:"path,omitempty" validate:"required"`
}

type MergeabilityChecks struct {
	Values []MergeabilityCheck `json:"values,omitempty" validate:"required,dive"`
}
type MergeabilityCheck struct {
	Type   *string `json:"type,omitempty" validate:"required"`
	Status string  `json:"status,omitempty"`
	// Blocking is whether this check currently prevents the merge. A failed
	// check is not necessarily blocking, and a check without it is assumed to
	// be.
	Blocking *bool `json:"blocking,omitempty"`
	// Queued is only set for merge queue checks.
	Queued bool `json:"queued,omitempty"`
	// State is only set for pull request state checks.
	State string `json:"state,omitempty"`
	// Reason is only set for git mergeability checks.
	Reason string `json:"reason,omitempty"`
	// Check is only set for standard merge checks, which have a kind, and
	// custom merge checks, which have a name.
	Check struct {
		Kind string `json:"kind,omitempty"`
		Name string `json:"name,omitempty"`
	} `json:"check"`
}

type CommitStatuses struct {
	Values []CommitStatus `json:"values,omitempty" validate:"required,dive"`
	Next   *string        `json:"next,omitempty"`
}
type CommitStatus struct {
	Key   *string `json:"key,omitempty" validate:"required"`
	State *string `json:"state,omitempty" validate:"required"`
}

type Actor struct {
	AccountID *string `json:"account_id,omitempty" validate:"required"`
	UUID      *string `json:"uuid,omitempty"`
}
type Repository struct {
	FullName *string `json:"full_name,omitempty" validate:"required"`
	Links    Links   `json:"links" validate:"required"`
}

type User struct {
	Type        *string `json:"type,omitempty" validate:"required"`
	CreateOn    *string `json:"created_on" validate:"required"`
	DisplayName *string `json:"display_name" validate:"required"`
	Username    *string `json:"username" validate:"required"`
	UUID        *string `json:"uuid" validate:"required"`
}

type UserInComment struct {
	Type        *string `json:"type,omitempty" validate:"required"`
	Nickname    *string `json:"nickname" validate:"required"`
	DisplayName *string `json:"display_name" validate:"required"`
	UUID        *string `json:"uuid" validate:"required"`
}

type PullRequestComment struct {
	ID      *int           `json:"id,omitempty" validate:"required"`
	User    *UserInComment `json:"user" validate:"required"`
	Content *struct {
		Raw string `json:"raw"`
	} `json:"content" validate:"required"`
}

type PullRequestComments struct {
	Values []PullRequestComment `json:"values,omitempty"`
}

type PullRequest struct {
	ID           *int          `json:"id,omitempty" validate:"required"`
	Description  *string       `json:"description,omitempty"`
	Summary      *Summary      `json:"summary,omitempty"`
	Source       *BranchMeta   `json:"source,omitempty" validate:"required"`
	Destination  *BranchMeta   `json:"destination,omitempty" validate:"required"`
	Participants []Participant `json:"participants,omitempty" validate:"required"`
	Links        *Links        `json:"links,omitempty" validate:"required"`
	State        *string       `json:"state,omitempty" validate:"required"`
	Author       *Author       `jsonN:"author,omitempty" validate:"required"`
}

type Summary struct {
	Raw *string `json:"raw,omitempty"`
}

type Links struct {
	HTML *Link `json:"html,omitempty" validate:"required"`
}
type Link struct {
	HREF *string `json:"href,omitempty" validate:"required"`
}
type Participant struct {
	Approved *bool `json:"approved,omitempty" validate:"required"`
	User     *struct {
		UUID *string `json:"uuid,omitempty" validate:"required"`
	} `json:"user,omitempty" validate:"required"`
}
type BranchMeta struct {
	Repository *Repository `json:"repository,omitempty" validate:"required"`
	Commit     *Commit     `json:"commit,omitempty" validate:"required"`
	Branch     *Branch     `json:"branch,omitempty" validate:"required"`
}
type Branch struct {
	Name *string `json:"name,omitempty" validate:"required"`
}
type Commit struct {
	Hash *string `json:"hash,omitempty" validate:"required"`
}
type Comment struct {
	Content *CommentContent `json:"content,omitempty" validate:"required"`
}
type CommentContent struct {
	Raw *string `json:"raw,omitempty" validate:"required"`
}
type Author struct {
	UUID *string `json:"uuid,omitempty" validate:"required"`
}
