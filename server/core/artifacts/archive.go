// Copyright 2026 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package artifacts

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxArchiveBytes   = 100 << 20
	maxArchiveEntries = 4096
)

type archiveBuffer struct{ bytes.Buffer }

func (b *archiveBuffer) Write(p []byte) (int, error) {
	if len(p) > maxArchiveBytes-b.Len() {
		return 0, fmt.Errorf("plan archive exceeds 100 MiB")
	}
	return b.Buffer.Write(p)
}

// Terraform plans and deployment packages are already compressed. An empty
// planHash means the workflow wrote no plan file, so none is required.
func packArtifacts(dir, planName, planHash string) ([]byte, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("invalid artifact directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var buf archiveBuffer
	zw := zip.NewWriter(&buf)
	count := 0
	foundPlan := false
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		count++
		if strings.Contains(name, "\\") {
			return fmt.Errorf("invalid artifact path %q", name)
		}
		if count > maxArchiveEntries {
			return fmt.Errorf("too many plan artifacts")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("artifact %q is not a regular file or directory", name)
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		h.Name = name
		if info.IsDir() {
			h.Name += "/"
		}
		dst, err := zw.CreateHeader(h)
		if err != nil || info.IsDir() {
			return err
		}
		f, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return err
		}
		defer f.Close()
		if name != planName || planHash == "" {
			_, err = io.Copy(dst, f)
			return err
		}
		hash := sha256.New()
		if _, err = io.Copy(io.MultiWriter(dst, hash), f); err != nil {
			return err
		}
		if hex.EncodeToString(hash.Sum(nil)) != planHash {
			return errors.New("plan file changed before it could be saved")
		}
		foundPlan = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !foundPlan && planHash != "" {
		return nil, errors.New("missing plan in artifact directory")
	}
	if err = zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Extract into an empty staging directory, never over checkout files.
func unpackArtifacts(data []byte, dir string) error {
	if len(data) > maxArchiveBytes {
		return fmt.Errorf("plan archive exceeds 100 MiB")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(zr.File) > maxArchiveEntries {
		return fmt.Errorf("too many plan artifacts")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	remaining := int64(maxArchiveBytes)
	for _, entry := range zr.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") || !filepath.IsLocal(name) {
			return fmt.Errorf("invalid artifact path %q", name)
		}
		path := filepath.FromSlash(name)
		if entry.Mode().IsDir() {
			if err := root.MkdirAll(path, 0700); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("invalid or oversized artifact %q", name)
		}
		if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		src, err := entry.Open()
		if err != nil {
			return err
		}
		dst, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|entry.Mode().Perm()&0100)
		if err != nil {
			src.Close()
			return err
		}
		n, err := io.Copy(dst, io.LimitReader(src, remaining+1))
		if err := errors.Join(err, dst.Close(), src.Close()); err != nil {
			return err
		}
		remaining -= n
		if remaining < 0 {
			return fmt.Errorf("extracted plan artifacts exceed 100 MiB")
		}
	}
	return nil
}
