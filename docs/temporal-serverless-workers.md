# Temporal Serverless Workers (PR 23)

Cloud Run Worker Pools run the existing long-lived Go worker. Temporal manages
instance counts through its Worker Controller; no autoscaling service is deployed
in this project. This is a public-preview integration. Cloud operations, image
pushes, Temporal deployment changes and load traffic require explicit approval.

## Compatibility and eligibility gates

- The pinned Go SDK v1.51.0 exposes `worker.DeploymentOptions`,
  `WorkerDeploymentVersion`, `DefaultVersioningBehavior` and queue dispatch limits.
  The Google provider remains locked at 7.46.2. No dependency upgrade is needed.
  Terraform retains its existing >= 1.10 requirement.
- Verify the actual namespace is **GCP-hosted** in Temporal Cloud and that its
  Workers UI supports Google Cloud Run compute configuration. An AWS namespace
  cannot manage these GCP pools. An endpoint suffix alone does not prove eligibility.
- Copy exact account-specific impersonator emails from Workers > Create Worker
  Deployment > Access. Do not infer them from the namespace name.
- Use the Temporal Cloud UI to register and promote deployment versions.
  Self-hosted serverless setup is separate and is not provisioned here.
- Namespace hosting, account access, pool connection/update access and real scaling
  remain unverified until the operator checks the actual deployment. Validate
  Connection checks read access; only an actual scaling event tests update access.

## Ownership and capacity

| Setting | Owner | Initial value |
|---|---|---|
| Build image, environment, runtime account | Terraform | immutable image per build |
| Managed pool instance count | Temporal | initial 0, minimum 0, maximum 3 per build |
| Utilization target / scale-down stabilization | Temporal version compute config | 0.8 / 90 seconds |
| Activity / Workflow Task slots | Worker | 30 / 20 per process |
| Activity starts across the task queue | Temporal server, configured by all pollers | 10 attempts/second |
| Graceful worker shutdown | Worker | 8 seconds |

`scaling_mode = "MANUAL"` means Cloud Run accepts an externally supplied count.
Temporal supplies that count. Terraform ignores only
`scaling[0].manual_instance_count` on managed pools; it continues to own images,
configuration and IAM. Manual fallback operates the same versioned pools.
Three instances is a **per-build** cap. Retained builds can run simultaneously;
review aggregate capacity/cost during rollout. Do not overwrite an existing build's
image or configuration to release different code. Add a new map key instead.

The scaler has only `run.workerpools.get` and `run.workerpools.update`, with
resource-level IAM grants on the configured managed pools only. Its Token
Creator grants name only Temporal's provided identities. Its `actAs` grant names
only the dedicated worker runtime account. The runtime account can read only the
Temporal key secret. IAM Credentials API is enabled for impersonation. No database,
secret, image-writing or broad Cloud Run administration grant is added to the scaler.
The Cloud Run update permission cannot be restricted to a single field by IAM;
the resource grants limit which pools it can update. Google permission names use
lowercase `workerpools`, although Temporal's preview guide currently spells them
`workerPools`; follow [Google's IAM reference](https://docs.cloud.google.com/run/docs/reference/iam/permissions).

## Worker configuration and local development

Local `make run-worker` still uses localhost, h2c, and an unversioned task queue.
Leave deployment identifiers unset and `TEMPORAL_WORKER_USE_VERSIONING=false`.
Versioned workers require that flag plus `TEMPORAL_WORKER_DEPLOYMENT_NAME` and
`TEMPORAL_WORKER_BUILD_ID`. They default every registered Workflow to **Pinned**.
Each process uses a UUID worker identity so Cloud Run instances are distinguishable
without a metadata plugin or additional dependencies.

`TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND=10` is a positive finite rate. All
pollers sharing the queue, including manually operated workers, must agree on it; differing
values overwrite the server's setting as workers poll. Eager Activity execution is
disabled explicitly. The limit includes provider, persistence and retry Activities.
It is not a provider RPC quota: verification/screening also read identity, and
retries consume more calls. Main BE remains at most three instances with seven
database connections each; Third-party remains one instance. Measure these limits
before raising the queue rate or instance cap.

## First managed deployment

1. Complete the existing [Cloud Run service deployment](cloud-run-deployment.md),
   migration and PR 17 data/history reconciliation gates. Build/push a new worker
   using the existing Dockerfile with `APP=worker`; use a unique image digest.
2. Verify namespace eligibility and UI access above. Supply the exact existing
   endpoint, namespace, task queue and pinned secret version in Terraform inputs.
3. If the old PR 22 `onboarding-worker` pool exists in Terraform state, removing
   its resource definition proposes deletion. Its deletion protection blocks that
   apply. Drain/reconcile unversioned executions and approve a staged retirement
   before applying this configuration to that state. Retain the prior configuration
   for that retirement; do not remove it from state to bypass protection. Versioned
   workers cannot transparently take over retained unversioned executions.
4. Add the new immutable build to `worker_builds` and fill
   `temporal_impersonator_service_account_emails`. Set
   `temporal_worker_deployment_name="onboarding"`. Keep Main BE and Third-party
   enabled. Run local validation and review a complete Terraform plan. Apply only
   with explicit approval. Review any legacy-pool retirement separately.
5. Read `managed_worker_pools`, `worker_scaler_service_account` and
   `worker_deployment_name` outputs. The new pool initially has zero instances.
   Terraform does not create or promote Temporal deployment versions.
6. In the intended Temporal Cloud namespace, open **Workers > Create Worker Deployment**. Enter the deployment name from Terraform (for example, `onboarding`) and the exact Build ID from `worker_builds` (for example, `pr23-build-1`). For later builds, add a version to the existing deployment rather than creating a different deployment name.
7. Select **Google Cloud Run** as the compute provider. Under Resource, enter the GCP project, region and pool from `managed_worker_pools`. Under Access, use the `worker_scaler_service_account` output, not the runtime account. Under Scaling and Lifecycle, explicitly set minimum **0**, maximum **3**, initial **0**, utilization target **0.8** and scale-down stabilization **90 seconds**. Inspect an existing version before editing it.
8. Save the version and use **Validate Connection** from its Actions menu. Inspect the saved settings, then use the UI action to make the version **Current** when ready to route new executions to it. Registration alone does not promote the version. Connection validation checks read access; a real scaling event must still verify update access.
9. Submit a synthetic application through Main BE. Confirm tasks cause capacity to
   rise from zero, pollers identify the expected deployment/build, and the Workflow
   completes after terminal persistence. Inspect sanitized logs and history.
   Run a full Terraform plan after Temporal scales the pool: **no count reset must
   be proposed**. Local validation cannot establish live drift handling.

## Release, rollback and manual fallback

Add a pool for each new build, register its version, validate and promote it. Keep
older pools/images and their IAM access until all pinned executions, including
human-review waits, have drained. Sleeping executions require no continuously
running process but can need their old build again when signaled or updated.
Changing Current affects new routing; it does not migrate pinned executions.
Do not delete old builds merely because their current instance count is zero.

For rollback, promote a previously tested registered build compatible with the
current services/schema. Executions already pinned to a newer build still need
that build; do not reset them automatically. Inventory PR 22 unversioned executions
and keep their old worker available until they finish or are reconciled.

There is no separate legacy Worker Pool definition. Manual fallback uses the
existing versioned pools. To manually operate a build, first disable that version's controller
through Temporal's reviewed operations/UI, then manually set the matching pool's
count or run its exact image with the same deployment/build identifiers. Terraform
still ignores that pool's count. Confirm no controller is concurrently resizing
it before manual changes; re-enable managed ownership deliberately afterward.
Never run workers against a queue whose service endpoints use a different database.

## Retry and cold-start boundary

Activities retain 10-second attempts, a 60-second total budget and at most three
attempts with 1s/2x/10s backoff. Scale-to-zero cold starts and queue throttling consume
the total budget. A sufficiently large backlog can produce FAILED_TECHNICAL or
unresolved persistence according to the existing policy; scaling does not extend
deadlines or restart terminal applications. The initial zero minimum must pass
the load acceptance checks; if measured cold starts cannot meet the budget, report
the failure and obtain a separate capacity/deadline decision before rollout.
The eight-second shutdown remains inside the default termination window. Activities
may be interrupted and retried; no exactly-once side effects are assumed.

See [load tests and evidence requirements](worker-load-testing.md).

References: [Temporal Cloud Run setup](https://docs.temporal.io/production-deployment/worker-deployments/serverless-workers/cloud-run),
[Go worker setup](https://docs.temporal.io/develop/go/workers/serverless-workers/cloud-run),
[official IAM module](https://github.com/temporalio/terraform-modules/tree/main/modules/serverless-workers/gcp/cloud-run),
[Google overview](https://cloud.google.com/blog/products/serverless/temporal-serverless-workers-on-cloud-run-worker-pools).
