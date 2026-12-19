## ❌ Plan failed

**Directory:** `infra/database` · **Workspace:** `production`

> [!IMPORTANT]
> Atlantis could not create a plan. Correct the error, then run the plan again.

#### Error

```text
Error: Failed to get existing workspaces: the backend credentials have expired
```

<details>
<summary>📄 Show plan output</summary>

```text
running "terraform init" in "/atlantis/repos/acme/infra/42/default/infra/database": exit status 1
Initializing the backend...

Error: Failed to get existing workspaces: the backend credentials have expired
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
retrying
```

</details>

#### Next step

Correct the error, then comment:

```shell
atlantis plan -d infra/database -w production
```
