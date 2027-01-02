// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/runatlantis/atlantis/server/core/config"
	"github.com/runatlantis/atlantis/server/core/config/raw"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
)

var globalCfgArgs = valid.GlobalCfgArgs{
	AllowAllRepoSettings: true,
}

var globalCfg = valid.NewGlobalCfgFromArgs(globalCfgArgs)

func TestHasRepoCfg_DirDoesNotExist(t *testing.T) {
	r := config.ParserValidator{}
	exists, err := r.HasRepoCfg("/not/exist", "unused.yaml")
	Ok(t, err)
	Equals(t, false, exists)
}

func TestHasRepoCfg_FileDoesNotExist(t *testing.T) {
	tmpDir := t.TempDir()
	r := config.ParserValidator{}
	exists, err := r.HasRepoCfg(tmpDir, "not-exist.yaml")
	Ok(t, err)
	Equals(t, false, exists)
}

func TestHasRepoCfg_InvalidFileExtension(t *testing.T) {
	tmpDir := t.TempDir()
	repoConfigFile := "atlantis.yml"
	_, err := os.Create(filepath.Join(tmpDir, repoConfigFile))
	Ok(t, err)

	r := config.ParserValidator{}
	_, err = r.HasRepoCfg(tmpDir, repoConfigFile)
	ErrContains(t, "found \"atlantis.yml\" as config file; rename using the .yaml extension", err)
}

func TestParseRepoCfg_DirDoesNotExist(t *testing.T) {
	r := config.ParserValidator{}
	_, err := r.ParseRepoCfg("/not/exist", globalCfg, "", "")
	Assert(t, errors.Is(err, fs.ErrNotExist), "exp not exist err")
}

func TestParseRepoCfg_FileDoesNotExist(t *testing.T) {
	tmpDir := t.TempDir()
	r := config.ParserValidator{}
	_, err := r.ParseRepoCfg(tmpDir, globalCfg, "", "")
	Assert(t, errors.Is(err, fs.ErrNotExist), "exp not exist err")
}

func TestParseRepoCfg_BadPermissions(t *testing.T) {
	tmpDir := t.TempDir()
	err := os.WriteFile(filepath.Join(tmpDir, "atlantis.yaml"), nil, 0000)
	Ok(t, err)

	r := config.ParserValidator{}
	_, err = r.ParseRepoCfg(tmpDir, globalCfg, "", "")
	ErrContains(t, "unable to read atlantis.yaml file: ", err)
}

// Test both ParseRepoCfg and ParseGlobalCfg when given in valid YAML.
// We only have a few cases here because we assume the YAML library to be
// well tested. See https://github.com/go-yaml/yaml/blob/v2/decode_test.go#L810.
func TestParseCfgs_InvalidYAML(t *testing.T) {
	cases := []struct {
		description string
		input       []byte
		expErr      string
	}{
		{
			"random characters",
			[]byte("slkjds"),
			"yaml: construct errors: line 1: cannot construct !!str `slkjds` into",
		},
		{
			"just a colon",
			[]byte(":"),
			"null mapping key",
		},
		{
			"invalid merge key from fuzzing",
			[]byte("? [foo]\n: bar\n<<: {}\nversion: 3\n"),
			"as a map key",
		},
	}

	tmpDir := t.TempDir()

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			confPath := filepath.Join(tmpDir, "atlantis.yaml")
			err := os.WriteFile(confPath, c.input, 0600)
			Ok(t, err)
			r := config.ParserValidator{}
			_, err = r.ParseRepoCfg(tmpDir, globalCfg, "", "")
			ErrContains(t, c.expErr, err)
			globalCfgArgs := valid.GlobalCfgArgs{}
			_, err = r.ParseGlobalCfg(confPath, valid.NewGlobalCfgFromArgs(globalCfgArgs))
			ErrContains(t, c.expErr, err)
		})
	}
}

func TestParseRepoCfg(t *testing.T) {
	tfVersion, _ := version.NewVersion("v0.11.0")
	cases := []struct {
		description string
		input       string
		expErr      string
		exp         valid.RepoCfg
	}{
		// Version key.
		{
			description: "no version",
			input: `
projects:
- dir: "."
`,
			expErr: "version: is required. If you've just upgraded Atlantis you need to rewrite your atlantis.yaml for version 3. See www.runatlantis.io/docs/upgrading-atlantis-yaml.html.",
		},
		{
			description: "unsupported version",
			input: `
version: 0
projects:
- dir: "."
`,
			expErr: "version: only versions 2 and 3 are supported.",
		},
		{
			description: "empty version",
			input: `
version:
projects:
- dir: "."
`,
			expErr: "version: is required. If you've just upgraded Atlantis you need to rewrite your atlantis.yaml for version 3. See www.runatlantis.io/docs/upgrading-atlantis-yaml.html.",
		},
		{
			description: "version 2",
			input: `
version: 2
workflows:
  custom:
    plan:
      steps:
      - run: old 'shell parsing'
`,
			exp: valid.RepoCfg{
				Version: 2,
				Workflows: map[string]valid.Workflow{
					"custom": {
						Name:        "custom",
						Apply:       valid.DefaultApplyStage,
						PolicyCheck: valid.DefaultPolicyCheckStage,
						Plan: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "old shell parsing",
								},
							},
						},
						Import:    valid.DefaultImportStage,
						Output:    valid.DefaultOutputStage,
						StateList: valid.DefaultStateListStage,
						StateShow: valid.DefaultStateShowStage,
						StateRm:   valid.DefaultStateRmStage,
					},
				},
			},
		},

		// Projects key.
		{
			description: "empty projects list",
			input: `
version: 3
projects:`,
			exp: valid.RepoCfg{
				Version:   3,
				Projects:  nil,
				Workflows: map[string]valid.Workflow{},
			},
		},
		{
			description: "project dir not set",
			input: `
version: 3
projects:
- {}`,
			expErr: "projects: (0: (dir: cannot be blank.).).",
		},
		{
			description: "project dir set",
			input: `
version: 3
projects:
- dir: .`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "default",
						WorkflowName:     nil,
						TerraformVersion: nil,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
						ApplyRequirements: nil,
					},
				},
				Workflows: map[string]valid.Workflow{},
			},
		},
		{
			description: "timestamp-like strings are preserved",
			input: `
version: 3
projects:
- dir: 2026-06-26
  name: 2026-06-27
  autoplan:
    when_modified:
    - 2026-06-28`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       "2026-06-26",
						Workspace: "default",
						Name:      String("2026-06-27"),
						Autoplan: valid.Autoplan{
							WhenModified: []string{"2026-06-28"},
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{},
			},
		},
		{
			description: "autoplan should be enabled by default",
			input: `
version: 3
projects:
- dir: "."
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: make(map[string]valid.Workflow),
			},
		},
		{
			description: "autoplan should be enabled if only when_modified set",
			input: `
version: 3
projects:
- dir: "."
  autoplan:
    when_modified: ["**/*.tf*"]
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: []string{"**/*.tf*"},
							Enabled:      true,
						},
					},
				},
				Workflows: make(map[string]valid.Workflow),
			},
		},
		{
			description: "if workflows not defined there are none",
			input: `
version: 3
projects:
- dir: "."
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: make(map[string]valid.Workflow),
			},
		},
		{
			description: "if workflows key set but with no workflows there are none",
			input: `
version: 3
projects:
- dir: "."
workflows: ~
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: make(map[string]valid.Workflow),
			},
		},
		{
			description: "if a plan or apply explicitly defines an empty steps key then it gets the defaults",
			input: `
version: 3
projects:
- dir: "."
workflows:
  default:
    plan:
      steps:
    apply:
      steps:
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": defaultWorkflow("default"),
				},
			},
		},
		{
			description: "project fields set except autoplan",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [approved]
  workflow: myworkflow
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
						ApplyRequirements: []string{"approved"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with autoplan",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [approved]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"approved"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with mergeable apply requirement",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [mergeable]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"mergeable"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with undiverged apply requirement",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [undiverged]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"undiverged"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with mergeable and approved apply requirements",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [mergeable, approved]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"mergeable", "approved"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with undiverged and approved apply requirements",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [undiverged, approved]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"undiverged", "approved"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with undiverged and mergeable apply requirements",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [undiverged, mergeable]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"undiverged", "mergeable"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with undiverged, mergeable and approved apply requirements",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_version: v0.11.0
  apply_requirements: [undiverged, mergeable, approved]
  workflow: myworkflow
  autoplan:
    enabled: false
workflows:
  myworkflow: ~`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:              ".",
						Workspace:        "myworkspace",
						WorkflowName:     String("myworkflow"),
						TerraformVersion: tfVersion,
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      false,
						},
						ApplyRequirements: []string{"undiverged", "mergeable", "approved"},
					},
				},
				Workflows: map[string]valid.Workflow{
					"myworkflow": defaultWorkflow("myworkflow"),
				},
			},
		},
		{
			description: "project field with terraform_distribution set to opentofu",
			input: `
version: 3
projects:
- dir: .
  workspace: myworkspace
  terraform_distribution: opentofu
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:                   ".",
						Workspace:             "myworkspace",
						TerraformDistribution: String("opentofu"),
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: make(map[string]valid.Workflow),
			},
		},
		{
			description: "project dir with ..",
			input: `
version: 3
projects:
- dir: ..`,
			expErr: "projects: (0: (dir: cannot contain '..'.).).",
		},

		// Project must have dir set.
		{
			description: "project with no config",
			input: `
version: 3
projects:
- {}`,
			expErr: "projects: (0: (dir: cannot be blank.).).",
		},
		{
			description: "project with no config at index 1",
			input: `
version: 3
projects:
- dir: "."
- {}`,
			expErr: "projects: (1: (dir: cannot be blank.).).",
		},
		{
			description: "project with unknown key",
			input: `
version: 3
projects:
- unknown: value`,
			expErr: "yaml: construct errors: line 4: field unknown not found in type raw.Project",
		},
		{
			description: "referencing workflow that doesn't exist",
			input: `
version: 3
projects:
- dir: .
  workflow: undefined`,
			expErr: "workflow \"undefined\" is not defined anywhere",
		},
		{
			description: "two projects with same dir/workspace without names",
			input: `
version: 3
projects:
- dir: .
  workspace: workspace
- dir: .
  workspace: workspace`,
			expErr: "there are two or more projects with dir: \".\" workspace: \"workspace\" that are not all named; they must have a 'name' key so they can be targeted for apply's separately",
		},
		{
			description: "two projects with same dir/workspace only one with name",
			input: `
version: 3
projects:
- name: myname
  dir: .
  workspace: workspace
- dir: .
  workspace: workspace`,
			expErr: "there are two or more projects with dir: \".\" workspace: \"workspace\" that are not all named; they must have a 'name' key so they can be targeted for apply's separately",
		},
		{
			description: "two projects with same dir/workspace both with same name",
			input: `
version: 3
projects:
- name: myname
  dir: .
  workspace: workspace
- name: myname
  dir: .
  workspace: workspace`,
			expErr: "found two or more projects with name \"myname\"; project names must be unique",
		},
		{
			description: "two projects with same dir/workspace with different names",
			input: `
version: 3
projects:
- name: myname
  dir: .
  workspace: workspace
- name: myname2
  dir: .
  workspace: workspace`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Name:      String("myname"),
						Dir:       ".",
						Workspace: "workspace",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
					{
						Name:      String("myname2"),
						Dir:       ".",
						Workspace: "workspace",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{},
			},
		},
		{
			description: "if steps are set then we parse them properly",
			input: `
version: 3
projects:
- dir: "."
workflows:
  default:
    plan:
      steps:
      - init
      - plan
    policy_check:
      steps:
      - init
      - policy_check
    apply:
      steps:
      - plan # NOTE: we don't validate if they make sense
      - apply
    import:
      steps:
      - import
    state_rm:
      steps:
      - state_rm
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": {
						Name: "default",
						Plan: valid.Stage{
							Steps: []valid.Step{
								{
									StepName: "init",
								},
								{
									StepName: "plan",
								},
							},
						},
						PolicyCheck: valid.Stage{
							Steps: []valid.Step{
								{
									StepName: "init",
								},
								{
									StepName: "policy_check",
								},
							},
						},
						Apply: valid.Stage{
							Steps: []valid.Step{
								{
									StepName: "plan",
								},
								{
									StepName: "apply",
								},
							},
						},
						Import: valid.Stage{
							Steps: []valid.Step{
								{
									StepName: "import",
								},
							},
						},
						Output:    valid.DefaultOutputStage,
						StateList: valid.DefaultStateListStage,
						StateShow: valid.DefaultStateShowStage,
						StateRm: valid.Stage{
							Steps: []valid.Step{
								{
									StepName: "state_rm",
								},
							},
						},
					},
				},
			},
		},
		{
			description: "we parse extra_args for the steps",
			input: `
version: 3
projects:
- dir: "."
workflows:
  default:
    plan:
      steps:
      - init:
          extra_args: []
      - plan:
          extra_args:
          - arg1
          - arg2
    policy_check:
      steps:
      - policy_check:
          extra_args:
          - arg1
    apply:
      steps:
      - plan:
          extra_args: [a, b]
      - apply:
          extra_args: ["a", "b"]
    import:
      steps:
      - import:
          extra_args: ["a", "b"]
    state_rm:
      steps:
      - state_rm:
          extra_args: ["a", "b"]
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": {
						Name: "default",
						Plan: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:  "init",
									ExtraArgs: []string{},
								},
								{
									StepName:  "plan",
									ExtraArgs: []string{"arg1", "arg2"},
								},
							},
						},
						PolicyCheck: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:  "policy_check",
									ExtraArgs: []string{"arg1"},
								},
							},
						},
						Apply: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:  "plan",
									ExtraArgs: []string{"a", "b"},
								},
								{
									StepName:  "apply",
									ExtraArgs: []string{"a", "b"},
								},
							},
						},
						Import: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:  "import",
									ExtraArgs: []string{"a", "b"},
								},
							},
						},
						Output:    valid.DefaultOutputStage,
						StateList: valid.DefaultStateListStage,
						StateShow: valid.DefaultStateShowStage,
						StateRm: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:  "state_rm",
									ExtraArgs: []string{"a", "b"},
								},
							},
						},
					},
				},
			},
		},
		{
			description: "custom steps are parsed",
			input: `
version: 3
projects:
- dir: "."
workflows:
  default:
    plan:
      steps:
      - run: "echo \"plan hi\""
    policy_check:
      steps:
      - run: "echo \"opa hi\""
    apply:
      steps:
      - run: echo apply "arg 2"
    import:
      steps:
      - run: echo apply "arg 3"
    state_rm:
      steps:
      - run: echo apply "arg 4"
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": {
						Name: "default",
						Plan: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "echo \"plan hi\"",
								},
							},
						},
						PolicyCheck: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "echo \"opa hi\"",
								},
							},
						},
						Apply: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "echo apply \"arg 2\"",
								},
							},
						},
						Import: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "echo apply \"arg 3\"",
								},
							},
						},
						Output:    valid.DefaultOutputStage,
						StateList: valid.DefaultStateListStage,
						StateShow: valid.DefaultStateShowStage,
						StateRm: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "echo apply \"arg 4\"",
								},
							},
						},
					},
				},
			},
		},
		{
			description: "env steps",
			input: `
version: 3
projects:
- dir: "."
workflows:
  default:
    plan:
      steps:
      - env:
          name: env_name
          value: env_value
    policy_check:
      steps:
      - env:
          name: env_name
          value: env_value
    apply:
      steps:
      - env:
          name: env_name
          command: command and args
    import:
      steps:
      - env:
          name: env_name
          value: env_value
    state_rm:
      steps:
      - env:
          name: env_name
          value: env_value
`,
			exp: valid.RepoCfg{
				Version: 3,
				Projects: []valid.Project{
					{
						Dir:       ".",
						Workspace: "default",
						Autoplan: valid.Autoplan{
							WhenModified: raw.DefaultAutoPlanWhenModified(),
							Enabled:      true,
						},
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": {
						Name: "default",
						Plan: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:    "env",
									EnvVarName:  "env_name",
									EnvVarValue: "env_value",
								},
							},
						},
						PolicyCheck: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:    "env",
									EnvVarName:  "env_name",
									EnvVarValue: "env_value",
								},
							},
						},
						Apply: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "env",
									EnvVarName: "env_name",
									RunCommand: "command and args",
								},
							},
						},
						Import: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:    "env",
									EnvVarName:  "env_name",
									EnvVarValue: "env_value",
								},
							},
						},
						Output:    valid.DefaultOutputStage,
						StateList: valid.DefaultStateListStage,
						StateShow: valid.DefaultStateShowStage,
						StateRm: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:    "env",
									EnvVarName:  "env_name",
									EnvVarValue: "env_value",
								},
							},
						},
					},
				},
			},
		},
	}

	tmpDir := t.TempDir()

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			err := os.WriteFile(filepath.Join(tmpDir, "atlantis.yaml"), []byte(c.input), 0600)
			Ok(t, err)

			r := config.ParserValidator{}
			act, err := r.ParseRepoCfg(tmpDir, globalCfg, "", "")
			if c.expErr != "" {
				ErrEquals(t, c.expErr, err)
				return
			}
			Ok(t, err)
			Equals(t, c.exp, act)
		})
	}
}

// Test that we fail if the global validation fails. We test global validation
// more completely in GlobalCfg.ValidateRepoCfg().
func TestParseRepoCfg_GlobalValidation(t *testing.T) {
	tmpDir := t.TempDir()

	repoCfg := `
version: 3
projects:
- dir: .
  workflow: custom
workflows:
  custom: ~`
	err := os.WriteFile(filepath.Join(tmpDir, "atlantis.yaml"), []byte(repoCfg), 0600)
	Ok(t, err)

	r := config.ParserValidator{}
	globalCfgArgs := valid.GlobalCfgArgs{}

	_, err = r.ParseRepoCfg(tmpDir, valid.NewGlobalCfgFromArgs(globalCfgArgs), "repo_id", "branch")
	ErrEquals(t, "repo config not allowed to set 'workflow' key: server-side config needs 'allowed_overrides: [workflow]'", err)
}

func TestParseGlobalCfg_NotExist(t *testing.T) {
	r := config.ParserValidator{}
	globalCfgArgs := valid.GlobalCfgArgs{}
	_, err := r.ParseGlobalCfg("/not/exist", valid.NewGlobalCfgFromArgs(globalCfgArgs))
	ErrEquals(t, "unable to read /not/exist file: open /not/exist: no such file or directory", err)
}

func TestParseGlobalCfg(t *testing.T) {
	globalCfgArgs := valid.GlobalCfgArgs{}

	defaultCfg := valid.NewGlobalCfgFromArgs(globalCfgArgs)
	preWorkflowHook := &valid.WorkflowHook{
		StepName:   "run",
		RunCommand: "custom workflow command",
	}
	preWorkflowHooks := []*valid.WorkflowHook{preWorkflowHook}

	postWorkflowHook := &valid.WorkflowHook{
		StepName:   "run",
		RunCommand: "custom workflow command",
	}
	postWorkflowHooks := []*valid.WorkflowHook{postWorkflowHook}

	customWorkflow1 := valid.Workflow{
		Name: "custom1",
		Plan: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom command",
				},
				{
					StepName:  "init",
					ExtraArgs: []string{"extra", "args"},
				},
				{
					StepName: "plan",
				},
			},
		},
		PolicyCheck: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom command",
				},
				{
					StepName:  "plan",
					ExtraArgs: []string{"extra", "args"},
				},
				{
					StepName: "policy_check",
				},
			},
		},
		Apply: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom command",
				},
				{
					StepName: "apply",
				},
			},
		},
		Import: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom command",
				},
				{
					StepName: "import",
				},
			},
		},
		Output:    valid.DefaultOutputStage,
		StateList: valid.DefaultStateListStage,
		StateShow: valid.DefaultStateShowStage,
		StateRm: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom command",
				},
				{
					StepName: "state_rm",
				},
			},
		},
	}

	conftestVersion, _ := version.NewVersion("v1.0.0")

	cases := map[string]struct {
		input  string
		expErr string
		exp    valid.GlobalCfg
	}{
		"empty file": {
			input:  "",
			expErr: "file <tmp> was empty",
		},
		"invalid fields": {
			input:  "invalid: key",
			expErr: "yaml: construct errors: line 1: field invalid not found in type raw.GlobalCfg",
		},
		"no id specified": {
			input: `repos:
- apply_requirements: []`,
			expErr: "repos: (0: (id: cannot be blank.).).",
		},
		"invalid id regex": {
			input: `repos:
- id: /?/`,
			expErr: "repos: (0: (id: parsing: /?/: error parsing regexp: missing argument to repetition operator: `?`.).).",
		},
		"invalid branch regex": {
			input: `repos:
- id: /.*/
  branch: /?/`,
			expErr: "repos: (0: (branch: parsing: /?/: error parsing regexp: missing argument to repetition operator: `?`.).).",
		},
		"invalid repo_config_file which starts with a slash": {
			input: `repos:
- id: /.*/
  repo_config_file: /etc/passwd`,
			expErr: "repos: (0: (repo_config_file: must not starts with a slash '/'.).).",
		},
		"invalid repo_config_file which contains parent directory path": {
			input: `repos:
- id: /.*/
  repo_config_file: ../../etc/passwd`,
			expErr: "repos: (0: (repo_config_file: must not contains parent directory path like '../'.).).",
		},
		"workflow doesn't exist": {
			input: `repos:
- id: /.*/
  workflow: notdefined`,
			expErr: "workflow \"notdefined\" is not defined",
		},
		"invalid allowed_override": {
			input: `repos:
- id: /.*/
  allowed_overrides: [invalid]`,
			expErr: "repos: (0: (allowed_overrides: \"invalid\" is not a valid override, only \"plan_requirements\", \"apply_requirements\", \"import_requirements\", \"workflow\", \"delete_source_branch_on_merge\", \"repo_locking\", \"repo_locks\", \"policy_check\", \"custom_policy_check\", and \"silence_pr_comments\" are supported.).).",
		},
		"invalid plan_requirement": {
			input: `repos:
- id: /.*/
  plan_requirements: [invalid]`,
			expErr: "repos: (0: (plan_requirements: \"invalid\" is not a valid plan_requirement, only \"approved\", \"mergeable\" and \"undiverged\" are supported.).).",
		},
		"invalid apply_requirement": {
			input: `repos:
- id: /.*/
  apply_requirements: [invalid]`,
			expErr: "repos: (0: (apply_requirements: \"invalid\" is not a valid apply_requirement, only \"approved\", \"mergeable\" and \"undiverged\" are supported.).).",
		},
		"invalid import_requirement": {
			input: `repos:
- id: /.*/
  import_requirements: [invalid]`,
			expErr: "repos: (0: (import_requirements: \"invalid\" is not a valid import_requirement, only \"approved\", \"mergeable\" and \"undiverged\" are supported.).).",
		},
		"invalid silence_pr_comments": {
			input: `repos:
- id: /.*/
  silence_pr_comments: [invalid]`,
			expErr: "server-side repo config 'silence_pr_comments' key value of 'invalid' is not supported, supported values are [plan, apply]",
		},
		"disable autodiscover": {
			input: `repos:
- id: /.*/
  autodiscover:
    mode: disabled`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					defaultCfg.Repos[0],
					{
						IDRegex:      regexp.MustCompile(".*"),
						AutoDiscover: &valid.AutoDiscover{Mode: valid.AutoDiscoverDisabledMode},
					},
				},
				Workflows: defaultCfg.Workflows,
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"disable repo locks": {
			input: `repos:
- id: /.*/
  repo_locks:
    mode: disabled`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					defaultCfg.Repos[0],
					{
						IDRegex:   regexp.MustCompile(".*"),
						RepoLocks: &valid.RepoLocks{Mode: valid.RepoLocksDisabledMode},
					},
				},
				Workflows: defaultCfg.Workflows,
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"no workflows key": {
			input: `repos: []`,
			exp:   defaultCfg,
		},
		"workflows empty": {
			input: `workflows:`,
			exp:   defaultCfg,
		},
		"workflow name but the rest is empty": {
			input: `
workflows:
  name:`,
			exp: valid.GlobalCfg{
				Repos: defaultCfg.Repos,
				Workflows: map[string]valid.Workflow{
					"default": defaultCfg.Workflows["default"],
					"name":    defaultWorkflow("name"),
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"workflow stages empty": {
			input: `
workflows:
  name:
    apply:
    plan:
    policy_check:
    import:
    state_rm:
`,
			exp: valid.GlobalCfg{
				Repos: defaultCfg.Repos,
				Workflows: map[string]valid.Workflow{
					"default": defaultCfg.Workflows["default"],
					"name":    defaultWorkflow("name"),
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"workflow steps empty": {
			input: `
workflows:
  name:
    apply:
      steps:
    plan:
      steps:
    policy_check:
      steps:
    import:
      steps:
    state_rm:
      steps:
`,
			exp: valid.GlobalCfg{
				Repos: defaultCfg.Repos,
				Workflows: map[string]valid.Workflow{
					"default": defaultCfg.Workflows["default"],
					"name":    defaultWorkflow("name"),
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"all keys specified": {
			input: `
repos:
- id: github.com/owner/repo
  repo_config_file: "path/to/atlantis.yaml"
  apply_requirements: [approved, mergeable]
  pre_workflow_hooks:
    - run: custom workflow command
  workflow: custom1
  post_workflow_hooks:
    - run: custom workflow command
  allowed_overrides: [plan_requirements, apply_requirements, import_requirements, workflow, delete_source_branch_on_merge]
  allow_custom_workflows: true
  policy_check: true
  autodiscover:
    mode: enabled
  repo_locks:
    mode: on_apply
- id: /.*/
  branch: /(master|main)/
  pre_workflow_hooks:
    - run: custom workflow command
  post_workflow_hooks:
    - run: custom workflow command
  policy_check: false
  autodiscover:
    mode: disabled
  repo_locks:
    mode: disabled
workflows:
  custom1:
    plan:
      steps:
      - run: custom command
      - init:
          extra_args: [extra, args]
      - plan
    policy_check:
      steps:
      - run: custom command
      - plan:
          extra_args: [extra, args]
      - policy_check
    apply:
      steps:
      - run: custom command
      - apply
    import:
      steps:
      - run: custom command
      - import
    state_rm:
      steps:
      - run: custom command
      - state_rm
policies:
  conftest_version: v1.0.0
  policy_sets:
    - name: good-policy
      path: rel/path/to/policy
      source: local
`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					defaultCfg.Repos[0],
					{
						ID:                   "github.com/owner/repo",
						RepoConfigFile:       "path/to/atlantis.yaml",
						ApplyRequirements:    []string{"approved", "mergeable"},
						PreWorkflowHooks:     preWorkflowHooks,
						Workflow:             &customWorkflow1,
						PostWorkflowHooks:    postWorkflowHooks,
						AllowedOverrides:     []string{"plan_requirements", "apply_requirements", "import_requirements", "workflow", "delete_source_branch_on_merge"},
						AllowCustomWorkflows: Bool(true),
						PolicyCheck:          Bool(true),
						AutoDiscover:         &valid.AutoDiscover{Mode: valid.AutoDiscoverEnabledMode},
						RepoLocks:            &valid.RepoLocks{Mode: valid.RepoLocksOnApplyMode},
					},
					{
						IDRegex:           regexp.MustCompile(".*"),
						BranchRegex:       regexp.MustCompile("(master|main)"),
						PreWorkflowHooks:  preWorkflowHooks,
						PostWorkflowHooks: postWorkflowHooks,
						PolicyCheck:       Bool(false),
						AutoDiscover:      &valid.AutoDiscover{Mode: valid.AutoDiscoverDisabledMode},
						RepoLocks:         &valid.RepoLocks{Mode: valid.RepoLocksDisabledMode},
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": defaultCfg.Workflows["default"],
					"custom1": customWorkflow1,
				},
				PolicySets: valid.PolicySets{
					Version:         conftestVersion,
					ApproveCount:    1,
					PolicyItemRegex: "(?s).+",
					PolicySets: []valid.PolicySet{
						{
							Name:            "good-policy",
							Path:            "rel/path/to/policy",
							Source:          valid.LocalPolicySet,
							ApproveCount:    1,
							PolicyItemRegex: "(?s).+",
						},
					},
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"id regex with trailing slash": {
			input: `
repos:
- id: /github.com//
`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					defaultCfg.Repos[0],
					{
						IDRegex: regexp.MustCompile("github.com/"),
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": defaultCfg.Workflows["default"],
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"referencing default workflow": {
			input: `
repos:
- id: github.com/owner/repo
  workflow: default
`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					defaultCfg.Repos[0],
					{
						ID:       "github.com/owner/repo",
						Workflow: defaultCfg.Repos[0].Workflow,
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": defaultCfg.Workflows["default"],
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
		"redefine default workflow": {
			input: `
workflows:
  default:
    plan:
      steps:
      - run: custom
    policy_check:
      steps: []
    apply:
      steps: []
    import:
      steps: []
    state_rm:
      steps: []
`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					{
						IDRegex:            regexp.MustCompile(".*"),
						BranchRegex:        regexp.MustCompile(".*"),
						PlanRequirements:   []string{},
						ApplyRequirements:  []string{},
						ImportRequirements: []string{},
						Workflow: &valid.Workflow{
							Name: "default",
							Apply: valid.Stage{
								Steps: nil,
							},
							PolicyCheck: valid.Stage{
								Steps: nil,
							},
							Plan: valid.Stage{
								Steps: []valid.Step{
									{
										StepName:   "run",
										RunCommand: "custom",
									},
								},
							},
							Import: valid.Stage{
								Steps: nil,
							},
							Output:    valid.DefaultOutputStage,
							StateList: valid.DefaultStateListStage,
							StateShow: valid.DefaultStateShowStage,
							StateRm: valid.Stage{
								Steps: nil,
							},
						},
						AllowedWorkflows:          []string{},
						AllowedOverrides:          []string{},
						AllowCustomWorkflows:      Bool(false),
						DeleteSourceBranchOnMerge: Bool(false),
						RepoLocks:                 &valid.DefaultRepoLocks,
						PolicyCheck:               Bool(false),
						CustomPolicyCheck:         Bool(false),
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": {
						Output:    valid.DefaultOutputStage,
						StateList: valid.DefaultStateListStage,
						StateShow: valid.DefaultStateShowStage,
						Name:      "default",
						Apply: valid.Stage{
							Steps: nil,
						},
						Plan: valid.Stage{
							Steps: []valid.Step{
								{
									StepName:   "run",
									RunCommand: "custom",
								},
							},
						},
					},
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := config.ParserValidator{}
			tmp := t.TempDir()
			path := filepath.Join(tmp, "conf.yaml")
			Ok(t, os.WriteFile(path, []byte(c.input), 0600))

			globalCfgArgs := valid.GlobalCfgArgs{
				PolicyCheckEnabled: false,
			}

			act, err := r.ParseGlobalCfg(path, valid.NewGlobalCfgFromArgs(globalCfgArgs))

			if c.expErr != "" {
				expErr := strings.ReplaceAll(c.expErr, "<tmp>", path)
				ErrEquals(t, expErr, err)
				return
			}
			Ok(t, err)

			if !act.PolicySets.HasPolicies() {
				c.exp.PolicySets = act.PolicySets
			}

			Equals(t, c.exp, act)
			// Have to hand-compare regexes because Equals doesn't do it.
			for i, actRepo := range act.Repos {
				expRepo := c.exp.Repos[i]
				if expRepo.IDRegex != nil {
					Assert(t, expRepo.IDRegex.String() == actRepo.IDRegex.String(),
						"%q != %q for repos[%d]", expRepo.IDRegex.String(), actRepo.IDRegex.String(), i)
				}
				if expRepo.BranchRegex != nil {
					Assert(t, expRepo.BranchRegex.String() == actRepo.BranchRegex.String(),
						"%q != %q for repos[%d]", expRepo.BranchRegex.String(), actRepo.BranchRegex.String(), i)
				}
			}
		})
	}
}

// Test that if we pass in JSON strings everything should parse fine.
func TestParserValidator_ParseGlobalCfgJSON(t *testing.T) {
	customWorkflow := valid.Workflow{
		Name: "custom",
		Plan: valid.Stage{
			Steps: []valid.Step{
				{
					StepName: "init",
				},
				{
					StepName:  "plan",
					ExtraArgs: []string{"extra", "args"},
				},
				{
					StepName:   "run",
					RunCommand: "custom plan",
				},
			},
		},
		PolicyCheck: valid.Stage{
			Steps: []valid.Step{
				{
					StepName: "plan",
				},
				{
					StepName:   "run",
					RunCommand: "custom policy_check",
				},
			},
		},
		Apply: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "my custom command",
				},
			},
		},
		Import: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom import",
				},
			},
		},
		Output:    valid.DefaultOutputStage,
		StateList: valid.DefaultStateListStage,
		StateShow: valid.DefaultStateShowStage,
		StateRm: valid.Stage{
			Steps: []valid.Step{
				{
					StepName:   "run",
					RunCommand: "custom state_rm",
				},
			},
		},
	}

	conftestVersion, _ := version.NewVersion("v1.0.0")

	cases := map[string]struct {
		json   string
		exp    valid.GlobalCfg
		expErr string
	}{
		"empty string": {
			json:   "",
			expErr: "unexpected end of JSON input",
		},
		"empty object": {
			json: "{}",
			exp:  valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{}),
		},
		"setting all keys": {
			json: `
{
  "repos": [
    {
      "id": "/.*/",
      "workflow": "custom",
      "allowed_workflows": ["custom"],
      "apply_requirements": ["mergeable", "approved"],
      "allowed_overrides": ["workflow", "apply_requirements"],
      "allow_custom_workflows": true,
      "autodiscover": {
        "mode": "enabled"
      },
      "repo_locks": {
        "mode": "on_apply"
      }
    },
    {
      "id": "github.com/owner/repo"
    }
  ],
  "workflows": {
    "custom": {
      "plan": {
        "steps": [
          "init",
          {"plan": {"extra_args": ["extra", "args"]}},
          {"run": "custom plan"}
        ]
      },
      "policy_check": {
        "steps": [
          "plan",
          {"run": "custom policy_check"}
        ]
      },
      "apply": {
        "steps": [
          {"run": "my custom command"}
        ]
      },
      "import": {
        "steps": [
          {"run": "custom import"}
        ]
      },
      "state_rm": {
        "steps": [
          {"run": "custom state_rm"}
        ]
      }
    }
  },
  "policies": {
    "conftest_version": "v1.0.0",
    "policy_sets": [
      {
        "name": "good-policy",
        "source": "local",
        "path": "rel/path/to/policy"
      }
    ]
  }
}
`,
			exp: valid.GlobalCfg{
				Repos: []valid.Repo{
					valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{}).Repos[0],
					{
						IDRegex:              regexp.MustCompile(".*"),
						ApplyRequirements:    []string{"mergeable", "approved"},
						Workflow:             &customWorkflow,
						AllowedWorkflows:     []string{"custom"},
						AllowedOverrides:     []string{"workflow", "apply_requirements"},
						AllowCustomWorkflows: Bool(true),
						AutoDiscover:         &valid.AutoDiscover{Mode: valid.AutoDiscoverEnabledMode},
						RepoLocks:            &valid.RepoLocks{Mode: valid.RepoLocksOnApplyMode},
					},
					{
						ID:                   "github.com/owner/repo",
						IDRegex:              nil,
						ApplyRequirements:    nil,
						AllowedOverrides:     nil,
						AllowCustomWorkflows: nil,
						AutoDiscover:         nil,
						RepoLocks:            nil,
					},
				},
				Workflows: map[string]valid.Workflow{
					"default": valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{}).Workflows["default"],
					"custom":  customWorkflow,
				},
				PolicySets: valid.PolicySets{
					Version:         conftestVersion,
					ApproveCount:    1,
					PolicyItemRegex: "(?s).+",
					PolicySets: []valid.PolicySet{
						{
							Name:            "good-policy",
							Path:            "rel/path/to/policy",
							Source:          valid.LocalPolicySet,
							ApproveCount:    1,
							PolicyItemRegex: "(?s).+",
						},
					},
				},
				TeamAuthz: valid.TeamAuthz{
					Args: make([]string, 0),
				},
			},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			pv := &config.ParserValidator{}
			globalCfgArgs := valid.GlobalCfgArgs{}
			cfg, err := pv.ParseGlobalCfgJSON(c.json, valid.NewGlobalCfgFromArgs(globalCfgArgs))
			if c.expErr != "" {
				ErrEquals(t, c.expErr, err)
				return
			}
			Ok(t, err)

			if !cfg.PolicySets.HasPolicies() {
				c.exp.PolicySets = cfg.PolicySets
			}

			Equals(t, c.exp, cfg)
		})
	}
}

// Test legacy shell parsing vs v3 parsing.
func TestParseRepoCfg_V2ShellParsing(t *testing.T) {
	cases := []struct {
		in       string
		expV2    string
		expV2Err string
	}{
		{
			in:    "echo a b",
			expV2: "echo a b",
		},
		{
			in:    "echo 'a b'",
			expV2: "echo a b",
		},
		{
			in:       "echo 'a b",
			expV2Err: "unable to parse \"echo 'a b\": EOF found when expecting closing quote",
		},
		{
			in:    `mkdir a/b/c || printf \'your main.tf file does not provide default region.\\ncheck\'`,
			expV2: `mkdir a/b/c || printf 'your main.tf file does not provide default region.\ncheck'`,
		},
	}

	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			v2Dir := t.TempDir()
			v3Dir := t.TempDir()
			v2Path := filepath.Join(v2Dir, "atlantis.yaml")
			v3Path := filepath.Join(v3Dir, "atlantis.yaml")
			cfg := fmt.Sprintf(`workflows:
  custom:
    plan:
      steps:
      - run: %s
    apply:
      steps:
      - run: %s`, c.in, c.in)
			Ok(t, os.WriteFile(v2Path, []byte("version: 2\n"+cfg), 0600))
			Ok(t, os.WriteFile(v3Path, []byte("version: 3\n"+cfg), 0600))

			p := &config.ParserValidator{}
			globalCfgArgs := valid.GlobalCfgArgs{
				AllowAllRepoSettings: true,
			}
			v2Cfg, err := p.ParseRepoCfg(v2Dir, valid.NewGlobalCfgFromArgs(globalCfgArgs), "", "")
			if c.expV2Err != "" {
				ErrEquals(t, c.expV2Err, err)
			} else {
				Ok(t, err)
				Equals(t, c.expV2, v2Cfg.Workflows["custom"].Plan.Steps[0].RunCommand)
				Equals(t, c.expV2, v2Cfg.Workflows["custom"].Apply.Steps[0].RunCommand)
			}
			globalCfgArgs = valid.GlobalCfgArgs{
				AllowAllRepoSettings: true,
			}
			v3Cfg, err := p.ParseRepoCfg(v3Dir, valid.NewGlobalCfgFromArgs(globalCfgArgs), "", "")
			Ok(t, err)
			Equals(t, c.in, v3Cfg.Workflows["custom"].Plan.Steps[0].RunCommand)
			Equals(t, c.in, v3Cfg.Workflows["custom"].Apply.Steps[0].RunCommand)
		})
	}
}

// String is a helper routine that allocates a new string value
// to store v and returns a pointer to it.
func String(v string) *string { return &v }

// Bool is a helper routine that allocates a new bool value
// to store v and returns a pointer to it.
func Bool(v bool) *bool { return &v }

func defaultWorkflow(name string) valid.Workflow {
	return valid.Workflow{
		Name:        name,
		Apply:       valid.DefaultApplyStage,
		Plan:        valid.DefaultPlanStage,
		PolicyCheck: valid.DefaultPolicyCheckStage,
		Import:      valid.DefaultImportStage,
		Output:      valid.DefaultOutputStage,
		StateList:   valid.DefaultStateListStage,
		StateShow:   valid.DefaultStateShowStage,
		StateRm:     valid.DefaultStateRmStage,
	}
}

// Test that ContainsGlobPattern correctly identifies glob patterns.
func TestContainsGlobPattern(t *testing.T) {
	cases := []struct {
		input    string
		expected bool
	}{
		{".", false},
		{"dir/subdir", false},
		{"dir-name", false},
		{"dir_name", false},
		{"*", true},
		{"**", true},
		{"dir/*", true},
		{"dir/**", true},
		{"**/subdir", true},
		{"dir/*/subdir", true},
		{"dir/**/subdir", true},
		{"?", true},
		{"dir/?", true},
		{"[abc]", true},
		{"dir/[abc]", true},
		{"modules/*/", true},
		{"environments/**/terraform", true},
	}

	for _, c := range cases {
		t.Run(c.input, func(t *testing.T) {
			result := raw.ContainsGlobPattern(c.input)
			Equals(t, c.expected, result)
		})
	}
}

// Test that ValidateGlobPattern correctly validates glob patterns.
func TestValidateGlobPattern(t *testing.T) {
	cases := []struct {
		input  string
		expErr bool
	}{
		{"*", false},
		{"**", false},
		{"dir/*", false},
		{"dir/**", false},
		{"**/subdir", false},
		{"dir/*/subdir", false},
		{"dir/**/subdir", false},
		{"?", false},
		{"[abc]", false},
		{"[a-z]", false},
		{"modules/*/", false},
		{"environments/**/terraform", false},
		// Invalid patterns
		{"[", true},
		{"[abc", true},
	}

	for _, c := range cases {
		t.Run(c.input, func(t *testing.T) {
			err := raw.ValidateGlobPattern(c.input)
			if c.expErr {
				Assert(t, err != nil, "expected error for pattern %q", c.input)
			} else {
				Ok(t, err)
			}
		})
	}
}

// Test glob pattern expansion in ParseRepoCfg.
func TestParseRepoCfg_GlobExpansion(t *testing.T) {
	// Create a temp directory with the following structure:
	// repo/
	//   atlantis.yaml
	//   modules/
	//     module-a/
	//       main.tf
	//     module-b/
	//       main.tf
	//     module-c/          (no .tf files - should be excluded)
	//       readme.md
	//   environments/
	//     dev/
	//       main.tf
	//     prod/
	//       main.tf

	tmpDir := t.TempDir()

	// Create directory structure
	dirs := []string{
		"modules/module-a",
		"modules/module-b",
		"modules/module-c",
		"environments/dev",
		"environments/prod",
	}
	for _, dir := range dirs {
		err := os.MkdirAll(filepath.Join(tmpDir, dir), 0755)
		Ok(t, err)
	}

	// Create .tf files in terraform directories
	tfDirs := []string{
		"modules/module-a",
		"modules/module-b",
		"environments/dev",
		"environments/prod",
	}
	for _, dir := range tfDirs {
		err := os.WriteFile(filepath.Join(tmpDir, dir, "main.tf"), []byte("# terraform"), 0600)
		Ok(t, err)
	}

	// Create non-tf file in module-c
	err := os.WriteFile(filepath.Join(tmpDir, "modules/module-c/readme.md"), []byte("# readme"), 0600)
	Ok(t, err)

	cases := []struct {
		description string
		input       string
		expDirs     []string // Expected project directories after expansion
		expErr      string
	}{
		{
			description: "single glob pattern",
			input: `
version: 3
projects:
- dir: "modules/*"
`,
			expDirs: []string{"modules/module-a", "modules/module-b"},
		},
		{
			description: "double star glob pattern",
			input: `
version: 3
projects:
- dir: "environments/**"
`,
			expDirs: []string{"environments/dev", "environments/prod"},
		},
		{
			description: "mixed glob and non-glob projects",
			input: `
version: 3
projects:
- dir: "."
- dir: "modules/*"
`,
			expDirs: []string{".", "modules/module-a", "modules/module-b"},
		},
		{
			description: "glob with workflow preserved",
			input: `
version: 3
projects:
- dir: "modules/*"
  workspace: staging
  apply_requirements: [approved]
workflows:
  default: ~
`,
			expDirs: []string{"modules/module-a", "modules/module-b"},
		},
		{
			description: "no glob - backward compatibility",
			input: `
version: 3
projects:
- dir: "modules/module-a"
`,
			expDirs: []string{"modules/module-a"},
		},
		{
			description: "invalid glob pattern",
			input: `
version: 3
projects:
- dir: "[invalid"
`,
			expErr: "syntax error in pattern",
		},
	}

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			err := os.WriteFile(filepath.Join(tmpDir, "atlantis.yaml"), []byte(c.input), 0600)
			Ok(t, err)

			r := config.ParserValidator{}
			cfg, err := r.ParseRepoCfg(tmpDir, globalCfg, "", "")
			if c.expErr != "" {
				Assert(t, err != nil, "expected error")
				Assert(t, strings.Contains(err.Error(), c.expErr), "error %q should contain %q", err.Error(), c.expErr)
				return
			}
			Ok(t, err)

			// Extract directories from the parsed config
			var actualDirs []string
			for _, p := range cfg.Projects {
				actualDirs = append(actualDirs, p.Dir)
			}

			// Sort both slices for comparison
			Equals(t, len(c.expDirs), len(actualDirs))
			for _, expDir := range c.expDirs {
				found := slices.Contains(actualDirs, expDir)
				Assert(t, found, "expected dir %q not found in actual dirs %v", expDir, actualDirs)
			}
		})
	}
}

// Test that glob expansion preserves project settings.
func TestParseRepoCfg_GlobExpansionPreservesSettings(t *testing.T) {
	tmpDir := t.TempDir()

	// Create directory structure
	dirs := []string{"modules/mod-a", "modules/mod-b"}
	for _, dir := range dirs {
		err := os.MkdirAll(filepath.Join(tmpDir, dir), 0755)
		Ok(t, err)
		err = os.WriteFile(filepath.Join(tmpDir, dir, "main.tf"), []byte("# tf"), 0600)
		Ok(t, err)
	}

	input := `
version: 3
projects:
- dir: "modules/*"
  workspace: staging
  terraform_version: v1.0.0
  apply_requirements: [approved, mergeable]
  autoplan:
    enabled: false
    when_modified: ["*.tf"]
`
	err := os.WriteFile(filepath.Join(tmpDir, "atlantis.yaml"), []byte(input), 0600)
	Ok(t, err)

	r := config.ParserValidator{}
	cfg, err := r.ParseRepoCfg(tmpDir, globalCfg, "", "")
	Ok(t, err)

	// Verify we got 2 projects
	Equals(t, 2, len(cfg.Projects))

	// Verify each project has the correct settings
	for _, p := range cfg.Projects {
		Equals(t, "staging", p.Workspace)
		Assert(t, p.TerraformVersion != nil, "TerraformVersion should not be nil")
		Equals(t, "1.0.0", p.TerraformVersion.String())
		Equals(t, []string{"approved", "mergeable"}, p.ApplyRequirements)
		Equals(t, false, p.Autoplan.Enabled)
		Equals(t, []string{"*.tf"}, p.Autoplan.WhenModified)
	}
}

// Test that glob expansion does not copy project names.
func TestParseRepoCfg_GlobExpansionNoNameCopy(t *testing.T) {
	tmpDir := t.TempDir()

	// Create directory structure
	dirs := []string{"modules/mod-a", "modules/mod-b"}
	for _, dir := range dirs {
		err := os.MkdirAll(filepath.Join(tmpDir, dir), 0755)
		Ok(t, err)
		err = os.WriteFile(filepath.Join(tmpDir, dir, "main.tf"), []byte("# tf"), 0600)
		Ok(t, err)
	}

	input := `
version: 3
projects:
- name: my-project
  dir: "modules/*"
`
	err := os.WriteFile(filepath.Join(tmpDir, "atlantis.yaml"), []byte(input), 0600)
	Ok(t, err)

	r := config.ParserValidator{}
	cfg, err := r.ParseRepoCfg(tmpDir, globalCfg, "", "")
	Ok(t, err)

	// Verify we got 2 projects and none have names (since name is not copied for expanded projects)
	Equals(t, 2, len(cfg.Projects))
	for _, p := range cfg.Projects {
		Assert(t, p.Name == nil, "expanded projects should not have names")
	}
}

// A later matching repo block that omits apply_requirements must inherit the
// requirements from an earlier block rather than override them, even with
// policy checks enabled (which would otherwise inject a policies_passed-only
// slice into the omitted requirement).
func TestParseGlobalCfg_InheritReqsAcrossMatchingRepos(t *testing.T) {
	input := `repos:
- id: /.*/
  apply_requirements: [approved, mergeable]
- id: github.com/owner/repo
  allow_custom_workflows: true
`
	tmp := t.TempDir()
	path := filepath.Join(tmp, "conf.yaml")
	Ok(t, os.WriteFile(path, []byte(input), 0600))

	global, err := (&config.ParserValidator{}).ParseGlobalCfg(path,
		valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{PolicyCheckEnabled: true}))
	Ok(t, err)

	merged := global.MergeProjectCfg(logging.NewNoopLogger(t), "github.com/owner/repo",
		valid.Project{Dir: ".", Workspace: "default"}, valid.RepoCfg{})
	Equals(t, []string{"approved", "mergeable", "policies_passed"}, merged.ApplyRequirements)
}

// A later matching repo block that explicitly sets an empty apply_requirements
// must override (clear) inherited requirements rather than inherit them. The
// non-nil empty list must be preserved (not collapsed to nil) for this to work.
func TestParseGlobalCfg_ExplicitEmptyReqsOverride(t *testing.T) {
	input := `repos:
- id: /.*/
  apply_requirements: [approved, mergeable]
- id: github.com/owner/repo
  apply_requirements: []
`
	tmp := t.TempDir()
	path := filepath.Join(tmp, "conf.yaml")
	Ok(t, os.WriteFile(path, []byte(input), 0600))

	global, err := (&config.ParserValidator{}).ParseGlobalCfg(path,
		valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{PolicyCheckEnabled: false}))
	Ok(t, err)

	merged := global.MergeProjectCfg(logging.NewNoopLogger(t), "github.com/owner/repo",
		valid.Project{Dir: ".", Workspace: "default"}, valid.RepoCfg{})
	Equals(t, []string{}, merged.ApplyRequirements)
}
