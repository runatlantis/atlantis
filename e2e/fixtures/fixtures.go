// SPDX-License-Identifier: Apache-2.0

// Package fixtures holds the seed content of the repository served by the
// mock GitHub. It mirrors the layout of the live runatlantis/atlantis-tests
// repository, but only uses Terraform's built-in terraform_data resource so
// planning needs no provider downloads.
package fixtures

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed all:repo
var repo embed.FS

// longLineSize is larger than bufio.MaxScanTokenSize so the plan output
// exercises the runner's enlarged scanner buffer.
const longLineSize = 70 * 1024

// Seed returns the repository files keyed by slash-separated path.
func Seed() (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(repo, "repo", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := repo.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading %q: %w", path, err)
		}
		files[strings.TrimPrefix(path, "repo/")] = content
		return nil
	})
	if err != nil {
		return nil, err
	}

	files["output/long-line/long_line.tf"] = fmt.Appendf(nil, "output \"long_line\" {\n  value = %q\n}\n", strings.Repeat("a", longLineSize))
	return files, nil
}
