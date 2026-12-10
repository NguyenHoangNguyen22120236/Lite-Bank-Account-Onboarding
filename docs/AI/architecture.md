# Onboarding architecture

## Scope and current implementation

PR 09 corrects the PR 08 design to direct Main BE-to-Temporal SDK calls.
Protobuf files remain authoritative. Future contracts and migrations need approval.

StartApplication persists pending terms and then ensures startup. AcceptTerms
commits acceptance and sends TermsAccepted directly after commit in PR 10.
PR 11 commits identity and pending verification atomically, then sends
IdentitySubmitted directly. Pending verification means ready for processing,
not that a verification task has started. The worker durably consumes
TermsAccepted followed by IdentitySubmitted. PR 14 verifies persisted identity
inside one Activity, then persists the transition in a separate Activity.
PR 16 screens sanctions after confirmed pending-sanctions persistence, then persists
APPROVED for clear=true or PENDING_HUMAN_REVIEW for clear=false in a separate
Activity. PR 17 makes APPROVED terminal with completed_at and closes after confirmed
persistence; sanctions matches wait for human review Updates. Identity mismatch
rejects and completes successfully only after persistence. Automatic delivery
recovery and expiry are absent. PR 13 supplies restricted UpdateApplicationStatus
and GetApplicationIdentity APIs used by these Activities. ReviewApplication and
internal RecordApplicationReview are implemented; GetApplication remains Unimplemented. Account is a
placeholder; VerifyIdentity uses immutable synthetic fixtures. PR 15 implements
ScreenSanctions through its own use-case service and consumer-owned provider
port. Its stateless mock matches only synthetic IDs 000000000002 and 000000000005.
A match returns successful clear=false without persistence or rejection; other
valid IDs return clear=true. PR 16 integrates this RPC into the existing worker client.

PR 17 remains the final core business implementation PR: terminal approval with
completed_at and Workflow closure, plus durable human review Updates. PR 16.1
changes documentation only. Authentication and authorization remain outside scope.

## Target ownership

| Component | Responsibility |
|---|---|
| Main BE | Application data, business validation, domain transitions, transactions, review audit, customer APIs, direct post-commit Temporal calls |
| Temporal workflow | Deterministic sequencing, durable waits, Signal consumption, review arbitration, Activity scheduling |
| Activities | External I/O through service APIs; no direct application-table access |
| Third-party Service | Identity and sanctions results; business negatives differ from technical failure |
| PostgreSQL | Shared physical database with service-owned tables; no cross-service table access |

```mermaid
flowchart LR
    Customer --> Main[Main BE]
    Banker --> Main
    Main -->|Application aggregate| DB[(Local PostgreSQL)]
    Main -->|Post-commit Start and Signals; review Updates| T[Local Temporal Service]
    Workers[Workflow and Activity workers] -->|Poll tasks| T
    Workers -->|Activities over internal gRPC| Main
    Workers -->|Activities over internal gRPC| Third[Third-party Service]
```

Development remains local-first with Compose PostgreSQL and Temporal Dev Server.
Cloud deployment is separate from core completion. PR 21 adds opt-in Cloud Run
Main BE and Third-party services and a manually executed migration Job; see
[deployment stages](../cloud-run-deployment.md). Both services accept PORT and
HTTP/1 health probes alongside gRPC/h2c. Main BE caps its pool at 7 connections;
both services drain on SIGTERM. Runtime secret values remain outside Terraform.
PR 22 adds an opt-in Cloud Run Worker Pool, manually scaled from zero to three
instances (default one), with 1 vCPU and 512 MiB per instance. It polls Temporal
Cloud and calls the resource-derived HTTPS service URLs over HTTP/2, without an
HTTP listener or Direct VPC egress. Its dedicated account can read only the Temporal
key secret and has no database grant. Each worker allows 30 concurrent Activities
and 20 concurrent Workflow Tasks, drains for eight seconds, and emits JSON logs.
Scaling changes capacity without changing workflow rules or durable idempotency.
PR 23 replaces the separate manual pool definition with opt-in Temporal-managed
Serverless Workers. Manual fallback operates those same versioned pools after
disabling their Temporal controller; no additional fallback pool is provisioned.
Each immutable build has its own Cloud Run pool and Pinned Worker Deployment Version;
old pools remain available until their executions, including human-review waits,
drain. Terraform creates managed pools at zero and ignores their instance counts.
Temporal compute configuration sets minimum/initial zero, maximum three per build,
target utilization 0.8 and scale-down stabilization 90 seconds. A separate scaler
identity can read/update only named managed pools and actAs only the worker runtime
account; Temporal's exact account identities can impersonate only the scaler.
Worker concurrency remains 30 Activities / 20 Workflow Tasks per instance. All queue
pollers configure the same ten Activity attempts/second rate and disable eager
Activities. This includes persistence and retries, not just provider calls. Local
workers remain unversioned by default. Cold starts/queueing consume the existing
60-second Activity budget; rollout requires measured evidence, not changed workflow
deadlines. Retained unversioned histories need their original worker or approved
reconciliation; versioning is not a history migration. See the
[serverless runbook](../temporal-serverless-workers.md) and
[load acceptance checks](../worker-load-testing.md). GCP namespace eligibility and
account-specific IAM access must be verified against the actual deployment.
Local and cloud workers must not share a namespace/task queue when their service
endpoints use different databases; Temporal may deliver any task to either worker.
Account creation/number generation, customer/user/account management, notification
delivery, and SendGrid are outside scope. Existing source/contracts remain retained
compatibility artifacts. Internal APIs retain gRPC over HTTP/2 through ConnectRPC
handlers. Local Main BE supports HTTP/1 and unencrypted HTTP/2 (h2c) on port 8080;
VerifyIdentity uses h2c on port 8081.

## Clean Architecture and transactions

Handlers parse requests and map responses/errors through small consumer-owned
service interfaces. Use-case services coordinate ports. Domain entities own rules,
invariants, and transitions without I/O; pass time explicitly. Services do not
depend on PostgreSQL drivers or Temporal SDK clients.

StartApplicationService owns creation and startup through WorkflowStarter;
AcceptTermsService owns terms acceptance and its TermsAcceptedSignaler port;
SubmitIdentityService owns identity persistence and its IdentitySubmittedSignaler port.
ReviewApplicationService validates requests and submits the Update;
a review-recording use case persists the accepted decision. Authentication and
authorization are outside scope. Status use cases validate domain
decisions before writing. Each consumer defines only its required repository and
external methods. Keep the Temporal adapter in internal/application/workflow and
worker orchestration in internal/workflow.

ApplicationRepository owns Application aggregate persistence, including identity
and terms, even across multiple implementation files. Repositories own SQL,
mapping, locking, constraints, and sanitized error classification, not business
decisions. There is no delivery store or dispatcher.
Main BE owns review audit within the Application aggregate and its repository.

Related aggregate changes commit atomically through the
service-owned Transactor.WithinTx callback and the same transaction context.
Parent-row locking serializes customer actions, reviews, and status
writes. No Temporal or provider call occurs while holding that transaction.
The infrastructure Transactor implements Begin/Commit and bounded cancellation-safe
rollback, not orchestration or callback retries.

## Direct startup and consistency

Main BE calls Temporal directly; no Transactional Outbox, dispatcher, delivery
table, or background retry process is introduced. StartApplication inserts one
application in PENDING_TERMS_ACCEPTANCE. PostgreSQL request_id uniqueness
serializes concurrent inserts; duplicates resolve the existing application.
The single insert commits without an explicit multi-operation transaction.
Workflow ID always equals application_id.

After persistence, nonterminal applications call EnsureStarted. The adapter uses
the caller context capped at three seconds, USE_EXISTING for running conflicts,
and REJECT_DUPLICATE for retained closed executions. There is no service retry
loop. Startup refreshes persisted state without writing status, timestamps,
identity, or terms. Terminal replays return persisted state without calling
Temporal. Completed execution with incompatible business state, unsuccessful
closure, or inconsistent IDs require reconciliation. Startup never classifies an
application FAILED_TECHNICAL.

PostgreSQL and Temporal cannot commit atomically. Failed or uncertain persistence
makes no intentional startup call. Retry the same request_id to resolve it.
A crash after commit and before startup can strand the application until the
customer retries StartApplication. Lost startup acknowledgment is uncertain:
retry the same request_id to resolve the same application and execution.
Cancellation after commit cannot undo persistence. There is no autonomous recovery
or exactly-once guarantee. Workflow ID deduplication ends when retained history is
forgotten: nonterminal history loss requires operational reconciliation before
retry. Terminal database state blocks ordinary terminal replay.

AcceptTerms commits acceptance and PENDING_IDENTITY_SUBMISSION. SubmitIdentity
commits identity and PENDING_IDENTITY_VERIFICATION under the existing parent-row
lock. PR 10 adds TermsAccepted after successful terms commit; PR 11 adds
IdentitySubmitted after successful identity commit. Exact identity replay
preserves current
state, including legacy PENDING_WORKFLOW_START. The enum and unused conditional
repository operation remain compatible; no legacy rows or executions are migrated.

TermsAccepted uses a direct SDK SignalWorkflow call with application_id as Workflow
ID and an empty Run ID. The caller context is capped at three seconds. Exact
nonterminal acceptance replay resends without business writes; terminal replay
skips delivery. Failed/uncertain delivery never rolls back acceptance. Retry the
same application_id/term_id; no eventual delivery or autonomous recovery is promised.
Missing/closed targets require reconciliation, never SignalWithStart. Human review
Updates use the PR 17 review path below; expiration remains outside scope.

The v1 payload is application_id, event_id, version=1, and term_id. The Signal
name TermsAccepted supplies the type; (application_id, term_id) references the
immutable committed acceptance. Event ID is UUIDv5 in uuid.NameSpaceURL over the
JSON string array ["lite-bank/onboarding/TermsAccepted/v1", application_id, term_id].
Canonical application UUID and exact term case/whitespace are preserved. Freeze
this encoding for v1. No repository lookup of acceptance_id or schema change is needed.

The worker registers the terms channel immediately, validates envelope identity
and version, and returns from the terms wait after the first valid event. A selector
waits for either a Signal or cancellation without an extra receiver coroutine.
Later duplicates remain buffered and cannot repeat the completed terms step. The
worker performs no database writes or network I/O in workflow code. Buffered duplicates
can accumulate during long waits; revisit their handling before adding workflow
completion or Continue-As-New. Consuming them would not remove history events.
Temporal buffers early Signals. Each wait obtains its own channel;
identity is consumed only after terms. Identity validation checks the matching
application, version=1, and expected event ID. ReceiveAsync drops corrupt payloads
without blocking cancellation inside a selector callback. After identity, the
workflow executes PR 14 identity verification/status Activities, then PR 16
sanctions screening/status Activities. Completed gates never
repeat; later duplicates remain buffered.

IdentitySubmitted carries only application_id, event_id, and version=1. The
application_id is the unique reference to the immutable committed identity.
Event ID is UUIDv5 in uuid.NameSpaceURL over JSON string array
["lite-bank/onboarding/IdentitySubmitted/v1", application_id]. Freeze this encoding
for v1; no identity fields, identity hashes, or timestamps enter the envelope.
The existing Signaler and SignalClient share timeout and error classification
for both actions. Exact nonterminal SubmitIdentity replay redelivers after its
read-only transaction; terminal replay skips delivery. Errors never undo committed
identity/status. Retry the same application_id and exact identity; if necessary,
resolve startup and replay terms first. No autonomous delivery is guaranteed.

Signal payloads carry application ID, event ID, event type/version, and committed
record reference. PR 13 GetApplicationIdentity reads the immutable identity through
ApplicationRepository without a new transaction; existing transaction contexts
remain honored. Other owned-data reads remain future work. Avoid full identity in
customer-action messages. VerifyIdentityActivity accepts only application_id,
retrieves identity and calls VerifyIdentity in the same attempt, and returns only
the boolean result. Identity never enters workflow inputs, results, failure causes,
or logs. Clients discard raw RPC messages, details, metadata, and causes; Activities
also sanitize dependency failures before Temporal serialization.
ScreenSanctionsActivity follows the same boundary: application_id input, persisted
identity lookup and ScreenSanctions RPC within one attempt, and boolean output only.
The existing ThirdParty client, HTTP client, and gRPC transport serve both RPCs.

The worker constructs generated ConnectRPC clients with WithGRPC and one reusable
HTTP client/transport supporting HTTP/2 and local h2c. APPLICATION_SERVICE_URL and
THIRD_PARTY_SERVICE_URL default to http://localhost:8080 and http://localhost:8081.
RPCs inherit Activity contexts; neither client nor Activity uses manual retries.
Worker shutdown closes idle HTTP connections. No direct PostgreSQL dependency is added.

The developer confirmed that old PR 13 executions were terminated before PR 14.
PR 14 therefore proceeds directly to identity verification after both customer
gates, without a GetVersion marker or legacy wait branch. Replaying or resetting
old histories with this implementation is outside the supported rollout scope.
No execution migration, automatic restart, or database-state repair is supplied.

PR 16 uses the approved fresh-executions-only rollout, without GetVersion or a
legacy wait branch. Before deployment, terminate pre-PR 16 runs and reconcile
their persisted application states operationally. Termination alone does not
repair pending applications. Do not replay/reset old histories with this worker;
no automatic migration, restart, or database repair is implemented. New PR 16
histories retain deterministic replay and worker-restart support.

## PR 13 internal application APIs

UpdateApplicationStatusService validates the generic transition edge before a
service-owned transaction locks the application and asks the domain to apply it.
The repository conditionally persists status, updated_at, completed_at, and
rejected_at_step together. Exact current-target replay performs no UPDATE and
preserves timestamps. Later progression, conflicting metadata, terminal writes,
and inconsistent lifecycle metadata fail without repair. No transition ledger or
historical request identity is stored.

Current edges are verification to screening/rejection/technical failure and screening
to approval/human review/technical failure. Approval has no outgoing edge.
Identity rejection requires IDENTITY_VERIFICATION metadata. Technical failure is
limited to verification and screening; callers must exhaust appropriate retries
before requesting it. Human review outcomes require PR 17 dedicated atomic
persistence and cannot use this generic API. The obsolete account edge
is blocked. APPROVED, REJECTED and FAILED_TECHNICAL set completed_at equal to
updated_at. Nonterminal targets keep it NULL.
See [API behavior](../../api/api-design/api-docs.md) for the matrix and error codes.

GetApplicationIdentityService uses a consumer-owned GetIdentity interface implemented
by the existing ApplicationRepository. It performs one query, returns NotFound
when no identity exists, and does not revalidate age/expiry or change state.
Handlers map values only. Existing Error/Logging Interceptors map failures and log
identifiers and safe error classifications without identity payloads. Authentication
and authorization are outside PR 13; the internal designation does not enforce access.

## Durable orchestration and human review

In PR 17, register Signal consumers and the review Update handler early. Record received
facts deterministically; use workflow Await/selectors/timers, never busy loops or
process-local sleep. Buffer early/reordered actions and proceed only after both
committed actions are established. Duplicate Signals cannot repeat completed
business transitions.

Human review uses review_request_id as stable Update identity. Pure Update
validation performs no I/O. The handler checks phase and reserves one decision
before yielding to a persistence Activity. Main BE remains the business authority:
its service transaction locks, applies domain rules, and persists review audit,
request result, and APPROVED/REJECTED. Only then does the Update complete
successfully. Concurrent competing decisions cannot both win. Exact retries
return the durable result; the same ID with a changed payload conflicts.
Temporal deduplication does not replace durable review-request storage.
Do not close the workflow before required handlers and persistence finish.

Both sanctions clearance and human approval end directly at terminal APPROVED.
Human rejection ends at REJECTED with HUMAN_REVIEW as rejected_at_step. Persist
completed_at equal to updated_at atomically with terminal lifecycle fields; exact
replay preserves timestamps. Confirmation follows the durable commit. Accepted
Update handlers must finish before Workflow closure. Durable exact replay must
also work after closure; Temporal Update deduplication alone is insufficient.

## Terminal outcomes and optional expiration

APPROVED, REJECTED, and FAILED_TECHNICAL are the target terminal business outcomes.
FAILED_TECHNICAL is not resumed by normal retries. Retry before terminal
classification; reconcile uncertain external effects first. Disable automatic
workflow execution retries that would restart onboarding.

Customer-action expiration is optional later work outside core PR 17. Previously
proposed defaults were seven days from creation to terms, then seven days from
persisted acceptance to identity; they are not implemented requirements. Human
review waits durably without automatic expiry; an overdue alert threshold remains
to be selected. No new cancellation endpoint is proposed.

If separately approved, use durable timers based on persisted timestamps. Delayed startup
or Signals never reset deadlines. An expiration Activity asks Main BE to lock and
expire only if the action is still absent and the deadline has passed. A timely
committed action wins over late Signal delivery; return that fact so orchestration
can continue. Main BE rejects new actions at or after the deadline even if a timer
has not run. Exact replay of an already committed action remains valid.

EXPIRED needs a future additive protobuf enum and PostgreSQL enum migration.
Do not disguise abandonment as rejection or technical failure. Any separately
approved expiry outcome must also persist completed_at. No expiration outcome
is added to the core lifecycle by this PR.

## Rollout and reconciliation (PR 17)

PR 17 supports fresh executions only. Do not deploy this Worker onto retained
PR 16 histories, replay them, or reset them into this implementation. There is no
GetVersion migration branch. Before replacement, inventory all runs and legacy
application rows and obtain an explicit disposition for every PR 16 execution.
Termination alone cannot repair persisted state. No reset, termination, restart,
backfill, or deletion is performed automatically.

The additive review migration and Main BE internal RPC must be deployed before
the new Worker. Admit fresh traffic only after the compatibility gate is approved.
Keep all enum numbers and values. COMPLETED remains readable and terminal;
PENDING_WORKFLOW_START and PENDING_ACCOUNT_CREATION are never new targets.
Existing APPROVED rows with NULL completed_at remain untouched: terminal replay
skips startup and Signals; mutation paths reject inconsistent lifecycle metadata.
Any backfill or legacy-state repair requires a separate reviewed operation.

ReviewApplicationService bounds its entire operation to the earlier caller deadline
or ten seconds. It resolves durable replay first, then submits the Update and
verifies the durable original request/result again before confirmation. Temporal
can deduplicate changed payloads, so its cached result alone cannot authorize
success. RecordApplicationReviewService owns the parent-lock transaction;
application_reviews is the single immutable audit/request/result table.

The review Activity has ten-second attempts, a sixty-second total budget, and at
most three attempts with 1s initial backoff, coefficient 2, and 10s maximum interval.
All retries preserve the exact command. Exhaustion or an inconsistent acknowledgment
finishes the accepted handler with ReviewPersistenceUnresolved, then fails the
Workflow after all accepted handlers finish. The reservation is never released and
FAILED_TECHNICAL is never written for uncertain review persistence. If the commit
actually succeeded, public exact replay still returns the durable result after
closure; otherwise operational reconciliation is required.

External cancellation can interrupt handlers and does not prove rollback. Normal
closure requires confirmed persistence and AllHandlersFinished. Existing bounded
processing failures retain sanitized Workflow failure after confirmed technical
failure persistence. Missing nonterminal history still requires reconciliation;
Workflow IDs are not permanent deduplication after retention.
