// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package terragrunt_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

type staticPath string

func (s staticPath) Path(logging.SimpleLogging) (string, error) { return string(s), nil }

// fakeTerragrunt writes a script that checks its arguments, prints stdout and
// stderr, and exits with code.
func fakeTerragrunt(t *testing.T, stdout string, stderr string, code int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake terragrunt binary")
	}
	dir := t.TempDir()
	Ok(t, os.WriteFile(filepath.Join(dir, "stdout"), []byte(stdout), 0o600))
	Ok(t, os.WriteFile(filepath.Join(dir, "stderr"), []byte(stderr), 0o600))
	script := filepath.Join(dir, "terragrunt")
	content := `#!/bin/sh
[ "$*" = "find --json --reading" ] || { echo "unexpected args: $*" >&2; exit 9; }
[ "$TG_LOG_FORMAT" = "json" ] || { echo "TG_LOG_FORMAT not json" >&2; exit 9; }
cat "` + filepath.Join(dir, "stdout") + `"
cat "` + filepath.Join(dir, "stderr") + `" >&2
exit ` + strconv.Itoa(code) + "\n"
	Ok(t, os.WriteFile(script, []byte(content), 0o700)) // #nosec G306 -- test script must be executable
	return script
}

func repoWithUnit(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	Ok(t, os.MkdirAll(filepath.Join(repo, "live", "app"), 0o700))
	Ok(t, os.WriteFile(filepath.Join(repo, "live", "app", "terragrunt.hcl"), nil, 0o600))
	return repo
}

const findOutput = `[
  {"type": "unit", "path": "live/app", "reading": ["root.hcl", "live/account.hcl", "modules/app/main.tf"]},
  {"type": "stack", "path": "live/stack"},
  {"type": "unit", "path": "../outside", "reading": ["root.hcl"]},
  {"type": "unit", "path": "live/db", "reading": ["./root.hcl", "../../etc/passwd", "/abs/file.hcl"]}
]`

func TestFinder_FindUnits(t *testing.T) {
	bin := fakeTerragrunt(t, findOutput, `{"time":"x", "level":"info", "msg":"some info"}`+"\n"+`{"level":"warn", "msg":"a deprecation"}`+"\n", 0)
	f := &terragrunt.Finder{Binary: staticPath(bin)}

	units, err := f.FindUnits(logging.NewNoopLogger(t), repoWithUnit(t))
	Ok(t, err)
	Equals(t, []terragrunt.Unit{
		{Type: "unit", Path: "live/app", Reading: []string{"root.hcl", "live/account.hcl", "modules/app/main.tf"}},
		{Type: "unit", Path: "live/db", Reading: []string{"root.hcl"}},
	}, units)
}

func TestFinder_NoUnitsSkipsTerragrunt(t *testing.T) {
	repo := t.TempDir()
	// A terragrunt.hcl inside these directories does not count.
	for _, dir := range []string{".git", ".terraform", filepath.Join("live", ".terragrunt-cache", "x")} {
		Ok(t, os.MkdirAll(filepath.Join(repo, dir), 0o700))
		Ok(t, os.WriteFile(filepath.Join(repo, dir, "terragrunt.hcl"), nil, 0o600))
	}
	f := &terragrunt.Finder{Binary: staticPath("/nonexistent/terragrunt")}
	units, err := f.FindUnits(logging.NewNoopLogger(t), repo)
	Ok(t, err)
	Equals(t, 0, len(units))
}

func TestFinder_FindUnitsErrors(t *testing.T) {
	cases := []struct {
		name    string
		stdout  string
		stderr  string
		code    int
		wantErr string
	}{
		{
			name:    "unparsable unit",
			stdout:  findOutput,
			stderr:  `{"time":"x", "level":"warn", "msg":"Failed to parse HCL in file /repo/root.hcl: Invalid block"}` + "\n",
			wantErr: "terragrunt could not read every unit",
		},
		{
			name:    "error log",
			stdout:  findOutput,
			stderr:  `{"level":"error", "msg":"boom"}` + "\n",
			wantErr: "boom",
		},
		{
			name:    "non-zero exit",
			stderr:  "something failed\n",
			code:    1,
			wantErr: "something failed",
		},
		{
			name:    "invalid json",
			stdout:  "not json",
			wantErr: "parsing terragrunt find output",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin := fakeTerragrunt(t, c.stdout, c.stderr, c.code)
			f := &terragrunt.Finder{Binary: staticPath(bin)}
			_, err := f.FindUnits(logging.NewNoopLogger(t), repoWithUnit(t))
			ErrContains(t, c.wantErr, err)
		})
	}
}

func TestFinder_Timeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake terragrunt binary")
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary")
	}
	script := filepath.Join(t.TempDir(), "terragrunt")
	Ok(t, os.WriteFile(script, []byte("#!/bin/sh\nexec "+sleep+" 10\n"), 0o700)) // #nosec G306 -- test script must be executable
	f := &terragrunt.Finder{Binary: staticPath(script), Timeout: 100 * time.Millisecond}
	start := time.Now()
	_, err = f.FindUnits(logging.NewNoopLogger(t), repoWithUnit(t))
	ErrContains(t, "timed out", err)
	Assert(t, time.Since(start) < 5*time.Second, "find should stop at the timeout")
}

// Runs the real terragrunt binary when it is on PATH.
func TestFinder_RealTerragrunt(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a real terragrunt binary")
	}
	bin, err := exec.LookPath("terragrunt")
	if err != nil {
		t.Skip("terragrunt not on PATH")
	}
	repo := t.TempDir()
	files := map[string]string{
		"root.hcl":                  `locals { account = read_terragrunt_config(find_in_parent_folders("account.hcl")).locals }`,
		"live/account.hcl":          `locals { name = "acme" }`,
		"common/app.hcl":            `terraform { source = "${get_repo_root()}/modules//app" }`,
		"modules/app/main.tf":       `resource "terraform_data" "x" {}`,
		"live/app/terragrunt.hcl":   "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\ninclude \"app\" {\n  path = \"${get_repo_root()}/common/app.hcl\"\n}\n",
		"live/plain/main.tf":        `resource "terraform_data" "y" {}`,
		"live/other/terragrunt.hcl": "include \"root\" {\n  path = find_in_parent_folders(\"root.hcl\")\n}\n",
	}
	for name, content := range files {
		p := filepath.Join(repo, filepath.FromSlash(name))
		Ok(t, os.MkdirAll(filepath.Dir(p), 0o700))
		Ok(t, os.WriteFile(p, []byte(content), 0o600))
	}
	out, err := exec.Command("git", "init", "-q", repo).CombinedOutput()
	Assert(t, err == nil, "git init: %s", out)

	f := &terragrunt.Finder{Binary: staticPath(bin)}
	units, err := f.FindUnits(logging.NewNoopLogger(t), repo)
	Ok(t, err)
	got := map[string]string{}
	for _, u := range units {
		got[u.Path] = strings.Join(u.Reading, ",")
	}
	Equals(t, map[string]string{
		"live/app":   "common/app.hcl,live/account.hcl,modules/app/main.tf,root.hcl",
		"live/other": "live/account.hcl,root.hcl",
	}, got)

	// A broken shared file is an error, not a shorter list.
	Ok(t, os.WriteFile(filepath.Join(repo, "root.hcl"), []byte("locals {"), 0o600))
	_, err = f.FindUnits(logging.NewNoopLogger(t), repo)
	ErrContains(t, "terragrunt could not read every unit", err)
}

// Repeated calls for the same clone and commit run terragrunt once.
func TestFinder_CachesPerCommit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake terragrunt binary")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "calls")
	script := filepath.Join(dir, "terragrunt")
	Ok(t, os.WriteFile(script, []byte("#!/bin/sh\necho x >> '"+counter+"'\necho '[{\"type\":\"unit\",\"path\":\"live/app\"}]'\n"), 0o700)) // #nosec G306 -- test script must be executable
	calls := func() int {
		b, err := os.ReadFile(counter)
		if os.IsNotExist(err) {
			return 0
		}
		Ok(t, err)
		return strings.Count(string(b), "x")
	}

	repo := repoWithUnit(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...) // #nosec G204 -- test helper, fixed arguments
		out, err := cmd.CombinedOutput()
		Assert(t, err == nil, "git %v: %s", args, out)
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "one")

	f := &terragrunt.Finder{Binary: staticPath(script)}
	log := logging.NewNoopLogger(t)
	for range 3 {
		units, err := f.FindUnits(log, repo)
		Ok(t, err)
		Equals(t, 1, len(units))
	}
	Equals(t, 1, calls())

	// A new commit is a new key.
	Ok(t, os.WriteFile(filepath.Join(repo, "root.hcl"), []byte("# changed"), 0o600))
	git("add", "-A")
	git("commit", "-q", "-m", "two")
	_, err := f.FindUnits(log, repo)
	Ok(t, err)
	Equals(t, 2, calls())
}
