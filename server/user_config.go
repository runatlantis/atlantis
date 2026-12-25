// Copyright 2025 The Atlantis Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/hashicorp/go-version"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/logging"
)

const defaultTFDownloadHost = "releases.hashicorp.com"

// defaultTerragruntDownloadHost serves the public Terragrunt releases.
const defaultTerragruntDownloadHost = "github.com"

// DefaultTFDownloadURL is the public HashiCorp release endpoint for Terraform.
const DefaultTFDownloadURL = "https://" + defaultTFDownloadHost

// UserConfig holds config values passed in by the user.
// The mapstructure tags correspond to flags in cmd/server.go and are used when
// the config is parsed from a YAML file.
type UserConfig struct {
	Storage                     *StorageConfig `mapstructure:"storage" flag:"false"`
	AllowForkPRs                bool           `mapstructure:"allow-fork-prs"`
	AllowAPICommands            string         `mapstructure:"allow-api-commands"`
	AllowCommands               string         `mapstructure:"allow-commands"`
	BlockedExtraArgs            string         `mapstructure:"blocked-extra-args"`
	AtlantisURL                 string         `mapstructure:"atlantis-url"`
	AutoDiscoverModeFlag        string         `mapstructure:"autodiscover-mode"`
	Automerge                   bool           `mapstructure:"automerge"`
	AutomergeMethod             string         `mapstructure:"automerge-method"`
	AutoplanFileList            string         `mapstructure:"autoplan-file-list"`
	AutoplanModules             bool           `mapstructure:"autoplan-modules"`
	AutoplanModulesFromProjects string         `mapstructure:"autoplan-modules-from-projects"`
	AzureDevopsToken            string         `mapstructure:"azuredevops-token"`
	AzureDevopsUser             string         `mapstructure:"azuredevops-user"`
	AzureDevopsWebhookPassword  string         `mapstructure:"azuredevops-webhook-password"`
	AzureDevopsWebhookUser      string         `mapstructure:"azuredevops-webhook-user"`
	AzureDevOpsHostname         string         `mapstructure:"azuredevops-hostname"`
	BitbucketApiUser            string         `mapstructure:"bitbucket-api-user"`
	BitbucketBaseURL            string         `mapstructure:"bitbucket-base-url"`
	BitbucketToken              string         `mapstructure:"bitbucket-token"`
	BitbucketUser               string         `mapstructure:"bitbucket-user"`
	BitbucketWebhookSecret      string         `mapstructure:"bitbucket-webhook-secret"`
	CheckoutDepth               int            `mapstructure:"checkout-depth"`
	CheckoutStrategy            string         `mapstructure:"checkout-strategy"`
	DataDir                     string         `mapstructure:"data-dir"`
	SharePlanDir                string         `mapstructure:"share-plan-dir"`
	DisableApplyAll             bool           `mapstructure:"disable-apply-all"`
	DisableAutoplan             bool           `mapstructure:"disable-autoplan"`
	DisableAutoplanLabel        string         `mapstructure:"disable-autoplan-label"`
	DisableAutomergeLabel       string         `mapstructure:"disable-automerge-label"`
	DisableMarkdownFolding      bool           `mapstructure:"disable-markdown-folding"`
	DisableRepoLocking          bool           `mapstructure:"disable-repo-locking"`
	DisableGlobalApplyLock      bool           `mapstructure:"disable-global-apply-lock"`
	DisableUnlockLabel          string         `mapstructure:"disable-unlock-label"`
	DiscardApprovalOnPlanFlag   bool           `mapstructure:"discard-approval-on-plan"`
	EmojiReaction               string         `mapstructure:"emoji-reaction"`
	EnablePolicyChecksFlag      bool           `mapstructure:"enable-policy-checks"`
	EnableRegExpCmd             bool           `mapstructure:"enable-regexp-cmd"`
	EnableTerragrunt            bool           `mapstructure:"enable-terragrunt"`
	EnableProfilingAPI          bool           `mapstructure:"enable-profiling-api"`
	EnableDiffMarkdownFormat    bool           `mapstructure:"enable-diff-markdown-format"`
	EnableDriftDetection        bool           `mapstructure:"enable-drift-detection"`
	EnableDriftRemediation      bool           `mapstructure:"enable-drift-remediation"`
	ExecutableName              string         `mapstructure:"executable-name"`
	// Fail and do not run the Atlantis command request if any of the pre workflow hooks error.
	FailOnPreWorkflowHookError      bool   `mapstructure:"fail-on-pre-workflow-hook-error"`
	HideUnchangedPlanComments       bool   `mapstructure:"hide-unchanged-plan-comments"`
	GithubAllowMergeableBypassApply bool   `mapstructure:"gh-allow-mergeable-bypass-apply"`
	GithubHostname                  string `mapstructure:"gh-hostname"`
	GithubToken                     string `mapstructure:"gh-token"`
	GithubTokenFile                 string `mapstructure:"gh-token-file"`
	GithubUser                      string `mapstructure:"gh-user"`
	GithubWebhookSecret             string `mapstructure:"gh-webhook-secret"`
	GithubOrg                       string `mapstructure:"gh-org"`
	GithubAppID                     int64  `mapstructure:"gh-app-id"`
	GithubAppKey                    string `mapstructure:"gh-app-key"`
	GithubAppKeyFile                string `mapstructure:"gh-app-key-file"`
	GithubAppSlug                   string `mapstructure:"gh-app-slug"`
	GithubAppInstallationID         int64  `mapstructure:"gh-app-installation-id"`
	GithubTeamAllowlist             string `mapstructure:"gh-team-allowlist"`
	GiteaBaseURL                    string `mapstructure:"gitea-base-url"`
	GiteaToken                      string `mapstructure:"gitea-token"`
	GiteaUser                       string `mapstructure:"gitea-user"`
	GiteaWebhookSecret              string `mapstructure:"gitea-webhook-secret"`
	GiteaPageSize                   int    `mapstructure:"gitea-page-size"`
	GitlabHostname                  string `mapstructure:"gitlab-hostname"`
	GitlabGroupAllowlist            string `mapstructure:"gitlab-group-allowlist"`
	GitlabToken                     string `mapstructure:"gitlab-token"`
	GitlabUser                      string `mapstructure:"gitlab-user"`
	GitlabWebhookSecret             string `mapstructure:"gitlab-webhook-secret"`
	GitlabStatusRetryEnabled        bool   `mapstructure:"gitlab-status-retry-enabled"`
	IncludeGitUntrackedFiles        bool   `mapstructure:"include-git-untracked-files"`
	APISecret                       string `mapstructure:"api-secret"`
	HidePrevPlanComments            bool   `mapstructure:"hide-prev-plan-comments"`
	LockingDBType                   string `mapstructure:"locking-db-type"`
	LogLevel                        string `mapstructure:"log-level"`
	MarkdownTemplateOverridesDir    string `mapstructure:"markdown-template-overrides-dir"`
	MaxCommentsPerCommand           int    `mapstructure:"max-comments-per-command"`
	IgnoreVCSStatusNames            string `mapstructure:"ignore-vcs-status-names"`
	Language                        string `mapstructure:"language"`
	LanguageConfigFile              string `mapstructure:"language-config-file"`
	ParallelPoolSize                int    `mapstructure:"parallel-pool-size"`
	ParallelPlan                    bool   `mapstructure:"parallel-plan"`
	ParallelApply                   bool   `mapstructure:"parallel-apply"`
	PendingApplyStatus              bool   `mapstructure:"pending-apply-status"`
	StatsNamespace                  string `mapstructure:"stats-namespace"`
	PlanDrafts                      bool   `mapstructure:"allow-draft-prs"`
	EnableExternalStores            bool   `mapstructure:"enable-external-stores"`
	Port                            int    `mapstructure:"port"`
	QuietPolicyChecks               bool   `mapstructure:"quiet-policy-checks"`
	RedisDB                         int    `mapstructure:"redis-db"`
	RedisHost                       string `mapstructure:"redis-host"`
	RedisPassword                   string `mapstructure:"redis-password"`
	RedisPort                       int    `mapstructure:"redis-port"`
	RedisTLSEnabled                 bool   `mapstructure:"redis-tls-enabled"`
	RedisInsecureSkipVerify         bool   `mapstructure:"redis-insecure-skip-verify"`
	RedisUsername                   string `mapstructure:"redis-username"`
	RedisClusterAddresses           string `mapstructure:"redis-cluster-addresses"`
	RepoConfig                      string `mapstructure:"repo-config"`
	RepoConfigJSON                  string `mapstructure:"repo-config-json"`
	RepoAllowlist                   string `mapstructure:"repo-allowlist"`

	// SilenceNoProjects is whether Atlantis should respond to a PR if no projects are found.
	SilenceNoProjects   bool `mapstructure:"silence-no-projects"`
	SilenceForkPRErrors bool `mapstructure:"silence-fork-pr-errors"`
	// SilenceVCSStatusNoPlans is whether autoplan should set commit status if no plans
	// are found.
	SilenceVCSStatusNoPlans bool `mapstructure:"silence-vcs-status-no-plans"`
	// SilenceVCSStatusNoProjects is whether autoplan should set commit status if no projects
	// are found.
	SilenceVCSStatusNoProjects bool            `mapstructure:"silence-vcs-status-no-projects"`
	SilenceAllowlistErrors     bool            `mapstructure:"silence-allowlist-errors"`
	SkipCloneNoChanges         bool            `mapstructure:"skip-clone-no-changes"`
	SlackToken                 string          `mapstructure:"slack-token"`
	SSLCertFile                string          `mapstructure:"ssl-cert-file"`
	SSLKeyFile                 string          `mapstructure:"ssl-key-file"`
	RestrictFileList           bool            `mapstructure:"restrict-file-list"`
	TFDistribution             string          `mapstructure:"tf-distribution"` // deprecated in favor of DefaultTFDistribution
	TFDownload                 bool            `mapstructure:"tf-download"`
	TFDownloadURL              string          `mapstructure:"tf-download-url"`
	TFDownloadUsername         string          `mapstructure:"tf-download-username"`
	TFDownloadPassword         string          `mapstructure:"tf-download-password"`
	TFDownloadToken            string          `mapstructure:"tf-download-token"`
	TerragruntDownloadPassword string          `mapstructure:"terragrunt-download-password"`
	TerragruntDownloadToken    string          `mapstructure:"terragrunt-download-token"`
	TerragruntDownloadURL      string          `mapstructure:"terragrunt-download-url"`
	TerragruntDownloadUsername string          `mapstructure:"terragrunt-download-username"`
	TerragruntVersion          string          `mapstructure:"terragrunt-version"`
	TFEHostname                string          `mapstructure:"tfe-hostname"`
	TFELocalExecutionMode      bool            `mapstructure:"tfe-local-execution-mode"`
	TFEToken                   string          `mapstructure:"tfe-token"`
	VarFileAllowlist           string          `mapstructure:"var-file-allowlist"`
	VCSStatusName              string          `mapstructure:"vcs-status-name"`
	DefaultTFDistribution      string          `mapstructure:"default-tf-distribution"`
	DefaultTFVersion           string          `mapstructure:"default-tf-version"`
	Webhooks                   []WebhookConfig `mapstructure:"webhooks" flag:"false"`
	WebhookHttpHeaders         string          `mapstructure:"webhook-http-headers"`
	WebBasicAuth               bool            `mapstructure:"web-basic-auth"`
	WebUsername                string          `mapstructure:"web-username"`
	WebPassword                string          `mapstructure:"web-password"`
	WriteGitCreds              bool            `mapstructure:"write-git-creds"`
	WebsocketCheckOrigin       bool            `mapstructure:"websocket-check-origin"`
	UseTFPluginCache           bool            `mapstructure:"use-tf-plugin-cache"`

	// Experiments grants server-only permissions for experimental settings and routes.
	Experiments []string `mapstructure:"experiments"`
}

// ValidateTerragrunt checks the Terragrunt settings: a pinned version must
// parse, the download URL must be an http(s) URL, and both only make sense
// with --enable-terragrunt.
func (u UserConfig) ValidateTerragrunt() error {
	if u.TerragruntVersion != "" {
		if !u.EnableTerragrunt {
			return fmt.Errorf("--terragrunt-version requires --enable-terragrunt")
		}
		if _, err := version.NewVersion(u.TerragruntVersion); err != nil {
			return fmt.Errorf("invalid --terragrunt-version %q: %w", u.TerragruntVersion, err)
		}
	}
	var mirrorURL *url.URL
	if u.TerragruntDownloadURL != "" {
		parsed, err := url.Parse(u.TerragruntDownloadURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("invalid --terragrunt-download-url %q: must be an http or https URL", u.TerragruntDownloadURL)
		}
		mirrorURL = parsed
	}
	if u.TerragruntDownloadUsername != "" || u.TerragruntDownloadPassword != "" || u.TerragruntDownloadToken != "" {
		if !u.EnableTerragrunt {
			return fmt.Errorf("terragrunt mirror credentials require --enable-terragrunt")
		}
		// Never send mirror credentials to the public release host.
		if mirrorURL == nil || strings.EqualFold(strings.TrimSuffix(mirrorURL.Hostname(), "."), defaultTerragruntDownloadHost) {
			return fmt.Errorf("a custom --terragrunt-download-url is required when Terragrunt mirror credentials are set")
		}
	}
	return nil
}

// ValidateTFDownloadMirror requires a custom mirror host when credentials are set.
func (u UserConfig) ValidateTFDownloadMirror() error {
	if u.TFDownloadUsername == "" && u.TFDownloadPassword == "" && u.TFDownloadToken == "" {
		return nil
	}

	mirrorURL, err := url.Parse(u.TFDownloadURL)
	if err != nil || (mirrorURL.Scheme != "https" && mirrorURL.Scheme != "http") ||
		mirrorURL.Hostname() == "" || strings.EqualFold(strings.TrimSuffix(mirrorURL.Hostname(), "."), defaultTFDownloadHost) {
		return fmt.Errorf("a custom --tf-download-url is required when Terraform mirror credentials are set")
	}
	return nil
}

// ToAllowCommandNames parse AllowCommands into a slice of CommandName
func (u UserConfig) ToAllowCommandNames() ([]command.Name, error) {
	var allowCommands []command.Name
	var hasAll bool
	for input := range strings.SplitSeq(u.AllowCommands, ",") {
		if input == "" {
			continue
		}
		if input == "all" {
			hasAll = true
			continue
		}
		cmd, err := command.ParseCommandName(input)
		if err != nil {
			return nil, err
		}
		allowCommands = append(allowCommands, cmd)
	}
	if hasAll {
		// Preserve the comment permissions of existing deployments using all.
		allowed := make([]command.Name, 0, len(command.AllCommentCommands))
		for _, cmd := range command.AllCommentCommands {
			if !cmd.IsInspection() || slices.Contains(allowCommands, cmd) {
				allowed = append(allowed, cmd)
			}
		}
		return allowed, nil
	}
	return allowCommands, nil
}

// ToBlockedExtraArgs parses BlockedExtraArgs into the flags the operator
// blocks in addition to events.DefaultBlockedExtraArgs, which the comment
// parser always enforces. It returns nil when no extra flags are configured.
func (u UserConfig) ToBlockedExtraArgs() []string {
	var args []string
	for arg := range strings.SplitSeq(u.BlockedExtraArgs, ",") {
		if trimmed := strings.TrimSpace(arg); trimmed != "" {
			args = append(args, trimmed)
		}
	}
	return args
}

// ToWebhookHttpHeaders parses WebhookHttpHeaders into a map of HTTP headers.
func (u UserConfig) ToWebhookHttpHeaders() (map[string][]string, error) {
	if u.WebhookHttpHeaders == "" {
		return nil, nil
	}

	var m map[string]any
	err := json.Unmarshal([]byte(u.WebhookHttpHeaders), &m)
	if err != nil {
		return nil, err
	}
	headers := make(map[string][]string)
	for name, rawValue := range m {
		switch val := rawValue.(type) {
		case []any:
			for _, v := range val {
				s, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("expected string array element, got %T", v)
				}
				headers[name] = append(headers[name], s)
			}
		case string:
			headers[name] = []string{val}
		default:
			return nil, fmt.Errorf("expected string or array, got %T", val)
		}
	}
	return headers, nil
}

// ToLogLevel returns the LogLevel object corresponding to the user-passed
// log level.
func (u UserConfig) ToLogLevel() logging.LogLevel {
	switch u.LogLevel {
	case "debug":
		return logging.Debug
	case "info":
		return logging.Info
	case "warn":
		return logging.Warn
	case "error":
		return logging.Error
	}
	return logging.Info
}
