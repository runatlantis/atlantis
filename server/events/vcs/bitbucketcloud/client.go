// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

// Package bitbucketcloud holds code for Bitbucket Cloud aka (bitbucket.org).
// It is separate from bitbucketserver because Bitbucket Server has different
// APIs.
package bitbucketcloud

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	validator "github.com/go-playground/validator/v10"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs/common"
	"github.com/runatlantis/atlantis/server/logging"
)

const BaseURL = "https://api.bitbucket.org"

// truncatedStatusKeyLength is how much of a commit status key is kept when it is
// truncated.
const truncatedStatusKeyLength = 37

// MaxVCSStatusNameLength is the maximum length of the VCS status name that still
// allows telling the apply statuses apart from the others ("/a" from "/p") when
// their keys are truncated.
const MaxVCSStatusNameLength = truncatedStatusKeyLength - len("/a")

type Client struct {
	httpClient  *http.Client
	username    string // Used for git operations
	apiUser     string // Used for API calls (Basic Auth)
	password    string
	BaseURL     string
	atlantisURL string
	identity    common.IdentityCache
}

// NewClient builds a bitbucket cloud client. atlantisURL is the
// URL for Atlantis that will be linked to from the build status icons. This
// linking is annoying because we don't have anywhere good to link but a URL is
// required.
// username is used for git operations, apiUser is used for API authentication (Basic Auth).
// If apiUser is empty, it will default to username for backward compatibility.
func New(httpClient *http.Client, username string, password string, apiUser string, atlantisURL string) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	// Use apiUser for API calls if provided, otherwise fall back to username for backward compatibility
	if apiUser == "" {
		apiUser = username
	}
	return &Client{
		httpClient:  httpClient,
		username:    username,
		apiUser:     apiUser,
		password:    password,
		BaseURL:     BaseURL,
		atlantisURL: atlantisURL,
	}
}

// GetModifiedFiles returns the names of files that were modified in the merge request
// relative to the repo root, e.g. parent/child/file.txt.
func (b *Client) GetModifiedFiles(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest) ([]string, error) {
	var files []string

	nextPageURL := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d/diffstat", b.BaseURL, repo.FullName, pull.Num)
	// We'll only loop 1000 times as a safety measure.
	maxLoops := 1000
	for range maxLoops {
		resp, err := b.makeRequest("GET", nextPageURL, nil)
		if err != nil {
			return nil, err
		}
		var diffStat DiffStat
		if err := json.Unmarshal(resp, &diffStat); err != nil {
			return nil, fmt.Errorf("parsing response %q: %w", string(resp), err)
		}
		if err := validator.New().Struct(diffStat); err != nil {
			return nil, fmt.Errorf("response %q was missing fields: %w", string(resp), err)
		}
		for _, v := range diffStat.Values {
			if v.Old != nil {
				files = append(files, *v.Old.Path)
			}
			if v.New != nil {
				files = append(files, *v.New.Path)
			}
		}
		if diffStat.Next == nil || *diffStat.Next == "" {
			break
		}
		if err := b.validateNextPageURL(*diffStat.Next); err != nil {
			return nil, fmt.Errorf("getting modified files: %w", err)
		}
		nextPageURL = *diffStat.Next
	}
	hash := make(map[string]bool)
	var unique []string
	for _, f := range files {
		if !hash[f] {
			unique = append(unique, f)
			hash[f] = true
		}
	}
	return unique, nil
}

// CreateComment creates a comment on the merge request.
func (b *Client) CreateComment(logger logging.SimpleLogging, repo models.Repo, pullNum int, comment string, _ string) error {
	// NOTE: I tried to find the maximum size of a comment for bitbucket.org but
	// I got up to 200k chars without issue so for now I'm not going to bother
	// to detect this.
	bodyBytes, err := json.Marshal(map[string]map[string]string{"content": {
		"raw": comment,
	}})
	if err != nil {
		return fmt.Errorf("json encoding: %w", err)
	}
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d/comments", b.BaseURL, repo.FullName, pullNum)
	_, err = b.makeRequest("POST", path, bytes.NewBuffer(bodyBytes))
	return err
}

// UpdateComment updates the body of a comment on the merge request.
func (b *Client) ReactToComment(_ logging.SimpleLogging, _ models.Repo, _ int, _ int64, _ string) error {
	// TODO: Bitbucket support for reactions
	return nil
}

func (b *Client) HidePrevCommandComments(logger logging.SimpleLogging, repo models.Repo, pullNum int, command string, _ string) error {
	// there is no way to hide comment, so delete them instead
	me, err := b.GetMyUUID()
	if err != nil {
		return fmt.Errorf("getting my uuid, check required scope of the auth token: %w", err)
	}
	logger.Debug("My bitbucket user UUID is: %s", me)

	comments, err := b.GetPullRequestComments(repo, pullNum)
	if err != nil {
		return err
	}

	for _, c := range comments {
		logger.Debug("Comment is %v", c.Content.Raw)
		if strings.EqualFold(*c.User.UUID, me) {
			// do the same crude filtering as github client does
			body := strings.Split(c.Content.Raw, "\n")
			logger.Debug("Body is %v", body)
			if len(body) == 0 {
				continue
			}
			firstLine := strings.ToLower(body[0])
			if strings.Contains(firstLine, strings.ToLower(command)) {
				// we found our old comment that references that command
				logger.Debug("Deleting comment with id %d", *c.ID)
				err = b.DeletePullRequestComment(repo, pullNum, *c.ID)
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (b *Client) DeletePullRequestComment(repo models.Repo, pullNum int, commentId int) error {
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d/comments/%d", b.BaseURL, repo.FullName, pullNum, commentId)
	_, err := b.makeRequest("DELETE", path, nil)
	if err != nil {
		return err
	}
	return nil
}

func (b *Client) GetPullRequestComments(repo models.Repo, pullNum int) (comments []PullRequestComment, err error) {
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d/comments", b.BaseURL, repo.FullName, pullNum)
	res, err := b.makeRequest("GET", path, nil)
	if err != nil {
		return comments, err
	}

	var pulls PullRequestComments
	if err := json.Unmarshal(res, &pulls); err != nil {
		return comments, fmt.Errorf("parsing response %q: %w", string(res), err)
	}
	return pulls.Values, nil
}

// GetMyUUID caches successful account lookups for this client.
func (b *Client) GetMyUUID() (string, error) {
	return b.identity.Get("", b.fetchMyUUID)
}

func (b *Client) fetchMyUUID() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := b.makeRequestWithContext(ctx, http.MethodGet, b.BaseURL+"/2.0/user", nil)
	if err != nil {
		return "", err
	}
	var user User
	if err := json.Unmarshal(resp, &user); err != nil {
		return "", fmt.Errorf("parsing current user: %w", err)
	}
	if user.UUID == nil || *user.UUID == "" {
		return "", fmt.Errorf("current user uuid is missing")
	}
	return *user.UUID, nil
}

func (b *Client) IsAtlantisUser(_ models.Repo, user models.User) (bool, error) {
	if user.ID == "" {
		return false, nil
	}
	me, err := b.GetMyUUID()
	if err != nil {
		return false, err
	}
	// Username is an Atlassian account_id; compare the UUID supplied by
	// both the webhook and the current-user API instead.
	return strings.EqualFold(me, user.ID), nil
}

// PullIsApproved returns true if the merge request was approved.
func (b *Client) PullIsApproved(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest) (approvalStatus models.ApprovalStatus, err error) {
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d", b.BaseURL, repo.FullName, pull.Num)
	resp, err := b.makeRequest("GET", path, nil)
	if err != nil {
		return approvalStatus, err
	}
	var pullResp PullRequest
	if err := json.Unmarshal(resp, &pullResp); err != nil {
		return approvalStatus, fmt.Errorf("parsing response %q: %w", string(resp), err)
	}
	if err := validator.New().Struct(pullResp); err != nil {
		return approvalStatus, fmt.Errorf("response %q was missing fields: %w", string(resp), err)
	}
	authorUUID := *pullResp.Author.UUID
	for _, participant := range pullResp.Participants {
		// Bitbucket allows the author to approve their own pull request. This
		// defeats the purpose of approvals so we don't count that approval.
		if *participant.Approved && *participant.User.UUID != authorUUID {
			return models.ApprovalStatus{
				IsApproved: true,
			}, nil
		}
	}
	return approvalStatus, nil
}

func (b *Client) GetPullRequestHeadCommit(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest) (string, error) {
	livePull, err := b.GetPullRequestIdentity(logger, repo, pull)
	if err != nil {
		return "", err
	}
	return livePull.HeadCommit, nil
}

func (b *Client) GetPullRequestIdentity(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest) (models.PullRequest, error) {
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d", b.BaseURL, repo.FullName, pull.Num)
	resp, err := b.makeRequest("GET", path, nil)
	if err != nil {
		return models.PullRequest{}, err
	}
	var pullResp PullRequest
	if err := json.Unmarshal(resp, &pullResp); err != nil {
		return models.PullRequest{}, fmt.Errorf("parsing response %q: %w", string(resp), err)
	}
	if err := validator.New().Struct(pullResp); err != nil {
		return models.PullRequest{}, fmt.Errorf("response %q was missing fields: %w", string(resp), err)
	}
	pull.HeadCommit = *pullResp.Source.Commit.Hash
	pull.BaseBranch = *pullResp.Destination.Branch.Name
	switch strings.ToUpper(*pullResp.State) {
	case "OPEN":
		pull.State = models.OpenPullState
	default:
		// Callers outside durable storage read only the head and base. Durable
		// storage treats any state other than OPEN as closed.
		pull.State = models.ClosedPullState
	}
	return pull, nil
}

// buildCheckStates are the commit status states that each of the builds merge
// checks may count. Bitbucket kept failing the failed builds check for a build
// that failed and was then in progress again, and it may count stopped builds
// once https://jira.atlassian.com/browse/BCLOUD-23389 is fixed.
var buildCheckStates = map[string][]string{
	"failed_builds":      {"FAILED", "INPROGRESS", "STOPPED"},
	"in_progress_builds": {"INPROGRESS"},
}

// PullIsMergeable returns true if none of Bitbucket's mergeability checks are
// blocking the merge of the pull request.
func (b *Client) PullIsMergeable(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest, vcsstatusname string, ignoreVCSStatusNames []string) (models.MergeableStatus, error) {
	// This endpoint is not paginated.
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d/mergeability/checks", b.BaseURL, repo.FullName, pull.Num)
	resp, err := b.makeRequest("GET", path, nil)
	if err != nil {
		return models.MergeableStatus{}, err
	}
	var checks MergeabilityChecks
	if err := json.Unmarshal(resp, &checks); err != nil {
		return models.MergeableStatus{}, fmt.Errorf("parsing response %q: %w", string(resp), err)
	}
	if err := validator.New().Struct(checks); err != nil {
		return models.MergeableStatus{}, fmt.Errorf("response %q was missing fields: %w", string(resp), err)
	}
	// Already queued pull requests are still open, and it's the state check that
	// blocks them.
	queued := slices.ContainsFunc(checks.Values, func(check MergeabilityCheck) bool { return check.Queued })
	var blockers, buildBlockers []string
	for _, check := range checks.Values {
		// Bitbucket couldn't determine whether there are conflicts, so we can't
		// assume there are none.
		unknownConflicts := *check.Type == "git_mergeability_check" && (check.Status == "UNKNOWN" || check.Status == "")
		switch {
		case check.Blocking != nil && !*check.Blocking && !unknownConflicts:
			continue
		case *check.Type == "current_user_permission_check":
			// The pull request can be mergeable even if we are not allowed to merge it.
			continue
		case check.State == "DRAFT":
			blockers = append(blockers, check.State)
		case *check.Type == "pullrequest_state_check" && queued:
			blockers = append(blockers, "QUEUED")
		case buildCheckStates[check.Check.Kind] != nil:
			buildBlockers = append(buildBlockers, check.Check.Kind)
		default:
			blockers = append(blockers, cmp.Or(check.Check.Kind, check.Check.Name, check.Reason, *check.Type))
		}
	}
	if len(buildBlockers) > 0 {
		// Our own apply statuses must not prevent us from applying again.
		ours, others, err := b.commitStatusStates(logger, repo, pull, vcsstatusname, ignoreVCSStatusNames)
		if err != nil {
			return models.MergeableStatus{}, err
		}
		for _, kind := range buildBlockers {
			counted := func(states map[string]bool) bool {
				return slices.ContainsFunc(buildCheckStates[kind], func(state string) bool { return states[state] })
			}
			// Keep it unless all the statuses that it may count are ours.
			if counted(others) || !counted(ours) {
				blockers = append(blockers, kind)
			}
		}
	}
	if len(blockers) > 0 {
		return models.MergeableStatus{
			IsMergeable: false,
			Reason:      fmt.Sprintf("Blocked by %s", strings.Join(blockers, ", ")),
		}, nil
	}
	return models.MergeableStatus{
		IsMergeable: true,
	}, nil
}

// commitStatusStates returns the states of the commit statuses in the last
// commit of the pull request. ours has the states of our apply statuses and of
// the ignored Atlantis services, and others has the states of the rest.
func (b *Client) commitStatusStates(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest, vcsstatusname string, ignoreVCSStatusNames []string) (ours, others map[string]bool, err error) {
	// The builds merge checks only count the last commit, which may be newer
	// than pull.HeadCommit, while the pull request statuses include the earlier
	// commits.
	head, err := b.GetPullRequestHeadCommit(logger, repo, pull)
	if err != nil {
		return nil, nil, err
	}
	// The key may have been truncated by UpdateStatus.
	applyPrefix := fmt.Sprintf("%.*s", truncatedStatusKeyLength, fmt.Sprintf("%s/%s", vcsstatusname, command.Apply.String()))
	ours, others = map[string]bool{}, map[string]bool{}
	nextPageURL := fmt.Sprintf("%s/2.0/repositories/%s/commit/%s/statuses?pagelen=100", b.BaseURL, repo.FullName, head)
	// We'll only loop 1000 times as a safety measure.
	maxLoops := 1000
	for range maxLoops {
		resp, err := b.makeRequest("GET", nextPageURL, nil)
		if err != nil {
			return nil, nil, err
		}
		var statuses CommitStatuses
		if err := json.Unmarshal(resp, &statuses); err != nil {
			return nil, nil, fmt.Errorf("parsing response %q: %w", string(resp), err)
		}
		if err := validator.New().Struct(statuses); err != nil {
			return nil, nil, fmt.Errorf("response %q was missing fields: %w", string(resp), err)
		}
		for _, status := range statuses.Values {
			statusName, _, _ := strings.Cut(*status.Key, "/")
			if strings.HasPrefix(*status.Key, applyPrefix) || slices.Contains(ignoreVCSStatusNames, statusName) {
				ours[*status.State] = true
			} else {
				others[*status.State] = true
			}
		}
		if statuses.Next == nil || *statuses.Next == "" {
			return ours, others, nil
		}
		if err := b.validateNextPageURL(*statuses.Next); err != nil {
			return nil, nil, fmt.Errorf("getting commit statuses: %w", err)
		}
		nextPageURL = *statuses.Next
	}
	return nil, nil, fmt.Errorf("getting commit statuses: more than %d pages", maxLoops)
}

// UpdateStatus updates the status of a commit.
func (b *Client) UpdateStatus(logger logging.SimpleLogging, repo models.Repo, pull models.PullRequest, status models.CommitStatus, src string, description string, url string) error {
	bbState := "FAILED"
	switch status {
	case models.PendingCommitStatus:
		bbState = "INPROGRESS"
	case models.SuccessCommitStatus:
		bbState = "SUCCESSFUL"
	case models.FailedCommitStatus:
		bbState = "FAILED"
	}

	logger.Info("Updating BitBucket commit status for '%s' to '%s'", src, bbState)

	// URL is a required field for bitbucket statuses. We default to the
	// Atlantis server's URL.
	if url == "" {
		url = b.atlantisURL
	}

	// Ensure key has at most 40 characters
	if utf8.RuneCountInString(src) > 40 {
		src = fmt.Sprintf("%.*s...", truncatedStatusKeyLength, src)
	}

	bodyBytes, err := json.Marshal(map[string]string{
		"key":         src,
		"url":         url,
		"state":       bbState,
		"description": description,
	})

	path := fmt.Sprintf("%s/2.0/repositories/%s/commit/%s/statuses/build", b.BaseURL, repo.FullName, pull.HeadCommit)
	if err != nil {
		return fmt.Errorf("json encoding: %w", err)
	}
	_, err = b.makeRequest("POST", path, bytes.NewBuffer(bodyBytes))
	return err
}

// MergePull merges the pull request.
func (b *Client) MergePull(logger logging.SimpleLogging, pull models.PullRequest, _ models.PullRequestOptions) error {
	path := fmt.Sprintf("%s/2.0/repositories/%s/pullrequests/%d/merge", b.BaseURL, pull.BaseRepo.FullName, pull.Num)
	_, err := b.makeRequest("POST", path, nil)
	return err
}

// MarkdownPullLink specifies the character used in a pull request comment.
func (b *Client) MarkdownPullLink(pull models.PullRequest) (string, error) {
	return fmt.Sprintf("#%d", pull.Num), nil
}

// prepRequest adds auth and necessary headers.
func (b *Client) prepRequest(method string, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	// Use ApiUser for API authentication, Username is for git operations
	req.SetBasicAuth(b.apiUser, b.password)
	if body != nil {
		req.Header.Add("Content-Type", "application/json")
	}
	// Add this header to disable CSRF checks.
	// See https://confluence.atlassian.com/cloudkb/xsrf-check-failed-when-calling-cloud-apis-826874382.html
	req.Header.Add("X-Atlassian-Token", "no-check")
	return req, nil
}

func (b *Client) DiscardReviews(_ logging.SimpleLogging, _ models.Repo, _ models.PullRequest) error {
	// TODO implement
	return nil
}

func (b *Client) makeRequest(method string, path string, reqBody io.Reader) ([]byte, error) {
	return b.makeRequestWithContext(context.Background(), method, path, reqBody)
}

func (b *Client) makeRequestWithContext(ctx context.Context, method string, path string, reqBody io.Reader) ([]byte, error) {
	req, err := b.prepRequest(method, path, reqBody)
	if err != nil {
		return nil, fmt.Errorf("constructing request: %w", err)
	}
	resp, err := b.httpClient.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() // nolint: errcheck
	requestStr := fmt.Sprintf("%s %s", method, path)

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("making request %q unexpected status code: %d, body: %s", requestStr, resp.StatusCode, string(respBody))
	}
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response from request %q: %w", requestStr, err)
	}
	return respBody, nil
}

// GetTeamNamesForUser returns the names of the teams or groups that the user belongs to (in the organization the repository belongs to).
func (b *Client) GetTeamNamesForUser(_ logging.SimpleLogging, _ models.Repo, _ models.User) ([]string, error) {
	return nil, nil
}

func (b *Client) SupportsSingleFileDownload(models.Repo) bool {
	return false
}

// GetFileContent a repository file content from VCS (which support fetch a single file from repository)
// The first return value indicates whether the repo contains a file or not
// if BaseRepo had a file, its content will placed on the second return value
func (b *Client) GetFileContent(_ logging.SimpleLogging, _ models.Repo, _ string, _ string) (bool, []byte, error) {
	return false, []byte{}, fmt.Errorf("not implemented")
}

func (b *Client) GetCloneURL(_ logging.SimpleLogging, _ models.VCSHostType, _ string) (string, error) {
	return "", fmt.Errorf("not yet implemented")
}

func (b *Client) GetPullLabels(_ logging.SimpleLogging, _ models.Repo, _ models.PullRequest) ([]string, error) {
	return nil, fmt.Errorf("not yet implemented")
}

func (b *Client) GetChildTeams(_ logging.SimpleLogging, _ models.Repo, _ string) ([]string, error) {
	return nil, nil
}

// validateNextPageURL checks that a pagination URL returned by the Bitbucket
// API has the same origin as the configured base URL, preventing SSRF attacks
// where a malicious server response could redirect requests to internal hosts.
func (b *Client) validateNextPageURL(nextPageURL string) error {
	parsedNext, err := url.Parse(nextPageURL)
	if err != nil {
		return fmt.Errorf("parsing next page URL %q: %w", nextPageURL, err)
	}
	parsedBase, err := url.Parse(b.BaseURL)
	if err != nil {
		return fmt.Errorf("parsing base URL %q: %w", b.BaseURL, err)
	}
	if !parsedNext.IsAbs() {
		return fmt.Errorf("next page URL %q must be absolute", nextPageURL)
	}
	if !strings.EqualFold(parsedNext.Scheme, parsedBase.Scheme) || !strings.EqualFold(parsedNext.Host, parsedBase.Host) {
		return fmt.Errorf("next page URL %q origin %q does not match base URL origin %q", nextPageURL, parsedNext.Scheme+"://"+parsedNext.Host, parsedBase.Scheme+"://"+parsedBase.Host)
	}
	return nil
}
