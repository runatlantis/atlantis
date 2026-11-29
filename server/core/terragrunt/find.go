// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package terragrunt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/runatlantis/atlantis/server/logging"
)

// DefaultFindTimeout bounds one `terragrunt find` run over a repository.
const DefaultFindTimeout = 5 * time.Minute

// Unit is a Terragrunt unit and the files it reads, as reported by
// `terragrunt find --json --reading`. Paths are relative to the repository
// root and use forward slashes.
type Unit struct {
	Type string `json:"type"`
	Path string `json:"path"`
	// Reading lists the files the unit read while Terragrunt parsed it: included
	// files such as root.hcl, files read with read_terragrunt_config() and
	// similar functions, and the files of a local terraform.source module.
	Reading []string `json:"reading"`
}

// PathResolver resolves the terragrunt executable.
type PathResolver interface {
	Path(log logging.SimpleLogging) (string, error)
}

// Finder lists the Terragrunt units of a repository and the files each reads.
type Finder struct {
	Binary  PathResolver
	Timeout time.Duration

	// One command can ask several times for the same checkout, e.g. once per
	// project for the undiverged requirement. Results are reused per clone
	// directory and HEAD commit.
	mu    sync.Mutex
	cache map[string][]Unit
}

// maxCachedCheckouts bounds the cache; it is cleared when full.
const maxCachedCheckouts = 64

// FindUnits runs `terragrunt find --json --reading` in absRepoDir. It returns
// nil without running Terragrunt when the repository has no terragrunt.hcl.
//
// Terragrunt reports a unit it cannot parse with a warning and still lists it,
// possibly without all the files it reads. FindUnits returns an error in that
// case, so that a broken shared file never silently plans fewer units.
func (f *Finder) FindUnits(log logging.SimpleLogging, absRepoDir string) ([]Unit, error) {
	key := checkoutKey(absRepoDir)
	if key != "" {
		f.mu.Lock()
		units, ok := f.cache[key]
		f.mu.Unlock()
		if ok {
			return units, nil
		}
	}
	units, err := f.findUnits(log, absRepoDir)
	if err != nil || key == "" {
		return units, err
	}
	f.mu.Lock()
	if f.cache == nil || len(f.cache) >= maxCachedCheckouts {
		f.cache = make(map[string][]Unit)
	}
	f.cache[key] = units
	f.mu.Unlock()
	return units, nil
}

// checkoutKey identifies the files of a clone: its directory and HEAD commit.
// It is empty when HEAD cannot be read, which disables caching.
func checkoutKey(absRepoDir string) string {
	out, err := exec.Command("git", "-C", absRepoDir, "rev-parse", "HEAD").Output() // #nosec G204 -- fixed git arguments
	if err != nil {
		return ""
	}
	return absRepoDir + "@" + strings.TrimSpace(string(out))
}

func (f *Finder) findUnits(log logging.SimpleLogging, absRepoDir string) ([]Unit, error) {
	found, err := hasUnit(absRepoDir)
	if err != nil {
		return nil, fmt.Errorf("looking for %s files in %q: %w", ConfigFileName, absRepoDir, err)
	}
	if !found {
		return nil, nil
	}
	binPath, err := f.Binary.Path(log)
	if err != nil {
		return nil, err
	}

	timeout := f.Timeout
	if timeout == 0 {
		timeout = DefaultFindTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "find", "--json", "--reading") // #nosec G204 -- binPath is the resolved terragrunt binary
	cmd.Dir = absRepoDir
	// JSON logs on stderr let parse failures be told apart from other messages.
	cmd.Env = append(os.Environ(), "TG_NON_INTERACTIVE=true", "TG_LOG_FORMAT=json", "TG_NO_COLOR=true")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	runErr := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("terragrunt find in %q timed out after %s", absRepoDir, timeout)
	}
	if runErr != nil {
		return nil, fmt.Errorf("running terragrunt find in %q: %w: %s", absRepoDir, runErr, lastLines(stderr.String(), 20))
	}
	if problems := parseProblems(stderr.Bytes()); len(problems) > 0 {
		return nil, fmt.Errorf("terragrunt could not read every unit in %q, fix these first: %s", absRepoDir, strings.Join(problems, "; "))
	}

	var all []Unit
	if err := json.Unmarshal(stdout.Bytes(), &all); err != nil {
		return nil, fmt.Errorf("parsing terragrunt find output: %w", err)
	}
	units := make([]Unit, 0, len(all))
	for _, u := range all {
		if u.Type != "unit" {
			continue
		}
		unitPath, ok := repoRelPath(u.Path)
		if !ok {
			log.Debug("ignoring terragrunt unit %q outside the repository", u.Path)
			continue
		}
		reading := make([]string, 0, len(u.Reading))
		for _, r := range u.Reading {
			if p, ok := repoRelPath(r); ok {
				reading = append(reading, p)
			}
		}
		units = append(units, Unit{Type: u.Type, Path: unitPath, Reading: reading})
	}
	log.Debug("terragrunt find listed %d unit(s) in %s", len(units), time.Since(start))
	return units, nil
}

// hasUnit reports whether the repository has a terragrunt.hcl, skipping the
// directories Atlantis never treats as projects.
func hasUnit(absRepoDir string) (bool, error) {
	errFound := errors.New("found")
	err := filepath.WalkDir(absRepoDir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", ".terraform", ".terragrunt-cache":
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Name() == ConfigFileName {
			return errFound
		}
		return nil
	})
	if errors.Is(err, errFound) {
		return true, nil
	}
	return false, err
}

// repoRelPath cleans a path that terragrunt reported relative to the
// repository root, and rejects one that points outside it.
func repoRelPath(p string) (string, bool) {
	p = filepath.ToSlash(p)
	if p == "" || path.IsAbs(p) || filepath.IsAbs(p) {
		return "", false
	}
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

type logEntry struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// parseProblems returns the messages of JSON log lines that mean a unit was
// not fully read: errors, and warnings about configuration that failed to parse.
func parseProblems(stderr []byte) []string {
	var problems []string
	scanner := bufio.NewScanner(bytes.NewReader(stderr))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var entry logEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			continue
		}
		level := strings.ToLower(entry.Level)
		if level == "error" || level == "fatal" || (level == "warn" && strings.Contains(entry.Msg, "Failed to parse")) {
			problems = append(problems, entry.Msg)
		}
	}
	return problems
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
