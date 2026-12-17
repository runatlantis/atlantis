// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package terraform_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/opentofu/tofudl"
	"github.com/opentofu/tofudl/mockmirror"
	"github.com/runatlantis/atlantis/server/core/terraform"
	. "github.com/runatlantis/atlantis/testing"
)

func TestOpenTofuBinName(t *testing.T) {
	d := terraform.NewDistributionOpenTofu()
	Equals(t, d.BinName(), "tofu")
}

// mockTofuMirrorOptions serves a signed OpenTofu 1.0.0 release from a local
// server so tests don't depend on the network.
func mockTofuMirrorOptions(t *testing.T) []tofudl.ConfigOpt {
	m := mockmirror.New(t)
	return []tofudl.ConfigOpt{
		tofudl.ConfigGPGKey(m.GPGKey()),
		tofudl.ConfigAPIURL(m.APIURL()),
		tofudl.ConfigDownloadMirrorURLTemplate(m.DownloadMirrorURLTemplate()),
	}
}

func TestResolveOpenTofuVersions(t *testing.T) {
	d := terraform.NewDistributionOpenTofuWithOptions(mockTofuMirrorOptions(t)...)
	version, err := d.ResolveConstraint(context.Background(), "= 1.0.0")
	Ok(t, err)
	Equals(t, version.String(), "1.0.0")
}

func TestResolveOpenTofuVersions_NoMatch(t *testing.T) {
	d := terraform.NewDistributionOpenTofuWithOptions(mockTofuMirrorOptions(t)...)
	_, err := d.ResolveConstraint(context.Background(), "> 2.0.0")
	ErrContains(t, "no OpenTofu versions found", err)
}

func TestResolveOpenTofuVersions_InvalidConstraint(t *testing.T) {
	d := terraform.NewDistributionOpenTofuWithOptions(mockTofuMirrorOptions(t)...)
	_, err := d.ResolveConstraint(context.Background(), "not a constraint")
	ErrContains(t, "parsing constraint", err)
}

func TestTerraformBinName(t *testing.T) {
	d := terraform.NewDistributionTerraform()
	Equals(t, d.BinName(), "terraform")
}

func TestResolveTerraformVersions(t *testing.T) {
	d := terraform.NewDistributionTerraform()
	version, err := d.ResolveConstraint(context.Background(), "= 1.9.3")
	Ok(t, err)
	Equals(t, version.String(), "1.9.3")
}

const mirrorIndexBody = `{
  "name": "terraform",
  "versions": {
    "1.9.2": {"name":"terraform","version":"1.9.2","builds":[]},
    "1.9.3": {"name":"terraform","version":"1.9.3","builds":[]}
  }
}`

func TestResolveTerraformVersions_CustomDownloadBaseURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/terraform/index.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(mirrorIndexBody))
	}))
	t.Cleanup(srv.Close)

	d := terraform.NewDistribution("terraform", srv.URL, terraform.APIAuth{})
	version, err := d.ResolveConstraint(context.Background(), "= 1.9.3")
	Ok(t, err)
	Equals(t, version.String(), "1.9.3")
}

func TestResolveTerraformVersions_MirrorBearerAuth(t *testing.T) {
	const wantToken = "my-mirror-token"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+wantToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(mirrorIndexBody))
	}))
	t.Cleanup(srv.Close)

	d := terraform.NewDistribution("terraform", srv.URL, terraform.APIAuth{BearerToken: wantToken})
	version, err := d.ResolveConstraint(context.Background(), "= 1.9.3")
	Ok(t, err)
	Equals(t, version.String(), "1.9.3")
}

func TestResolveTerraformVersions_MirrorBasicAuth(t *testing.T) {
	const (
		wantUser = "user"
		wantPass = "pass"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != wantUser || p != wantPass {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(mirrorIndexBody))
	}))
	t.Cleanup(srv.Close)

	d := terraform.NewDistribution("terraform", srv.URL, terraform.APIAuth{Username: wantUser, Password: wantPass})
	version, err := d.ResolveConstraint(context.Background(), "= 1.9.3")
	Ok(t, err)
	Equals(t, version.String(), "1.9.3")
}

func TestResolveTerraformVersions_MirrorAuthNotForwardedOnRedirect(t *testing.T) {
	for _, auth := range []struct {
		name   string
		config terraform.APIAuth
		header string
	}{
		{"bearer", terraform.APIAuth{BearerToken: "mirror-token"}, "Bearer mirror-token"},
		{"basic", terraform.APIAuth{Username: "user", Password: "pass"}, "Basic dXNlcjpwYXNz"},
	} {
		for _, changeHost := range []bool{false, true} {
			name := "port"
			if changeHost {
				name = "hostname"
			}
			t.Run(auth.name+"/"+name, func(t *testing.T) {
				received := make(chan string, 1)
				storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					received <- r.Header.Get("Authorization")
					w.Header().Set("content-type", "application/json")
					_, _ = w.Write([]byte(mirrorIndexBody))
				}))
				t.Cleanup(storage.Close)
				storageURL := storage.URL
				if changeHost {
					storageURL = strings.Replace(storageURL, "127.0.0.1", "localhost", 1)
				}
				mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != auth.header {
						http.Error(w, "unauthorized", http.StatusUnauthorized)
						return
					}
					http.Redirect(w, r, storageURL+"/terraform/index.json", http.StatusFound)
				}))
				t.Cleanup(mirror.Close)
				d := terraform.NewDistribution("terraform", mirror.URL, auth.config)
				version, err := d.ResolveConstraint(context.Background(), "= 1.9.3")
				Ok(t, err)
				Equals(t, "1.9.3", version.String())
				Equals(t, "", <-received)
			})
		}
	}
}
