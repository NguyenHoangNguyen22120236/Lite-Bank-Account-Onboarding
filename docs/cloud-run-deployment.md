# Cloud Run services, migration Job, and Temporal Worker Pool

This operator-run guide requires separate approval for cloud operations. Terraform
never executes migrations. Local Compose and Make workflows remain available.

## Configuration

| Component | CPU / memory | Instances | Concurrency | Egress |
|---|---|---|---|---|
| Main BE | 1 / 512 MiB | 0–3 | 20 | Direct VPC, private ranges only |
| Third-party | 1 / 512 MiB | min 1, max 1 | 20 | Cloud Run default |
| Migration Job | 1 / 512 MiB | one task, parallelism 1 | N/A | Direct VPC, private ranges only |
| Worker Pool | 1 / 512 MiB | manual 0–3, default 1 | 30 Activities / 20 Workflow Tasks per instance | Cloud Run default |

Services use default HTTPS `run.app` URLs, HTTP/2 forwarding to container port
8080 (`h2c`), HTTP/1 `/health` startup/liveness probes, and JSON logs on stdout.
Cloud Run supplies `PORT`. Health indicates a running HTTP process; it does not
continuously check dependencies. Main BE connects to PostgreSQL and Temporal
before listening. Both services drain HTTP requests for up to eight seconds on
SIGTERM, within Cloud Run's termination window.

The PostgreSQL pool opens and maintains 7 connections per instance (asynchronously
at startup): nominally 21 across Main BE even when database traffic is idle,
plus migration and administrative clients. Allow database headroom for temporary
Cloud Run instance-limit overruns during maintenance/traffic surges. Third-party
has exactly one configured instance, which is not a singleton execution guarantee.

Invocation IAM checks are disabled and ingress allows all traffic, including the
internal RPCs. This is an unauthenticated training deployment using synthetic data.
No load balancer, NAT, application authentication, or deployment CI is included.
PR 22 adds the optional Worker Pool described below; these HTTP services alone
do not process Temporal tasks.

Private database traffic uses the existing VPC, subnet and Private Services Access.
Public Temporal Cloud traffic uses Cloud Run's default internet path without NAT.
The same-project Cloud Run service agent needs its standard `roles/run.serviceAgent`
permissions for Direct VPC egress and image pulls. Custom firewall rules must allow
database connectivity. Direct VPC cold-start delays may cause the existing bounded
dependency dials to fail and the container to restart; startup probes do not extend
those application dial timeouts.

## Build and push images

Run in PowerShell from the repository root with Linux containers. Replace the
project and use a unique release tag. The existing application Dockerfile remains
unchanged. The migration image uses Goose v3.24.3 from go.mod and SQL migrations
in a distroless non-root runtime. It defaults to `up`, disables `.env` loading,
and receives its connection string only at runtime.
`make docker-build-migration` provides a local unversioned build target; use the
versioned commands below for releases.

```powershell
$projectId = 'your-gcp-project-id'
$region = 'asia-southeast1'
$release = 'pr21-v1'
$registry = "$region-docker.pkg.dev/$projectId/onboarding"
gcloud auth configure-docker "$region-docker.pkg.dev"
docker build --platform linux/amd64 --build-arg APP=application -t "${registry}/application:${release}" .
docker build --platform linux/amd64 --build-arg APP=thirdparty -t "${registry}/thirdparty:${release}" .
docker build --platform linux/amd64 -f Dockerfile.migration -t "${registry}/migration:${release}" .
docker push "${registry}/application:${release}"
docker push "${registry}/thirdparty:${release}"
docker push "${registry}/migration:${release}"
```

Never reuse release tags; prefer pushed image `@sha256:...` URIs in Terraform.
The build context excludes `.env*` and `terraform/`, including local state.
Do not pass credentials as build arguments. Safe migration image checks:

```powershell
docker image inspect --format '{{.Config.User}}' "${registry}/migration:${release}"
docker run --rm "${registry}/migration:${release}" -version
docker run --rm "${registry}/migration:${release}" validate
```

These commands do not connect to PostgreSQL or apply SQL.

## First deployment

1. Use `terraform/terraform.tfvars.example`; keep all enable flags false. Review
   and apply the foundation only with approval. It creates four dedicated runtime
   accounts and secret-level grants. Deployer permissions include Cloud Run
   administration and `iam.serviceAccounts.actAs` on those accounts, plus the
   existing foundation/IAM permissions. Job execution needs an operator with
   `run.jobs.run`. Registry pushes need Artifact Registry write access.
2. Follow README secure bootstrap outside Terraform: create separate runtime and
   migration PostgreSQL logins. Populate `onboarding-database-url`,
   `onboarding-migration-database-url`, and `onboarding-temporal-api-key` securely.
   The migration login owns/applies schema and maintains Goose's version table;
   the runtime login needs schema usage and application-table DML privileges.
   Configure default privileges for future tables created by the migration owner.
   The migration DATABASE_URL secret is injected as `GOOSE_DBSTRING`, Main BE's
   as `DATABASE_URL`. Main BE can access only its database URL and Temporal key;
   the Job only its migration URL; Third-party receives no secrets.
   Worker receives only the Temporal key, with no database secret or database access.
3. URLs must use private connectivity and TLS matching Cloud SQL's encrypted-only
   configuration. For verify-full, provide trusted CA material and a hostname
   matching the server certificate. These images add no custom CA or SQL proxy;
   settle the verified TLS connection setup during bootstrap. Never put secret
   values in Terraform inputs, outputs, resources, data sources, state or logs.
4. Push images, set full image URIs and numeric secret versions in tfvars, and set
   the Temporal Cloud endpoint/namespace/task queue. Enable the migration Job and
   optionally Third-party. Keep Main BE disabled. Review/apply a full plan with
   approval. Creation does not run the Job.
5. Execute the Job and wait for confirmed success:

   ```powershell
   gcloud run jobs execute onboarding-migration --project $projectId --region $region --wait
   ```

   Inspect execution status/logs. Require exit code zero for the task before
   proceeding. The Job has zero automatic retries and a 600-second timeout. Avoid
   concurrent executions. After investigating a failed/uncertain result, Goose's
   transactional migrations/version tracking support retrying `up`. Do not use
   `down` as automatic recovery or enable Main BE after migration failure.
6. Verify/grant runtime database privileges on the migrated schema, then set
   `enable_main_be=true`. Review/apply the full plan with approval. This flag is
   the manual deployment gate. Terraform cannot verify Job execution success;
   dependencies order resource creation only.
7. Read `terraform output service_urls`, check HTTPS `/health` and TLS/HTTP2 gRPC
   with synthetic fixtures, and inspect structured logs. Configure the separately
   operated Worker or enable the Worker Pool below before end-to-end checks. Honor the existing PR 17 legacy-row
   and workflow-history reconciliation gate before admitting fresh traffic.

## Later releases and recovery

Use a new immutable migration image and execute it successfully before releasing
Main BE. Keep the current application running during compatible additive schema
changes. First update only the migration image in the configuration, leaving the
running application image unchanged; review/apply a full plan, then execute and
verify the Job. Only after success, update the application image and review/apply
another full plan for the application release. Do not flip an existing service's
enable flag off to stage an update: that would propose destruction. Resources have deletion
protection; removal needs a separate reviewed plan. Secret/database changes need
renewed connectivity checks and migration confirmation for the actual database.

Application rollback uses a previously tested image compatible with the current
schema. There is no automatic schema rollback or business-state repair.

## Temporal Worker Pool (PR 22)

The locked Google provider 7.46.2 supports `google_cloud_run_v2_worker_pool`,
`scaling.scaling_mode = "MANUAL"`, `manual_instance_count`, resource limits, and
Secret Manager environment references. No provider upgrade is required. The pool
has deletion protection, no HTTP listener, request concurrency setting, or Direct
VPC egress. It uses the existing HTTPS service resource URIs and existing Temporal
configuration and secret version. Secret payloads are never read by Terraform.

The existing worker already configures 30 Activity execution slots and 20 Workflow
Task slots per process, an eight-second graceful stop timeout, all four Activities,
and the onboarding workflow. These limits are per instance; three instances allow
up to 90 Activities and 60 Workflow Tasks concurrently. No task queue rate limit
is configured. Check Main BE database capacity and Third-party latency while
scaling; more polling capacity does not increase downstream capacity.

### Build, tag, and push

With separate approval for the push, reuse the existing Dockerfile from the root:

```powershell
$projectId = 'your-gcp-project-id'
$region = 'asia-southeast1'
$release = 'pr22-v1'
$registry = "$region-docker.pkg.dev/$projectId/onboarding"
docker build --platform linux/amd64 --build-arg APP=worker -t "onboarding-worker:${release}" .
docker tag "onboarding-worker:${release}" "${registry}/worker:${release}"
gcloud auth configure-docker "$region-docker.pkg.dev"
docker push "${registry}/worker:${release}"
```

Use an immutable tag or preferably the pushed digest for `worker_image`. Never
pass the Temporal key as a build argument or literal Terraform input.

### Deploy and inspect

Finish the first deployment stages above, including migration success and service
health checks. Keep their existing flags and image URIs unchanged. Set
`enable_worker=true`, `worker_image` to the pushed URI, and
`worker_instance_count=1`. Both `enable_main_be` and `enable_thirdparty` must be
true. Reuse the exact endpoint, namespace, task queue, and numeric Temporal secret
version used by Main BE. The Worker account gets Secret Accessor only on
`onboarding-temporal-api-key`; it has no database access.

```powershell
terraform -chdir=terraform fmt -check -recursive
terraform -chdir=terraform validate
terraform -chdir=terraform plan -out=pr22.tfplan
# Inspect the complete plan; apply only with explicit deployment approval.
terraform -chdir=terraform apply pr22.tfplan
terraform -chdir=terraform output worker_pool_name
gcloud logging read 'resource.type="cloud_run_worker_pool" AND resource.labels.worker_pool_name="onboarding-worker"' --project $projectId --limit 50 --format json
```

Require the plan to preserve existing resources and change only the Worker account,
its secret grant, Worker Pool, and new outputs. Do not use targeted apply. Plan
files and local state must remain ignored and protected. A successful Terraform
apply confirms resource reconciliation; verify application startup separately.
Look for the JSON `Onboarding worker polling` message with the intended namespace
and task queue. Do not log environment variables or key values.

In Temporal Cloud UI, select the configured namespace, open the task queue, and
confirm recent Workflow and Activity pollers. Alternatively, with Temporal CLI
credentials injected securely through `TEMPORAL_API_KEY` (never a literal key on
the command line), run:

```powershell
temporal task-queue describe --address $env:TEMPORAL_ADDRESS --namespace $env:TEMPORAL_NAMESPACE --tls --task-queue $env:TEMPORAL_TASK_QUEUE
```

Use the endpoint and namespace from the deployment configuration. Poller records
may remain visible briefly after a worker stops; recent polling and task progress
are stronger evidence than an old poller identity.

### End-to-end, scaling, and recovery checks

Use only synthetic fixtures and the RPC examples in
[API documentation](../api/api-design/api-docs.md), with TLS enabled against the
Main BE HTTPS URL. Honor the PR 17 history/data reconciliation gate first.

1. Start an application with a fresh request ID, accept the exact terms, and submit
   the first matching synthetic identity. Confirm terminal APPROVED, persisted
   `completed_at`, and normal workflow closure. GetApplication is unimplemented;
   use an approved read-only database inspection through Main BE's database owner
   for persistence checks, never database access from the Worker.
2. Submit a structurally valid identity that fails exact fixture matching; confirm
   REJECTED at IDENTITY_VERIFICATION. Use the second or fifth matching fixture for
   PENDING_HUMAN_REVIEW, then exercise human approval and rejection on separate
   applications. Confirm review audit/result persistence and terminal closure.
   Replay identical customer/review requests and confirm their original results;
   changed review payloads and competing decisions must conflict.
3. Set `worker_instance_count` from 1 to 3, review a full Terraform plan, and apply
   only with approval. Confirm new pollers and process several fresh applications.
   Monitor Activity retries, service errors, latency, and database connections.
   Return the count to 1 through another reviewed plan/apply and verify progress.
   Instance/poller counts can vary temporarily during rollout and record expiry.
4. Create an application waiting for identity. Set the count from 1 to 0 through a
   reviewed plan/apply; wait for workers to stop, then submit identity. Confirm the
   workflow remains durable and tasks wait without a claimed terminal outcome.
   Restore 1 through a reviewed plan/apply and verify processing resumes and
   persists exactly one business result. In-flight Activities can retry after
   shutdown; graceful stop does not promise that every Activity finishes.

Keep `enable_worker=true` while scaling to zero. Turning it off proposes pool
deletion and is blocked by deletion protection. Idle workflows can wait durably,
but scheduled Activities have the existing 60-second overall timeout; a long
zero-instance interval can exhaust retries and require technical-failure handling
or reconciliation. Use the waiting-for-identity case above for a controlled pause.
These are operator checks, not evidence of automated test execution.

Never allow local and cloud Workers to poll the same namespace/task queue when
their service endpoints use different databases: either Worker can receive any
task and call the wrong backend. Stop local workers or give each environment its
own namespace/task queue and configure Main BE consistently. Do not switch queues
for existing executions without an explicit operational recovery plan.

For a failed rollout, inspect sanitized startup logs, endpoint/namespace, secret
version/access, image availability, and service connectivity. Redeploy a previously
tested compatible Worker image after review. Never restart terminal applications
or reset legacy histories as automatic recovery; preserve durable request IDs and
reconcile uncertain persistence through Main BE.

## Validation

```powershell
make ci
go tool goose -env none -dir migrations validate
terraform -chdir=terraform fmt -check -recursive
terraform -chdir=terraform validate
```

Use only approved disposable environments for integration tests. No migrations are
required for static validation. A fresh checkout needs provider initialization
(`terraform init -backend=false`, network access required).

References: [Cloud Run service Terraform schema](https://registry.terraform.io/providers/hashicorp/google/latest/docs/resources/cloud_run_v2_service),
[Job schema](https://registry.terraform.io/providers/hashicorp/google/latest/docs/resources/cloud_run_v2_job),
[Cloud Run invocation access](https://docs.cloud.google.com/run/docs/securing/managing-access).
