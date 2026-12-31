// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/logging"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	. "github.com/runatlantis/atlantis/testing"
)

var projectID = 4580910

const gitlabPipelineSuccessMrID int64 = 488598

const updateStatusDescription = "description"
const updateStatusTargetUrl = "https://google.com"
const updateStatusSrc = "src"
const updateStatusHeadBranch = "test"

/* UpdateStatus request JSON body object */
type UpdateStatusJsonBody struct {
	State       string `json:"state"`
	Context     string `json:"context"`
	TargetUrl   string `json:"target_url"`
	Description string `json:"description"`
	PipelineId  int64  `json:"pipeline_id"`
	Ref         string `json:"ref"`
}

/* GetCommit response last_pipeline JSON object */
type GetCommitResponseLastPipeline struct {
	ID     int64  `json:"id"`
	SHA    string `json:"sha,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Source string `json:"source,omitempty"`
}

/* GetCommit response JSON object */
type GetCommitResponse struct {
	LastPipeline *GetCommitResponseLastPipeline `json:"last_pipeline"`
}

/* Empty struct for JSON marshalling */
type EmptyStruct struct{}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Test that the base url gets set properly.
func TestNewClient_BaseURL(t *testing.T) {
	gitlabClientUnderTest = true
	defer func() { gitlabClientUnderTest = false }()

	cases := []struct {
		Hostname   string
		ExpBaseURL string
	}{
		{
			"gitlab.com",
			"https://gitlab.com/api/v4/",
		},
		{
			"custom.domain",
			"https://custom.domain/api/v4/",
		},
		{
			"http://custom.domain",
			"http://custom.domain/api/v4/",
		},
		{
			"http://custom.domain:8080",
			"http://custom.domain:8080/api/v4/",
		},
		{
			"https://custom.domain",
			"https://custom.domain/api/v4/",
		},
		{
			"https://custom.domain/",
			"https://custom.domain/api/v4/",
		},
		{
			"https://custom.domain/basepath/",
			"https://custom.domain/basepath/api/v4/",
		},
	}

	for _, c := range cases {
		t.Run(c.Hostname, func(t *testing.T) {
			log := logging.NewNoopLogger(t)
			client, err := New(c.Hostname, "token", []string{}, log)
			Ok(t, err)
			Equals(t, c.ExpBaseURL, client.Client.BaseURL().String())
		})
	}
}

// This function gets called even if Client is nil
// so we need to test that.
func TestClient_SupportsCommonMarkNil(t *testing.T) {
	var gl *Client
	Equals(t, false, gl.SupportsCommonMark())
}

func TestClient_SupportsCommonMark(t *testing.T) {
	cases := []struct {
		version string
		exp     bool
	}{
		{
			"11.0",
			false,
		},
		{
			"11.1",
			true,
		},
		{
			"11.2",
			true,
		},
		{
			"12.0",
			true,
		},
	}

	for _, c := range cases {
		t.Run(c.version, func(t *testing.T) {
			vers, err := version.NewVersion(c.version)
			Ok(t, err)
			gl := Client{
				Version: vers,
			}
			Equals(t, c.exp, gl.SupportsCommonMark())
		})
	}
}

func TestClient_GetModifiedFiles(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	pageOneDiffs := []byte(`[
		{"old_path":"somefile.yaml","new_path":"somefile.yaml","renamed_file":false},
		{"old_path":"old-name.yaml","new_path":"new-name.yaml","renamed_file":true}
	]`)
	pageTwoDiffs := []byte(`[
		{"old_path":"second-page.yaml","new_path":"second-page.yaml","renamed_file":false}
	]`)
	mergeRequestPending := []byte(`{"changes_count":""}`)
	mergeRequestReady := []byte(`{"changes_count":"3"}`)
	mergeRequestAttempts := 0

	testServer := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.RequestURI {
			case "/api/v4/projects/runatlantis%2Fatlantis-example/merge_requests/8312":
				mergeRequestAttempts++
				w.WriteHeader(http.StatusOK)
				if mergeRequestAttempts < 3 {
					w.Write(mergeRequestPending) // nolint: errcheck
					return
				}
				w.Write(mergeRequestReady) // nolint: errcheck
			case "/api/v4/projects/runatlantis%2Fatlantis-example/merge_requests/8312/diffs?page=1&per_page=100":
				Equals(t, 3, mergeRequestAttempts)
				w.Header().Set("X-Next-Page", "2")
				w.WriteHeader(http.StatusOK)
				w.Write(pageOneDiffs) // nolint: errcheck
			case "/api/v4/projects/runatlantis%2Fatlantis-example/merge_requests/8312/diffs?page=2&per_page=100":
				w.WriteHeader(http.StatusOK)
				w.Write(pageTwoDiffs) // nolint: errcheck
			default:
				t.Errorf("got unexpected request at %q", r.RequestURI)
				http.Error(w, "not found", http.StatusNotFound)
			}
		}))
	defer testServer.Close()

	internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
	Ok(t, err)
	client := &Client{
		Client:          internalClient,
		Version:         nil,
		PollingInterval: time.Millisecond,
		PollingTimeout:  time.Second,
	}

	filenames, err := client.GetModifiedFiles(
		logger,
		models.Repo{
			FullName: "runatlantis/atlantis-example",
			Owner:    "runatlantis",
			Name:     "atlantis-example",
		},
		models.PullRequest{
			Num: 8312,
			BaseRepo: models.Repo{
				FullName: "runatlantis/atlantis-example",
				Owner:    "runatlantis",
				Name:     "atlantis-example",
			},
		})
	Ok(t, err)
	Equals(t, 3, mergeRequestAttempts)
	Equals(t, []string{"somefile.yaml", "new-name.yaml", "old-name.yaml", "second-page.yaml"}, filenames)
}

func TestLegacyMergeRequestUnmarshal(t *testing.T) {
	var mr legacyMergeRequest
	err := json.Unmarshal([]byte("{\"blocking_discussions_resolved\":true,\"detailed_merge_status\":\"not_approved\",\"merge_status\":\"can_be_merged\",\"approvals_before_merge\":2}"), &mr)
	Ok(t, err)
	Equals(t, true, mr.BlockingDiscussionsResolved)
	Equals(t, "not_approved", mr.DetailedMergeStatus)
	Equals(t, "can_be_merged", mr.MergeStatus)
	Equals(t, 2, mr.ApprovalsBeforeMerge)
}

func TestClient_MergePull(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	mergeSuccess, err := os.ReadFile("testdata/pull-request.json")
	Ok(t, err)

	pipelineSuccess, err := os.ReadFile("testdata/pipeline-success.json")
	Ok(t, err)

	projectSuccess, err := os.ReadFile("testdata/project-success.json")
	Ok(t, err)

	cases := []struct {
		description string
		glResponse  []byte
		code        int
		expErr      string
	}{
		{
			"success",
			mergeSuccess,
			200,
			"",
		},
		{
			"405",
			[]byte(`{"message":"405 Method Not Allowed"}`),
			405,
			"405 {message: 405 Method Not Allowed}",
		},
		{
			"406",
			[]byte(`{"message":"406 Branch cannot be merged"}`),
			406,
			"406 {message: 406 Branch cannot be merged}",
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					// The first request should hit this URL.
					case "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/1/merge":
						w.WriteHeader(c.code)
						w.Write(c.glResponse) // nolint: errcheck
					case "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/1":
						w.WriteHeader(http.StatusOK)
						w.Write(pipelineSuccess) // nolint: errcheck
					case "/api/v4/projects/4580910":
						w.WriteHeader(http.StatusOK)
						w.Write(projectSuccess) // nolint: errcheck
					case "/api/v4/":
						// Rate limiter requests.
						w.WriteHeader(http.StatusOK)
					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)
			client := &Client{
				Client:  internalClient,
				Version: nil,
			}

			err = client.MergePull(
				logger,
				models.PullRequest{
					Num: 1,
					BaseRepo: models.Repo{
						FullName: "runatlantis/atlantis",
						Owner:    "runatlantis",
						Name:     "atlantis",
					},
				}, models.PullRequestOptions{
					DeleteSourceBranchOnMerge: false,
				})
			if c.expErr == "" {
				Ok(t, err)
			} else {
				ErrContains(t, c.expErr, err)
				ErrContains(t, "unable to merge merge request, it may not be in a mergeable state", err)
			}
		})
	}
}

func TestClient_UpdateStatus(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	cases := []struct {
		status   models.CommitStatus
		expState string
	}{
		{
			models.PendingCommitStatus,
			"running",
		},
		{
			models.SuccessCommitStatus,
			"success",
		},
		{
			models.FailedCommitStatus,
			"failed",
		},
	}
	for _, c := range cases {
		t.Run(c.expState, func(t *testing.T) {
			gotRequest := false
			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
						gotRequest = true

						var updateStatusJsonBody UpdateStatusJsonBody
						err := json.NewDecoder(r.Body).Decode(&updateStatusJsonBody)
						Ok(t, err)

						Equals(t, c.expState, updateStatusJsonBody.State)
						Equals(t, updateStatusSrc, updateStatusJsonBody.Context)
						Equals(t, updateStatusTargetUrl, updateStatusJsonBody.TargetUrl)
						Equals(t, updateStatusDescription, updateStatusJsonBody.Description)
						Equals(t, gitlabPipelineSuccessMrID, updateStatusJsonBody.PipelineId)

						defer r.Body.Close() // nolint: errcheck

						setStatusJsonResponse, err := json.Marshal(EmptyStruct{})
						Ok(t, err)

						_, err = w.Write(setStatusJsonResponse)
						Ok(t, err)

					case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
						w.WriteHeader(http.StatusOK)

						getCommitResponse := GetCommitResponse{
							LastPipeline: &GetCommitResponseLastPipeline{
								ID:  gitlabPipelineSuccessMrID,
								SHA: "sha",
								Ref: updateStatusHeadBranch,
							},
						}
						getCommitJsonResponse, err := json.Marshal(getCommitResponse)
						Ok(t, err)

						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/":
						// Rate limiter requests.
						w.WriteHeader(http.StatusOK)

					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)
			client := &Client{
				Client:  internalClient,
				Version: nil,
			}

			repo := models.Repo{
				FullName: "runatlantis/atlantis",
				Owner:    "runatlantis",
				Name:     "atlantis",
			}
			err = client.UpdateStatus(
				logger,
				repo,
				models.PullRequest{
					Num:        1,
					BaseRepo:   repo,
					HeadCommit: "sha",
					HeadBranch: updateStatusHeadBranch,
				},
				c.status,
				updateStatusSrc,
				updateStatusDescription,
				updateStatusTargetUrl,
			)
			Ok(t, err)
			Assert(t, gotRequest, "expected to get the request")
		})
	}
}

func TestClient_UpdateStatusGetCommitRetryable(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	cases := []struct {
		title                     string
		status                    models.CommitStatus
		commitsWithNoLastPipeline int
		expNumberOfRequests       int
		expRefOrPipelineId        string
	}{
		// Ensure that GetCommit with last pipeline id sets the pipeline id.
		{
			title:                     "GetCommit with a pipeline id",
			status:                    models.PendingCommitStatus,
			commitsWithNoLastPipeline: 0,
			expNumberOfRequests:       1,
			expRefOrPipelineId:        "PipelineId",
		},
		// Ensure that 1 x GetCommit with no pipelines sets the pipeline id.
		{
			title:                     "1 x GetCommit with no last pipeline id",
			status:                    models.PendingCommitStatus,
			commitsWithNoLastPipeline: 1,
			expNumberOfRequests:       2,
			expRefOrPipelineId:        "PipelineId",
		},
		// Ensure that 2 x GetCommit with no last pipeline id sets the ref.
		{
			title:                     "2 x GetCommit with no last pipeline id",
			status:                    models.PendingCommitStatus,
			commitsWithNoLastPipeline: 2,
			expNumberOfRequests:       2,
			expRefOrPipelineId:        "Ref",
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			handledNumberOfRequests := 0

			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
						var updateStatusJsonBody UpdateStatusJsonBody
						err := json.NewDecoder(r.Body).Decode(&updateStatusJsonBody)
						Ok(t, err)

						Equals(t, "running", updateStatusJsonBody.State)
						Equals(t, updateStatusSrc, updateStatusJsonBody.Context)
						Equals(t, updateStatusTargetUrl, updateStatusJsonBody.TargetUrl)
						Equals(t, updateStatusDescription, updateStatusJsonBody.Description)
						if c.expRefOrPipelineId == "Ref" {
							Equals(t, updateStatusHeadBranch, updateStatusJsonBody.Ref)
						} else {
							Equals(t, gitlabPipelineSuccessMrID, updateStatusJsonBody.PipelineId)
						}

						defer r.Body.Close()

						getCommitJsonResponse, err := json.Marshal(EmptyStruct{})
						Ok(t, err)

						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
						handledNumberOfRequests++
						noCommitLastPipeline := handledNumberOfRequests <= c.commitsWithNoLastPipeline

						w.WriteHeader(http.StatusOK)
						if noCommitLastPipeline {
							getCommitJsonResponse, err := json.Marshal(EmptyStruct{})
							Ok(t, err)

							_, err = w.Write(getCommitJsonResponse)
							Ok(t, err)
						} else {
							getCommitResponse := GetCommitResponse{
								LastPipeline: &GetCommitResponseLastPipeline{
									ID:  gitlabPipelineSuccessMrID,
									SHA: "sha",
									Ref: updateStatusHeadBranch,
								},
							}
							getCommitJsonResponse, err := json.Marshal(getCommitResponse)
							Ok(t, err)

							_, err = w.Write(getCommitJsonResponse)
							Ok(t, err)
						}

					case "/api/v4/":
						// Rate limiter requests.
						w.WriteHeader(http.StatusOK)

					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)

			client := &Client{
				Client:          internalClient,
				Version:         nil,
				PollingInterval: 10 * time.Millisecond,
			}

			repo := models.Repo{
				FullName: "runatlantis/atlantis",
				Owner:    "runatlantis",
				Name:     "atlantis",
			}

			err = client.UpdateStatus(
				logger,
				repo,
				models.PullRequest{
					Num:        1,
					BaseRepo:   repo,
					HeadCommit: "sha",
					HeadBranch: updateStatusHeadBranch,
				},
				c.status,
				updateStatusSrc,
				updateStatusDescription,
				updateStatusTargetUrl,
			)
			Ok(t, err)

			Assert(t, c.expNumberOfRequests == handledNumberOfRequests,
				fmt.Sprintf("expected %d number of requests, but processed %d", c.expNumberOfRequests, handledNumberOfRequests))
		})
	}
}

func TestClient_UpdateStatusSetCommitStatusConflictRetryable(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	cases := []struct {
		status              models.CommitStatus
		numberOfConflicts   int
		expNumberOfRequests int
		expState            string
		expError            bool
	}{
		// Ensure that 0 x 409 Conflict succeeds
		{
			status:              models.PendingCommitStatus,
			numberOfConflicts:   0,
			expNumberOfRequests: 1,
			expState:            "running",
		},
		// Ensure that 5 x 409 Conflict still succeeds
		{
			status:              models.PendingCommitStatus,
			numberOfConflicts:   5,
			expNumberOfRequests: 6,
			expState:            "running",
		},
		// Ensure that 10 x 409 Conflict still fail due to running out of retries
		{
			status:              models.FailedCommitStatus,
			numberOfConflicts:   100, // anything larger than 10 is fine
			expNumberOfRequests: 10,
			expState:            "failed",
			expError:            true,
		},
	}
	for _, c := range cases {
		t.Run(c.expState, func(t *testing.T) {
			handledNumberOfRequests := 0

			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
						handledNumberOfRequests++
						shouldSendConflict := handledNumberOfRequests <= c.numberOfConflicts

						var updateStatusJsonBody UpdateStatusJsonBody
						err := json.NewDecoder(r.Body).Decode(&updateStatusJsonBody)
						Ok(t, err)

						Equals(t, c.expState, updateStatusJsonBody.State)
						Equals(t, updateStatusSrc, updateStatusJsonBody.Context)
						Equals(t, updateStatusTargetUrl, updateStatusJsonBody.TargetUrl)
						Equals(t, updateStatusDescription, updateStatusJsonBody.Description)

						defer r.Body.Close() // nolint: errcheck

						if shouldSendConflict {
							w.WriteHeader(http.StatusConflict)
						}

						getCommitJsonResponse, err := json.Marshal(EmptyStruct{})
						Ok(t, err)

						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
						w.WriteHeader(http.StatusOK)

						getCommitResponse := GetCommitResponse{
							LastPipeline: &GetCommitResponseLastPipeline{
								ID:  gitlabPipelineSuccessMrID,
								SHA: "sha",
								Ref: updateStatusHeadBranch,
							},
						}
						getCommitJsonResponse, err := json.Marshal(getCommitResponse)
						Ok(t, err)

						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/":
						// Rate limiter requests.
						w.WriteHeader(http.StatusOK)

					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)
			client := &Client{
				Client:          internalClient,
				Version:         nil,
				PollingInterval: 10 * time.Millisecond,
			}

			repo := models.Repo{
				FullName: "runatlantis/atlantis",
				Owner:    "runatlantis",
				Name:     "atlantis",
			}
			err = client.UpdateStatus(
				logger,
				repo,
				models.PullRequest{
					Num:        1,
					BaseRepo:   repo,
					HeadCommit: "sha",
					HeadBranch: "test",
				},
				c.status,
				updateStatusSrc,
				updateStatusDescription,
				updateStatusTargetUrl,
			)

			if c.expError {
				ErrContains(t, "failed to update commit status for 'runatlantis/atlantis' @ 'sha' to 'src' after 10 attempts", err)
				ErrContains(t, "409", err)
			} else {
				Ok(t, err)
			}

			Assert(t, c.expNumberOfRequests == handledNumberOfRequests,
				fmt.Sprintf("expected %d number of requests, but processed %d", c.expNumberOfRequests, handledNumberOfRequests))
		})
	}
}

func TestClient_UpdateStatusWithRetryEnabled(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	cases := []struct {
		name                  string
		nullPipelineResponses int
		expGetCommitRequests  int
		expPipelineIdSet      bool
	}{
		{
			name:                  "waits up to 3 attempts for pipeline",
			nullPipelineResponses: 1,
			expGetCommitRequests:  2,
			expPipelineIdSet:      true,
		},
		{
			name:                  "gives up after 3 attempts and uses ref",
			nullPipelineResponses: 10,
			expGetCommitRequests:  5,
			expPipelineIdSet:      false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			getCommitRequests := 0

			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
						getCommitRequests++
						w.WriteHeader(http.StatusOK)

						var getCommitResponse GetCommitResponse
						if getCommitRequests > c.nullPipelineResponses {
							getCommitResponse = GetCommitResponse{
								LastPipeline: &GetCommitResponseLastPipeline{
									ID:  gitlabPipelineSuccessMrID,
									SHA: "sha",
									Ref: updateStatusHeadBranch,
								},
							}
						}

						getCommitJsonResponse, err := json.Marshal(getCommitResponse)
						Ok(t, err)
						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
						var updateStatusJsonBody UpdateStatusJsonBody
						err := json.NewDecoder(r.Body).Decode(&updateStatusJsonBody)
						Ok(t, err)
						defer r.Body.Close()

						if c.expPipelineIdSet {
							Equals(t, gitlabPipelineSuccessMrID, updateStatusJsonBody.PipelineId)
							Equals(t, "", updateStatusJsonBody.Ref)
						} else {
							Equals(t, int64(0), updateStatusJsonBody.PipelineId)
							Equals(t, updateStatusHeadBranch, updateStatusJsonBody.Ref)
						}

						w.WriteHeader(http.StatusOK)
						setStatusJsonResponse, err := json.Marshal(EmptyStruct{})
						Ok(t, err)
						_, err = w.Write(setStatusJsonResponse)
						Ok(t, err)

					case "/api/v4/":
						w.WriteHeader(http.StatusOK)

					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))
			defer testServer.Close()

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)

			client := &Client{
				Client:             internalClient,
				Version:            nil,
				StatusRetryEnabled: true,
				PollingInterval:    10 * time.Millisecond,
			}

			repo := models.Repo{
				FullName: "runatlantis/atlantis",
				Owner:    "runatlantis",
				Name:     "atlantis",
			}

			err = client.UpdateStatus(
				logger,
				repo,
				models.PullRequest{
					Num:        1,
					BaseRepo:   repo,
					HeadCommit: "sha",
					HeadBranch: updateStatusHeadBranch,
				},
				models.PendingCommitStatus,
				updateStatusSrc,
				updateStatusDescription,
				updateStatusTargetUrl,
			)
			Ok(t, err)

			Equals(t, c.expGetCommitRequests, getCommitRequests)
		})
	}
}

func TestIsPipelineAdoptable(t *testing.T) {
	pull := models.PullRequest{
		Num:        7,
		HeadCommit: "sha",
		HeadBranch: updateStatusHeadBranch,
	}

	cases := []struct {
		name     string
		pipeline *gitlab.PipelineInfo
		exp      bool
	}{
		{
			name:     "nil pipeline",
			pipeline: nil,
			exp:      false,
		},
		{
			name:     "external pipeline on bare branch ref",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "test", Source: "external"},
			exp:      true,
		},
		{
			name:     "push pipeline on bare branch ref",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "test", Source: "push"},
			exp:      true,
		},
		{
			name:     "push pipeline on fully qualified branch ref",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "refs/heads/test", Source: "push"},
			exp:      true,
		},
		{
			name:     "merge request pipeline",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "refs/merge-requests/7/head", Source: "merge_request_event"},
			exp:      true,
		},
		{
			name:     "external pipeline on fully qualified branch ref",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "refs/heads/test", Source: "external"},
			exp:      false,
		},
		{
			name:     "external pipeline on merge request ref",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "refs/merge-requests/7/head", Source: "external"},
			exp:      false,
		},
		{
			name:     "pipeline on another branch",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "other", Source: "push"},
			exp:      false,
		},
		{
			name:     "pipeline on another merge request",
			pipeline: &gitlab.PipelineInfo{SHA: "sha", Ref: "refs/merge-requests/8/head", Source: "merge_request_event"},
			exp:      false,
		},
		{
			name:     "pipeline for another commit",
			pipeline: &gitlab.PipelineInfo{SHA: "other-sha", Ref: "test", Source: "push"},
			exp:      false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			Equals(t, c.exp, isPipelineAdoptable(c.pipeline, pull))
		})
	}
}

// Test that UpdateStatus only attaches the commit status to a pipeline that
// belongs to the merge request, and that it falls back to the Ref without
// retrying when the commit's last pipeline belongs to someone else.
// See https://github.com/runatlantis/atlantis/issues/6871 and
// https://github.com/runatlantis/atlantis/issues/5228.
func TestClient_UpdateStatusPipelineAdoption(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	const foreignPipelineID = 999

	cases := []struct {
		name          string
		lastPipeline  GetCommitResponseLastPipeline
		expPipelineId int64
		expRef        string
	}{
		{
			name:          "adopts external pipeline on bare branch ref",
			lastPipeline:  GetCommitResponseLastPipeline{ID: gitlabPipelineSuccessMrID, SHA: "sha", Ref: updateStatusHeadBranch, Source: "external"},
			expPipelineId: gitlabPipelineSuccessMrID,
		},
		{
			name:          "adopts push pipeline on bare branch ref",
			lastPipeline:  GetCommitResponseLastPipeline{ID: gitlabPipelineSuccessMrID, SHA: "sha", Ref: updateStatusHeadBranch, Source: "push"},
			expPipelineId: gitlabPipelineSuccessMrID,
		},
		{
			name:          "adopts push pipeline on fully qualified branch ref",
			lastPipeline:  GetCommitResponseLastPipeline{ID: gitlabPipelineSuccessMrID, SHA: "sha", Ref: "refs/heads/" + updateStatusHeadBranch, Source: "push"},
			expPipelineId: gitlabPipelineSuccessMrID,
		},
		{
			name:          "adopts merge request pipeline",
			lastPipeline:  GetCommitResponseLastPipeline{ID: gitlabPipelineSuccessMrID, SHA: "sha", Ref: "refs/merge-requests/7/head", Source: "merge_request_event"},
			expPipelineId: gitlabPipelineSuccessMrID,
		},
		{
			name:         "rejects external pipeline from another status poster",
			lastPipeline: GetCommitResponseLastPipeline{ID: foreignPipelineID, SHA: "sha", Ref: "refs/heads/" + updateStatusHeadBranch, Source: "external"},
			expRef:       updateStatusHeadBranch,
		},
		{
			name:         "rejects pipeline on another branch",
			lastPipeline: GetCommitResponseLastPipeline{ID: foreignPipelineID, SHA: "sha", Ref: "other-branch", Source: "push"},
			expRef:       updateStatusHeadBranch,
		},
		{
			name:         "rejects pipeline for another commit",
			lastPipeline: GetCommitResponseLastPipeline{ID: foreignPipelineID, SHA: "other-sha", Ref: updateStatusHeadBranch, Source: "push"},
			expRef:       updateStatusHeadBranch,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			getCommitRequests := 0
			setStatusRequests := 0

			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
						getCommitRequests++
						w.WriteHeader(http.StatusOK)

						getCommitResponse := GetCommitResponse{
							LastPipeline: &c.lastPipeline,
						}
						getCommitJsonResponse, err := json.Marshal(getCommitResponse)
						Ok(t, err)
						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
						setStatusRequests++
						var updateStatusJsonBody UpdateStatusJsonBody
						err := json.NewDecoder(r.Body).Decode(&updateStatusJsonBody)
						Ok(t, err)
						defer r.Body.Close() // nolint: errcheck

						Equals(t, c.expPipelineId, updateStatusJsonBody.PipelineId)
						Equals(t, c.expRef, updateStatusJsonBody.Ref)

						w.WriteHeader(http.StatusOK)
						setStatusJsonResponse, err := json.Marshal(EmptyStruct{})
						Ok(t, err)
						_, err = w.Write(setStatusJsonResponse)
						Ok(t, err)

					case "/api/v4/":
						// Rate limiter requests.
						w.WriteHeader(http.StatusOK)

					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))
			defer testServer.Close()

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)

			// Enable status retries so that any retry on a rejected pipeline
			// would show up as additional GetCommit requests.
			client := &Client{
				Client:             internalClient,
				Version:            nil,
				StatusRetryEnabled: true,
				PollingInterval:    10 * time.Millisecond,
			}

			repo := models.Repo{
				FullName: "runatlantis/atlantis",
				Owner:    "runatlantis",
				Name:     "atlantis",
			}

			err = client.UpdateStatus(
				logger,
				repo,
				models.PullRequest{
					Num:        7,
					BaseRepo:   repo,
					HeadCommit: "sha",
					HeadBranch: updateStatusHeadBranch,
				},
				models.PendingCommitStatus,
				updateStatusSrc,
				updateStatusDescription,
				updateStatusTargetUrl,
			)
			Ok(t, err)

			Equals(t, 1, getCommitRequests)
			Equals(t, 1, setStatusRequests)
		})
	}
}

// Test that UpdateStatus stops retrying and falls back to the Ref when GitLab
// rejects a commit status because the adopted pipeline failed with a CI
// configuration error. GitLab validates that only when a pipeline ID is sent,
// so dropping the ID both unblocks the status and stops the ten retries.
// See https://github.com/runatlantis/atlantis/issues/7134.
func TestClient_UpdateStatusPipelineConfigurationError(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	const (
		configurationErrorBody = `{"message":"Cannot add status to pipeline with configuration errors"}`
		unrelatedErrorBody     = `{"message":"Something else went wrong"}`
	)

	cases := []struct {
		name string
		// rejectBody is the body the server answers with HTTP 400. Requests that
		// the fallback already stripped of a pipeline ID are rejected as well, so
		// the loop budget stays observable.
		rejectBody        string
		rejectAll         bool
		expSetStatusCount int
		expLastPipelineId int
		expLastRef        string
		expError          string
	}{
		{
			name:              "falls back to the ref on the first rejection",
			rejectBody:        configurationErrorBody,
			expSetStatusCount: 2,
			expLastPipelineId: 0,
			expLastRef:        updateStatusHeadBranch,
		},
		{
			// The fallback does not consume an attempt, so one rejected request
			// plus nine retries with the Ref reach the ten-attempt budget.
			name:              "does not fall back a second time once the pipeline ID is gone",
			rejectBody:        configurationErrorBody,
			rejectAll:         true,
			expSetStatusCount: 11,
			expLastPipelineId: 0,
			expLastRef:        updateStatusHeadBranch,
			expError:          "Cannot add status to pipeline with configuration errors",
		},
		{
			name:              "keeps the pipeline ID and retries unrelated 400 responses",
			rejectBody:        unrelatedErrorBody,
			rejectAll:         true,
			expSetStatusCount: 10,
			expLastPipelineId: gitlabPipelineSuccessMrID,
			expError:          "Something else went wrong",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setStatusRequests := 0
			var lastUpdateStatusJsonBody UpdateStatusJsonBody

			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
						w.WriteHeader(http.StatusOK)

						getCommitResponse := GetCommitResponse{
							LastPipeline: &GetCommitResponseLastPipeline{
								ID:     gitlabPipelineSuccessMrID,
								SHA:    "sha",
								Ref:    "refs/merge-requests/7/head",
								Source: "merge_request_event",
							},
						}
						getCommitJsonResponse, err := json.Marshal(getCommitResponse)
						Ok(t, err)
						_, err = w.Write(getCommitJsonResponse)
						Ok(t, err)

					case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
						setStatusRequests++
						var updateStatusJsonBody UpdateStatusJsonBody
						err := json.NewDecoder(r.Body).Decode(&updateStatusJsonBody)
						Ok(t, err)
						defer r.Body.Close() // nolint: errcheck

						Equals(t, updateStatusSrc, updateStatusJsonBody.Context)
						Equals(t, updateStatusTargetUrl, updateStatusJsonBody.TargetUrl)
						Equals(t, updateStatusDescription, updateStatusJsonBody.Description)
						lastUpdateStatusJsonBody = updateStatusJsonBody

						if c.rejectAll || setStatusRequests == 1 {
							w.WriteHeader(http.StatusBadRequest)
							_, err = w.Write([]byte(c.rejectBody))
							Ok(t, err)
							return
						}

						w.WriteHeader(http.StatusOK)
						setStatusJsonResponse, err := json.Marshal(EmptyStruct{})
						Ok(t, err)
						_, err = w.Write(setStatusJsonResponse)
						Ok(t, err)

					case "/api/v4/":
						// Rate limiter requests.
						w.WriteHeader(http.StatusOK)

					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))
			defer testServer.Close()

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)

			client := &Client{
				Client:          internalClient,
				Version:         nil,
				PollingInterval: 10 * time.Millisecond,
			}

			repo := models.Repo{
				FullName: "runatlantis/atlantis",
				Owner:    "runatlantis",
				Name:     "atlantis",
			}

			err = client.UpdateStatus(
				logger,
				repo,
				models.PullRequest{
					Num:        7,
					BaseRepo:   repo,
					HeadCommit: "sha",
					HeadBranch: updateStatusHeadBranch,
				},
				models.PendingCommitStatus,
				updateStatusSrc,
				updateStatusDescription,
				updateStatusTargetUrl,
			)

			if c.expError != "" {
				ErrContains(t, "failed to update commit status for 'runatlantis/atlantis' @ 'sha' to 'src' after 10 attempts", err)
				ErrContains(t, c.expError, err)
			} else {
				Ok(t, err)
			}

			Equals(t, c.expSetStatusCount, setStatusRequests)
			Equals(t, c.expLastPipelineId, lastUpdateStatusJsonBody.PipelineId)
			Equals(t, c.expLastRef, lastUpdateStatusJsonBody.Ref)
		})
	}
}

func mustReadFile(t *testing.T, filename string) []byte {
	ret, err := os.ReadFile(filename)
	Ok(t, err)
	return ret
}

func TestClient_PullIsMergeable(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	gitlabClientUnderTest = true
	gitlabVersionOver15_6 := "15.8.3-ee"
	gitlabVersion15_6 := "15.6.0-ee"
	gitlabVersionUnder15_6 := "15.3.2-ce"
	gitlabServerVersions := []string{gitlabVersionOver15_6, gitlabVersion15_6, gitlabVersionUnder15_6}
	vcsStatusName := "atlantis-test"
	defaultMr := 1
	noHeadPipelineMR := 2
	ciMustPassMR := 3
	needRebaseMR := 4
	remainingApprovalsMR := 5
	blockingDiscussionsUnresolvedMR := 6
	workInProgressMR := 7
	pipelineSkippedMR := 8

	// Any IsMergeable logic that depends on data from the project itself is too difficult to test here.
	// See TestClient_gitlabPullIsMergeable

	projectSuccess, err := os.ReadFile("testdata/project-success.json")
	Ok(t, err)

	mrs := map[int][]byte{
		defaultMr:                       mustReadFile(t, "testdata/pipeline-success.json"),
		noHeadPipelineMR:                mustReadFile(t, "testdata/head-pipeline-not-available.json"),
		ciMustPassMR:                    mustReadFile(t, "testdata/detailed-merge-status-ci-must-pass.json"),
		needRebaseMR:                    mustReadFile(t, "testdata/detailed-merge-status-need-rebase.json"),
		remainingApprovalsMR:            mustReadFile(t, "testdata/pipeline-remaining-approvals.json"),
		blockingDiscussionsUnresolvedMR: mustReadFile(t, "testdata/pipeline-blocking-discussions-unresolved.json"),
		workInProgressMR:                mustReadFile(t, "testdata/pipeline-work-in-progress.json"),
		pipelineSkippedMR:               mustReadFile(t, "testdata/pipeline-with-pipeline-skipped.json"),
	}

	cases := []struct {
		statusName     string
		status         models.CommitStatus
		gitlabVersions []string
		mrID           int
		expState       models.MergeableStatus
	}{
		{
			fmt.Sprintf("%s/apply: resource/default", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/apply", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/plan: resource/default", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan: resource/default has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan: resource/default", vcsStatusName)},
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.PendingCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status pending", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.SuccessCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			"ci/external-pipeline",
			models.FailedCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/external-pipeline has status failed",
				BlockingStatuses: []string{"ci/external-pipeline"},
			},
		},
		{
			"ci/external-pipeline",
			models.PendingCommitStatus,
			gitlabServerVersions,
			defaultMr,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/external-pipeline has status pending",
				BlockingStatuses: []string{"ci/external-pipeline"},
			},
		},
		{
			fmt.Sprintf("%s/apply", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			ciMustPassMR,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			ciMustPassMR,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		// This MR should be listed as not mergeable. However, in older versions they don't have detailed_merge_status,
		// so our code can only see the merge_status field (deprecated in 15.6), which says can_be_merged.
		{
			fmt.Sprintf("%s/apply", vcsStatusName),
			models.SuccessCommitStatus,
			[]string{gitlabVersionUnder15_6},
			needRebaseMR,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/apply", vcsStatusName),
			models.SuccessCommitStatus,
			[]string{gitlabVersion15_6, gitlabVersionOver15_6},
			needRebaseMR,
			models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Merge status is need_rebase",
			},
		},
		{
			fmt.Sprintf("%s/apply: resource/default", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			noHeadPipelineMR,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/apply", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			noHeadPipelineMR,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/plan: resource/default", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			noHeadPipelineMR,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan: resource/default has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan: resource/default", vcsStatusName)},
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.PendingCommitStatus,
			gitlabServerVersions,
			noHeadPipelineMR,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status pending", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.FailedCommitStatus,
			gitlabServerVersions,
			noHeadPipelineMR,
			models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.SuccessCommitStatus,
			gitlabServerVersions,
			noHeadPipelineMR,
			models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.SuccessCommitStatus,
			gitlabServerVersions,
			remainingApprovalsMR,
			models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Still require 2 approvals",
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.SuccessCommitStatus,
			gitlabServerVersions,
			blockingDiscussionsUnresolvedMR,
			models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Blocking discussions unresolved",
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.SuccessCommitStatus,
			gitlabServerVersions,
			workInProgressMR,
			models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Work in progress",
			},
		},
		{
			fmt.Sprintf("%s/plan", vcsStatusName),
			models.SuccessCommitStatus,
			gitlabServerVersions,
			pipelineSkippedMR,
			models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Pipeline was skipped",
			},
		},
	}
	for _, c := range cases {
		for _, serverVersion := range c.gitlabVersions {
			t.Run(c.statusName, func(t *testing.T) {
				testServer := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						switch {
						case r.RequestURI == "/api/v4/":
							// Rate limiter requests.
							w.WriteHeader(http.StatusOK)

						case strings.HasPrefix(r.RequestURI, "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/"):
							// Extract merge request ID
							mrPart := strings.TrimPrefix(r.RequestURI, "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/")
							mrID, err := strconv.Atoi(mrPart)
							if err != nil {
								t.Errorf("invalid MR id in URI %q", r.RequestURI)
								http.Error(w, "bad request", http.StatusBadRequest)
								return
							}
							response, ok := mrs[mrID]
							if !ok {
								t.Errorf("invalid MR id %d", mrID)
								http.Error(w, "not found", http.StatusNotFound)
								return
							}

							w.WriteHeader(http.StatusOK)
							w.Write(response) // nolint: errcheck

						case r.RequestURI == fmt.Sprintf("/api/v4/projects/%v", projectID):
							w.WriteHeader(http.StatusOK)
							w.Write(projectSuccess) // nolint: errcheck
						case r.URL.Path == fmt.Sprintf("/api/v4/projects/%v/repository/commits/67cb91d3f6198189f433c045154a885784ba6977/statuses", projectID):
							w.WriteHeader(http.StatusOK)
							response := fmt.Sprintf(`[{"id":133702594,"sha":"67cb91d3f6198189f433c045154a885784ba6977","ref":"patch-1-merger","status":"%s","name":"%s","target_url":null,"description":"ApplySuccess","created_at":"2018-12-12T18:31:57.957Z","started_at":null,"finished_at":"2018-12-12T18:31:58.480Z","allow_failure":false,"coverage":null,"author":{"id":1755902,"username":"lkysow","name":"LukeKysow","state":"active","avatar_url":"https://secure.gravatar.com/avatar/25fd57e71590fe28736624ff24d41c5f?s=80&d=identicon","web_url":"https://gitlab.com/lkysow"}}]`, c.status, c.statusName)
							w.Write([]byte(response)) // nolint: errcheck
						case r.RequestURI == "/api/v4/version":
							w.WriteHeader(http.StatusOK)
							w.Header().Set("Content-Type", "application/json")
							type version struct {
								Version string
							}
							v := version{Version: serverVersion}
							err := json.NewEncoder(w).Encode(v)
							Ok(t, err)
						default:
							t.Errorf("got unexpected request at %q", r.RequestURI)
							http.Error(w, "not found", http.StatusNotFound)
						}
					}))

				internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
				Ok(t, err)
				client := &Client{
					Client:  internalClient,
					Version: nil,
				}

				repo := models.Repo{
					FullName: "runatlantis/atlantis",
					Owner:    "runatlantis",
					Name:     "atlantis",
					VCSHost: models.VCSHost{
						Type:     models.Gitlab,
						Hostname: "gitlab.com",
					},
				}

				mergeable, err := client.PullIsMergeable(
					logger,
					repo,
					models.PullRequest{
						Num:        c.mrID,
						BaseRepo:   repo,
						HeadCommit: "67cb91d3f6198189f433c045154a885784ba6977",
					}, vcsStatusName, []string{})

				Ok(t, err)
				Equals(t, c.expState, mergeable)
			})
		}
	}
}

func TestClient_PullIsMergeable_MultipleStatuses(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	gitlabClientUnderTest = true
	vcsStatusName := "atlantis-test"

	projectSuccess, err := os.ReadFile("testdata/project-success.json")
	Ok(t, err)

	mergeableMRData := mustReadFile(t, "testdata/pipeline-success.json")
	approvalsBlockedMRData := mustReadFile(t, "testdata/pipeline-remaining-approvals.json")

	type testStatus struct {
		Name     string
		Status   string // GitLab API status string: "success", "failed", "running", "pending"
		Ref      string // GitLab API ref. Empty defaults to the MR's source_branch (mrSourceBranch) for backward compat.
		EmptyRef bool   // When true, the status is serialised with an empty ref instead of defaulting.
	}

	// pipeline-success.json: iid=13, source_branch="patch-1-merger".
	const mrSourceBranch = "patch-1-merger"
	const mrHeadRef = "refs/merge-requests/13/head"
	const mrMergeRef = "refs/merge-requests/13/merge"

	cases := []struct {
		description   string
		vcsStatusName string
		mrData        []byte
		statuses      []testStatus
		expState      models.MergeableStatus
	}{
		{
			description:   "skippable Atlantis status types are skipped",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success"},
				{Name: fmt.Sprintf("%s/policy_check", vcsStatusName), Status: "failed"},
				{Name: fmt.Sprintf("%s/apply", vcsStatusName), Status: "failed"},
				{Name: fmt.Sprintf("%s/apply: myproject/default", vcsStatusName), Status: "failed"},
				{Name: fmt.Sprintf("%s/pre_workflow_hook: validate", vcsStatusName), Status: "failed"},
				{Name: fmt.Sprintf("%s/post_workflow_hook: cleanup", vcsStatusName), Status: "running"},
			},
			expState: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			description:   "Atlantis failed plan status still blocks",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "failed"},
				{Name: fmt.Sprintf("%s/apply", vcsStatusName), Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		{
			description:   "Atlantis running project plan status still blocks",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan: myproject/default", vcsStatusName), Status: "running"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan: myproject/default has status running", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan: myproject/default", vcsStatusName)},
			},
		},
		{
			description:   "non-Atlantis status still blocks",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/apply", vcsStatusName), Status: "failed"},
				{Name: "ci/build", Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "non-Atlantis running status still blocks",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/apply", vcsStatusName), Status: "running"},
				{Name: "ci/build", Status: "running"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status running",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "unknown status under Atlantis namespace still blocks",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/security", vcsStatusName), Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/security has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/security", vcsStatusName)},
			},
		},
		{
			description:   "custom vcs-status-name only skips Atlantis status names",
			vcsStatusName: "ci",
			statuses: []testStatus{
				{Name: "ci/apply", Status: "failed"},
				{Name: "ci/build", Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "mixed Atlantis failures with passing external status",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/policy_check", vcsStatusName), Status: "failed"},
				{Name: fmt.Sprintf("%s/apply: myproject/default", vcsStatusName), Status: "failed"},
				{Name: "ci/build", Status: "success"},
			},
			expState: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			description:   "running plan blocks stale apply",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan: infra/production", vcsStatusName), Status: "running"},
				{Name: fmt.Sprintf("%s/plan: infra/staging", vcsStatusName), Status: "success"},
				{Name: fmt.Sprintf("%s/apply: infra/staging", vcsStatusName), Status: "success"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan: infra/production has status running", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan: infra/production", vcsStatusName)},
			},
		},
		{
			description:   "custom vcs-status-name prefix is matched for skippable status",
			vcsStatusName: "mycompany-atlantis",
			statuses: []testStatus{
				{Name: "mycompany-atlantis/apply", Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			description:   "prefix boundary: slash separator prevents false positive",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s-extra/plan", vcsStatusName), Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s-extra/plan has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s-extra/plan", vcsStatusName)},
			},
		},
		{
			description:   "multiple blockers are de-duplicated and sorted deterministically",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/zzz", Status: "failed"},
				{Name: "ci/aaa", Status: "running"},
				{Name: "ci/zzz", Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/aaa has status running",
				BlockingStatuses: []string{"ci/aaa", "ci/zzz"},
			},
		},
		{
			description:   "MR-level blocker is not bypassed by unrelated plan blocker",
			vcsStatusName: vcsStatusName,
			mrData:        approvalsBlockedMRData,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan: other-project", vcsStatusName), Status: "failed"},
			},
			expState: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Still require 2 approvals",
			},
		},
		{
			description:   "cross-ref failed plan from another MR sharing the SHA is ignored",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "failed", Ref: "refs/merge-requests/231/head"},
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success", Ref: mrHeadRef},
				{Name: fmt.Sprintf("%s/plan: c-equity", vcsStatusName), Status: "success", Ref: mrSourceBranch},
			},
			expState: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			description:   "own-ref failed plan still blocks (refs/merge-requests head)",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "failed", Ref: mrHeadRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		{
			description:   "own merge-result ref failed plan still blocks",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "failed", Ref: mrMergeRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan", vcsStatusName)},
			},
		},
		{
			description:   "own merge-result ref is kept when head-ref status exists",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success", Ref: mrHeadRef},
				{Name: "ci/merged-result", Status: "failed", Ref: mrMergeRef},
				{Name: "ci/shared-branch", Status: "failed", Ref: mrSourceBranch},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/merged-result has status failed",
				BlockingStatuses: []string{"ci/merged-result", "ci/shared-branch"},
			},
		},
		{
			description:   "status with empty ref is treated as MR-owned (fallback path)",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", EmptyRef: true},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "empty ref is honored even when MR head-ref status exists (strict path)",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", EmptyRef: true},
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success", Ref: mrHeadRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "cross-ref non-Atlantis failure is also ignored",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", Ref: "refs/merge-requests/999/head"},
			},
			expState: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			description:   "source_branch-only CI failure still blocks when MR head-ref status exists",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", Ref: mrSourceBranch},
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success", Ref: mrHeadRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "source_branch-only CI failure still blocks when MR merge-result status exists",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", Ref: mrSourceBranch},
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success", Ref: mrMergeRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "branch-tagged Atlantis plan failure still blocks when no same-name MR status exists",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan: other-project", vcsStatusName), Status: "failed", Ref: mrSourceBranch},
				{Name: fmt.Sprintf("%s/plan", vcsStatusName), Status: "success", Ref: mrHeadRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan: other-project has status failed", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan: other-project", vcsStatusName)},
			},
		},
		{
			description:   "branch-tagged Atlantis running plan still blocks when no same-name MR status exists",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: fmt.Sprintf("%s/plan: infra/production", vcsStatusName), Status: "running", Ref: mrSourceBranch},
				{Name: "ci/merged-result", Status: "success", Ref: mrMergeRef},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           fmt.Sprintf("Pipeline %s/plan: infra/production has status running", vcsStatusName),
				BlockingStatuses: []string{fmt.Sprintf("%s/plan: infra/production", vcsStatusName)},
			},
		},
		{
			description:   "fallback to source_branch when no head-ref status exists",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", Ref: mrSourceBranch},
			},
			expState: models.MergeableStatus{
				IsMergeable:      false,
				Reason:           "Pipeline ci/build has status failed",
				BlockingStatuses: []string{"ci/build"},
			},
		},
		{
			description:   "source_branch CI failure is ignored when same head-ref status succeeds",
			vcsStatusName: vcsStatusName,
			statuses: []testStatus{
				{Name: "ci/build", Status: "failed", Ref: mrSourceBranch},
				{Name: "ci/build", Status: "success", Ref: mrHeadRef},
			},
			expState: models.MergeableStatus{
				IsMergeable: true,
			},
		},
	}

	gitlabVersions := []string{"15.8.3-ee", "15.6.0-ee", "15.3.2-ce"}

	for _, c := range cases {
		for _, serverVersion := range gitlabVersions {
			t.Run(fmt.Sprintf("%s_%s", c.description, serverVersion), func(t *testing.T) {
				mrData := c.mrData
				if mrData == nil {
					mrData = mergeableMRData
				}
				// Build the commit statuses JSON response
				var statusEntries []string
				for i, s := range c.statuses {
					ref := s.Ref
					if !s.EmptyRef && ref == "" {
						ref = mrSourceBranch
					}
					statusEntries = append(statusEntries, fmt.Sprintf(
						`{"id":%d,"sha":"67cb91d3f6198189f433c045154a885784ba6977","ref":"%s","status":"%s","name":"%s","target_url":null,"description":"test","created_at":"2018-12-12T18:31:57.957Z","started_at":null,"finished_at":"2018-12-12T18:31:58.480Z","allow_failure":false,"coverage":null,"author":{"id":1755902,"username":"lkysow","name":"LukeKysow","state":"active","avatar_url":"https://secure.gravatar.com/avatar/25fd57e71590fe28736624ff24d41c5f?s=80&d=identicon","web_url":"https://gitlab.com/lkysow"}}`,
						133702594+i, ref, s.Status, s.Name))
				}
				statusesJSON := "[" + strings.Join(statusEntries, ",") + "]"

				testServer := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						switch {
						case r.RequestURI == "/api/v4/":
							w.WriteHeader(http.StatusOK)

						case strings.HasPrefix(r.RequestURI, "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/"):
							w.WriteHeader(http.StatusOK)
							w.Write(mrData) // nolint: errcheck

						case r.RequestURI == fmt.Sprintf("/api/v4/projects/%v", projectID):
							w.WriteHeader(http.StatusOK)
							w.Write(projectSuccess) // nolint: errcheck

						case r.URL.Path == fmt.Sprintf("/api/v4/projects/%v/repository/commits/67cb91d3f6198189f433c045154a885784ba6977/statuses", projectID):
							w.WriteHeader(http.StatusOK)
							w.Write([]byte(statusesJSON)) // nolint: errcheck

						case r.RequestURI == "/api/v4/version":
							w.WriteHeader(http.StatusOK)
							w.Header().Set("Content-Type", "application/json")
							type version struct {
								Version string
							}
							v := version{Version: serverVersion}
							err := json.NewEncoder(w).Encode(v)
							Ok(t, err)

						default:
							t.Errorf("got unexpected request at %q", r.RequestURI)
							http.Error(w, "not found", http.StatusNotFound)
						}
					}))
				defer testServer.Close()

				internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
				Ok(t, err)
				client := &Client{
					Client:  internalClient,
					Version: nil,
				}

				repo := models.Repo{
					FullName: "runatlantis/atlantis",
					Owner:    "runatlantis",
					Name:     "atlantis",
					VCSHost: models.VCSHost{
						Type:     models.Gitlab,
						Hostname: "gitlab.com",
					},
				}

				mergeable, err := client.PullIsMergeable(
					logger,
					repo,
					models.PullRequest{
						Num:        1,
						BaseRepo:   repo,
						HeadCommit: "67cb91d3f6198189f433c045154a885784ba6977",
					}, c.vcsStatusName, []string{})

				Ok(t, err)
				Equals(t, c.expState, mergeable)
			})
		}
	}
}

func TestClient_gitlabIsMergeable(t *testing.T) {
	// Test the helper gitlabIsMergeable directly

	cases := []struct {
		description                 string
		mr                          *gitlab.MergeRequest
		project                     *gitlab.Project
		supportsDetailedMergeStatus bool
		legacyMergeStatus           string
		legacyApprovalsBeforeMerge  int
		expected                    models.MergeableStatus
	}{
		{
			description: "requires approvals",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "mergeable",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			legacyApprovalsBeforeMerge:  2,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Still require 2 approvals",
			},
		},
		{
			description: "blocking discussions unresolved",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: false,
					DetailedMergeStatus:         "mergeable",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Blocking discussions unresolved",
			},
		},
		{
			description: "work in progress",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "mergeable",
				},
				WorkInProgress: true, //nolint:staticcheck // Exercise compatibility with older GitLab JSON responses.
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Work in progress",
			},
		},
		{
			description: "draft",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "mergeable",
					Draft:                       true,
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Work in progress",
			},
		},
		{
			description: "pipeline skipped and not allowed",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "mergeable",
				},
				HeadPipeline: &gitlab.Pipeline{Status: "skipped"},
			},
			project: &gitlab.Project{
				AllowMergeOnSkippedPipeline: false,
			},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Pipeline was skipped",
			},
		},
		{
			description: "pipeline skipped and is allowed",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "mergeable",
				},
				HeadPipeline: &gitlab.Pipeline{Status: "skipped"},
			},
			supportsDetailedMergeStatus: true,
			project: &gitlab.Project{
				AllowMergeOnSkippedPipeline: true,
			},
			expected: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		{
			description: "detailed merge status mergeable",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "mergeable",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected:                    models.MergeableStatus{IsMergeable: true},
		},
		{
			description: "detailed merge status ci_still_running",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "ci_still_running",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected:                    models.MergeableStatus{IsMergeable: true},
		},
		{
			description: "detailed merge status ci_must_pass",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "ci_must_pass",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected:                    models.MergeableStatus{IsMergeable: true},
		},
		{
			description: "detailed merge status need_rebase",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "need_rebase",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Merge status is need_rebase",
			},
		},
		{
			description: "detailed merge status not mergeable",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "blocked",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Merge status is blocked",
			},
		},
		{
			description: "detailed merge status can_be_merged (not a valid detailed status)",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "can_be_merged",
				},
			},
			project:                     &gitlab.Project{},
			supportsDetailedMergeStatus: true,
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Merge status is can_be_merged",
			},
		},
		{
			description: "legacy merge status can_be_merged",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
				},
			},
			project:           &gitlab.Project{},
			legacyMergeStatus: "can_be_merged",
			expected:          models.MergeableStatus{IsMergeable: true},
		},
		{
			description: "legacy merge status can_be_merged when detailed status is unsupported",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
					DetailedMergeStatus:         "need_rebase",
				},
			},
			project:           &gitlab.Project{},
			legacyMergeStatus: "can_be_merged",
			expected:          models.MergeableStatus{IsMergeable: true},
		},
		{
			description: "legacy merge status cannot be merged",
			mr: &gitlab.MergeRequest{
				BasicMergeRequest: gitlab.BasicMergeRequest{
					BlockingDiscussionsResolved: true,
				},
			},
			project:           &gitlab.Project{},
			legacyMergeStatus: "cannot_be_merged",
			expected: models.MergeableStatus{
				IsMergeable: false,
				Reason:      "Merge status is cannot_be_merged",
			},
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			actual := isMergeable(c.mr, c.project, c.supportsDetailedMergeStatus, c.legacyMergeStatus, c.legacyApprovalsBeforeMerge)
			Equals(t, c.expected, actual)
		})
	}
}

func TestClient_MarkdownPullLink(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	gitlabClientUnderTest = true
	defer func() { gitlabClientUnderTest = false }()
	client, err := New("gitlab.com", "token", []string{}, logger)
	Ok(t, err)
	pull := models.PullRequest{Num: 1}
	s, _ := client.MarkdownPullLink(pull)
	exp := "!1"
	Equals(t, exp, s)
}

func TestClient_HideOldComments(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	type notePutCallDetails struct {
		noteID  string
		comment []string
	}
	type jsonBody struct {
		Body string
	}

	authorID := 1
	authorUserName := "pipin"
	authorEmail := "admin@example.com"
	pullNum := 123

	userCommentIDs := [1]string{"1"}
	planCommentIDs := [2]string{"3", "5"}
	systemCommentIDs := [1]string{"4"}
	summaryCommentIDs := [1]string{"2"}
	planComments := [3]string{"Ran Plan for 2 projects:", "Ran Plan for dir: `stack1` workspace: `default`", "Ran Plan for 2 projects:"}
	summaryHeader := fmt.Sprintf("<!--- +-Superseded Command-+ ---><details><summary>Superseded Atlantis %s</summary>",
		command.Plan.TitleString())
	summaryFooter := "</details>"
	lineFeed := "\\n"

	issueResp := "[" +
		fmt.Sprintf(`{"id":%s,"body":"User comment","author":{"id": %d, "username":"%s", "email":"%s"},"system": false,"project_id": %d}`,
			userCommentIDs[0], authorID, authorUserName, authorEmail, pullNum) + "," +
		fmt.Sprintf(`{"id":%s,"body":"%s","author":{"id": %d, "username":"%s", "email":"%s"},"system": false,"project_id": %d}`,
			summaryCommentIDs[0], summaryHeader+lineFeed+planComments[2]+lineFeed+summaryFooter, authorID, authorUserName, authorEmail, pullNum) + "," +
		fmt.Sprintf(`{"id":%s,"body":"%s","author":{"id": %d, "username":"%s", "email":"%s"},"system": false,"project_id": %d}`,
			planCommentIDs[0], planComments[0], authorID, authorUserName, authorEmail, pullNum) + "," +
		fmt.Sprintf(`{"id":%s,"body":"System comment","author":{"id": %d, "username":"%s", "email":"%s"},"system": true,"project_id": %d}`,
			systemCommentIDs[0], authorID, authorUserName, authorEmail, pullNum) + "," +
		fmt.Sprintf(`{"id":%s,"body":"%s","author":{"id": %d, "username":"%s", "email":"%s"},"system": false,"project_id": %d}`,
			planCommentIDs[1], planComments[1], authorID, authorUserName, authorEmail, pullNum) +
		"]"

	repo := models.Repo{
		FullName: "runatlantis/atlantis",
		Owner:    "runatlantis",
		Name:     "atlantis",
		VCSHost: models.VCSHost{
			Type:     models.Gitlab,
			Hostname: "gitlab.com",
		},
	}

	cases := []struct {
		dir                  string
		processedComments    int
		processedCommentIds  []string
		processedPlanComment []string
	}{
		{
			"",
			2,
			[]string{planCommentIDs[0], planCommentIDs[1]},
			[]string{planComments[0], planComments[1]},
		},
		{
			"stack1",
			1,
			[]string{planCommentIDs[1]},
			[]string{planComments[1]},
		},
		{
			"stack2",
			0,
			[]string{},
			[]string{},
		},
	}

	for _, c := range cases {
		t.Run(c.dir, func(t *testing.T) {
			gitlabClientUnderTest = true
			defer func() { gitlabClientUnderTest = false }()
			gotNotePutCalls := make([]notePutCallDetails, 0, 1)
			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.Method {
					case "GET":
						switch r.RequestURI {
						case "/api/v4/user":
							w.WriteHeader(http.StatusOK)
							w.Header().Set("Content-Type", "application/json")
							response := fmt.Sprintf(`{"id": %d,"username": "%s", "email": "%s"}`, authorID, authorUserName, authorEmail)
							w.Write([]byte(response)) // nolint: errcheck
						case fmt.Sprintf("/api/v4/projects/runatlantis%%2Fatlantis/merge_requests/%d/notes?order_by=created_at&sort=asc", pullNum):
							w.WriteHeader(http.StatusOK)
							response := issueResp
							w.Write([]byte(response)) // nolint: errcheck
						default:
							t.Errorf("got unexpected request at %q", r.RequestURI)
							http.Error(w, "not found", http.StatusNotFound)
						}
					case "PUT":
						switch {
						case strings.HasPrefix(r.RequestURI, fmt.Sprintf("/api/v4/projects/runatlantis%%2Fatlantis/merge_requests/%d/notes/", pullNum)):
							w.WriteHeader(http.StatusOK)
							var body jsonBody
							json.NewDecoder(r.Body).Decode(&body) // nolint: errcheck
							notePutCallDetail := notePutCallDetails{
								noteID:  path.Base(r.RequestURI),
								comment: strings.Split(body.Body, "\n"),
							}
							gotNotePutCalls = append(gotNotePutCalls, notePutCallDetail)
							response := "{}"
							w.Write([]byte(response)) // nolint: errcheck
						default:
							t.Errorf("got unexpected request at %q", r.RequestURI)
							http.Error(w, "not found", http.StatusNotFound)
						}
					default:
						t.Errorf("got unexpected method at %q", r.Method)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}),
			)

			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)
			client := &Client{
				Client:  internalClient,
				Version: nil,
			}

			err = client.HidePrevCommandComments(logger, repo, pullNum, command.Plan.TitleString(), c.dir)
			Ok(t, err)

			// Check the correct number of plan comments have been processed
			Equals(t, c.processedComments, len(gotNotePutCalls))
			// Check the correct comments have been processed
			for i := 0; i < c.processedComments; i++ {
				Equals(t, c.processedCommentIds[i], gotNotePutCalls[i].noteID)
				Equals(t, summaryHeader, gotNotePutCalls[i].comment[0])
				Equals(t, c.processedPlanComment[i], gotNotePutCalls[i].comment[1])
				Equals(t, summaryFooter, gotNotePutCalls[i].comment[2])
			}
		})
	}
}

func TestClient_GetPullLabels(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	mergeSuccessWithLabel, err := os.ReadFile("testdata/merge-success-with-label.json")
	Ok(t, err)

	testServer := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.RequestURI {
			case "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/1":
				w.WriteHeader(http.StatusOK)
				w.Write(mergeSuccessWithLabel) // nolint: errcheck
			default:
				t.Errorf("got unexpected request at %q", r.RequestURI)
				http.Error(w, "not found", http.StatusNotFound)
			}
		}))

	internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
	Ok(t, err)
	client := &Client{
		Client:  internalClient,
		Version: nil,
	}

	labels, err := client.GetPullLabels(
		logger,
		models.Repo{
			FullName: "runatlantis/atlantis",
		},
		models.PullRequest{
			Num: 1,
		},
	)
	Ok(t, err)
	Equals(t, []string{"work in progress"}, labels)
}

func TestClient_GetPullLabels_EmptyResponse(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	pipelineSuccess, err := os.ReadFile("testdata/pipeline-success.json")
	Ok(t, err)

	testServer := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.RequestURI {
			case "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/1":
				w.WriteHeader(http.StatusOK)
				w.Write(pipelineSuccess) // nolint: errcheck
			default:
				t.Errorf("got unexpected request at %q", r.RequestURI)
				http.Error(w, "not found", http.StatusNotFound)
			}
		}))

	internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
	Ok(t, err)
	client := &Client{
		Client:  internalClient,
		Version: nil,
	}

	labels, err := client.GetPullLabels(
		logger,
		models.Repo{
			FullName: "runatlantis/atlantis",
		}, models.PullRequest{
			Num: 1,
		})
	Ok(t, err)
	Equals(t, 0, len(labels))
}

// GetTeamNamesForUser returns the names of the GitLab groups that the user belongs to.
func TestClient_GetTeamNamesForUser(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	groupMembershipSuccess, err := os.ReadFile("testdata/group-membership-success.json")
	Ok(t, err)

	userSuccess, err := os.ReadFile("testdata/user-success.json")
	Ok(t, err)

	userEmpty, err := os.ReadFile("testdata/user-none.json")
	Ok(t, err)

	multipleUsers, err := os.ReadFile("testdata/user-multiple.json")
	Ok(t, err)

	configuredGroups := []string{"someorg/group1", "someorg/group2", "someorg/group3", "someorg/group4"}

	cases := []struct {
		userName string
		expErr   string
		expTeams []string
	}{
		{
			userName: "testuser",
			expTeams: []string{"someorg/group1", "someorg/group2"},
		},
		{
			userName: "none",
			expErr:   "GET /users returned no user",
		},
		{
			userName: "multiuser",
			expErr:   "GET /users returned more than 1 user",
		},
		{
			userName: "missing",
		},
	}
	for _, c := range cases {
		t.Run(c.userName, func(t *testing.T) {

			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/users?username=testuser":
						w.WriteHeader(http.StatusOK)
						w.Write(userSuccess) // nolint: errcheck
					case "/api/v4/users?username=none":
						w.WriteHeader(http.StatusOK)
						w.Write(userEmpty) // nolint: errcheck
					case "/api/v4/users?username=multiuser":
						w.WriteHeader(http.StatusOK)
						w.Write(multipleUsers) // nolint: errcheck
					case "/api/v4/users?username=missing":
						http.Error(w, "not found", http.StatusNotFound)
					case "/api/v4/groups/someorg%2Fgroup1/members/123", "/api/v4/groups/someorg%2Fgroup2/members/123":
						w.WriteHeader(http.StatusOK)
						w.Write(groupMembershipSuccess) // nolint: errcheck
					case "/api/v4/groups/someorg%2Fgroup3/members/123":
						http.Error(w, "forbidden", http.StatusForbidden)
					case "/api/v4/groups/someorg%2Fgroup4/members/123":
						http.Error(w, "not found", http.StatusNotFound)
					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))
			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)
			client := &Client{
				Client:           internalClient,
				Version:          nil,
				ConfiguredGroups: configuredGroups,
			}

			teams, err := client.GetTeamNamesForUser(
				logger,
				models.Repo{
					Owner: "someorg",
				}, models.User{
					Username: c.userName,
				})
			if c.expErr == "" {
				Ok(t, err)
				Equals(t, c.expTeams, teams)
			} else {
				ErrContains(t, c.expErr, err)

			}

		})
	}
}

func TestClient_GetTeamNamesForUser_TransportErrors(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	transportErr := errors.New("gitlab transport unavailable")

	cases := []struct {
		name       string
		transport  http.RoundTripper
		errContext string
	}{
		{
			name: "listing users",
			transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return nil, transportErr
			}),
			errContext: "GET /users",
		},
		{
			name: "listing users when net/http discards a simultaneous response",
			transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				// net/http deliberately discards a response returned alongside an error.
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Status:     "404 Not Found",
					Header:     make(http.Header),
					Body:       http.NoBody,
					Request:    req,
				}, transportErr
			}),
			errContext: "GET /users",
		},
		{
			name: "getting group membership",
			transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v4/users" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Status:     "200 OK",
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`[{"id":123,"username":"testuser"}]`)),
						Request:    req,
					}, nil
				}
				return nil, transportErr
			}),
			errContext: "GET /groups/someorg/group1/members/123",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			internalClient, err := gitlab.NewClient(
				"token",
				gitlab.WithBaseURL("https://gitlab.example"),
				gitlab.WithHTTPClient(&http.Client{Transport: c.transport}),
				gitlab.WithoutRetries(),
			)
			Ok(t, err)
			client := &Client{
				Client:           internalClient,
				ConfiguredGroups: []string{"someorg/group1"},
			}

			teams, err := client.GetTeamNamesForUser(logger, models.Repo{}, models.User{Username: "testuser"})
			Equals(t, 0, len(teams))
			ErrContains(t, c.errContext, err)
			Assert(t, errors.Is(err, transportErr), "expected the transport error, got %v", err)
		})
	}
}

func TestClient_GetTeamNamesForUser_ProviderError(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"message":"provider unavailable"}`)) // nolint: errcheck
	}))
	t.Cleanup(testServer.Close)

	internalClient, err := gitlab.NewClient(
		"token",
		gitlab.WithBaseURL(testServer.URL),
		gitlab.WithoutRetries(),
	)
	Ok(t, err)
	client := &Client{Client: internalClient}

	teams, err := client.GetTeamNamesForUser(logger, models.Repo{}, models.User{Username: "testuser"})
	Equals(t, 0, len(teams))
	ErrContains(t, "GET /users returned: 500", err)
	ErrContains(t, "provider unavailable", err)
}

func TestGithubClient_DiscardReviews(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	cases := []struct {
		description   string
		repoFullName  string
		pullReqeustId int
		wantErr       bool
	}{
		{
			"success",
			"runatlantis/atlantis",
			42,
			false,
		},
		{
			"error",
			"runatlantis/atlantis",
			32,
			true,
		},
	}
	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			testServer := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.RequestURI {
					case "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/42/reset_approvals":
						w.WriteHeader(http.StatusOK)
					case "/api/v4/projects/runatlantis%2Fatlantis/merge_requests/32/reset_approvals":
						http.Error(w, "No bot token", http.StatusUnauthorized)
					default:
						t.Errorf("got unexpected request at %q", r.RequestURI)
						http.Error(w, "not found", http.StatusNotFound)
					}
				}))
			internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
			Ok(t, err)
			client := &Client{
				Client:  internalClient,
				Version: nil,
			}

			repo := models.Repo{
				FullName: c.repoFullName,
			}

			pr := models.PullRequest{
				Num: c.pullReqeustId,
			}

			if err := client.DiscardReviews(logger, repo, pr); (err != nil) != c.wantErr {
				t.Errorf("DiscardReviews() error = %v", err)
			}
		})
	}
}

func TestClient_UpdateStatusTransitionAlreadyComplete(t *testing.T) {
	logger := logging.NewNoopLogger(t)

	testServer := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.RequestURI {
			case "/api/v4/projects/runatlantis%2Fatlantis/statuses/sha":
				w.WriteHeader(http.StatusBadRequest)
				_, err := w.Write([]byte(`{"message": {"state": ["Cannot transition status via :run from :running"]}}`))
				Ok(t, err)

			case "/api/v4/projects/runatlantis%2Fatlantis/repository/commits/sha":
				w.WriteHeader(http.StatusOK)

				getCommitResponse := GetCommitResponse{
					LastPipeline: &GetCommitResponseLastPipeline{
						ID:  gitlabPipelineSuccessMrID,
						SHA: "sha",
						Ref: updateStatusHeadBranch,
					},
				}
				getCommitJsonResponse, err := json.Marshal(getCommitResponse)
				Ok(t, err)

				_, err = w.Write(getCommitJsonResponse)
				Ok(t, err)

			case "/api/v4/":
				// Rate limiter requests.
				w.WriteHeader(http.StatusOK)

			default:
				t.Errorf("got unexpected request at %q", r.RequestURI)
				http.Error(w, "not found", http.StatusNotFound)
			}
		}))

	internalClient, err := gitlab.NewClient("token", gitlab.WithBaseURL(testServer.URL))
	Ok(t, err)
	client := &Client{
		Client:          internalClient,
		Version:         nil,
		PollingInterval: 10 * time.Millisecond,
	}

	repo := models.Repo{
		FullName: "runatlantis/atlantis",
		Owner:    "runatlantis",
		Name:     "atlantis",
	}
	err = client.UpdateStatus(
		logger,
		repo,
		models.PullRequest{
			Num:        1,
			BaseRepo:   repo,
			HeadCommit: "sha",
			HeadBranch: "test",
		},
		models.PendingCommitStatus,
		updateStatusSrc,
		updateStatusDescription,
		updateStatusTargetUrl,
	)

	Ok(t, err)
}
