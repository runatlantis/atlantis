// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package cache

import (
	"fmt"
	"sync"

	"github.com/hashicorp/go-version"
	"github.com/runatlantis/atlantis/server/core/runtime/models"
)

//go:generate go tool pegomock generate --package mocks -o mocks/mock_version_path.go ExecutionVersionCache
//go:generate go tool pegomock generate --package mocks -o mocks/mock_key_serializer.go KeySerializer

type ExecutionVersionCache interface {
	Get(key *version.Version) (string, error)
}

type KeySerializer interface {
	Serialize(key *version.Version) (string, error)
}

type DefaultDiskLookupKeySerializer struct {
	binaryName string
}

func (s *DefaultDiskLookupKeySerializer) Serialize(key *version.Version) (string, error) {
	return fmt.Sprintf("%s%s", s.binaryName, key.Original()), nil
}

// ExecutionVersionDiskLayer is a cache layer which attempts to find the version on disk,
// before calling the configured loading function.
type ExecutionVersionDiskLayer struct {
	versionRootDir models.FilePath
	exec           models.Exec
	keySerializer  KeySerializer
	loader         func(v *version.Version, destPath string) (models.FilePath, error)
	binaryName     string
}

// Gets a path from cache
func (v *ExecutionVersionDiskLayer) Get(key *version.Version) (string, error) {
	binaryVersion, err := v.keySerializer.Serialize(key)

	if err != nil {
		return "", fmt.Errorf("serializing key for disk lookup: %w", err)
	}

	// first check for the binary in our path
	path, err := v.exec.LookPath(binaryVersion)

	if err == nil {
		return path, nil
	}

	// if the binary is not in our path, let's look in the version root directory
	binaryPath := v.versionRootDir.Join(binaryVersion)

	// if the binary doesn't exist there, we need to load it.
	if binaryPath.NotExists() {

		// load it into a directory first and then sym link it to the serialized key aka binary version
		loaderPath := v.versionRootDir.Join(v.binaryName, "versions", key.Original())

		loadedBinary, err := v.loader(key, loaderPath.Resolve())

		if err != nil {
			return "", fmt.Errorf("loading %s: %w", loaderPath, err)
		}

		binaryPath, err = loadedBinary.Symlink(binaryPath.Resolve())

		if err != nil {
			return "", fmt.Errorf("linking %s to %s: %w", loaderPath, loadedBinary, err)
		}
	}

	return binaryPath.Resolve(), nil
}

// ExecutionVersionMemoryLayer is an in-memory cache which delegates to a disk layer
// if a version's path doesn't exist yet.
type ExecutionVersionMemoryLayer struct {
	// RWMutex allows us to have separation between reader locks/writer locks which is great
	// since writing of data shouldn't happen too often
	lock      sync.RWMutex
	diskLayer ExecutionVersionCache
	cache     map[string]string
}

func (v *ExecutionVersionMemoryLayer) Get(key *version.Version) (string, error) {

	serializedKey := key.String()
	v.lock.RLock()
	value, ok := v.cache[serializedKey]
	v.lock.RUnlock()
	if ok {
		return value, nil
	}

	v.lock.Lock()
	defer v.lock.Unlock()
	// Another caller may have populated this version while we waited.
	if value, ok := v.cache[serializedKey]; ok {
		return value, nil
	}
	value, err := v.diskLayer.Get(key)
	if err != nil {
		return "", fmt.Errorf("fetching %s from cache: %w", serializedKey, err)
	}
	v.cache[serializedKey] = value
	return value, nil
}

func NewExecutionVersionLayeredLoadingCache(
	binaryName string,
	versionRootDir string,
	loader func(v *version.Version, destPath string) (models.FilePath, error),
) ExecutionVersionCache {

	diskLayer := &ExecutionVersionDiskLayer{
		exec:           models.LocalExec{},
		versionRootDir: models.LocalFilePath(versionRootDir),
		keySerializer:  &DefaultDiskLookupKeySerializer{binaryName: binaryName},
		loader:         loader,
		binaryName:     binaryName,
	}

	return &ExecutionVersionMemoryLayer{
		diskLayer: diskLayer,
		cache:     make(map[string]string),
	}
}
