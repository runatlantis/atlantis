# Real-time logs

Atlantis supports streaming terraform logs in real time by default. Currently, only two commands are supported

* atlantis plan
* atlantis apply

::: warning
Not all custom workflow outputs and other terraform commands are supported. Support for terragrunt has been added, see examples in [Custom Workflows](./custom-workflows.md#terragrunt).
:::

In order to view real-time terraform logs, a user can navigate through the *details* section of a given project's plan or apply status check.

![Plan Command](./images/plan.png)

This will link to the Atlantis UI which provides real-time logging in addition to native terraform syntax highlighting.

![Plan Output](./images/plan_output.png)

::: warning
By default, Atlantis stores logs in memory and clears them when the PR closes. With [durable storage](./experiments.md#job-logs), logs survive restarts. They are deleted 7 days after the PR closes by default, or 7 days after the job completes for API calls without a PR. The job page then says that the output was deleted. Set `storage.retention.logs` to change the period.
:::
