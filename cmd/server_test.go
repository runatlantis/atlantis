// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

package cmd

import (
	"bufio"
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	homedir "github.com/mitchellh/go-homedir"
	"github.com/runatlantis/atlantis/server"
	githubtestdata "github.com/runatlantis/atlantis/server/events/vcs/github/testdata"
	"github.com/runatlantis/atlantis/server/logging"
	. "github.com/runatlantis/atlantis/testing"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v4"
)

// passedConfig is set to whatever config ended up being passed to NewServer.
// Used for testing.
var passedConfig server.UserConfig

type ServerCreatorMock struct{}

func (s *ServerCreatorMock) NewServer(userConfig server.UserConfig, _ server.Config) (ServerStarter, error) {
	passedConfig = userConfig
	return &ServerStarterMock{}, nil
}

type ServerStarterMock struct{}

func (s *ServerStarterMock) Start() error {
	return nil
}

// Adding a new flag? Add it to this slice for testing in alphabetical
// order.
var testFlags = map[string]any{
	ADHostnameFlag:                   "dev.azure.com",
	ADTokenFlag:                      "ad-token",
	ADUserFlag:                       "ad-user",
	ADWebhookPasswordFlag:            "ad-wh-pass",
	ADWebhookUserFlag:                "ad-wh-user",
	AtlantisURLFlag:                  "url",
	AutoplanModules:                  false,
	AutoplanModulesFromProjects:      "",
	AllowAPICommandsFlag:             "plan,apply,output,state_list,state_show",
	AllowCommandsFlag:                "version,plan,apply,unlock,import,approve_policies",
	BlockedExtraArgsFlag:             "-no-color,-lock-timeout",
	AllowForkPRsFlag:                 true,
	APISecretFlag:                    "api-secret",
	AutoDiscoverModeFlag:             "auto",
	AutomergeFlag:                    true,
	AutomergeMethodFlag:              "squash",
	AutoplanFileListFlag:             "**/*.tf,**/*.yml",
	BitbucketApiUserFlag:             "bitbucket-api-user",
	BitbucketBaseURLFlag:             "https://bitbucket-base-url.com",
	BitbucketTokenFlag:               "bitbucket-token",
	BitbucketUserFlag:                "bitbucket-user",
	BitbucketWebhookSecretFlag:       "bitbucket-secret",
	CheckoutStrategyFlag:             CheckoutStrategyMerge,
	CheckoutDepthFlag:                0,
	DataDirFlag:                      "/path",
	DefaultTFDistributionFlag:        "terraform",
	DefaultTFVersionFlag:             "v0.11.0",
	DisableApplyAllFlag:              true,
	DisableMarkdownFoldingFlag:       true,
	DisableRepoLockingFlag:           true,
	DisableGlobalApplyLockFlag:       false,
	DiscardApprovalOnPlanFlag:        true,
	EmojiReaction:                    "eyes",
	ExecutableName:                   "atlantis",
	ExperimentsFlag:                  []string{"api", "drift-detection"},
	FailOnPreWorkflowHookError:       false,
	GHAllowMergeableBypassApply:      false,
	GHHostnameFlag:                   "ghhostname",
	GHTeamAllowlistFlag:              "",
	GHTokenFlag:                      "token",
	GHTokenFileFlag:                  "",
	GHUserFlag:                       "user",
	GHAppIDFlag:                      int64(0),
	GHAppKeyFlag:                     "",
	GHAppKeyFileFlag:                 "",
	GHAppSlugFlag:                    "atlantis",
	GHAppInstallationIDFlag:          int64(0),
	GHOrganizationFlag:               "",
	GHWebhookSecretFlag:              "secret",
	GiteaBaseURLFlag:                 "http://localhost",
	GiteaTokenFlag:                   "gitea-token",
	GiteaUserFlag:                    "gitea-user",
	GiteaWebhookSecretFlag:           "gitea-secret",
	GiteaPageSizeFlag:                30,
	GitlabGroupAllowlistFlag:         "",
	GitlabHostnameFlag:               "gitlab-hostname",
	GitlabTokenFlag:                  "gitlab-token",
	GitlabUserFlag:                   "gitlab-user",
	GitlabWebhookSecretFlag:          "gitlab-secret",
	GitlabStatusRetryEnabledFlag:     false,
	HideUnchangedPlanComments:        false,
	HidePrevPlanComments:             false,
	IncludeGitUntrackedFiles:         false,
	LanguageFlag:                     "es",
	LanguageConfigFileFlag:           "",
	LockingDBType:                    "boltdb",
	LogLevelFlag:                     "debug",
	MarkdownTemplateOverridesDirFlag: "/path2",
	MaxCommentsPerCommand:            10,
	StatsNamespace:                   "atlantis",
	AllowDraftPRs:                    true,
	EnableExternalStoresFlag:         false,
	PortFlag:                         8181,
	ParallelPoolSize:                 100,
	SharePlanDirFlag:                 "/plans",
	ParallelPlanFlag:                 true,
	ParallelApplyFlag:                true,
	PendingApplyStatusFlag:           false,
	QuietPolicyChecks:                false,
	RedisHost:                        "",
	RedisInsecureSkipVerify:          false,
	RedisPassword:                    "",
	RedisPort:                        6379,
	RedisTLSEnabled:                  false,
	RedisDB:                          0,
	RedisUsername:                    "",
	RedisClusterAddresses:            "",
	RepoAllowlistFlag:                "github.com/runatlantis/atlantis",
	RepoConfigFlag:                   "",
	RepoConfigJSONFlag:               "",
	SilenceNoProjectsFlag:            false,
	SilenceVCSStatusNoProjectsFlag:   false,
	SilenceForkPRErrorsFlag:          true,
	SilenceAllowlistErrorsFlag:       true,
	SilenceVCSStatusNoPlans:          true,
	SkipCloneNoChanges:               true,
	SlackTokenFlag:                   "slack-token",
	SSLCertFileFlag:                  "cert-file",
	SSLKeyFileFlag:                   "key-file",
	RestrictFileList:                 false,
	TFDistributionFlag:               "terraform",
	TFDownloadFlag:                   true,
	TFDownloadURLFlag:                "https://my-hostname.com",
	TFDownloadUsernameFlag:           "my-username",
	TFDownloadPasswordFlag:           "my-password",
	TFDownloadTokenFlag:              "my-download-token",
	TFEHostnameFlag:                  "my-hostname",
	TFELocalExecutionModeFlag:        true,
	TFETokenFlag:                     "my-token",
	UseTFPluginCache:                 true,
	VarFileAllowlistFlag:             "/path",
	VCSStatusName:                    "my-status",
	IgnoreVCSStatusNames:             "",
	WebhookHttpHeaders:               `{"Authorization":"Bearer some-token","X-Custom-Header":["value1","value2"]}`,
	WebBasicAuthFlag:                 false,
	WebPasswordFlag:                  "atlantis",
	WebUsernameFlag:                  "atlantis",
	WebsocketCheckOrigin:             false,
	WriteGitCredsFlag:                true,
	DisableAutoplanFlag:              true,
	DisableAutoplanLabelFlag:         "no-auto-plan",
	DisableAutomergeLabelFlag:        "no-auto-merge",
	DisableUnlockLabelFlag:           "do-not-unlock",
	EnablePolicyChecksFlag:           false,
	EnableRegExpCmdFlag:              false,
	EnableDiffMarkdownFormat:         false,
	EnableDriftDetectionFlag:         true,
	EnableDriftRemediationFlag:       true,
	EnableProfilingAPI:               false,
}

func TestExecute_Defaults(t *testing.T) {
	t.Log("Should set the defaults for all unspecified flags.")

	c := setup(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		GiteaBaseURLFlag:  "http://localhost",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	// Get our hostname since that's what atlantis-url gets defaulted to.
	hostname, err := os.Hostname()
	Ok(t, err)

	// Get our home dir since that's what data-dir and markdown-template-overrides-dir defaulted to.
	dataDir, err := homedir.Expand("~/.atlantis")
	Ok(t, err)
	markdownTemplateOverridesDir, err := homedir.Expand("~/.markdown_templates")
	Ok(t, err)

	strExceptions := map[string]string{
		GHUserFlag:                       "user",
		GHTokenFlag:                      "token",
		GiteaBaseURLFlag:                 "http://localhost",
		DataDirFlag:                      dataDir,
		MarkdownTemplateOverridesDirFlag: markdownTemplateOverridesDir,
		SharePlanDirFlag:                 dataDir,
		AtlantisURLFlag:                  "http://" + hostname + ":4141",
		RepoAllowlistFlag:                "*",
		VarFileAllowlistFlag:             dataDir,
	}
	strIgnore := map[string]bool{
		"config": true,
	}
	for flag, cfg := range stringFlags {
		t.Log(flag)
		if _, ok := strIgnore[flag]; ok {
			continue
		} else if excep, ok := strExceptions[flag]; ok {
			Equals(t, excep, configVal(t, passedConfig, flag))
		} else {
			Equals(t, cfg.defaultValue, configVal(t, passedConfig, flag))
		}
	}
	for flag, cfg := range stringSliceFlags {
		Assert(t, slices.Equal(cfg.defaultValue, configVal(t, passedConfig, flag).([]string)), "unexpected default for "+flag)
	}
	for flag, cfg := range boolFlags {
		t.Log(flag)
		Equals(t, cfg.defaultValue, configVal(t, passedConfig, flag))
	}
	for flag, cfg := range intFlags {
		t.Log(flag)
		Equals(t, cfg.defaultValue, configVal(t, passedConfig, flag))
	}
}

func normalizePath(s string) string {
	if s == "" || s == "." {
		return ""
	}

	if len(s) >= 2 && s[1] == ':' {
		s = s[2:]
	}

	s = strings.ReplaceAll(s, "\\", "/")
	s = path.Clean(s)
	if s == "." {
		return ""
	}

	return s
}

func TestNormalizePath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		exp  string
	}{
		{
			name: "empty",
			in:   "",
			exp:  "",
		},
		{
			name: "dot",
			in:   ".",
			exp:  "",
		},
		{
			name: "unix path",
			in:   "foo/bar",
			exp:  "foo/bar",
		},
		{
			name: "windows separators",
			in:   `foo\bar`,
			exp:  "foo/bar",
		},
		{
			name: "windows drive with backslashes",
			in:   `C:\foo\bar`,
			exp:  "/foo/bar",
		},
		{
			name: "windows drive with slashes",
			in:   "C:/foo/bar",
			exp:  "/foo/bar",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Equals(t, tt.exp, normalizePath(tt.in))
		})
	}
}

var pathFlags = map[string]struct{}{
	DataDirFlag:                      {},
	MarkdownTemplateOverridesDirFlag: {},
	SharePlanDirFlag:                 {},
}

func TestExecute_Flags(t *testing.T) {
	t.Log("Should use all flags that are set.")

	c := setup(testFlags, t)

	err := c.Execute()
	Ok(t, err)

	for flag, exp := range testFlags {
		got := configVal(t, passedConfig, flag)

		if _, ok := pathFlags[flag]; ok {
			expPath, ok := exp.(string)
			Equals(t, true, ok)
			gotPath, ok := got.(string)
			Equals(t, true, ok)

			normExp := normalizePath(expPath)
			normGot := normalizePath(gotPath)

			t.Logf("flag=%s exp=%v got=%v", flag, normExp, normGot)
			Equals(t, normExp, normGot)
			continue
		}

		t.Logf("flag=%s exp=%v got=%v", flag, exp, got)
		Equals(t, exp, got)
	}
}

func getUserConfigKeysWithFlags() []string {
	var ret []string
	u := reflect.TypeFor[server.UserConfig]()

	for field := range u.Fields() {

		userConfigKey := field.Tag.Get("mapstructure")
		// By default, we expect all fields in UserConfig to have flags defined in server.go and tested here in server_test.go
		// Some fields are too complicated to have flags, so are only expressible in the config yaml
		flagKey := field.Tag.Get("flag")
		if flagKey == "false" {
			continue
		}
		ret = append(ret, userConfigKey)

	}
	return ret

}

func TestUserConfigAllTested(t *testing.T) {
	t.Log("All settings in userConfig should be tested.")

	for _, userConfigKey := range getUserConfigKeysWithFlags() {
		t.Run(userConfigKey, func(t *testing.T) {
			// If a setting is configured in server.UserConfig, it should be tested here. If there is no corresponding const
			// for specifying the flag, that probably means one *also* needs to be added to server.go
			if _, ok := testFlags[userConfigKey]; !ok {
				t.Errorf("server.UserConfig has field with mapstructure %s that is not tested, and potentially also not configured as a flag. Either add it to testFlags (and potentially as a const in cmd/server), or remove it from server.UserConfig", userConfigKey)
			}
		})

	}

}

func getDocumentedFlags(t *testing.T) []string {

	var ret []string
	docFile := "../runatlantis.io/docs/server-configuration.md"

	file, err := os.Open(docFile)
	Ok(t, err)
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "### ") {
			continue
		}
		split := strings.Split(line, "`")
		if len(split) != 3 {
			t.Errorf("Unexpected line in %s: %s", docFile, line)
			continue
		}
		flag := split[1]
		if !strings.HasPrefix(flag, "--") {
			t.Errorf("Unexpected line in %s: %s", docFile, line)
			continue
		}
		flag = strings.TrimPrefix(flag, "--")
		ret = append(ret, flag)
	}

	err = scanner.Err()
	Ok(t, err)

	return ret
}

func testIsSorted[S ~[]E, E cmp.Ordered](t *testing.T, x S) {
	// TODO: This is n^2, probably a better algorithm for this
	// Also, this works best for lists that are mostly sorted, if the whole thing is wrong, it's just
	// going to say that every individual element is out of order
	for i, elem := range x {
		for j, compareTo := range x {
			if i == j {
				continue
			}
			if i > j && cmp.Less(elem, compareTo) {
				t.Errorf("%v is out of order (should be before %v)", elem, compareTo)
				break
			}
			if i < j && cmp.Less(compareTo, elem) {
				t.Errorf("%v is out of order (should be after %v)", elem, compareTo)
				break
			}
		}
	}
}

func TestAllFlagsDocumented(t *testing.T) {
	// This is not a unit test per se, but is a helpful way of making sure when flags are added/removed
	// the corresponding documentation is kept up-to-date.
	t.Log("All flags in userConfig should have documentation in server-configuration.md.")

	userConfigKeys := getUserConfigKeysWithFlags()
	documentedFlags := getDocumentedFlags(t)

	testIsSorted(t, documentedFlags)
	slices.Sort(userConfigKeys)
	slices.Sort(documentedFlags)

	for _, userConfigKey := range userConfigKeys {
		_, found := slices.BinarySearch(documentedFlags, userConfigKey)
		if !found {
			t.Errorf("Found undocumented config key: %s", userConfigKey)
		}
	}

	for _, documentedFlag := range documentedFlags {
		// --help and --config are documented but don't have a setting on userConfig
		if documentedFlag == "help" || documentedFlag == "config" {
			continue
		}
		_, found := slices.BinarySearch(userConfigKeys, documentedFlag)
		if !found {
			t.Errorf("Found documentation for flag that doesn't exist: %s", documentedFlag)
		}
	}

}

func TestExecute_ExpandHomeInSharePlanDir(t *testing.T) {
	t.Log("If ~ is used as a share-plan-dir path, should expand to absolute home path")
	c := setup(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "*",
		SharePlanDirFlag:  "~/this/is/a/path",
	}, t)
	err := c.Execute()
	Ok(t, err)

	home, err := homedir.Dir()
	Ok(t, err)
	Equals(t, home+"/this/is/a/path", passedConfig.SharePlanDir)
}

func TestExecute_RelativeSharePlanDir(t *testing.T) {
	t.Log("Should convert relative share-plan-dir to absolute.")
	c := setupWithDefaults(map[string]any{
		SharePlanDirFlag: "../",
	}, t)

	expectedAbsolutePath, err := filepath.Abs("../")
	Ok(t, err)

	err = c.Execute()
	Ok(t, err)
	Equals(t, expectedAbsolutePath, passedConfig.SharePlanDir)
}

func TestExecute_ConfigFile(t *testing.T) {
	t.Log("Should use all the values from the config file.")
	// Use yaml package to quote values that need quoting
	cfgContents, yamlErr := yaml.Marshal(&testFlags)
	Ok(t, yamlErr)
	tmpFile := tempFile(t, string(cfgContents))
	defer os.Remove(tmpFile) // nolint: errcheck
	c := setup(map[string]any{
		ConfigFlag: tmpFile,
	}, t)
	err := c.Execute()
	Ok(t, err)
	for flag, exp := range testFlags {
		Equals(t, exp, configVal(t, passedConfig, flag))
	}
}

func TestExecute_EnvironmentVariables(t *testing.T) {
	t.Log("Environment variables should work.")
	for flag, value := range testFlags {
		envKey := "ATLANTIS_" + strings.ToUpper(strings.ReplaceAll(flag, "-", "_"))
		envValue := fmt.Sprintf("%v", value)
		if values, ok := value.([]string); ok {
			envValue = strings.Join(values, ",")
		}
		os.Setenv(envKey, envValue) // nolint: errcheck
		defer func(key string) { os.Unsetenv(key) }(envKey)
	}
	c := setup(nil, t)
	err := c.Execute()
	Ok(t, err)
	for flag, exp := range testFlags {
		Equals(t, exp, configVal(t, passedConfig, flag))
	}
}

func TestExecute_NoConfigFlag(t *testing.T) {
	t.Log("If there is no config flag specified Execute should return nil.")
	c := setupWithDefaults(map[string]any{
		ConfigFlag: "",
	}, t)
	err := c.Execute()
	Ok(t, err)
}

func TestExecute_ConfigFileExtension(t *testing.T) {
	t.Log("If the config file doesn't have an extension then error.")
	c := setupWithDefaults(map[string]any{
		ConfigFlag: "does-not-exist",
	}, t)
	err := c.Execute()
	Equals(t, "invalid config: reading does-not-exist: Unsupported Config Type \"\"", err.Error())
}

func TestExecute_ConfigFileMissing(t *testing.T) {
	t.Log("If the config file doesn't exist then error.")
	c := setupWithDefaults(map[string]any{
		ConfigFlag: "does-not-exist.yaml",
	}, t)
	err := c.Execute()
	Equals(t, "invalid config: reading does-not-exist.yaml: open does-not-exist.yaml: no such file or directory", err.Error())
}

func TestExecute_ConfigFileExists(t *testing.T) {
	t.Log("If the config file exists then there should be no error.")
	tmpFile := tempFile(t, "")
	defer os.Remove(tmpFile) // nolint: errcheck
	c := setupWithDefaults(map[string]any{
		ConfigFlag: tmpFile,
	}, t)
	err := c.Execute()
	Ok(t, err)
}

func TestExecute_InvalidConfig(t *testing.T) {
	t.Log("If the config file contains invalid yaml there should be an error.")
	tmpFile := tempFile(t, "invalidyaml")
	defer os.Remove(tmpFile) // nolint: errcheck
	c := setupWithDefaults(map[string]any{
		ConfigFlag: tmpFile,
	}, t)
	err := c.Execute()
	Assert(t, strings.Contains(err.Error(), "unmarshal errors"), "should be an unmarshal error")
}

// Should error if the repo allowlist contained a scheme.
func TestExecute_RepoAllowlistScheme(t *testing.T) {
	c := setup(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "http://github.com/*",
	}, t)
	err := c.Execute()
	Assert(t, err != nil, "should be an error")
	Equals(t, "--repo-allowlist cannot contain ://, should be hostnames only", err.Error())
}

func TestExecute_ValidateLogLevel(t *testing.T) {
	cases := []struct {
		description string
		flags       map[string]any
		expectError bool
	}{
		{
			"log level is invalid",
			map[string]any{
				LogLevelFlag: "invalid",
			},
			true,
		},
		{
			"log level is valid uppercase",
			map[string]any{
				LogLevelFlag: "DEBUG",
			},
			false,
		},
	}
	for _, testCase := range cases {
		t.Log("Should validate log level when " + testCase.description)
		c := setupWithDefaults(testCase.flags, t)
		err := c.Execute()
		if testCase.expectError {
			Assert(t, err != nil, "should be an error")
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ValidateCheckoutStrategy(t *testing.T) {
	c := setupWithDefaults(map[string]any{
		CheckoutStrategyFlag: "invalid",
	}, t)
	err := c.Execute()
	ErrEquals(t, "invalid checkout strategy: not one of branch or merge", err)
}

func TestExecute_ValidateAutomergeMethod(t *testing.T) {
	cases := []struct {
		description string
		method      string
		expectErr   string
	}{
		{
			"empty method uses VCS default",
			"",
			"",
		},
		{
			"merge",
			"merge",
			"",
		},
		{
			"rebase",
			"rebase",
			"",
		},
		{
			"squash",
			"squash",
			"",
		},
		{
			"invalid method",
			"fast-forward",
			"invalid --automerge-method: must be one of [merge rebase squash]",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.description, func(t *testing.T) {
			c := setupWithDefaults(map[string]any{
				AutomergeMethodFlag: testCase.method,
			}, t)

			err := c.Execute()
			if testCase.expectErr != "" {
				ErrEquals(t, testCase.expectErr, err)
			} else {
				Ok(t, err)
			}
		})
	}
}

func TestExecute_ValidateSSLConfig(t *testing.T) {
	expErr := "--ssl-key-file and --ssl-cert-file are both required for ssl"
	cases := []struct {
		description string
		flags       map[string]any
		expectError bool
	}{
		{
			"neither option set",
			make(map[string]any),
			false,
		},
		{
			"just ssl-key-file set",
			map[string]any{
				SSLKeyFileFlag: "file",
			},
			true,
		},
		{
			"just ssl-cert-file set",
			map[string]any{
				SSLCertFileFlag: "flag",
			},
			true,
		},
		{
			"both flags set",
			map[string]any{
				SSLCertFileFlag: "cert",
				SSLKeyFileFlag:  "key",
			},
			false,
		},
	}
	for _, testCase := range cases {
		t.Log("Should validate ssl config when " + testCase.description)
		c := setupWithDefaults(testCase.flags, t)
		err := c.Execute()
		if testCase.expectError {
			Assert(t, err != nil, "should be an error")
			Equals(t, expErr, err.Error())
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ValidateVCSConfig(t *testing.T) {
	expErr := "--gh-user/--gh-token or --gh-user/--gh-token-file or --gh-app-id/--gh-app-key-file or --gh-app-id/--gh-app-key or --gitea-user/--gitea-token or --gitlab-user/--gitlab-token or --bitbucket-user/--bitbucket-token or --azuredevops-user/--azuredevops-token must be set"
	cases := []struct {
		description string
		flags       map[string]any
		expectError bool
	}{
		{
			"no config set",
			make(map[string]any),
			true,
		},
		{
			"just github token set",
			map[string]any{
				GHTokenFlag: "token",
			},
			true,
		},
		{
			"just gitea token set",
			map[string]any{
				GiteaTokenFlag: "token",
			},
			true,
		},
		{
			"just gitlab token set",
			map[string]any{
				GitlabTokenFlag: "token",
			},
			true,
		},
		{
			"just bitbucket token set",
			map[string]any{
				BitbucketTokenFlag: "token",
			},
			true,
		},
		{
			"just azuredevops token set",
			map[string]any{
				ADTokenFlag: "token",
			},
			true,
		},
		{
			"just github user set",
			map[string]any{
				GHUserFlag: "user",
			},
			true,
		},
		{
			"just gitea user set",
			map[string]any{
				GiteaUserFlag: "user",
			},
			true,
		},
		{
			"just github app set",
			map[string]any{
				GHAppIDFlag: "1",
			},
			true,
		},
		{
			"just github app key file set",
			map[string]any{
				GHAppKeyFileFlag: "key.pem",
			},
			true,
		},
		{
			"just github app key set",
			map[string]any{
				GHAppKeyFlag: githubtestdata.PrivateKey,
			},
			true,
		},
		{
			"just gitlab user set",
			map[string]any{
				GitlabUserFlag: "user",
			},
			true,
		},
		{
			"just bitbucket user set",
			map[string]any{
				BitbucketUserFlag: "user",
			},
			true,
		},
		{
			"just azuredevops user set",
			map[string]any{
				ADUserFlag: "user",
			},
			true,
		},
		{
			"github user and gitlab token set",
			map[string]any{
				GHUserFlag:      "user",
				GitlabTokenFlag: "token",
			},
			true,
		},
		{
			"gitlab user and github token set",
			map[string]any{
				GitlabUserFlag: "user",
				GHTokenFlag:    "token",
			},
			true,
		},
		{
			"github user and bitbucket token set",
			map[string]any{
				GHUserFlag:         "user",
				BitbucketTokenFlag: "token",
			},
			true,
		},
		{
			"github user and gitea token set",
			map[string]any{
				GHUserFlag:     "user",
				GiteaTokenFlag: "token",
			},
			true,
		},
		{
			"gitea user and github token set",
			map[string]any{
				GiteaUserFlag: "user",
				GHTokenFlag:   "token",
			},
			true,
		},
		{
			"github user and github token set and should be successful",
			map[string]any{
				GHUserFlag:  "user",
				GHTokenFlag: "token",
			},
			false,
		},
		{
			"github user and github token file and should be successful",
			map[string]any{
				GHUserFlag:      "user",
				GHTokenFileFlag: "/path/to/token",
			},
			false,
		},
		{
			"github user, github token, and github token file and should fail",
			map[string]any{
				GHUserFlag:      "user",
				GHTokenFlag:     "token",
				GHTokenFileFlag: "/path/to/token",
			},
			true,
		},
		{
			"gitea user and gitea token set and should be successful",
			map[string]any{
				GiteaUserFlag:  "user",
				GiteaTokenFlag: "token",
			},
			false,
		},
		{
			"github app and key file set and should be successful",
			map[string]any{
				GHAppIDFlag:      "1",
				GHAppKeyFileFlag: "key.pem",
			},
			false,
		},
		{
			"github app and key set and should be successful",
			map[string]any{
				GHAppIDFlag:  "1",
				GHAppKeyFlag: githubtestdata.PrivateKey,
			},
			false,
		},
		{
			"gitlab user and gitlab token set and should be successful",
			map[string]any{
				GitlabUserFlag:  "user",
				GitlabTokenFlag: "token",
			},
			false,
		},
		{
			"bitbucket user and bitbucket token set and should be successful",
			map[string]any{
				BitbucketUserFlag:  "user",
				BitbucketTokenFlag: "token",
			},
			false,
		},
		{
			"azuredevops user and azuredevops token set and should be successful",
			map[string]any{
				ADUserFlag:  "user",
				ADTokenFlag: "token",
			},
			false,
		},
		{
			"all set should be successful",
			map[string]any{
				GHUserFlag:         "user",
				GHTokenFlag:        "token",
				GiteaUserFlag:      "user",
				GiteaTokenFlag:     "token",
				GitlabUserFlag:     "user",
				GitlabTokenFlag:    "token",
				BitbucketUserFlag:  "user",
				BitbucketTokenFlag: "token",
				ADUserFlag:         "user",
				ADTokenFlag:        "token",
			},
			false,
		},
	}
	for _, testCase := range cases {
		t.Log("Should validate vcs config when " + testCase.description)
		testCase.flags[RepoAllowlistFlag] = "*"

		c := setup(testCase.flags, t)
		err := c.Execute()
		if testCase.expectError {
			Assert(t, err != nil, "should be an error")
			Equals(t, expErr, err.Error())
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ValidateAllowCommands(t *testing.T) {
	cases := []struct {
		name              string
		allowCommandsFlag string
		expErr            string
	}{
		{
			name:              "invalid allow commands",
			allowCommandsFlag: "noallow",
			expErr:            "invalid --allow-commands: unknown command name: noallow",
		},
		{
			name:              "success with empty allow commands",
			allowCommandsFlag: "",
			expErr:            "",
		},
	}
	for _, testCase := range cases {
		c := setupWithDefaults(map[string]any{
			AllowCommandsFlag: testCase.allowCommandsFlag,
		}, t)
		err := c.Execute()
		if testCase.expErr != "" {
			ErrEquals(t, testCase.expErr, err)
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ExpandHomeInDataDir(t *testing.T) {
	t.Log("If ~ is used as a data-dir path, should expand to absolute home path")
	c := setup(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "*",
		DataDirFlag:       "~/this/is/a/path",
	}, t)
	err := c.Execute()
	Ok(t, err)

	home, err := homedir.Dir()
	Ok(t, err)
	Equals(t, home+"/this/is/a/path", passedConfig.DataDir)
}

func TestExecute_RelativeDataDir(t *testing.T) {
	t.Log("Should convert relative dir to absolute.")
	c := setupWithDefaults(map[string]any{
		DataDirFlag: "../",
	}, t)

	// Figure out what ../ should be as an absolute path.
	expectedAbsolutePath, err := filepath.Abs("../")
	Ok(t, err)

	err = c.Execute()
	Ok(t, err)
	Equals(t, expectedAbsolutePath, passedConfig.DataDir)
}

func TestExecute_GithubUser(t *testing.T) {
	t.Log("Should remove the @ from the github username if it's passed.")
	c := setup(map[string]any{
		GHUserFlag:        "@user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, "user", passedConfig.GithubUser)
}

func TestExecute_GithubApp(t *testing.T) {
	t.Log("Should remove the @ from the github username if it's passed.")
	c := setup(map[string]any{
		GHAppKeyFlag:      githubtestdata.PrivateKey,
		GHAppIDFlag:       "1",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, int64(1), passedConfig.GithubAppID)
}

func TestExecute_GithubAppWithInstallationID(t *testing.T) {
	t.Log("Should pass the installation ID to the config.")
	c := setup(map[string]any{
		GHAppKeyFlag:            githubtestdata.PrivateKey,
		GHAppIDFlag:             "1",
		GHAppInstallationIDFlag: "2",
		RepoAllowlistFlag:       "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, int64(1), passedConfig.GithubAppID)
	Equals(t, int64(2), passedConfig.GithubAppInstallationID)
}

func TestExecute_GiteaUser(t *testing.T) {
	t.Log("Should remove the @ from the gitea username if it's passed.")
	c := setup(map[string]any{
		GiteaUserFlag:     "@user",
		GiteaTokenFlag:    "token",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, "user", passedConfig.GiteaUser)
}

func TestExecute_GitlabUser(t *testing.T) {
	t.Log("Should remove the @ from the gitlab username if it's passed.")
	c := setup(map[string]any{
		GitlabUserFlag:    "@user",
		GitlabTokenFlag:   "token",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, "user", passedConfig.GitlabUser)
}

func TestExecute_BitbucketUser(t *testing.T) {
	t.Log("Should remove the @ from the bitbucket username if it's passed.")
	c := setup(map[string]any{
		BitbucketUserFlag:  "@user",
		BitbucketTokenFlag: "token",
		RepoAllowlistFlag:  "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, "user", passedConfig.BitbucketUser)
}

func TestExecute_ADUser(t *testing.T) {
	t.Log("Should remove the @ from the azure devops username if it's passed.")
	c := setup(map[string]any{
		ADUserFlag:        "@user",
		ADTokenFlag:       "token",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)

	Equals(t, "user", passedConfig.AzureDevopsUser)
}

// Base URL must have a scheme.
func TestExecute_BitbucketServerBaseURLScheme(t *testing.T) {
	c := setup(map[string]any{
		BitbucketUserFlag:    "user",
		BitbucketTokenFlag:   "token",
		RepoAllowlistFlag:    "*",
		BitbucketBaseURLFlag: "mydomain.com",
	}, t)
	ErrEquals(t, "--bitbucket-base-url must have http:// or https://, got \"mydomain.com\"", c.Execute())

	c = setup(map[string]any{
		BitbucketUserFlag:    "user",
		BitbucketTokenFlag:   "token",
		RepoAllowlistFlag:    "*",
		BitbucketBaseURLFlag: "://mydomain.com",
	}, t)
	ErrEquals(t, "error parsing --bitbucket-webhook-secret flag value \"://mydomain.com\": parse \"://mydomain.com\": missing protocol scheme", c.Execute())
}

// Port should be retained on base url.
func TestExecute_BitbucketServerBaseURLPort(t *testing.T) {
	c := setup(map[string]any{
		BitbucketUserFlag:    "user",
		BitbucketTokenFlag:   "token",
		RepoAllowlistFlag:    "*",
		BitbucketBaseURLFlag: "http://mydomain.com:7990",
	}, t)
	Ok(t, c.Execute())
	Equals(t, "http://mydomain.com:7990", passedConfig.BitbucketBaseURL)
}

// Bitbucket Cloud limits the length of the status keys.
func TestExecute_VCSStatusNameLength(t *testing.T) {
	longest := strings.Repeat("a", 35)
	cases := map[string]struct {
		flags  map[string]any
		name   string
		expErr string
	}{
		"bitbucket cloud longest": {
			flags: map[string]any{BitbucketUserFlag: "user", BitbucketTokenFlag: "token"},
			name:  longest,
		},
		"bitbucket cloud too long": {
			flags:  map[string]any{BitbucketUserFlag: "user", BitbucketTokenFlag: "token"},
			name:   longest + "a",
			expErr: fmt.Sprintf("--vcs-status-name cannot be longer than 35 characters when using Bitbucket Cloud, got %q", longest+"a"),
		},
		"bitbucket server": {
			flags: map[string]any{BitbucketUserFlag: "user", BitbucketTokenFlag: "token", BitbucketBaseURLFlag: "http://mydomain.com"},
			name:  longest + "a",
		},
		"github": {
			flags: map[string]any{GHUserFlag: "user", GHTokenFlag: "token"},
			name:  longest + "a",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.flags[RepoAllowlistFlag] = "*"
			c.flags[VCSStatusName] = c.name
			err := setup(c.flags, t).Execute()
			if c.expErr != "" {
				ErrEquals(t, c.expErr, err)
				return
			}
			Ok(t, err)
		})
	}
}

// Can't use both --repo-config and --repo-config-json.
func TestExecute_RepoCfgFlags(t *testing.T) {
	c := setup(map[string]any{
		GHUserFlag:         "user",
		GHTokenFlag:        "token",
		RepoAllowlistFlag:  "github.com",
		RepoConfigFlag:     "repos.yaml",
		RepoConfigJSONFlag: "{}",
	}, t)
	err := c.Execute()
	ErrEquals(t, "cannot use --repo-config and --repo-config-json at the same time", err)
}

// Can't use both --tfe-hostname flag without --tfe-token.
func TestExecute_TFEHostnameOnly(t *testing.T) {
	c := setup(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "github.com",
		TFEHostnameFlag:   "not-app.terraform.io",
	}, t)
	err := c.Execute()
	ErrEquals(t, "if setting --tfe-hostname, must set --tfe-token", err)
}

// Must set allow or whitelist.
func TestExecute_AllowAndWhitelist(t *testing.T) {
	c := setup(map[string]any{
		GHUserFlag:  "user",
		GHTokenFlag: "token",
	}, t)
	err := c.Execute()
	ErrEquals(t, "--repo-allowlist must be set for security purposes", err)
}

func TestExecute_AutoDetectModulesFromProjects_Env(t *testing.T) {
	t.Setenv("ATLANTIS_AUTOPLAN_MODULES_FROM_PROJECTS", "**/init.tf")
	c := setupWithDefaults(map[string]any{}, t)
	err := c.Execute()
	Ok(t, err)
	Equals(t, "**/init.tf", passedConfig.AutoplanModulesFromProjects)
}

func TestExecute_AutoDetectModulesFromProjects(t *testing.T) {
	c := setupWithDefaults(map[string]any{
		AutoplanModulesFromProjects: "**/*.tf",
	}, t)
	err := c.Execute()
	Ok(t, err)
	Equals(t, "**/*.tf", passedConfig.AutoplanModulesFromProjects)
}

func TestExecute_AutoplanFileList(t *testing.T) {
	cases := []struct {
		description string
		flags       map[string]any
		expectErr   string
	}{
		{
			"default value",
			map[string]any{
				AutoplanFileListFlag: DefaultAutoplanFileList,
			},
			"",
		},
		{
			"valid value",
			map[string]any{
				AutoplanFileListFlag: "**/*.tf",
			},
			"",
		},
		{
			"invalid exclusion pattern",
			map[string]any{
				AutoplanFileListFlag: "**/*.yml,!",
			},
			"invalid pattern in --autoplan-file-list, **/*.yml,!: illegal exclusion pattern: \"!\"",
		},
		{
			"invalid pattern",
			map[string]any{
				AutoplanFileListFlag: "[^]",
			},
			"invalid pattern in --autoplan-file-list, [^]: syntax error in pattern",
		},
	}
	for _, testCase := range cases {
		t.Log("Should validate autoplan file list when " + testCase.description)
		c := setupWithDefaults(testCase.flags, t)
		err := c.Execute()
		if testCase.expectErr != "" {
			ErrEquals(t, testCase.expectErr, err)
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ValidateDefaultTFDistribution(t *testing.T) {
	cases := []struct {
		description string
		flags       map[string]any
		expectErr   string
	}{
		{
			"terraform",
			map[string]any{
				DefaultTFDistributionFlag: "terraform",
			},
			"",
		},
		{
			"opentofu",
			map[string]any{
				DefaultTFDistributionFlag: "opentofu",
			},
			"",
		},
		{
			"errs on invalid distribution",
			map[string]any{
				DefaultTFDistributionFlag: "invalid_distribution",
			},
			"invalid tf distribution: expected one of terraform or opentofu",
		},
	}
	for _, testCase := range cases {
		t.Log("Should validate default tf distribution when " + testCase.description)
		c := setupWithDefaults(testCase.flags, t)
		err := c.Execute()
		if testCase.expectErr != "" {
			ErrEquals(t, testCase.expectErr, err)
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ValidateTFDownloadMirror(t *testing.T) {
	const wantErr = "a custom --tf-download-url is required when Terraform mirror credentials are set"
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name: "default without credentials",
		},
		{
			name:    "username without mirror",
			args:    []string{"--tf-download-username=mirror-user"},
			wantErr: wantErr,
		},
		{
			name:    "password without mirror",
			args:    []string{"--tf-download-password=mirror-password"},
			wantErr: wantErr,
		},
		{
			name:    "token without mirror when OpenTofu is the default",
			args:    []string{"--tf-download-token=mirror-token", "--default-tf-distribution=opentofu"},
			wantErr: wantErr,
		},
		{
			name:    "explicit public URL",
			args:    []string{"--tf-download-token=mirror-token", "--tf-download-url=" + DefaultTFDownloadURL},
			wantErr: wantErr,
		},
		{
			name:    "equivalent public host",
			args:    []string{"--tf-download-token=mirror-token", "--tf-download-url=https://RELEASES.HASHICORP.COM.:443/"},
			wantErr: wantErr,
		},
		{
			name:    "relative mirror URL",
			args:    []string{"--tf-download-token=mirror-token", "--tf-download-url=mirror.example.com/releases"},
			wantErr: wantErr,
		},
		{
			name: "basic auth on a custom mirror",
			args: []string{"--tf-download-username=mirror-user", "--tf-download-password=mirror-password", "--tf-download-url=https://mirror.example.com/releases"},
		},
		{
			name: "bearer auth on a custom mirror",
			args: []string{"--tf-download-token=mirror-token", "--tf-download-url=https://mirror.example.com", "--default-tf-distribution=opentofu"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := setupWithDefaults(map[string]any{}, t)
			c.SetArgs(tc.args)
			err := c.Execute()
			if tc.wantErr != "" {
				ErrEquals(t, tc.wantErr, err)
				return
			}
			Ok(t, err)
		})
	}
}

func TestExecute_ValidateLanguage(t *testing.T) {
	cases := []struct {
		description string
		flags       map[string]any
		expectErr   string
	}{
		{
			"english",
			map[string]any{
				LanguageFlag: "en",
			},
			"",
		},
		{
			"spanish",
			map[string]any{
				LanguageFlag: "es",
			},
			"",
		},
		{
			"language variant normalizes",
			map[string]any{
				LanguageFlag: "es-MX",
			},
			"",
		},
		{
			"errs on unsupported language",
			map[string]any{
				LanguageFlag: "de",
			},
			`unsupported language "de": supported languages are en, es`,
		},
		{
			"unsupported language with custom config file",
			map[string]any{
				LanguageFlag:           "de",
				LanguageConfigFileFlag: writeTempLanguageConfig(t, "command_titles:\n  apply: Anwenden\n"),
			},
			"",
		},
	}

	for _, testCase := range cases {
		t.Log("Should validate language when " + testCase.description)
		c := setupWithDefaults(testCase.flags, t)
		err := c.Execute()
		if testCase.expectErr != "" {
			ErrEquals(t, testCase.expectErr, err)
		} else {
			Ok(t, err)
		}
	}
}

func TestExecute_ValidateLanguageConfigFileInvalid(t *testing.T) {
	c := setupWithDefaults(map[string]any{
		LanguageFlag:           "de",
		LanguageConfigFileFlag: writeTempLanguageConfig(t, ":\n"),
	}, t)
	err := c.Execute()
	if err == nil {
		t.Fatalf("expected error for invalid language config file")
	}
	if !strings.Contains(err.Error(), "invalid language-config-file") {
		t.Fatalf("expected language config validation error, got: %s", err.Error())
	}
}

func writeTempLanguageConfig(t *testing.T, contents string) string {
	f, err := os.CreateTemp("", "atlantis-language-*.yaml")
	Ok(t, err)
	t.Cleanup(func() {
		_ = os.Remove(f.Name())
	})
	_, err = f.WriteString(contents)
	Ok(t, err)
	Ok(t, f.Close())
	return f.Name()
}

func setup(flags map[string]any, t *testing.T) *cobra.Command {
	vipr := viper.New()
	for k, v := range flags {
		vipr.Set(k, v)
	}
	c := &ServerCmd{
		ServerCreator: &ServerCreatorMock{},
		Viper:         vipr,
		SilenceOutput: true,
		Logger:        logging.NewNoopLogger(t),
	}
	return c.Init()
}

func setupWithDefaults(flags map[string]any, t *testing.T) *cobra.Command {
	vipr := viper.New()
	flags[GHUserFlag] = "user"
	flags[GHTokenFlag] = "token"
	flags[RepoAllowlistFlag] = "*"

	for k, v := range flags {
		vipr.Set(k, v)
	}
	c := &ServerCmd{
		ServerCreator: &ServerCreatorMock{},
		Viper:         vipr,
		SilenceOutput: true,
		Logger:        logging.NewNoopLogger(t),
	}
	return c.Init()
}

func tempFile(t *testing.T, contents string) string {
	f, err := os.CreateTemp("", "")
	Ok(t, err)
	newName := f.Name() + ".yaml"
	err = os.Rename(f.Name(), newName)
	Ok(t, err)
	os.WriteFile(newName, []byte(contents), 0600) // nolint: errcheck
	return newName
}

func configVal(t *testing.T, u server.UserConfig, tag string) any {
	t.Helper()
	v := reflect.ValueOf(u)
	typeOfS := v.Type()
	for i := 0; i < v.NumField(); i++ {
		if typeOfS.Field(i).Tag.Get("mapstructure") == tag {
			return v.Field(i).Interface()
		}
	}
	t.Fatalf("no field with tag %q found", tag)
	return nil
}

// Gitea base URL must have a scheme.
func TestExecute_GiteaBaseURLScheme(t *testing.T) {
	c := setup(map[string]any{
		GiteaUserFlag:     "user",
		GiteaTokenFlag:    "token",
		RepoAllowlistFlag: "*",
		GiteaBaseURLFlag:  "mydomain.com",
	}, t)
	ErrEquals(t, "--gitea-base-url must have http:// or https://, got \"mydomain.com\"", c.Execute())

	c = setup(map[string]any{
		GiteaUserFlag:     "user",
		GiteaTokenFlag:    "token",
		RepoAllowlistFlag: "*",
		GiteaBaseURLFlag:  "://mydomain.com",
	}, t)
	ErrEquals(t, "error parsing --gitea-webhook-secret flag value \"://mydomain.com\": parse \"://mydomain.com\": missing protocol scheme", c.Execute())
}

func TestExecute_GiteaWithWebhookSecret(t *testing.T) {
	c := setup(map[string]any{
		GiteaUserFlag:          "user",
		GiteaTokenFlag:         "token",
		RepoAllowlistFlag:      "*",
		GiteaWebhookSecretFlag: "my secret",
	}, t)
	err := c.Execute()
	Ok(t, err)
}

// Port should be retained on base url.
func TestExecute_GiteaBaseURLPort(t *testing.T) {
	c := setup(map[string]any{
		GiteaUserFlag:     "user",
		GiteaTokenFlag:    "token",
		RepoAllowlistFlag: "*",
		GiteaBaseURLFlag:  "http://mydomain.com:7990",
	}, t)
	Ok(t, c.Execute())
	Equals(t, "http://mydomain.com:7990", passedConfig.GiteaBaseURL)
}

func TestSanitizeKubernetesServiceLinks(t *testing.T) {
	t.Log("Kubernetes service link env vars should be sanitized to defaults")
	// Simulate Kubernetes injecting ATLANTIS_REDIS_PORT=tcp://10.x.x.x:6379
	envKey := "ATLANTIS_REDIS_PORT"
	os.Setenv(envKey, "tcp://10.96.0.15:6379") // nolint: errcheck
	defer os.Unsetenv(envKey)

	c := setupWithDefaults(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)
	Equals(t, DefaultRedisPort, passedConfig.RedisPort)
}

func TestSanitizeKubernetesServiceLinks_UDPIgnored(t *testing.T) {
	t.Log("UDP service link env vars should also be sanitized")
	envKey := "ATLANTIS_REDIS_PORT"
	os.Setenv(envKey, "udp://10.96.0.15:6379") // nolint: errcheck
	defer os.Unsetenv(envKey)

	c := setupWithDefaults(map[string]any{
		GHUserFlag:        "user",
		GHTokenFlag:       "token",
		RepoAllowlistFlag: "*",
	}, t)
	err := c.Execute()
	Ok(t, err)
	Equals(t, DefaultRedisPort, passedConfig.RedisPort)
}

func TestDefaultAutoplanFileList_ContainsExpectedPatterns(t *testing.T) {
	// Pin the public server default independently of the constant.
	// If a pattern is accidentally removed, this test fails.
	expected := "**/*.tf,**/*.tf.json,**/*.tfvars,**/*.tfvars.json,**/*.tofu,**/*.tofu.json,**/terragrunt.hcl,**/.terraform.lock.hcl"
	Equals(t, expected, DefaultAutoplanFileList)
}

func TestDurableStorageExperiments(t *testing.T) {
	for _, tc := range []struct {
		name, config, env string
		args, want        []string
		err               string
	}{
		{name: "default"},
		{name: "unknown storage key", config: "experiments: [durable-storage]\nstorage: {database: {type: sqlite, typoo: x}}", err: "invalid storage configuration"},
		{name: "invalid database", config: "experiments: [durable-storage]\nstorage: {database: {type: redis}}", err: "storage.database.type"},
		{name: "legacy share-plan-dir", config: "experiments: [durable-storage]\nstorage: {database: {type: sqlite}}", args: []string{"--share-plan-dir=/tmp/old-plans"}, err: "storage cannot be combined"},
		{name: "explicit legacy default", config: "experiments: [durable-storage]\nlocking-db-type: boltdb\nstorage: {database: {type: sqlite}}", err: "storage cannot be combined"},

		{name: "yaml", config: "experiments: [durable-storage]\nstorage: {database: {type: sqlite}}", want: []string{"durable-storage"}},
		{name: "environment", env: "durable-storage", want: []string{"durable-storage"}},
		{name: "environment list", env: "durable-storage,durable-storage", want: []string{"durable-storage", "durable-storage"}},
		{name: "coexists with upstream experiments", args: []string{"--experiments=durable-storage,api,drift-detection", "--api-secret=token", "--enable-drift-detection"}, want: []string{"durable-storage", "api", "drift-detection"}},
		{name: "storage does not permit API", args: []string{"--experiments=durable-storage", "--api-secret=token"}, err: "api-secret requires"},
		{name: "storage does not permit drift", args: []string{"--experiments=durable-storage", "--enable-drift-detection"}, err: "enable-drift-detection requires"},
		{name: "flag", args: []string{"--experiments=durable-storage"}, want: []string{"durable-storage"}},
		{name: "repeated", args: []string{"--experiments=durable-storage", "--experiments=durable-storage"}, want: []string{"durable-storage", "durable-storage"}},
		{name: "flag overrides environment and yaml", config: "experiments: [invalid]", env: "invalid", args: []string{"--experiments=durable-storage"}, want: []string{"durable-storage"}},
		{name: "environment overrides yaml", config: "experiments: [invalid]", env: "durable-storage", want: []string{"durable-storage"}},
		{name: "clear flag", config: "experiments: [durable-storage]", args: []string{"--experiments="}},
		{name: "unknown", args: []string{"--experiments=unknown"}, err: "unknown server experiment"},
		{name: "case sensitive", args: []string{"--experiments=Durable-Storage"}, err: "unknown server experiment"},
		{name: "wildcard", args: []string{"--experiments=*"}, err: "unknown server experiment"},
		{name: "missing permission", config: "storage: {database: {type: sqlite}}", err: "requires --experiments=durable-storage"},
		{name: "permission cleared", config: "experiments: [durable-storage]\nstorage: {database: {type: sqlite}}", args: []string{"--experiments="}, err: "requires --experiments=durable-storage"},

		{name: "legacy store conflicts", config: "experiments: [durable-storage]\nstorage: {database: {type: sqlite}}", args: []string{"--enable-external-stores"}, err: "storage cannot be combined"},
		{name: "storage rejects other backends", config: "experiments: [durable-storage]\nstorage: {database: {type: sqlite}}", args: []string{"--locking-db-type=sqltie"}, err: "storage cannot be combined"},
		// Without storage, --locking-db-type keeps its legacy validation.
		{name: "legacy backend is not validated here", args: []string{"--locking-db-type=sqltie"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ATLANTIS_EXPERIMENTS", tc.env)
			flags := map[string]any{}
			if tc.config != "" {
				name := tempFile(t, tc.config)
				t.Cleanup(func() { _ = os.Remove(name) })
				flags[ConfigFlag] = name
			}
			cmd := setupWithDefaults(flags, t)
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if tc.err != "" {
				Assert(t, err != nil && strings.Contains(err.Error(), tc.err), "error = %v", err)

				return
			}
			Ok(t, err)
			Equals(t, strings.Join(tc.want, ","), strings.Join(passedConfig.Experiments, ","))
			if !strings.Contains(tc.config, "sqlite") && !strings.Contains(strings.Join(tc.args, " "), "sqlite") && !strings.Contains(strings.Join(tc.args, " "), "--locking-db-type") {
				Equals(t, "boltdb", passedConfig.LockingDBType)
			}
		})
	}
}
