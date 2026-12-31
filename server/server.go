// Copyright 2017 HootSuite Media Inc.
// SPDX-License-Identifier: Apache-2.0
// Modified hereafter by contributors to runatlantis/atlantis.

// Package server handles the web server and executing commands that come in
// via webhooks.
package server

import (
	"context"
	"crypto/tls"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/pprof"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/hashicorp/go-version"
	"github.com/mitchellh/go-homedir"
	tally "github.com/uber-go/tally/v4"
	prometheus "github.com/uber-go/tally/v4/prometheus"
	"github.com/urfave/negroni/v3"

	"github.com/runatlantis/atlantis/server/core/boltdb"
	cfg "github.com/runatlantis/atlantis/server/core/config"
	"github.com/runatlantis/atlantis/server/core/config/valid"
	"github.com/runatlantis/atlantis/server/core/db"
	"github.com/runatlantis/atlantis/server/core/drift"
	"github.com/runatlantis/atlantis/server/core/redis"
	"github.com/runatlantis/atlantis/server/core/sqlstore"
	"github.com/runatlantis/atlantis/server/core/terraform/tfclient"
	"github.com/runatlantis/atlantis/server/core/terragrunt"
	"github.com/runatlantis/atlantis/server/jobs"
	"github.com/runatlantis/atlantis/server/metrics"
	"github.com/runatlantis/atlantis/server/scheduled"

	"github.com/gorilla/mux"
	"github.com/runatlantis/atlantis/server/controllers"
	events_controllers "github.com/runatlantis/atlantis/server/controllers/events"
	"github.com/runatlantis/atlantis/server/controllers/web_templates"
	"github.com/runatlantis/atlantis/server/controllers/websocket"
	"github.com/runatlantis/atlantis/server/core/artifacts"
	"github.com/runatlantis/atlantis/server/core/locking"
	"github.com/runatlantis/atlantis/server/core/runtime"
	"github.com/runatlantis/atlantis/server/core/runtime/policy"
	"github.com/runatlantis/atlantis/server/core/terraform"
	"github.com/runatlantis/atlantis/server/events"
	"github.com/runatlantis/atlantis/server/events/command"
	"github.com/runatlantis/atlantis/server/events/models"
	"github.com/runatlantis/atlantis/server/events/vcs"
	"github.com/runatlantis/atlantis/server/events/vcs/azuredevops"
	"github.com/runatlantis/atlantis/server/events/vcs/bitbucketcloud"
	"github.com/runatlantis/atlantis/server/events/vcs/bitbucketserver"
	"github.com/runatlantis/atlantis/server/events/vcs/common"
	"github.com/runatlantis/atlantis/server/events/vcs/gitea"
	"github.com/runatlantis/atlantis/server/events/vcs/github"
	"github.com/runatlantis/atlantis/server/events/vcs/gitlab"
	"github.com/runatlantis/atlantis/server/events/webhooks"
	"github.com/runatlantis/atlantis/server/i18n"
	"github.com/runatlantis/atlantis/server/logging"
)

const (
	// LockViewRouteName is the named route in mux.Router for the lock view.
	// The route can be retrieved by this name, ex:
	//   mux.Router.Get(LockViewRouteName)
	LockViewRouteName = "lock-detail"
	// LockViewRouteIDQueryParam is the query parameter needed to construct the lock view
	// route. ex:
	//   mux.Router.Get(LockViewRouteName).URL(LockViewRouteIDQueryParam, "my id")
	LockViewRouteIDQueryParam = "id"
	// ProjectJobsViewRouteName is the named route in mux.Router for the log stream view.
	ProjectJobsViewRouteName = "project-jobs-detail"
	// binDirName is the name of the directory inside our data dir where
	// we download binaries.
	BinDirName = "bin"
	// terraformPluginCacheDir is the name of the dir inside our data dir
	// where we tell terraform to cache plugins and modules.
	TerraformPluginCacheDirName = "plugin-cache"
)

// Server runs the Atlantis web server.
type Server struct {
	AtlantisVersion                string
	AtlantisURL                    *url.URL
	Router                         *mux.Router
	Port                           int
	PostWorkflowHooksCommandRunner *events.DefaultPostWorkflowHooksCommandRunner
	PreWorkflowHooksCommandRunner  *events.DefaultPreWorkflowHooksCommandRunner
	CommandRunner                  *events.DefaultCommandRunner
	Logger                         logging.SimpleLogging
	StatsScope                     tally.Scope
	StatsReporter                  tally.BaseStatsReporter
	StatsCloser                    io.Closer
	Locker                         locking.Locker
	ApplyLocker                    locking.ApplyLocker
	VCSEventsController            *events_controllers.VCSEventsController
	GithubAppController            *controllers.GithubAppController
	LocksController                *controllers.LocksController
	StatusController               *controllers.StatusController
	JobsController                 *controllers.JobsController
	APIController                  *controllers.APIController
	IndexTemplate                  web_templates.TemplateWriter
	LockDetailTemplate             web_templates.TemplateWriter
	ProjectJobsTemplate            web_templates.TemplateWriter
	ProjectJobsErrorTemplate       web_templates.TemplateWriter
	SSLCertFile                    string
	SSLKeyFile                     string
	CertLastRefreshTime            time.Time
	KeyLastRefreshTime             time.Time
	SSLCert                        *tls.Certificate
	Drainer                        *events.Drainer
	WebAuthentication              bool
	WebUsername                    string
	WebPassword                    string
	ProjectCmdOutputHandler        jobs.ProjectCommandOutputHandler
	ScheduledExecutorService       *scheduled.ExecutorService
	DisableGlobalApplyLock         bool
	EnableProfilingAPI             bool
	Experiments                    []string
	database                       db.Database
}

// Config holds config for server that isn't passed in by the user.
type Config struct {
	AllowForkPRsFlag          string
	AtlantisURLFlag           string
	AtlantisVersion           string
	DefaultTFDistributionFlag string
	DefaultTFVersionFlag      string
	RepoConfigJSONFlag        string
	SilenceForkPRErrorsFlag   string
}

// WebhookConfig is nested within UserConfig. It's used to configure webhooks.
type WebhookConfig struct {
	// Event is the type of event we should send this webhook for, ex. apply.
	Event string `mapstructure:"event"`
	// WorkspaceRegex is a regex that is used to match against the workspace
	// that is being modified for this event. If the regex matches, we'll
	// send the webhook, ex. "production.*".
	WorkspaceRegex string `mapstructure:"workspace-regex"`
	// BranchRegex is a regex that is used to match against the base branch
	// that is being modified for this event. If the regex matches, we'll
	// send the webhook, ex. "main.*".
	BranchRegex string `mapstructure:"branch-regex"`
	// Kind is the type of webhook we should send, ex. slack or http.
	Kind string `mapstructure:"kind"`
	// Channel is the channel to send this webhook to. It only applies to
	// slack webhooks. Should be without '#'.
	Channel string `mapstructure:"channel"`
	// URL is the URL where to deliver this webhook. It only applies to
	// http webhooks.
	URL string `mapstructure:"url"`
}

//go:embed static
var staticAssets embed.FS

// ignoredDurableDataWarning is logged when storage is not configured but the
// data directory holds a durable-storage database. The server starts on its
// legacy backend and never reads that database.
const ignoredDurableDataWarning = "data directory contains durable-storage data that this server ignores because storage is not configured, " +
	"locks and plans recorded there are not used"

// NewServer returns a new server. If there are issues starting the server or
// its dependencies an error will be returned. This is like the main() function
// for the server CLI command because it injects all the dependencies.
func NewServer(userConfig UserConfig, config Config) (*Server, error) {
	if err := userConfig.ValidateExperiments(); err != nil {
		return nil, err
	}
	if err := userConfig.ValidateTFDownloadMirror(); err != nil {
		return nil, err
	}
	ignoredDurableData := false
	if userConfig.Storage != nil {
		userConfig.SharePlanDir = ""
	} else if _, err := os.Stat(filepath.Join(userConfig.DataDir, "atlantis.sqlite")); err == nil {
		ignoredDurableData = true
	}
	logging.SuppressDefaultLogging()
	logger, err := logging.NewStructuredLoggerFromLevel(userConfig.ToLogLevel())

	if err != nil {
		return nil, err
	}
	if ignoredDurableData {
		logger.Warn(ignoredDurableDataWarning)
	}

	var supportedVCSHosts []models.VCSHostType
	var githubClient github.IGithubClient
	var githubAppEnabled bool
	var githubConfig github.Config
	var githubCredentials github.Credentials
	var gitlabClient *gitlab.Client
	var bitbucketCloudClient *bitbucketcloud.Client
	var bitbucketServerClient *bitbucketserver.Client
	var azuredevopsClient *azuredevops.Client
	var giteaClient *gitea.Client

	policyChecksEnabled := false
	if userConfig.EnablePolicyChecksFlag {
		logger.Info("Policy Checks are enabled")
		policyChecksEnabled = true
	}

	allowCommands, err := userConfig.ToAllowCommandNames()
	if err != nil {
		return nil, err
	}
	disableApply := !slices.Contains(allowCommands, command.Apply)

	parserValidator := &cfg.ParserValidator{}

	globalCfg := valid.NewGlobalCfgFromArgs(
		valid.GlobalCfgArgs{
			PolicyCheckEnabled: userConfig.EnablePolicyChecksFlag,
			DurableStorage:     userConfig.Storage != nil,
		})
	if userConfig.RepoConfig != "" {
		globalCfg, err = parserValidator.ParseGlobalCfg(userConfig.RepoConfig, globalCfg)
		if err != nil {
			return nil, fmt.Errorf("parsing %s file: %w", userConfig.RepoConfig, err)
		}
	} else if userConfig.RepoConfigJSON != "" {
		globalCfg, err = parserValidator.ParseGlobalCfgJSON(userConfig.RepoConfigJSON, globalCfg)
		if err != nil {
			return nil, fmt.Errorf("parsing --%s: %w", config.RepoConfigJSONFlag, err)
		}
	}

	if globalCfg.ExternalStores.PlanStore.Type != "" && userConfig.Storage != nil {
		return nil, fmt.Errorf("storage cannot be combined with external_stores.plan_store")
	}
	statsScope, statsReporter, closer, err := metrics.NewScope(globalCfg.Metrics, logger, userConfig.StatsNamespace)

	if err != nil {
		return nil, fmt.Errorf("instantiating metrics scope: %w", err)
	}

	if userConfig.GithubUser != "" || userConfig.GithubAppID != 0 {
		if userConfig.GithubAllowMergeableBypassApply {
			githubConfig = github.Config{
				AllowMergeableBypassApply: true,
			}
		}
		supportedVCSHosts = append(supportedVCSHosts, models.Github)
		if userConfig.GithubUser != "" {
			githubCredentials = &github.UserCredentials{
				User:      userConfig.GithubUser,
				Token:     userConfig.GithubToken,
				TokenFile: userConfig.GithubTokenFile,
			}
		} else if userConfig.GithubAppID != 0 && userConfig.GithubAppKeyFile != "" {
			privateKey, err := os.ReadFile(userConfig.GithubAppKeyFile)
			if err != nil {
				return nil, err
			}
			githubCredentials = &github.AppCredentials{
				AppID:          userConfig.GithubAppID,
				InstallationID: userConfig.GithubAppInstallationID,
				Key:            privateKey,
				Hostname:       userConfig.GithubHostname,
				AppSlug:        userConfig.GithubAppSlug,
			}
			githubAppEnabled = true
		} else if userConfig.GithubAppID != 0 && userConfig.GithubAppKey != "" {
			githubCredentials = &github.AppCredentials{
				AppID:          userConfig.GithubAppID,
				InstallationID: userConfig.GithubAppInstallationID,
				Key:            []byte(userConfig.GithubAppKey),
				Hostname:       userConfig.GithubHostname,
				AppSlug:        userConfig.GithubAppSlug,
			}
			githubAppEnabled = true
		}

		var err error
		rawGithubClient, err := github.New(userConfig.GithubHostname, githubCredentials, githubConfig, userConfig.MaxCommentsPerCommand, logger)
		if err != nil {
			return nil, err
		}

		githubClient = github.NewInstrumentedGithubClient(rawGithubClient, statsScope, logger)
	}
	if userConfig.GitlabUser != "" {
		supportedVCSHosts = append(supportedVCSHosts, models.Gitlab)
		var err error

		gitlabGroupAllowlistChecker, err := command.NewTeamAllowlistChecker(userConfig.GitlabGroupAllowlist)
		if err != nil {
			return nil, err
		}

		gitlabGroups := slices.Concat(gitlabGroupAllowlistChecker.AllTeams(), globalCfg.PolicySets.AllTeams())
		slices.Sort(gitlabGroups)
		gitlabClient, err = gitlab.New(userConfig.GitlabHostname, userConfig.GitlabToken, slices.Compact(gitlabGroups), logger)
		if err != nil {
			return nil, err
		}
		gitlabClient.StatusRetryEnabled = userConfig.GitlabStatusRetryEnabled
	}
	if userConfig.BitbucketUser != "" {
		if userConfig.BitbucketBaseURL == bitbucketcloud.BaseURL {
			supportedVCSHosts = append(supportedVCSHosts, models.BitbucketCloud)
			bitbucketCloudClient = bitbucketcloud.New(
				http.DefaultClient,
				userConfig.BitbucketUser,
				userConfig.BitbucketToken,
				userConfig.BitbucketApiUser,
				userConfig.AtlantisURL)
		} else {
			supportedVCSHosts = append(supportedVCSHosts, models.BitbucketServer)
			var err error
			bitbucketServerClient, err = bitbucketserver.NewClient(
				http.DefaultClient,
				userConfig.BitbucketUser,
				userConfig.BitbucketToken,
				userConfig.BitbucketBaseURL,
				userConfig.AtlantisURL)
			if err != nil {
				return nil, fmt.Errorf("setting up Bitbucket Server client: %w", err)
			}
		}
	}
	if userConfig.AzureDevopsUser != "" {
		supportedVCSHosts = append(supportedVCSHosts, models.AzureDevops)

		var err error
		azuredevopsClient, err = azuredevops.New(userConfig.AzureDevOpsHostname, userConfig.AzureDevopsUser, userConfig.AzureDevopsToken)
		if err != nil {
			return nil, err
		}
	}
	if userConfig.GiteaToken != "" {
		supportedVCSHosts = append(supportedVCSHosts, models.Gitea)

		giteaClient, err = gitea.New(userConfig.GiteaBaseURL, userConfig.GiteaUser, userConfig.GiteaToken, userConfig.GiteaPageSize, logger)
		if err != nil {
			fmt.Println("error setting up gitea client", "error", err)
			return nil, fmt.Errorf("setting up Gitea client: %w", err)
		} else {
			logger.Info("gitea client configured successfully")
		}
	}

	var supportedVCSHostsStr []string
	for _, host := range supportedVCSHosts {
		supportedVCSHostsStr = append(supportedVCSHostsStr, host.String())
	}

	logger.Info("Supported VCS Hosts: %s", strings.Join(supportedVCSHostsStr, ", "))

	home, err := homedir.Dir()
	if err != nil {
		return nil, fmt.Errorf("getting home dir to write ~/.git-credentials file: %w", err)
	}

	if userConfig.WriteGitCreds {
		if userConfig.GithubUser != "" {
			if err := common.WriteGitCreds(userConfig.GithubUser, userConfig.GithubToken, userConfig.GithubHostname, home, logger, false); err != nil {
				return nil, err
			}
		}
		if userConfig.GitlabUser != "" {
			if err := common.WriteGitCreds(userConfig.GitlabUser, userConfig.GitlabToken, userConfig.GitlabHostname, home, logger, false); err != nil {
				return nil, err
			}
		}
		if userConfig.BitbucketUser != "" {
			// The default BitbucketBaseURL is https://api.bitbucket.org which can't actually be used for git
			// so we override it here only if it's that to be bitbucket.org
			bitbucketBaseURL := userConfig.BitbucketBaseURL
			if bitbucketBaseURL == "https://api.bitbucket.org" {
				bitbucketBaseURL = "bitbucket.org"
			}
			if err := common.WriteGitCreds(userConfig.BitbucketUser, userConfig.BitbucketToken, bitbucketBaseURL, home, logger, false); err != nil {
				return nil, err
			}
		}
		if userConfig.AzureDevopsUser != "" {
			if err := common.WriteGitCreds(userConfig.AzureDevopsUser, userConfig.AzureDevopsToken, "dev.azure.com", home, logger, false); err != nil {
				return nil, err
			}
		}
		if userConfig.GiteaUser != "" {
			if err := common.WriteGitCreds(userConfig.GiteaUser, userConfig.GiteaToken, userConfig.GiteaBaseURL, home, logger, false); err != nil {
				return nil, err
			}
		}
	}

	// default the project files used to generate the module index to the autoplan-file-list if autoplan-modules is true
	// but no files are specified
	if userConfig.AutoplanModules && userConfig.AutoplanModulesFromProjects == "" {
		userConfig.AutoplanModulesFromProjects = userConfig.AutoplanFileList
	}

	var webhooksConfig []webhooks.Config
	for _, c := range userConfig.Webhooks {
		config := webhooks.Config{
			Channel:        c.Channel,
			BranchRegex:    c.BranchRegex,
			Event:          c.Event,
			Kind:           c.Kind,
			WorkspaceRegex: c.WorkspaceRegex,
			URL:            c.URL,
		}
		webhooksConfig = append(webhooksConfig, config)
	}
	webhookHeaders, err := userConfig.ToWebhookHttpHeaders()
	if err != nil {
		return nil, fmt.Errorf("parsing webhook http headers: %w", err)
	}
	webhookClients := webhooks.Clients{
		Slack: webhooks.NewSlackClient(userConfig.SlackToken),
		Http:  &webhooks.HttpClient{Client: http.DefaultClient, Headers: webhookHeaders},
	}
	webhooksManager, err := webhooks.NewMultiWebhookSender(webhooksConfig, webhookClients)
	if err != nil {
		return nil, fmt.Errorf("initializing webhooks: %w", err)
	}
	vcsClient := vcs.NewClientProxy(githubClient, gitlabClient, bitbucketCloudClient, bitbucketServerClient, azuredevopsClient, giteaClient)
	commitStatusUpdater := &events.DefaultCommitStatusUpdater{Client: vcsClient, StatusName: userConfig.VCSStatusName}

	binDir, err := mkSubDir(userConfig.DataDir, BinDirName)

	if err != nil {
		return nil, err
	}

	cacheDir, err := mkSubDir(userConfig.DataDir, TerraformPluginCacheDirName)

	if err != nil {
		return nil, err
	}

	parsedURL, err := ParseAtlantisURL(userConfig.AtlantisURL)
	if err != nil {
		return nil, fmt.Errorf("parsing --%s flag %q: %w", config.AtlantisURLFlag, userConfig.AtlantisURL, err)
	}

	underlyingRouter := mux.NewRouter()
	router := &Router{
		AtlantisURL:               parsedURL,
		LockViewRouteIDQueryParam: LockViewRouteIDQueryParam,
		LockViewRouteName:         LockViewRouteName,
		ProjectJobsViewRouteName:  ProjectJobsViewRouteName,
		Underlying:                underlyingRouter,
	}

	var projectCmdOutputHandler jobs.ProjectCommandOutputHandler

	if userConfig.TFEToken != "" && !userConfig.TFELocalExecutionMode {
		// When TFE is enabled and using remote execution mode log streaming is not necessary.
		projectCmdOutputHandler = &jobs.NoopProjectOutputHandler{}
	} else {
		projectCmdOutput := make(chan *jobs.ProjectCmdOutputLine)
		projectCmdOutputHandler = jobs.NewAsyncProjectCommandOutputHandler(
			projectCmdOutput,
			logger,
		)
	}

	apiAuth := terraform.APIAuth{
		Username:    userConfig.TFDownloadUsername,
		Password:    userConfig.TFDownloadPassword,
		BearerToken: userConfig.TFDownloadToken,
	}
	distribution := terraform.NewDistribution(userConfig.DefaultTFDistribution, userConfig.TFDownloadURL, apiAuth)

	terraformClient, err := tfclient.NewClient(
		logger,
		distribution,
		binDir,
		cacheDir,
		userConfig.TFEToken,
		userConfig.TFEHostname,
		userConfig.DefaultTFVersion,
		config.DefaultTFVersionFlag,
		userConfig.TFDownloadURL,
		userConfig.TFDownload,
		userConfig.UseTFPluginCache,
		projectCmdOutputHandler)
	// The flag.Lookup call is to detect if we're running in a unit test. If we
	// are, then we don't error out because we don't have/want terraform
	// installed on our CI system where the unit tests run.
	if err != nil && flag.Lookup("test.v") == nil {
		return nil, fmt.Errorf("initializing %s: %w", userConfig.DefaultTFDistribution, err)
	}

	// Stays a nil interface when Terragrunt support is off.
	var terragruntUnitFinder events.TerragruntUnitFinder
	if userConfig.EnableTerragrunt {
		var terragruntBinary *terragrunt.Binary
		terragruntBinary, err = terragrunt.NewBinary(userConfig.TerragruntVersion, binDir, userConfig.TerragruntDownloadURL, userConfig.TFDownload)
		if err != nil {
			return nil, fmt.Errorf("initializing terragrunt: %w", err)
		}
		terragruntBinary.UseMirrorAuth(terraform.APIAuth{
			Username:    userConfig.TerragruntDownloadUsername,
			Password:    userConfig.TerragruntDownloadPassword,
			BearerToken: userConfig.TerragruntDownloadToken,
		})
		if terraformClient != nil {
			terraformClient.EnableTerragrunt(terragruntBinary)
		}
		terragruntUnitFinder = &terragrunt.Finder{Binary: terragruntBinary}
		// Resolve it now, like the default Terraform version, so that a missing
		// binary or a failed download shows in the logs at startup.
		go func() {
			if _, err := terragruntBinary.Path(logger); err != nil {
				logger.Err("resolving terragrunt: %s", err)
			}
		}()
	}
	markdownRenderer := events.NewMarkdownRenderer(
		gitlabClient.SupportsCommonMark(),
		userConfig.DisableApplyAll,
		disableApply,
		userConfig.DisableMarkdownFolding,
		userConfig.DisableRepoLocking,
		userConfig.EnableDiffMarkdownFormat,
		userConfig.MarkdownTemplateOverridesDir,
		userConfig.ExecutableName,
		userConfig.HideUnchangedPlanComments,
		userConfig.QuietPolicyChecks,
		i18n.TranslatorConfig{
			LanguageCode: userConfig.Language,
			CatalogPath:  userConfig.LanguageConfigFile,
		},
	)

	var lockingClient locking.Locker
	var applyLockingClient locking.ApplyLocker
	var database db.Database

	dbtype := userConfig.LockingDBType
	if userConfig.Storage != nil {
		dbtype = "durable"
	}
	switch dbtype {
	case "redis":
		var clusterAddrs []string
		if userConfig.RedisClusterAddresses != "" {
			for addr := range strings.SplitSeq(userConfig.RedisClusterAddresses, ",") {
				trimmed := strings.TrimSpace(addr)
				if trimmed == "" {
					continue
				}
				clusterAddrs = append(clusterAddrs, trimmed)
			}
		}
		switch {
		case len(clusterAddrs) > 0:
			logger.Info("Utilizing Redis DB in cluster mode, addresses: %s", strings.Join(clusterAddrs, ", "))
		default:
			logger.Info("Utilizing Redis DB in single-node mode, host: %s, port: %d", userConfig.RedisHost, userConfig.RedisPort)
		}
		database, err = redis.NewWithConfig(redis.Config{
			Hostname:           userConfig.RedisHost,
			Port:               userConfig.RedisPort,
			Password:           userConfig.RedisPassword,
			Username:           userConfig.RedisUsername,
			TLSEnabled:         userConfig.RedisTLSEnabled,
			InsecureSkipVerify: userConfig.RedisInsecureSkipVerify,
			DB:                 userConfig.RedisDB,
			ClusterAddresses:   clusterAddrs,
		})
		if err != nil {
			return nil, err
		}
	case "durable":
		logger.Warn("using experimental durable storage")
		database, err = sqlstore.OpenServer(userConfig.DataDir)
		if err != nil {
			return nil, err
		}
	case "", "boltdb":
		logger.Info("Utilizing BoltDB")
		logger.Warn(boltDBDeprecationWarning)
		database, err = boltdb.New(userConfig.DataDir)
		if err != nil {
			return nil, err
		}
	}

	durableStore, _ := database.(*sqlstore.Store)
	var execution *events.ExecutionCoordinator
	var jobService *jobs.Service
	if durableStore != nil {
		// A previous server can leave Terraform children running.
		if err := durableStore.MarkPreviousExecutionsUncertain(); err != nil {
			_ = database.Close()
			return nil, err
		}
		execution = &events.ExecutionCoordinator{Store: durableStore}
		jobService = &jobs.Service{Store: durableStore}
		commitStatusUpdater.ClaimCheck = durableStore.CheckClaim
	}
	noOpLocker := locking.NewNoOpLocker()
	if userConfig.DisableRepoLocking {
		logger.Info("Repo Locking is disabled")
		lockingClient = noOpLocker
	} else {
		lockingClient = locking.NewClient(database)
	}
	disableGlobalApplyLock := userConfig.DisableGlobalApplyLock

	applyLockingClient = locking.NewApplyClient(database, disableApply, disableGlobalApplyLock)
	workingDirLocker := events.NewDefaultWorkingDirLocker()

	fileWorkspace := &events.FileWorkspace{
		InstanceScoped:    durableStore != nil,
		DataDir:           userConfig.DataDir,
		LocalSharePlanDir: userConfig.SharePlanDir,
		CheckoutMerge:     userConfig.CheckoutStrategy == "merge",
		CheckoutDepth:     userConfig.CheckoutDepth,
		GithubAppEnabled:  githubAppEnabled,
	}

	var workingDir events.WorkingDir = fileWorkspace

	scheduledExecutorService := scheduled.NewExecutorService(
		statsScope,
		logger,
	)

	// provide fresh tokens before clone from the GitHub Apps integration, proxy workingDir
	if githubAppEnabled {
		if !userConfig.WriteGitCreds {
			return nil, errors.New("github App requires --write-git-creds to support cloning")
		}
		workingDir = &events.GithubAppWorkingDir{
			WorkingDir:     workingDir,
			Credentials:    githubCredentials,
			GithubHostname: userConfig.GithubHostname,
		}

		githubAppTokenRotator := github.NewTokenRotator(logger, githubCredentials, userConfig.GithubHostname, "x-access-token", home)
		tokenJd, err := githubAppTokenRotator.GenerateJob()
		if err != nil {
			return nil, fmt.Errorf("could not write credentials: %w", err)
		}
		scheduledExecutorService.AddJob(tokenJd)
	}

	if userConfig.GithubUser != "" && userConfig.GithubTokenFile != "" && userConfig.WriteGitCreds {
		githubTokenRotator := github.NewTokenRotator(logger, githubCredentials, userConfig.GithubHostname, userConfig.GithubUser, home)
		tokenJd, err := githubTokenRotator.GenerateJob()
		if err != nil {
			return nil, fmt.Errorf("could not write credentials: %w", err)
		}
		scheduledExecutorService.AddJob(tokenJd)
	}

	projectLocker := &events.DefaultProjectLocker{
		Locker:         lockingClient,
		NoOpLocker:     noOpLocker,
		VCSClient:      vcsClient,
		ExecutableName: userConfig.ExecutableName,
	}
	deleteLockCommand := &events.DefaultDeleteLockCommand{
		Execution:        execution,
		Locker:           lockingClient,
		WorkingDir:       workingDir,
		WorkingDirLocker: workingDirLocker,
		Database:         database,
	}

	if execution != nil {
		deleteLockCommand.DeleteSavedPlans = fileWorkspace.DeletePlans
	}

	eventParser := &events.EventParser{
		GithubUser:         userConfig.GithubUser,
		GithubToken:        userConfig.GithubToken,
		GithubTokenFile:    userConfig.GithubTokenFile,
		GitlabUser:         userConfig.GitlabUser,
		GitlabToken:        userConfig.GitlabToken,
		GitlabHostname:     userConfig.GitlabHostname,
		GithubHostname:     userConfig.GithubHostname,
		GiteaUser:          userConfig.GiteaUser,
		GiteaToken:         userConfig.GiteaToken,
		AllowDraftPRs:      userConfig.PlanDrafts,
		BitbucketUser:      userConfig.BitbucketUser,
		BitbucketToken:     userConfig.BitbucketToken,
		BitbucketServerURL: userConfig.BitbucketBaseURL,
		AzureDevopsUser:    userConfig.AzureDevopsUser,
		AzureDevopsToken:   userConfig.AzureDevopsToken,
	}
	livePullHeadFetcher := &events.DefaultLivePullHeadFetcher{
		EventParser:               eventParser,
		GithubPullGetter:          githubClient,
		GitlabMergeRequestGetter:  gitlabClient,
		AzureDevopsPullGetter:     azuredevopsClient,
		GiteaPullGetter:           giteaClient,
		BitbucketCloudPullGetter:  bitbucketCloudClient,
		BitbucketServerPullGetter: bitbucketServerClient,
	}
	commentParser := events.NewCommentParser(
		userConfig.GithubUser,
		userConfig.GitlabUser,
		userConfig.GiteaUser,
		userConfig.BitbucketUser,
		userConfig.AzureDevopsUser,
		userConfig.ExecutableName,
		allowCommands,
		userConfig.ToBlockedExtraArgs(),
	)
	commentParser.UnlockRecoveryEnabled = execution != nil
	defaultTfDistribution := distribution
	terraformBinDir := binDir

	var defaultTfVersion *version.Version
	if userConfig.DefaultTFVersion != "" {
		defaultTfVersion, err = version.NewVersion(userConfig.DefaultTFVersion)
		if err != nil {
			return nil, err
		}
	}

	if terraformClient != nil {
		defaultTfDistribution = terraformClient.DefaultDistribution()
		defaultTfVersion = terraformClient.DefaultVersion()
		terraformBinDir = terraformClient.TerraformBinDir()
	}

	pendingPlanFinder := &events.DefaultPendingPlanFinder{
		Log:               logger,
		DataDir:           userConfig.DataDir,
		LocalSharePlanDir: userConfig.SharePlanDir,
	}
	runStepRunner := &runtime.RunStepRunner{
		TerraformExecutor:       terraformClient,
		DefaultTFDistribution:   defaultTfDistribution,
		DefaultTFVersion:        defaultTfVersion,
		TerraformBinDir:         terraformBinDir,
		ProjectCmdOutputHandler: projectCmdOutputHandler,
	}
	if userConfig.UseTFPluginCache {
		runStepRunner.TerraformPluginCacheDir = cacheDir
	}
	drainer := &events.Drainer{}
	if execution != nil {
		execution.Drainer = drainer
	}
	statusController := &controllers.StatusController{
		Logger:          logger,
		Drainer:         drainer,
		AtlantisVersion: config.AtlantisVersion,
	}
	preWorkflowHooksCommandRunner := &events.DefaultPreWorkflowHooksCommandRunner{
		VCSClient:        vcsClient,
		GlobalCfg:        globalCfg,
		WorkingDirLocker: workingDirLocker,
		WorkingDir:       workingDir,
		PreWorkflowHookRunner: runtime.DefaultPreWorkflowHookRunner{
			OutputHandler: projectCmdOutputHandler,
		},
		CommitStatusUpdater: commitStatusUpdater,
		Router:              router,
	}
	postWorkflowHooksCommandRunner := &events.DefaultPostWorkflowHooksCommandRunner{
		VCSClient:        vcsClient,
		GlobalCfg:        globalCfg,
		WorkingDirLocker: workingDirLocker,
		WorkingDir:       workingDir,
		PostWorkflowHookRunner: runtime.DefaultPostWorkflowHookRunner{
			OutputHandler: projectCmdOutputHandler,
		},
		CommitStatusUpdater: commitStatusUpdater,
		Router:              router,
	}
	var planStore runtime.PlanStore
	var durablePlans *artifacts.PlanService
	if durableStore != nil {
		// Steps use local files. Durable plans are saved around them.
		planStore = &runtime.LocalPlanStore{}
		durablePlans = &artifacts.PlanService{Records: durableStore}
	} else if userConfig.EnableExternalStores {
		psCfg := globalCfg.ExternalStores.PlanStore
		if psCfg.Type == "" {
			return nil, fmt.Errorf("--enable-external-stores is set but no external_stores.plan_store.type is configured in the server-side repo config")
		}
		switch psCfg.Type {
		case "s3":
			logger.Info("initializing S3 plan store (bucket=%s, region=%s)", psCfg.S3.Bucket, psCfg.S3.Region)
			planStore, err = runtime.NewS3PlanStore(runtime.S3PlanStoreConfig{
				Bucket:         psCfg.S3.Bucket,
				Region:         psCfg.S3.Region,
				Prefix:         psCfg.S3.Prefix,
				Endpoint:       psCfg.S3.Endpoint,
				ForcePathStyle: psCfg.S3.ForcePathStyle,
				Profile:        psCfg.S3.Profile,
			}, logger)
			if err != nil {
				return nil, fmt.Errorf("initializing S3 plan store: %w", err)
			}
		default:
			return nil, fmt.Errorf("unsupported plan store type %q", psCfg.Type)
		}
	} else {
		local := &runtime.LocalPlanStore{}
		// A plan store dir outside the data dir survives the loss of a
		// checkout, so plans there can be recovered after a restart even
		// without an external store.
		if userConfig.SharePlanDir != "" && filepath.Clean(userConfig.SharePlanDir) != filepath.Clean(userConfig.DataDir) {
			local.SeparatePlanDir = userConfig.SharePlanDir
		}
		planStore = local
	}

	deleteLockCommand.PlanStore = planStore
	deleteLockCommand.DurablePlans = durablePlans

	pullClosedWorker := &events.PullClosedExecutor{
		Execution: execution, Locker: lockingClient, WorkingDir: workingDir, Database: database,
		PullClosedTemplate: &events.PullClosedEventTemplate{}, LogStreamResourceCleaner: projectCmdOutputHandler, VCSClient: vcsClient, PlanStore: planStore,
	}
	pullClosedExecutor := events.NewInstrumentedPullClosedExecutor(statsScope, logger, pullClosedWorker)
	if execution != nil {
		execution.CloseCleanup = pullClosedWorker.CleanUpClaimed
	}

	projectFinder := &events.DefaultProjectFinder{}
	projectCommandBuilder := events.NewInstrumentedProjectCommandBuilder(
		logger,
		policyChecksEnabled,
		parserValidator,
		projectFinder,
		vcsClient,
		workingDir,
		workingDirLocker,
		globalCfg,
		pendingPlanFinder,
		commentParser,
		userConfig.SkipCloneNoChanges,
		userConfig.EnableRegExpCmd,
		userConfig.Automerge,
		userConfig.ParallelPlan,
		userConfig.ParallelApply,
		userConfig.AutoplanModulesFromProjects,
		userConfig.AutoplanFileList,
		userConfig.RestrictFileList,
		userConfig.DefaultTFDistribution,
		userConfig.SilenceNoProjects,
		userConfig.IncludeGitUntrackedFiles,
		userConfig.AutoDiscoverModeFlag,
		statsScope,
		terraformClient,
		planStore,
		durablePlans,
		userConfig.SharePlanDir,
		terragruntUnitFinder,
	)

	showStepRunner, err := runtime.NewShowStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion)

	if err != nil {
		return nil, fmt.Errorf("initializing show step runner: %w", err)
	}

	policyCheckStepRunner, err := runtime.NewPolicyCheckStepRunner(
		defaultTfDistribution,
		defaultTfVersion,
		policy.NewConfTestExecutorWorkflow(logger, binDir, &policy.ConfTestGoGetterVersionDownloader{}),
	)

	if err != nil {
		return nil, fmt.Errorf("initializing policy check step runner: %w", err)
	}

	applyRequirementHandler := &events.DefaultCommandRequirementHandler{
		WorkingDir:    workingDir,
		VCSStatusName: userConfig.VCSStatusName,
		ProjectImpactResolver: events.NewUndivergedProjectImpactResolver(
			parserValidator,
			projectFinder,
			globalCfg,
			userConfig.AutoplanModulesFromProjects,
			userConfig.AutoplanFileList,
			userConfig.AutoDiscoverModeFlag,
			terragruntUnitFinder,
		),
	}

	var cancellationTracker events.CancellationTracker = events.NewCancellationTracker()
	if durableStore != nil {
		cancellationTracker = &events.DurableCancellationTracker{Store: durableStore}
	}

	varFileAllowlistChecker, err := events.NewVarFileAllowlistChecker(userConfig.VarFileAllowlist)
	if err != nil {
		return nil, err
	}

	projectCommandRunner := &events.DefaultProjectCommandRunner{
		Jobs:                    jobService,
		Execution:               execution,
		VcsClient:               vcsClient,
		VarFileAllowlistChecker: varFileAllowlistChecker,
		Locker:                  projectLocker,
		LockURLGenerator:        router,
		Logger:                  logger,
		InitStepRunner: &runtime.InitStepRunner{
			TerraformExecutor:     terraformClient,
			DefaultTFDistribution: defaultTfDistribution,
			DefaultTFVersion:      defaultTfVersion,
			KeepLockOnApply:       durableStore != nil,
		},
		PlanStepRunner:        runtime.NewPlanStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion, commitStatusUpdater, terraformClient, planStore),
		ShowStepRunner:        showStepRunner,
		PolicyCheckStepRunner: policyCheckStepRunner,
		ApplyStepRunner: &runtime.ApplyStepRunner{
			TerraformExecutor:     terraformClient,
			DefaultTFDistribution: defaultTfDistribution,
			DefaultTFVersion:      defaultTfVersion,
			CommitStatusUpdater:   commitStatusUpdater,
			AsyncTFExec:           terraformClient,
			PlanStore:             planStore,
		},
		RunStepRunner: runStepRunner,
		EnvStepRunner: &runtime.EnvStepRunner{
			RunStepRunner: runStepRunner,
		},
		MultiEnvStepRunner: &runtime.MultiEnvStepRunner{
			RunStepRunner: runStepRunner,
		},
		VersionStepRunner: &runtime.VersionStepRunner{
			TerraformExecutor:     terraformClient,
			DefaultTFDistribution: defaultTfDistribution,
			DefaultTFVersion:      defaultTfVersion,
		},
		ImportStepRunner:          runtime.NewImportStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion, planStore),
		OutputStepRunner:          runtime.NewOutputStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion),
		StateListStepRunner:       runtime.NewStateListStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion),
		StateShowStepRunner:       runtime.NewStateShowStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion),
		StateRmStepRunner:         runtime.NewStateRmStepRunner(terraformClient, defaultTfDistribution, defaultTfVersion, planStore),
		WorkingDir:                workingDir,
		Webhooks:                  webhooksManager,
		WorkingDirLocker:          workingDirLocker,
		ProjectJobURLGenerator:    router,
		CommandRequirementHandler: applyRequirementHandler,
		CancellationTracker:       cancellationTracker,
		ApplyPlanValidator:        &events.DefaultApplyPlanValidator{PullStatusFetcher: database, LivePullHeadFetcher: livePullHeadFetcher},
		PlanStore:                 planStore,
		DurablePlans:              durablePlans,
	}

	dbUpdater := &events.DBUpdater{
		Database: database,
	}

	pullUpdater := &events.PullUpdater{
		ClaimCheck: func(p models.PullRequest) error {
			if durableStore != nil && p.ExecutionID() != "" {
				return durableStore.CheckClaim(p)
			}
			return nil
		},
		HidePrevPlanComments: userConfig.HidePrevPlanComments,
		VCSClient:            vcsClient,
		MarkdownRenderer:     markdownRenderer,
	}

	autoMerger := &events.AutoMerger{
		VCSClient:             vcsClient,
		GlobalAutomerge:       userConfig.Automerge,
		GlobalAutomergeMethod: userConfig.AutomergeMethod,
	}

	projectOutputWrapper := &events.ProjectOutputWrapper{
		JobMessageSender:     projectCmdOutputHandler,
		ProjectCommandRunner: projectCommandRunner,
		JobURLSetter:         jobs.NewJobURLSetter(router, commitStatusUpdater),
	}
	instrumentedProjectCmdRunner := events.NewInstrumentedProjectCommandRunner(
		statsScope,
		projectOutputWrapper,
	)

	policyCheckCommandRunner := events.NewPolicyCheckCommandRunner(
		dbUpdater,
		pullUpdater,
		commitStatusUpdater,
		instrumentedProjectCmdRunner,
		userConfig.ParallelPoolSize,
		userConfig.SilenceVCSStatusNoProjects,
		userConfig.QuietPolicyChecks,
	)

	pullReqStatusFetcher := vcs.NewPullReqStatusFetcher(vcsClient, userConfig.VCSStatusName, strings.Split(userConfig.IgnoreVCSStatusNames, ","))
	planCommandRunner := events.NewPlanCommandRunner(
		userConfig.SilenceVCSStatusNoPlans,
		userConfig.SilenceVCSStatusNoProjects,
		vcsClient,
		pendingPlanFinder,
		workingDir,
		workingDirLocker,
		commitStatusUpdater,
		projectCommandBuilder,
		instrumentedProjectCmdRunner,
		cancellationTracker,
		dbUpdater,
		pullUpdater,
		policyCheckCommandRunner,
		autoMerger,
		userConfig.ParallelPoolSize,
		userConfig.SilenceNoProjects,
		database,
		lockingClient,
		userConfig.DiscardApprovalOnPlanFlag,
		pullReqStatusFetcher,
		userConfig.PendingApplyStatus,
	)
	planCommandRunner.DurablePlans = durablePlans

	applyCommandRunner := events.NewApplyCommandRunner(
		vcsClient,
		userConfig.DisableApplyAll,
		applyLockingClient,
		commitStatusUpdater,
		projectCommandBuilder,
		instrumentedProjectCmdRunner,
		cancellationTracker,
		autoMerger,
		pullUpdater,
		dbUpdater,
		database,
		userConfig.ParallelPoolSize,
		userConfig.SilenceNoProjects,
		userConfig.SilenceVCSStatusNoProjects,
		workingDirLocker,
		pullReqStatusFetcher,
		livePullHeadFetcher,
		userConfig.DisableAutomergeLabel,
	)

	approvePoliciesCommandRunner := events.NewApprovePoliciesCommandRunner(
		commitStatusUpdater,
		projectCommandBuilder,
		instrumentedProjectCmdRunner,
		pullUpdater,
		dbUpdater,
		userConfig.SilenceNoProjects,
		userConfig.SilenceVCSStatusNoPlans,
		vcsClient,
	)

	unlockCommandRunner := events.NewUnlockCommandRunner(
		deleteLockCommand,
		vcsClient,
		userConfig.SilenceNoProjects,
		userConfig.DisableUnlockLabel,
	)

	versionCommandRunner := events.NewVersionCommandRunner(
		pullUpdater,
		projectCommandBuilder,
		projectOutputWrapper,
		userConfig.ParallelPoolSize,
		userConfig.SilenceNoProjects,
	)

	importCommandRunner := events.NewImportCommandRunner(
		pullUpdater,
		dbUpdater,
		pullReqStatusFetcher,
		projectCommandBuilder,
		instrumentedProjectCmdRunner,
		userConfig.SilenceNoProjects,
	)

	outputCommandRunner := events.NewOutputCommandRunner(pullUpdater, projectCommandBuilder, instrumentedProjectCmdRunner, userConfig.SilenceNoProjects)
	stateListCommandRunner := events.NewStateListCommandRunner(pullUpdater, projectCommandBuilder, instrumentedProjectCmdRunner, userConfig.SilenceNoProjects)
	stateShowCommandRunner := events.NewStateShowCommandRunner(pullUpdater, projectCommandBuilder, instrumentedProjectCmdRunner, userConfig.SilenceNoProjects)
	stateCommandRunner := events.NewStateCommandRunner(
		pullUpdater,
		dbUpdater,
		pullReqStatusFetcher,
		projectCommandBuilder,
		instrumentedProjectCmdRunner,
	)

	cancelCommandRunner := events.NewCancelCommandRunner(
		vcsClient,
		projectOutputWrapper.ProjectCommandRunner,
		pullUpdater,
		workingDirLocker,
		userConfig.SilenceNoProjects,
	)

	commentCommandRunnerByCmd := map[command.Name]events.CommentCommandRunner{
		command.Plan:            planCommandRunner,
		command.Apply:           applyCommandRunner,
		command.ApprovePolicies: approvePoliciesCommandRunner,
		command.Unlock:          unlockCommandRunner,
		command.Version:         versionCommandRunner,
		command.Import:          importCommandRunner,
		command.Output:          outputCommandRunner,
		command.StateList:       stateListCommandRunner,
		command.StateShow:       stateShowCommandRunner,
		command.State:           stateCommandRunner,
		command.Cancel:          cancelCommandRunner,
	}

	var teamAllowlistChecker command.TeamAllowlistChecker
	if globalCfg.TeamAuthz.Command != "" {
		teamAllowlistChecker = &events.ExternalTeamAllowlistChecker{
			Command:                     globalCfg.TeamAuthz.Command,
			ExtraArgs:                   globalCfg.TeamAuthz.Args,
			ExternalTeamAllowlistRunner: &runtime.DefaultExternalTeamAllowlistRunner{},
		}
	} else if userConfig.GitlabUser != "" {
		teamAllowlistChecker, err = command.NewTeamAllowlistChecker(userConfig.GitlabGroupAllowlist)
		if err != nil {
			return nil, err
		}
	} else {
		teamAllowlistChecker, err = command.NewTeamAllowlistChecker(userConfig.GithubTeamAllowlist)
		if err != nil {
			return nil, err
		}
	}

	commandRunner := &events.DefaultCommandRunner{
		Execution:                      execution,
		VCSClient:                      vcsClient,
		GithubPullGetter:               githubClient,
		GitlabMergeRequestGetter:       gitlabClient,
		AzureDevopsPullGetter:          azuredevopsClient,
		GiteaPullGetter:                giteaClient,
		CommentCommandRunnerByCmd:      commentCommandRunnerByCmd,
		EventParser:                    eventParser,
		FailOnPreWorkflowHookError:     userConfig.FailOnPreWorkflowHookError,
		Logger:                         logger,
		GlobalCfg:                      globalCfg,
		StatsScope:                     statsScope.SubScope("cmd"),
		AllowForkPRs:                   userConfig.AllowForkPRs,
		AllowForkPRsFlag:               config.AllowForkPRsFlag,
		SilenceForkPRErrors:            userConfig.SilenceForkPRErrors,
		SilenceForkPRErrorsFlag:        config.SilenceForkPRErrorsFlag,
		SilenceVCSStatusNoProjects:     userConfig.SilenceVCSStatusNoProjects,
		DisableAutoplan:                userConfig.DisableAutoplan,
		DisableAutoplanLabel:           userConfig.DisableAutoplanLabel,
		Drainer:                        drainer,
		PreWorkflowHooksCommandRunner:  preWorkflowHooksCommandRunner,
		PostWorkflowHooksCommandRunner: postWorkflowHooksCommandRunner,
		PullStatusFetcher:              database,
		PullReqStatusFetcher:           pullReqStatusFetcher,
		TeamAllowlistChecker:           teamAllowlistChecker,
		VarFileAllowlistChecker:        varFileAllowlistChecker,
		CommitStatusUpdater:            commitStatusUpdater,
	}
	repoAllowlist, err := events.NewRepoAllowlistChecker(userConfig.RepoAllowlist)
	if err != nil {
		return nil, err
	}
	locksController := &controllers.LocksController{
		Durable:            durableStore != nil,
		AtlantisVersion:    config.AtlantisVersion,
		AtlantisURL:        parsedURL,
		Locker:             lockingClient,
		ApplyLocker:        applyLockingClient,
		Logger:             logger,
		VCSClient:          vcsClient,
		LockDetailTemplate: web_templates.LockTemplate,
		WorkingDir:         workingDir,
		WorkingDirLocker:   workingDirLocker,
		Database:           database,
		DeleteLockCommand:  deleteLockCommand,
	}

	wsMux := websocket.NewMultiplexor(
		logger,
		controllers.JobIDKeyGenerator{},
		projectCmdOutputHandler,
		userConfig.WebsocketCheckOrigin,
	)

	jobsController := &controllers.JobsController{
		AtlantisVersion:          config.AtlantisVersion,
		AtlantisURL:              parsedURL,
		Logger:                   logger,
		ProjectJobsTemplate:      web_templates.ProjectJobsTemplate,
		ProjectJobsErrorTemplate: web_templates.ProjectJobsErrorTemplate,
		Database:                 database,
		WsMux:                    wsMux,
		KeyGenerator:             controllers.JobIDKeyGenerator{},
		StatsScope:               statsScope.SubScope("api"),
	}

	allowAPICommands, err := userConfig.ToAllowAPICommandNames()
	if err != nil {
		return nil, fmt.Errorf("parsing allowed API commands: %w", err)
	}
	apiController := &controllers.APIController{
		Execution:                       execution,
		AllowAPICommands:                allowAPICommands,
		ProjectOutputCommandRunner:      instrumentedProjectCmdRunner,
		ProjectStateListCommandRunner:   instrumentedProjectCmdRunner,
		ProjectStateShowCommandRunner:   instrumentedProjectCmdRunner,
		APISecret:                       []byte(userConfig.APISecret),
		Locker:                          lockingClient,
		Logger:                          logger,
		Parser:                          eventParser,
		ProjectCommandBuilder:           projectCommandBuilder,
		ProjectPlanCommandRunner:        instrumentedProjectCmdRunner,
		ProjectPolicyCheckCommandRunner: instrumentedProjectCmdRunner,
		ProjectApplyCommandRunner:       instrumentedProjectCmdRunner,
		ApplyLockChecker:                applyLockingClient,
		EnableDriftRemediation:          userConfig.EnableDriftRemediation,
		FailOnPreWorkflowHookError:      userConfig.FailOnPreWorkflowHookError,
		PreWorkflowHooksCommandRunner:   preWorkflowHooksCommandRunner,
		PostWorkflowHooksCommandRunner:  postWorkflowHooksCommandRunner,
		RepoAllowlistChecker:            repoAllowlist,
		TeamAllowlistChecker:            teamAllowlistChecker,
		Scope:                           statsScope.SubScope("api"),
		VCSClient:                       vcsClient,
		WorkingDir:                      workingDir,
		WorkingDirLocker:                workingDirLocker,
		CommitStatusUpdater:             commitStatusUpdater,
		PullReqStatusFetcher:            pullReqStatusFetcher,
		PullStatusFetcher:               database,
		LivePullHeadFetcher:             livePullHeadFetcher,
		SilenceVCSStatusNoProjects:      userConfig.SilenceVCSStatusNoProjects,
		ParallelPoolSize:                userConfig.ParallelPoolSize,
	}

	if userConfig.EnableDriftDetection {
		logger.Info("Drift detection is enabled")
		driftStorage := drift.NewInMemoryStorage()
		apiController.DriftStorage = driftStorage
		apiController.RemediationService = drift.NewInMemoryRemediationService(driftStorage)

		driftWebhookSender, err := webhooks.NewDriftWebhookSender(webhooksConfig, webhookClients)
		if err != nil {
			return nil, fmt.Errorf("initializing drift webhooks: %w", err)
		}
		apiController.DriftWebhookSender = driftWebhookSender
	}

	eventsController := &events_controllers.VCSEventsController{
		CommandRunner:                   commandRunner,
		PullCleaner:                     pullClosedExecutor,
		Parser:                          eventParser,
		CommentParser:                   commentParser,
		Logger:                          logger,
		Scope:                           statsScope,
		ApplyDisabled:                   disableApply,
		GithubWebhookSecret:             []byte(userConfig.GithubWebhookSecret),
		GithubRequestValidator:          &events_controllers.DefaultGithubRequestValidator{},
		GitlabRequestParserValidator:    &events_controllers.DefaultGitlabRequestParserValidator{},
		GitlabWebhookSecret:             []byte(userConfig.GitlabWebhookSecret),
		RepoAllowlistChecker:            repoAllowlist,
		SilenceAllowlistErrors:          userConfig.SilenceAllowlistErrors,
		EmojiReaction:                   userConfig.EmojiReaction,
		ExecutableName:                  userConfig.ExecutableName,
		SupportedVCSHosts:               supportedVCSHosts,
		VCSClient:                       vcsClient,
		BitbucketWebhookSecret:          []byte(userConfig.BitbucketWebhookSecret),
		AzureDevopsWebhookBasicUser:     []byte(userConfig.AzureDevopsWebhookUser),
		AzureDevopsWebhookBasicPassword: []byte(userConfig.AzureDevopsWebhookPassword),
		AzureDevopsRequestValidator:     &events_controllers.DefaultAzureDevopsRequestValidator{},
		GiteaWebhookSecret:              []byte(userConfig.GiteaWebhookSecret),
	}
	githubAppController := &controllers.GithubAppController{
		AtlantisURL:         parsedURL,
		Logger:              logger,
		GithubSetupComplete: githubAppEnabled,
		GithubHostname:      userConfig.GithubHostname,
		GithubOrg:           userConfig.GithubOrg,
	}

	server := &Server{
		AtlantisVersion:                config.AtlantisVersion,
		AtlantisURL:                    parsedURL,
		Router:                         underlyingRouter,
		Port:                           userConfig.Port,
		PostWorkflowHooksCommandRunner: postWorkflowHooksCommandRunner,
		PreWorkflowHooksCommandRunner:  preWorkflowHooksCommandRunner,
		CommandRunner:                  commandRunner,
		Logger:                         logger,
		StatsScope:                     statsScope,
		StatsReporter:                  statsReporter,
		StatsCloser:                    closer,
		Locker:                         lockingClient,
		ApplyLocker:                    applyLockingClient,
		VCSEventsController:            eventsController,
		GithubAppController:            githubAppController,
		LocksController:                locksController,
		JobsController:                 jobsController,
		StatusController:               statusController,
		APIController:                  apiController,
		IndexTemplate:                  web_templates.IndexTemplate,
		LockDetailTemplate:             web_templates.LockTemplate,
		ProjectJobsTemplate:            web_templates.ProjectJobsTemplate,
		ProjectJobsErrorTemplate:       web_templates.ProjectJobsErrorTemplate,
		SSLKeyFile:                     userConfig.SSLKeyFile,
		SSLCertFile:                    userConfig.SSLCertFile,
		DisableGlobalApplyLock:         userConfig.DisableGlobalApplyLock,
		Drainer:                        drainer,
		ProjectCmdOutputHandler:        projectCmdOutputHandler,
		WebAuthentication:              userConfig.WebBasicAuth,
		WebUsername:                    userConfig.WebUsername,
		WebPassword:                    userConfig.WebPassword,
		ScheduledExecutorService:       scheduledExecutorService,
		EnableProfilingAPI:             userConfig.EnableProfilingAPI,
		Experiments:                    slices.Clone(userConfig.Experiments),
		database:                       database,
	}

	validate := validator.New(validator.WithRequiredStructEnabled())

	err = validate.Struct(server)
	if err != nil {
		return nil, err
	} else {
		return server, nil
	}
}

// SetupRoutes registers all HTTP routes on the router.
// Extracted from Start() to enable route registration testing.
func (s *Server) SetupRoutes() {
	s.Router.HandleFunc("/", s.Index).Methods("GET").MatcherFunc(func(r *http.Request, rm *mux.RouteMatch) bool {
		return r.URL.Path == "/" || r.URL.Path == "/index.html"
	})
	s.Router.HandleFunc("/healthz", s.Healthz).Methods("GET")
	s.Router.HandleFunc("/readyz", s.Readyz).Methods("GET")
	s.Router.HandleFunc("/status", s.StatusController.Get).Methods("GET")
	s.Router.PathPrefix("/static/").Handler(http.FileServer(http.FS(staticAssets)))
	s.Router.HandleFunc("/events", s.VCSEventsController.Post).Methods("POST")
	if slices.Contains(s.Experiments, apiExperiment) {
		s.Router.HandleFunc("/api/plan", s.APIController.Plan).Methods("POST")
		s.Router.HandleFunc("/api/apply", s.APIController.Apply).Methods("POST")
		s.Router.HandleFunc("/api/output", s.APIController.Output).Methods("POST")
		s.Router.HandleFunc("/api/state/list", s.APIController.StateList).Methods("POST")
		s.Router.HandleFunc("/api/state/show", s.APIController.StateShow).Methods("POST")
		s.Router.HandleFunc("/api/locks", s.APIController.ListLocks).Methods("GET")
	}
	if s.APIController != nil && s.APIController.Execution != nil && (slices.Contains(s.Experiments, apiExperiment) || slices.Contains(s.Experiments, driftExperiment)) {
		s.Router.HandleFunc("/api/jobs/{job-id}/unlock", s.APIController.UnlockJob).Methods("POST")
	}
	if slices.Contains(s.Experiments, driftExperiment) {
		s.Router.HandleFunc("/api/drift/status", s.APIController.DriftStatus).Methods("GET")
		s.Router.HandleFunc("/api/drift/detect", s.APIController.DetectDrift).Methods("POST")
		s.Router.HandleFunc("/api/drift/remediate/{id}", s.APIController.GetRemediationResult).Methods("GET")
		s.Router.HandleFunc("/api/drift/remediate", s.APIController.ListRemediationResults).Methods("GET")
		s.Router.HandleFunc("/api/drift/remediate", s.APIController.Remediate).Methods("POST")
	}
	s.Router.HandleFunc("/github-app/exchange-code", s.GithubAppController.ExchangeCode).Methods("GET")
	s.Router.HandleFunc("/github-app/setup", s.GithubAppController.New).Methods("GET")
	s.Router.HandleFunc("/locks", s.LocksController.DeleteLock).Methods("DELETE").Queries("id", "{id:.*}")
	s.Router.HandleFunc("/lock", s.LocksController.GetLock).Methods("GET").
		Queries(LockViewRouteIDQueryParam, fmt.Sprintf("{%s}", LockViewRouteIDQueryParam)).Name(LockViewRouteName)
	s.Router.HandleFunc("/jobs/{job-id}", s.JobsController.GetProjectJobs).Methods("GET").Name(ProjectJobsViewRouteName)
	s.Router.HandleFunc("/jobs/{job-id}/ws", s.JobsController.GetProjectJobsWS).Methods("GET")

	r, ok := s.StatsReporter.(prometheus.Reporter)
	if ok {
		s.Router.Handle(s.CommandRunner.GlobalCfg.Metrics.Prometheus.Endpoint, r.HTTPHandler())
	}
	if !s.DisableGlobalApplyLock {
		s.Router.HandleFunc("/apply/lock", s.LocksController.LockApply).Methods("POST").Queries()
		s.Router.HandleFunc("/apply/unlock", s.LocksController.UnlockApply).Methods("DELETE").Queries()
	}

	if s.EnableProfilingAPI {
		for p, h := range map[string]http.HandlerFunc{
			"/":        pprof.Index,
			"/cmdline": pprof.Cmdline,
			"/profile": pprof.Profile,
			"/symbol":  pprof.Symbol,
			"/trace":   pprof.Trace,
		} {
			s.Router.HandleFunc("/debug/pprof"+p, h).Methods("GET")
		}
	}
}

// Start creates the routes and starts serving traffic.
func (s *Server) Start() error {
	s.SetupRoutes()

	n := negroni.New(&negroni.Recovery{
		Logger:     log.New(os.Stdout, "", log.LstdFlags),
		PrintStack: false,
		StackAll:   false,
		StackSize:  1024 * 8,
	}, NewRequestLogger(s))
	n.UseHandler(s.Router)

	defer s.Logger.Flush()

	// Ensure server gracefully drains connections when stopped.
	stop := make(chan os.Signal, 1)
	// Stop on SIGINTs and SIGTERMs.
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go s.ScheduledExecutorService.Run()

	go func() {
		s.ProjectCmdOutputHandler.Handle()
	}()

	tlsConfig := &tls.Config{GetCertificate: s.GetSSLCertificate, MinVersion: tls.VersionTLS12}

	server := &http.Server{Addr: fmt.Sprintf(":%d", s.Port), Handler: n, TLSConfig: tlsConfig, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		s.Logger.Info("Atlantis started - listening on port %v", s.Port)

		var err error
		if s.SSLCertFile != "" && s.SSLKeyFile != "" {
			err = server.ListenAndServeTLS("", "")
		} else {
			err = server.ListenAndServe()
		}

		if err != nil && err != http.ErrServerClosed {
			s.Logger.Err("%s", err.Error())
		}
	}()
	<-stop

	s.Logger.Warn("Received interrupt. Waiting for in-progress operations to complete")
	s.waitForDrain()

	// flush stats before shutdown
	if err := s.StatsCloser.Close(); err != nil {
		s.Logger.Err("%s", err.Error())
	}

	// Attempt to close the database
	if err := s.closeDatabase(1 * time.Second); err != nil {
		s.Logger.Err("while closing database: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		return fmt.Errorf("while shutting down: %s", err)
	}
	return nil
}

// waitForDrain blocks until draining is complete.
func (s *Server) waitForDrain() {
	drainComplete := make(chan bool, 1)
	go func() {
		s.Drainer.ShutdownBlocking()
		drainComplete <- true
	}()
	ticker := time.NewTicker(5 * time.Second)
	for {
		select {
		case <-drainComplete:
			s.Logger.Info("All in-progress operations complete, shutting down")
			return
		case <-ticker.C:
			s.Logger.Info("Waiting for in-progress operations to complete, current in-progress ops: %d", s.Drainer.GetStatus().InProgressOps)
		}
	}
}

// closeDatabase attempts to close the database, waiting up to the given timeout.
func (s *Server) closeDatabase(timeout time.Duration) error {
	if s.database == nil {
		return nil
	}
	s.Logger.Info("Shutting down database")

	done := make(chan error, 1)
	go func() {
		done <- s.database.Close()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return fmt.Errorf("database close timed out after %s", timeout)
	}
}

// Index is the / route.
func (s *Server) Index(w http.ResponseWriter, _ *http.Request) {
	locks, err := s.Locker.List()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, "Could not retrieve locks: %s", err)
		return
	}

	var lockResults []web_templates.LockIndexData
	for id, v := range locks {
		lockURL, _ := s.Router.Get(LockViewRouteName).URL("id", url.QueryEscape(id))
		lockResults = append(lockResults, web_templates.LockIndexData{
			// NOTE: must use .String() instead of .Path because we need the
			// query params as part of the lock URL.
			LockPath:      lockURL.String(),
			RepoFullName:  v.Project.RepoFullName,
			LockedBy:      v.Pull.Author,
			PullNum:       v.Pull.Num,
			Path:          v.Project.Path,
			Workspace:     v.Workspace,
			Time:          v.Time,
			TimeFormatted: v.Time.Format("2006-01-02 15:04:05"),
		})
	}

	applyCmdLock, err := s.ApplyLocker.CheckApplyLock()
	s.Logger.Debug("Apply Lock: %v", applyCmdLock)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, "Could not retrieve global apply lock: %s", err)
		return
	}

	applyLockData := web_templates.ApplyLockData{
		Time:                   applyCmdLock.Time,
		Locked:                 applyCmdLock.Locked,
		GlobalApplyLockEnabled: applyCmdLock.GlobalApplyLockEnabled,
		TimeFormatted:          applyCmdLock.Time.Format("2006-01-02 15:04:05"),
	}
	//Sort by date - newest to oldest.
	sort.SliceStable(lockResults, func(i, j int) bool { return lockResults[i].Time.After(lockResults[j].Time) })

	err = s.IndexTemplate.Execute(w, web_templates.IndexData{
		Locks:            lockResults,
		PullToJobMapping: preparePullToJobMappings(s),
		ApplyLock:        applyLockData,
		AtlantisVersion:  s.AtlantisVersion,
		CleanedBasePath:  s.AtlantisURL.Path,
	})
	if err != nil {
		s.Logger.Err("%s", err.Error())
	}
}

func preparePullToJobMappings(s *Server) []jobs.PullInfoWithJobIDs {

	pullToJobMappings := s.ProjectCmdOutputHandler.GetPullToJobMapping()

	for i := range pullToJobMappings {
		for j := range pullToJobMappings[i].JobIDInfos {
			jobUrl, _ := s.Router.Get(ProjectJobsViewRouteName).URL("job-id", pullToJobMappings[i].JobIDInfos[j].JobID)
			pullToJobMappings[i].JobIDInfos[j].JobIDUrl = jobUrl.String()
			pullToJobMappings[i].JobIDInfos[j].TimeFormatted = pullToJobMappings[i].JobIDInfos[j].Time.Format("2006-01-02 15:04:05")
		}

		//Sort by date - newest to oldest.
		sort.SliceStable(pullToJobMappings[i].JobIDInfos, func(x, y int) bool {
			return pullToJobMappings[i].JobIDInfos[x].Time.After(pullToJobMappings[i].JobIDInfos[y].Time)
		})
	}

	//Sort by repository, project, path, workspace then date.
	sort.SliceStable(pullToJobMappings, func(x, y int) bool {
		if pullToJobMappings[x].Pull.RepoFullName != pullToJobMappings[y].Pull.RepoFullName {
			return pullToJobMappings[x].Pull.RepoFullName < pullToJobMappings[y].Pull.RepoFullName
		}
		if pullToJobMappings[x].Pull.ProjectName != pullToJobMappings[y].Pull.ProjectName {
			return pullToJobMappings[x].Pull.ProjectName < pullToJobMappings[y].Pull.ProjectName
		}
		if pullToJobMappings[x].Pull.Path != pullToJobMappings[y].Pull.Path {
			return pullToJobMappings[x].Pull.Path < pullToJobMappings[y].Pull.Path
		}
		return pullToJobMappings[x].Pull.Workspace < pullToJobMappings[y].Pull.Workspace
	})

	return pullToJobMappings
}

func mkSubDir(parentDir string, subDir string) (string, error) {
	fullDir := filepath.Join(parentDir, subDir)
	if err := os.MkdirAll(fullDir, 0700); err != nil {
		return "", fmt.Errorf("unable to create dir %q: %w", fullDir, err)
	}

	return fullDir, nil
}

// Healthz returns the health check response. It always returns 200 if the
// process is running. Use /readyz for dependency health checks.
// Suitable for K8s liveness probes (should not depend on external services).
func (s *Server) Healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write(healthzData) // nolint: errcheck
}

// Readyz checks whether the server is ready to handle requests by verifying
// connectivity to external dependencies (e.g. Redis). Returns 503 if any
// dependency is unreachable. Suitable for K8s readiness probes.
func (s *Server) Readyz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.database != nil {
		if err := s.database.Ping(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write(fmt.Appendf(nil, `{"status":"error","error":%q}`, err.Error())) // nolint: errcheck
			return
		}
	}
	w.Write(healthzData) // nolint: errcheck
}

var healthzData = []byte(`{
  "status": "ok"
}`)

func (s *Server) GetSSLCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	certStat, err := os.Stat(s.SSLCertFile)
	if err != nil {
		return nil, fmt.Errorf("while getting cert file modification time: %w", err)
	}

	keyStat, err := os.Stat(s.SSLKeyFile)
	if err != nil {
		return nil, fmt.Errorf("while getting key file modification time: %w", err)
	}

	if s.SSLCert == nil || certStat.ModTime() != s.CertLastRefreshTime || keyStat.ModTime() != s.KeyLastRefreshTime {
		cert, err := tls.LoadX509KeyPair(s.SSLCertFile, s.SSLKeyFile)
		if err != nil {
			return nil, fmt.Errorf("while loading tls cert: %w", err)
		}

		s.SSLCert = &cert
		s.CertLastRefreshTime = certStat.ModTime()
		s.KeyLastRefreshTime = keyStat.ModTime()
	}
	return s.SSLCert, nil
}

// ParseAtlantisURL parses the user-passed atlantis URL to ensure it is valid
// and we can use it in our templates.
// It removes any trailing slashes from the path so we can concatenate it
// with other paths without checking.
func ParseAtlantisURL(u string) (*url.URL, error) {
	parsed, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("http or https must be specified")
	}
	// We want the path to end without a trailing slash so we know how to
	// use it in the rest of the program.
	parsed.Path = strings.TrimSuffix(parsed.Path, "/")
	return parsed, nil
}
