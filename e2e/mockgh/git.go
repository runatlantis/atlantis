// SPDX-License-Identifier: Apache-2.0

package mockgh

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// DefaultBranch is the branch pull requests target.
const DefaultBranch = "main"

func (s *Server) git(dir string, args ...string) (string, error) {
	out, err := s.gitRaw(dir, args...)
	return strings.TrimSpace(string(out)), err
}

func (s *Server) gitRaw(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command(s.gitPath, args...) // #nosec G204 -- fixed git binary, arguments built by this package
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=mock github", "GIT_AUTHOR_EMAIL=mock@example.com",
		"GIT_COMMITTER_NAME=mock github", "GIT_COMMITTER_EMAIL=mock@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return out, nil
}

// bare runs git against the bare repository. The git directory is explicit
// because safe.bareRepository=explicit, which some environments set, makes git
// refuse to discover a bare repository from the working directory.
func (s *Server) bare(args ...string) (string, error) {
	return s.git("", append([]string{"--git-dir=" + s.repoDir}, args...)...)
}

// initRepo creates the bare repository and commits seed to the default branch.
func (s *Server) initRepo(seed map[string][]byte) error {
	if err := os.MkdirAll(s.repoDir, 0o700); err != nil {
		return fmt.Errorf("creating repo dir: %w", err)
	}
	if _, err := s.git(s.dir, "init", "--bare", "--initial-branch="+DefaultBranch, s.repoDir); err != nil {
		return err
	}
	// git http-backend refuses pushes unless receive-pack is enabled.
	if _, err := s.bare("config", "http.receivepack", "true"); err != nil {
		return err
	}

	work := filepath.Join(s.dir, "seed-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return fmt.Errorf("creating seed dir: %w", err)
	}
	if _, err := s.git(work, "init", "--initial-branch="+DefaultBranch); err != nil {
		return err
	}
	for name, content := range seed {
		path := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("creating dir for %q: %w", name, err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			return fmt.Errorf("writing %q: %w", name, err)
		}
	}
	if _, err := s.git(work, "add", "-A"); err != nil {
		return err
	}
	if _, err := s.git(work, "-c", "commit.gpgsign=false", "commit", "-m", "seed"); err != nil {
		return err
	}
	_, err := s.git(work, "push", s.repoDir, DefaultBranch)
	return err
}

// resolveRef returns the commit SHA for a branch name or SHA.
func (s *Server) resolveRef(ref string) (string, error) {
	for _, candidate := range []string{"refs/heads/" + ref, ref} {
		sha, err := s.bare("rev-parse", "--verify", "--quiet", candidate+"^{commit}")
		if err == nil && sha != "" {
			return sha, nil
		}
	}
	return "", fmt.Errorf("unknown ref %q", ref)
}

type changedFile struct {
	Filename string `json:"filename"`
	Status   string `json:"status"`
}

// changedFiles lists files changed on head relative to its merge base with base.
func (s *Server) changedFiles(base, head string) ([]changedFile, error) {
	out, err := s.bare("diff", "--name-status", "--no-renames", base+"..."+head)
	if err != nil {
		return nil, err
	}
	var files []changedFile
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.SplitN(line, "\t", 2)
		if len(fields) != 2 {
			continue
		}
		status := "modified"
		switch fields[0] {
		case "A":
			status = "added"
		case "D":
			status = "removed"
		}
		files = append(files, changedFile{Filename: fields[1], Status: status})
	}
	return files, nil
}

// DeleteBranch removes a branch from the repository.
func (s *Server) DeleteBranch(name string) error {
	_, err := s.bare("update-ref", "-d", "refs/heads/"+name)
	return err
}

// fileAt returns the content of path at ref, or false if it does not exist.
func (s *Server) fileAt(ref, path string) ([]byte, bool) {
	sha, err := s.resolveRef(ref)
	if err != nil {
		return nil, false
	}
	out, err := s.gitRaw("", "--git-dir="+s.repoDir, "show", sha+":"+path)
	if err != nil {
		return nil, false
	}
	return out, true
}
