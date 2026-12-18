// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"errors"
	"testing"

	"github.com/runatlantis/atlantis/server"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserConfig_ToAllowCommandNames(t *testing.T) {
	tests := []struct {
		name          string
		allowCommands string
		want          []command.Name
		wantErr       string
	}{
		{
			name:          "full commands can be parsed by comma",
			allowCommands: "apply,plan,cancel,unlock,policy_check,approve_policies,version,import,state",
			want: []command.Name{
				command.Apply, command.Plan, command.Cancel, command.Unlock, command.PolicyCheck, command.ApprovePolicies, command.Version, command.Import, command.State,
			},
		},
		{
			name:          "all",
			allowCommands: "all",
			want: []command.Name{
				command.Version, command.Plan, command.Apply, command.Cancel, command.Unlock, command.ApprovePolicies, command.Import, command.State,
			},
		},
		{
			name:          "all with others returns same with all result",
			allowCommands: "all,plan",
			want: []command.Name{
				command.Version, command.Plan, command.Apply, command.Cancel, command.Unlock, command.ApprovePolicies, command.Import, command.State,
			},
		},
		{
			name:          "all with explicit inspection",
			allowCommands: "all,output,state_show",
			want: []command.Name{
				command.Version, command.Plan, command.Apply, command.Cancel, command.Unlock, command.ApprovePolicies, command.Import, command.State, command.Output, command.StateShow,
			},
		},
		{
			name:          "empty",
			allowCommands: "",
			want:          nil,
		},
		{
			name:          "invalid command",
			allowCommands: "plan,all,invalid",
			wantErr:       "unknown command name: invalid",
		},
		{
			name:          "invalid command",
			allowCommands: "invalid,plan,all",
			wantErr:       "unknown command name: invalid",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := server.UserConfig{
				AllowCommands: tt.allowCommands,
			}
			got, err := u.ToAllowCommandNames()
			if err != nil {
				require.ErrorContains(t, err, tt.wantErr, "ToAllowCommandNames()")
			}
			assert.Equalf(t, tt.want, got, "ToAllowCommandNames()")
		})
	}
}

func TestUserConfig_ToBlockedExtraArgs(t *testing.T) {
	tests := []struct {
		name             string
		blockedExtraArgs string
		want             []string
	}{
		{
			name:             "empty adds nothing to the always-blocked defaults",
			blockedExtraArgs: "",
			want:             nil,
		},
		{
			name:             "single flag",
			blockedExtraArgs: "-chdir",
			want:             []string{"-chdir"},
		},
		{
			name:             "multiple flags comma-separated",
			blockedExtraArgs: "-chdir,--chdir,-plugin-dir,--plugin-dir",
			want:             []string{"-chdir", "--chdir", "-plugin-dir", "--plugin-dir"},
		},
		{
			name:             "custom flags are returned as given",
			blockedExtraArgs: "-no-color,--no-color",
			want:             []string{"-no-color", "--no-color"},
		},
		{
			name:             "whitespace around flags is trimmed",
			blockedExtraArgs: " -chdir , --chdir ",
			want:             []string{"-chdir", "--chdir"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := server.UserConfig{
				BlockedExtraArgs: tt.blockedExtraArgs,
			}
			got := u.ToBlockedExtraArgs()
			assert.Equalf(t, tt.want, got, "ToBlockedExtraArgs()")
		})
	}
}

func TestUserConfig_ToWebhookHttpHeaders(t *testing.T) {
	tcs := []struct {
		name  string
		given string
		want  map[string][]string
		err   error
	}{
		{
			name:  "empty",
			given: "",
			want:  nil,
		},
		{
			name:  "happy path",
			given: `{"Authorization":"Bearer some-token","X-Custom-Header":["value1","value2"]}`,
			want: map[string][]string{
				"Authorization":   {"Bearer some-token"},
				"X-Custom-Header": {"value1", "value2"},
			},
		},
		{
			name:  "invalid json",
			given: `{"X-Custom-Header":true}`,
			err:   errors.New("expected string or array, got bool"),
		},
		{
			name:  "invalid json array element",
			given: `{"X-Custom-Header":[1, 2]}`,
			err:   errors.New("expected string array element, got float64"),
		},
	}
	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			u := server.UserConfig{
				WebhookHttpHeaders: tc.given,
			}
			got, err := u.ToWebhookHttpHeaders()
			Equals(t, tc.want, got)
			Equals(t, tc.err, err)
		})
	}
}

func TestUserConfig_ToLogLevel(t *testing.T) {
	cases := []struct {
		userLvl string
		expLvl  logging.LogLevel
	}{
		{
			"debug",
			logging.Debug,
		},
		{
			"info",
			logging.Info,
		},
		{
			"warn",
			logging.Warn,
		},
		{
			"error",
			logging.Error,
		},
		{
			"unknown",
			logging.Info,
		},
	}

	for _, c := range cases {
		t.Run(c.userLvl, func(t *testing.T) {
			u := server.UserConfig{
				LogLevel: c.userLvl,
			}
			Equals(t, c.expLvl, u.ToLogLevel())
		})
	}
}

func TestUserConfig_ValidateTerragrunt(t *testing.T) {
	cases := []struct {
		name    string
		cfg     server.UserConfig
		wantErr string
	}{
		{name: "disabled", cfg: server.UserConfig{}},
		{name: "enabled, binary from PATH", cfg: server.UserConfig{EnableTerragrunt: true}},
		{name: "pinned version", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntVersion: "1.2.2", TerragruntDownloadURL: "https://mirror.example.com/terragrunt"}},
		{name: "version without enable", cfg: server.UserConfig{TerragruntVersion: "1.2.2"}, wantErr: "--terragrunt-version requires --enable-terragrunt"},
		{name: "invalid version", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntVersion: "latest"}, wantErr: `invalid --terragrunt-version "latest"`},
		{name: "download url without scheme", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntDownloadURL: "mirror.example.com"}, wantErr: "must be an http or https URL"},
		{name: "mirror token", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntDownloadURL: "https://mirror.example.com/terragrunt", TerragruntDownloadToken: "t"}},
		{name: "mirror basic auth", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntDownloadURL: "https://mirror.example.com/terragrunt", TerragruntDownloadUsername: "u", TerragruntDownloadPassword: "p"}},
		{name: "credentials without mirror", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntDownloadToken: "t"}, wantErr: "a custom --terragrunt-download-url is required"},
		{name: "credentials for the public host", cfg: server.UserConfig{EnableTerragrunt: true, TerragruntDownloadURL: "https://GitHub.com./gruntwork-io/terragrunt/releases/download", TerragruntDownloadUsername: "u"}, wantErr: "a custom --terragrunt-download-url is required"},
		{name: "credentials without enable", cfg: server.UserConfig{TerragruntDownloadURL: "https://mirror.example.com", TerragruntDownloadPassword: "p"}, wantErr: "terragrunt mirror credentials require --enable-terragrunt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.cfg.ValidateTerragrunt()
			if c.wantErr == "" {
				Ok(t, err)
				return
			}
			ErrContains(t, c.wantErr, err)
		})
	}
}
