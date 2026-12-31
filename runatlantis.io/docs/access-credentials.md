# Git Host Access Credentials

This page describes how to create credentials for your Git host (GitHub, GitLab, Gitea, Bitbucket, or Azure DevOps)

that Atlantis will use to make API calls.

## Create an Atlantis user (optional)

We recommend creating a new user named **@atlantis** (or something close) or using a dedicated CI user.

This isn't required (you can use an existing user or github app credentials), however all the comments that Atlantis writes
will come from that user so it might be confusing if it's coming from a personal account.

![Example Comment](./images/example-comment.png)
<p align="center"><i>An example comment coming from the @atlantisbot user</i></p>

## Generating an Access Token

Once you've created a new user (or decided to use an existing one), you need to
generate an access token. Read on for the instructions for your specific Git host:

* [GitHub](#github-user)
* [GitHub app](#github-app)
* [GitLab](#gitlab)
* [Gitea](#gitea)
* [Bitbucket Cloud (bitbucket.org)](#bitbucket-cloud-bitbucket-org)
* [Bitbucket Server (aka Stash)](#bitbucket-server-aka-stash)
* [Azure DevOps](#azure-devops)

### GitHub user

* Create a [Personal Access Token](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/creating-a-personal-access-token#creating-a-fine-grained-personal-access-token)
* Create the token with **repo** scope
  * The following repository permissions are the minimum required:
    * Commit statuses: read and write (to update the PR with indicators of plan/apply/policy job states)
    * Contents: read only (to fetch the files changed and clone the repository)
    * Metadata: read only (this will be automatically selected as mandatory when Contents is set to read-only)
    * Pull requests: read and write (to comment and react on the PR)
* Record the access token
::: warning
Your Atlantis user must also have "Write permissions" (for repos in an organization) or be a "Collaborator" (for repos in a user account) to be able to set commit statuses:
![Atlantis status](./images/status.png)
:::

### GitHub app

#### Create the GitHub App Using Atlantis

::: warning
Available in Atlantis versions **newer** than 0.13.0.
:::

::: warning
While no GitHub App is configured, the `/github-app/setup` and `/github-app/exchange-code` pages are reachable by anyone who can reach Atlantis, and the exchange page displays the new app's private key and webhook secret. Protect them during installation by also passing `--web-basic-auth --web-username <user> --web-password <password>`, and only run the setup from a trusted network. Atlantis ties the GitHub redirect to the setup page with a one-time `state` nonce and an `HttpOnly` cookie set on the browser that opened the setup page. Both expire after 10 minutes, so complete the flow in one sitting from the same browser, with cookies enabled, and reload the setup page if it expires or the exchange fails.
:::

::: warning Behavior change
Previously, `/github-app/exchange-code` accepted any `code` without checking where the flow started, and both pages kept working after an app had been created until Atlantis was restarted with GitHub credentials. Now the redirect must carry the `state` issued by `/github-app/setup` and arrive in the same browser within 10 minutes, and both pages return HTTP 400 `Atlantis already has GitHub credentials` as soon as one exchange succeeds, so record the credentials shown before leaving the page. A redirect from another browser, with cookies blocked, or after 10 minutes returns HTTP 400 `GitHub app setup state is not valid for this browser, start again from /github-app/setup` or `GitHub app setup state expired, start again from /github-app/setup`; open `/github-app/setup` again in one browser and finish without delay.
:::

* Start Atlantis with fake github username and token (`atlantis server --gh-user fake --gh-token fake --repo-allowlist 'github.com/your-org/*' --atlantis-url https://$ATLANTIS_HOST`). If installing as an **Organization**, remember to add `--gh-org your-github-org` to this command.
* Visit `https://$ATLANTIS_HOST/github-app/setup` and click on **Setup** to create the app on GitHub. You'll be redirected back to Atlantis
* A link to install your app, along with its secrets, will be shown on the screen. Record your app's credentials and install your app for your user/org by following said link.
* Create a file with the contents of the GitHub App Key, e.g. `atlantis-app-key.pem`
* Restart Atlantis with new flags: `atlantis server --gh-app-id <your id> --gh-app-key-file atlantis-app-key.pem --gh-webhook-secret <your secret> --write-git-creds --repo-allowlist 'github.com/your-org/*' --atlantis-url https://$ATLANTIS_HOST`.

  NOTE: Instead of using a file for the GitHub App Key you can also pass the key value directly using `--gh-app-key`. You can also create a config file instead of using flags. See [Server Configuration](server-configuration.md#config-file).

::: warning
Only a single installation per GitHub App is supported at the moment.
:::

::: tip NOTE
GitHub App handles the webhook calls by itself, hence there is no need to create webhooks separately. If webhooks were created manually, those can be removed when using GitHub App. Otherwise, there would be 2 calls to Atlantis resulting in locking errors on path/workspace.

Webhooks can either be created manually or managed by the GitHub App for repositories that trigger Atlantis. If manually creating (see the [section below](access-credentials.md#manually-creating-the-github-app)), do not specify webhook details in the GitHub app configuration settings. In both cases it is strongly recommended to protect the webhooks using a secret. See [Webhook Secrets](webhook-secrets.md#webhook-secrets)
:::

#### Manually Creating the GitHub app

* Create the GitHub app as an Administrator
  * Ensure the app is registered / installed with the organization / user
  * See the GitHub app [documentation](https://docs.github.com/en/apps/creating-github-apps/about-creating-github-apps/about-creating-github-apps)
* Create a file with the contents of the GitHub App Key, e.g. `atlantis-app-key.pem`
* Start Atlantis with the following flags: `atlantis server --gh-app-id <your id> --gh-installation-id <installation id> --gh-app-key-file atlantis-app-key.pem --gh-webhook-secret <your secret> --write-git-creds --repo-allowlist 'github.com/your-org/*' --atlantis-url https://$ATLANTIS_HOST`.

  NOTE: Instead of using a file for the GitHub App Key you can also pass the key value directly using `--gh-app-key`. You can also create a config file instead of using flags. See [Server Configuration](server-configuration.md#config-file).

::: tip NOTE
Manually installing the GitHub app means that the credentials can be shared by many Atlantis installations. This has the benefit of centralizing repository access for shared modules / code.
:::

::: tip NOTE
Repositories must be manually registered with the created GitHub app to allow Atlantis to interact with Pull Requests.
:::

::: tip NOTE
Atlantis uses the GitHub App slug to identify its own comments. If `--gh-app-slug` is omitted, Atlantis attempts to discover it automatically at startup. If discovery fails, Atlantis logs a warning and starts without hiding previous comments or suppressing automatic replies to its own comments. See [GitHub App slug](server-configuration.md#gh-app-slug).
:::

#### Permissions

GitHub App needs these permissions. These are automatically set when a GitHub app is created.

::: tip NOTE
Since v0.19.7, a new permission for `Administration` has been added. If you have already created a GitHub app, updating Atlantis to v0.19.7 will not automatically add this permission, so you will need to set it manually.

Since v0.22.3, a new permission for `Members` has been added, which is required for features that apply permissions to an organizations team members rather than individual users. Like the `Administration` permission above, updating Atlantis will not automatically add this permission, so if you wish to use features that rely on checking team membership you will need to add this manually.

Since v0.30.0, a new permission for `Actions` has been added, which is required for checking if a pull request is mergeable while bypassing the apply check. Updating Atlantis will not automatically add this permission, so you will need to add this manually.
:::

| Type            | Access              |
| --------------- | ------------------- |
| Administration  | Read-only           |
| Checks          | Read and write      |
| Commit statuses | Read and write      |
| Contents        | Read and write      |
| Issues          | Read and write      |
| Metadata        | Read-only (default) |
| Pull requests   | Read and write      |
| Webhooks        | Read and write      |
| Members         | Read-only           |
| Actions         | Read-only           |

### GitLab

* Follow: [GitLab: Create a personal access token](https://docs.gitlab.com/user/profile/personal_access_tokens/#create-a-personal-access-token)
* Create a token with **api** scope
* Record the access token

#### Fine-grained personal access tokens

Instead of a token with the broad **api** scope, you can use a
[GitLab fine-grained personal access token](https://docs.gitlab.com/auth/tokens/fine_grained_access_tokens/).
Fine-grained tokens are generally available from GitLab 19.2 (beta in 18.10).

Atlantis only uses the REST API, so grant the permissions below.
The token creation form groups permissions into **Group and project**, **User** and **Global** sections.
Under **Group and project**, select the group or projects Atlantis serves.

| Resource      | Permissions          | Section           | Used for                                                          |
| ------------- | -------------------- | ----------------- | ----------------------------------------------------------------- |
| Work Item     | Create, Read, Update | Group and project | Posting, updating, listing and reacting to merge request comments |
| Merge Request | Read, Merge          | Group and project | Reading merge requests, approvals and diffs; automerge            |
| Commit        | Read                 | Group and project | Reading the head pipeline and commit statuses                     |
| Commit Status | Create               | Group and project | Setting the Atlantis commit statuses                              |
| Repository    | Read                 | Group and project | Fetching `atlantis.yaml`                                          |
| Project       | Read                 | Group and project | Looking up the project and its clone URL                          |
| Code          | Download             | Group and project | Cloning over HTTPS                                                |
| User          | Read                 | User              | Identifying the Atlantis user and hiding its own comments         |
| Metadata      | Read                 | Global            | Detecting the GitLab version (required at startup)                |

Add these permissions for optional features:

| Feature                                                                                                      | Resource      | Permissions | Section           |
| ------------------------------------------------------------------------------------------------------------ | ------------- | ----------- | ----------------- |
| [`--gitlab-group-allowlist`](server-configuration.md#gitlab-group-allowlist) or policy sets with team owners | User          | Read        | Global            |
| [`--gitlab-group-allowlist`](server-configuration.md#gitlab-group-allowlist) or policy sets with team owners | Member        | Read        | Group and project |
| [`--discard-approval-on-plan`](server-configuration.md#discard-approval-on-plan)                             | Merge Request | Approve     | Group and project |
| Terraform modules from the GitLab registry (token also passed to Terraform)                                  | Package       | Read        | Group and project |

::: warning NOTE

* The token owner must also have the access needed for each operation. Merging requires at least the Developer role, or Maintainer if the target branch is protected.
* **Code: Download** is also required on any project that hosts private Terraform modules Atlantis clones.
* Atlantis does not give its token to Terraform. If you also pass it yourself, for example as `TF_TOKEN_gitlab_com`, so Terraform can use the GitLab Terraform module registry, the token needs **Package: Read**.
  GitLab treats this as a group permission, so select the group that owns the modules.
  Without it, `terraform init` fails with `error looking up module versions: 403 Forbidden`.
* On public projects, GitLab can treat a read without the right permission as an anonymous request and return only public data, with no error.
  Make sure every permission above is granted, because a missing read permission may not produce a `403`.
* A missing permission on a write returns `403 Forbidden` with `insufficient_granular_scope`, which names the permission to add.
:::

### Gitea

* Go to "Profile and Settings" > "Settings" in Gitea (top-right)
* Go to "Applications" under "User Settings" in Gitea
* Create a token under the "Manage Access Tokens" with the following permissions:
  * issue: Read and Write
  * repository: Read and Write
  * user: Read
* Record the access token

### Bitbucket Cloud (bitbucket.org)

* Create an App Password by following [BitBucket Cloud: Create an app password](https://support.atlassian.com/bitbucket-cloud/docs/create-an-app-password/)
* Label the password "atlantis"
* Select **Pull requests**: **Read** and **Write** so that Atlantis can read your pull requests and write comments to them. If you want to enable the [hide-prev-plan-comments](server-configuration.md#hide-prev-plan-comments) feature and thus delete old comments, please add **Account**: **Read** as well.
* **Account**: **Read** also allows Atlantis to identify and ignore its own comments. For scoped API tokens, the equivalent permission is `read:user:bitbucket`. If the identity lookup fails, Atlantis logs a warning and continues normal command processing. In that case, its own comments may still be parsed as commands, including producing parsing errors.
* Record the access token

### Bitbucket Server (aka Stash)

* Click on your avatar in the top right and select **Manage account**
* Click **Personal access tokens** in the sidebar
* Click **Create a token**
* Name the token **atlantis**
* Give the token **Read** Project permissions and **Write** Pull request permissions
* Click **Create** and record the access token

  NOTE: Atlantis will send the token as a [Bearer Auth to the Bitbucket API](https://confluence.atlassian.com/bitbucketserver/http-access-tokens-939515499.html#HTTPaccesstokens-UsingHTTPaccesstokens) instead of using Basic Auth.

### Azure DevOps

* Create a Personal access token by following [Azure DevOps: Use personal access tokens to authenticate](https://docs.microsoft.com/en-us/azure/devops/organizations/accounts/use-personal-access-tokens-to-authenticate?view=azure-devops)
* Label the password "atlantis"
* The minimum scopes required for this token are:
  * Code (Read & Write)
  * Code (Status)
  * Member Entitlement Management (Read)
* Record the access token

## Next Steps

Once you've got your user and access token, you're ready to create a webhook secret. See [Creating a Webhook Secret](webhook-secrets.md).
