# Terragrunt

Atlantis can run [Terragrunt](https://terragrunt.gruntwork.io) units with one server flag, without a
custom workflow, a generated `atlantis.yaml` or a pre-workflow hook.

```bash
atlantis server --enable-terragrunt --terragrunt-version="1.2.2"
# or
ATLANTIS_ENABLE_TERRAGRUNT=true
ATLANTIS_TERRAGRUNT_VERSION=1.2.2
```

With the Helm chart, set both as `environment` values.

## What it does

A project directory that contains a `terragrunt.hcl` is a Terragrunt unit. In a unit, the built-in
`init`, `plan`, `apply`, `import`, `state_rm` and `show` steps run as `terragrunt run -- <command>`
with the same arguments Atlantis would pass to Terraform. Everything that builds on those steps keeps
working: plan comments, `-target` and other arguments after `--` in a comment, saved plan files,
policy checks, locks and automerge.

Directories without a `terragrunt.hcl` keep running Terraform or OpenTofu directly, so one repository
can hold both.

Atlantis finds units the same way it finds Terraform projects: with
[autodiscover](repo-level-atlantis-yaml.md#autodiscovery-config), or listed under `projects` in `atlantis.yaml`.
Each unit is one project, with its own plan, lock and status.

### Terraform and OpenTofu versions

Atlantis still selects the Terraform or OpenTofu binary for each unit, from the server defaults,
`terraform_version` and `terraform_distribution` in `atlantis.yaml`, or `required_version` in the
unit's `.tf` files. It passes that binary to Terragrunt as `TG_TF_PATH`. A unit with no `.tf` files of
its own uses the server default; Terragrunt's `terraform_version_constraint` is checked by Terragrunt,
not used by Atlantis to pick a version.

### Environment

Terragrunt runs with these variables. Set any of them in the Atlantis environment to override it,
except `TG_TF_PATH`:

| Variable | Value | Why |
| --- | --- | --- |
| `TG_TF_PATH` | the binary Atlantis selected | the unit uses the same version Atlantis reports |
| `TG_NON_INTERACTIVE` | `true` | no prompts |
| `TG_TF_FORWARD_STDOUT` | `true` | comments show Terraform's own output |
| `TG_LOG_LEVEL` | `error` | Terragrunt log lines would break the JSON that `show` writes for policy checks |

With [`--use-tf-plugin-cache`](server-configuration.md#use-tf-plugin-cache) (the default), Terraform
inside `.terragrunt-cache` uses the shared provider cache, so each unit does not download its
providers again.

## Autoplanning

Units share configuration: an included `root.hcl`, files read with `read_terragrunt_config()`, a
`terraform.source` module. A change to one of those files changes every unit that reads it, although
the file is not in the unit's directory.

With `--enable-terragrunt`, Atlantis asks Terragrunt which files each unit reads before it decides
what to plan:

```bash
terragrunt find --json --reading
```

It then also plans a unit when the pull request changes:

* a file the unit reads, such as `root.hcl`, an `account.hcl` or an `_envcommon` file it includes;
* any file in a local module of its `terraform.source`, or in a local module that module calls;
* any file in a local module that the unit's own `.tf` files call.

This works with [autodiscover](repo-level-atlantis-yaml.md#autodiscovery-config) and with projects
listed in `atlantis.yaml`, on top of their `when_modified` patterns, and it also decides whether a
unit is affected for the [`undiverged`](command-requirements.md#undiverged) requirement. No generated
`atlantis.yaml` is needed.

Atlantis runs `terragrunt find` only when the repository has a `terragrunt.hcl`, and reuses the
result while the clone stays at the same commit. If Terragrunt cannot parse a unit, for example
because a shared file has a syntax error, the command fails with Terragrunt's message instead of
planning fewer units.

With [`--skip-clone-no-changes`](server-configuration.md#skip-clone-no-changes), Atlantis always
clones a repository when Terragrunt support is on, because which files units read is only known from
the files themselves.

::: warning SECURITY WARNING
`terragrunt find --reading` evaluates the HCL of every unit in the pull request, including functions
such as `run_cmd()`, with the Atlantis server's credentials. It runs while Atlantis works out which
projects a command covers, so before [`plan_requirements`](command-requirements.md) such as
`approved` are checked, and it covers every unit in the repository, not only the changed ones. A
pre-workflow hook that generates `atlantis.yaml` from Terragrunt configuration has the same
exposure. Only enable it for repositories whose pull request authors you trust to run code on the
Atlantis server.
:::

## Getting the terragrunt binary

* With [`--terragrunt-version`](server-configuration.md#terragrunt-version), Atlantis downloads that
  release once into its data directory and checks it against the release's `SHA256SUMS`. Use
  [`--terragrunt-download-url`](server-configuration.md#terragrunt-download-url) for a mirror, with
  [`--terragrunt-download-token`](server-configuration.md#terragrunt-download-token) or
  [`--terragrunt-download-username`](server-configuration.md#terragrunt-download-username) and
  [`--terragrunt-download-password`](server-configuration.md#terragrunt-download-password) if it
  requires authentication.
* Without it, Atlantis runs the `terragrunt` binary on its `PATH`, for example one added to a
  [custom image](deployment.md#customization).

## Custom workflows

`--enable-terragrunt` changes only the built-in steps. A workflow made of `run` steps that call
`terragrunt` itself, such as the [custom workflow](custom-workflows.md#terragrunt) example, keeps
working as before. Since built-in steps now handle units, such a workflow is no longer needed for
the common case.

## Not supported

* `terragrunt run --all` and [Terragrunt stacks](https://docs.terragrunt.com/features/stacks/)
  (`terragrunt.stack.hcl`). Atlantis plans and applies one unit per project.
* Ordering between units through `dependency` blocks. Use
  [`execution_order_group` or `depends_on`](repo-level-atlantis-yaml.md#order-of-planning-applying) in
  `atlantis.yaml`, or apply the dependency in an earlier pull request.
