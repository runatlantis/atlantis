## ✅ Plan ready to apply

**Project:** `monitoring` · **Directory:** `infra/monitoring` · **Workspace:** `production`

| Import | Add | Change | Destroy | Forget |
|---:|---:|---:|---:|---:|
| 0 | 2 | 1 | 0 | 0 |

<details>
<summary>➕ Create (1)</summary>

- `aws_sns_topic.alerts`

</details>

```diff
Terraform will perform the following actions:

  # aws_sns_topic.alerts will be created
  + resource "aws_sns_topic" "alerts" {
      + name = "alerts"
    }

Plan: 2 to add, 1 to change, 0 to destroy.
```

#### Next step

To apply this plan, comment:

```shell
atlantis apply -p monitoring
```

<details>
<summary>🛠️ Other actions</summary>

* To **plan** this project again, comment:
  ```shell
  atlantis plan -p monitoring
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=monitoring)

</details>
