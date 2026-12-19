## ✅ Policy Check passed

**Project:** `network` · **Directory:** `infra/network` · **Workspace:** `production`

All policy sets passed.

| Policy set | Result | Approvals |
|---|---|---:|
| `production-safety` | ✅ Passed | — |

<details>
<summary>📄 Review policy output</summary>


#### Policy Set: `production-safety`
```diff
FAIL - <redacted plan file> - main - Production resources must not be destroyed

2 tests, 1 passed, 0 warnings, 1 failure, 0 exceptions
```


</details>

#### Next step

To apply this plan, comment:

```shell
atlantis apply -p network
```

<details>
<summary>🛠️ Other actions</summary>

* To run the policy check again, **plan** this project again by commenting:
  ```shell
  atlantis plan -p network
  ```
* To **delete** this plan and lock, click [here](https://atlantis.example.com/lock?id=network)

</details>
