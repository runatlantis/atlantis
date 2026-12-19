## ❌ Apply did not complete

**Project:** `network` · **Directory:** `infra/network` · **Workspace:** `production`

> [!CAUTION]
> Terraform may have changed some resources before it stopped.
> Review the current state and create a new plan before you apply again.

#### Error

```text
running "terraform apply" in "/atlantis/repos/acme/infra/42/default/infra/network": exit status 1
aws_vpc.main: Modifying... [id=vpc-0a1b2c3d]

Error: updating aws_vpc.main: the session token expired
```

#### Next step

Correct the error, then comment:

```shell
atlantis plan -p network
```
