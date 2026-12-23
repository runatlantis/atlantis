// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package bitbucketcloud_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs/bitbucketcloud"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

const diffstatURL = "/2.0/repositories/owner/repo/pullrequests/1/diffstat"

// Should follow pagination properly.
func TestClient_GetModifiedFilesPagination(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	respTemplate := `
{
    "pagelen": 1,
    "values": [
        {
            "type": "diffstat",
            "status": "modified",
            "lines_removed": 1,
            "lines_added": 2,
            "old": {
                "path": "%s",
                "type": "commit_file",
                "links": {
                    "self": {
                        "href": "https://api.bitbucket.org/2.0/repositories/bitbucket/geordi/src/e1749643d655d7c7014001a6c0f58abaf42ad850/setup.py"
                    }
                }
            },
            "new": {
                "path": "%s",
                "type": "commit_file",
                "links": {
                    "self": {
                        "href": "https://api.bitbucket.org/2.0/repositories/bitbucket/geordi/src/d222fa235229c55dad20b190b0b571adf737d5a6/setup.py"
                    }
                }
            }
        }
    ],
    "page": 1,
    "size": 1
`
	firstResp := fmt.Sprintf(respTemplate, "file1.txt", "file2.txt")
	secondResp := fmt.Sprintf(respTemplate, "file2.txt", "file3.txt")
	var serverURL string

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		// The first request should hit this URL.
		case diffstatURL:
			resp := firstResp + fmt.Sprintf(`,"next": "%s%s?page=2"}`, serverURL, diffstatURL)
			w.Write([]byte(resp)) // nolint: errcheck
			return
			// The second should hit this URL.
		case fmt.Sprintf("%s?page=2", diffstatURL):
			w.Write([]byte(secondResp + "}")) // nolint: errcheck
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	serverURL = testServer.URL
	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL

	files, err := client.GetModifiedFiles(
		logger,
		models.Repo{
			FullName:          "owner/repo",
			Owner:             "owner",
			Name:              "repo",
			CloneURL:          "",
			SanitizedCloneURL: "",
			VCSHost: models.VCSHost{
				Type:     models.BitbucketCloud,
				Hostname: "bitbucket.org",
			},
		}, models.PullRequest{
			Num: 1,
		})
	Ok(t, err)
	Equals(t, []string{"file1.txt", "file2.txt", "file3.txt"}, files)
}

const commentsURL = "/2.0/repositories/owner/repo/pullrequests/1/comments"

// Should follow pagination and return comments from every page, so that
// HidePrevCommandComments can see Atlantis comments past the first page.
func TestClient_GetPullRequestCommentsPagination(t *testing.T) {
	firstResp := `{
    "pagelen": 1,
    "values": [
        {
            "id": 1,
            "content": {"raw": "reviewer comment"},
            "user": {
                "type": "user",
                "nickname": "reviewer",
                "display_name": "Reviewer",
                "uuid": "{00000000-0000-0000-0000-000000000001}"
            }
        }
    ],
    "page": 1,
    "size": 1
`
	secondResp := `{
    "pagelen": 1,
    "values": [
        {
            "id": 2,
            "content": {"raw": "atlantis plan"},
            "user": {
                "type": "user",
                "nickname": "atlantis",
                "display_name": "Atlantis",
                "uuid": "{00000000-0000-0000-0000-000000000001}"
            }
        }
    ],
    "page": 2,
    "size": 1
}`
	var serverURL string

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		// The first request should hit this URL.
		case commentsURL + "?pagelen=100":
			resp := firstResp + fmt.Sprintf(`,"next": "%s%s?page=2"}`, serverURL, commentsURL)
			w.Write([]byte(resp)) // nolint: errcheck
			return
			// The second should hit this URL.
		case fmt.Sprintf("%s?page=2", commentsURL):
			w.Write([]byte(secondResp)) // nolint: errcheck
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	serverURL = testServer.URL
	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL

	comments, err := client.GetPullRequestComments(
		models.Repo{
			FullName:          "owner/repo",
			Owner:             "owner",
			Name:              "repo",
			CloneURL:          "",
			SanitizedCloneURL: "",
			VCSHost: models.VCSHost{
				Type:     models.BitbucketCloud,
				Hostname: "bitbucket.org",
			},
		}, 1)
	Ok(t, err)
	Equals(t, 2, len(comments))
	Equals(t, "reviewer comment", comments[0].Content.Raw)
	Equals(t, "atlantis plan", comments[1].Content.Raw)
}

// If the "old" key in the list of files is nil we shouldn't error.
func TestClient_GetModifiedFilesOldNil(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	resp := `
{
  "pagelen": 500,
  "values": [
    {
      "status": "added",
      "old": null,
      "lines_removed": 0,
      "lines_added": 2,
      "new": {
        "path": "parent/child/file1.txt",
        "type": "commit_file",
        "links": {
          "self": {
            "href": "https://api.bitbucket.org/2.0/repositories/lkysow/atlantis-example/src/1ed8205eec00dab4f1c0a8c486a4492c98c51f8e/main.tf"
          }
        }
      },
      "type": "diffstat"
    }
  ],
  "page": 1,
  "size": 1
}`

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		// The first request should hit this URL.
		case diffstatURL:
			w.Write([]byte(resp)) // nolint: errcheck
			return
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL

	files, err := client.GetModifiedFiles(
		logger,
		models.Repo{
			FullName:          "owner/repo",
			Owner:             "owner",
			Name:              "repo",
			CloneURL:          "",
			SanitizedCloneURL: "",
			VCSHost: models.VCSHost{
				Type:     models.BitbucketCloud,
				Hostname: "bitbucket.org",
			},
		}, models.PullRequest{
			Num: 1,
		})
	Ok(t, err)
	Equals(t, []string{"parent/child/file1.txt"}, files)
}

func TestClient_PullIsApproved(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	cases := []struct {
		description string
		testdata    string
		exp         bool
	}{
		{
			"no approvers",
			"pull-unapproved.json",
			false,
		},
		{
			"approver is the author",
			"pull-approved-by-author.json",
			false,
		},
		{
			"single approver",
			"pull-approved.json",
			true,
		},
		{
			"two approvers one author",
			"pull-approved-multiple.json",
			true,
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			json, err := os.ReadFile(filepath.Join("testdata", c.testdata))
			Ok(t, err)
			testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.RequestURI {
				// The first request should hit this URL.
				case "/2.0/repositories/owner/repo/pullrequests/1":
					w.Write(json) // nolint: errcheck
					return
				default:
					t.Errorf("got unexpected request at %q", r.RequestURI)
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
			}))
			defer testServer.Close()

			client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
			client.BaseURL = testServer.URL

			repo, err := models.NewRepo(models.BitbucketServer, "owner/repo", "https://bitbucket.org/owner/repo.git", "user", "token", "")
			Ok(t, err)
			approvalStatus, err := client.PullIsApproved(
				logger,
				repo, models.PullRequest{
					Num:        1,
					HeadBranch: "branch",
					Author:     "author",
					BaseRepo:   repo,
				})
			Ok(t, err)
			Equals(t, c.exp, approvalStatus.IsApproved)
		})
	}
}

func TestBitbucketCloud_GetPullRequestIdentityMapsDestinationBranch(t *testing.T) {
	assertBitbucketCloudPullRequestIdentityIncludesBaseBranch(t)
}

func TestLivePullIdentityFetcher_BitbucketCloudIncludesBaseBranch(t *testing.T) {
	assertBitbucketCloudPullRequestIdentityIncludesBaseBranch(t)
}

func assertBitbucketCloudPullRequestIdentityIncludesBaseBranch(t *testing.T) {
	t.Helper()
	logger := logging.NewNoopLogger(t)
	pullRequest, err := os.ReadFile(filepath.Join("testdata", "pull-approved.json"))
	Ok(t, err)
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/owner/repo/pullrequests/1":
			w.Write(pullRequest) // nolint: errcheck
			return
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL
	repo := models.Repo{
		FullName: "owner/repo",
		Owner:    "owner",
		Name:     "repo",
		VCSHost: models.VCSHost{
			Type:     models.BitbucketCloud,
			Hostname: "bitbucket.org",
		},
	}
	pull := models.PullRequest{Num: 1, BaseRepo: repo}

	identity, err := client.GetPullRequestIdentity(logger, repo, pull)

	Ok(t, err)
	Equals(t, "75d1e7c57cd9", identity.HeadCommit)
	Equals(t, "main", identity.BaseBranch)
}

func TestClient_PullIsMergeable(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	cases := map[string]struct {
		DiffStat     string
		ExpMergeable models.MergeableStatus
	}{
		"mergeable": {
			DiffStat: `{
				"pagelen": 500,
				"values": [
				{
					"status": "added",
					"old": null,
					"lines_removed": 0,
					"lines_added": 2,
					"new": {
						"path": "parent/child/file1.txt",
						"type": "commit_file",
						"links": {
							"self": {
								"href": "https://api.bitbucket.org/2.0/repositories/lkysow/atlantis-example/src/1ed8205eec00dab4f1c0a8c486a4492c98c51f8e/main.tf"
							}
						}
					},
					"type": "diffstat"
				}
			],
				"page": 1,
				"size": 1
			}`,
			ExpMergeable: models.MergeableStatus{
				IsMergeable: true,
			},
		},
		"merge conflict": {
			DiffStat: `{
			  "pagelen": 500,
			  "values": [
				{
				  "status": "merge conflict",
				  "old": {
					"path": "main.tf",
					"type": "commit_file",
					"links": {
					  "self": {
						"href": "https://api.bitbucket.org/2.0/repositories/lkysow/atlantis-example/src/6d6a8026a788621b37a9ac422a7d0ebb1500e85f/main.tf"
					  }
					}
				  },
				  "lines_removed": 1,
				  "lines_added": 0,
				  "new": {
					"path": "main.tf",
					"type": "commit_file",
					"links": {
					  "self": {
						"href": "https://api.bitbucket.org/2.0/repositories/lkysow/atlantis-example/src/742e76108714365788f5681e99e4a64f45dce147/main.tf"
					  }
					}
				  },
				  "type": "diffstat"
				}
			  ],
			  "page": 1,
			  "size": 1
			}`,
			ExpMergeable: models.MergeableStatus{
				IsMergeable: false,
			},
		},
		"merge conflict due to file deleted": {
			DiffStat: `{
			  "pagelen": 500,
			  "values": [
				{
				  "status": "local deleted",
				  "old": null,
				  "lines_removed": 0,
				  "lines_added": 3,
				  "new": {
					"path": "main.tf",
					"type": "commit_file",
					"links": {
					  "self": {
						"href": "https://api.bitbucket.org/2.0/repositories/lkysow/atlantis-example/src/3539b9f51c9f91e8f6280e89c62e2673ddc51144/main.tf"
					  }
					}
				  },
				  "type": "diffstat"
				}
			  ],
			  "page": 1,
			  "size": 1
			}`,
			ExpMergeable: models.MergeableStatus{
				IsMergeable: false,
			},
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.RequestURI {
				case diffstatURL:
					w.Write([]byte(c.DiffStat)) // nolint: errcheck
					return
				default:
					t.Errorf("got unexpected request at %q", r.RequestURI)
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
			}))
			defer testServer.Close()

			client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
			client.BaseURL = testServer.URL

			actMergeable, err := client.PullIsMergeable(
				logger,
				models.Repo{
					FullName:          "owner/repo",
					Owner:             "owner",
					Name:              "repo",
					CloneURL:          "",
					SanitizedCloneURL: "",
					VCSHost: models.VCSHost{
						Type:     models.BitbucketCloud,
						Hostname: "bitbucket.org",
					},
				}, models.PullRequest{
					Num: 1,
				}, "atlantis-test", []string{})
			Ok(t, err)
			Equals(t, c.ExpMergeable, actMergeable)
		})
	}

}

// TestClient_GetModifiedFiles_SSRFPrevented verifies that a malicious "next"
// pagination URL pointing to a different origin is rejected to prevent SSRF.
func TestClient_GetModifiedFiles_SSRFPrevented(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	resp := `{
		"pagelen": 1,
		"values": [
			{
				"status": "modified",
				"old": {"path": "file1.txt"},
				"new": {"path": "file1.txt"}
			}
		],
		"next": "http://internal.evil.host/steal-secrets"
	}`

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case diffstatURL:
			w.Write([]byte(resp)) // nolint: errcheck
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL

	_, err := client.GetModifiedFiles(logger, models.Repo{
		FullName: "owner/repo",
		VCSHost:  models.VCSHost{Type: models.BitbucketCloud, Hostname: "bitbucket.org"},
	}, models.PullRequest{Num: 1})
	Assert(t, err != nil, "expected error for malicious next page URL")
	Assert(t, strings.Contains(err.Error(), "does not match base URL origin"), "error should mention origin mismatch, got: %s", err.Error())
}

// TestClient_PullIsMergeable_SSRFPrevented verifies that a malicious "next"
// pagination URL pointing to a different origin is rejected to prevent SSRF.
func TestClient_PullIsMergeable_SSRFPrevented(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	resp := `{
		"pagelen": 1,
		"values": [
			{
				"status": "modified",
				"old": {"path": "main.tf"},
				"new": {"path": "main.tf"}
			}
		],
		"next": "http://internal.evil.host/steal-secrets"
	}`

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case diffstatURL:
			w.Write([]byte(resp)) // nolint: errcheck
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL

	_, err := client.PullIsMergeable(logger, models.Repo{
		FullName: "owner/repo",
		VCSHost:  models.VCSHost{Type: models.BitbucketCloud, Hostname: "bitbucket.org"},
	}, models.PullRequest{Num: 1}, "", []string{})
	Assert(t, err != nil, "expected error for malicious next page URL")
	Assert(t, strings.Contains(err.Error(), "does not match base URL origin"), "error should mention origin mismatch, got: %s", err.Error())
}

func TestClient_MarkdownPullLink(t *testing.T) {
	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	pull := models.PullRequest{Num: 1}
	s, _ := client.MarkdownPullLink(pull)
	exp := "#1"
	Equals(t, exp, s)
}

func TestClient_GetMyUUID(t *testing.T) {
	json, err := os.ReadFile(filepath.Join("testdata", "user.json"))
	Ok(t, err)

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/user":
			w.Write(json) // nolint: errcheck
			return
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL
	v, _ := client.GetMyUUID()
	Equals(t, v, "{00000000-0000-0000-0000-000000000001}")
}

func TestClient_HidePRCommentsRequiresUserRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Equals(t, "/2.0/user", r.URL.Path)
		http.Error(w, "missing account scope", http.StatusForbidden)
	}))
	defer server.Close()
	client := bitbucketcloud.New(server.Client(), "user", "pass", "", "")
	client.BaseURL = server.URL
	err := client.HidePrevCommandComments(logging.NewNoopLogger(t), models.Repo{}, 1, "plan", "")
	Assert(t, err != nil, "comment hiding must still require user-read permission")
	Assert(t, strings.Contains(err.Error(), "check required scope"), "expected scope error, got %v", err)
}

func TestClient_GetComment(t *testing.T) {
	json, err := os.ReadFile(filepath.Join("testdata", "comments.json"))
	Ok(t, err)

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/myorg/myrepo/pullrequests/5/comments?pagelen=100":
			w.Write(json) // nolint: errcheck
			return
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL
	v, _ := client.GetPullRequestComments(
		models.Repo{
			FullName:          "myorg/myrepo",
			Owner:             "owner",
			Name:              "myrepo",
			CloneURL:          "",
			SanitizedCloneURL: "",
			VCSHost: models.VCSHost{
				Type:     models.BitbucketCloud,
				Hostname: "bitbucket.org",
			},
		}, 5)

	Equals(t, len(v), 5)
	exp := "Plan"
	Assert(t, strings.Contains(v[1].Content.Raw, exp), "Comment should contain word \"%s\", has \"%s\"", exp, v[1].Content.Raw)
}

func TestClient_DeleteComment(t *testing.T) {
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		case "/2.0/repositories/myorg/myrepo/pullrequests/5/comments/1":
			if r.Method == "DELETE" {
				w.WriteHeader(http.StatusNoContent)
			}
			return
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL
	err := client.DeletePullRequestComment(
		models.Repo{
			FullName:          "myorg/myrepo",
			Owner:             "owner",
			Name:              "myrepo",
			CloneURL:          "",
			SanitizedCloneURL: "",
			VCSHost: models.VCSHost{
				Type:     models.BitbucketCloud,
				Hostname: "bitbucket.org",
			},
		}, 5, 1)
	Ok(t, err)
}

func TestClient_HidePRComments(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	comments, err := os.ReadFile(filepath.Join("testdata", "comments.json"))
	Ok(t, err)
	json, err := os.ReadFile(filepath.Join("testdata", "user.json"))
	Ok(t, err)

	called := 0

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.RequestURI {
		// we have two comments in the test file
		// The code is going to delete them all and then create a new one
		case "/2.0/repositories/myorg/myrepo/pullrequests/5/comments/498931882":
			if r.Method == "DELETE" {
				w.WriteHeader(http.StatusNoContent)
			}
			w.Write([]byte("")) // nolint: errcheck
			called += 1
			return
			// This is the second one
		case "/2.0/repositories/myorg/myrepo/pullrequests/5/comments/498931784":
			if r.Method == "DELETE" {
				http.Error(w, "", http.StatusNoContent)
			}
			w.Write([]byte("")) // nolint: errcheck
			called += 1
			return
		case "/2.0/repositories/myorg/myrepo/pullrequests/5/comments/49893111":
			Assert(t, r.Method != "DELETE", "Shouldn't delete this one")
			return
		case "/2.0/repositories/myorg/myrepo/pullrequests/5/comments?pagelen=100":
			w.Write(comments) // nolint: errcheck
			return
		case "/2.0/user":
			w.Write(json) // nolint: errcheck
			return
		default:
			t.Errorf("got unexpected request at %q", r.RequestURI)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}))
	defer testServer.Close()

	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL
	err = client.HidePrevCommandComments(logger,
		models.Repo{
			FullName:          "myorg/myrepo",
			Owner:             "owner",
			Name:              "myrepo",
			CloneURL:          "",
			SanitizedCloneURL: "",
			VCSHost: models.VCSHost{
				Type:     models.BitbucketCloud,
				Hostname: "bitbucket.org",
			},
		}, 5, "plan", "")
	Ok(t, err)
	Equals(t, 2, called)
}

// Legacy callers read only the head and base, so an unrecognized state must
// not turn the identity lookup into an error. Durable storage treats it as closed.
func TestBitbucketCloud_GetPullRequestIdentityToleratesUnknownState(t *testing.T) {
	logger := logging.NewNoopLogger(t)
	pullRequest, err := os.ReadFile(filepath.Join("testdata", "pull-approved.json"))
	Ok(t, err)
	pullRequest = []byte(strings.Replace(string(pullRequest), `"state": "OPEN"`, `"state": "QUEUED"`, 1))
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(pullRequest) // nolint: errcheck
	}))
	defer testServer.Close()
	client := bitbucketcloud.New(http.DefaultClient, "user", "pass", "", "runatlantis.io")
	client.BaseURL = testServer.URL
	repo := models.Repo{FullName: "owner/repo", Owner: "owner", Name: "repo", VCSHost: models.VCSHost{Type: models.BitbucketCloud, Hostname: "bitbucket.org"}}

	identity, err := client.GetPullRequestIdentity(logger, repo, models.PullRequest{Num: 1, BaseRepo: repo})

	Ok(t, err)
	Equals(t, "75d1e7c57cd9", identity.HeadCommit)
	Equals(t, "main", identity.BaseBranch)
	Equals(t, models.ClosedPullState, identity.State)
}
