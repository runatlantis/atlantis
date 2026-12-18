// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

type fakeTerragruntUnitFinder struct {
	units []terragrunt.Unit
	err   error
	calls int
}

func (f *fakeTerragruntUnitFinder) FindUnits(logging.SimpleLogging, string) ([]terragrunt.Unit, error) {
	f.calls++
	return f.units, f.err
}

// terragruntRepo writes a repository with two Terragrunt units and one plain
// stack, and returns it with the units as `terragrunt find --reading` reports them.
//
//	root.hcl, live/acme/account.hcl, common/app.hcl   shared configuration
//	live/acme/dev/app     full unit: terraform.source = modules//app
//	live/acme/dev/thin    thin unit: its own main.tf calls modules/servers
//	live/acme/dev/plain   plain Terraform stack
//	modules/app           calls ../servers
//	modules/servers       has templates/user-data.tpl
func terragruntRepo(t *testing.T) (string, []terragrunt.Unit) {
	t.Helper()
	repo := t.TempDir()
	files := map[string]string{
		"root.hcl":                                "",
		"live/acme/account.hcl":                   "",
		"common/app.hcl":                          "",
		"live/acme/dev/app/terragrunt.hcl":        "",
		"live/acme/dev/app/README.md":             "",
		"live/acme/dev/thin/terragrunt.hcl":       "",
		"live/acme/dev/thin/main.tf":              `module "servers" { source = "../../../../modules/servers" }`,
		"live/acme/dev/plain/main.tf":             `resource "terraform_data" "x" {}`,
		"modules/app/main.tf":                     `module "servers" { source = "../servers" }`,
		"modules/servers/main.tf":                 `resource "terraform_data" "x" {}`,
		"modules/servers/templates/user-data.tpl": "",
		"modules/unused/main.tf":                  `resource "terraform_data" "x" {}`,
	}
	for name, content := range files {
		p := filepath.Join(repo, filepath.FromSlash(name))
		Ok(t, os.MkdirAll(filepath.Dir(p), 0o700))
		Ok(t, os.WriteFile(p, []byte(content), 0o600))
	}
	units := []terragrunt.Unit{
		{Type: "unit", Path: "live/acme/dev/app", Reading: []string{"common/app.hcl", "live/acme/account.hcl", "modules/app/main.tf", "root.hcl"}},
		{Type: "unit", Path: "live/acme/dev/thin", Reading: []string{"live/acme/account.hcl", "root.hcl"}},
	}
	return repo, units
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return slices.Compact(s)
}

func TestTerragruntDependencies(t *testing.T) {
	repo, units := terragruntRepo(t)
	deps := newTerragruntDependencies(os.DirFS(repo), units, nil)

	const app, thin = "live/acme/dev/app", "live/acme/dev/thin"
	fileCases := map[string][]string{
		"root.hcl":                                {app, thin},
		"./live/acme/account.hcl":                 {app, thin},
		"common/app.hcl":                          {app},
		"modules/app/main.tf":                     {app},
		"modules/app/variables.tf":                {app},       // a new file in the source module
		"modules/servers/main.tf":                 {app, thin}, // app through modules/app, thin directly
		"modules/servers/templates/user-data.tpl": {app, thin}, // any file inside a used module
		"live/acme/dev/app/README.md":             nil,         // not read by the unit
		"modules/unused/main.tf":                  nil,
		"live/acme/dev/plain/main.tf":             nil,
		"README.md":                               nil,
	}
	for file, exp := range fileCases {
		Equals(t, exp, sorted(deps.FileDependentProjects(file)))
	}

	Equals(t, []string{app, thin}, sorted(deps.DependentProjects("modules/servers")))
	Equals(t, []string{app}, sorted(deps.DependentProjects("modules/app")))
	Equals(t, []string(nil), sorted(deps.DependentProjects("modules/unused")))
}

// The module tracing Atlantis already does keeps working underneath.
func TestTerragruntDependencies_DelegatesToModuleProjects(t *testing.T) {
	repo, units := terragruntRepo(t)
	next, err := FindModuleProjects(repo, "**/*.tf")
	Ok(t, err)
	Equals(t, []string{"live/acme/dev/thin"}, sorted(next.DependentProjects("modules/servers")))

	deps := newTerragruntDependencies(os.DirFS(repo), units, next)
	Equals(t, []string{"live/acme/dev/app", "live/acme/dev/thin"}, sorted(deps.DependentProjects("modules/servers")))
}

func TestWithTerragruntDependencies(t *testing.T) {
	repo, units := terragruntRepo(t)
	log := logging.NewNoopLogger(t)
	next := moduleInfo{}

	got, err := withTerragruntDependencies(log, repo, next, nil)
	Ok(t, err)
	Equals(t, ModuleProjects(next), got)

	got, err = withTerragruntDependencies(log, repo, next, &fakeTerragruntUnitFinder{})
	Ok(t, err)
	Equals(t, ModuleProjects(next), got)

	_, err = withTerragruntDependencies(log, repo, next, &fakeTerragruntUnitFinder{err: errors.New("cannot parse root.hcl")})
	ErrContains(t, "finding which files Terragrunt units read: cannot parse root.hcl", err)

	got, err = withTerragruntDependencies(log, repo, nil, &fakeTerragruntUnitFinder{units: units})
	Ok(t, err)
	Equals(t, []string{"live/acme/dev/app", "live/acme/dev/thin"}, sorted(fileDependentProjects(got, []string{"root.hcl"})))
}

// A change to a shared file plans the units that read it, although the file is
// not in the autoplan file list.
func TestDetermineProjects_TerragruntReadFiles(t *testing.T) {
	repo, units := terragruntRepo(t)
	deps := newTerragruntDependencies(os.DirFS(repo), units, nil)
	finder := &DefaultProjectFinder{}
	log := logging.NewNoopLogger(t)

	paths := func(modified ...string) []string {
		var out []string
		for _, p := range finder.DetermineProjects(log, modified, "owner/repo", repo, defaultAutoplanFileList, deps) {
			out = append(out, p.Path)
		}
		return sorted(out)
	}
	Equals(t, []string{"live/acme/dev/app", "live/acme/dev/thin"}, paths("root.hcl"))
	Equals(t, []string{"live/acme/dev/app"}, paths("common/app.hcl"))
	Equals(t, []string{"live/acme/dev/app", "live/acme/dev/plain"}, paths("common/app.hcl", "live/acme/dev/plain/main.tf"))
	Equals(t, []string{"live/acme/dev/app", "live/acme/dev/thin"}, paths("modules/servers/templates/user-data.tpl"))
	Equals(t, []string(nil), paths("docs/README.md"))
}

func TestDetermineProjectsViaConfig_TerragruntReadFiles(t *testing.T) {
	repo, units := terragruntRepo(t)
	deps := newTerragruntDependencies(os.DirFS(repo), units, nil)
	finder := &DefaultProjectFinder{}
	cfg := valid.RepoCfg{Projects: []valid.Project{
		{Dir: "live/acme/dev/app", Autoplan: valid.Autoplan{Enabled: true, WhenModified: []string{"*.hcl"}}},
		{Dir: "./live/acme/dev/thin", Autoplan: valid.Autoplan{Enabled: true, WhenModified: []string{"*.hcl"}}},
		{Dir: "live/acme/dev/plain", Autoplan: valid.Autoplan{Enabled: true, WhenModified: []string{"*.tf"}}},
	}}

	projects, err := finder.DetermineProjectsViaConfig(logging.NewNoopLogger(t), []string{"root.hcl"}, cfg, repo, deps)
	Ok(t, err)
	var dirs []string
	for _, p := range projects {
		dirs = append(dirs, p.Dir)
	}
	Equals(t, []string{"./live/acme/dev/thin", "live/acme/dev/app"}, sorted(dirs))
}

// A change on the base branch to a file a unit reads makes the unit diverged.
func TestUndivergedProjectImpactResolver_TerragruntReadFile(t *testing.T) {
	repo, units := terragruntRepo(t)
	resolver := newTestUndivergedProjectImpactResolver("", defaultAutoplanFileList, "auto")
	resolver.TerragruntUnitFinder = &fakeTerragruntUnitFinder{units: units}

	for unitDir, exp := range map[string]bool{"live/acme/dev/app": true, "live/acme/dev/plain": false} {
		ctx := newTestUndivergedProjectContext(t, unitDir)
		target, err := resolver.resolveTarget(ctx, repo)
		Ok(t, err)
		impacted, err := resolver.impactedByModifiedFiles(ctx, repo, target, []string{"common/app.hcl"})
		Ok(t, err)
		Equals(t, exp, impacted)
	}
}
