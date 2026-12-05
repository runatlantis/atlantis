// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package terragrunt

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

func fakeTerragruntScript(versionOutput string) []byte {
	return []byte("#!/bin/sh\necho '" + versionOutput + "'\n")
}

type release struct {
	asset    []byte
	sums     string
	assetHit atomic.Int32
}

// newReleaseServer serves /v1.2.3/SHA256SUMS and /v1.2.3/terragrunt_linux_amd64.
func newReleaseServer(t *testing.T, rel *release) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.2.3/SHA256SUMS":
			fmt.Fprint(w, rel.sums)
		case "/v1.2.3/terragrunt_linux_amd64":
			rel.assetHit.Add(1)
			_, _ = w.Write(rel.asset)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sumLine(content []byte, name string) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]) + "  " + name + "\n"
}

func newTestBinary(t *testing.T, versionStr string, srvURL string, downloadAllowed bool) *Binary {
	t.Helper()
	b, err := NewBinary(versionStr, t.TempDir(), srvURL, downloadAllowed)
	Ok(t, err)
	b.goos, b.goarch = "linux", "amd64"
	b.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	return b
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake terragrunt binary")
	}
}

func TestBinary_PathFromPATHWhenNoVersion(t *testing.T) {
	b := newTestBinary(t, "", "", true)
	b.lookPath = func(name string) (string, error) {
		Equals(t, "terragrunt", name)
		return "/usr/local/bin/terragrunt", nil
	}
	path, err := b.Path(logging.NewNoopLogger(t))
	Ok(t, err)
	Equals(t, "/usr/local/bin/terragrunt", path)
}

func TestBinary_NotOnPATHWhenNoVersion(t *testing.T) {
	b := newTestBinary(t, "", "", true)
	_, err := b.Path(logging.NewNoopLogger(t))
	ErrContains(t, "terragrunt not found in $PATH", err)
}

func TestBinary_VersionedBinaryOnPATH(t *testing.T) {
	b := newTestBinary(t, "v1.2.3", "", false)
	b.lookPath = func(name string) (string, error) {
		if name == "terragrunt1.2.3" {
			return "/opt/terragrunt1.2.3", nil
		}
		return "", errors.New("not found")
	}
	path, err := b.Path(logging.NewNoopLogger(t))
	Ok(t, err)
	Equals(t, "/opt/terragrunt1.2.3", path)
}

func TestBinary_AlreadyDownloaded(t *testing.T) {
	b := newTestBinary(t, "1.2.3", "", false)
	existing := filepath.Join(b.binDir, "terragrunt1.2.3")
	Ok(t, os.WriteFile(existing, []byte("x"), 0o600))
	path, err := b.Path(logging.NewNoopLogger(t))
	Ok(t, err)
	Equals(t, existing, path)
}

func TestBinary_DownloadsAndVerifies(t *testing.T) {
	skipOnWindows(t)
	asset := fakeTerragruntScript("terragrunt version v1.2.3")
	rel := &release{asset: asset, sums: sumLine([]byte("other"), "terragrunt_darwin_arm64") + sumLine(asset, "terragrunt_linux_amd64")}
	srv := newReleaseServer(t, rel)
	b := newTestBinary(t, "1.2.3", srv.URL+"/", true)

	path, err := b.Path(logging.NewNoopLogger(t))
	Ok(t, err)
	Equals(t, filepath.Join(b.binDir, "terragrunt1.2.3"), path)
	info, err := os.Stat(path)
	Ok(t, err)
	Assert(t, info.Mode().Perm()&0o100 != 0, "downloaded binary should be executable, mode %v", info.Mode())

	// A second call reuses the binary without downloading again.
	_, err = b.Path(logging.NewNoopLogger(t))
	Ok(t, err)
	Equals(t, int32(1), rel.assetHit.Load())

	// No temporary files are left behind.
	entries, err := os.ReadDir(b.binDir)
	Ok(t, err)
	Equals(t, 1, len(entries))
}

func TestBinary_DownloadErrors(t *testing.T) {
	skipOnWindows(t)
	good := fakeTerragruntScript("terragrunt version v1.2.3")
	cases := []struct {
		name    string
		asset   []byte
		sums    string
		allowed bool
		wantErr string
	}{
		{name: "checksum mismatch", asset: good, sums: sumLine([]byte("tampered"), "terragrunt_linux_amd64"), allowed: true, wantErr: "checksum mismatch"},
		{name: "no checksum entry", asset: good, sums: sumLine(good, "terragrunt_linux_arm64"), allowed: true, wantErr: "SHA256SUMS has no entry for terragrunt_linux_amd64"},
		{name: "invalid checksum", asset: good, sums: "nothex  terragrunt_linux_amd64\n", allowed: true, wantErr: "invalid checksum"},
		{name: "wrong version", asset: fakeTerragruntScript("terragrunt version v9.9.9"), allowed: true, wantErr: "expected version 1.2.3"},
		{name: "downloads disabled", asset: good, sums: sumLine(good, "terragrunt_linux_amd64"), allowed: false, wantErr: "downloads are disabled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sums := c.sums
			if sums == "" {
				sums = sumLine(c.asset, "terragrunt_linux_amd64")
			}
			srv := newReleaseServer(t, &release{asset: c.asset, sums: sums})
			b := newTestBinary(t, "1.2.3", srv.URL, c.allowed)
			_, err := b.Path(logging.NewNoopLogger(t))
			ErrContains(t, c.wantErr, err)
			_, statErr := os.Stat(filepath.Join(b.binDir, "terragrunt1.2.3"))
			Assert(t, os.IsNotExist(statErr), "a rejected binary must not be installed")
		})
	}
}

func TestBinary_MissingRelease(t *testing.T) {
	srv := newReleaseServer(t, &release{})
	b := newTestBinary(t, "2.0.0", srv.URL, true)
	_, err := b.Path(logging.NewNoopLogger(t))
	ErrContains(t, "unexpected status 404", err)
}

func TestBinary_InvalidVersion(t *testing.T) {
	_, err := NewBinary("not-a-version", t.TempDir(), "", true)
	ErrContains(t, `parsing terragrunt version "not-a-version"`, err)
}

func TestFindChecksum(t *testing.T) {
	sum := strings.Repeat("a", 64)
	got, err := findChecksum([]byte("garbage line\n"+sum+" *terragrunt_linux_amd64\n"), "terragrunt_linux_amd64")
	Ok(t, err)
	Equals(t, sum, got)
}

func TestIsUnitDir(t *testing.T) {
	dir := t.TempDir()
	Assert(t, !IsUnitDir(dir), "empty dir is not a unit")
	Ok(t, os.WriteFile(filepath.Join(dir, ConfigFileName), nil, 0o600))
	Assert(t, IsUnitDir(dir), "dir with terragrunt.hcl is a unit")
}

// Mirror credentials reach the mirror, and never a host a redirect leads to.
func TestBinary_MirrorAuth(t *testing.T) {
	skipOnWindows(t)
	asset := fakeTerragruntScript("terragrunt version v1.2.3")
	sums := sumLine(asset, "terragrunt_linux_amd64")

	// The asset is served by another host, the way release downloads often redirect.
	var assetAuth atomic.Value
	assetHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assetAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write(asset)
	}))
	t.Cleanup(assetHost.Close)

	cases := []struct {
		name    string
		auth    terraform.APIAuth
		expAuth string
	}{
		{name: "bearer token", auth: terraform.APIAuth{BearerToken: "s3cr3t"}, expAuth: "Bearer s3cr3t"},
		{name: "basic auth", auth: terraform.APIAuth{Username: "user", Password: "pass"}, expAuth: "Basic dXNlcjpwYXNz"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assetAuth.Store("unset")
			mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != c.expAuth {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				switch r.URL.Path {
				case "/v1.2.3/SHA256SUMS":
					fmt.Fprint(w, sums)
				case "/v1.2.3/terragrunt_linux_amd64":
					http.Redirect(w, r, assetHost.URL+"/asset", http.StatusFound)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(mirror.Close)

			b := newTestBinary(t, "1.2.3", mirror.URL, true)
			b.UseMirrorAuth(c.auth)
			_, err := b.Path(logging.NewNoopLogger(t))
			Ok(t, err)
			Equals(t, "", assetAuth.Load())
		})
	}

	// Without credentials the mirror rejects the request.
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	t.Cleanup(mirror.Close)
	b := newTestBinary(t, "1.2.3", mirror.URL, true)
	b.UseMirrorAuth(terraform.APIAuth{})
	_, err := b.Path(logging.NewNoopLogger(t))
	ErrContains(t, "unexpected status 401", err)
}
