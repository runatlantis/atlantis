// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package events_test

import (
	"sort"
	"testing"

	. "github.com/petergtz/pegomock/v4"
	"github.com/runatlantis/atlantis/server/core/config"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/runtime"
	tfclientmocks "github.com/runatlantis/atlantis/server/core/terraform/tfclient/mocks"
	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/mocks"
	"github.com/runatlantis/atlantis/server/events/models"
	vcsmocks "github.com/runatlantis/atlantis/server/events/vcs/mocks"
	"github.com/runatlantis/atlantis/server/logging"
	"github.com/runatlantis/atlantis/server/metrics/metricstest"
	. "github.com/runatlantis/atlantis/testing"
)

type staticUnitFinder []terragrunt.Unit

func (s staticUnitFinder) FindUnits(logging.SimpleLogging, string) ([]terragrunt.Unit, error) {
	return s, nil
}

// With --enable-terragrunt, autoplan plans the units that read a modified
// shared file, through the normal autodiscover path.
func TestDefaultProjectCommandBuilder_BuildAutoplanCommands_Terragrunt(t *testing.T) {
	dirStructure := map[string]any{
		"root.hcl": nil,
		"common": map[string]any{
			"app.hcl": nil,
		},
		"live": map[string]any{
			"app":   map[string]any{"terragrunt.hcl": nil},
			"db":    map[string]any{"terragrunt.hcl": nil},
			"plain": map[string]any{"main.tf": nil},
		},
	}
	units := staticUnitFinder{
		{Type: "unit", Path: "live/app", Reading: []string{"common/app.hcl", "root.hcl"}},
		{Type: "unit", Path: "live/db", Reading: []string{"root.hcl"}},
	}
	cases := []struct {
		description string
		finder      events.TerragruntUnitFinder
		modified    []string
		exp         []string
	}{
		{description: "shared root file plans every unit", finder: units, modified: []string{"root.hcl"}, exp: []string{"live/app", "live/db"}},
		{description: "included file plans its units", finder: units, modified: []string{"common/app.hcl"}, exp: []string{"live/app"}},
		{description: "unit's own file", finder: units, modified: []string{"live/db/terragrunt.hcl"}, exp: []string{"live/db"}},
		{description: "plain stack unaffected", finder: units, modified: []string{"live/plain/main.tf"}, exp: []string{"live/plain"}},
		{description: "terragrunt disabled", finder: nil, modified: []string{"root.hcl"}, exp: nil},
	}

	logger := logging.NewNoopLogger(t)
	scope := metricstest.NewLoggingScope(t, logger, "atlantis")
	userConfig := defaultUserConfig

	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			RegisterMockTestingT(t)
			tmpDir := DirStructure(t, dirStructure)
			workingDir := mocks.NewMockWorkingDir()
			When(workingDir.Clone(Any[logging.SimpleLogging](), Any[models.Repo](), Any[models.PullRequest](),
				Any[string]())).ThenReturn(tmpDir, nil)
			vcsClient := vcsmocks.NewMockClient()
			When(vcsClient.GetModifiedFiles(Any[logging.SimpleLogging](), Any[models.Repo](),
				Any[models.PullRequest]())).ThenReturn(c.modified, nil)

			builder := events.NewProjectCommandBuilder(
				false,
				&config.ParserValidator{},
				&events.DefaultProjectFinder{},
				vcsClient,
				workingDir,
				events.NewDefaultWorkingDirLocker(),
				valid.NewGlobalCfgFromArgs(valid.GlobalCfgArgs{}),
				&events.DefaultPendingPlanFinder{},
				&events.CommentParser{ExecutableName: "atlantis"},
				userConfig.SkipCloneNoChanges,
				userConfig.EnableRegExpCmd,
				userConfig.EnableAutoMerge,
				userConfig.EnableParallelPlan,
				userConfig.EnableParallelApply,
				userConfig.AutoDetectModuleFiles,
				userConfig.AutoplanFileList,
				userConfig.RestrictFileList,
				userConfig.DefaultTFDistribution,
				userConfig.SilenceNoProjects,
				userConfig.IncludeGitUntrackedFiles,
				userConfig.AutoDiscoverMode,
				scope,
				tfclientmocks.NewMockClient(), &runtime.LocalPlanStore{},
			)
			builder.TerragruntUnitFinder = c.finder

			ctxs, err := builder.BuildAutoplanCommands(&command.Context{
				PullRequestStatus: models.PullReqStatus{
					MergeableStatus: models.MergeableStatus{IsMergeable: true},
				},
				Log:   logger,
				Scope: scope,
			})
			Ok(t, err)
			var dirs []string
			for _, ctx := range ctxs {
				dirs = append(dirs, ctx.RepoRelDir)
			}
			sort.Strings(dirs)
			Equals(t, c.exp, dirs)
		})
	}
}
