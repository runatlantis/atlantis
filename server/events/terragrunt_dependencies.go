// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/logging"
)

// TerragruntUnitFinder lists the Terragrunt units of a repository and the
// files each reads.
type TerragruntUnitFinder interface {
	FindUnits(log logging.SimpleLogging, absRepoDir string) ([]terragrunt.Unit, error)
}

// FileDependents is implemented by a ModuleProjects that also tracks single
// files that projects read, such as the files a Terragrunt unit includes.
// Unlike module directories, these files need not be in the autoplan file list.
type FileDependents interface {
	// FileDependentProjects returns the projects that read file, a path
	// relative to the repository root.
	FileDependentProjects(file string) []string
}

// fileDependentProjects returns the projects that read any of files, when
// deps tracks single files.
func fileDependentProjects(deps ModuleProjects, files []string) []string {
	fd, ok := deps.(FileDependents)
	if !ok {
		return nil
	}
	var projects []string
	for _, file := range files {
		projects = append(projects, fd.FileDependentProjects(file)...)
	}
	return projects
}

// withTerragruntDependencies adds what Terragrunt units read to deps, the
// module dependencies of the repository. It returns deps unchanged when
// finder is nil or the repository has no units.
func withTerragruntDependencies(log logging.SimpleLogging, absRepoDir string, deps ModuleProjects, finder TerragruntUnitFinder) (ModuleProjects, error) {
	if finder == nil {
		return deps, nil
	}
	units, err := finder.FindUnits(log, absRepoDir)
	if err != nil {
		return nil, fmt.Errorf("finding which files Terragrunt units read: %w", err)
	}
	if len(units) == 0 {
		return deps, nil
	}
	log.Debug("terragrunt units and the files they read: %v", units)
	return newTerragruntDependencies(os.DirFS(absRepoDir), units, deps), nil
}

// terragruntDependencies maps the files and local modules that Terragrunt
// units read back to the units, and defers everything else to next.
type terragruntDependencies struct {
	next ModuleProjects
	// files maps a file a unit read, such as root.hcl, to the units.
	files map[string]map[string]bool
	// modules holds the local modules units use, with their own local module
	// calls, mapped to the units.
	modules moduleInfo
	// units holds the unit directories.
	units map[string]bool
}

var (
	_ ModuleProjects = (*terragruntDependencies)(nil)
	_ FileDependents = (*terragruntDependencies)(nil)
)

func newTerragruntDependencies(files fs.FS, units []terragrunt.Unit, next ModuleProjects) *terragruntDependencies {
	d := &terragruntDependencies{
		next:    next,
		files:   make(map[string]map[string]bool),
		modules: make(moduleInfo),
		units:   make(map[string]bool),
	}
	for _, unit := range units {
		unitDir := path.Clean(unit.Path)
		d.units[unitDir] = true
		// A unit that keeps its own .tf files: follow the modules they call.
		// Load errors only mean fewer known dependencies; Terraform reports them at plan.
		_, _ = d.modules.load(files, unitDir, unitDir)
		for _, read := range unit.Reading {
			read = path.Clean(read)
			if d.files[read] == nil {
				d.files[read] = make(map[string]bool)
			}
			d.files[read][unitDir] = true
			// A file of a local terraform.source module: track the whole module
			// and the local modules it calls.
			if dir := path.Dir(read); isTerraformConfigFile(read) && dir != unitDir {
				_, _ = d.modules.load(files, dir, unitDir)
			}
		}
	}
	return d
}

func isTerraformConfigFile(name string) bool {
	for _, suffix := range []string{".tf", ".tf.json", ".tofu", ".tofu.json"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// DependentProjects returns the projects that use the module at moduleDir.
func (d *terragruntDependencies) DependentProjects(moduleDir string) []string {
	var projects []string
	if d.next != nil {
		projects = append(projects, d.next.DependentProjects(moduleDir)...)
	}
	return append(projects, d.modules.DependentProjects(path.Clean(moduleDir))...)
}

// FileDependentProjects returns the units that read file, or use a local
// module that contains it (a template next to the .tf files, for example).
func (d *terragruntDependencies) FileDependentProjects(file string) []string {
	file = path.Clean(file)
	var projects []string
	if fd, ok := d.next.(FileDependents); ok {
		projects = append(projects, fd.FileDependentProjects(file)...)
	}
	for unit := range d.files[file] {
		projects = append(projects, unit)
	}
	for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
		// A file in a unit directory that the unit did not read, a README for
		// example, plans nothing more than it does without Terragrunt.
		if d.units[dir] {
			continue
		}
		projects = append(projects, d.modules.DependentProjects(dir)...)
	}
	return projects
}
