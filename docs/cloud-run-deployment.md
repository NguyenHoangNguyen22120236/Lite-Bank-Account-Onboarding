# Cloud Run services, migration Job, and Temporal Worker Pool

PR 23 Worker deployment uses the [Temporal Serverless Workers runbook](temporal-serverless-workers.md) and [load tests](worker-load-testing.md). Manual fallback operates those same versioned pools; there is no separate legacy pool definition.

This operator-run guide requires separate approval for cloud operations. Terraform
never executes migrations. Local Compose and Make workflows remain available.

## Configuration

| Component | CPU / memory | Instances | Concurrency | Egress |
|---|---|---|---|---|
| Main BE | 1 / 512 MiB | 0–3 | 20 | Direct VPC, private ranges only |
| Third-party | 1 / 512 MiB | min 1, max 1 | 20 | Cloud Run default |
| Migration Job | 1 / 512 MiB | one task, parallelism 1 | N/A | Direct VPC, private ranges only |
| Worker Pool | 1 / 512 MiB | Temporal-managed 0–3 per build | 30 Activities / 20 Workflow Tasks per instance | Cloud Run default |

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
PR 23 adds the optional versioned Worker Pools described below; these HTTP services alone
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

## Temporal Worker Pools (PR 23)

Follow the [Serverless Workers runbook](temporal-serverless-workers.md) for build-keyed pools, IAM, version registration, promotion, manual fallback and retirement of any deployed PR 22 pool. Use the existing Dockerfile with APP=worker and immutable image references. These pools have no HTTP listener or database access.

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
