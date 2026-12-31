# Server Configuration

This page explains how to configure the `atlantis server` command.

Configuration to `atlantis server` can be specified via command line flags,
environment variables, a config file or a mix of the three.

## Environment Variables

All flags can be specified as environment variables.

1. Take the flag name, ex. `--gh-user`
1. Ignore the first `--` => `gh-user`
1. Convert the `-`'s to `_`'s => `gh_user`
1. Uppercase all the letters => `GH_USER`
1. Prefix with `ATLANTIS_` => `ATLANTIS_GH_USER`

::: warning NOTE
To set a boolean flag use `true` or `false` as the value.
:::

::: warning NOTE
The flag `--atlantis-url` is set by the environment variable `ATLANTIS_ATLANTIS_URL` **NOT** `ATLANTIS_URL`.
:::

## Config File

All flags can also be specified via a YAML config file.

To use a YAML config file, run `atlantis server --config /path/to/config.yaml`.

The keys of your config file should be the same as the flag names, ex.

```yaml
gh-token: ...
log-level: ...
```

::: warning
The config file you pass to `--config` is different from the `--repo-config` file.
The `--config` config file sets server options, including the experimental structured `storage` section below.
:::

## Durable storage configuration

The unreleased `durable-storage` experiment uses a structured YAML section with
no corresponding storage flags. Other server configuration remains unchanged.

```yaml
experiments: [durable-storage]
data-dir: /var/lib/atlantis-durable
storage:
  database:
    type: sqlite
```

`storage.database.type` currently accepts only `sqlite`, stored in `atlantis.sqlite`
under `data-dir`. Keep `data-dir` on persistent storage: losing it loses locks,
PR status, job history, execution claims, and saved plans. Run one Atlantis 64-bit process on local or block-backed storage;
network filesystems such as NFS/EFS are unsupported. PostgreSQL and shared
operation are deferred.

Unknown storage keys and conflicting backend settings reject startup. Do not
combine `storage` with `locking-db-type`, `share-plan-dir`, or
`enable-external-stores`. See [Durable storage](experiments.md#durable-storage)
for cutover instructions and current limitations.

## Precedence

Values are chosen in this order:

1. Flags
1. Environment Variables
1. Config File

## Flags

### `--allow-api-commands`

```bash
atlantis server --allow-api-commands=plan,apply,output,state_list,state_show
# or
ATLANTIS_ALLOW_API_COMMANDS='plan,apply,output,state_list,state_show'
```

Allowed Terraform command API endpoints. Defaults to `plan,apply`, so `output`,
`state_list`, and `state_show` are disabled until explicitly enabled. Each command
is independent of the comment command allowlist. Use `none` to disable all five
command endpoints, or `all` to enable all five. An explicit list replaces the default.

The [API experiment](experiments.md#api), `api-secret`, and a matching
`X-Atlantis-Token` are also required. Repository and applicable team restrictions
still apply. This flag controls `/api/plan`, `/api/apply`, `/api/output`,
`/api/state/list`, and `/api/state/show`; lock and drift endpoints retain their
existing controls. Disabling `plan` here does not prevent the plan phase of an
enabled `/api/apply` request.

Before enabling `output`, `state_list`, or `state_show`, read the [data exposure considerations](using-atlantis.md#enabling-inspection-commands).
API token holders can request the selected project's outputs and state details,
including sensitive values Terraform reveals for named outputs.

### `--allow-commands`

```bash
atlantis server --allow-commands=version,plan,apply,unlock,approve_policies,cancel
# or
ATLANTIS_ALLOW_COMMANDS='version,plan,apply,unlock,approve_policies,cancel'
```

List of allowed commands to be run on the Atlantis server, Defaults to `version,plan,apply,unlock,approve_policies,cancel`

Notes:

- Accepts a comma separated list, ex. `command1,command2`.
- `version`, `plan`, `apply`, `unlock`, `approve_policies`, `cancel`, `import`, `state`, `output`, `state_list`, `state_show`, `policy_check` and `all` are available.
- `policy_check` is an internal command that runs automatically after `plan` when [policy checking](policy-checking.md) is enabled. It must be explicitly allowlisted when using [`--gh-team-allowlist`](#gh-team-allowlist).
- `output`, `state_list`, and `state_show` are disabled by default. `state` continues to enable only `state rm`; use the `state_list` or `state_show` entries to enable `state list` or `state show` without granting state removal. See [enabling inspection commands](using-atlantis.md#enabling-inspection-commands).
- `all` enables the comment commands other than inspection. Append the inspection commands you want to enable, for example `all,state_list`.

### `--allow-draft-prs`

```bash
atlantis server --allow-draft-prs
# or
ATLANTIS_ALLOW_DRAFT_PRS=true
```

Respond to pull requests from draft prs. Defaults to `false`.

### `--allow-fork-prs`

```bash
atlantis server --allow-fork-prs
# or
ATLANTIS_ALLOW_FORK_PRS=true
```

Respond to pull requests from forks. Defaults to `false`.

:::warning SECURITY WARNING
Potentially dangerous to enable
because if attackers can create a pull request to your repo then they can cause Atlantis
to run arbitrary code. This can happen because
Atlantis will automatically run `terraform plan`
which can run arbitrary code if given a malicious Terraform configuration.
:::

Independently of this flag, Atlantis only runs commands for a pull request whose head
repository is on the same host as its base repository.

::: warning Behavior change
Previously, Atlantis did not compare the hosts of the head and base repositories. Now, if the head repository's clone URL host differs from the base repository's (case-insensitive), or has no host, Atlantis does not run the command and posts no comment. Look for the server log line `head repo host "<head>" does not match base repo host "<base>", not running command`. For GitHub, see also [`--gh-hostname`](#gh-hostname).
:::

### `--api-secret` <Badge text="Experimental" type="warning"/>

See the [API experiment](experiments.md#api) for limitations and graduation requirements. This shared secret requires `api` or `drift-detection` in `experiments`, according to the routes you intend to use. Otherwise, startup fails.

```bash
atlantis server --api-secret="secret"
# or (recommended)
ATLANTIS_API_SECRET="secret"
```

Required secret used to validate requests made to the [`/api/*` endpoints](api-endpoints.md).

When set, it is also required by the read-only [`GET /api/locks`](api-endpoints.md#get-api-locks) endpoint.

### `--atlantis-url`

```bash
atlantis server --atlantis-url="https://my-domain.com:9090/basepath"
# or
ATLANTIS_ATLANTIS_URL=https://my-domain.com:9090/basepath
```

Specify the URL that Atlantis is accessible from. Used in the Atlantis UI
and in links from pull request comments. Defaults to `http://$(hostname):$port`
where `$port` is from the [`--port`](#port) flag. Supports a basepath if you're hosting Atlantis under a path.

Notes:

- If a load balancer with a non http/https port (not the one defined in the `--port` flag) is used, update the URL to include the port like in the example above.
- This URL is used as the `details` link next to each atlantis job to view the job's logs.

### `--autodiscover-mode`

```bash
atlantis server --autodiscover-mode="<auto|enabled|disabled>"
# or
ATLANTIS_AUTODISCOVER_MODE="<auto|enabled|disabled>"
```

Sets auto discover mode, default is `auto`. When set to `auto`, projects in a repo will be discovered by
Atlantis when there are no projects configured in the repo config. If one or more projects are defined
in the repo config then auto discovery will be completely disabled.

When set to `enabled` projects will be discovered unconditionally. If an auto discovered project is already
defined in the projects section of the repo config, the project from the repo config will take precedence over
the auto discovered project.

When set to `disabled` projects will never be discovered, even if there are no projects configured in the repo config.

### `--automerge`

```bash
atlantis server --automerge
# or
ATLANTIS_AUTOMERGE=true
```

Automatically merge pull requests after all plans have been successfully applied.
Defaults to `false`. See [Automerging](automerging.md) for more details.

### `--automerge-method`

```bash
atlantis server --automerge-method="squash"
# or
ATLANTIS_AUTOMERGE_METHOD="squash"
```

Default merge method to use when automerging pull requests. Valid values are
`merge`, `rebase`, and `squash`. When not set, the VCS provider's default merge
method is used. This can be overridden per command with the `--auto-merge-method`
comment flag. Currently only implemented for GitHub.

### `--autoplan-file-list`

```bash
# NOTE: Use single quotes to avoid shell expansion of *.
atlantis server --autoplan-file-list='**/*.tf,project1/*.pkr.hcl'
# or
ATLANTIS_AUTOPLAN_FILE_LIST='**/*.tf,project1/*.pkr.hcl'
```

List of file patterns that Atlantis will use to check if a directory contains modified files that should trigger project planning.

Notes:

- Accepts a comma separated list, ex. `pattern1,pattern2`.
- Patterns use the [`.dockerignore` syntax](https://docs.docker.com/engine/reference/builder/#dockerignore-file)
- List of file patterns will be used by both automatic and manually run plans.
- When not set, defaults to all `.tf`, `.tf.json`, `.tfvars`, `.tfvars.json`, `.tofu`, `.tofu.json`, `terragrunt.hcl` and `.terraform.lock.hcl` files
   (`--autoplan-file-list='**/*.tf,**/*.tf.json,**/*.tfvars,**/*.tfvars.json,**/*.tofu,**/*.tofu.json,**/terragrunt.hcl,**/.terraform.lock.hcl'`).
- Setting `--autoplan-file-list` will override the defaults. You **must** add `**/*.tf` and other defaults if you want to include them.
- The default is global (not distribution-aware). Both Terraform and OpenTofu installs will match `.tofu` changes. If you do not use OpenTofu, you can override the default to exclude `.tofu` patterns.
- A custom [Workflow](repo-level-atlantis-yaml.md#configuring-planning) that uses autoplan `when_modified` will ignore this value.

Examples:

- Autoplan when any `*.tf` or `*.tfvars` file is modified.
  - `--autoplan-file-list='**/*.tf,**/*.tfvars'`
- Autoplan when any `*.tf` file is modified except in `project2/` directory
  - `--autoplan-file-list='**/*.tf,!project2'`
- Autoplan when any `*.tf` files or `.yml` files in subfolder of `project1` is modified.
  - `--autoplan-file-list='**/*.tf,project1/**/*.yml'`

::: warning NOTE
By default, changes to modules will not trigger autoplanning. See the flags below.
:::

### `--autoplan-modules`

```bash
atlantis server --autoplan-modules
# or
ATLANTIS_AUTOPLAN_MODULES=true
```

Defaults to `false`. When set to `true`, Atlantis will trace the local modules of included projects.
Included project are projects with files included by `--autoplan-file-list`.
After tracing, Atlantis will plan any project that includes a changed module. This is equivalent to setting
`--autoplan-modules-from-projects` to the value of `--autoplan-file-list`. See below.

::: tip NOTE
Module dependency indexing uses Terraform config inspection and may not fully support `.tofu` / `.tofu.json` files. Module calls defined only in `.tofu` files or shared module directories containing only `.tofu` files may not be traced. Direct file-change autoplanning for `.tofu` projects works regardless. Use explicit `autoplan.when_modified` patterns as a workaround. See [OpenTofu .tofu file support](terraform-versions.md#opentofu-tofu-file-support) for details.
:::

### `--autoplan-modules-from-projects`

```bash
atlantis server --autoplan-modules-from-projects='**/init.tf'
# or
ATLANTIS_AUTOPLAN_MODULES_FROM_PROJECTS='**/init.tf'
```

Enables auto-planing of projects when a module dependency in the same repository has changed.
This is a list of file patterns like `autoplan-file-list`.

These patterns select **projects** to index based on the files matched. The index maps modules to the projects that depends on them,
including projects that include the module via other modules. When a module file matching `autoplan-file-list` changes,
all indexed projects will be planned.

Current default is "" (disabled).

Examples:

- `**/*.tf` - will index all projects that have a `.tf` file in their directory, and plan them whenever an in-repo module dependency has changed.
- `**/*.tf,!foo,!bar` - will index all projects containing `.tf` except `foo` and `bar` and plan them whenever an in-repo module dependency has changed.
   This allows projects to opt-out of auto-planning when a module dependency changes.

::: warning NOTE
Modules that are not selected by autoplan-file-list will not be indexed and dependant projects will not be planned. This
flag allows the _projects_ to index to be selected, but the trigger for a plan must be a file in `autoplan-file-list`.
:::

::: warning NOTE
This flag overrides `--autoplan-modules`. If you wish to disable auto-planning of modules, set this flag to an empty string,
and set `--autoplan-modules` to `false`.
:::

### `--azuredevops-hostname`

```bash
atlantis server --azuredevops-hostname="dev.azure.com"
# or
ATLANTIS_AZUREDEVOPS_HOSTNAME="dev.azure.com"
```

Azure DevOps hostname to support cloud and self-hosted instances. Defaults to `dev.azure.com`.

::: warning COMPATIBILITY WARNING
If you are affected by this change [docs](https://learn.microsoft.com/en-us/azure/devops/release-notes/2018/sep-10-azure-devops-launch#administration)
or this [issue](https://github.com/runatlantis/atlantis/issues/5595)
both Service Hooks (v1 & v2) will convert the AD Organization name to lowercase:
Examples:
`https://dev.azure.com/MYCompany/` & `https://mycompany.visualstudio.com/` will be converted to `mycompany`
`https://dev.azure.com/MYCOMPANY/` & `https://myCOMPANY.visualstudio.com/` will be converted to `mycompany`

This [change](https://github.com/runatlantis/atlantis/pull/5596) will be applied from version v0.35.0

What to do if you have pending plans that were generated with a previous version?
Running an atlantis unlock from v0.35.0 on your current PRs will ignore the files on the `MYCompany` folder. On the next atlantis plan will use the `mycompany` folder and generate everything in the new folder name
:::

### `--azuredevops-token`

```bash
atlantis server --azuredevops-token="RandomStringProducedByAzureDevOps"
# or (recommended)
ATLANTIS_AZUREDEVOPS_TOKEN="RandomStringProducedByAzureDevOps"
```

Azure DevOps token of API user.

### `--azuredevops-user`

```bash
atlantis server --azuredevops-user="username@example.com"
# or
ATLANTIS_AZUREDEVOPS_USER="username@example.com"
```

Azure DevOps username of API user.

### `--azuredevops-webhook-password`

```bash
atlantis server --azuredevops-webhook-password="password123"
# or (recommended)
ATLANTIS_AZUREDEVOPS_WEBHOOK_PASSWORD="password123"
```

Azure DevOps basic authentication password for inbound webhooks (see
[docs](https://docs.microsoft.com/en-us/azure/devops/service-hooks/authorize?view=azure-devops)).

::: warning SECURITY WARNING
If not specified, Atlantis won't be able to validate that the
incoming webhook call came from your Azure DevOps org. This means that an
attacker could spoof calls to Atlantis and cause it to perform malicious
actions. Should be specified via the `ATLANTIS_AZUREDEVOPS_WEBHOOK_PASSWORD` environment
variable.
:::

### `--azuredevops-webhook-user`

```bash
atlantis server --azuredevops-webhook-user="username@example.com"
# or
ATLANTIS_AZUREDEVOPS_WEBHOOK_USER="username@example.com"
```

Azure DevOps basic authentication username for inbound webhooks.

### `--bitbucket-api-user`

```bash
atlantis server --bitbucket-api-user="apiuser@example.com"
# or
ATLANTIS_BITBUCKET_API_USER="apiuser@example.com"
```

Bitbucket username (usually an email) used for API authentication with Bitbucket Cloud. This is used for API calls only. If not specified, Atlantis will use the value of `--bitbucket-user` for API authentication to maintain backward compatibility.

**Note:**

- The backward compatibility is for supporting the existing Bitbucket APP Passwords that are still valid until June 2026 (see [Atlassian's Bitbucket app password deprecation notice](https://www.atlassian.com/blog/bitbucket/bitbucket-cloud-transitions-to-api-tokens-enhancing-security-with-app-password-deprecation)).

**Config file key:**

```yaml
bitbucket-api-user: apiuser@example.com
```

**Environment variable:** `ATLANTIS_BITBUCKET_API_USER`

**Note:** This flag is only relevant for Bitbucket Cloud (bitbucket.org) integrations.

### `--bitbucket-base-url`

```bash
atlantis server --bitbucket-base-url="http://bitbucket.corp:7990/basepath"
# or
ATLANTIS_BITBUCKET_BASE_URL="http://bitbucket.corp:7990/basepath"
```

Base URL of Bitbucket Server (aka Stash) installation. Must include
`http://` or `https://`. If using Bitbucket Cloud (bitbucket.org), do not set. Defaults to
`https://api.bitbucket.org`.

### `--bitbucket-token`

```bash
atlantis server --bitbucket-token="token"
# or (recommended)
ATLANTIS_BITBUCKET_TOKEN="token"
```

Bitbucket app password of API user.

### `--bitbucket-user`

```bash
atlantis server --bitbucket-user="myuser"
# or
ATLANTIS_BITBUCKET_USER="myuser"
```

Bitbucket username used for git operations. For Bitbucket Cloud, if `--bitbucket-api-user` is not specified, this value will also be used for API authentication.

### `--bitbucket-webhook-secret`

```bash
atlantis server --bitbucket-webhook-secret="secret"
# or (recommended)
ATLANTIS_BITBUCKET_WEBHOOK_SECRET="secret"
```

Secret used to validate Bitbucket webhooks.

::: warning SECURITY WARNING
If not specified, Atlantis won't be able to validate that the incoming webhook call came from Bitbucket.
This means that an attacker could spoof calls to Atlantis and cause it to perform malicious actions.
:::

### `--blocked-extra-args`

```bash
atlantis server --blocked-extra-args="-lock-timeout,-parallelism"
# or
ATLANTIS_BLOCKED_EXTRA_ARGS='-lock-timeout,-parallelism'
```

Comma-separated list of additional Terraform CLI flags that are not allowed in comment extra args (the flags after `--`).
These flags are always blocked, whether or not this flag is set: `-chdir,-plugin-dir,-out,-generate-config-out,-state,-state-out,-backup`.

Notes:

- `-chdir` and `-plugin-dir` are blocked because they move Terraform's working directory or provider source to a location the commenter controls.
- `-out`, `-generate-config-out`, `-state`, `-state-out` and `-backup` are blocked because they make Terraform write a file, or read state, at a path the commenter chooses. Atlantis manages the plan and state file locations itself.
- Setting this flag **adds** to the always-blocked list; it cannot unblock any of them.
- A comment that uses a blocked flag is rejected with `flag "<arg>" is not allowed in extra args`.
- To generate configuration for `import` blocks, which needs `-generate-config-out`, define a server-side [custom workflow](custom-workflows.md) whose `plan` step passes the flag in `extra_args`, for example `- plan: {extra_args: ["-generate-config-out=generated.tf"]}`, and select it for the project only while generating config.
- A flag is matched by name, so listing `-lock-timeout` blocks `-lock-timeout`, `--lock-timeout`, `-lock-timeout=VALUE` and `--lock-timeout=VALUE`. You do not need to list both dash spellings.
- Only comment extra args are checked. Flags set by the server operator, such as `extra_args` in a server-side workflow or in a repo-level workflow that the server allows, are passed to Terraform unchanged.
- Accepts a comma separated list, ex. `-flag1,-flag2`.

::: warning Behavior change
Previously, only `-chdir` and `-plugin-dir` were blocked by default, an entry matched only the dash spelling listed (`-foo` did not block `--foo`), and setting `--blocked-extra-args` replaced the defaults. Now `-out`, `-generate-config-out`, `-state`, `-state-out` and `-backup` are also always blocked, both dash spellings are matched, and `--blocked-extra-args` only adds flags. Comments such as `atlantis plan -- -generate-config-out=generated.tf` or `atlantis state rm ADDRESS -- -backup=FILE` now fail with `flag "<arg>" is not allowed in extra args`; move flags you still need into a server-side workflow's `extra_args`. An existing custom list keeps working and now also gets the built-in protections.
:::

### `--checkout-depth`

```bash
atlantis server --checkout-depth=0
# or
ATLANTIS_CHECKOUT_DEPTH=0
```

The number of commits to fetch from the branch. Used if `--checkout-strategy=merge` since the `--checkout-strategy=branch` (default) checkout strategy always defaults to a shallow clone using a depth of 1.
Defaults to `0`. See [Checkout Strategy](checkout-strategy.md) for more details.

### `--checkout-strategy`

```bash
atlantis server --checkout-strategy="<branch|merge>"
# or
ATLANTIS_CHECKOUT_STRATEGY="<branch|merge>"
```

How to check out pull requests. Use either `branch` or `merge`.
Defaults to `branch`. See [Checkout Strategy](checkout-strategy.md) for more details.

### `--config`

```bash
atlantis server --config="my/config/file.yaml"
# or
ATLANTIS_CONFIG="my/config/file.yaml"
```

YAML config file where flags can also be set. See [Config File](#config-file) for more details.

### `--data-dir`

```bash
atlantis server --data-dir="path/to/data/dir"
# or
ATLANTIS_DATA_DIR="path/to/data/dir"
```

Directory where Atlantis will store its data. Will be created if it doesn't exist.
Defaults to `~/.atlantis`. Atlantis will store its database, checked out repos, Terraform plans by default, and downloaded
Terraform binaries here. If Atlantis loses this directory, [locks](locking.md)
will be lost and unapplied plans will be lost.

Note that the atlantis user is restricted to `~/.atlantis`.
If you set the `--data-dir` flag to a path outside of Atlantis its home directory, ensure that you grant the atlantis user the correct permissions.

### `--default-tf-distribution`

```bash
atlantis server --default-tf-distribution="terraform"
# or
ATLANTIS_DEFAULT_TF_DISTRIBUTION="terraform"
```

Which TF distribution to use. Can be set to `terraform` or `opentofu`.

### `--default-tf-version`

```bash
atlantis server --default-tf-version="v0.12.31"
# or
ATLANTIS_DEFAULT_TF_VERSION="v0.12.31"
```

Terraform version to default to. Will download to `<data-dir>/bin/terraform<version>`
if not in `PATH`. See [Terraform Versions](terraform-versions.md) for more details.

::: warning Behavior change
Previously, the official Docker images put a bundled `terraform` on `PATH`, so the server started without this flag. Now the images ship no Terraform or OpenTofu binaries, and the server refuses to start with `terraform not found in $PATH` unless this flag is set. Set it (and [`--default-tf-distribution`](#default-tf-distribution) for OpenTofu) so Atlantis downloads that version, or mount or copy a binary onto `PATH` when downloads are blocked. See [Image variants](deployment.md#image-variants).
:::

### `--disable-apply-all`

```bash
atlantis server --disable-apply-all
# or
ATLANTIS_DISABLE_APPLY_ALL=true
```

Disable `atlantis apply` command so a specific project/workspace/directory has to
be specified for applies.

### `--disable-automerge-label`

```bash
atlantis server --disable-automerge-label="no-auto-merge"
# or
ATLANTIS_DISABLE_AUTOMERGE_LABEL="no-auto-merge"
```

Disable atlantis automerge only on pull requests with the specified label.
Defaults to an empty string, so no label disables automerge by default.
This flag has no effect unless automerge is enabled with `--automerge` or
repo-level `automerge: true`.

### `--disable-autoplan`

```bash
atlantis server --disable-autoplan
# or
ATLANTIS_DISABLE_AUTOPLAN=true
```

Disable atlantis auto planning.

### `--disable-autoplan-label`

```bash
atlantis server --disable-autoplan-label="no-autoplan"
# or
ATLANTIS_DISABLE_AUTOPLAN_LABEL="no-autoplan"
```

Disable atlantis auto planning only on pull requests with the specified label.

If `disable-autoplan` property is `true`, this flag has no effect.

### `--disable-global-apply-lock`

```bash
atlantis server --disable-global-apply-lock
# or
ATLANTIS_DISABLE_GLOBAL_APPLY_LOCK=true
```

If true, removes button in the UI that allows users to globally disable apply commands.

### `--disable-markdown-folding`

```bash
atlantis server --disable-markdown-folding
# or
ATLANTIS_DISABLE_MARKDOWN_FOLDING=true
```

Disable folding in markdown output using the `<details>` html tag.

### `--disable-repo-locking`

```bash
atlantis server --disable-repo-locking
# or
ATLANTIS_DISABLE_REPO_LOCKING=true
```

Stops atlantis from locking projects and or workspaces when running terraform.

### `--disable-unlock-label`

```bash
atlantis server --disable-unlock-label do-not-unlock
# or
ATLANTIS_DISABLE_UNLOCK_LABEL="do-not-unlock"
```

Stops atlantis from unlocking a pull request with this label. Defaults to "" (feature disabled).

### `--discard-approval-on-plan`

```bash
atlantis server --discard-approval-on-plan
# or
ATLANTIS_DISCARD_APPROVAL_ON_PLAN=true
```

If set, discard approval if a new plan has been executed. Currently only supported on GitHub and GitLab. For GitLab a bot, group or project token is required for this feature.
 Reference: [reset-approvals-of-a-merge-request](https://docs.gitlab.com/api/merge_request_approvals/#reset-approvals-of-a-merge-request)

### `--emoji-reaction`

```bash
atlantis server --emoji-reaction eyes
# or
ATLANTIS_EMOJI_REACTION=eyes
```

The emoji reaction to use for marking processed comments. Currently supported on Gitea, GitHub and GitLab. If not specified, Atlantis will not use an emoji reaction.
Defaults to "" (empty string).

::: warning NOTE
Each VCS provider supports a different list of emojis:

- [GitHub](https://docs.github.com/en/rest/reactions/reactions?apiVersion=2022-11-28#about-reactions)
- [GitLab](https://gitlab.com/gitlab-org/gitlab/-/blob/master/fixtures/emojis/digests.json)
- [Gitea](https://docs.gitea.com/administration/customizing-gitea#reactions)

   :::

### `--enable-diff-markdown-format`

```bash
atlantis server --enable-diff-markdown-format
# or
ATLANTIS_ENABLE_DIFF_MARKDOWN_FORMAT=true
```

Enable Atlantis to format Terraform plan output into a markdown-diff friendly format for color-coding purposes.

Useful to enable for use with GitHub. Changed lines inside Terraform heredoc and multiline-string diffs are also formatted so diff-aware markdown renderers can color them.

### `--enable-drift-detection` <Badge text="Experimental" type="warning"/>

See the [drift detection experiment](experiments.md#drift-detection) for limitations and graduation requirements.

Requires `drift-detection` in `experiments` and `api-secret`; otherwise, startup fails.

```bash
atlantis server --enable-drift-detection
# or
ATLANTIS_ENABLE_DRIFT_DETECTION=true
```

Enable drift detection API endpoints. Drift detection does not run Terraform apply, but
it does execute the normal plan lifecycle, including configured pre-workflow hooks,
custom workflows, custom plan steps, and Terraform plan commands. When enabled, Atlantis
will initialize in-memory storage for drift detection results and a remediation service,
making drift detection, status, and plan-only remediation endpoints functional. If drift [webhooks](sending-notifications-via-webhooks.md#drift-detection-webhooks)
are configured (`event: drift`), successful detection runs send notifications to Slack or HTTP endpoints,
including no-drift heartbeat results. Drift detection does not bypass team allowlists or PR-state
`plan_requirements` such as `approved` or `mergeable`; those checks fail closed when
they cannot be evaluated outside a pull request. Destructive drift remediation apply actions also require
`--enable-drift-remediation`. Defaults to `false`.

### `--enable-drift-remediation` <Badge text="Experimental" type="warning"/>

Part of the [drift detection experiment](experiments.md#drift-detection); its limitations and graduation requirements also apply to remediation.

Requires `drift-detection` in `experiments`, `api-secret`, and `enable-drift-detection`; otherwise, startup fails.

```bash
atlantis server --enable-drift-detection --enable-drift-remediation
# or
ATLANTIS_ENABLE_DRIFT_DETECTION=true
ATLANTIS_ENABLE_DRIFT_REMEDIATION=true
```

Enable destructive drift remediation apply actions on the `/api/drift/remediate` endpoint.
This flag requires `--enable-drift-detection`; without it, `action: "apply"` requests are
rejected while read-only drift detection remains available. This flag does not bypass
repository `apply_requirements`; requirements that need pull request state fail closed for
non-PR remediation requests. Defaults to `false`.

### `--enable-external-stores`

```bash
atlantis server --enable-external-stores
# or
ATLANTIS_ENABLE_EXTERNAL_STORES=true
```

Enable external storage backends configured in the server-side repo config (`external_stores` block). When set, Atlantis reads the `external_stores` section from the repo config YAML to initialize backends such as S3 for plan file persistence. See [External Plan Storage](server-side-repo-config.md#external-plan-storage) for the configuration syntax.

### `--enable-policy-checks`

```bash
atlantis server --enable-policy-checks
# or
ATLANTIS_ENABLE_POLICY_CHECKS=true
```

Enables atlantis to run server side policies on the result of a terraform plan. Policies are defined in [server side repo config](server-side-repo-config.md#reference).

### `--enable-profiling-api`

```bash
atlantis server --enable-profiling-api
# or
ATLANTIS_ENABLE_PROFILING_API=true
```

Enable [`net/http/pprof`](https://pkg.go.dev/net/http/pprof) endpoints for [continuous profiling](https://grafana.com/docs/pyroscope/latest/introduction/continuous-profiling/) of resources used by the server. See [profiling Go programs](https://go.dev/blog/pprof) for more information.

### `--enable-regexp-cmd`

```bash
atlantis server --enable-regexp-cmd
# or
ATLANTIS_ENABLE_REGEXP_CMD=true
```

Enable Atlantis to use regular expressions to run plan/apply commands against defined project names when `-p` flag is passed with it.

This can be used to run all defined projects (with the `name` key) in `atlantis.yaml` using `atlantis plan -p .*`.

The flag will only allow the regexes listed in the [`allowed_regexp_prefixes`](repo-level-atlantis-yaml.md#reference) key defined in the repo `atlantis.yaml` file. If the key is undefined, its value defaults to `[]` which will allow any regex.

This will not work with `-d` yet and to use `-p` the repo projects must be defined in the repo `atlantis.yaml` file.

When `--restrict-file-list` is enabled, regex project plans are limited to matching projects with files modified in the pull request. Without `--restrict-file-list`, regex project commands can still run against all matching projects.

::: warning SECURITY WARNING
It's not supposed to be used with `--disable-apply-all`.
The command `atlantis apply -p .*` will bypass the restriction and run apply on every project.
:::

### `--enable-terragrunt`

```bash
atlantis server --enable-terragrunt
# or
ATLANTIS_ENABLE_TERRAGRUNT=true
```

Run [Terragrunt](https://terragrunt.gruntwork.io) units without a custom workflow. Defaults to `false`.
See [Terragrunt](terragrunt.md) for details.

When enabled, in every project directory that contains a `terragrunt.hcl`:

- The built-in `init`, `plan`, `apply`, `import`, `state_rm` and `show` steps run as
  `terragrunt run -- <command>`, with Terragrunt pointed at the Terraform or OpenTofu binary Atlantis
  selected for the project. Directories without a `terragrunt.hcl` keep running Terraform or OpenTofu directly.
- Autoplan also plans a unit when a file it reads changes, such as an included `root.hcl`, a file read with
  `read_terragrunt_config()`, or a local module in its `terraform.source`. Atlantis asks
  `terragrunt find --json --reading` which files each unit reads.

Atlantis runs the `terragrunt` binary on its `PATH`, or downloads the one set with
[`--terragrunt-version`](#terragrunt-version).

::: warning SECURITY WARNING
Finding which files units read evaluates the HCL of every unit in the pull request, including functions such as
`run_cmd()`, with the Atlantis server's credentials. It runs while Atlantis works out which projects a command
covers, so before `plan_requirements` such as `approved` are checked, like a pre-workflow hook that generates
`atlantis.yaml` from Terragrunt configuration. Only enable it for repositories whose pull request authors you
trust to run code on the Atlantis server. See [Terragrunt](terragrunt.md#autoplanning).
:::

### `--executable-name`

```bash
atlantis server --executable-name="atlantis"
# or
ATLANTIS_EXECUTABLE_NAME="atlantis"
```

Comment command trigger executable name. Defaults to `atlantis`.

This is useful when running multiple Atlantis servers against a single repository.

Note: the "did you mean" misspelling warning only applies to the default executable name (`atlantis`). If you set a custom `--executable-name`, Atlantis won't warn about comments that are Levenshtein-close to it — this avoids spurious warnings when multiple servers with similar names (e.g. `atlantis-dev` and `atlantis-prod`) receive the same comment.

### `--experiments`

Server experiment permissions. The default list is empty. Names match exactly; unknown names or experimental settings without permission prevent startup. Each name permits its own HTTP routes; the feature's settings still control authentication and activation.

```sh
atlantis server --experiments=api,drift-detection
```

Set `ATLANTIS_EXPERIMENTS` to a comma-separated list, or use a YAML list under `experiments` in the server configuration file. Repeated flags append names. Flags override the environment, which overrides the configuration file; lists from different sources are not combined. Use `--experiments=` to clear the list.

See [Experiments](experiments.md) for supported names and compatibility details.

### `--fail-on-pre-workflow-hook-error`

```bash
atlantis server --fail-on-pre-workflow-hook-error
# or
ATLANTIS_FAIL_ON_PRE_WORKFLOW_HOOK_ERROR=true
```

Fail and do not run the requested Atlantis command if any of the pre workflow hooks error.

### `--gh-allow-mergeable-bypass-apply`

```bash
atlantis server --gh-allow-mergeable-bypass-apply
# or
ATLANTIS_GH_ALLOW_MERGEABLE_BYPASS_APPLY=true
```

Feature flag to enable ability to use `mergeable` mode with required apply status check.

### `--gh-app-id`

```bash
atlantis server --gh-app-id="00000"
# or
ATLANTIS_GH_APP_ID="00000"
```

GitHub app ID. If set, GitHub authentication will be performed as [an installation](https://docs.github.com/en/rest/apps/installations).

::: tip
A GitHub app can be created by starting Atlantis first, then pointing your browser at

```shell
$(hostname)/github-app/setup
```

You'll be redirected to GitHub to create a new app, and will then be redirected to

```shell
$(hostname)/github-app/exchange-code?code=some-code
```

After which Atlantis will display your new app's credentials: your app's ID, its generated `--gh-webhook-secret` and the contents of the file for `--gh-app-key-file`. Update your Atlantis config accordingly, and restart the server.
:::

### `--gh-app-installation-id`

```bash
atlantis server --gh-app-installation-id="123"
# or
ATLANTIS_GH_APP_INSTALLATION_ID="123"
```

The installation ID of a specific instance of a GitHub application. Normally this value is
derived by querying GitHub for the list of installations of the ID supplied via `--gh-app-id` and selecting
the first one found and where multiple installations results in an error. Use this flag if you have multiple
instances of Atlantis but you want to use a single already-installed GitHub app for all of them. You would normally do this if
you are running a proxy as your single GitHub application that will proxy to an appropriate Atlantis instance
based on the organization or user that triggered the webhook.

### `--gh-app-key`

```bash
atlantis server --gh-app-key="-----BEGIN RSA PRIVATE KEY-----(...)"
# or
ATLANTIS_GH_APP_KEY="-----BEGIN RSA PRIVATE KEY-----(...)"
```

The PEM encoded private key for the GitHub App.

::: warning SECURITY WARNING
The contents of the private key will be visible by anyone that can run `ps` or look at the shell history of the machine where Atlantis is running. Use `--gh-app-key-file` to mitigate that risk.
:::

### `--gh-app-key-file`

```bash
atlantis server --gh-app-key-file="path/to/app-key.pem"
# or
ATLANTIS_GH_APP_KEY_FILE="path/to/app-key.pem"
```

Path to a GitHub App PEM encoded private key file. If set, GitHub authentication will be performed as [an installation](https://docs.github.com/en/rest/apps/installations).

### `--gh-app-slug`

```bash
atlantis server --gh-app-slug="myappslug"
# or
ATLANTIS_GH_APP_SLUG="myappslug"
```

A slugged version of GitHub app name shown in pull requests comments, etc (not `Atlantis App` but something like `atlantis-app`). Atlantis uses this identity for functions such as `--hide-prev-plan-comments` and suppressing automatic replies to its own comments. When omitted, Atlantis attempts to discover the slug through the GitHub App API at startup. If discovery fails, Atlantis logs a warning and starts without these features. You can obtain the slug from your App settings by opening "Public page" from the left sidebar. The slug is the last part of the URL, e.g `https://github.com/apps/<slug>`.

### `--gh-hostname`

```bash
atlantis server --gh-hostname="my.github.enterprise.com"
# or
ATLANTIS_GH_HOSTNAME="my.github.enterprise.com"
```

Hostname of your GitHub Enterprise installation. If using [GitHub.com](https://github.com),
don't set. Defaults to `github.com`.

For GitHub Enterprise Cloud, use the tenant hostname, for example `tenant.ghe.com`. Do not include a scheme or an `api.` prefix; Atlantis derives the REST and GraphQL API endpoints from the hostname.

Atlantis requires the clone URL of every GitHub repository it receives, in webhooks
or from the GitHub API, to be on this host. The comparison ignores case and ports.

::: warning Behavior change
Previously, Atlantis checked only the path of a GitHub clone URL (`/owner/repo.git`) and accepted any host. Now the clone URL host of both the base and head repository must equal `--gh-hostname`, and a clone URL with no host is rejected. A mismatched pull request webhook is answered with HTTP 400 and the body contains `expected clone url host "<gh-hostname>" but had "<host>"`; nothing is planned. If you run GitHub Enterprise, set `--gh-hostname` to the host that appears in your repositories' clone URLs (the `clone_url` field in webhook payloads), and check webhook deliveries in GitHub for 400 responses after upgrading.
:::

### `--gh-org`

```bash
atlantis server --gh-org="myorgname"
# or
ATLANTIS_GH_ORG="myorgname"
```

GitHub organization name. Set to enable creating a private GitHub app for this organization.

### `--gh-team-allowlist`

```bash
atlantis server --gh-team-allowlist="myteam:plan, secteam:apply, devops-team:apply, devops-team:import"
# or
ATLANTIS_GH_TEAM_ALLOWLIST="myteam:plan, secteam:apply, devops-team:apply, devops-team:import"
```

In versions v0.35.0 and later, the GitHub team name can only be a slug because it is immutable.

In versions between v0.21.0 and v0.34.0, the GitHub team name can be a name or a slug.

In versions v0.20.1 and below, the GitHub team name required the case sensitive team name.

Comma-separated list of GitHub teams and permission pairs.

By default, any team can plan and apply.

GitHub team hierarchy is honored. If an allowlisted team has child teams, members of those child teams inherit the parent team's allowed commands.

::: tip
If you are using [policy checking](policy-checking.md), you must also allowlist the `policy_check` command for it to work on manual `atlantis plan` commands:

```bash
atlantis server --gh-team-allowlist="*:plan,*:policy_check,myteam:apply"
```

See [Policy Checking documentation](policy-checking.md#step-1-enable-the-workflow) for more details.
:::

### `--gh-token`

```bash
atlantis server --gh-token="token"
# or (recommended)
ATLANTIS_GH_TOKEN="token"
```

GitHub token of API user.

### `--gh-token-file`

```bash
atlantis server --gh-token-file="/path/to/token"
# or
ATLANTIS_GH_TOKEN_FILE="/path/to/token"
```

GitHub token of API user. The token is loaded from disk regularly to allow for rotation of the token without the need to restart the Atlantis server.

### `--gh-user`

```bash
atlantis server --gh-user="myuser"
# or
ATLANTIS_GH_USER="myuser"
```

GitHub username of API user. This user is also used by the flag `--hide-user-plan-comments` and will need to be updated if migrating to github EMU.

### `--gh-webhook-secret`

```bash
atlantis server --gh-webhook-secret="secret"
# or (recommended)
ATLANTIS_GH_WEBHOOK_SECRET="secret"
```

Secret used to validate GitHub webhooks (see [GitHub: Validating webhook deliveries](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries)).

::: warning SECURITY WARNING
If not specified, Atlantis won't be able to validate that the incoming webhook call came from GitHub.
This means that an attacker could spoof calls to Atlantis and cause it to perform malicious actions.
:::

### `--gitea-base-url`

```bash
atlantis server --gitea-base-url="http://your-gitea.corp:7990/basepath"
# or
ATLANTIS_GITEA_BASE_URL="http://your-gitea.corp:7990/basepath"
```

Base URL of Gitea installation. Must include `http://` or `https://`. Defaults to `https://gitea.com` if left empty/absent.

### `--gitea-page-size`

```bash
atlantis server --gitea-page-size=30
# or (recommended)
ATLANTIS_GITEA_PAGE_SIZE=30
```

Number of items on a single page in Gitea paged responses.

::: warning Configuration dependent
The default value conforms to the Gitea server's standard config setting: DEFAULT_PAGING_NUM
The highest valid value depends on the Gitea server's config setting: MAX_RESPONSE_ITEMS
:::

### `--gitea-token`

```bash
atlantis server --gitea-token="token"
# or (recommended)
ATLANTIS_GITEA_TOKEN="token"
```

Gitea app password of API user.

### `--gitea-user`

```bash
atlantis server --gitea-user="myuser"
# or
ATLANTIS_GITEA_USER="myuser"
```

Gitea username of API user.

### `--gitea-webhook-secret`

```bash
atlantis server --gitea-webhook-secret="secret"
# or (recommended)
ATLANTIS_GITEA_WEBHOOK_SECRET="secret"
```

Secret used to validate Gitea webhooks.

::: warning SECURITY WARNING
If not specified, Atlantis won't be able to validate that the incoming webhook call came from Gitea.
This means that an attacker could spoof calls to Atlantis and cause it to perform malicious actions.
:::

### `--gitlab-group-allowlist`

```bash
atlantis server --gitlab-group-allowlist="myorg/mygroup:plan, myorg/secteam:apply, myorg/devops:apply, myorg/devops:import"
# or
ATLANTIS_GITLAB_GROUP_ALLOWLIST="myorg/mygroup:plan, myorg/secteam:apply, myorg/devops:apply, myorg/devops:import"
```

Comma-separated list of GitLab groups and permission pairs.

By default, any group can plan and apply.

::: warning NOTE
Atlantis needs to be able to view the listed group members, inaccessible or non-existent groups are silently ignored.
:::

### `--gitlab-hostname`

```bash
atlantis server --gitlab-hostname="my.gitlab.enterprise.com"
# or
ATLANTIS_GITLAB_HOSTNAME="my.gitlab.enterprise.com"
```

Hostname of your GitLab Enterprise installation. If using [GitLab.com](https://gitlab.com),
don't set. Defaults to `gitlab.com`.

### `--gitlab-status-retry-enabled`

```bash
atlantis server --gitlab-status-retry-enabled
# or
ATLANTIS_GITLAB_STATUS_RETRY_ENABLED=true
```

Enable enhanced retry logic for GitLab pipeline status updates with exponential backoff.

Defaults to `false`.

### `--gitlab-token`

```bash
atlantis server --gitlab-token="token"
# or (recommended)
ATLANTIS_GITLAB_TOKEN="token"
```

GitLab token of API user.

### `--gitlab-user`

```bash
atlantis server --gitlab-user="myuser"
# or
ATLANTIS_GITLAB_USER="myuser"
```

GitLab username of API user.

### `--gitlab-webhook-secret`

```bash
atlantis server --gitlab-webhook-secret="secret"
# or (recommended)
ATLANTIS_GITLAB_WEBHOOK_SECRET="secret"
```

Secret used to validate GitLab webhooks.

::: warning SECURITY WARNING
If not specified, Atlantis won't be able to validate that the incoming webhook call came from GitLab.
This means that an attacker could spoof calls to Atlantis and cause it to perform malicious actions.
:::

### `--help`

```bash
atlantis server --help
```

View help.

### `--hide-prev-plan-comments`

```bash
atlantis server --hide-prev-plan-comments
# or
ATLANTIS_HIDE_PREV_PLAN_COMMENTS=true
```

Hide previous plan comments to declutter PRs. This is only supported in
GitHub and GitLab and Bitbucket currently and is not enabled by default.

For Bitbucket, the comments are deleted rather than hidden as Bitbucket does not support hiding comments.

For GitHub, ensure the `--gh-user` is set appropriately or comments will not be hidden.

When using a GitHub App, Atlantis automatically discovers its identity if `--gh-app-slug` is omitted. If discovery fails, the server still starts, but previous comments cannot be hidden and automatic replies to its own comments cannot be suppressed. Set `--gh-app-slug` explicitly if automatic discovery is unavailable.

### `--hide-unchanged-plan-comments`

```bash
atlantis server --hide-unchanged-plan-comments
# or
ATLANTIS_HIDE_UNCHANGED_PLAN_COMMENTS=true
```

Remove no-changes plan comments from the pull request.

This is useful when you have many projects and want to keep the pull request clean from useless comments.

### `--ignore-vcs-status-names`

```bash
atlantis server --ignore-vcs-status-names="status1,status2"
# or
ATLANTIS_IGNORE_VCS_STATUS_NAMES=status1,status2
```

Comma separated list of VCS status names from other atlantis services.
When `gh-allow-mergeable-bypass-apply` is true, will ignore status checks
(e.g. `status1/plan`, `status1/apply`, `status2/plan`, `status2/apply`)
from other Atlantis services when checking if the PR is mergeable.
Currently only implemented for GitHub.

### `--include-git-untracked-files`

```bash
atlantis server --include-git-untracked-files
# or
ATLANTIS_INCLUDE_GIT_UNTRACKED_FILES=true
```

Include git untracked files in the Atlantis modified file list.
Used for example with [CDK Terrain](custom-workflows.md#cdk-terrain-cdktn) pre-workflow hooks that
dynamically generate Terraform files.

### `--language`

```bash
atlantis server --language="en"
# or
ATLANTIS_LANGUAGE="en"
```

Language used for Atlantis pull request comments. Defaults to `en`.

Supported values:

- `en` (English)
- `es` (Spanish)

Atlantis normalizes locale-style values (for example `es-MX` resolves to `es`).
If an unsupported language is configured and `--language-config-file` is not set,
Atlantis returns a validation error at startup.

Built-in language strings are loaded from:

- `server/i18n/locales/en.yaml`
- `server/i18n/locales/es.yaml`

### `--language-config-file`

```bash
atlantis server --language="de" --language-config-file="/etc/atlantis/language.yaml"
# or
ATLANTIS_LANGUAGE_CONFIG_FILE="/etc/atlantis/language.yaml"
```

Optional path to a custom YAML language catalog. Values in this file override
the selected built-in language, and partial overrides are supported.

When `--language-config-file` is set, unsupported `--language` values are allowed
and Atlantis falls back to built-in English for unspecified strings.

Expected YAML schema:

```yaml
pull_request_label: Pull Request (custom)
merge_request_label: Merge Request (custom)
command_titles:
  plan: Plan (custom)
  apply: Apply (custom)
```

For complete markdown wording customization, keep using
`--markdown-template-overrides-dir`.

### `--locking-db-type`

```bash
atlantis server --locking-db-type="<boltdb|redis>"
# or
ATLANTIS_LOCKING_DB_TYPE="<boltdb|redis>"
```

The locking database type to use for storing plan and apply locks. Defaults to `boltdb`.

::: warning Deprecated
`boltdb` is deprecated. Single-instance installs should move to the
[durable storage](experiments.md#durable-storage) experiment with SQLite. See the
[BoltDB deprecation notice](experiments.md#boltdb-deprecation) for the timeline and
migration steps. `redis` is not deprecated.
:::

Notes:

- If set to `boltdb`, only one process may have access to the boltdb instance.
- If set to `redis`, use `--redis-host` and `--redis-port` for single-node mode, or `--redis-cluster-addresses` for Redis Cluster mode. Use `--redis-password` and (optionally) `--redis-username` only if your Redis deployment requires authentication.

The durable-storage experiment uses the structured `storage.database` setting instead. Do not combine `storage` with an explicit `locking-db-type`. See [Durable storage](experiments.md#durable-storage).

### `--log-level`

```bash
atlantis server --log-level="<debug|info|warn|error>"
# or
ATLANTIS_LOG_LEVEL="<debug|info|warn|error>"
```

Log level. Defaults to `info`.

### `--markdown-template-overrides-dir`

```bash
atlantis server --markdown-template-overrides-dir="path/to/templates/"
# or
ATLANTIS_MARKDOWN_TEMPLATE_OVERRIDES_DIR="path/to/templates/"
```

This will be available in v0.21.0.

Directory where Atlantis will read in overrides for markdown templates used to render comments on pull requests.
Markdown template overrides may be specified either in individual files, or all together in a single file. All template
override files _must_ have the `.tmpl` extension, otherwise they will not be parsed.

Markdown templates which may have overrides can be found [markdown templates directory](https://github.com/runatlantis/atlantis/tree/main/server/events/templates)

Please be mindful that settings like `--enable-diff-markdown-format` depend on logic defined in the templates. It is
possible to diverge from expected behavior, if care is not taken when overriding default templates.

Defaults to the atlantis home directory `/home/atlantis/.markdown_templates/` in `/$HOME/.markdown_templates`.

### `--max-comments-per-command`

```bash
atlantis server --max-comments-per-command=100
# or
ATLANTIS_MAX_COMMENTS_PER_COMMAND=100
```

Limit the number of comments published after a command is executed, to prevent spamming your VCS and Atlantis to get throttled as a result. Defaults to `100`. Set this option to `0` to disable log truncation. Note that the truncation will happen on the top of the command output, to preserve the most important parts of the output, often displayed at the end.

When command output exceeds the VCS comment size limit (or when this limit applies), Atlantis splits the output into multiple comments using **intelligent comment splitting**. Split points are chosen so that markdown structure is preserved: the splitter detects whether it is inside a code block (`` ``` ``), a `<details>` block, or inline code (`` ` ``), and inserts appropriate closing and continuation markers so that each comment renders correctly. Continuation comments are labeled with the command name (e.g. "Continued plan output from previous comment") when available.

### `--parallel-apply`

```bash
atlantis server --parallel-apply
# or
ATLANTIS_PARALLEL_APPLY=true
```

Whether to run apply operations in parallel. Defaults to `false`. Explicit declaration in [repo config](repo-level-atlantis-yaml.md#run-plans-and-applies-in-parallel) takes precedence.

### `--parallel-plan`

```bash
atlantis server --parallel-plan
# or
ATLANTIS_PARALLEL_PLAN=true
```

Whether to run plan operations in parallel. Defaults to `false`. Explicit declaration in [repo config](repo-level-atlantis-yaml.md#run-plans-and-applies-in-parallel) takes precedence.

### `--parallel-pool-size`

```bash
atlantis server --parallel-pool-size=100
# or
ATLANTIS_PARALLEL_POOL_SIZE=100
```

Max size of the wait group that runs parallel plans and applies (if enabled). Defaults to `15`

The limit is per command: it also caps the projects of one API plan or drift detection request that plan at once.

### `--pending-apply-status`

```bash
atlantis server --pending-apply-status
# or (recommended)
ATLANTIS_PENDING_APPLY_STATUS=true
```

Set the commit status to pending when there are planned changes that haven't been applied.
This prevents merge requests from being merged until all Terraform applies are completed if you have `Pipelines must succeed` enabled on your repository.

When enabled, after running `atlantis plan`, the MR status will show as pending if there are changes
to apply. Once all projects are successfully applied (or show no changes), the status will update to success.
Projects with no Terraform changes are counted as up to date rather than applied. If a pull request has both
up-to-date projects and projects still waiting to apply, the Atlantis apply commit status remains pending
until all changed projects are applied.

Defaults to `false`.

Only supported on GitLab

### `--port`

```bash
atlantis server --port=4141
# or
ATLANTIS_PORT=4141
```

Port to bind to. Defaults to `4141`.

### `--quiet-policy-checks`

```bash
atlantis server --quiet-policy-checks
# or
ATLANTIS_QUIET_POLICY_CHECKS=true
```

Exclude policy check comments from pull requests unless there's an actual error from conftest. This also excludes warnings. Defaults to `false`.

### `--redis-cluster-addresses`

```bash
atlantis server --redis-cluster-addresses="redis-node-0:6379,redis-node-1:6379,redis-node-2:6379"
# or
ATLANTIS_REDIS_CLUSTER_ADDRESSES="redis-node-0:6379,redis-node-1:6379,redis-node-2:6379"
```

Comma-delimited list of Redis cluster node addresses in the format `host:port`. When set, Atlantis uses Redis Cluster mode instead of single-node mode. This is mutually exclusive with `--redis-host`/`--redis-port` (which are used for single-node mode).

### `--redis-db`

```bash
atlantis server --redis-db=0
# or
ATLANTIS_REDIS_DB=0
```

The Redis Database to use when using a Locking DB type of `redis`. Defaults to `0`.

### `--redis-host`

```bash
atlantis server --redis-host="localhost"
# or
ATLANTIS_REDIS_HOST="localhost"
```

The Redis Hostname for when using a Locking DB type of `redis`.

### `--redis-insecure-skip-verify`

```bash
atlantis server --redis-insecure-skip-verify=false
# or
ATLANTIS_REDIS_INSECURE_SKIP_VERIFY=false
```

Controls whether the Redis client verifies the Redis server's certificate chain and host name. If true, accepts any certificate presented by the server and any host name in that certificate. Defaults to `false`.

::: warning SECURITY WARNING
If this is enabled, TLS is susceptible to machine-in-the-middle attacks unless custom verification is used.
:::

### `--redis-password`

```bash
atlantis server --redis-password="password123"
# or (recommended)
ATLANTIS_REDIS_PASSWORD="password123"
```

The Redis Password for when using a Locking DB type of `redis`.

### `--redis-port`

```bash
atlantis server --redis-port=6379
# or
ATLANTIS_REDIS_PORT=6379
```

The Redis Port for when using a Locking DB type of `redis`. Defaults to `6379`.

### `--redis-tls-enabled`

```bash
atlantis server --redis-tls-enabled=false
# or
ATLANTIS_REDIS_TLS_ENABLED=false
```

Enables a TLS connection, with min version of 1.2, to Redis when using a Locking DB type of `redis`. Defaults to `false`.

### `--redis-username`

```bash
atlantis server --redis-username="myuser"
# or
ATLANTIS_REDIS_USERNAME="myuser"
```

The Redis Username for when using a Locking DB type of `redis`. Useful when Redis is configured with ACL-based authentication.

### `--repo-allowlist`

```bash
# NOTE: Use single quotes to avoid shell expansion of *.
atlantis server --repo-allowlist='github.com/myorg/*'
# or
ATLANTIS_REPO_ALLOWLIST='github.com/myorg/*'
```

Atlantis requires you to specify an allowlist of repositories it will accept webhooks from.

Notes:

- Accepts a comma separated list, ex. `definition1,definition2`
- Format is `{hostname}/{owner}/{repo}`, ex. `github.com/runatlantis/atlantis`
- `*` matches any characters, ex. `github.com/runatlantis/*` will match all repos in the runatlantis organization
- An entry beginning with `!` negates it, ex. `github.com/foo/*,!github.com/foo/bar` will match all github repos in the `foo` owner _except_ `bar`.
- For Bitbucket Server: `{hostname}` is the domain without scheme and port, `{owner}` is the name of the project (not the key), and `{repo}` is the repo name
  - User (not project) repositories take on the format: `{hostname}/{full name}/{repo}` (e.g., `bitbucket.example.com/Jane Doe/myatlantis` for username `jdoe` and full name `Jane Doe`, which is not very intuitive)
- For Azure DevOps the allowlist takes one of two forms: `{owner}.visualstudio.com/{owner}/{project}/{repo}` or `dev.azure.com/{owner}/{project}/{repo}`
- Microsoft is in the process of changing Azure DevOps to the latter form, so it may be safest to always specify both formats in your repo allowlist for each repository until the change is complete.

Examples:

- Allowlist `myorg/repo1` and `myorg/repo2` on `github.com`
  - `--repo-allowlist=github.com/myorg/repo1,github.com/myorg/repo2`
- Allowlist all repos under `myorg` on `github.com`
  - `--repo-allowlist='github.com/myorg/*'`
- Allowlist all repos under `myorg` on `github.com`, excluding `myorg/untrusted-repo`
  - `--repo-allowlist='github.com/myorg/*,!github.com/myorg/untrusted-repo'`
- Allowlist all repos in my GitHub Enterprise installation
  - `--repo-allowlist='github.yourcompany.com/*'`
- Allowlist all repos under `myorg` project `myproject` on Azure DevOps
  - `--repo-allowlist='myorg.visualstudio.com/myorg/myproject/*,dev.azure.com/myorg/myproject/*'`
- Allowlist all repositories
  - `--repo-allowlist='*'`

### `--repo-config`

```bash
atlantis server --repo-config="path/to/repos.yaml"
# or
ATLANTIS_REPO_CONFIG="path/to/repos.yaml"
```

Path to a YAML server-side repo config file. See [Server Side Repo Config](server-side-repo-config.md).

### `--repo-config-json`

```bash
atlantis server --repo-config-json='{"repos":[{"id":"/.*/", "apply_requirements":["mergeable"]}]}'
# or
ATLANTIS_REPO_CONFIG_JSON='{"repos":[{"id":"/.*/", "apply_requirements":["mergeable"]}]}'
```

Specify server-side repo config as a JSON string. Useful if you don't want to write a config file to disk.
See [Server Side Repo Config](server-side-repo-config.md) for more details.

::: tip
If specifying a [Workflow](custom-workflows.md#reference), [step](custom-workflows.md#step)'s
can be specified as follows:

```json
{
   "repos": [],
   "workflows": {
      "custom": {
         "plan": {
            "steps": [
               "init",
               {
                  "plan": {
                     "extra_args": ["extra", "args"]
                  }
               },
               {
                  "run": "my custom command"
               }
            ]
         }
      }
   }
}
```

:::

### `--restrict-file-list`

```bash
atlantis server --restrict-file-list
# or (recommended)
ATLANTIS_RESTRICT_FILE_LIST=true
```

`--restrict-file-list` will block plan requests from projects outside the files modified in the pull request.
When `--enable-regexp-cmd` is also enabled, regex project plans such as `atlantis plan -p .*` are scoped to matching projects with files modified in the pull request.
Defaults to `false`.

### `--share-plan-dir`

```bash
atlantis server --share-plan-dir="path/to/local/plan/dir"
# or
ATLANTIS_SHARE_PLAN_DIR="path/to/local/plan/dir"
```

Directory where Atlantis will store local Terraform plan files. If unset, this defaults to the resolved `--data-dir` value so existing installations keep the same on-disk layout. When set to a different directory, checked out repositories remain under `--data-dir` and generated `.tfplan` files use the same repo, pull request, workspace, and project path layout under `--share-plan-dir`.

### `--silence-allowlist-errors`

```bash
atlantis server --silence-allowlist-errors
# or
ATLANTIS_SILENCE_ALLOWLIST_ERRORS=true
```

Some users use the `--repo-allowlist` flag to control which repos Atlantis
responds to. Normally, if Atlantis receives a pull request webhook from a repo not listed
in the allowlist, it will comment back with an error. This flag disables that commenting.

Some users find this useful because they prefer to add the Atlantis webhook
at an organization level rather than on each repo.

### `--silence-fork-pr-errors`

```bash
atlantis server --silence-fork-pr-errors
# or
ATLANTIS_SILENCE_FORK_PR_ERRORS=true
```

Normally, if Atlantis receives a pull request webhook from a fork and --allow-fork-prs is not set,
it will comment back with an error. This flag disables that commenting.

### `--silence-no-projects`

```bash
atlantis server --silence-no-projects
# or
ATLANTIS_SILENCE_NO_PROJECTS=true
```

`--silence-no-projects` will tell Atlantis to ignore PRs if none of the modified files are part of a project defined in the `atlantis.yaml` file.
This flag ensures an Atlantis server only responds to its explicitly declared projects.
This has no effect if projects are undefined in the repo level `atlantis.yaml`.
This also silences targeted commands (e.g. `atlantis plan -d mydir` or `atlantis apply -p myproj`) so if the project is not in the repo config `atlantis.yaml`, these commands will not run or report back in a comment.

This is useful when running multiple Atlantis servers against a single repository so you can
delegate work to each Atlantis server. Also useful when used with pre_workflow_hooks to dynamically generate an `atlantis.yaml` file.

### `--silence-vcs-status-no-plans`

```bash
atlantis server --silence-vcs-status-no-plans
# or
ATLANTIS_SILENCE_VCS_STATUS_NO_PLANS=true
```

`--silence-vcs-status-no-plans` will tell Atlantis to ignore setting VCS status on plans if none of the modified files are part of a project defined in the `atlantis.yaml` file.

### `--silence-vcs-status-no-projects`

```bash
atlantis server --silence-vcs-status-no-projects
# or
ATLANTIS_SILENCE_VCS_STATUS_NO_PROJECTS=true
```

`--silence-vcs-status-no-projects` will tell Atlantis to ignore setting VCS status on any command if none of the modified files are part of a project defined in the `atlantis.yaml` file.

### `--skip-clone-no-changes`

```bash
atlantis server --skip-clone-no-changes
# or
ATLANTIS_SKIP_CLONE_NO_CHANGES=true
```

`--skip-clone-no-changes` will skip cloning the repo during autoplan if there are no changes to Terraform projects. This will only apply for GitHub and GitLab and only for repos that have `atlantis.yaml` file. Defaults to `false`.

### `--slack-token`

```bash
atlantis server --slack-token=token
# or (recommended)
ATLANTIS_SLACK_TOKEN='token'
```

API token for Slack notifications. See [Using Slack hooks](sending-notifications-via-webhooks.md#using-slack-hooks).

### `--ssl-cert-file`

```bash
atlantis server --ssl-cert-file="/etc/ssl/certs/my-cert.crt"
# or
ATLANTIS_SSL_CERT_FILE="/etc/ssl/certs/my-cert.crt"
```

File containing x509 Certificate used for serving HTTPS.
If the cert is signed by a CA, the file should be the concatenation
of the server's certificate, any intermediates, and the CA's certificate.

### `--ssl-key-file`

```bash
atlantis server --ssl-key-file="/etc/ssl/private/my-cert.key"
# or
ATLANTIS_SSL_KEY_FILE="/etc/ssl/private/my-cert.key"
```

File containing x509 private key matching `--ssl-cert-file`.

### `--stats-namespace`

```bash
atlantis server --stats-namespace="myatlantis"
# or
ATLANTIS_STATS_NAMESPACE="myatlantis"
```

Namespace for emitting stats/metrics. See [stats](stats.md) section.

### `--terragrunt-download-password`

```bash
atlantis server --terragrunt-download-password="my-password"
# or
ATLANTIS_TERRAGRUNT_DOWNLOAD_PASSWORD="my-password"
```

Password for HTTP basic auth when downloading Terragrunt from a custom
[`--terragrunt-download-url`](#terragrunt-download-url) mirror. Used with
[`--terragrunt-download-username`](#terragrunt-download-username).

::: warning SECURITY WARNING
Setting sensitive credentials via command line flags is insecure. Credentials could be exposed via
shell history or process listings. Set this via the `ATLANTIS_TERRAGRUNT_DOWNLOAD_PASSWORD` environment
variable instead.
:::

### `--terragrunt-download-token`

```bash
atlantis server --terragrunt-download-token="my-token"
# or
ATLANTIS_TERRAGRUNT_DOWNLOAD_TOKEN="my-token"
```

Bearer token for authenticating against a custom [`--terragrunt-download-url`](#terragrunt-download-url)
mirror. Takes precedence over `--terragrunt-download-username`/`--terragrunt-download-password` when both
are set.

::: warning SECURITY WARNING
Setting sensitive credentials via command line flags is insecure. Credentials could be exposed via
shell history or process listings. Set this via the `ATLANTIS_TERRAGRUNT_DOWNLOAD_TOKEN` environment
variable instead.
:::

### `--terragrunt-download-url`

```bash
atlantis server --terragrunt-download-url="https://mirror.example.com/terragrunt"
# or
ATLANTIS_TERRAGRUNT_DOWNLOAD_URL="https://mirror.example.com/terragrunt"
```

Defaults to `https://github.com/gruntwork-io/terragrunt/releases/download`. Base URL that
[`--terragrunt-version`](#terragrunt-version) downloads from, for example a mirror in an airgapped
environment. Atlantis fetches `<url>/v<version>/terragrunt_<os>_<arch>` and `<url>/v<version>/SHA256SUMS`,
the same layout as a Terragrunt GitHub release.

A mirror that requires authentication takes [`--terragrunt-download-token`](#terragrunt-download-token), or
[`--terragrunt-download-username`](#terragrunt-download-username) and
[`--terragrunt-download-password`](#terragrunt-download-password). Atlantis sends them only to the mirror's
scheme, host and port, including on retries, and drops them when a redirect leads elsewhere. They require a
custom URL, so they are never sent to `github.com`.

### `--terragrunt-download-username`

```bash
atlantis server --terragrunt-download-username="my-username"
# or
ATLANTIS_TERRAGRUNT_DOWNLOAD_USERNAME="my-username"
```

Username for HTTP basic auth when downloading Terragrunt from a custom
[`--terragrunt-download-url`](#terragrunt-download-url) mirror. Used with
[`--terragrunt-download-password`](#terragrunt-download-password).

### `--terragrunt-version`

```bash
atlantis server --enable-terragrunt --terragrunt-version="1.2.2"
# or
ATLANTIS_TERRAGRUNT_VERSION="1.2.2"
```

Terragrunt version that Atlantis downloads and runs when [`--enable-terragrunt`](#enable-terragrunt) is set.
Atlantis downloads it once into its data directory and checks it against the release's `SHA256SUMS`
before first use. It uses a `terragrunt<version>` binary already on its `PATH` instead, if there is one.

If not set, Atlantis runs the `terragrunt` binary found on its `PATH`, for example one added to a custom
image. Downloads respect [`--tf-download`](#tf-download): with downloads disabled, the binary must already
be on the `PATH` or in the data directory.

Requires `--enable-terragrunt`.

::: warning
The checksum file comes from the same place as the binary, so it guards against a corrupted or truncated
download, not against a compromised release. Atlantis does not verify the release signatures.
:::

### `--tf-distribution`

  <Badge text="Deprecated" type="warn"/>
  Deprecated for `--default-tf-distribution`.

### `--tf-download`

```bash
atlantis server --tf-download=false
# or
ATLANTIS_TF_DOWNLOAD=false
```

Defaults to `true`. Allow Atlantis to list and download additional versions of Terraform.
Setting this to `false` can be useful in an air-gapped environment where a download mirror is not available.

### `--tf-download-password` <Badge text="v0.42.0+" type="info"/>

```bash
atlantis server --tf-download-password="my-password"
# or
ATLANTIS_TF_DOWNLOAD_PASSWORD="my-password"
```

Password for HTTP basic auth when downloading Terraform from a custom `--tf-download-url` mirror.

::: warning SECURITY WARNING
Setting sensitive credentials via command line flags is insecure. Credentials could be exposed via
shell history or process listings. Set this via the `ATLANTIS_TF_DOWNLOAD_PASSWORD` environment
variable instead.
:::

### `--tf-download-token` <Badge text="v0.42.0+" type="info"/>

```bash
atlantis server --tf-download-token="my-token"
# or
ATLANTIS_TF_DOWNLOAD_TOKEN="my-token"
```

Bearer token for authenticating against a custom `--tf-download-url` mirror. Takes precedence over
`--tf-download-username`/`--tf-download-password` when both are set.

::: warning SECURITY WARNING
Setting sensitive credentials via command line flags is insecure. Credentials could be exposed via
shell history or process listings. Set this via the `ATLANTIS_TF_DOWNLOAD_TOKEN` environment
variable instead.
:::

### `--tf-download-url` <Badge text="v0.18.0+" type="info"/>

```bash
atlantis server --tf-download-url="https://releases.company.com"
# or
ATLANTIS_TF_DOWNLOAD_URL="https://releases.company.com"
```

Defaults to `https://releases.hashicorp.com`. Set a custom URL to resolve Terraform versions and
download binaries from a mirror, for example in an airgapped environment where the public endpoint
is unavailable. The mirror must match the HashiCorp releases directory structure and serve
`terraform/index.json` under the configured base URL for version resolution.

A custom mirror URL is required when any of `--tf-download-username`, `--tf-download-password`, or
`--tf-download-token` is set.

The mirror applies to Terraform projects, including those that set `terraform_distribution: terraform`
when the server defaults to OpenTofu.

This has no impact if `--tf-download` is set to `false`.

### `--tf-download-username` <Badge text="v0.42.0+" type="info"/>

```bash
atlantis server --tf-download-username="my-username"
# or
ATLANTIS_TF_DOWNLOAD_USERNAME="my-username"
```

Username for HTTP basic auth when downloading Terraform from a custom `--tf-download-url` mirror.
Has no effect if `--tf-download-token` is also set, since the bearer token takes precedence.

### `--tfe-hostname` <Badge text="v0.8.3+" type="info"/>

```bash
atlantis server --tfe-hostname="my-terraform-enterprise.company.com"
# or
ATLANTIS_TFE_HOSTNAME="my-terraform-enterprise.company.com"
```

Hostname of your Terraform Enterprise installation to be used in conjunction with
`--tfe-token`. See [Terraform Cloud](terraform-cloud.md) for more details.
If using Terraform Cloud (i.e. you don't have your own Terraform Enterprise installation)
no need to set since it defaults to `app.terraform.io`.

### `--tfe-local-execution-mode`

```bash
atlantis server --tfe-local-execution-mode
# or
ATLANTIS_TFE_LOCAL_EXECUTION_MODE=true
```

Enable if you're using local execution mode (instead of TFE/C's remote execution mode). See [Terraform Cloud](terraform-cloud.md) for more details.

### `--tfe-token`

```bash
atlantis server --tfe-token="xxx.atlasv1.yyy"
# or (recommended)
ATLANTIS_TFE_TOKEN='xxx.atlasv1.yyy'
```

A token for Terraform Cloud/Terraform Enterprise integration. See [Terraform Cloud](terraform-cloud.md) for more details.

### `--use-tf-plugin-cache`

```bash
atlantis server --use-tf-plugin-cache=false
```

Set to false if you want to disable terraform plugin cache.

This flag is useful when having multiple projects that need to run a plan and apply in the same PR to avoid the race condition of `plugin_cache_dir` concurrently, this is a terraform known issue, more info:

- [plugin_cache_dir concurrently discussion](https://github.com/hashicorp/terraform/issues/31964)
- [PR to improve the situation](https://github.com/hashicorp/terraform/pull/33479)

The effect of the race condition is more evident when using parallel configuration to run plan and apply. Disabling the use of plugin cache will impact the performance when starting a new plan or apply, but in large Atlantis deployments with multiple projects and shared modules the use of `--parallel_plan` and `--parallel_apply` is mandatory for an efficient management of the PRs.

### `--var-file-allowlist`

```bash
atlantis server --var-file-allowlist='/path/to/tfvars/dir'
# or
ATLANTIS_VAR_FILE_ALLOWLIST='/path/to/tfvars/dir'
```

Comma-separated list of additional directory paths where [variable definition files](https://developer.hashicorp.com/terraform/language/values/variables#variable-definitions-tfvars-files) can be read from.
The paths in this argument should be absolute paths. Relative paths and globbing are currently not supported.
If this argument is not provided, it defaults to Atlantis' data directory, determined by the `--data-dir` argument.

Notes:

- The allowlist is enforced for every comment command that passes `-var-file` to Terraform (`plan`, `apply`, `import` and `state rm`), and for both the `-var-file` and `--var-file` spellings.
- Only `-var-file` values given in comment extra args are checked. Var files named in workflow `extra_args` are not.
- A path inside the repository is always allowed as written, but once the repository is cloned the file is resolved with symbolic links followed. A link committed to the repository that points outside both the repository and the allowlisted directories is rejected, and so is a link whose target does not exist. A var file path may not contain a `..` element, because the operating system follows a symbolic link before applying `..`.

::: warning Behavior change
Previously, the allowlist was checked only for `atlantis plan`, only for the single-dash `-var-file` spelling, and only against the path as written. Now it is checked for `plan`, `apply`, `import` and `state rm`, for every spelling (`-var-file`, `--var-file`, with a space or `=`), and again after cloning with symbolic links resolved. Rejected paths fail with `var file path <path> is not allowed by the current allowlist: [<dirs>]`, `var file path <path> resolves to <target>, which is not allowed by the current allowlist: [<dirs>]`, `var file path <path> is a symbolic link whose target does not exist` or `var file path <path> must not contain '..' elements`. Move shared var files into the repository or an allowlisted directory, and replace links that point outside them with real files.
:::

### `--vcs-status-name`

```bash
atlantis server --vcs-status-name="atlantis-dev"
# or
ATLANTIS_VCS_STATUS_NAME="atlantis-dev"
```

Name used to identify Atlantis when updating a pull request status. Defaults to `atlantis`.

This is useful when running multiple Atlantis servers against a single repository so you can
give each Atlantis server its own unique name to prevent the statuses clashing.

### `--web-basic-auth`

```bash
atlantis server --web-basic-auth
# or
ATLANTIS_WEB_BASIC_AUTH=true
```

Enable Basic Authentication on the Atlantis web service.

### `--web-password`

```bash
atlantis server --web-password="atlantis"
# or
ATLANTIS_WEB_PASSWORD="atlantis"
```

Password used for Basic Authentication on the Atlantis web service. Defaults to `atlantis`.

### `--web-username`

```bash
atlantis server --web-username="atlantis"
# or
ATLANTIS_WEB_USERNAME="atlantis"
```

Username used for Basic Authentication on the Atlantis web service. Defaults to `atlantis`.

### `--webhook-http-headers`

```bash
atlantis server --webhook-http-headers='{"Authorization":"Bearer some-token","X-Custom-Header":["value1","value2"]}'
# or
ATLANTIS_WEBHOOK_HTTP_HEADERS='{"Authorization":"Bearer some-token","X-Custom-Header":["value1","value2"]}'
```

Additional headers added to each HTTP POST payload when using [http webhooks](sending-notifications-via-webhooks.md#using-http-webhooks)
provided as a JSON string. The map key is the header name and the value is the header value
(string) or values (array of string).

### `--websocket-check-origin`

```bash
atlantis server --websocket-check-origin
# or
ATLANTIS_WEBSOCKET_CHECK_ORIGIN=true
```

Only allow websockets connection when they originate from the running Atlantis web server

### `--write-git-creds`

```bash
atlantis server --write-git-creds
# or
ATLANTIS_WRITE_GIT_CREDS=true
```

Write out a .git-credentials file with the provider user and token to allow
cloning private modules over HTTPS or SSH. See [Git Credential Store documentation](https://git-scm.com/docs/git-credential-store) for more information.

Follow the `git::ssh`
