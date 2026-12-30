// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package events_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	. "github.com/runatlantis/atlantis/testing"
	"github.com/stretchr/testify/assert"
)

var commentParser = events.CommentParser{
	GithubUser:       "github-user",
	GitlabUser:       "gitlab-user",
	GiteaUser:        "gitea-user",
	ExecutableName:   "atlantis",
	AllowCommands:    command.AllCommentCommands,
	BlockedExtraArgs: nil,
}

func TestNewCommentParser(t *testing.T) {
	type args struct {
		githubUser      string
		gitlabUser      string
		giteaUser       string
		bitbucketUser   string
		azureDevopsUser string
		executableName  string
		allowCommands   []command.Name
	}
	tests := []struct {
		name string
		args args
		want *events.CommentParser
	}{
		{
			name: "duplicate allow commands filtered",
			args: args{
				allowCommands: []command.Name{command.Plan, command.Plan, command.Plan},
			},
			want: &events.CommentParser{
				AllowCommands:    []command.Name{command.Plan},
				BlockedExtraArgs: nil,
			},
		},
		{
			name: "comment un-available commands filtered",
			args: args{
				// PolicyCheck and Autoplan cannot be used on comment command, so filtered
				allowCommands: []command.Name{command.Plan, command.Apply, command.Unlock, command.PolicyCheck, command.ApprovePolicies, command.Autoplan, command.Version, command.Import},
			},
			want: &events.CommentParser{
				AllowCommands:    []command.Name{command.Version, command.Plan, command.Apply, command.Unlock, command.ApprovePolicies, command.Import},
				BlockedExtraArgs: nil,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, events.NewCommentParser(tt.args.githubUser, tt.args.gitlabUser, tt.args.giteaUser, tt.args.bitbucketUser, tt.args.azureDevopsUser, tt.args.executableName, tt.args.allowCommands, nil), "NewCommentParser(%v, %v, %v, %v, %v, %v, %v)", tt.args.githubUser, tt.args.gitlabUser, tt.args.giteaUser, tt.args.bitbucketUser, tt.args.azureDevopsUser, tt.args.executableName, tt.args.allowCommands)
		})
	}
}

func TestParse_Ignored(t *testing.T) {
	ignoreComments := []string{
		"",
		"a",
		"abc",
		"atlantis plan\nbut with newlines",
		"terraform plan\nbut with newlines",
		"This shouldn't error, but it does.",
		"<!-- linear:isThreadRoot -->",
		"atlantis plan\nbut with newlines\n<!-- linear:isThreadRoot -->",
	}
	for _, c := range ignoreComments {
		r := commentParser.Parse(c, models.Github)
		Assert(t, r.Ignore, "expected Ignore to be true for comment %q", c)
	}
}

func TestParse_HTMLCommentTrailers(t *testing.T) {
	cases := []struct {
		name    string
		comment string
	}{
		{
			name:    "trailer appended by a third-party VCS client",
			comment: "atlantis plan\n<!-- linear:isThreadRoot -->",
		},
		{
			name:    "leading html comment",
			comment: "<!-- linear:isThreadRoot -->\natlantis plan",
		},
		{
			name:    "multi-line html comment",
			comment: "atlantis plan\n<!-- linear:isThreadRoot\n  more metadata\n-->",
		},
		{
			name:    "several html comments",
			comment: "<!-- one -->\natlantis plan\n<!-- two -->",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := commentParser.Parse(c.comment, models.Github)
			Assert(t, !r.Ignore, "expected comment %q not to be ignored", c.comment)
			Equals(t, "", r.CommentResponse)
			Equals(t, command.Plan, r.Command.Name)
		})
	}
}

func TestParse_ExecutableName(t *testing.T) {
	cases := []struct {
		user      string
		expIgnore bool
	}{
		{"custom-executable-name", false},
		{"run", false},
		{"@github-user", false},
		{"github-user", true},
		{"atlantis", true},
	}
	for _, c := range cases {
		t.Run(c.user, func(t *testing.T) {
			var commentParser = events.CommentParser{
				GithubUser:     "github-user",
				ExecutableName: "custom-executable-name",
			}
			comment := fmt.Sprintf("%s help", c.user)
			r := commentParser.Parse(comment, models.Github)
			Assert(t, r.Ignore == c.expIgnore, "expected Ignore %q, but got %q", c.expIgnore, r.Ignore)
		})
	}
}

func TestParse_HelpResponse(t *testing.T) {
	allowCommandsCases := [][]command.Name{
		command.AllCommentCommands,
		{}, // empty case
	}
	helpComments := []string{
		"run",
		"atlantis",
		"@github-user",
		"atlantis help",
		"atlantis --help",
		"atlantis -h",
		"atlantis help something else",
		"atlantis help plan",
	}
	for _, allowCommandCase := range allowCommandsCases {
		for _, c := range helpComments {
			t.Run(fmt.Sprintf("%s with allow commands %v", c, allowCommandCase), func(t *testing.T) {
				commentParser := events.CommentParser{
					GithubUser:     "github-user",
					ExecutableName: "atlantis",
					AllowCommands:  allowCommandCase,
				}
				r := commentParser.Parse(c, models.Github)
				Equals(t, commentParser.HelpComment(), r.CommentResponse)
			})
		}
	}
}

func TestParse_TrimCommandString(t *testing.T) {
	t.Log("commands should be trimmed of whitespace and backtick (helps with Gitlab copy/paste issues)")
	allowCommandsCases := [][]command.Name{
		command.AllCommentCommands,
		{}, // empty case
	}
	helpComments := []string{
		"`atlantis help`",
		"`  atlantis help  `",
		"`atlantis help`  ",
		"  `atlantis help",
	}
	for _, allowCommandCase := range allowCommandsCases {
		for _, c := range helpComments {
			t.Run(fmt.Sprintf("%s with allow commands %v", c, allowCommandCase), func(t *testing.T) {
				commentParser := events.CommentParser{
					GithubUser:     "github-user",
					ExecutableName: "atlantis",
					AllowCommands:  allowCommandCase,
				}
				r := commentParser.Parse(c, models.Github)
				Equals(t, commentParser.HelpComment(), r.CommentResponse)
			})
		}
	}
}

func TestParse_UnusedArguments(t *testing.T) {
	t.Log("if there are unused flags we return an error")
	cases := []struct {
		Command command.Name
		Args    string
		Unused  string
	}{
		{
			command.Plan,
			"-d . arg",
			"arg",
		},
		{
			command.Plan,
			"arg -d .",
			"arg",
		},
		{
			command.Plan,
			"arg",
			"arg",
		},
		{
			command.Plan,
			"arg arg2",
			"arg arg2",
		},
		{
			command.Plan,
			"-d . arg -w kjj arg2",
			"arg arg2",
		},
		{
			command.Apply,
			"-d . arg",
			"arg",
		},
		{
			command.Apply,
			"arg arg2",
			"arg arg2",
		},
		{
			command.Apply,
			"arg arg2 -- useful",
			"arg arg2",
		},
		{
			command.Apply,
			"arg arg2 --",
			"arg arg2",
		},
		{
			command.ApprovePolicies,
			"arg arg2 arg3 --",
			"arg arg2 arg3",
		},
		{
			command.Import,
			"arg --",
			"arg",
		},
		{
			command.Import,
			"arg1 arg2 arg3 --",
			"arg1 arg2 arg3",
		},
	}
	for _, c := range cases {
		comment := fmt.Sprintf("atlantis %s %s", c.Command.String(), c.Args)
		t.Run(comment, func(t *testing.T) {
			r := commentParser.Parse(comment, models.Github)
			assert.Nil(t, r.Command)
			assert.False(t, r.Ignore)

			// Errors must include the same flag usage as --help, without its trailing blank line.
			help := commentParser.Parse(fmt.Sprintf("atlantis %s --help", c.Command.String()), models.Github)
			usage := strings.TrimSuffix(strings.TrimPrefix(help.CommentResponse, "```\n"), "\n```")
			assert.Contains(t, usage, fmt.Sprintf("Usage of %s:\n", c.Command.DefaultUsage()))
			for _, flag := range []string{"--dir", "--project", "--verbose", "--workspace"} {
				assert.Contains(t, usage, flag)
			}
			switch c.Command {
			case command.Apply:
				assert.Contains(t, usage, "--auto-merge-disabled")
				assert.Contains(t, usage, "--auto-merge-method")
			case command.ApprovePolicies:
				assert.Contains(t, usage, "--clear-policy-approval")
				assert.Contains(t, usage, "--policy-set")
			}
			Equals(t, fmt.Sprintf("```\nError: unknown argument(s) – %s.\n%s```", c.Unused, usage), r.CommentResponse)
		})
	}
}

func TestParse_UnknownShorthandFlag(t *testing.T) {
	comment := "atlantis unlock -d ."
	r := commentParser.Parse(comment, models.Github)

	Equals(t, UnlockUsage, r.CommentResponse)
}

func TestParse_DidYouMeanAtlantis(t *testing.T) {
	t.Log("given a comment that should result in a 'did you mean atlantis'" +
		"response, should set CommentParseResult.CommentResult")
	comments := []string{
		"terraform",
		"terraform help",
		"terraform --help",
		"terraform -h",
		"terraform plan",
		"terraform apply",
		"terraform plan -w workspace -d . -- test",
	}
	for _, c := range comments {
		r := commentParser.Parse(c, models.Github)
		Assert(t, r.CommentResponse == fmt.Sprintf(events.DidYouMeanAtlantisComment, "atlantis", "terraform"),
			"For comment %q expected CommentResponse==%q but got %q", c, events.DidYouMeanAtlantisComment, r.CommentResponse)
	}
}

func TestParse_NoMisspellWarningForCustomExecutableName(t *testing.T) {
	t.Log("given a custom (non-default) ExecutableName, misspell-based 'did you mean'" +
		" should not fire even when a comment is Levenshtein-close to it, since operators" +
		" running multiple Atlantis servers against one repo would otherwise see spurious replies")
	cp := events.CommentParser{
		GithubUser:     "github-user",
		ExecutableName: "atlantis-sec",
	}
	// "atlantis-dev" is Levenshtein distance 2 from "atlantis-sec".
	r := cp.Parse("atlantis-dev unlock", models.Github)
	Assert(t, r.CommentResponse == "",
		"expected no did-you-mean CommentResponse, got %q", r.CommentResponse)
}

func TestParse_InvalidCommand(t *testing.T) {
	t.Log("given a comment with an invalid atlantis command, should return " +
		"a warning.")
	comments := []string{
		"atlantis paln",
		"atlantis appely apply",
	}
	cp := events.NewCommentParser(
		"github-user",
		"gitlab-user",
		"gitea-user",
		"bitbucket-user",
		"azure-devops-user",
		"atlantis",
		[]command.Name{
			command.Version,
			command.Unlock,
			command.Apply,
			command.Plan,
			command.Apply, // duplicate command is filtered
		},
		nil,
	)
	for _, c := range comments {
		r := cp.Parse(c, models.Github)
		exp := fmt.Sprintf("```\nError: unknown command %q.\nRun 'atlantis --help' for usage.\nAvailable commands(--allow-commands): version, plan, apply, unlock\n```", strings.Fields(c)[1])
		Equals(t, exp, r.CommentResponse)
	}
}

func TestParse_SubcommandUsage(t *testing.T) {
	t.Log("given a comment asking for the usage of a subcommand should " +
		"return help")
	tests := []struct {
		input    string
		expUsage string
	}{
		{"atlantis plan -h", "plan"},
		{"atlantis plan --help", "plan"},
		{"atlantis apply -h", "apply"},
		{"atlantis apply --help", "apply"},
		{"atlantis approve_policies -h", "approve_policies"},
		{"atlantis approve_policies --help", "approve_policies"},
		{"atlantis import -h", "import ADDRESS ID"},
		{"atlantis import --help", "import ADDRESS ID"},
		{"atlantis state -h", "state [rm ADDRESS... | list [ADDRESS...] | show ADDRESS]"},
		{"atlantis state --help", "state [rm ADDRESS... | list [ADDRESS...] | show ADDRESS]"},
	}
	for _, c := range tests {
		r := commentParser.Parse(c.input, models.Github)
		exp := "Usage of " + c.expUsage
		Assert(t, strings.Contains(r.CommentResponse, exp),
			"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
		Assert(t, !strings.Contains(r.CommentResponse, "Error:"),
			"For comment %q expected CommentResponse %q to not contain %q", c, r.CommentResponse, "Error: ")
	}
}

func TestParse_InvalidFlags(t *testing.T) {
	t.Log("given a comment with a valid atlantis command but invalid" +
		" flags, should return a warning and the proper usage")
	cases := []struct {
		comment string
		exp     string
	}{
		{
			"atlantis plan -e",
			"Error: unknown shorthand flag: 'e' in -e",
		},
		{
			"atlantis plan --abc",
			"Error: unknown flag: --abc",
		},
		{
			"atlantis apply -e",
			"Error: unknown shorthand flag: 'e' in -e",
		},
		{
			"atlantis apply --abc",
			"Error: unknown flag: --abc",
		},
		{
			"atlantis import --abc",
			"Error: unknown flag: --abc",
		},
		{
			"atlantis state rm --abc",
			"Error: unknown flag: --abc",
		},
	}
	for _, c := range cases {
		r := commentParser.Parse(c.comment, models.Github)
		Assert(t, strings.Contains(r.CommentResponse, c.exp),
			"For comment %q expected CommentResponse %q to contain %q", c.comment, r.CommentResponse, c.exp)
		Assert(t, strings.Contains(r.CommentResponse, "Usage of "),
			"For comment %q expected CommentResponse %q to contain %q", c.comment, r.CommentResponse, "Usage of ")
	}
}

func TestParse_RelativeDirPath(t *testing.T) {
	t.Log("if -d is used with a relative path, should return an error")
	comments := []string{
		"atlantis plan -d ..",
		"atlantis apply -d ..",
		"atlantis import -d .. address id",
		"atlantis state -d .. rm address",
		// These won't return an error because we prepend with . when parsing.
		//"atlantis plan -d /..",
		//"atlantis apply -d /..",
		//"atlantis import -d /.. address id",
		//"atlantis state rm -d /.. address",
		"atlantis plan -d ./..",
		"atlantis apply -d ./..",
		"atlantis import -d ./.. address id",
		"atlantis state -d ./.. rm address",
		"atlantis plan -d a/b/../../..",
		"atlantis apply -d a/../..",
		"atlantis import -d a/../.. address id",
		"atlantis state -d a/../.. rm address id",
	}
	for _, c := range comments {
		r := commentParser.Parse(c, models.Github)
		exp := "Error: using a relative path"
		Assert(t, strings.Contains(r.CommentResponse, exp),
			"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
	}
}

func TestParse_GlobPatternDir(t *testing.T) {
	t.Log("if -d is used with a glob pattern, it should be preserved correctly")
	cases := []struct {
		comment     string
		expectedDir string
	}{
		{"atlantis plan -d modules/*", "modules/*"},
		{"atlantis plan -d modules/**", "modules/**"},
		{"atlantis plan -d environments/*/apps", "environments/*/apps"},
		{"atlantis plan -d 'env[0-9]/*'", "env[0-9]/*"},
		{"atlantis plan -d stacks/prod-?-*", "stacks/prod-?-*"},
		{"atlantis apply -d modules/**", "modules/**"},
		{"atlantis import -d modules/* address id", "modules/*"},
		{"atlantis state -d modules/* rm address", "modules/*"},
	}
	for _, c := range cases {
		t.Run(c.comment, func(t *testing.T) {
			r := commentParser.Parse(c.comment, models.Github)
			assert.Empty(t, r.CommentResponse, "Expected no error for comment %q", c.comment)
			assert.NotNil(t, r.Command, "Expected command to be parsed for comment %q", c.comment)
			assert.Equal(t, c.expectedDir, r.Command.RepoRelDir, "Expected dir %q but got %q for comment %q", c.expectedDir, r.Command.RepoRelDir, c.comment)
		})
	}
}

func TestParse_GlobPatternDirWithRelativePath(t *testing.T) {
	t.Log("if -d is used with a glob pattern containing '..', should return an error")
	comments := []string{
		"atlantis plan -d '../*'",
		"atlantis plan -d 'modules/../*'",
		"atlantis plan -d '../**'",
		"atlantis apply -d '../apps/*'",
		"atlantis import -d '../*' address id",
		"atlantis state -d '../*' rm address",
	}
	for _, c := range comments {
		t.Run(c, func(t *testing.T) {
			r := commentParser.Parse(c, models.Github)
			exp := "using '..' in glob pattern"
			assert.Contains(t, r.CommentResponse, exp,
				"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
		})
	}
}

func TestParse_InvalidGlobPattern(t *testing.T) {
	t.Log("if -d is used with an invalid glob pattern, should return an error")
	comments := []string{
		"atlantis plan -d 'modules/[invalid'",
		"atlantis apply -d 'apps/[unclosed'",
	}
	for _, c := range comments {
		t.Run(c, func(t *testing.T) {
			r := commentParser.Parse(c, models.Github)
			exp := "invalid glob pattern"
			assert.Contains(t, r.CommentResponse, exp,
				"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
		})
	}
}

func TestParse_ValidCommand(t *testing.T) {
	comments := []string{
		"atlantis plan\n",
		"atlantis plan\n\n",
		"atlantis plan\r\n",
		"atlantis plan\r\n\r\n",
		"\natlantis plan",
		"\r\natlantis plan",
		"\natlantis plan\n",
		"\r\natlantis plan\r\n",
		"atlantis plan",
		"Atlantis plan",
		"Atlantis Plan",
		"ATLANTIS PLAN",
	}
	for _, comment := range comments {
		t.Run(comment, func(t *testing.T) {
			r := commentParser.Parse(comment, models.Github)
			Equals(t, "", r.CommentResponse)
			Equals(t, &events.CommentCommand{
				RepoRelDir:  "",
				Flags:       nil,
				Name:        command.Plan,
				Verbose:     false,
				Workspace:   "",
				ProjectName: "",
			}, r.Command)
		})
	}
}

func TestParse_InvalidWorkspace(t *testing.T) {
	t.Log("if -w is used with '..' or '/', should return an error")
	comments := []string{
		"atlantis plan -w ..",
		"atlantis apply -w ..",
		"atlantis import -w .. address id",
		"atlantis import -w .. rm address",
		"atlantis plan -w /",
		"atlantis apply -w /",
		"atlantis import -w / address id",
		"atlantis state -w / rm address",
		"atlantis plan -w ..abc",
		"atlantis apply -w abc..",
		"atlantis import -w abc.. address id",
		"atlantis state -w abc.. rm address",
		"atlantis plan -w abc..abc",
		"atlantis apply -w ../../../etc/passwd",
		"atlantis import -w ../../../etc/passwd address id",
		"atlantis state -w ../../../etc/passwd rm address",
	}
	for _, c := range comments {
		r := commentParser.Parse(c, models.Github)
		exp := "Error: invalid workspace"
		Assert(t, strings.Contains(r.CommentResponse, exp),
			"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
	}
}

func TestParse_WorkspaceTildeInvalid(t *testing.T) {
	t.Log("if -w is used with a value starting with '~', should return an error (tilde expansion prevention)")
	comments := []string{
		"atlantis plan -w ~",
		"atlantis apply -w ~",
		"atlantis plan -w ~user",
		"atlantis apply -w ~root",
		"atlantis import -w ~ address id",
		"atlantis state -w ~ rm address",
	}
	for _, c := range comments {
		t.Run(c, func(t *testing.T) {
			r := commentParser.Parse(c, models.Github)
			exp := "Error: invalid workspace"
			Assert(t, strings.Contains(r.CommentResponse, exp),
				"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
		})
	}
}

func TestParse_WorkspaceShellMetacharactersAllowed(t *testing.T) {
	t.Log("shell metacharacters in -w are accepted, because Atlantis runs Terraform with an argument vector")
	// These were rejected while Atlantis built its Terraform command line as
	// shell source. Commands are now executed as argument vectors, so these
	// characters carry no meaning, and Terraform itself accepts names like
	// these. Rejecting them would break existing workspaces.
	comments := []string{
		"atlantis plan -w a;id",
		"atlantis plan -w a&&id",
		"atlantis apply -w a&&id",
		"atlantis plan -w a|id",
		"atlantis plan -w a`id`b",
		"atlantis plan -w a>b",
		"atlantis plan -w a=b",
		"atlantis plan -w a:b",
		"atlantis plan -w a@b",
		"atlantis plan -w a+b",
		"atlantis plan -w _foo",
		"atlantis plan -w .hidden",
	}
	for _, c := range comments {
		t.Run(c, func(t *testing.T) {
			r := commentParser.Parse(c, models.Github)
			Assert(t, !strings.Contains(r.CommentResponse, "invalid workspace"),
				"For comment %q expected no workspace error, got %q", c, r.CommentResponse)
		})
	}
}

func TestParse_WorkspaceUnsafeForPathsInvalid(t *testing.T) {
	t.Log("workspace names that are unsafe as a path component or as a flag are rejected")
	comments := []string{
		// '$' is expanded by Atlantis when building Terraform arguments.
		"atlantis plan -w a$HOME",
		"atlantis plan -w a$(id)b",
	}
	for _, c := range comments {
		t.Run(c, func(t *testing.T) {
			r := commentParser.Parse(c, models.Github)
			exp := "invalid workspace"
			Assert(t, strings.Contains(r.CommentResponse, exp),
				"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
		})
	}
}

func TestParse_BlockedExtraArgs(t *testing.T) {
	t.Log("extra args containing blocked Terraform flags should be rejected")
	cases := []struct {
		comment string
		expMsg  string
	}{
		{
			comment: "atlantis plan -- -chdir=../other",
			expMsg:  `flag "-chdir=../other" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- --chdir=/tmp",
			expMsg:  `flag "--chdir=/tmp" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- -chdir",
			expMsg:  `flag "-chdir" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- --chdir",
			expMsg:  `flag "--chdir" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- -plugin-dir=/tmp/evil",
			expMsg:  `flag "-plugin-dir=/tmp/evil" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- --plugin-dir=/tmp/evil",
			expMsg:  `flag "--plugin-dir=/tmp/evil" is not allowed in extra args`,
		},
		{
			comment: "atlantis apply -- -chdir=../sensitive",
			expMsg:  `flag "-chdir=../sensitive" is not allowed in extra args`,
		},
		{
			comment: "atlantis import address id -- -chdir=..",
			expMsg:  `flag "-chdir=.." is not allowed in extra args`,
		},
		// Flags that make Terraform write to (or read state from) a caller-chosen
		// path. Atlantis passes its own -out before the comment args, and
		// Terraform's last-value-wins parsing would let a comment redirect the
		// plan file anywhere the service account can write.
		{
			comment: "atlantis plan -- -out=/tmp/evil.tfplan",
			expMsg:  `flag "-out=/tmp/evil.tfplan" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- --out=/tmp/evil.tfplan",
			expMsg:  `flag "--out=/tmp/evil.tfplan" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- -out /tmp/evil.tfplan",
			expMsg:  `flag "-out" is not allowed in extra args`,
		},
		{
			comment: "atlantis plan -- -generate-config-out=/tmp/evil.tf",
			expMsg:  `flag "-generate-config-out=/tmp/evil.tf" is not allowed in extra args`,
		},
		{
			comment: "atlantis apply -- -state=/tmp/evil.tfstate",
			expMsg:  `flag "-state=/tmp/evil.tfstate" is not allowed in extra args`,
		},
		{
			comment: "atlantis apply -- --state-out=/tmp/evil.tfstate",
			expMsg:  `flag "--state-out=/tmp/evil.tfstate" is not allowed in extra args`,
		},
		{
			comment: "atlantis state rm addr -- -backup=/tmp/evil.backup",
			expMsg:  `flag "-backup=/tmp/evil.backup" is not allowed in extra args`,
		},
		// The blocklist is matched on the flag name, not on a literal spelling,
		// so an unusual dash count cannot slip past it.
		{
			comment: "atlantis plan -- ---out=/tmp/evil.tfplan",
			expMsg:  `flag "---out=/tmp/evil.tfplan" is not allowed in extra args`,
		},
	}
	for _, c := range cases {
		t.Run(c.comment, func(t *testing.T) {
			r := commentParser.Parse(c.comment, models.Github)
			Assert(t, strings.Contains(r.CommentResponse, c.expMsg),
				"For comment %q expected CommentResponse %q to contain %q", c.comment, r.CommentResponse, c.expMsg)
		})
	}
}

func TestParse_BlockedExtraArgs_DoesNotBlockPrefixes(t *testing.T) {
	t.Log("a blocked flag name only matches that exact name, not other flags that start with it")
	// -out is blocked; -out-of-band is a different flag and must pass through
	// to Terraform, which will reject it itself if it does not exist.
	r := commentParser.Parse("atlantis plan -- -outline=true", models.Github)
	Assert(t, r.CommentResponse == "",
		"expected no CommentResponse but got: %q", r.CommentResponse)
	Assert(t, r.Command != nil, "expected a Command to be parsed")
}

func TestParse_CustomBlockedExtraArgs(t *testing.T) {
	t.Log("a CommentParser with a custom BlockedExtraArgs list blocks those flags on top of the defaults")

	customParser := events.CommentParser{
		ExecutableName:   "atlantis",
		AllowCommands:    command.AllCommentCommands,
		BlockedExtraArgs: []string{"-no-color", "--no-color"},
	}

	// The custom flag should be blocked.
	t.Run("custom flag blocked", func(t *testing.T) {
		r := customParser.Parse("atlantis plan -- -no-color", models.Github)
		exp := `flag "-no-color" is not allowed in extra args`
		Assert(t, strings.Contains(r.CommentResponse, exp),
			"expected CommentResponse to contain %q, got: %q", exp, r.CommentResponse)
	})

	// The custom list extends the defaults, so every default flag stays
	// blocked. An operator who configured a list before the defaults grew
	// (for example only -chdir and -plugin-dir) still gets -out blocked.
	for _, c := range []string{
		"atlantis plan -- -chdir=other",
		"atlantis plan -- --plugin-dir=/tmp/evil",
		"atlantis plan -- -out=/tmp/evil.tfplan",
		"atlantis apply -- --state-out=/tmp/evil.tfstate",
		"atlantis state rm addr -- -backup=/tmp/evil.backup",
	} {
		t.Run("default flag still blocked: "+c, func(t *testing.T) {
			r := customParser.Parse(c, models.Github)
			Assert(t, strings.Contains(r.CommentResponse, "is not allowed in extra args"),
				"expected %q to be rejected, got CommentResponse %q", c, r.CommentResponse)
		})
	}

	// Flags not in the custom list should pass through.
	t.Run("unblocked flag allowed", func(t *testing.T) {
		r := customParser.Parse("atlantis plan -- -var=foo=bar", models.Github)
		Assert(t, r.CommentResponse == "",
			"expected no CommentResponse but got: %q", r.CommentResponse)
		Assert(t, r.Command != nil, "expected a Command to be parsed")
	})

	// An operator who lists one spelling gets every spelling Terraform
	// accepts, so a single-dash entry also blocks the double-dash form.
	t.Run("one spelling blocks all dash forms", func(t *testing.T) {
		oneSpelling := events.CommentParser{
			ExecutableName:   "atlantis",
			AllowCommands:    command.AllCommentCommands,
			BlockedExtraArgs: []string{"-no-color"},
		}
		r := oneSpelling.Parse("atlantis plan -- --no-color", models.Github)
		exp := `flag "--no-color" is not allowed in extra args`
		Assert(t, strings.Contains(r.CommentResponse, exp),
			"expected CommentResponse to contain %q, got: %q", exp, r.CommentResponse)
	})
}

func TestParse_UsingProjectAtSameTimeAsWorkspaceOrDir(t *testing.T) {
	cases := []string{
		"atlantis plan -w workspace -p project",
		"atlantis plan -d dir -p project",
		"atlantis plan -d dir -w workspace -p project",
	}
	for _, c := range cases {
		t.Run(c, func(t *testing.T) {
			r := commentParser.Parse(c, models.Github)
			exp := "Error: cannot use -p/--project at same time as -d/--dir or -w/--workspace"
			Assert(t, strings.Contains(r.CommentResponse, exp),
				"For comment %q expected CommentResponse %q to contain %q", c, r.CommentResponse, exp)
		})
	}
}

func TestParse_Parsing(t *testing.T) {
	cases := []struct {
		flags        string
		expWorkspace string
		expDir       string
		expVerbose   bool
		expExtraArgs string
		expProject   string
	}{
		// Test defaults.
		{
			"",
			"",
			"",
			false,
			"",
			"",
		},
		// Test each short flag individually.
		{
			"-w workspace",
			"workspace",
			"",
			false,
			"",
			"",
		},
		{
			"-d dir",
			"",
			"dir",
			false,
			"",
			"",
		},
		{
			"-p project",
			"",
			"",
			false,
			"",
			"project",
		},
		{
			"--verbose",
			"",
			"",
			true,
			"",
			"",
		},
		// Test each long flag individually.
		{
			"--workspace workspace",
			"workspace",
			"",
			false,
			"",
			"",
		},
		{
			"--dir dir",
			"",
			"dir",
			false,
			"",
			"",
		},
		{
			"--project project",
			"",
			"",
			false,
			"",
			"project",
		},
		// Test all of them with different permutations.
		{
			"-w workspace -d dir --verbose",
			"workspace",
			"dir",
			true,
			"",
			"",
		},
		{
			"-d dir -w workspace --verbose",
			"workspace",
			"dir",
			true,
			"",
			"",
		},
		{
			"--verbose -w workspace -d dir",
			"workspace",
			"dir",
			true,
			"",
			"",
		},
		{
			"-p project --verbose",
			"",
			"",
			true,
			"",
			"project",
		},
		{
			"--verbose -p project",
			"",
			"",
			true,
			"",
			"project",
		},
		// Test that flags after -- are ignored
		{
			"-w workspace -d dir -- --verbose",
			"workspace",
			"dir",
			false,
			"--verbose",
			"",
		},
		{
			"-w workspace -- -d dir --verbose",
			"workspace",
			"",
			false,
			"-d dir --verbose",
			"",
		},
		// Test the extra args parsing.
		{
			"--",
			"",
			"",
			false,
			"",
			"",
		},
		{
			"-w workspace -d dir --verbose -- arg one -two --three &&",
			"workspace",
			"dir",
			true,
			"arg one -two --three &&",
			"",
		},
		// Test whitespace.
		{
			"\t-w\tworkspace\t-d\tdir\t--verbose\t--\targ\tone\t-two\t--three\t&&",
			"workspace",
			"dir",
			true,
			"arg one -two --three &&",
			"",
		},
		{
			"   -w   workspace   -d   dir   --verbose   --   arg   one   -two   --three   &&",
			"workspace",
			"dir",
			true,
			"arg one -two --three &&",
			"",
		},
		// Test that the dir string is normalized.
		{
			"-d /",
			"",
			".",
			false,
			"",
			"",
		},
		{
			"-d /adir",
			"",
			"adir",
			false,
			"",
			"",
		},
		{
			"-d .",
			"",
			".",
			false,
			"",
			"",
		},
		{
			"-d ./",
			"",
			".",
			false,
			"",
			"",
		},
		{
			"-d ./adir",
			"",
			"adir",
			false,
			"",
			"",
		},
		{
			"-d \"dir with space\"",
			"",
			"dir with space",
			false,
			"",
			"",
		},
	}

	for _, test := range cases {
		for _, cmdName := range []string{"plan", "apply", "import 'some[\"addr\"]' id", "state rm 'some[\"addr\"]'"} {
			comment := fmt.Sprintf("atlantis %s %s", cmdName, test.flags)
			t.Run(comment, func(t *testing.T) {
				r := commentParser.Parse(comment, models.Github)
				Assert(t, r.CommentResponse == "", "CommentResponse should have been empty but was %q for comment %q", r.CommentResponse, comment)
				Assert(t, test.expDir == r.Command.RepoRelDir, "exp dir to equal %q but was %q for comment %q", test.expDir, r.Command.RepoRelDir, comment)
				Assert(t, test.expWorkspace == r.Command.Workspace, "exp workspace to equal %q but was %q for comment %q", test.expWorkspace, r.Command.Workspace, comment)
				Assert(t, test.expVerbose == r.Command.Verbose, "exp verbose to equal %v but was %v for comment %q", test.expVerbose, r.Command.Verbose, comment)
				actExtraArgs := strings.Join(r.Command.Flags, " ")
				if cmdName == "plan" {
					Assert(t, r.Command.Name == command.Plan, "did not parse comment %q as plan command", comment)
					Assert(t, test.expExtraArgs == actExtraArgs, "exp extra args to equal %v but got %v for comment %q", test.expExtraArgs, actExtraArgs, comment)
				}
				if cmdName == "apply" {
					Assert(t, r.Command.Name == command.Apply, "did not parse comment %q as apply command", comment)
					Assert(t, test.expExtraArgs == actExtraArgs, "exp extra args to equal %v but got %v for comment %q", test.expExtraArgs, actExtraArgs, comment)
				}
				if cmdName == "approve_policies" {
					Assert(t, r.Command.Name == command.ApprovePolicies, "did not parse comment %q as approve_policies command", comment)
					Assert(t, test.expExtraArgs == actExtraArgs, "exp extra args to equal %v but got %v for comment %q", test.expExtraArgs, actExtraArgs, comment)
				}
				if strings.HasPrefix(cmdName, "import") {
					expExtraArgs := "some[\"addr\"] id" // import use default args with `some["addr"] id`
					if test.expExtraArgs != "" {
						expExtraArgs = fmt.Sprintf("%s %s", test.expExtraArgs, expExtraArgs)
					}
					Assert(t, r.Command.Name == command.Import, "did not parse comment %q as import command", comment)
					Assert(t, expExtraArgs == actExtraArgs, "exp extra args to equal %v but got %v for comment %q", expExtraArgs, actExtraArgs, comment)
				}
				if strings.HasPrefix(cmdName, "state rm") {
					expExtraArgs := "some[\"addr\"]" // state rm use default args with `some["addr"]`
					if test.expExtraArgs != "" {
						expExtraArgs = fmt.Sprintf("%s %s", test.expExtraArgs, expExtraArgs)
					}
					Assert(t, r.Command.Name == command.State, "did not parse comment %q as state command", comment)
					Assert(t, r.Command.SubName == "rm", "did not parse comment %q as state rm subcommand", comment)
					Assert(t, expExtraArgs == actExtraArgs, "exp extra args to equal %v but got %v for comment %q", expExtraArgs, actExtraArgs, comment)
				}
			})
		}
	}
}

func TestBuildPlanApplyVersionComment(t *testing.T) {
	cases := []struct {
		repoRelDir        string
		workspace         string
		project           string
		autoMergeDisabled bool
		autoMergeMethod   string
		commentArgs       []string
		expPlanFlags      string
		expApplyFlags     string
		expVersionFlags   string
	}{
		{
			repoRelDir:      ".",
			workspace:       "default",
			project:         "",
			commentArgs:     nil,
			expPlanFlags:    "-d .",
			expApplyFlags:   "-d .",
			expVersionFlags: "-d .",
		},
		{
			repoRelDir:      "dir",
			workspace:       "default",
			project:         "",
			commentArgs:     nil,
			expPlanFlags:    "-d dir",
			expApplyFlags:   "-d dir",
			expVersionFlags: "-d dir",
		},
		{
			repoRelDir:      ".",
			workspace:       "workspace",
			project:         "",
			commentArgs:     nil,
			expPlanFlags:    "-w workspace",
			expApplyFlags:   "-w workspace",
			expVersionFlags: "-w workspace",
		},
		{
			repoRelDir:      "dir",
			workspace:       "workspace",
			project:         "",
			commentArgs:     nil,
			expPlanFlags:    "-d dir -w workspace",
			expApplyFlags:   "-d dir -w workspace",
			expVersionFlags: "-d dir -w workspace",
		},
		{
			repoRelDir:      ".",
			workspace:       "default",
			project:         "project",
			commentArgs:     nil,
			expPlanFlags:    "-p project",
			expApplyFlags:   "-p project",
			expVersionFlags: "-p project",
		},
		{
			repoRelDir:      "dir",
			workspace:       "workspace",
			project:         "project",
			commentArgs:     nil,
			expPlanFlags:    "-p project",
			expApplyFlags:   "-p project",
			expVersionFlags: "-p project",
		},
		{
			repoRelDir:      ".",
			workspace:       "default",
			project:         "",
			commentArgs:     []string{`"arg1"`, `"arg2"`},
			expPlanFlags:    "-d . -- arg1 arg2",
			expApplyFlags:   "-d .",
			expVersionFlags: "-d .",
		},
		{
			repoRelDir:      "dir",
			workspace:       "workspace",
			project:         "",
			commentArgs:     []string{`"arg1"`, `"arg2"`, `arg3`},
			expPlanFlags:    "-d dir -w workspace -- arg1 arg2 arg3",
			expApplyFlags:   "-d dir -w workspace",
			expVersionFlags: "-d dir -w workspace",
		},
		{
			repoRelDir:      "dir with spaces",
			workspace:       "default",
			project:         "",
			expPlanFlags:    "-d \"dir with spaces\"",
			expApplyFlags:   "-d \"dir with spaces\"",
			expVersionFlags: "-d \"dir with spaces\"",
		},
		{
			repoRelDir:        "dir",
			workspace:         "workspace",
			project:           "",
			autoMergeDisabled: true,
			commentArgs:       []string{`"arg1"`, `"arg2"`, `arg3`},
			expPlanFlags:      "-d dir -w workspace -- arg1 arg2 arg3",
			expApplyFlags:     "-d dir -w workspace --auto-merge-disabled",
			expVersionFlags:   "-d dir -w workspace",
		},
		{
			repoRelDir:      "dir",
			workspace:       "workspace",
			project:         "",
			autoMergeMethod: "squash",
			commentArgs:     []string{`"arg1"`, `"arg2"`, `arg3`},
			expPlanFlags:    "-d dir -w workspace -- arg1 arg2 arg3",
			expApplyFlags:   "-d dir -w workspace --auto-merge-method squash",
			expVersionFlags: "-d dir -w workspace",
		},
	}

	for _, c := range cases {
		t.Run(c.expPlanFlags, func(t *testing.T) {
			for _, cmd := range []command.Name{command.Plan, command.Apply, command.Version} {
				switch cmd {
				case command.Plan:
					actComment := commentParser.BuildPlanComment(c.repoRelDir, c.workspace, c.project, c.commentArgs)
					Equals(t, fmt.Sprintf("atlantis plan %s", c.expPlanFlags), actComment)
				case command.Apply:
					actComment := commentParser.BuildApplyComment(c.repoRelDir, c.workspace, c.project, c.autoMergeDisabled, c.autoMergeMethod)
					Equals(t, fmt.Sprintf("atlantis apply %s", c.expApplyFlags), actComment)
				}
			}
		})
	}
}

func TestCommentParser_HelpComment(t *testing.T) {
	cases := []struct {
		name          string
		allowCommands []command.Name
		expectResult  string
	}{
		{
			name:          "all commands allowed",
			allowCommands: command.AllCommentCommands,
			expectResult: "```cmake\n" +
				`atlantis
Terraform Pull Request Automation

Usage:
  atlantis <command> [options] -- [terraform options]

Examples:
  # show atlantis help
  atlantis help

  # run plan in the root directory passing the -target flag to terraform
  atlantis plan -d . -- -target=resource

  # apply all unapplied plans from this pull request
  atlantis apply

  # apply the plan for the root directory and staging workspace
  atlantis apply -d . -w staging

Commands:
  plan     Runs 'terraform plan' for the changes in this pull request.
           To plan a specific project, use the -d, -w and -p flags.
  apply    Runs 'terraform apply' on all unapplied plans from this pull request.
           To only apply a specific plan, use the -d, -w and -p flags.
  cancel   Cancels all queued commands for this pull request.
           Already running commands are not interrupted.
  unlock   Removes all atlantis locks and discards all plans for this PR.
           To unlock a specific plan you can use the Atlantis UI.
  approve_policies
           Approves all current policy checking failures for the PR.
  version  Print the output of 'terraform version'
  import ADDRESS ID
           Runs 'terraform import' for the passed address resource.
           To import a specific project, use the -d, -w and -p flags.
  output [NAME]
           Runs 'terraform output' for the selected project.
  state list [ADDRESS...]
           Lists resources in the selected project's Terraform state.
  state show ADDRESS
           Shows a resource in the selected project's Terraform state.
  state rm ADDRESS...
           Runs 'terraform state rm' for the passed address resource.
           To remove a specific project resource, use the -d, -w and -p flags.
  help     View help.

Flags:
  -h, --help   help for atlantis

Use "atlantis [command] --help" for more information about a command.` +
				"\n```",
		},
		{
			name:          "all commands disallowed",
			allowCommands: []command.Name{},
			expectResult: "```cmake\n" +
				`atlantis
Terraform Pull Request Automation

Usage:
  atlantis <command> [options] -- [terraform options]

Examples:
  # show atlantis help
  atlantis help

Commands:
  help     View help.

Flags:
  -h, --help   help for atlantis

Use "atlantis [command] --help" for more information about a command.` +
				"\n```",
		},
		{
			name: "partial commands allowed",
			allowCommands: []command.Name{
				command.Apply,
				command.Unlock,
			},
			expectResult: "```cmake\n" +
				`atlantis
Terraform Pull Request Automation

Usage:
  atlantis <command> [options] -- [terraform options]

Examples:
  # show atlantis help
  atlantis help

  # apply all unapplied plans from this pull request
  atlantis apply

  # apply the plan for the root directory and staging workspace
  atlantis apply -d . -w staging

Commands:
  apply    Runs 'terraform apply' on all unapplied plans from this pull request.
           To only apply a specific plan, use the -d, -w and -p flags.
  unlock   Removes all atlantis locks and discards all plans for this PR.
           To unlock a specific plan you can use the Atlantis UI.
  help     View help.

Flags:
  -h, --help   help for atlantis

Use "atlantis [command] --help" for more information about a command.` +
				"\n```",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			commentParser := events.CommentParser{
				ExecutableName: "atlantis",
				AllowCommands:  c.allowCommands,
			}
			Equals(t, commentParser.HelpComment(), c.expectResult)
		})
	}
}

func TestParse_VCSUsername(t *testing.T) {
	cp := events.CommentParser{
		GithubUser:      "gh",
		GitlabUser:      "gl",
		BitbucketUser:   "bb",
		AzureDevopsUser: "ad",
		ExecutableName:  "atlantis",
	}
	cases := []struct {
		vcs  models.VCSHostType
		user string
	}{
		{
			vcs:  models.Github,
			user: "gh",
		},
		{
			vcs:  models.Gitlab,
			user: "gl",
		},
		{
			vcs:  models.BitbucketServer,
			user: "bb",
		},
		{
			vcs:  models.BitbucketCloud,
			user: "bb",
		},
		{
			vcs:  models.AzureDevops,
			user: "ad",
		},
	}

	for _, c := range cases {
		t.Run(c.vcs.String(), func(t *testing.T) {
			r := cp.Parse(fmt.Sprintf("@%s %s", c.user, "help"), c.vcs)
			Equals(t, cp.HelpComment(), r.CommentResponse)
		})
	}
}

var UnlockUsage = "`Usage of unlock:`\n\n ```cmake\n" +
	`atlantis unlock

  Unlocks the entire PR and discards all plans in this PR.
  Arguments or flags are not supported at the moment.
  If you need to unlock a specific project please use the atlantis UI.` +
	"\n```"

func TestUnlockRecoveryParsingAndHelpGate(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "durable"}[enabled], func(t *testing.T) {
			parser := events.CommentParser{ExecutableName: "atlantis", AllowCommands: []command.Name{command.Unlock}, UnlockRecoveryEnabled: enabled}
			plain := parser.Parse("atlantis unlock", models.Github)
			Assert(t, plain.Command != nil, "plain unlock was rejected")
			Assert(t, !plain.Command.ConfirmStopped, "plain unlock attested stopped work")
			result := parser.Parse("atlantis unlock --confirm-stopped", models.Github)
			if enabled {
				Assert(t, result.Command != nil, "durable recovery flag was rejected")
				Assert(t, result.Command.ConfirmStopped, "attestation was not parsed")
			} else {
				Assert(t, result.Command == nil, "legacy unlock accepted a recovery-only flag")
				Equals(t, UnlockUsage, result.CommentResponse)
			}
			for _, comment := range []string{"atlantis unlock --help", "atlantis help", "atlantis unlock -d ."} {
				help := parser.Parse(comment, models.Github)
				Equals(t, enabled, strings.Contains(help.CommentResponse, "--confirm-stopped"))
			}
			usage := parser.Parse("atlantis unlock -d .", models.Github).CommentResponse
			if enabled {
				Assert(t, !strings.Contains(usage, "flags are not supported"), "durable unlock usage denies its own flag: %s", usage)
			} else {
				// Legacy unlock usage is unchanged from before durable storage.
				Equals(t, UnlockUsage, usage)
			}
		})
	}
}

func TestInspectionCommentAuthorization(t *testing.T) {
	for _, tc := range []struct {
		comment string
		allowed []command.Name
		want    command.Name
		denied  bool
	}{
		{"atlantis output", nil, command.Output, true},
		{"atlantis state list", nil, command.StateList, true},
		{"atlantis state show aws_instance.web", nil, command.StateShow, true},
		{"atlantis state list", []command.Name{command.State}, command.StateList, true},
		{"atlantis state show aws_instance.web", []command.Name{command.State}, command.StateShow, true},
		{"atlantis state rm aws_instance.web", []command.Name{command.StateList, command.StateShow}, command.State, true},
		{"atlantis state show aws_instance.web", []command.Name{command.StateList}, command.StateShow, true},
		{"atlantis state_list", []command.Name{command.StateList}, command.StateList, false},
		{"atlantis state_show aws_instance.web", []command.Name{command.StateShow}, command.StateShow, false},
		{"atlantis state list -p app module.app aws_instance.web", []command.Name{command.StateList}, command.StateList, false},
		{"atlantis state list -p app -- -id=i-123", []command.Name{command.StateList}, command.StateList, true},
		{`atlantis state -w production show 'aws_instance.web["blue"]'`, []command.Name{command.StateShow}, command.StateShow, false},
		{"atlantis output endpoint -d .", []command.Name{command.Output}, command.Output, false},
		{"atlantis output endpoint -d . -- -raw", []command.Name{command.Output}, command.Output, true},
		{"atlantis output -- -json", []command.Name{command.Output}, command.Output, true},
		{"atlantis state_show -p app aws_instance.web -- -no-color", []command.Name{command.StateShow}, command.StateShow, true},
		{"atlantis output -- -state=/tmp/other", []command.Name{command.Output}, command.Output, true},
		{"atlantis state show a -- b", []command.Name{command.StateShow}, command.StateShow, true},
		{"atlantis output -- a b", []command.Name{command.Output}, command.Output, true},
	} {
		t.Run(tc.comment, func(t *testing.T) {
			parser := events.NewCommentParser("", "", "", "", "", "atlantis", tc.allowed, nil)
			got := parser.Parse(tc.comment, models.Github)
			if tc.denied {
				Assert(t, got.Command == nil && got.CommentResponse != "", "expected rejection, got %#v", got)
				return
			}
			Assert(t, got.Command != nil, "parse error: %s", got.CommentResponse)
			Equals(t, tc.want, got.Command.Name)
			Equals(t, "", got.Command.SubName)
		})
	}
}
