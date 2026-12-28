// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package artifacts

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	. "github.com/runatlantis/atlantis/testing"
)

func TestArtifactArchiveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	Ok(t, os.MkdirAll(filepath.Join(dir, "build", "empty"), 0700))
	Ok(t, os.WriteFile(filepath.Join(dir, "plan"), []byte("plan"), 0600))
	Ok(t, os.WriteFile(filepath.Join(dir, "build", "script"), []byte("script"), 0700)) //nolint:gosec // G306: the archive must keep the executable bit
	_, err := packArtifacts(dir, "plan", "wrong")
	ErrContains(t, "plan file changed", err)
	content, err := packArtifacts(dir, "plan", sha256Hex([]byte("plan")))
	Ok(t, err)
	out := t.TempDir()
	Ok(t, unpackArtifacts(content, out))
	info, err := os.Stat(filepath.Join(out, "build", "script"))
	Ok(t, err)
	Equals(t, fs.FileMode(0700), info.Mode().Perm())
	_, err = os.Stat(filepath.Join(out, "build", "empty"))
	Ok(t, err)
}

func TestRejectUnsafeArtifactEntries(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode fs.FileMode
	}{
		{"../outside", 0600}, {"/absolute", 0600}, {"link", os.ModeSymlink | 0700}, {"pipe", os.ModeNamedPipe | 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := zip.NewWriter(&buf)
			header := zip.FileHeader{Name: tc.name}
			header.SetMode(tc.mode)
			file, err := writer.CreateHeader(&header)
			Ok(t, err)
			_, err = io.WriteString(file, "content")
			Ok(t, err)
			Ok(t, writer.Close())
			dir := t.TempDir()
			Assert(t, unpackArtifacts(buf.Bytes(), dir) != nil, "accepted unsafe entry")
			files, err := os.ReadDir(dir)
			Ok(t, err)
			Equals(t, 0, len(files))
		})
	}
}

func TestArtifactExpansionLimit(t *testing.T) {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	f, err := writer.Create("large")
	Ok(t, err)
	block := make([]byte, 1<<20)
	for i := 0; i <= maxArchiveBytes/len(block); i++ {
		_, err = f.Write(block)
		Ok(t, err)
	}
	Ok(t, writer.Close())
	ErrContains(t, "oversized", unpackArtifacts(buf.Bytes(), t.TempDir()))
}
