# Lite Bank Account Onboarding

A Go backend training project for a lightweight bank account onboarding workflow. The API design covers starting an application, accepting terms, submitting identity details, verifying identity, screening sanctions, reviewing applications, and checking progress.

Current version: **0.28.0** — environment-configurable Temporal worker concurrency, Activity rates, and pollers. See [CHANGELOG](CHANGELOG) for release details.

For cloud Worker builds, deployment, Task Queue poller checks, end-to-end onboarding,
scaling, and recovery, follow the [Serverless Workers runbook](docs/temporal-serverless-workers.md)
and [load-test guide](docs/worker-load-testing.md). Managed builds scale from zero
to three instances through Temporal; Terraform leaves their counts alone. Manual
fallback uses those same versioned pools after disabling their controller.
Local workers remain unversioned by default. Worker concurrency, Activity rates,
and poller counts are configurable through environment variables, with defaults
matching Temporal SDK v1.51.0; see the worker settings below.
Verify GCP namespace eligibility before rollout.
Local and cloud workers must not consume the same Temporal namespace/task queue
when their service endpoints connect to different databases.

The [k6 load suite](loadtest/README.md) provides smoke, baseline, stress, and spike
scenarios through StartApplication, AcceptTerms, and SubmitIdentity. Arrival rates
are applications per second; successful submissions normally make three client
requests and trigger asynchronous workflow processing. Per-API latency, errors,
throughput, optional retries, JSON/HTML summaries, and request/application records
support investigation. Reports measure API submission, not workflow completion.
Use the [monitoring checklist](docs/worker-load-testing.md) to correlate results
with Temporal history/backlog, worker scaling, downstream services, and database
state. Four Activity starts per successful approval compete for the shared queue
rate. When retaining the previous queue limit of 10/s, stress/spike defaults can
exceed that limit and exhaust the unchanged 60-second Activity budget. Provider
fault injection is not included.

The project uses Protocol Buffers and Connect RPC. StartApplication persists PENDING_TERMS_ACCEPTANCE, then ensures Temporal startup after commit using application_id as workflow ID. Same-request retries resolve persisted data and startup; terminal application replays skip Temporal. Startup never advances business status. AcceptTerms atomically records acceptance and PENDING_IDENTITY_SUBMISSION, then sends TermsAccepted after commit. SubmitIdentity atomically saves identity and PENDING_IDENTITY_VERIFICATION, then sends IdentitySubmitted after commit. Both actions redeliver exact nonterminal replays without business writes and skip signaling for terminal replays. Customer actions use PostgreSQL row locks and durable replay. The worker consumes terms then identity, verifies persisted identity in an Activity, and persists the result through a separate status Activity. After confirmed pending-sanctions persistence, a separate Activity retrieves persisted identity and screens sanctions. The workflow persists terminal APPROVED for clear=true, or PENDING_HUMAN_REVIEW for clear=false and waits for a human decision. ReviewApplication submits a Temporal Update; RecordReviewActivity calls Main BE to atomically persist the review audit, request result, and terminal application fields. Exact review replay returns the durable result, including after workflow closure. Identity mismatch completes after persisted rejection. Expiration is optional later work; account creation and notifications are outside scope. Local PostgreSQL and Temporal infrastructure runs through Docker Compose.

## Current Structure

```text
.
|-- api/
|   |-- api-design/api-docs.md       # API design and request/response examples
|   `-- proto/onboarding/v1/        # Application and third-party RPC contracts
|-- cmd/
|   |-- account/main.go            # Buildable Account placeholder; exits immediately
|   |-- worker/main.go             # Temporal worker polling bank-onboarding
|   |-- application/main.go        # Application server on :8080
|   `-- thirdparty/main.go         # Third-party server on :8081
|-- gen/onboarding/v1/              # Generated protobuf types and Connect bindings
|-- docs/
|   |-- AI/                        # Mermaid diagrams, retry policy, and table descriptions
|   `-- Human/                     # Links to original diagram sources
|-- internal/
|   |-- platform/logging/          # Shared slog configuration for host processes
|   |-- platform/postgres/         # Reusable pgxpool connection lifecycle helper
|   |-- platform/temporal/         # Shared Temporal configuration and client lifecycle
|   |-- account/                  # Domain, handler, service, and repository placeholders
|   |-- workflow/                 # Signal gates, identity/sanctions/status Activities, and internal gRPC clients
|   |-- application/
|   |   |-- domain/                # Application aggregate, identity, statuses, and domain rules
|   |   |-- handler/               # One ConnectRPC Handler; methods/interfaces split by use case
|   |   |-- interceptors/          # Application RPC error mapping and request logging
|   |   |-- repository/            # Aggregate ApplicationRepository and PostgreSQL transactor
|   |   |-- service/               # Focused use-case services, narrow interfaces, and WithinTx
|   |   `-- workflow/              # Main BE Temporal startup and signal adapters; separate from worker code
|   `-- thirdparty/
|       |-- domain/                # Transport-independent identity and structural validation
|       |-- handler/               # VerifyIdentity and ScreenSanctions ConnectRPC handler
|       |-- mock/                  # Stateless synthetic identity and sanctions providers
|       `-- service/               # Identity verification and sanctions screening with injected providers
|-- buf.yaml                       # Protobuf module and lint configuration
|-- buf.gen.yaml                   # Protobuf and Connect code generation
|-- go.mod
|-- go.sum
|-- migrations/                    # Goose SQL migrations for application-owned tables
|-- loadtest/                      # k6 scenarios, synthetic fixtures, submission metrics and run guidance
|-- terraform/                     # GCP foundation, Cloud Run services/Job, runtime IAM and secret references
|-- Dockerfile                     # Existing application, thirdparty, and worker image build
|-- Dockerfile.migration           # Non-root Goose image with SQL migrations
|-- compose.yaml                    # Local PostgreSQL and Temporal Dev Server
|-- .env.example                    # Development database and Temporal settings
|-- .github/workflows/ci.yaml       # Protobuf and Go verification pipeline
|-- AGENTS.md                       # Engineering and review instructions
|-- Makefile                        # Generation, verification, and local run targets
|-- CHANGELOG
`-- VERSION
```

## Application Module Organization

StartApplicationService, AcceptTermsService, SubmitIdentityService,
UpdateApplicationStatusService, and GetApplicationIdentityService each own
one use case and define only the repository methods they consume. One ConnectRPC
Handler implements the application service; each implemented RPC and its narrow
service interface live in a separate use-case file.

Application-specific ConnectRPC interceptors live alongside handlers in
`internal/application/interceptors`. Handlers return service errors directly;
the interceptors log original failures and map them to sanitized RPC responses.
Register `ErrorInterceptor` before `LoggingInterceptor` so logging observes the
original error before the outer error interceptor maps it. Invalid response
statuses retain the application ID through `NewResponseMappingError`.

ApplicationRepository persists the application aggregate, including its identity
and terms records. SQL remains organized in application_repository.go,
application_identity_repository.go, and application_terms_acceptance_repository.go.
All methods share the existing PostgreSQL pool.

UpdateApplicationStatus uses a service-owned transaction and GetByIDForUpdate to
serialize status decisions. Domain rules restrict transitions; one conditional
UPDATE persists status, updated_at, completed_at, and rejected_at_step together.
Matching current-target replays perform no UPDATE and preserve timestamps. Stale
or conflicting requests fail without overwriting newer states. GetApplicationIdentity
reuses the existing GetIdentity query without opening a transaction. The repository's
database(ctx) helper selects the caller's transaction when present and the pool
otherwise, preserving SubmitIdentity's existing transaction behavior.

AcceptTerms and SubmitIdentity coordinate domain decisions and writes through the
database-independent `Transactor.WithinTx(ctx, fn)` interface. The PostgreSQL
transactor binds one transaction to the callback context and manages begin,
commit, and rollback. Application row locks remain held through transaction
completion. StartApplication ensures Temporal startup after application persistence commits, then refreshes persisted state without business writes. AcceptTerms and SubmitIdentity send their Signals only after successful transaction completion, including exact nonterminal replay. Delivery failures preserve committed business data and status. Both use the existing Temporal signal adapter through consumer-owned signaler interfaces.

## API Endpoints

See [API documentation](api/api-design/api-docs.md) for the intended behavior and request/response examples. The [protobuf contracts](api/proto/onboarding/v1/) define the current message fields and enum names; the documentation distinguishes existing contracts from the reduced target scope.

Implemented application APIs:

- **StartApplication:** persists PENDING_TERMS_ACCEPTANCE, then ensures Temporal startup with application_id as workflow ID. Same-request retries reuse persisted data and retained running executions. Terminal business states skip Temporal. Startup never advances status; closed or inconsistent executions require reconciliation.
- **AcceptTerms:** validates the application UUID and nonblank, NUL-free term ID, preserves the exact term, and atomically records acceptance and PENDING_IDENTITY_SUBMISSION. Sends TermsAccepted after commit; exact nonterminal replay redelivers without business writes, and terminal replay succeeds without signaling. Different terms conflict. Transient delivery failures return Unavailable; missing or closed targets require reconciliation through FailedPrecondition. Errors after commit do not imply rollback. No Temporal startup is performed.
- **SubmitIdentity:** validates identity and atomically saves it with PENDING_IDENTITY_VERIFICATION, then sends IdentitySubmitted after commit. Exact nonterminal replay redelivers without business writes and returns persisted current status; terminal replay skips delivery, and changed identity conflicts. Legacy PENDING_WORKFLOW_START remains supported for replay. Delivery errors preserve committed identity/status and follow the same error mapping as terms delivery. No Temporal startup occurs; pending verification means ready for processing, not that verification has started.
- **UpdateApplicationStatus (internal):** validates application UUID, status values, and rejection metadata. Permits verification to screening/rejection/technical failure, screening to approval/human review/technical failure; approval to pending account creation is blocked. Identity rejection requires IDENTITY_VERIFICATION metadata. APPROVED, REJECTED, and FAILED_TECHNICAL set completed_at equal to updated_at. Human review outcomes, customer-action transitions, legacy startup transitions, and terminal-state changes are blocked. Replay succeeds only while the persisted target and rejection metadata match; later progression returns FailedPrecondition. No transition ledger or historical replay guarantee is provided.
- **GetApplicationIdentity (internal):** retrieves the immutable persisted IdentityInfo by application UUID through one existing repository query. Preserves stored values and optional email presence without rechecking current age or expiry. Missing identity returns NotFound, including applications awaiting submission. Reads do not change application state or timestamps; identity payloads are not logged.

Main BE supports HTTP/1 and unencrypted HTTP/2 (h2c) on port `8080`. Internal
gRPC clients use `connect.WithGRPC()` with an HTTP/2 transport. Authentication and
authorization remain out of scope. PR 14/16 Activities call these APIs after both
customer Signals are consumed. ReviewApplication is implemented; public
GetApplication remains unimplemented.

PR 07 implements **ThirdPartyService.VerifyIdentity** over gRPC/HTTP/2 on port `8081` using a
replaceable mock provider with seven synthetic records. For example, `000000000001`, `Mock Citizen`,
`1990-01-01`, `2040-01-01` verifies when all four fields match exactly; unknown IDs
or mismatches return `verified=false`. Phone and email do not affect matching.
Input receives structural validation; age/current expiry eligibility stays in
Main BE. Technical errors return sanitized RPC errors, without retries or database
writes. See API 4 in the [API documentation](api/api-design/api-docs.md) for the
complete rules and request example. PR 14 calls VerifyIdentity from a Temporal
Activity. PR 15 implements ScreenSanctions through a dedicated service and
stateless mock provider. Only IDs `000000000002` and `000000000005` match and
return `clear=false`; all other valid IDs return `clear=true`. Matching uses ID
only, independent of other identity fields. A match is a successful business
result, with no status writes or retries. See API 5 for fixtures and sanitized
error mapping. PR 16 integrates screening through the existing worker client and a consumer-owned Activity port, with separate conditional status persistence.


### Banker review

Call `onboarding.v1.ApplicationService/ReviewApplication` on port `8080` for an application in `PENDING_HUMAN_REVIEW`. Supply `application_id`, a client-generated `review_request_id`, `decision` (`HUMAN_REVIEW_DECISION_APPROVED` or `HUMAN_REVIEW_DECISION_REJECTED`), and optional `reason`.

Main BE waits up to ten seconds for Update completion, shortened by the caller deadline, and confirms the durable database result. Timeout does not prove rollback or cancel an accepted Update. Retry with the same request ID and identical payload, including reason presence. Changed payloads and competing decisions conflict. Exact replay returns the saved result after workflow closure. The internal RecordApplicationReview RPC atomically persists the audit, request result, status, completed_at, and rejection metadata through a service-owned transaction. Authentication and authorization remain outside scope.

## Design Documentation

- [Architecture and component ownership](docs/AI/architecture.md)
- [Business onboarding flow](docs/AI/onboarding-flow.md)
- [Happy-case and human-review sequences](docs/AI/onboarding-sequence.md)
- [Downstream retry policy](docs/AI/retry-policy.md)
- [Process logging and sensitive-data rules](docs/AI/logging.md)
- [Database tables and relationships](docs/AI/db.md)
- Original sources: [system diagrams](docs/Human/diagrams.md) and [database diagram](docs/Human/db.md)

The diagrams describe the implemented PR 17 lifecycle. The migrated tables are applications, terms_acceptances, application_identities, and application_reviews. Migration 00002 adds immutable human-review audit and durable request/result persistence. See the [database reference](docs/AI/db.md). Original Human diagram sources are historical, not current scope requirements.

PR 16.1 simplifies scope through documentation only. Onboarding ends after sanctions
clearance or a final human review decision. Account Service, account creation and
number generation, customer/user/account management, notifications, and SendGrid
are outside scope, including their APIs, tables, retries, and deployment requirements.
Existing source placeholders, account.proto, generated files, and account_number
remain compatibility artifacts and are not removed here.

PR 17 makes APPROVED, REJECTED, and FAILED_TECHNICAL terminal. Verification
success advances to pending sanctions; mismatch rejects at IDENTITY_VERIFICATION.
Sanctions clearance and human approval end at APPROVED; a match waits at
PENDING_HUMAN_REVIEW. Human rejection ends at REJECTED at HUMAN_REVIEW. Persist
completed_at equal to updated_at atomically with terminal lifecycle fields and
preserve timestamps on exact replay. Normal Workflow closure follows confirmed
persistence and completion of all accepted Update handlers. Confirmed technical
failure preserves the existing sanitized Workflow failure behavior; unresolved
persistence requires reconciliation without claiming a committed outcome.

PR 17 remains the final core business implementation PR. It implements human review
Updates, competing-decision protection, atomic audit/request-result/terminal
persistence, and durable review_request_id exact replay, including after Workflow
closure. Confirmation follows durable persistence. Authentication and authorization
remain outside scope. GetApplication remains unimplemented; its retained optional
account_number field imposes no account behavior.

APPROVED is terminal, startup reconciliation recognizes successful approval, and terminal customer-action replays skip Signals. All protobuf numbers and database enum values are retained. COMPLETED (8), PENDING_WORKFLOW_START (9), and PENDING_ACCOUNT_CREATION (10) are legacy statuses, never new transition targets. Rollout supports fresh executions only: inventory PR 16 histories and legacy approved rows, then separately approve their disposition before deployment. No legacy-history replay/reset, data backfill, or automatic restart is provided.

Expiration, including previously proposed seven-day deadlines and additive EXPIRED,
is optional later work outside core PR 17 and requires separate approval. Cloud
deployment is opt-in through the PR 21 stages below. Engineering/testing standards, direct Temporal
communication, manual startup/Signal retries, and bounded Activity retries remain.
## GCP Infrastructure Foundation

The `terraform/` configuration includes a cloud infrastructure foundation and
opt-in PR 21 services and migration Job (see the staged deployment below).
It enables the Compute Engine,
Artifact Registry, Cloud Run, Cloud SQL Admin, Service Networking, Secret Manager,
IAM, Logging, and Monitoring APIs in an existing Google Cloud project. Enabling
these APIs alone does not create application services.

Resources include a custom-mode VPC with regional routing, a regional subnet with
Private Google Access, and a Docker Artifact Registry repository. Defaults are
`asia-southeast1`, `onboarding-vpc`, `onboarding-subnet`, `10.10.1.0/24`, and
repository `onboarding`. Outputs expose the project ID, VPC/subnet IDs, subnet CIDR,
and repository URL.

PR 19 extends this root module with Private Services Access: a reserved
`10.20.0.0/16` range on the existing VPC and a Service Networking connection.
Keep this range disjoint from subnets, peered networks and connected on-premises
networks; review any custom `subnet_cidr` before provisioning. The Cloud SQL
instance explicitly depends on this connection and the SQL Admin API.

Cloud SQL uses PostgreSQL 17, Enterprise edition, `db-f1-micro`, zonal availability,
10 GB SSD initially, automatic disk growth and automated backups. This small zonal
training instance is not highly available. Public IPv4 is disabled; connections
use private IP and `ENCRYPTED_ONLY`. Clients must use TLS; this setting requires
encryption but does not require client certificates. For direct connections,
configure trusted server certificates and hostname verification (`verify-full`)
or use a supported Cloud SQL connector/proxy with private IP and VPC reachability.
The instance has both Terraform deletion protection and GCP API deletion
protection enabled. Decommissioning requires a separately reviewed change to
disable both protections before deletion.

Terraform creates the empty `onboarding` database and automatically replicated
Secret Manager containers `onboarding-database-url` and
`onboarding-temporal-api-key`, plus `onboarding-migration-database-url` for the
dedicated migration login. It does not create users, passwords or secret
versions. `db_instance_name` defaults to `onboarding-postgres`; outputs include
the instance name, connection name, private IP, database name, PSA CIDR and secret
resource IDs. No credential-bearing connection URL is output.

Cloud SQL cannot shrink disks. Terraform uses `disk_size = 10` at creation and
ignores subsequent changes to `settings[0].disk_size`, allowing automatic growth
without attempting to restore the initial size. This also means later edits to
the configured disk size are ignored for an existing instance. Review capacity
and the refreshed plan; never reduce the current size or replace the instance
merely to reconcile disk growth.

Terraform requires `>= 1.10.0, < 2.0.0` and the Google provider `~> 7.0`;
the committed dependency lock file selects provider `7.46.2`. Use
`terraform/terraform.tfvars.example` as the configuration reference and supply
your existing project ID in a local `terraform.tfvars`. Terraform uses the default
local state backend; no remote state backend is configured. Git ignores local
state, variable files, plans, crash logs, and `.terraform/`, while retaining the
example and provider lock file. Enabled project APIs are retained on destroy.

For local checks, run `terraform -chdir=terraform fmt -check` and
`terraform -chdir=terraform validate` after provider initialization. On a fresh
checkout, `terraform -chdir=terraform init -backend=false` downloads providers and
requires network approval. Validation checks configuration/provider compatibility;
it does not verify project permissions, quotas, address conflicts or provisioning.
Review a separately authorized plan before any deployment. Services and the
migration Job default to disabled; PR 21 adds explicit deployment stages below.
Worker deployment remains separate. The local development workflow remains available.

### Cloud Run services and migration Job (PR 21)

Main BE and Third-party use `google_cloud_run_v2_service`, each with 1 vCPU,
512 MiB, concurrency 20, HTTP/2 forwarding, HTTP/1 `/health` probes, and JSON
logging. Main BE scales from zero to three instances; Third-party has minimum
and maximum instance counts of one. Both use their default HTTPS Cloud Run URLs
with public ingress and invocation IAM checks disabled, including Main BE's
internal RPCs. Use synthetic training data; authentication is outside this release.

Main BE and the migration Job use Direct VPC egress for private ranges to reach
Cloud SQL. Public Temporal Cloud traffic uses the normal Cloud Run internet path.
Dedicated runtime service accounts receive secret access on individual secrets:
Main BE reads its database URL and Temporal API key, the Job reads its separate
migration database URL, and Third-party receives no secret grants. Secret values
and database users are managed outside Terraform; only secret names and selected
version numbers are stored in configuration/state.

`Dockerfile.migration` builds the existing Goose v3.24.3 dependency and packages
SQL migrations in a non-root image. `make docker-build-migration` builds it without
executing SQL. The Job has one task, parallelism one, zero automatic retries, and
a 600-second timeout. Terraform creates the Job but never executes it.

Deploy Third-party and the Job first, execute and confirm migration success, then
set `enable_main_be=true` and review/apply the Main BE plan. That flag is a manual
gate; Terraform dependencies do not verify migration execution. Keep migration and
application database logins separate and grant Main BE only the required schema
usage and application-table permissions. See the
[deployment guide](docs/cloud-run-deployment.md) for versioned Artifact Registry
build/push commands and rollout steps. No separate external load balancer, Cloud
NAT, Worker Pool, or deployment automation is included.

### Secure bootstrap after an approved infrastructure deployment

For PR 21 image builds, secret bindings, and the migration-before-Main-BE rollout,
see [Cloud Run deployment](docs/cloud-run-deployment.md). All cloud commands there
are operator-run and require separate deployment approval.

1. Use a trusted administrator session with Cloud SQL user administration rights
   and private connectivity to the VPC. An ordinary laptop cannot reach the private
   IP without a VPN, tunnel or another approved VPC access path. Establish an
   encrypted administrator connection using a supported private-IP Cloud SQL
   connector/proxy or verified TLS.
2. Create a dedicated PostgreSQL login outside Terraform using the Cloud SQL
   console's user-management interface. Generate and retain its password in an
   approved password manager, never in Terraform variables, resources, data
   sources, outputs, plans or state. Grant only required `onboarding` database and
   application-schema privileges over the secure SQL session; keep runtime and
   migration credentials separate. Do not use the administrator login at runtime.
   Provisioning the Job does not execute migrations; run it explicitly in the
   approved deployment sequence before enabling Main BE.
3. Construct the database URL in a trusted secret-handling tool using that login,
   the private endpoint, database `onboarding` and the chosen verified TLS setup.
   Percent-encode URL credentials. Add a version to `onboarding-database-url`
   through Secret Manager's console or a secure tool that streams the value via
   standard input. Do not put payloads in command arguments, shell history,
   repository files, terminal output or CI logs. Do not read secret versions back
   through Terraform data sources; `sensitive` alone does not keep data out of state.
4. For Temporal Cloud, create an API key with access to the intended namespace
   through the Temporal Cloud console. Add its value as a version of the existing
   `onboarding-temporal-api-key` secret through Secret Manager's console or a
   trusted tool streaming the value through standard input, outside Terraform.
   Never put the key in command arguments, shell history, repository files, logs,
   Terraform variables, resources, data sources, outputs, plans or state. Configure
   each deployed Main BE and Worker to receive that secret as `TEMPORAL_API_KEY`.
   PR 21 provides Main BE's runtime binding and secret-level IAM grant.
   Local Temporal requires no secret version.
5. Populate `onboarding-migration-database-url` with a separate PostgreSQL login
   permitted to own/apply the schema and maintain Goose's version table. Grant
   the runtime login only the schema usage and DML privileges it requires after
   migrations, including defaults for tables created by the migration owner.
   PR 21 grants Main BE access only to its database URL and Temporal key, the
   migration identity access only to its database URL, and Third-party no secrets.
   Restrict version-writing permissions to operators. Verify connectivity and secret availability without logging
   values. Rotate database passwords and corresponding secret versions together,
   verify consumers before disabling old versions, and retain a rollback path.

Treat local Terraform state and backups as restricted infrastructure metadata even
though this module manages no passwords or secret payloads. Never import password
or secret-version resources into this module.

## How to Run Locally

### Prerequisites

- Go 1.26.3 or later, as declared in `go.mod`.
- Docker Desktop (Linux containers) or Docker Engine with Docker Compose v2.20+.
- GNU Make for the Makefile shortcuts; equivalent Docker commands are shown below.
- Available local ports `5432`, `7233`, `8233`, `8080`, and `8081`.
- Network access to download container images and Go dependencies on the first run.

Run all commands from the repository root. PostgreSQL and Temporal run through Docker Compose. Application, Third-party, and Temporal Worker can run on the host or in separate containers using the Make targets below; Worker polls Temporal. The retained Account command is an unused placeholder outside scope.

### Logging

Application, Third-party, and Worker load logging settings from the shell or root
`.env`, with shell values taking priority. `LOG_LEVEL` accepts `debug`, `info`,
`warn`, or `error` (default `info`); `LOG_FORMAT` accepts `text` or `json`
(default `text`). Invalid settings stop startup.

Configured logs go to stdout with service and source fields; no log file is
created. The application logging interceptor records RPC success and classified
failures with procedure, duration, and a valid application ID when available,
before the error interceptor maps failures to sanitized RPC responses. The logger
is injected into the interceptor instead of the handler constructor. Services log
committed changes at info and replay/delivery details at
debug. Temporal SDK logs share the process logger; workflow milestones use
Temporal's replay-aware logger. Identity fields, request bodies, credentials, and
term text must stay out of logs. Logs are operational diagnostics, not durable
business audit records or delivery recovery. See the [logging guide](docs/AI/logging.md).

### Start local infrastructure

Copy the development settings (use `Copy-Item .env.example .env` in PowerShell):

```sh
cp .env.example .env
```

`.env` is gitignored. Its example credentials are for local development only. Compose reads these settings automatically. The application server and PostgreSQL integration tests also load the root `.env`, preserving existing environment variables. A missing file is allowed; malformed or unreadable files fail with a safe error. PostgreSQL initialization settings apply only when its data volume is empty; changing `.env` does not change existing database credentials.

Validate and start the infrastructure:

```sh
docker compose config --quiet
make up
# Without Make: docker compose up -d --wait --wait-timeout 120
```

`make up` waits for both health checks. The first run downloads the pinned official images, `postgres:17.12` and `temporalio/temporal:1.10.1`. Temporal uses its embedded SQLite database in a separate volume; it does not depend on PostgreSQL. See the [PostgreSQL image documentation](https://hub.docker.com/_/postgres) and [Temporal CLI documentation](https://github.com/temporalio/cli#run-via-docker).

| Dependency | Address from local applications | Settings |
|---|---|---|
| PostgreSQL | `localhost:5432` | Database, user, and password from `.env` |
| Temporal gRPC | `localhost:7233` | Namespace `default`; no TLS |
| Temporal Web UI | `http://localhost:8233` | Browse workflow state |

Published ports bind to loopback for local development. Compose does not apply migrations; use the explicit commands below. Each service remains responsible for its own data when repositories are implemented.

### Database migrations and connections

Goose v3.24.3 is pinned as a Go tool in `go.mod`; the connection helper uses pgx v5.7.6. Start local PostgreSQL first, then set `DATABASE_URL` explicitly for migration commands. Migration targets do not load `.env`, and the existing `POSTGRES_*` settings do not automatically construct `DATABASE_URL`.

In Bash, using the example local settings:

```bash
export DATABASE_URL='postgres://onboarding:onboarding_local@localhost:5432/onboarding?sslmode=disable'
make migrate-status
make migrate-up
make migrate-status
```

Repeat the export when opening a new terminal. Adjust the credentials and database name to match your PostgreSQL setup. The final status should show the migration as applied.

Without Make, configure Goose explicitly in Bash:

```bash
export GOOSE_DRIVER=postgres
export GOOSE_DBSTRING="$DATABASE_URL"
go tool goose -env none -dir migrations status
go tool goose -env none -dir migrations up
```

In PowerShell, the equivalent direct commands are:

```powershell
$env:DATABASE_URL = 'postgres://onboarding:onboarding_local@localhost:5432/onboarding?sslmode=disable'
$env:GOOSE_DRIVER = 'postgres'
$env:GOOSE_DBSTRING = $env:DATABASE_URL
go tool goose -env none -dir migrations status
go tool goose -env none -dir migrations up
```

With GNU Make, `make migrate-status` and `make migrate-up` map `DATABASE_URL` to Goose's environment settings automatically. The `-env none` flag disables Goose's default `.env` loading. The first tool invocation may download dependencies. Up is transactional and repeated Up calls leave applied migrations unchanged. No service applies migrations on startup.

For disposable development/test data only, `make migrate-down` (or `go tool goose -env none -dir migrations down` with the environment above) rolls back the last migration. **Down rolls back the latest migration; rolling back 00002 deletes application_reviews and its data.** Do not use it to roll back valuable data.

`internal/platform/postgres.Open(ctx, dsn)` returns a pool only after a successful ping, caps maximum connections at 7 (including DSN overrides), and closes the pool on initialization failure. DSN-configured MinConns and MinIdleConns are clamped to that cap; otherwise pgxpool defaults remain. The cap does not pre-open seven connections. Errors omit driver details that may expose credentials; context cancellation/deadline errors remain detectable with `errors.Is`. The application server opens this pool using `DATABASE_URL` with a 10-second startup timeout, wires the repository, service, and ConnectRPC handler, and closes the pool after HTTP shutdown. Both HTTP services handle interrupt/SIGTERM with an 8-second drain budget, leaving room within Cloud Run's termination window. Startup does not retry connections or run migrations. Both services listen on `PORT` when set, retaining local defaults 8080/8081, and serve HTTP/1 health probes alongside gRPC/h2c.

### Application repository tests

`make test` runs `go test ./...`; `make test-race` runs the same suite with the race detector. Unit tests require no database. PostgreSQL integration tests skip when `TEST_DATABASE_URL` is absent. When it is supplied, connection or schema errors fail the tests.

To enable integration tests, point the variable at a disposable test database with both migrations already applied. For example, in Bash (replace the connection settings with your test database settings):

```bash
export TEST_DATABASE_URL='postgres://onboarding:onboarding_local@localhost:5432/onboarding_test?sslmode=disable'
make test
make test-race
```

To run only the PostgreSQL integration tests and bypass cached results:

```bash
go test -v -count=1 ./internal/application/repository/postgres -run '^TestIntegration'
```

Alternatively, put `TEST_DATABASE_URL` in the repository root `.env`; PostgreSQL integration tests load it automatically from their package directory. Exported variables (including CI settings) take priority. Use only a disposable, already migrated test database. Tests create unique application IDs and clean up only their own rows; they do not create the database, apply migrations, or truncate tables.

Integration coverage includes nullable completion/rejection fields and enum round-trips through both lookup methods, duplicate request IDs without overwriting existing data, and concurrent inserts for one request ID. ConnectRPC-to-PostgreSQL tests cover StartApplication creation/replay, AcceptTerms persistence/replay, and SubmitIdentity persistence/replay, optional email presence, conflicts, invalid states, concurrent identical/conflicting submissions, and error mappings. Domain tests cover terms decisions and identity validation, calendar boundaries, equality, and state transitions; service tests cover validation, orchestration order, replay decisions, transaction failures, and workflow startup after successful commit. Transactor tests cover lifecycle errors, panic rollback, cancellation-safe cleanup, required transaction contexts, and concurrent context isolation. Integration tests verify that identity and terms inserts roll back when application status updates fail. Tests clean up identity and acceptance rows before their parent applications. PR 10/11 service tests cover commit-before-signal, failed-transaction suppression, nonterminal redelivery, terminal suppression, and delivery failure followed by replay for both customer actions. Signal-adapter tests cover payload identity, deadlines, cancellation, and sanitized errors. Temporal SDK tests cover early/delayed and reordered delivery, invalid events, duplicates, cancellation at all three waiting stages, and cancellation after a malformed identity payload. PostgreSQL tests mock signal delivery; they do not verify live end-to-end Temporal signaling.

PR 13 adds domain tests for the allowed/blocked status matrix, rejection metadata,
terminal invariants, stale requests, lifecycle timestamps, and exact replay. Service
unit tests use generated Mockery ports for orchestration, transaction/error handling,
and identity lookup. PostgreSQL integration tests cover lifecycle-field persistence,
conditional-write guards, rollback, concurrent identical/competing updates, stale
request preservation, and identity reads through both pool and transaction contexts.
No new handler or interceptor tests are included.

PR 14 adds Activity unit tests using Mockery-generated consumer ports and client
unit tests using an in-memory HTTP transport. These cover verification results,
missing responses, status acknowledgment validation, context propagation, and
sanitized errors. Temporal SDK tests cover prerequisite gates, Activity options,
retry counts/backoff, business rejection, technical failure, cancellation, and
identical persistence retries without repeating completed verification. PR 16 extends this coverage to sanctions outcomes, dependency failures, screening retries/timeouts, cancellation, and unresolved status persistence without repeating screening. A workflow
interceptor observes scheduling options because the SDK test server omits the
retry policy from Activity Info. No new live RPC or Temporal tests are added.

### Verify infrastructure

```sh
docker compose ps
docker compose exec postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT 1;"'
docker compose exec temporal temporal operator cluster health
```

Expect both containers to be healthy, PostgreSQL to return `1`, and Temporal to report `SERVING`. Open `http://localhost:8233` to check the Web UI. On PowerShell, the SQL check can instead be run with `docker compose exec postgres psql -U onboarding -d onboarding -c "SELECT 1;"` when using the example settings.

```sh
make logs
# Without Make: docker compose logs -f --tail=100
```

Press `Ctrl+C` to stop following logs. If startup fails, check Docker is running, the published ports are available, and the logs show no initialization errors. A local PostgreSQL installation may already occupy port `5432`; stop it before starting this Compose stack. Running `make up` again reuses existing volumes.

### Run services in Docker

Start the infrastructure and apply the existing migrations using the instructions above before starting the service containers. Stop any host-run services using ports 8080 and 8081.

Create a local `.env.docker` file (ignored by Git and excluded from Docker builds). For Docker Desktop with the example local database settings:

```dotenv
DATABASE_URL=postgres://onboarding:onboarding_local@host.docker.internal:5432/onboarding?sslmode=disable
TEMPORAL_ADDRESS=host.docker.internal:7233
TEMPORAL_NAMESPACE=default
TEMPORAL_TASK_QUEUE=bank-onboarding
APPLICATION_SERVICE_URL=http://application:8080
THIRD_PARTY_SERVICE_URL=http://thirdparty:8081
LOG_LEVEL=debug
LOG_FORMAT=json
```

Match the database credentials to your local infrastructure. `host.docker.internal` reaches the published infrastructure ports on Docker Desktop; other Docker Engine environments require a reachable host address or host-gateway configuration, which these Make targets do not add. The service URLs use container names on the shared `onboarding-network` for direct worker-to-service communication.

```sh
make docker-build
make docker-run
```

The multi-stage Dockerfile builds each selected command with Go 1.26.3 and CGO disabled, then copies the binary into a non-root Distroless runtime image. Environment files are supplied at runtime with `--env-file`; they are not included in the images.

`make docker-run` creates `onboarding-network` if needed and starts `application`, `thirdparty`, and `worker`. It publishes ports 8080 and 8081 but does not wait for service readiness. Inspect logs with `docker logs application`, `docker logs thirdparty`, and `docker logs worker` before submitting requests.

Use `make docker-stop` to forcibly remove the three service containers before recreating them after code or environment changes. Rebuild images after code changes. This target leaves the shared network and Compose infrastructure in place; `.env.docker` changes take effect when containers are recreated.

### Run the local Go services

The existing infrastructure connects Main BE and the worker to the existing local Temporal server.
Both read `TEMPORAL_ADDRESS` (default `localhost:7233`), `TEMPORAL_NAMESPACE`
(`default`), and `TEMPORAL_TASK_QUEUE` (`bank-onboarding`) from the environment or
root `.env`. Temporal SDK v1.51.0 and API v1.64.3 are pinned. Client connection
setup has a ten-second deadline and fails process startup if unavailable.

Worker settings use the following defaults when unset or empty:

| Environment variable | Default |
|---|---:|
| `TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_EXECUTION_SIZE` | 1000 |
| `TEMPORAL_WORKER_ACTIVITIES_PER_SECOND` | 100000 |
| `TEMPORAL_TASK_QUEUE_ACTIVITIES_PER_SECOND` | 100000 |
| `TEMPORAL_WORKER_MAX_CONCURRENT_ACTIVITY_TASK_POLLERS` | 2 |
| `TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_EXECUTION_SIZE` | 1000 |
| `TEMPORAL_WORKER_MAX_CONCURRENT_WORKFLOW_TASK_POLLERS` | 2 |

Concurrency and poller settings require positive integers; Workflow Task execution
and poller settings must be at least two. Activity rates require finite positive
numbers and support fractions. Invalid settings fail startup before connection.
The worker Activity rate applies per process; the task queue rate is shared across
the queue and must match on every worker polling it. The eight-second shutdown
timeout, disabled eager Activities, and deployment versioning behavior are preserved.
To retain the previous limits, explicitly set Activity concurrency to `30`,
Workflow Task concurrency to `20`, and the task queue rate to `10`.

### Temporal Cloud configuration (PR 20)

Main BE and Worker use the same shared client configuration code. For local
Temporal, retain these values and leave the API key empty:

```dotenv
TEMPORAL_ADDRESS=localhost:7233
TEMPORAL_NAMESPACE=default
TEMPORAL_TASK_QUEUE=bank-onboarding
TEMPORAL_API_KEY=
```

For Temporal Cloud, copy the exact endpoint and namespace from its console, for
example:

```dotenv
TEMPORAL_ADDRESS=your-namespace.your-account.tmprl.cloud:7233
TEMPORAL_NAMESPACE=your-namespace.your-account
TEMPORAL_TASK_QUEUE=bank-onboarding
# Inject TEMPORAL_API_KEY securely; no key value belongs in this example.
```

Use the same namespace and task queue in both processes. Regional endpoints such
as `us-west-2.aws.api.temporal.io:7233` are also supported; use the endpoint shown
for your namespace. A nonempty API key enables SDK static API-key credentials and
TLS with a minimum of TLS 1.2, system trust roots and server certificate
verification. No client certificate is required for this API-key configuration.
Without a key, local connections retain their existing unencrypted behavior.
Known Cloud endpoints ending in `.tmprl.cloud` or `.api.temporal.io` require a
nonblank key before dialing; whitespace-only keys are rejected everywhere.
Address must be `host:port`, not a URL; namespace and task queue must be nonblank.

Populate `onboarding-temporal-api-key` outside Terraform as described in the secure
bootstrap instructions above. The application reads the injected environment
variable; it does not fetch Secret Manager values itself. Keep local secret values
in an ignored environment file or a trusted secret-injection tool. Restart both
processes after rotating a static key, verify connectivity, then revoke the old
key and disable the old secret version. Connection setup retains its ten-second
deadline, sanitized errors and existing shutdown behavior. This change does not
deploy services or alter workflow histories or business processing.

### Run Main BE and Worker

The worker also reads `APPLICATION_SERVICE_URL` (default `http://localhost:8080`)
and `THIRD_PARTY_SERVICE_URL` (default `http://localhost:8081`). It shares one HTTP
client/transport between the generated ConnectRPC clients, selects gRPC mode, and
supports local h2c and HTTPS over HTTP/2. Start the Third-party service alongside
Main BE and the worker for identity processing. Stopping a worker process leaves
Workflow executions stored in Temporal; another polling worker can continue them.

After the existing infrastructure is healthy, run these in separate terminals:

```sh
go run ./cmd/application
go run ./cmd/worker
```

The API accepts workflow startup while the worker is offline. Call StartApplication,
then retry the same request ID: both resolve the same application and retained
running execution. Inspect http://localhost:8233. Worker restarts preserve the
durable wait. These are manual smoke checks, not automatically executed tests.

Startup and duplicate description share a three-second request-derived deadline.
Startup does not change business status or classify FAILED_TECHNICAL. Completed
executions require compatible persisted business state. Unsuccessful closure
requires reconciliation unless a concurrent terminal business result is persisted.
Terminal application replays skip Temporal; this does not terminate an execution.

PostgreSQL and Temporal cannot commit atomically. Retry StartApplication with the
same request ID after failed or uncertain startup. A crash after commit may leave
an application without a workflow until retry. No outbox, dispatcher, or autonomous
recovery exists. REJECT_DUPLICATE covers retained history only; nonterminal history
loss requires operational reconciliation. Workflow execution retries are not configured.

AcceptTerms sends TermsAccepted after commit using a three-second request-derived
deadline. Its version=1 payload carries application_id, exact term_id, and a
deterministic event_id. Retry the same application_id and exact term_id after
failed or uncertain delivery. If startup is missing, retry StartApplication with
its original request_id first. There is no outbox or autonomous delivery recovery;
missing history or incompatible closure requires operational reconciliation.
For nonterminal calls, accepted=true confirms Temporal accepted delivery, not that
the worker processed it. Terminal replays skip delivery.

SubmitIdentity sends IdentitySubmitted after commit through the same adapter and
three-second caller-bound timeout. Its version=1 payload contains application_id
and a deterministic event_id derived from the application reference, without
identity details or hashes. Retry the same application_id and exact identity after
failed or uncertain delivery. Nonterminal replay redelivers without business
writes; terminal replay skips delivery. Committed identity/status remain saved.

The worker consumes the first valid terms event, then the first valid identity
event. Early identity delivery is buffered until terms are consumed. Invalid events
are ignored; later duplicates remain buffered without repeating completed steps.
After both gates, VerifyIdentityActivity retrieves persisted identity through
GetApplicationIdentity and calls ThirdPartyService.VerifyIdentity in the same
attempt. Only application_id enters the Activity and only the verification boolean
returns to the workflow; identity stays out of workflow history, logs, and failures.
A separate UpdateApplicationStatusActivity persists pending verification to pending
sanctions when verified, or REJECTED with IDENTITY_VERIFICATION when not verified.
Rejection completes successfully after persistence. After confirmed pending-sanctions persistence, ScreenSanctionsActivity retrieves identity and calls ScreenSanctions in the same attempt, accepting only application_id and returning only clear. Identity stays inside the Activity. A separate status Activity persists APPROVED for clear=true or PENDING_HUMAN_REVIEW for clear=false; clearance closes after confirmed terminal persistence, while a match waits for human review. A sanctions match is a successful result requiring human review, not rejection or a technical error.

Verification, screening, and status Activities inherit the workflow's shared options: 10 seconds per attempt,
60 seconds overall including queueing/retries, and up to 3 attempts with a 1-second
initial interval, 2.0 backoff, and 10-second maximum interval. Business rejection or a sanctions match
does not retry. Nonretryable data/configuration failures require reconciliation;
exhausted transient verification/screening failures or timeouts may conditionally persist
FAILED_TECHNICAL before failing the workflow. Every status retry keeps the same
command. Unresolved persistence fails the workflow without claiming a committed
outcome or switching to another target. Cancellation never proves rollback.

PR 17 supports fresh executions only. Before deployment, inventory and separately approve reconciliation of PR 16 histories and legacy approved rows. Replay/reset of those histories is unsupported. Migration 00002 adds application_reviews; additive RPC contracts support durable human review. Account creation and notifications are outside scope; expiration is optional later work.

Install dependencies:

```sh
go mod download
```

Start PostgreSQL and apply both migrations first (see above), then put the following URLs in the root `.env` (replace the example settings as needed):

```dotenv
DATABASE_URL=postgres://onboarding:onboarding_local@localhost:5432/onboarding?sslmode=disable
TEST_DATABASE_URL=postgres://onboarding:onboarding_local@localhost:5432/onboarding_test?sslmode=disable
```

The test database must exist and have migrations applied separately. Run the application from the repository root; it loads `.env` from the current working directory, so no Bash `source` command is needed. Existing environment variables take priority:

```sh
go run ./cmd/application
```

Start the third-party service in another terminal:

```sh
go run ./cmd/thirdparty
```

For manual VerifyIdentity testing, create a **gRPC request** in Postman targeting
`localhost:8081` with TLS disabled. Import
`api/proto/onboarding/v1/third_party.proto` and set the import root to `api/proto`
so `onboarding/v1/application.proto` resolves. Select
`onboarding.v1.ThirdPartyService/VerifyIdentity` and use a request from
[API 4](api/api-design/api-docs.md#api-4--verifyidentity). Import the proto instead
of using server reflection, which is not configured. Postman's JSON-shaped
message editor is encoded as protobuf over gRPC. Use the original protobuf field
names in Postman, for example:

```json
{
  "identity": {
    "id_number": "000000000001",
    "full_name": "Mock Citizen",
    "date_of_birth": "1990-01-01",
    "id_expiry_date": "2040-01-01",
    "phone_number": "0900000000"
  }
}
```

The seventh mock record is `079123456789`, `Nguyen Van A`, `2000-05-15`,
`2032-05-15`; use these values exactly when testing it.
The local server accepts HTTP/2 only, without TLS (h2c), and the integration test
uses `connect.WithGRPC()` over HTTP/2.
Verify an exact record (`verified=true`), an unknown ID (`verified=false`), and
malformed input (`InvalidArgument`). The service performs no provider retries or
application-state writes. ScreenSanctions uses the same identity request and
structural validation; send the second or fifth identity fixture to get
`clear=false`, or the first fixture to get `clear=true`. A sanctions match is
successful and does not automatically reject an application.

Check both services from Bash or a macOS terminal:

```sh
curl -fsS http://localhost:8080/health; printf '\n'
curl --http2-prior-knowledge -fsS http://localhost:8081/health; printf '\n'
```

Expected responses are `application service healthy` and `third-party service healthy`. These checks confirm that the HTTP servers are running; they do not verify Temporal identity processing. Stop each server with `Ctrl+C` in its terminal.

The third-party check requires a curl build with HTTP/2 support; ordinary HTTP/1
requests will fail. On PowerShell, use `curl.exe` to avoid the `curl` alias.

Generated code is already included. If you change protobuf contracts later, install the Buf CLI and regenerate bindings with `buf generate` from the repository root. Generation uses the remote plugins configured in `buf.gen.yaml` and requires network access.

### Shut down infrastructure

```sh
make down
# Without Make: docker compose down
```

Shutdown removes the containers and network while preserving the `postgres_data` and `temporal_data` named volumes. A subsequent `make up` restores database and workflow state. Avoid `docker compose down --volumes` unless you intentionally want to delete all local infrastructure data. Temporal Dev Server is intended for development, not production deployment.

## Development Tooling and Limitations

The Makefile provides `proto`, `lint`, `fmt`, `vet`, `workflowcheck`, `test`, `test-race`, `test-coverage`, `coverage-html`, `mocks`, `build`, and `ci` targets. With Make installed, `make run-app` and `make run-thirdparty` start the existing HTTP servers.

Install the same Temporal workflow checker version used by CI, then run it locally:

```sh
go install go.temporal.io/sdk/contrib/tools/workflowcheck@v0.6.0
make workflowcheck
```

Ensure the Go binary installation directory (`GOBIN`, or `GOPATH/bin` when unset)
is on `PATH`. Without Make, run `workflowcheck ./...`. The `make ci` target also
includes this check. GitHub Actions explicitly installs v0.6.0 and runs the checker
in a separate step after `go vet`.

The JSON call that encodes the fixed-order terms event identity string slice has
a narrow `//workflowcheck:ignore` suppression for a reviewed analyzer false positive.
The event encoding and workflow behavior are unchanged. Static analysis supplements
workflow tests; it does not prove historical replay compatibility.

Tests use Testify assertions and Mockery-generated mocks for application service
dependencies, Activity identity-reader/verifier/sanctions-screener/status-updater/review-recorder ports, Temporal startup, Signal, and Update client interfaces, PostgreSQL database
interfaces, and pgx transaction/row interfaces. Startup adapter unit tests use
`MockClient` with explicit call expectations; the live Temporal integration test
retains a recording wrapper around the real SDK client to compare returned run IDs.
With Mockery installed separately and available on `PATH`, run `make mocks`
(or `mockery --config .mockery.yml`) from the repository root to regenerate the
test mocks. Configuration lives in `.mockery.yml`; generated mocks are committed
as `mocks_test.go`, `pgx_mocks_test.go`, and `workflow_mocks_test.go` and should not be edited manually.
Use-case implementations are named `start_application_service.go`,
`accept_terms_service.go`, `submit_identity_service.go`,
`update_application_status_service.go`, and `get_application_identity_service.go`; the Main BE Temporal
startup adapter is `internal/application/workflow/temporal_starter_client.go`, and
the Signal adapter is `internal/application/workflow/temporal_signal_client.go`, and the Update adapter is `internal/application/workflow/temporal_update_client.go`. Activity methods and tests are consolidated in `internal/workflow/activities/activities.go` and `activities_test.go`; workflow Activity options are shared through `defaultActivityOptions()`.

Generate and view coverage for application service, domain, and repository packages:

```sh
make test-coverage
make coverage-html
```

`coverage-html` reads the existing `coverage.out`; it does not regenerate it.
Run `make test-coverage` again after source files are renamed or moved to avoid
stale paths in the report. The coverage profile is gitignored. The configured
package list excludes handlers and Temporal adapters/workflows, so this is not
a whole-repository coverage report.

CI collects atomic coverage during the full race-test run and enforces separate,
statement-weighted thresholds for application packages: service >90%, domain
100%, and repository >80%. Exactly 90% service or 80% repository coverage fails.
Missing layer coverage also fails; comparisons use statement counts to avoid
rounding. Generated mocks in `_test.go` files are excluded by Go coverage.
`make test-coverage` generates the local report without enforcing these thresholds.

All four commands have main functions and are buildable. Account remains a placeholder. Worker registers onboarding plus identity, sanctions, status persistence, and review persistence Activities. Application implements StartApplication, AcceptTerms, SubmitIdentity, UpdateApplicationStatus, GetApplicationIdentity, ReviewApplication, and RecordApplicationReview. GetApplication remains Unimplemented. Third-party implements VerifyIdentity and ScreenSanctions with synthetic providers. PR 17 completes the core onboarding lifecycle; account creation and notifications remain outside scope.

GitHub Actions checks protobuf lint and generation consistency, Go formatting, static analysis, workflow determinism, migration-file validation, race-enabled tests, and builds on pull requests and pushes to `main`. Each verification job starts a PostgreSQL `postgres:17.12` service container with a disposable `onboarding_test` database and a readiness health check. CI sets `TEST_DATABASE_URL` with fixed test-only credentials and applies the existing migrations through Goose. It also starts a disposable `temporalio/temporal:1.10.1` development server, waits for its cluster health check, and sets `TEST_TEMPORAL_ADDRESS=localhost:7233` and `TEST_TEMPORAL_NAMESPACE=default`. A failed Temporal startup fails the job; container logs are printed and the container is removed during cleanup. CI runs `go test -race -count=1 -v -covermode=atomic -coverprofile=coverage.out ./...` so unit, PostgreSQL integration, and live Temporal integration tests run without cached results and appear in the logs. No local `.env`, Docker Compose stack, or worker is required by this job. The live Temporal test verifies that duplicate startup requests reuse the same running workflow and run ID. Pool unit tests cover invalid DSNs and credential redaction; Application tests cover domain validation, repository error classification, round-trips, duplicate request IDs, and concurrent inserts. Startup tests also cover Temporal options, deadline propagation, duplicate classification, safe retries, terminal replay, and startup without business-state writes. Workflow unit tests exercise terms and identity consumption through the Temporal SDK test environment. Historical replay and live end-to-end signaling remain unverified.

For PR 11, service/adapter/workflow tests and the broader ordinary test run passed with integration/API tests explicitly excluded (`go test -skip '^(TestIntegration|TestVerifyIdentityAPI$)' ./...`). Workflow determinism, vet, build, formatting, and diff checks passed. Live PostgreSQL/Temporal integration tests were not run in an approved disposable environment; local race verification was blocked by the configured C compiler lacking 64-bit support. Workflow tests passed before and after cancellation-test consolidation. Tests were not rerun for the 0.13.0 release-documentation update.

For PR 13, the full ordinary and race suites passed, each with 96 top-level tests,
including PostgreSQL integration tests against the approved disposable database.
The race run used the installed 64-bit GCC at `C:\msys64\ucrt64\bin\gcc.exe` with
its bin directory on the process PATH; the default GCC supports only 32-bit builds.
Vet, build, workflowcheck, Buf lint/generation consistency, formatting, and diff
checks passed. Application tests were not rerun for this release-documentation update.

[AGENTS.md](AGENTS.md) defines layer responsibilities, consumer-owned interfaces, aggregate persistence, service-owned transaction boundaries, and Temporal consistency and idempotency requirements. Feature work follows staged approval and test review through Red -> Green -> Refactor. Domain and service behavior use unit tests; new repository coverage uses real PostgreSQL integration tests in isolated, disposable databases. Application creation and terms-persistence repository tests now use PostgreSQL integration coverage; generated database mocks remain for applicable infrastructure tests. The guidelines also cover Mockery/Testify usage, command permissions, verification reporting, and human review, with design references under `docs/AI/`.
