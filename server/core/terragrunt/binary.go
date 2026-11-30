// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

// Package terragrunt supports running Terragrunt units natively: it resolves
// the terragrunt binary and asks it which files each unit reads.
package terragrunt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/hashicorp/go-version"
	"github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/logging"
)

const (
	// BinName is the name of the Terragrunt executable.
	BinName = "terragrunt"
	// ConfigFileName marks a directory as a Terragrunt unit.
	ConfigFileName = "terragrunt.hcl"
	// DefaultDownloadURL is where Terragrunt publishes its release binaries.
	DefaultDownloadURL = "https://github.com/gruntwork-io/terragrunt/releases/download"

	checksumsFileName = "SHA256SUMS"
	// maxChecksumsSize bounds the SHA256SUMS download; the real file is ~2 KB.
	maxChecksumsSize = 1 << 20
	downloadTimeout  = 10 * time.Minute
	versionTimeout   = 30 * time.Second
)

// IsUnitDir reports whether dir holds a Terragrunt unit configuration.
func IsUnitDir(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ConfigFileName))
	return err == nil && !info.IsDir()
}

// Binary resolves the terragrunt executable that Atlantis runs. With a pinned
// version it uses terragrunt<version> from PATH or the bin dir, downloading and
// checksum-verifying it when missing. Without one it uses terragrunt from PATH.
type Binary struct {
	version         *version.Version
	binDir          string
	downloadURL     string
	downloadAllowed bool

	// Overridable in tests.
	httpClient *http.Client
	goos       string
	goarch     string
	lookPath   func(string) (string, error)

	mu   sync.Mutex
	path string
}

// NewBinary returns a Binary. versionStr may be empty to use terragrunt from
// PATH. downloadURL defaults to DefaultDownloadURL when empty.
func NewBinary(versionStr string, binDir string, downloadURL string, downloadAllowed bool) (*Binary, error) {
	b := &Binary{
		binDir:          binDir,
		downloadURL:     strings.TrimSuffix(downloadURL, "/"),
		downloadAllowed: downloadAllowed,
		httpClient:      newHTTPClient(),
		goos:            runtime.GOOS,
		goarch:          runtime.GOARCH,
		lookPath:        exec.LookPath,
	}
	if b.downloadURL == "" {
		b.downloadURL = DefaultDownloadURL
	}
	if versionStr != "" {
		v, err := version.NewVersion(versionStr)
		if err != nil {
			return nil, fmt.Errorf("parsing terragrunt version %q: %w", versionStr, err)
		}
		b.version = v
	}
	return b, nil
}

// UseMirrorAuth sends auth with every request to the download URL's origin,
// and never to another host a redirect leads to. Empty auth changes nothing.
func (b *Binary) UseMirrorAuth(auth terraform.APIAuth) {
	if client := terraform.NewMirrorHTTPClient(b.downloadURL, auth); client != nil {
		client.Timeout = downloadTimeout
		b.httpClient = client
	}
}

func newHTTPClient() *http.Client {
	client := retryablehttp.NewClient()
	client.Logger = nil
	client.RetryMax = 3
	client.HTTPClient.Timeout = downloadTimeout
	return client.StandardClient()
}

// Path returns the terragrunt executable, downloading it on first use when a
// version is pinned. A failed lookup is retried on the next call.
func (b *Binary) Path(log logging.SimpleLogging) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.path != "" {
		return b.path, nil
	}
	path, err := b.resolve(log)
	if err != nil {
		return "", err
	}
	b.path = path
	return path, nil
}

func (b *Binary) resolve(log logging.SimpleLogging) (string, error) {
	if b.version == nil {
		path, err := b.lookPath(BinName)
		if err != nil {
			return "", fmt.Errorf("%s not found in $PATH: install it or set --terragrunt-version so Atlantis downloads it: %w", BinName, err)
		}
		return path, nil
	}

	// Like terraform<version>, an operator may ship terragrunt<version> on PATH.
	binFile := BinName + b.version.String()
	if path, err := b.lookPath(binFile); err == nil {
		return path, nil
	}
	dest := filepath.Join(b.binDir, binFile)
	if info, err := os.Stat(dest); err == nil && info.Mode().IsRegular() {
		return dest, nil
	}
	if !b.downloadAllowed {
		return "", fmt.Errorf("could not find %s version %s in PATH or %s, and downloads are disabled", BinName, b.version.String(), b.binDir)
	}
	log.Info("downloading %s version %s from %q", BinName, b.version.String(), b.downloadURL)
	if err := b.download(dest); err != nil {
		return "", fmt.Errorf("downloading %s version %s: %w", BinName, b.version.String(), err)
	}
	log.Info("downloaded %s %s to %q", BinName, b.version.String(), dest)
	return dest, nil
}

// download fetches the release binary for this platform, verifies it against
// the release's SHA256SUMS and installs it at dest atomically.
func (b *Binary) download(dest string) error {
	releaseURL := fmt.Sprintf("%s/v%s", b.downloadURL, b.version.String())
	asset := fmt.Sprintf("%s_%s_%s", BinName, b.goos, b.goarch)

	sums, err := b.get(releaseURL+"/"+checksumsFileName, maxChecksumsSize)
	if err != nil {
		return err
	}
	want, err := findChecksum(sums, asset)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(b.binDir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", b.binDir, err)
	}
	tmp, err := os.CreateTemp(b.binDir, "."+BinName+"-download-*")
	if err != nil {
		return fmt.Errorf("creating temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // #nosec G104 -- best-effort cleanup; a renamed file is no longer there

	hash := sha256.New()
	if err := b.copyTo(io.MultiWriter(tmp, hash), releaseURL+"/"+asset); err != nil {
		tmp.Close() // #nosec G104 -- the copy error is the one to report
		return err
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", tmpPath, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch for %s: %s says %s, downloaded file is %s", asset, checksumsFileName, want, got)
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil { // #nosec G302 -- the binary must be executable
		return fmt.Errorf("making %s executable: %w", tmpPath, err)
	}
	if err := checkVersion(tmpPath, b.version); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("installing %s: %w", dest, err)
	}
	return nil
}

func (b *Binary) get(url string, limit int64) ([]byte, error) {
	var buf bytes.Buffer
	// Read one byte past the limit so that an oversized file is detected.
	if err := b.copyTo(&limitedWriter{w: &buf, remaining: limit + 1}, url); err != nil {
		return nil, err
	}
	if int64(buf.Len()) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return buf.Bytes(), nil
}

func (b *Binary) copyTo(w io.Writer, url string) error {
	resp, err := b.httpClient.Get(url) // #nosec G107 -- the URL is built from operator configuration
	if err != nil {
		return fmt.Errorf("fetching %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetching %s: unexpected status %s", url, resp.Status)
	}
	if _, err := io.Copy(w, resp.Body); err != nil && !errors.Is(err, errLimitReached) {
		return fmt.Errorf("reading %s: %w", url, err)
	}
	return nil
}

var errLimitReached = errors.New("size limit reached")

// limitedWriter stops a copy once remaining bytes have been written.
type limitedWriter struct {
	w         io.Writer
	remaining int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.remaining <= 0 {
		return 0, errLimitReached
	}
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.w.Write(p)
	l.remaining -= int64(n)
	if err == nil && l.remaining <= 0 {
		err = errLimitReached
	}
	return n, err
}

// findChecksum returns the hex SHA-256 of asset in a SHA256SUMS file
// ("<hex>  <name>" per line, with an optional "*" binary-mode marker).
func findChecksum(sums []byte, asset string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(sums))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == asset {
			sum := strings.ToLower(fields[0])
			if _, err := hex.DecodeString(sum); err != nil || len(sum) != sha256.Size*2 {
				return "", fmt.Errorf("invalid checksum %q for %s in %s", fields[0], asset, checksumsFileName)
			}
			return sum, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("reading %s: %w", checksumsFileName, err)
	}
	return "", fmt.Errorf("%s has no entry for %s", checksumsFileName, asset)
}

// checkVersion runs the binary once, which also catches a binary built for
// another platform, and checks that it reports the expected version.
func checkVersion(path string, want *version.Version) error {
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput() // #nosec G204 -- path is the binary Atlantis just verified
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("running %s --version timed out after %s", path, versionTimeout)
	}
	if err != nil {
		return fmt.Errorf("running %s --version: %s: %w", path, strings.TrimSpace(string(out)), err)
	}
	if !strings.Contains(string(out), want.String()) {
		return fmt.Errorf("%s --version reported %q, expected version %s", path, strings.TrimSpace(string(out)), want.String())
	}
	return nil
}
